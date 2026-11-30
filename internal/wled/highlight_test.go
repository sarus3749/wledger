package wled

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tuxedocurly/wledger/internal/db"
	"github.com/tuxedocurly/wledger/internal/highlight"
)

type hlRack struct {
	rec  *recordedState
	srv  *httptest.Server
	ctrl db.CreateControllerRow
	cont int64
}

func newHLRack(t *testing.T, store db.Store, name string) *hlRack {
	t.Helper()
	rec := &recordedState{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/json/state" {
			body, _ := io.ReadAll(r.Body)
			var payload map[string]any
			_ = json.Unmarshal(body, &payload)
			rec.record(string(body), payload)
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	host, portStr, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	portNum, _ := strconv.ParseInt(portStr, 10, 64)
	ctx := context.Background()
	ctrl, err := store.CreateController(ctx, db.CreateControllerParams{Name: name, IpAddress: host, Port: sql.NullInt64{Int64: portNum, Valid: true}})
	if err != nil {
		t.Fatalf("create controller: %v", err)
	}
	cont, err := store.CreateContainer(ctx, db.CreateContainerParams{Name: name + " rack", ControllerID: sql.NullInt64{Int64: ctrl.ID, Valid: true}})
	if err != nil {
		t.Fatalf("create container: %v", err)
	}
	return &hlRack{rec: rec, srv: srv, ctrl: ctrl, cont: cont}
}

func (r *hlRack) bin(t *testing.T, store db.Store, name string, led int64) int64 {
	t.Helper()
	id, err := store.CreateBin(context.Background(), db.CreateBinParams{
		Name: name, ContainerID: r.cont,
		LedIndex: sql.NullInt64{Int64: led, Valid: true}, Width: sql.NullInt64{Int64: 1, Valid: true},
	})
	if err != nil {
		t.Fatalf("create bin: %v", err)
	}
	return id
}

func setHighlight(t *testing.T, store db.Store, cfg highlight.Config) {
	t.Helper()
	if err := store.UpdateGeneralSettings(context.Background(), db.UpdateGeneralSettingsParams{
		HighlightJson: sql.NullString{String: cfg.JSON(), Valid: true},
	}); err != nil {
		t.Fatalf("save highlight config: %v", err)
	}
}

func lastRaw(r *recordedState) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.raws) == 0 {
		return ""
	}
	return r.raws[len(r.raws)-1]
}

