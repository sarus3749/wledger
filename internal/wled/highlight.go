package wled

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/tuxedocurly/wledger/internal/db"
	"github.com/tuxedocurly/wledger/internal/hardware/mapper"
	"github.com/tuxedocurly/wledger/internal/highlight"
)

const (
	// animFrameInterval is how often blinking and pulsing ranges are redrawn.
	animFrameInterval = 200 * time.Millisecond
	// maxAnimation bounds a pattern when the locate timeout is switched off.
	maxAnimation = 5 * time.Minute
)

// HighlightBins implements Service.
func (s *service) HighlightBins(ctx context.Context, items []BinHighlight) (int, error) {
	settings, _ := s.store.GetSettings(ctx)
	cfg := highlight.Parse(settings.HighlightJson.String)

	type lit struct {
		bin     db.Bin
		rgb     [3]byte
		pattern highlight.Pattern
	}
	byCtrl := map[int64][]lit{}
	seen := map[int64]bool{}
	for _, it := range items {
		if seen[it.BinID] {
			continue
		}
		var st highlight.State
		switch it.Kind {
		case KindCountCurrent:
			st = cfg.CountCurrent
		case KindCountOther:
			st = cfg.CountOther
		case KindEmpty:
			st = cfg.Empty
		default:
			continue
		}
		if !st.Enabled {
			continue
		}
		bin, err := s.store.GetBin(ctx, it.BinID)
		if err != nil {
			continue
		}
		cont, err := s.store.GetContainer(ctx, bin.ContainerID)
		if err != nil || !cont.ControllerID.Valid {
			continue // standalone rack: nothing to light
		}
		rgb, err := HexToRGBArray(st.Color)
		if err != nil {
			rgb = [3]byte{0, 0, 255}
		}
		seen[it.BinID] = true
		byCtrl[cont.ControllerID.Int64] = append(byCtrl[cont.ControllerID.Int64], lit{bin: bin, rgb: rgb, pattern: st.Pattern})
	}

	ctrlIDs := make([]int64, 0, len(byCtrl))
	for id := range byCtrl {
		ctrlIDs = append(ctrlIDs, id)
	}
	sort.Slice(ctrlIDs, func(i, j int) bool { return ctrlIDs[i] < ctrlIDs[j] })

	var errs []error
	count := 0
	litCtrl := map[int64]bool{}
	for _, cid := range ctrlIDs {
		ctrl, err := s.store.GetController(ctx, cid)
		if err != nil {
			errs = append(errs, fmt.Errorf("controller %d not found: %w", cid, err))
			continue
		}
		containers, err := s.store.GetContainersByController(ctx, sql.NullInt64{Int64: cid, Valid: true})
		if err != nil {
			errs = append(errs, fmt.Errorf("controller %s: %w", ctrl.Name, err))
			continue
		}
		bySeg := map[int][]LEDRange{}
		n := 0
		for _, l := range byCtrl[cid] {
			ranges, mapErr := mapper.ResolveBinRanges(containers, l.bin)
			if mapErr != nil {
				s.logger.Debug("bin cannot be lit", "bin_id", l.bin.ID, "err", mapErr)
				continue
			}
			for _, r := range ranges {
				bySeg[int(r.SegmentID)] = append(bySeg[int(r.SegmentID)], LEDRange{
					Start: int(r.StartIndex), Count: int(r.Width), RGB: l.rgb, Pattern: l.pattern,
				})
			}
			n++
		}
		if len(bySeg) == 0 {
			continue
		}
		litCtrl[cid] = true
		if err := s.executeLocate(ctx, ctrl, containers, bySeg, settings); err != nil {
			errs = append(errs, fmt.Errorf("controller %s (%s): %w", ctrl.Name, ctrl.IpAddress, err))
			continue
		}
		count += n
	}

	// A new highlight replaces the previous one everywhere, so controllers that were showing
	// the earlier step and are not part of this one are switched off.
	for _, id := range s.activeControllers() {
		if litCtrl[id] {
			continue
		}
		ctrl, err := s.store.GetController(ctx, id)
		if err != nil {
			continue
		}
		offCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		if err := s.turnOffController(offCtx, ctrl); err != nil {
			s.logger.Debug("could not release controller after highlight", "controller", ctrl.Name, "err", err)
		}
		cancel()
	}
	return count, joinErrs(errs)
}

