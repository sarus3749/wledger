package handler

import (
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/tuxedocurly/wledger/internal/auth"
	"github.com/tuxedocurly/wledger/internal/inventory"
	"github.com/tuxedocurly/wledger/internal/wled"
	"github.com/tuxedocurly/wledger/web/pages"
)

func sessionIDParam(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "sid"), 10, 64)
	return id, err == nil && id > 0
}

func stockCountURL(sessionID int64, pos *int) string {
	if pos == nil {
		return fmt.Sprintf("/stock-count/%d/summary", sessionID)
	}
	return fmt.Sprintf("/stock-count/%d?pos=%d", sessionID, *pos)
}

// GET /stock-count
// Racks to count and earlier sessions.
func (h *Handler) HandleStockCountHome(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user, _ := auth.LookupUser(ctx)

	containers, err := h.Queries.GetAllContainers(ctx)
	if err != nil {
		h.UIError.Respond(w, r, err, "Failed to load racks", http.StatusInternalServerError)
		return
	}
	binCount := map[int64]int{}
	if bins, err := h.Queries.GetAllBins(ctx); err == nil {
		for _, b := range bins {
			binCount[b.ContainerID]++
		}
	}
	racks := make([]pages.StockCountRack, 0, len(containers))
	for _, c := range containers {
		if binCount[c.ID] > 0 {
			racks = append(racks, pages.StockCountRack{ID: c.ID, Name: c.Name, Bins: binCount[c.ID]})
		}
	}
	sort.Slice(racks, func(i, j int) bool { return strings.ToLower(racks[i].Name) < strings.ToLower(racks[j].Name) })

	sessions, err := h.Inventory.ListSessions(ctx, 15)
	if err != nil {
		h.UIError.Respond(w, r, err, "Failed to load stock counts", http.StatusInternalServerError)
		return
	}
	pages.StockCountHome(user, racks, sessions).Render(ctx, w)
}

