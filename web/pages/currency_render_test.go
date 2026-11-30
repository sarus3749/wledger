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
