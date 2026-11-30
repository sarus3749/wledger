package pages

import (
	"bytes"
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/tuxedocurly/wledger/internal/auth"
	"github.com/tuxedocurly/wledger/internal/currency"
	"github.com/tuxedocurly/wledger/internal/db"
	"github.com/tuxedocurly/wledger/internal/i18n"
)

func renderCtx(t *testing.T, code string) context.Context {
	t.Helper()
	if err := i18n.Init(); err != nil {
		t.Fatalf("i18n.Init failed: %v", err)
	}
	return currency.WithCode(i18n.WithLocalizer(context.Background(), "en"), code)
}

func TestSettingsPage_CurrencySelector(t *testing.T) {
	ctx := renderCtx(t, "EUR")
	var buf bytes.Buffer
	admin := auth.User{ID: 1, Email: "a@test.com", Role: "admin"}
	if err := Settings(admin, db.Setting{Currency: "EUR"}, nil).Render(ctx, &buf); err != nil {
		t.Fatalf("render settings: %v", err)
	}
	html := buf.String()
	if !strings.Contains(html, `name="currency"`) {
		t.Fatal("settings page must contain the currency selector")
	}
	// Every supported currency is offered, and only the stored one is selected.
	for _, c := range currency.All() {
		if !strings.Contains(html, `value="`+c.Code+`"`) {
			t.Errorf("currency %s missing from selector", c.Code)
		}
	}
	// Only look inside the currency <select>: other selects on the page have selected options too.
	start := strings.Index(html, `name="currency"`)
	end := start + strings.Index(html[start:], "</select>")
	selector := html[start:end]
	if strings.Count(selector, "selected") != 1 || !strings.Contains(selector, `<option value="EUR" selected`) {
		t.Fatalf("exactly EUR should be selected")
	}
}

func TestPartDetail_UsesConfiguredCurrency(t *testing.T) {
	part := db.Part{ID: 1, Name: "MOSFET", UnitCost: sql.NullFloat64{Float64: 2.5, Valid: true}}
	admin := auth.User{ID: 1, Email: "a@test.com", Role: "admin"}

	for code, want := range map[string]string{"EUR": "2.50 €", "USD": "$2.50", "GBP": "£2.50"} {
		var buf bytes.Buffer
		if err := PartDetail(admin, part, nil, nil, nil, nil).Render(renderCtx(t, code), &buf); err != nil {
			t.Fatalf("render part detail: %v", err)
		}
		if !strings.Contains(buf.String(), want) {
			t.Errorf("%s: expected %q in unit cost display", code, want)
		}
	}
}

func TestSettingsPage_TabsPerRole(t *testing.T) {
	render := func(u auth.User) string {
		var buf bytes.Buffer
		if err := Settings(u, db.Setting{Currency: "USD"}, nil).Render(renderCtx(t, "USD"), &buf); err != nil {
			t.Fatalf("render settings: %v", err)
		}
		return buf.String()
	}
	admin := render(auth.User{ID: 1, Email: "a@test.com", Role: "admin"})
	for _, tab := range []string{"general", "led", "users", "account", "backup"} {
		if !strings.Contains(admin, `data-settings-tab="`+tab+`"`) || !strings.Contains(admin, `id="settings-tab-`+tab+`"`) {
			t.Errorf("admin must get the %q tab and its panel", tab)
		}
	}
	// One form saves the General and LED panels, so those two panels sit inside it.
	form := admin[strings.Index(admin, `action="/settings" method="POST"`):]
	if !strings.Contains(form[:200], "data-warn-unsaved") {
		t.Error("the settings form must warn before leaving with unsaved changes")
	}
	if !strings.Contains(form, `name="tab" :value="tab" data-unsaved-ignore`) {
		t.Error("switching tabs is not an edit: the tab field must be ignored by the warning")
	}
	form = form[:strings.Index(form, "</form>")]
	for _, want := range []string{`id="settings-tab-general"`, `id="settings-tab-led"`, `name="currency"`, `name="hl_count_other_pattern"`, `name="color_locate"`, `name="tab"`} {
		if !strings.Contains(form, want) {
			t.Errorf("the settings form must contain %s", want)
		}
	}
	if strings.Contains(form, `id="settings-tab-users"`) || strings.Contains(form, `id="settings-tab-account"`) {
		t.Error("users and account panels carry their own forms and must stay outside the settings form")
	}

	editor := render(auth.User{ID: 2, Email: "e@test.com", Role: "editor"})
	if strings.Contains(editor, `data-settings-tab=`) || strings.Contains(editor, `name="currency"`) {
		t.Error("a non-admin sees no tab strip and none of the admin settings")
	}
	if !strings.Contains(editor, `id="settings-tab-account"`) {
		t.Error("a non-admin still gets the account panel")
	}
}

func TestProjectDetail_BOMUsesPartChooserInsteadOfSelect(t *testing.T) {
	admin := auth.User{ID: 1, Email: "a@test.com", Role: "admin"}
	pid := int64(7)
	view := ProjectDetailView{
		Project: db.Project{ID: 3, Name: "Board"},
		Items:   []ProjectBOMItemView{{ID: 5, Designator: "R1", PartID: &pid, PartName: "Resistor 10k", IsLinked: true}},
	}
	var buf bytes.Buffer
	if err := ProjectDetail(admin, view, 0).Render(renderCtx(t, "USD"), &buf); err != nil {
		t.Fatalf("render project detail: %v", err)
	}
	html := buf.String()
	if strings.Contains(html, `<select name="part_id"`) {
		t.Error("the BOM part must no longer be picked from one giant <select>")
	}
	if strings.Count(html, "data-bom-part-chooser") != 2 {
		t.Errorf("both the add modal and the link modal use the chooser, got %d", strings.Count(html, "data-bom-part-chooser"))
	}
	if !strings.Contains(html, `hx-get="/projects/part-picker"`) || !strings.Contains(html, "Resistor 10k") {
		t.Error("the chooser must search through /projects/part-picker and show the linked part")
	}
}

func TestPartDetail_ShowsSourcingOnlyWhenSet(t *testing.T) {
	admin := auth.User{ID: 1, Email: "a@test.com", Role: "admin"}
	render := func(p db.Part) string {
		var buf bytes.Buffer
		if err := PartDetail(admin, p, nil, nil, nil, nil).Render(renderCtx(t, "EUR"), &buf); err != nil {
			t.Fatalf("render part detail: %v", err)
		}
		return buf.String()
	}
	with := render(db.Part{ID: 1, Name: "R", Sourcing: sql.NullString{String: "Amazon 405-1 · 10/06/2025\n12,99 €", Valid: true}})
	if !strings.Contains(with, "data-part-sourcing") || !strings.Contains(with, "Amazon 405-1") || !strings.Contains(with, "whitespace-pre-line") {
		t.Error("the sourcing information must be shown, keeping its line breaks")
	}
	if strings.Contains(render(db.Part{ID: 1, Name: "R"}), "data-part-sourcing") {
		t.Error("no sourcing block when the field is empty")
	}
}
