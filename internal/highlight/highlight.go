// Package highlight describes how a drawer is lit on its LED controller: which states
// exist (locate, stock levels, stock count, empty drawers), whether each is enabled, its
// colour and its animation pattern. It has no dependencies so settings, the WLED service
// and the templates can all use it.
package highlight

import (
	"encoding/json"
	"math"
	"regexp"
	"strings"
	"time"
)

// Pattern is how a lit drawer animates.
type Pattern string

const (
	Solid     Pattern = "solid"      // steady
	Blink     Pattern = "blink"      // on/off once per second
	FastBlink Pattern = "fast_blink" // on/off about 2.5 times per second
	Pulse     Pattern = "pulse"      // slow fade in and out
)

// Patterns lists the patterns in the order the settings page offers them.
func Patterns() []Pattern { return []Pattern{Solid, Blink, FastBlink, Pulse} }

// ValidPattern reports whether p is a known pattern.
func ValidPattern(p Pattern) bool {
	for _, k := range Patterns() {
		if p == k {
			return true
		}
	}
	return false
}

// Animated reports whether the pattern changes over time (needs a frame loop).
func (p Pattern) Animated() bool { return p != "" && p != Solid && ValidPattern(p) }

// Level returns the brightness factor (0..1) of the pattern t after it started.
func (p Pattern) Level(t time.Duration) float64 {
	phase := func(period time.Duration) float64 {
		return float64(t%period) / float64(period)
	}
	switch p {
	case Blink:
		if phase(time.Second) < 0.5 {
			return 1
		}
		return 0
	case FastBlink:
		if phase(400*time.Millisecond) < 0.5 {
			return 1
		}
		return 0
	case Pulse:
		return 0.12 + 0.88*(0.5-0.5*math.Cos(2*math.Pi*phase(2*time.Second)))
	default:
		return 1
	}
}

// State is one way a drawer can be lit.
type State struct {
	// Enabled switches the state off: a disabled state lights nothing (or, for the stock
	// level states, falls back to the plain locate colour).
	Enabled bool `json:"enabled"`
	// Color is a #RRGGBB colour. The locate and stock-level states take their colour from
	// the interface colours, so it is only used by the stock count and empty states.
	Color   string  `json:"color,omitempty"`
	Pattern Pattern `json:"pattern"`
}

// Config holds every state.
type Config struct {
	Locate        State `json:"locate"`
	StockOK       State `json:"stock_ok"`
	StockLow      State `json:"stock_low"`
	StockCritical State `json:"stock_critical"`
	CountCurrent  State `json:"count_current"`
	CountOther    State `json:"count_other"`
	Empty         State `json:"empty"`
}

// Default is what every state is until the user changes it: the drawer being counted is
// lit steadily, other drawers holding the same part blink in another colour.
func Default() Config {
	on := func(color string, p Pattern) State { return State{Enabled: true, Color: color, Pattern: p} }
	return Config{
		Locate:        on("", Solid),
		StockOK:       on("", Solid),
		StockLow:      on("", Solid),
		StockCritical: on("", Solid),
		CountCurrent:  on("#3B82F6", Solid),
		CountOther:    on("#EC4899", Blink),
		Empty:         on("#14B8A6", Solid),
	}
}

var hexColor = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

// ValidColor reports whether s is a #RRGGBB colour.
func ValidColor(s string) bool { return hexColor.MatchString(s) }

func (s State) normalized(def State) State {
	if !ValidPattern(s.Pattern) {
		s.Pattern = def.Pattern
	}
	if s.Color != "" && !ValidColor(s.Color) {
		s.Color = def.Color
	}
	if s.Color == "" {
		s.Color = def.Color
	}
	s.Color = strings.ToUpper(s.Color)
	return s
}

// Normalize replaces invalid patterns and colours by their defaults.
func (c Config) Normalize() Config {
	d := Default()
	c.Locate = c.Locate.normalized(d.Locate)
	c.StockOK = c.StockOK.normalized(d.StockOK)
	c.StockLow = c.StockLow.normalized(d.StockLow)
	c.StockCritical = c.StockCritical.normalized(d.StockCritical)
	c.CountCurrent = c.CountCurrent.normalized(d.CountCurrent)
	c.CountOther = c.CountOther.normalized(d.CountOther)
	c.Empty = c.Empty.normalized(d.Empty)
	return c
}

// Parse reads the stored JSON. Empty or unreadable input yields the defaults; states
// missing from the JSON keep their defaults.
func Parse(raw string) Config {
	cfg := Default()
	if strings.TrimSpace(raw) == "" {
		return cfg
	}
	// Decode over the defaults so states missing from the JSON keep them (a missing
	// "enabled" would otherwise read as false for a present-but-partial state).
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return Default()
	}
	return cfg.Normalize()
}

// JSON serialises the configuration for storage.
func (c Config) JSON() string {
	b, err := json.Marshal(c.Normalize())
	if err != nil {
		return ""
	}
	return string(b)
}