// POST /stock-count/start   (rack_id = "all" | container id)
func (h *Handler) HandleStockCountStart(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user, _ := auth.LookupUser(ctx)
	var rack *int64
	if raw := r.FormValue("rack_id"); raw != "" && raw != "all" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			h.UIError.Respond(w, r, err, "Invalid rack", http.StatusBadRequest)
			return
		}
		rack = &id
	}
	sid, err := h.Inventory.Start(ctx, user.ID, rack)
	if err != nil {
		if errors.Is(err, inventory.ErrNoBins) {
			h.UIError.Respond(w, r, err, "There are no drawers to count", http.StatusBadRequest)
			return
		}
		h.UIError.Respond(w, r, err, "Failed to start the stock count", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/stock-count/%d", sid), http.StatusSeeOther)
}

// GET /stock-count/{sid}?pos=N
// The drawer to count: the one at pos, or the first one still pending.
func (h *Handler) HandleStockCountStep(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	sid, ok := sessionIDParam(r)
	if !ok {
		h.UIError.Respond(w, r, nil, "Invalid stock count", http.StatusBadRequest)
		return
	}
	var pos *int
	if raw := r.URL.Query().Get("pos"); raw != "" {
		p, err := strconv.Atoi(raw)
		if err != nil || p <= 0 {
			h.UIError.Respond(w, r, err, "Invalid position", http.StatusBadRequest)
			return
		}
		pos = &p
	}
	step, err := h.Inventory.Step(ctx, sid, pos)
	switch {
	case errors.Is(err, inventory.ErrSessionFinished):
		http.Redirect(w, r, stockCountURL(sid, nil), http.StatusSeeOther)
		return
	case errors.Is(err, inventory.ErrNothingPending):
		_ = h.Inventory.Finish(ctx, sid)
		http.Redirect(w, r, stockCountURL(sid, nil), http.StatusSeeOther)
		return
	case errors.Is(err, inventory.ErrBinNotInSession):
		h.UIError.Respond(w, r, err, "That drawer is not part of this stock count", http.StatusNotFound)
		return
	case err != nil:
		h.UIError.Respond(w, r, err, "Stock count not found", http.StatusNotFound)
		return
	}

	view := pages.StockCountStepView{
		SessionID: sid, Position: step.Position, Total: step.Total, Done: step.Done, Skipped: step.Skipped,
		ContainerName: step.Bin.ContainerName, BinName: step.Bin.BinName, PrevPos: step.PrevPos, NextPos: step.NextPos,
	}
	view.BinID = step.Bin.BinID
	view.CanLight = step.Rack.ControllerID > 0
	withPart := map[int64]bool{} // drawers of this rack holding one of the parts being counted
	for _, l := range step.Lines {
		line := pages.StockCountLine{
			AssignmentID: l.AssignmentID, PartID: l.PartID, PartName: l.PartName,
			PartNumber: l.PartNumber, ImagePath: l.ImagePath, Expected: l.Expected,
		}
		for _, o := range l.Others {
			view.CanLight = true
			line.Others = append(line.Others, pages.StockCountOtherBin{BinName: o.BinName, ContainerName: o.ContainerName, Quantity: o.Quantity})
			if o.ContainerID == step.Rack.ContainerID {
				withPart[o.BinID] = true
			}
		}
		view.Lines = append(view.Lines, line)
	}
	for _, b := range step.Rack.Bins {
		view.Rack = append(view.Rack, pages.StockCountRackBin{
			Name: b.Name, X: b.X, Y: b.Y, ColSpan: b.ColSpan, RowSpan: b.RowSpan,
			Current: b.ID == step.Bin.BinID, HasPart: withPart[b.ID],
		})
	}
	user, _ := auth.LookupUser(ctx)
	pages.StockCountStep(user, view).Render(ctx, w)
}

func formPosition(r *http.Request) (int, bool) {
	p, err := strconv.Atoi(r.FormValue("pos"))
	return p, err == nil && p > 0
}

// POST /stock-count/{sid}/validate   (pos, count_<assignmentID>...)
func (h *Handler) HandleStockCountValidate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	sid, ok := sessionIDParam(r)
	pos, okPos := formPosition(r)
	if !ok || !okPos {
		h.UIError.Respond(w, r, nil, "Invalid request", http.StatusBadRequest)
		return
	}
	if err := r.ParseForm(); err != nil {
		h.UIError.Respond(w, r, err, "Invalid form", http.StatusBadRequest)
		return
	}
	counts := map[int64]int64{}
	for key, values := range r.PostForm {
		raw, found := strings.CutPrefix(key, "count_")
		if !found || len(values) == 0 {
			continue
		}
		line, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			h.UIError.Respond(w, r, err, "Invalid stock line", http.StatusBadRequest)
			return
		}
		value := strings.TrimSpace(values[0])
		if value == "" { // an emptied field means "leave this line as it is"
			continue
		}
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil || n < 0 {
			h.UIError.Respond(w, r, err, "A counted quantity must be a whole number, 0 or more", http.StatusBadRequest)
			return
		}
		counts[line] = n
	}
	next, err := h.Inventory.Validate(ctx, sid, pos, counts)
	if h.respondStockCountError(w, r, sid, err) {
		return
	}
	http.Redirect(w, r, stockCountURL(sid, next), http.StatusSeeOther)
}

// POST /stock-count/{sid}/skip   (pos)
func (h *Handler) HandleStockCountSkip(w http.ResponseWriter, r *http.Request) {
	sid, ok := sessionIDParam(r)
	pos, okPos := formPosition(r)
	if !ok || !okPos {
		h.UIError.Respond(w, r, nil, "Invalid request", http.StatusBadRequest)
		return
	}
	next, err := h.Inventory.Skip(r.Context(), sid, pos)
	if h.respondStockCountError(w, r, sid, err) {
		return
	}
	http.Redirect(w, r, stockCountURL(sid, next), http.StatusSeeOther)
}

