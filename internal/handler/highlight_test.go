package handler

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/alexedwards/scs/v2"
	"github.com/tuxedocurly/wledger/internal/db"
	"github.com/tuxedocurly/wledger/internal/highlight"
	"github.com/tuxedocurly/wledger/internal/settings"
	"github.com/tuxedocurly/wledger/internal/uierror"
	"github.com/tuxedocurly/wledger/internal/wled"
)

// spyWLED records the highlight requests of the handlers.
type spyWLED struct {
	mu         sync.Mutex
	highlights [][]wled.BinHighlight
	emptyCalls int
}

func (s *spyWLED) LocatePart(context.Context, int64) error       { return nil }
func (s *spyWLED) LocateBin(context.Context, int64, int64) error { return nil }
func (s *spyWLED) GlobalOff(context.Context) error               { return nil }
func (s *spyWLED) Ping(context.Context, string) (bool, error)    { return true, nil }
func (s *spyWLED) LightEmptyBins(context.Context) (int, error) {
	s.mu.Lock()
	s.emptyCalls++
	s.mu.Unlock()
	return 0, nil
}
func (s *spyWLED) HighlightBins(_ context.Context, items []wled.BinHighlight) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.highlights = append(s.highlights, items)
	return len(items), nil
}

func TestStockCount_LightEndpointSendsCurrentAndOtherDrawers(t *testing.T) {
	f := setupStockCount(t)
	spy := &spyWLED{}
	f.h.WLED = spy
	sid := f.start(t, fmt.Sprint(f.rack))

	// The resistor sits in A1 (being counted) and in B1: B1 is an "other" drawer.
	rr := f.do(http.MethodPost, fmt.Sprintf("/stock-count/%d/light?pos=1", sid), nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("light: %d %s", rr.Code, rr.Body.String())
	}
	if len(spy.highlights) != 1 {
		t.Fatalf("expected one highlight request, got %d", len(spy.highlights))
	}
	var current, others []int64
	for _, it := range spy.highlights[0] {
		switch it.Kind {
		case wled.KindCountCurrent:
			current = append(current, it.BinID)
		case wled.KindCountOther:
			others = append(others, it.BinID)
		}
	}
	if len(current) != 1 || current[0] != f.binA {
		t.Errorf("the drawer being counted must be the current one, got %v", current)
	}
	if len(others) == 0 || others[0] != f.binB {
		t.Errorf("the drawer holding the same part must be lit as an other drawer, got %v", others)
	}

	if rr := f.do(http.MethodPost, "/stock-count/abc/light", nil); rr.Code != http.StatusBadRequest {
		t.Errorf("a bad session id must be refused, got %d", rr.Code)
	}
}

func TestStockCount_StepOffersToLightWhenThereIsSomethingToLight(t *testing.T) {
	f := setupStockCount(t)
	sid := f.start(t, fmt.Sprint(f.rack))
	// The fixture's drawers hold the same part twice, so the page offers to light them
	// even though the rack itself has no controller.
	body := f.do(http.MethodGet, fmt.Sprintf("/stock-count/%d", sid), nil).Body.String()
	if !strings.Contains(body, "data-light-trigger") || !strings.Contains(body, fmt.Sprintf("/stock-count/%d/light?pos=1", sid)) {
		t.Errorf("the step must load the highlight when it opens: missing trigger")
	}
}

func TestLightEmptyEndpoint(t *testing.T) {
	f := setupStockCount(t)
	spy := &spyWLED{}
	f.h.WLED = spy
	rr := httptest.NewRecorder()
	f.h.HandleLightEmpty(rr, httptest.NewRequest(http.MethodPost, "/hardware/empty", nil))
	if rr.Code != http.StatusOK || spy.emptyCalls != 1 {
		t.Fatalf("expected 200 and one LightEmptyBins call, got %d / %d", rr.Code, spy.emptyCalls)
	}
}

