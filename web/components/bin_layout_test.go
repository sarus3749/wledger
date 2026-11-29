package components

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/tuxedocurly/wledger/internal/auth"
	"github.com/tuxedocurly/wledger/internal/i18n"
)

func testCtx(t *testing.T) context.Context {
	t.Helper()
	if err := i18n.Init(); err != nil {
		t.Fatalf("i18n.Init failed: %v", err)
	}
	return i18n.WithLocalizer(context.Background(), "en")
}

func TestDashboardBin_StyleCoversItsCells(t *testing.T) {
	single := DashboardBin{ID: 1, Name: "A", GridX: 1, GridY: 2}
	got := single.GetStyle()
	for _, want := range []string{
		"grid-column: 2 / span 1; grid-row: 3 / span 1;",
		"width: calc(var(--bin-size, 3rem) * 1 + 0.375rem * 0);",
		"height: calc(var(--bin-size, 3rem) * 1 + 0.375rem * 0);",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("a one-cell bin style %q is missing %q", got, want)
		}
	}
	wide := DashboardBin{ID: 2, Name: "W", GridX: 0, GridY: 4, ColSpan: 4, RowSpan: 2}
	got = wide.GetStyle()
	for _, want := range []string{
		"grid-column: 1 / span 4; grid-row: 5 / span 2;",
		"width: calc(var(--bin-size, 3rem) * 4 + 0.375rem * 3);",
		"height: calc(var(--bin-size, 3rem) * 2 + 0.375rem * 1);",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("style %q is missing %q", got, want)
		}
	}
	if cs, rs := (DashboardBin{ColSpan: -2}).Spans(); cs != 1 || rs != 1 {
		t.Errorf("invalid spans fall back to one cell, got %dx%d", cs, rs)
	}
}

func TestDashboardContainerCard_LayoutOption(t *testing.T) {
	ctx := testCtx(t)
	bins := []DashboardBin{
		{ID: 1, Name: "A1", GridX: 0, GridY: 0, ColSpan: 2, RowSpan: 1, Contents: []DashboardBinContent{
			{PartID: 9, Name: "Resistor kit", ImagePath: "/uploads/images/part_1_thumb.jpg", Quantity: 12},
		}},
		{ID: 2, Name: "A2", GridX: 2, GridY: 0},
	}
	render := func(show bool) string {
		var buf bytes.Buffer
		c := DashboardContainer{ID: 7, Name: "Rack", IsStandalone: true, Bins: bins, ShowLayout: show}
		if err := DashboardContainerCard(c).Render(ctx, &buf); err != nil {
			t.Fatalf("render: %v", err)
		}
		return buf.String()
	}

	off := render(false)
	if strings.Contains(off, "data-rack-layout") || strings.Contains(off, "data-bin-hover") || strings.Contains(off, "Resistor kit") {
		t.Error("with the option off the card shows no inline layout and embeds no contents")
	}
	// The preview dialog (opened by clicking the card) still draws the bins, now with their size.
	if !strings.Contains(off, "grid-column: 1 / span 2;") {
		t.Error("the preview dialog must honour the bin's size")
	}
	if strings.Contains(off, "--bin-size: 2rem") {
		t.Error("the preview dialog keeps full-size cells")
	}

	on := render(true)
	for _, want := range []string{
		"data-rack-layout", "--bin-size: 2rem", "data-bin-hover", "<template data-bin-contents>",
		"Resistor kit", "×12", "/uploads/images/part_1_thumb.jpg", "This drawer is empty.",
		`href="/parts?bin=1"`, `href="/parts?bin=2"`,
	} {
		if !strings.Contains(on, want) {
			t.Errorf("layout view is missing %q", want)
		}
	}
	// An empty drawer says so; one with parts lists them (the empty drawer is the second bin).
	if strings.Count(on, "<template data-bin-contents>") != 4 { // inline layout + preview dialog, two bins each
		t.Errorf("expected contents templates for both bins in both grids, got %d", strings.Count(on, "<template data-bin-contents>"))
	}
}

func TestPartSearchBar_AddExistingPartOnlyInABin(t *testing.T) {
	ctx := testCtx(t)
	render := func(canWrite bool, f PartSearchFilters) string {
		var buf bytes.Buffer
		if err := PartSearchBar("", canWrite, f).Render(ctx, &buf); err != nil {
			t.Fatalf("render: %v", err)
		}
		return buf.String()
	}

	inBin := render(true, PartSearchFilters{Bin: "42"})
	for _, want := range []string{`id="add-existing-part-btn"`, `id="add_existing_modal"`, `hx-get="/parts/picker?bin=42"`, "Add Part"} {
		if !strings.Contains(inBin, want) {
			t.Errorf("a bin's list must offer %q", want)
		}
	}
	if !strings.Contains(render(true, PartSearchFilters{BinID: "7"}), `hx-get="/parts/picker?bin=7"`) {
		t.Error("the bin_id filter also counts as a bin")
	}
	for name, html := range map[string]string{
		"no filter":     render(true, PartSearchFilters{}),
		"tag filter":    render(true, PartSearchFilters{Tag: "mcu"}),
		"invalid bin":   render(true, PartSearchFilters{Bin: "abc"}),
		"viewer in bin": render(false, PartSearchFilters{Bin: "42"}),
		"zero bin":      render(true, PartSearchFilters{Bin: "0"}),
	} {
		if strings.Contains(html, "add_existing_modal") || strings.Contains(html, "add-existing-part-btn") {
			t.Errorf("%s: the add-existing controls must not appear", name)
		}
	}
}

func TestPartPickerResults(t *testing.T) {
	ctx := testCtx(t)
	var buf bytes.Buffer
	items := []PartPickerItem{
		{ID: 5, Name: "Diode", PartNumber: "1N4148", ImagePath: "/uploads/images/d_thumb.jpg", TotalStock: 40, InThisBin: 15},
		{ID: 6, Name: "Plain part"},
	}
	if err := PartPickerResults(items, 3).Render(ctx, &buf); err != nil {
		t.Fatalf("render: %v", err)
	}
	html := buf.String()
	for _, want := range []string{`action="/parts/5/assign"`, `action="/parts/6/assign"`, `name="return_to" value="/parts?bin=3"`, "1N4148", "Already in this drawer: 15", `min="1"`} {
		if !strings.Contains(html, want) {
			t.Errorf("picker is missing %q", want)
		}
	}
	if strings.Count(html, "Already in this drawer") != 1 {
		t.Error("only a part that is already in the bin gets the note")
	}
	buf.Reset()
	_ = PartPickerResults(nil, 3).Render(ctx, &buf)
	if strings.Contains(buf.String(), "<form") || !strings.Contains(buf.String(), "No parts found") {
		t.Errorf("an empty result shows a message and no form: %s", buf.String())
	}
}

func TestNavLinks_StockCountOnlyForEditors(t *testing.T) {
	ctx := testCtx(t)
	render := func(role string) string {
		var buf bytes.Buffer
		if err := NavLinks(auth.User{ID: 1, Role: role}).Render(ctx, &buf); err != nil {
			t.Fatalf("render: %v", err)
		}
		return buf.String()
	}
	if html := render("editor"); !strings.Contains(html, `href="/stock-count"`) || !strings.Contains(html, "Stock count") {
		t.Error("editors see the stock count entry")
	}
	if html := render("admin"); !strings.Contains(html, `href="/stock-count"`) {
		t.Error("admins see the stock count entry")
	}
	if html := render("viewer"); strings.Contains(html, "/stock-count") {
		t.Error("viewers cannot count stock, so they get no entry")
	}
}