func TestHighlightBins_CurrentSteadyOthersBlinkAcrossRacks(t *testing.T) {
	store, _ := setupWLEDTestDB(t, "wled_highlight_bins")
	ctx := context.Background()
	rackA := newHLRack(t, store, "A")
	rackB := newHLRack(t, store, "B")
	current := rackA.bin(t, store, "A1", 0)
	sameA := rackA.bin(t, store, "A2", 4)
	sameB := rackB.bin(t, store, "B1", 7)

	svc := NewService(store, NewClient(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	n, err := svc.HighlightBins(ctx, []BinHighlight{
		{BinID: current, Kind: KindCountCurrent},
		{BinID: sameA, Kind: KindCountOther},
		{BinID: sameB, Kind: KindCountOther},
	})
	if err != nil || n != 3 {
		t.Fatalf("HighlightBins = %d, %v; want 3 drawers lit", n, err)
	}

	// Defaults: current steady blue [59,130,246]; others blinking pink [236,72,153], on any rack.
	rawA := rackA.rec.raws[1]
	if !strings.Contains(rawA, ",0,1,[59,130,246]") || !strings.Contains(rawA, ",4,5,[236,72,153]") {
		t.Errorf("rack A first frame must show the current drawer and the other drawer: %s", rawA)
	}
	if !strings.Contains(rackB.rec.raws[1], ",7,8,[236,72,153]") {
		t.Errorf("the other rack must light its drawer too: %s", rackB.rec.raws[1])
	}

	// The blink turns the other drawers off within a second while the current one stays lit.
	deadline := time.Now().Add(2500 * time.Millisecond)
	sawOff, sawOn := false, false
	for time.Now().Before(deadline) && !(sawOff && sawOn) {
		time.Sleep(100 * time.Millisecond)
		rackA.rec.mu.Lock()
		raws := append([]string(nil), rackA.rec.raws[2:]...)
		rackA.rec.mu.Unlock()
		sawOff, sawOn = false, false
		for _, raw := range raws {
			if !strings.Contains(raw, ",0,1,[59,130,246]") {
				t.Fatalf("the current drawer must stay steady in every frame: %s", raw)
			}
			if strings.Contains(raw, ",4,5,[0,0,0]") {
				sawOff = true
			}
			if strings.Contains(raw, ",4,5,[236,72,153]") {
				sawOn = true
			}
		}
	}
	if !sawOff || !sawOn {
		t.Errorf("the other drawer must blink (on seen=%v, off seen=%v)", sawOn, sawOff)
	}

	// A highlight that only concerns rack A releases rack B.
	before := len(rackB.rec.snapshot())
	if _, err := svc.HighlightBins(ctx, []BinHighlight{{BinID: current, Kind: KindCountCurrent}}); err != nil {
		t.Fatalf("second HighlightBins: %v", err)
	}
	if len(rackB.rec.snapshot()) <= before {
		t.Error("controller B must be turned off when the new highlight no longer includes it")
	}
}

func TestHighlightBins_DisabledKindAndCustomPattern(t *testing.T) {
	store, _ := setupWLEDTestDB(t, "wled_highlight_disabled")
	ctx := context.Background()
	rack := newHLRack(t, store, "A")
	current := rack.bin(t, store, "A1", 0)
	other := rack.bin(t, store, "A2", 4)

	cfg := highlight.Default()
	cfg.CountOther.Enabled = false
	cfg.CountCurrent.Color = "#00FF00"
	cfg.CountCurrent.Pattern = highlight.Solid
	setHighlight(t, store, cfg)

	svc := NewService(store, NewClient(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	n, err := svc.HighlightBins(ctx, []BinHighlight{{BinID: current, Kind: KindCountCurrent}, {BinID: other, Kind: KindCountOther}})
	if err != nil || n != 1 {
		t.Fatalf("HighlightBins = %d, %v; want only the current drawer", n, err)
	}
	raw := rack.rec.raws[1]
	if !strings.Contains(raw, ",0,1,[0,255,0]") || strings.Contains(raw, ",4,5,") {
		t.Errorf("custom colour on the current drawer and nothing for the disabled kind: %s", raw)
	}
	time.Sleep(600 * time.Millisecond)
	if got := len(rack.rec.snapshot()); got != 2 {
		t.Errorf("a steady highlight must not start a frame loop, got %d payloads", got)
	}
}

func TestLightEmptyBins_OnlyDrawersWithoutStock(t *testing.T) {
	store, _ := setupWLEDTestDB(t, "wled_light_empty")
	ctx := context.Background()
	rack := newHLRack(t, store, "A")
	full := rack.bin(t, store, "full", 0)
	empty := rack.bin(t, store, "empty", 2)
	zero := rack.bin(t, store, "zero", 4)
	part, _ := store.CreatePart(ctx, db.CreatePartParams{Name: "P"})
	_ = store.CreatePartAssignment(ctx, db.CreatePartAssignmentParams{PartID: part, BinID: sql.NullInt64{Int64: full, Valid: true}, Quantity: 5})
	_ = store.CreatePartAssignment(ctx, db.CreatePartAssignmentParams{PartID: part, BinID: sql.NullInt64{Int64: zero, Valid: true}, Quantity: 0})
	_ = empty

	svc := NewService(store, NewClient(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	n, err := svc.LightEmptyBins(ctx)
	if err != nil || n != 2 {
		t.Fatalf("LightEmptyBins = %d, %v; want the 2 drawers without stock", n, err)
	}
	raw := rack.rec.raws[1]
	if !strings.Contains(raw, ",2,3,[20,184,166]") || !strings.Contains(raw, ",4,5,[20,184,166]") || strings.Contains(raw, ",0,1,[") {
		t.Errorf("only the empty drawers must be lit in the empty colour: %s", raw)
	}
}

func TestLocatePart_StockLevelCanBeDisabledAndAnimated(t *testing.T) {
	store, _ := setupWLEDTestDB(t, "wled_stock_style")
	ctx := context.Background()
	rack := newHLRack(t, store, "A")
	low := rack.bin(t, store, "low", 0)
	_ = store.UpdateColors(ctx, db.UpdateColorsParams{
		ColorLocate:   sql.NullString{String: "#0000FF", Valid: true},
		ColorStockLow: sql.NullString{String: "#445566", Valid: true},
	})
	_ = store.UpdateGeneralSettings(ctx, db.UpdateGeneralSettingsParams{LocateColorByStock: sql.NullBool{Bool: true, Valid: true}})
	part, _ := store.CreatePart(ctx, db.CreatePartParams{Name: "P", ReorderLevel: sql.NullInt64{Int64: 10, Valid: true}, MinStockThreshold: sql.NullInt64{Int64: 2, Valid: true}})
	_ = store.CreatePartAssignment(ctx, db.CreatePartAssignmentParams{PartID: part, BinID: sql.NullInt64{Int64: low, Valid: true}, Quantity: 5})
	svc := NewService(store, NewClient(), slog.New(slog.NewTextHandler(io.Discard, nil)))

	if err := svc.LocatePart(ctx, part); err != nil {
		t.Fatalf("LocatePart: %v", err)
	}
	if raw := lastRaw(rack.rec); !strings.Contains(raw, "[68,85,102]") {
		t.Fatalf("low stock must use the low colour by default: %s", raw)
	}

	cfg := highlight.Default()
	cfg.StockLow.Enabled = false
	setHighlight(t, store, cfg)
	if err := svc.LocatePart(ctx, part); err != nil {
		t.Fatalf("LocatePart: %v", err)
	}
	if raw := lastRaw(rack.rec); !strings.Contains(raw, ",0,1,[0,0,255]") {
		t.Errorf("with the low-stock state off the drawer must use the plain locate colour: %s", raw)
	}
}