func TestSettingsUpdate_SavesHighlightStates(t *testing.T) {
	dbConn := openTestDB(t)
	defer dbConn.Close()
	setupTestSchema(t, dbConn)
	s := db.NewStore(dbConn)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	_ = s.InitSettings(context.Background())
	h := &Handler{Logger: logger, Queries: s, Database: dbConn, Session: scs.New(), UIError: uierror.New(logger), Settings: settings.NewService(s)}

	post := func(form url.Values) {
		req := httptest.NewRequest(http.MethodPost, "/settings", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rr := httptest.NewRecorder()
		h.HandleSettingsUpdate(rr, req)
		if rr.Code != http.StatusSeeOther {
			t.Fatalf("settings update: %d %s", rr.Code, rr.Body.String())
		}
	}
	load := func() highlight.Config {
		cur, _ := s.GetSettings(context.Background())
		return highlight.Parse(cur.HighlightJson.String)
	}

	// The page sends every state; unchecked toggles mean "off".
	post(url.Values{
		"highlight_present":         {"1"},
		"locate_color_by_stock":     {"on"},
		"hl_locate_enabled":         {"on"},
		"hl_locate_pattern":         {"pulse"},
		"hl_stock_ok_enabled":       {"on"},
		"hl_stock_ok_pattern":       {"solid"},
		"hl_stock_low_pattern":      {"blink"}, // toggle left off
		"hl_stock_critical_enabled": {"on"},
		"hl_stock_critical_pattern": {"fast_blink"},
		"hl_count_current_enabled":  {"on"},
		"hl_count_current_color":    {"#00ff00"},
		"hl_count_current_pattern":  {"solid"},
		"hl_count_other_enabled":    {"on"},
		"hl_count_other_color":      {"#ff0000"},
		"hl_count_other_pattern":    {"fast_blink"},
		"hl_empty_color":            {"#123456"}, // toggle left off
		"hl_empty_pattern":          {"pulse"},
	})
	got := load()
	if got.Locate.Pattern != highlight.Pulse || got.StockCritical.Pattern != highlight.FastBlink {
		t.Errorf("patterns not saved: %+v", got)
	}
	if got.StockLow.Enabled || got.Empty.Enabled {
		t.Errorf("unchecked toggles must switch the state off: low=%v empty=%v", got.StockLow.Enabled, got.Empty.Enabled)
	}
	if !got.CountCurrent.Enabled || got.CountCurrent.Color != "#00FF00" || got.CountOther.Color != "#FF0000" || got.Empty.Color != "#123456" {
		t.Errorf("colours/enabled not saved: %+v", got)
	}
	if cur, _ := s.GetSettings(context.Background()); !cur.LocateColorByStock.Bool {
		t.Error("the stock-colour switch must be saved")
	}

	// Another form posting here without the marker leaves the lighting untouched.
	post(url.Values{"require_auth": {"on"}, "locate_timeout": {"10"}})
	if again := load(); again != got {
		t.Errorf("a form without the marker must not change the lighting: %+v", again)
	}

	// An invalid pattern or colour never reaches the database.
	post(url.Values{"highlight_present": {"1"}, "hl_count_other_enabled": {"on"}, "hl_count_other_pattern": {"disco"}, "hl_count_other_color": {"red"}})
	if bad := load().CountOther; bad.Pattern != highlight.Blink || bad.Color != "#EC4899" {
		t.Errorf("invalid input must fall back to the defaults, got %+v", bad)
	}
}

func TestSettingsUpdate_RedirectReopensTheSavedTab(t *testing.T) {
	dbConn := openTestDB(t)
	defer dbConn.Close()
	setupTestSchema(t, dbConn)
	s := db.NewStore(dbConn)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	_ = s.InitSettings(context.Background())
	h := &Handler{Logger: logger, Queries: s, Database: dbConn, Session: scs.New(), UIError: uierror.New(logger), Settings: settings.NewService(s)}

	for tab, want := range map[string]string{"led": "/settings?tab=led", "general": "/settings?tab=general", "": "/settings?tab=general", "evil": "/settings?tab=general"} {
		form := url.Values{"require_auth": {"on"}, "locate_timeout": {"10"}, "tab": {tab}}
		req := httptest.NewRequest(http.MethodPost, "/settings", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rr := httptest.NewRecorder()
		h.HandleSettingsUpdate(rr, req)
		if loc := rr.Header().Get("Location"); rr.Code != http.StatusSeeOther || loc != want {
			t.Errorf("tab %q: expected redirect to %q, got %d %q", tab, want, rr.Code, loc)
		}
	}
}

func TestBOMPartPicker_SearchPagingAndStock(t *testing.T) {
	f := setupStockCount(t)
	ctx := context.Background()
	for i := 0; i < 25; i++ {
		if _, err := f.h.Queries.CreatePart(ctx, db.CreatePartParams{Name: fmt.Sprintf("Widget %02d", i)}); err != nil {
			t.Fatalf("create part: %v", err)
		}
	}
	get := func(target string) string {
		rr := httptest.NewRecorder()
		f.h.HandleBOMPartPicker(rr, httptest.NewRequest(http.MethodGet, target, nil))
		if rr.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", target, rr.Code, rr.Body.String())
		}
		return rr.Body.String()
	}

	page1 := get("/projects/part-picker?page=1")
	if strings.Count(page1, "data-bom-part=") != 20 || !strings.Contains(page1, "data-bom-more") || !strings.Contains(page1, "page=2") {
		t.Errorf("page 1 must list 20 parts and offer the next page (rows=%d)", strings.Count(page1, "data-bom-part="))
	}
	page2 := get("/projects/part-picker?page=2")
	if strings.Contains(page2, "data-bom-more") {
		t.Error("the last page must not offer more")
	}
	if rows := strings.Count(page2, "data-bom-part="); rows == 0 || rows >= 20 {
		t.Errorf("page 2 must hold the remaining parts, got %d", rows)
	}
	// Parts with no stock stay selectable (a BOM can need what is not on the shelf), and the
	// fixture's stocked parts show their quantity.
	if !strings.Contains(page1+page2, "Widget 00") || !strings.Contains(page1+page2, "Resistor") {
		t.Error("out-of-stock and stocked parts must both be offered")
	}
	// Selecting a row fills the hidden part_id of the chooser.
	if !strings.Contains(page1, `data-part-name="Widget 00"`) || !strings.Contains(page1, "dataset.partId") {
		t.Error("each row must carry its id and name for the chooser")
	}
	if got := get("/projects/part-picker?q=Capacitor"); strings.Count(got, "data-bom-part=") != 1 || !strings.Contains(got, "Capacitor") {
		t.Errorf("search must narrow the list to the matching part")
	}
	if got := get("/projects/part-picker?q=zzzznomatch"); !strings.Contains(got, "No") && strings.Count(got, "data-bom-part=") != 0 {
		t.Errorf("an empty search must show the empty message")
	}
}
