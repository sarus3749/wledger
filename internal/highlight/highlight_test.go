package highlight

import (
	"testing"
	"time"
)

func TestParse_DefaultsAndPartialInput(t *testing.T) {
	if got := Parse(""); got != Default() {
		t.Fatalf("empty input must give the defaults, got %+v", got)
	}
	if got := Parse("not json"); got != Default() {
		t.Fatalf("garbage must give the defaults, got %+v", got)
	}
	got := Parse(`{"count_other":{"enabled":false,"pattern":"pulse","color":"#112233"}}`)
	if got.CountOther.Enabled || got.CountOther.Pattern != Pulse || got.CountOther.Color != "#112233" {
		t.Fatalf("count_other not read: %+v", got.CountOther)
	}
	if !got.CountCurrent.Enabled || got.CountCurrent.Pattern != Solid || got.Empty.Color != "#14B8A6" {
		t.Fatalf("states missing from the JSON must keep their defaults: %+v", got)
	}
}

func TestNormalize_ReplacesInvalidValues(t *testing.T) {
	c := Default()
	c.CountCurrent = State{Enabled: true, Color: "blue", Pattern: "disco"}
	got := c.Normalize().CountCurrent
	if got.Pattern != Solid || got.Color != "#3B82F6" {
		t.Fatalf("invalid pattern/colour must fall back to the defaults, got %+v", got)
	}
	if rt := Parse(c.JSON()); rt != c.Normalize() {
		t.Fatalf("JSON round trip changed the config: %+v vs %+v", rt, c.Normalize())
	}
}

func TestLevel(t *testing.T) {
	ms := time.Millisecond
	if Solid.Level(123*ms) != 1 || Solid.Animated() {
		t.Fatal("solid is steady")
	}
	if Blink.Level(100*ms) != 1 || Blink.Level(700*ms) != 0 || Blink.Level(1100*ms) != 1 {
		t.Fatal("blink is on for the first half second of each second")
	}
	if FastBlink.Level(100*ms) != 1 || FastBlink.Level(300*ms) != 0 {
		t.Fatal("fast blink alternates every 200ms")
	}
	lo, hi := Pulse.Level(0), Pulse.Level(time.Second)
	if lo >= hi || lo < 0.1 || hi > 1.0001 {
		t.Fatalf("pulse must fade between a dim level and full brightness, got %v %v", lo, hi)
	}
	if !Blink.Animated() || !Pulse.Animated() || Pattern("x").Animated() {
		t.Fatal("Animated misreports")
	}
}
