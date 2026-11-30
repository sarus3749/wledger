package handler

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/tuxedocurly/wledger/internal/auth"
	"github.com/tuxedocurly/wledger/internal/db"
	"github.com/tuxedocurly/wledger/internal/inventory"
)

type countFixture struct {
	h              *Handler
	r              http.Handler
	lineR, lineC   int64
	lineB          int64
	rack           int64
	binA, binB     int64
	conn           *sql.DB
	cleanup        func()
	partR, partCap int64
}

func setupStockCount(t *testing.T) *countFixture {
	t.Helper()
	h, conn := setupPartTest(t)
	h.Inventory = inventory.NewService(h.Queries, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx := context.Background()
	// The session records who started it (a real user row, as in production).
	if _, err := h.Queries.CreateUser(ctx, db.CreateUserParams{Email: "counter@example.com", Role: "editor"}); err != nil {
		t.Fatalf("create user: %v", err)
	}

	rack, _ := h.Queries.CreateContainer(ctx, db.CreateContainerParams{Name: "Rack A"})
	gx := func(v int64) sql.NullInt64 { return sql.NullInt64{Int64: v, Valid: true} }
	binA, _ := h.Queries.CreateBin(ctx, db.CreateBinParams{Name: "A1", ContainerID: rack, GridX: gx(0), GridY: gx(0)})
	binB, _ := h.Queries.CreateBin(ctx, db.CreateBinParams{Name: "B1", ContainerID: rack, GridX: gx(1), GridY: gx(0)})
	partR, _ := h.Queries.CreatePart(ctx, db.CreatePartParams{Name: "Resistor"})
	partC, _ := h.Queries.CreatePart(ctx, db.CreatePartParams{Name: "Capacitor"})
	assign := func(part, bin, qty int64) int64 {
		_ = h.Queries.CreatePartAssignment(ctx, db.CreatePartAssignmentParams{PartID: part, BinID: sql.NullInt64{Int64: bin, Valid: true}, Quantity: qty})
		id, _ := h.Queries.GetAssignmentID(ctx, db.GetAssignmentIDParams{PartID: part, BinID: sql.NullInt64{Int64: bin, Valid: true}})
		return id
	}
	f := &countFixture{h: h, rack: rack, binA: binA, binB: binB, conn: conn, partR: partR, partCap: partC}
	f.lineR = assign(partR, binA, 10)
	f.lineC = assign(partC, binA, 4)
	f.lineB = assign(partR, binB, 7)

	r := chi.NewRouter()
	r.Get("/stock-count", h.HandleStockCountHome)
	r.Post("/stock-count/start", h.HandleStockCountStart)
	r.Get("/stock-count/{sid}", h.HandleStockCountStep)
	r.Post("/stock-count/{sid}/validate", h.HandleStockCountValidate)
	r.Post("/stock-count/{sid}/skip", h.HandleStockCountSkip)
	r.Post("/stock-count/{sid}/light", h.HandleStockCountLight)
	r.Post("/stock-count/{sid}/finish", h.HandleStockCountFinish)
	r.Get("/stock-count/{sid}/summary", h.HandleStockCountSummary)
	f.r = r
	t.Cleanup(func() { conn.Close(); cleanupPartTest() })
	return f
}

func (f *countFixture) do(method, target string, form url.Values) *httptest.ResponseRecorder {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req := httptest.NewRequest(method, target, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req = req.WithContext(auth.WithUser(req.Context(), auth.User{ID: 1, Role: "editor"}))
	rr := httptest.NewRecorder()
	f.r.ServeHTTP(rr, req)
	return rr
}

func (f *countFixture) qty(t *testing.T, line int64) int64 {
	t.Helper()
	a, err := f.h.Queries.GetAssignment(context.Background(), line)
	if err != nil {
		t.Fatalf("GetAssignment: %v", err)
	}
	return a.Quantity
}

func (f *countFixture) start(t *testing.T, rack string) int64 {
	t.Helper()
	rr := f.do(http.MethodPost, "/stock-count/start", url.Values{"rack_id": {rack}})
	var sid int64
	if _, err := fmt.Sscanf(rr.Header().Get("Location"), "/stock-count/%d", &sid); rr.Code != http.StatusSeeOther || err != nil || sid == 0 {
		t.Fatalf("start: code %d location %q body %s", rr.Code, rr.Header().Get("Location"), rr.Body.String())
	}
	return sid
}

func TestStockCount_HomeAndStart(t *testing.T) {
	f := setupStockCount(t)
	empty, _ := f.h.Queries.CreateContainer(context.Background(), db.CreateContainerParams{Name: "Empty rack"})

	rr := f.do(http.MethodGet, "/stock-count", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("home: %d", rr.Code)
	}
	body := rr.Body.String()
	if !strings.Contains(body, "Rack A") || !strings.Contains(body, `value="all"`) || strings.Contains(body, "Empty rack") {
		t.Errorf("only racks with drawers are offered: %s", body)
	}

	f.start(t, fmt.Sprint(f.rack))
	f.start(t, "all")
	if body := f.do(http.MethodGet, "/stock-count", nil).Body.String(); strings.Count(body, "data-session=") != 2 || !strings.Contains(body, "ResumeStockCount") && !strings.Contains(body, "Resume") {
		t.Errorf("both sessions are listed with a resume link: %s", body)
	}
	for name, form := range map[string]url.Values{
		"bad rack id":       {"rack_id": {"abc"}},
		"zero rack":         {"rack_id": {"0"}},
		"rack without bins": {"rack_id": {fmt.Sprint(empty)}},
	} {
		if rr := f.do(http.MethodPost, "/stock-count/start", form); rr.Code != http.StatusBadRequest {
			t.Errorf("%s: expected 400, got %d", name, rr.Code)
		}
	}
}

func TestStockCount_CountDrawersOneByOne(t *testing.T) {
	f := setupStockCount(t)
	sid := f.start(t, fmt.Sprint(f.rack))

	rr := f.do(http.MethodGet, fmt.Sprintf("/stock-count/%d", sid), nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("step: %d %s", rr.Code, rr.Body.String())
	}
	body := rr.Body.String()
	for _, want := range []string{"A1", "Rack A", fmt.Sprintf(`name="count_%d"`, f.lineR), fmt.Sprintf(`name="count_%d"`, f.lineC), `name="pos" value="1"`, "Capacitor", "Resistor"} {
		if !strings.Contains(body, want) {
			t.Errorf("first drawer is missing %q", want)
		}
	}

	// Resistors are really 12; the capacitor field is emptied, which leaves it unchanged.
	rr = f.do(http.MethodPost, fmt.Sprintf("/stock-count/%d/validate", sid), url.Values{
		"pos": {"1"}, fmt.Sprintf("count_%d", f.lineR): {"12"}, fmt.Sprintf("count_%d", f.lineC): {" "},
	})
	if rr.Code != http.StatusSeeOther || rr.Header().Get("Location") != fmt.Sprintf("/stock-count/%d?pos=2", sid) {
		t.Fatalf("validate must move to the next drawer, got %d %q", rr.Code, rr.Header().Get("Location"))
	}
	if f.qty(t, f.lineR) != 12 || f.qty(t, f.lineC) != 4 {
		t.Errorf("counted 12 replaces 10; the emptied field keeps 4, got %d and %d", f.qty(t, f.lineR), f.qty(t, f.lineC))
	}

	// Invalid input is refused and changes nothing.
	for name, v := range map[string]string{"negative": "-3", "text": "many", "decimal": "2.5"} {
		rr = f.do(http.MethodPost, fmt.Sprintf("/stock-count/%d/validate", sid), url.Values{"pos": {"2"}, fmt.Sprintf("count_%d", f.lineB): {v}})
		if rr.Code != http.StatusBadRequest {
			t.Errorf("%s count: expected 400, got %d", name, rr.Code)
		}
	}
	if f.qty(t, f.lineB) != 7 {
		t.Errorf("a refused submission must not change the stock, got %d", f.qty(t, f.lineB))
	}

	// Last drawer: 0 is a valid count and the session ends on the summary.
	rr = f.do(http.MethodPost, fmt.Sprintf("/stock-count/%d/validate", sid), url.Values{"pos": {"2"}, fmt.Sprintf("count_%d", f.lineB): {"0"}})
	if rr.Header().Get("Location") != fmt.Sprintf("/stock-count/%d/summary", sid) || f.qty(t, f.lineB) != 0 {
		t.Fatalf("the last drawer ends on the summary, got %q (qty %d)", rr.Header().Get("Location"), f.qty(t, f.lineB))
	}

	rr = f.do(http.MethodGet, fmt.Sprintf("/stock-count/%d/summary", sid), nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("summary: %d", rr.Code)
	}
	sum := rr.Body.String()
	if strings.Count(sum, "data-difference") != 2 || !strings.Contains(sum, "+2") || !strings.Contains(sum, "-7") || !strings.Contains(sum, "Rack A / B1") {
		t.Errorf("the summary lists both differences (+2 resistors, -7 resistors in B1): %s", sum)
	}
	if !strings.Contains(sum, `data-stat="done">2<`) || !strings.Contains(sum, `data-stat="differences">2<`) {
		t.Errorf("the summary totals are wrong: %s", sum)
	}

	// A finished session redirects to its summary instead of offering drawers.
	if rr := f.do(http.MethodGet, fmt.Sprintf("/stock-count/%d", sid), nil); rr.Header().Get("Location") != fmt.Sprintf("/stock-count/%d/summary", sid) {
		t.Errorf("a finished session shows its summary, got %d %q", rr.Code, rr.Header().Get("Location"))
	}
	rr = f.do(http.MethodPost, fmt.Sprintf("/stock-count/%d/validate", sid), url.Values{"pos": {"1"}, fmt.Sprintf("count_%d", f.lineR): {"99"}})
	if rr.Header().Get("Location") != fmt.Sprintf("/stock-count/%d/summary", sid) || f.qty(t, f.lineR) != 12 {
		t.Errorf("a finished session cannot change stock (qty %d)", f.qty(t, f.lineR))
	}
}

func TestStockCount_SkipFinishAndGuards(t *testing.T) {
	f := setupStockCount(t)
	sid := f.start(t, fmt.Sprint(f.rack))

	rr := f.do(http.MethodPost, fmt.Sprintf("/stock-count/%d/skip", sid), url.Values{"pos": {"1"}})
	if rr.Header().Get("Location") != fmt.Sprintf("/stock-count/%d?pos=2", sid) || f.qty(t, f.lineR) != 10 {
		t.Fatalf("skip moves on without touching stock, got %q qty %d", rr.Header().Get("Location"), f.qty(t, f.lineR))
	}
	rr = f.do(http.MethodPost, fmt.Sprintf("/stock-count/%d/finish", sid), nil)
	if rr.Header().Get("Location") != fmt.Sprintf("/stock-count/%d/summary", sid) {
		t.Fatalf("finish shows the summary, got %q", rr.Header().Get("Location"))
	}
	sum := f.do(http.MethodGet, fmt.Sprintf("/stock-count/%d/summary", sid), nil).Body.String()
	if strings.Count(sum, "data-uncounted") != 2 || !strings.Contains(sum, `data-stat="skipped">1<`) || !strings.Contains(sum, `data-stat="pending">1<`) {
		t.Errorf("one skipped and one never reached drawer are reported: %s", sum)
	}
	if !strings.Contains(sum, "NoDifferences") && !strings.Contains(sum, "No difference") {
		t.Errorf("no counted drawer means no differences: %s", sum)
	}

	for name, c := range map[string]struct {
		method, target string
		form           url.Values
		want           int
	}{
		"unknown session step":   {http.MethodGet, "/stock-count/9999", nil, http.StatusNotFound},
		"bad session id":         {http.MethodGet, "/stock-count/abc", nil, http.StatusBadRequest},
		"bad position":           {http.MethodGet, fmt.Sprintf("/stock-count/%d?pos=abc", sid), nil, http.StatusBadRequest},
		"unknown summary":        {http.MethodGet, "/stock-count/9999/summary", nil, http.StatusNotFound},
		"validate without pos":   {http.MethodPost, fmt.Sprintf("/stock-count/%d/validate", sid), url.Values{}, http.StatusBadRequest},
		"skip without pos":       {http.MethodPost, fmt.Sprintf("/stock-count/%d/skip", sid), url.Values{}, http.StatusBadRequest},
		"finish unknown session": {http.MethodPost, "/stock-count/9999/finish", nil, http.StatusNotFound},
	} {
		if rr := f.do(c.method, c.target, c.form); rr.Code != c.want {
			t.Errorf("%s: expected %d, got %d", name, c.want, rr.Code)
		}
	}
	live := f.start(t, fmt.Sprint(f.rack))
	if rr := f.do(http.MethodGet, fmt.Sprintf("/stock-count/%d?pos=9", live), nil); rr.Code != http.StatusNotFound {
		t.Errorf("a position outside the plan: expected 404, got %d", rr.Code)
	}
}

func TestStockCount_StepShowsRackMapOtherDrawersAndLocates(t *testing.T) {
	f := setupStockCount(t)
	sid := f.start(t, fmt.Sprint(f.rack))

	// A standalone rack has no controller: the map and the other drawers are still shown.
	body := f.do(http.MethodGet, fmt.Sprintf("/stock-count/%d", sid), nil).Body.String()
	for _, want := range []string{"data-rack-map", "data-current-bin", "data-has-part", "data-other-bins", "B1"} {
		if !strings.Contains(body, want) {
			t.Errorf("standalone step is missing %q", want)
		}
	}
	if strings.Contains(body, "/locate?bin_id=") {
		t.Error("a rack without a controller must not try to light a drawer")
	}

	// With a controller the drawer is lit as soon as the page loads.
	ctrl, err := f.h.Queries.CreateController(context.Background(), db.CreateControllerParams{Name: "Ctl", IpAddress: "10.0.0.9"})
	if err != nil {
		t.Fatalf("create controller: %v", err)
	}
	if err := f.h.Queries.UpdateContainerController(context.Background(), db.UpdateContainerControllerParams{
		ID: f.rack, ControllerID: sql.NullInt64{Int64: ctrl.ID, Valid: true},
	}); err != nil {
		t.Fatalf("attach controller: %v", err)
	}
	body = f.do(http.MethodGet, fmt.Sprintf("/stock-count/%d", sid), nil).Body.String()
	want := fmt.Sprintf("/stock-count/%d/light?pos=1", sid)
	if !strings.Contains(body, want) || !strings.Contains(body, `hx-trigger="load`) {
		t.Errorf("step must light the drawers on load (%s)", want)
	}
}