// POST /stock-count/{sid}/finish
func (h *Handler) HandleStockCountFinish(w http.ResponseWriter, r *http.Request) {
	sid, ok := sessionIDParam(r)
	if !ok {
		h.UIError.Respond(w, r, nil, "Invalid stock count", http.StatusBadRequest)
		return
	}
	if err := h.Inventory.Finish(r.Context(), sid); err != nil {
		h.UIError.Respond(w, r, err, "Stock count not found", http.StatusNotFound)
		return
	}
	http.Redirect(w, r, stockCountURL(sid, nil), http.StatusSeeOther)
}

// respondStockCountError writes an error response and reports whether it did.
func (h *Handler) respondStockCountError(w http.ResponseWriter, r *http.Request, sid int64, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, inventory.ErrSessionFinished):
		http.Redirect(w, r, stockCountURL(sid, nil), http.StatusSeeOther)
	case errors.Is(err, inventory.ErrBinNotInSession):
		h.UIError.Respond(w, r, err, "That drawer is not part of this stock count", http.StatusNotFound)
	case errors.Is(err, inventory.ErrInvalidCount):
		h.UIError.Respond(w, r, err, "A counted quantity must be 0 or more", http.StatusBadRequest)
	default:
		h.UIError.Respond(w, r, err, "Failed to update the stock count", http.StatusInternalServerError)
	}
	return true
}

// GET /stock-count/{sid}/summary
func (h *Handler) HandleStockCountSummary(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	sid, ok := sessionIDParam(r)
	if !ok {
		h.UIError.Respond(w, r, nil, "Invalid stock count", http.StatusBadRequest)
		return
	}
	sum, err := h.Inventory.Summary(ctx, sid)
	if err != nil {
		h.UIError.Respond(w, r, err, "Stock count not found", http.StatusNotFound)
		return
	}
	drawer := map[int64]string{}
	view := pages.StockCountSummaryView{
		StartedAt: sum.Session.StartedAt.Time, BinsDone: sum.BinsDone, BinsSkipped: sum.BinsSkipped, BinsPending: sum.BinsPending,
	}
	for _, b := range sum.Bins {
		drawer[b.BinID] = b.ContainerName + " / " + b.BinName
		if b.Status != "done" {
			view.Uncounted = append(view.Uncounted, drawer[b.BinID])
		}
	}
	for _, d := range sum.Discrepancies {
		view.Differences = append(view.Differences, pages.StockCountDifference{
			DrawerName: drawer[d.BinID], PartName: d.PartName, Expected: d.Expected, Counted: d.Counted,
		})
	}
	user, _ := auth.LookupUser(ctx)
	pages.StockCountSummary(user, view).Render(ctx, w)
}

// POST /stock-count/{sid}/light?pos=N
// Lights the drawer being counted (steady) and every other drawer, in any rack, that holds
// one of the same parts (a different colour, blinking by default).
func (h *Handler) HandleStockCountLight(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	sid, ok := sessionIDParam(r)
	if !ok {
		h.UIError.Respond(w, r, nil, "Invalid stock count", http.StatusBadRequest)
		return
	}
	var pos *int
	if raw := r.URL.Query().Get("pos"); raw != "" {
		p, err := strconv.Atoi(raw)
		if err != nil || p <= 0 {
			h.UIError.Respond(w, r, err, "Invalid position", http.StatusBadRequest)
			return
		}
		pos = &p
	}
	step, err := h.Inventory.Step(ctx, sid, pos)
	if err != nil {
		h.UIError.Respond(w, r, err, "Stock count not found", http.StatusNotFound)
		return
	}
	items := []wled.BinHighlight{{BinID: step.Bin.BinID, Kind: wled.KindCountCurrent}}
	for _, l := range step.Lines {
		for _, o := range l.Others {
			items = append(items, wled.BinHighlight{BinID: o.BinID, Kind: wled.KindCountOther})
		}
	}
	if _, err := h.WLED.HighlightBins(ctx, items); err != nil {
		h.UIError.Respond(w, r, err, "Locate failed", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}
