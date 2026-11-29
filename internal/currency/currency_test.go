package currency

import (
	"context"
	"testing"
)

func TestFormat(t *testing.T) {
	cases := []struct {
		code   string
		amount float64
		want   string
	}{
		{"USD", 12.5, "$12.50"},
		{"EUR", 12.99, "12.99 €"},
		{"GBP", 0, "£0.00"},
		{"CHF", 3, "CHF 3.00"},
		{"JPY", 1299.4, "¥1299"},
		{"SEK", 10, "10.00 kr"},
		{"eur", 1, "1.00 €"}, // codes are case-insensitive
	}
	for _, tc := range cases {
		if got := Lookup(tc.code).Format(tc.amount); got != tc.want {
			t.Errorf("%s %v: got %q want %q", tc.code, tc.amount, got, tc.want)
		}
	}
}

func TestValidAndFallback(t *testing.T) {
	if !Valid("EUR") || !Valid(" usd ") {
		t.Fatal("EUR and usd should be valid")
	}
	if Valid("XXX") || Valid("") || Valid("$") {
		t.Fatal("unknown codes must be invalid")
	}
	if got := Lookup("XXX").Code; got != Default {
		t.Fatalf("unknown code should fall back to %s, got %s", Default, got)
	}
}

func TestContext(t *testing.T) {
	if got := Format(context.Background(), 5); got != "$5.00" {
		t.Fatalf("default context should render USD, got %q", got)
	}
	ctx := WithCode(context.Background(), "EUR")
	if got := Format(ctx, 5); got != "5.00 €" {
		t.Fatalf("EUR context: got %q", got)
	}
	if got := Symbol(ctx); got != "€" {
		t.Fatalf("symbol: got %q", got)
	}
	// An invalid code never poisons the context.
	if got := Format(WithCode(context.Background(), "nope"), 1); got != "$1.00" {
		t.Fatalf("invalid code should fall back to USD, got %q", got)
	}
}

func TestAllHasUniqueCodes(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range All() {
		if seen[c.Code] {
			t.Fatalf("duplicate currency %s", c.Code)
		}
		seen[c.Code] = true
	}
	if !seen[Default] {
		t.Fatal("default currency must be selectable")
	}
}

func TestFormatValue(t *testing.T) {
	ctx := WithCode(context.Background(), "EUR")
	cases := []struct {
		in   any
		want string
	}{
		{12.5, "12.50 €"},
		{int64(3), "3.00 €"},
		{"4.2", "4.20 €"},
		{[]byte("7"), "7.00 €"},
		{nil, "0.00 €"},
		{struct{}{}, "0.00 €"},
	}
	for _, tc := range cases {
		if got := FormatValue(ctx, tc.in); got != tc.want {
			t.Errorf("FormatValue(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
