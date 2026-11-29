// Package currency provides the list of selectable currencies, the instance-wide
// currency carried in the request context, and amount formatting for templates.
package currency

import (
	"context"
	"fmt"
	"strings"
)

// Default is used when no currency has been configured (matches the historical "$" display).
const Default = "USD"

// Currency describes how amounts are rendered for an ISO 4217 code.
type Currency struct {
	Code     string
	Symbol   string
	Decimals int
	// SymbolAfter renders "12.99 €" instead of "€12.99".
	SymbolAfter bool
	// Spaced inserts a space between the symbol and the amount (e.g. "CHF 12.99").
	Spaced bool
}

var supported = []Currency{
	{Code: "USD", Symbol: "$", Decimals: 2},
	{Code: "EUR", Symbol: "€", Decimals: 2, SymbolAfter: true},
	{Code: "GBP", Symbol: "£", Decimals: 2},
	{Code: "CHF", Symbol: "CHF", Decimals: 2, Spaced: true},
	{Code: "CAD", Symbol: "CA$", Decimals: 2},
	{Code: "AUD", Symbol: "A$", Decimals: 2},
	{Code: "NZD", Symbol: "NZ$", Decimals: 2},
	{Code: "JPY", Symbol: "¥", Decimals: 0},
	{Code: "CNY", Symbol: "CN¥", Decimals: 2},
	{Code: "KRW", Symbol: "₩", Decimals: 0},
	{Code: "INR", Symbol: "₹", Decimals: 2},
	{Code: "BRL", Symbol: "R$", Decimals: 2, Spaced: true},
	{Code: "MXN", Symbol: "MX$", Decimals: 2},
	{Code: "SEK", Symbol: "kr", Decimals: 2, SymbolAfter: true, Spaced: true},
	{Code: "NOK", Symbol: "kr", Decimals: 2, SymbolAfter: true, Spaced: true},
	{Code: "DKK", Symbol: "kr", Decimals: 2, SymbolAfter: true, Spaced: true},
	{Code: "PLN", Symbol: "zł", Decimals: 2, SymbolAfter: true, Spaced: true},
	{Code: "CZK", Symbol: "Kč", Decimals: 2, SymbolAfter: true, Spaced: true},
	{Code: "RUB", Symbol: "₽", Decimals: 2, SymbolAfter: true, Spaced: true},
}

// All returns the selectable currencies in display order.
func All() []Currency {
	out := make([]Currency, len(supported))
	copy(out, supported)
	return out
}

// Normalize upper-cases and trims a code.
func Normalize(code string) string {
	return strings.ToUpper(strings.TrimSpace(code))
}

// Lookup returns the currency for a code. Unknown or empty codes fall back to Default.
func Lookup(code string) Currency {
	code = Normalize(code)
	for _, c := range supported {
		if c.Code == code {
			return c
		}
	}
	return supported[0]
}

// Valid reports whether code is one of the supported currencies.
func Valid(code string) bool {
	code = Normalize(code)
	for _, c := range supported {
		if c.Code == code {
			return true
		}
	}
	return false
}

// Format renders amount using the currency's symbol and decimals.
func (c Currency) Format(amount float64) string {
	num := fmt.Sprintf("%.*f", c.Decimals, amount)
	sep := ""
	if c.Spaced || c.SymbolAfter {
		sep = " "
	}
	if c.SymbolAfter {
		return num + sep + c.Symbol
	}
	return c.Symbol + sep + num
}

type contextKey struct{}

// WithCode attaches the configured currency code to ctx.
func WithCode(ctx context.Context, code string) context.Context {
	if !Valid(code) {
		code = Default
	}
	return context.WithValue(ctx, contextKey{}, Normalize(code))
}

// FromContext returns the configured currency (Default when none is attached).
func FromContext(ctx context.Context) Currency {
	if code, ok := ctx.Value(contextKey{}).(string); ok {
		return Lookup(code)
	}
	return Lookup(Default)
}

// Format renders amount in the currency attached to ctx.
func Format(ctx context.Context, amount float64) string {
	return FromContext(ctx).Format(amount)
}

// Symbol returns the symbol of the currency attached to ctx.
func Symbol(ctx context.Context) string {
	return FromContext(ctx).Symbol
}

// FormatValue renders a loosely typed numeric value (as returned by SQL aggregates)
// in the currency attached to ctx. Unknown or nil values render as zero.
func FormatValue(ctx context.Context, v any) string {
	var amount float64
	switch n := v.(type) {
	case float64:
		amount = n
	case float32:
		amount = float64(n)
	case int64:
		amount = float64(n)
	case int:
		amount = float64(n)
	case string:
		_, _ = fmt.Sscanf(n, "%g", &amount)
	case []byte:
		_, _ = fmt.Sscanf(string(n), "%g", &amount)
	}
	return Format(ctx, amount)
}