// LightEmptyBins implements Service.
func (s *service) LightEmptyBins(ctx context.Context) (int, error) {
	bins, err := s.store.ListEmptyBins(ctx)
	if err != nil {
		return 0, fmt.Errorf("failed to list empty drawers: %w", err)
	}
	items := make([]BinHighlight, 0, len(bins))
	for _, b := range bins {
		items = append(items, BinHighlight{BinID: b.ID, Kind: KindEmpty})
	}
	return s.HighlightBins(ctx, items)
}

// activeControllers lists the controllers currently showing a locate/highlight.
func (s *service) activeControllers() []int64 {
	s.timersMu.Lock()
	defer s.timersMu.Unlock()
	var ids []int64
	for id, st := range s.controllers {
		if st.active {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func joinErrs(errs []error) error {
	return errors.Join(errs...)
}

// anyAnimated reports whether some range needs the frame loop.
func anyAnimated(bySeg map[int][]LEDRange) bool {
	for _, ranges := range bySeg {
		for _, r := range ranges {
			if r.Pattern.Animated() {
				return true
			}
		}
	}
	return false
}

// frameAt returns the ranges as drawn elapsed after the pattern started.
func frameAt(bySeg map[int][]LEDRange, elapsed time.Duration) map[int][]LEDRange {
	out := make(map[int][]LEDRange, len(bySeg))
	for id, ranges := range bySeg {
		scaled := make([]LEDRange, len(ranges))
		for i, r := range ranges {
			level := r.Pattern.Level(elapsed)
			r.RGB = [3]byte{byte(float64(r.RGB[0]) * level), byte(float64(r.RGB[1]) * level), byte(float64(r.RGB[2]) * level)}
			scaled[i] = r
		}
		out[id] = scaled
	}
	return out
}

// stopAnimation ends the frame loop of a controller. The caller holds st.opMu.
func (s *service) stopAnimation(st *controllerState) {
	if st.animCancel != nil {
		st.animCancel()
		st.animCancel = nil
	}
}

// startAnimation redraws the animated ranges every animFrameInterval until it is stopped
// (next locate, timeout, global off) or maxDur passes. The caller holds st.opMu.
func (s *service) startAnimation(ctrl db.Controller, st *controllerState, ledCount int, bySeg map[int][]LEDRange, maxDur time.Duration) {
	ctx, cancel := context.WithCancel(context.Background())
	st.animCancel = cancel
	start := time.Now()
	go func() {
		ticker := time.NewTicker(animFrameInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			elapsed := time.Since(start)
			if elapsed > maxDur {
				return
			}
			st.opMu.Lock()
			if ctx.Err() != nil {
				st.opMu.Unlock()
				return
			}
			frame := frameAt(bySeg, elapsed)
			fctx, fcancel := context.WithTimeout(ctx, 2*time.Second)
			var err error
			if ctrl.UseUdp.Bool {
				port := ctrl.UdpPort.Int64
				if !ctrl.UdpPort.Valid || port <= 0 {
					port = DefaultUDPPort
				}
				err = SendDNRGBRanges(fctx, ctrl.IpAddress, port, 2, ledCount, flattenUDPRanges(nil, frame))
			} else {
				err = s.client.PixelFrameWithPort(fctx, ctrl.IpAddress, ctrl.Port, ledCount, frame)
			}
			fcancel()
			st.opMu.Unlock()
			if err != nil && s.logger != nil {
				s.logger.Debug("animation frame failed", "controller", ctrl.Name, "err", err)
			}
		}
	}()
}
