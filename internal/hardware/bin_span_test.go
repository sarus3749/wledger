package hardware

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestSaveStandaloneGrid_PersistsBinSpans(t *testing.T) {
	svc, _, _ := setupIsolatedTest(t, "hw_spans", nil)
	ctx := context.Background()
	contID, err := svc.CreateStandaloneContainer(ctx, "Rack", 4, 4)
	if err != nil {
		t.Fatalf("CreateStandaloneContainer: %v", err)
	}
	cfg := `[{"id":` + jsonInt(contID) + `,"name":"Rack","segment_id":0,"config":{"type":"grid","rows":4,"cols":4}}]`
	// A is 2 wide, B is 2 tall, C is 2x2, D keeps the default (fields omitted, as old clients send).
	bins := `[
	 {"container_index":0,"x":0,"y":0,"led_index":null,"width":1,"name":"A","col_span":2,"row_span":1},
	 {"container_index":0,"x":2,"y":0,"led_index":null,"width":1,"name":"B","col_span":1,"row_span":2},
	 {"container_index":0,"x":0,"y":2,"led_index":null,"width":1,"name":"C","col_span":2,"row_span":2},
	 {"container_index":0,"x":3,"y":3,"led_index":null,"width":1,"name":"D"}]`
	if _, err := svc.SaveStandaloneGrid(ctx, contID, bins, cfg); err != nil {
		t.Fatalf("SaveStandaloneGrid: %v", err)
	}

	got := map[string][2]int64{}
	saved, _ := svc.GetBinsByContainer(ctx, contID)
	for _, b := range saved {
		got[b.Name] = [2]int64{b.ColSpan, b.RowSpan}
	}
	want := map[string][2]int64{"A": {2, 1}, "B": {1, 2}, "C": {2, 2}, "D": {1, 1}}
	for name, w := range want {
		if got[name] != w {
			t.Errorf("bin %s spans = %v, want %v (all: %v)", name, got[name], w, got)
		}
	}

	// Saving again with new sizes updates the existing bins in place.
	bins2 := `[{"container_index":0,"x":0,"y":0,"led_index":null,"width":1,"name":"A","col_span":1,"row_span":3}]`
	if _, err := svc.SaveStandaloneGrid(ctx, contID, bins2, cfg); err != nil {
		t.Fatalf("second save: %v", err)
	}
	saved, _ = svc.GetBinsByContainer(ctx, contID)
	if len(saved) != 1 || saved[0].ColSpan != 1 || saved[0].RowSpan != 3 {
		t.Errorf("update must change the spans in place, got %+v", saved)
	}
}

func TestSaveStandaloneGrid_RejectsOverlappingBins(t *testing.T) {
	svc, _, _ := setupIsolatedTest(t, "hw_overlap", nil)
	ctx := context.Background()
	contID, _ := svc.CreateStandaloneContainer(ctx, "Rack", 2, 3)
	cfg := `[{"id":` + jsonInt(contID) + `,"name":"Rack","segment_id":0,"config":{"type":"grid","rows":2,"cols":3}}]`
	good := `[{"container_index":0,"x":0,"y":0,"led_index":null,"width":1,"name":"A","col_span":1,"row_span":1}]`
	if _, err := svc.SaveStandaloneGrid(ctx, contID, good, cfg); err != nil {
		t.Fatalf("setup save: %v", err)
	}

	// A is 2 wide, so B at x=1 sits under it.
	overlap := `[{"container_index":0,"x":0,"y":0,"led_index":null,"width":1,"name":"A","col_span":2,"row_span":1},
	              {"container_index":0,"x":1,"y":0,"led_index":null,"width":1,"name":"B"}]`
	_, err := svc.SaveStandaloneGrid(ctx, contID, overlap, cfg)
	if !errors.Is(err, ErrBinOverlap) {
		t.Fatalf("expected ErrBinOverlap, got %v", err)
	}
	if !strings.Contains(err.Error(), `"A"`) || !strings.Contains(err.Error(), `"B"`) {
		t.Errorf("the error should name both bins: %v", err)
	}
	// The rejected save is atomic: the previous layout is untouched.
	saved, _ := svc.GetBinsByContainer(ctx, contID)
	if len(saved) != 1 || saved[0].Name != "A" || saved[0].ColSpan != 1 {
		t.Errorf("a rejected save must not change anything, got %+v", saved)
	}
}

func TestValidateBinSpans_AndSanitize(t *testing.T) {
	if err := validateBinSpans(nil); err != nil {
		t.Fatalf("no bins is valid: %v", err)
	}
	adjacent := []binInJSON{{X: 0, Y: 0, ColSpan: 2, RowSpan: 2, Name: "A"}, {X: 2, Y: 0, ColSpan: 1, RowSpan: 1, Name: "B"}, {X: 0, Y: 2, Name: "C"}}
	if err := validateBinSpans(adjacent); err != nil {
		t.Errorf("touching bins do not overlap: %v", err)
	}
	if err := validateBinSpans([]binInJSON{{X: 0, Y: 0, ColSpan: 2, RowSpan: 2, Name: "A"}, {X: 1, Y: 1, Name: "B"}}); !errors.Is(err, ErrBinOverlap) {
		t.Errorf("a bin inside another's area must be rejected, got %v", err)
	}
	if err := validateBinSpans([]binInJSON{{X: 0, Y: 0, Name: "A"}, {X: 0, Y: 0, Name: "B"}}); !errors.Is(err, ErrBinOverlap) {
		t.Errorf("two bins on the same cell must be rejected, got %v", err)
	}

	got := sanitizeContainerBins([]binInJSON{{ColSpan: 0, RowSpan: -3}, {ColSpan: 500, RowSpan: 2}}, false)
	if got[0].ColSpan != 1 || got[0].RowSpan != 1 || got[1].ColSpan != maxBinSpan || got[1].RowSpan != 2 {
		t.Errorf("spans must be clamped to 1..%d, got %+v", maxBinSpan, got)
	}
	xy := sanitizeContainerBins([]binInJSON{{ColSpan: 3, RowSpan: 3, Width: 4}}, true)
	if xy[0].ColSpan != 1 || xy[0].RowSpan != 1 || xy[0].Width != 1 {
		t.Errorf("crosshair (xy) bins are always a single cell, got %+v", xy)
	}
}
