package handler

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/tuxedocurly/wledger/internal/auth"
	"github.com/tuxedocurly/wledger/internal/db"
	"github.com/tuxedocurly/wledger/internal/parts"
)

func pickerRouter(h *Handler) http.Handler {
	r := chi.NewRouter()
	r.Get("/parts/picker", h.HandlePartPicker)
	r.Post("/parts/{id}/assign", h.HandlePartAssign)
	return r
}

func getAs(r http.Handler, target string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req = req.WithContext(auth.WithUser(req.Context(), auth.User{ID: 1, Role: "editor"}))
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	return rr
}

func TestHandlePartPicker(t *testing.T) {
	h, dbConn := setupPartTest(t)
	defer dbConn.Close()
	defer cleanupPartTest()
	ctx := context.Background()

	contID, _ := h.Queries.CreateContainer(ctx, db.CreateContainerParams{Name: "Rack"})
	binID, _ := h.Queries.CreateBin(ctx, db.CreateBinParams{Name: "A1", ContainerID: contID})
	otherBin, _ := h.Queries.CreateBin(ctx, db.CreateBinParams{Name: "A2", ContainerID: contID})
	here, _ := h.Parts.CreatePart(ctx, parts.CreatePartRequest{Name: "Resistor kit", PartNumber: "RK-1"})
	_, _ = h.Parts.CreatePart(ctx, parts.CreatePartRequest{Name: "Capacitor"})
	_ = h.Queries.CreatePartAssignment(ctx, db.CreatePartAssignmentParams{PartID: here, BinID: sql.NullInt64{Int64: binID, Valid: true}, Quantity: 6})
	_ = h.Queries.CreatePartAssignment(ctx, db.CreatePartAssignmentParams{PartID: here, BinID: sql.NullInt64{Int64: otherBin, Valid: true}, Quantity: 4})

	r := pickerRouter(h)
	rr := getAs(r, fmt.Sprintf("/parts/picker?bin=%d", binID))
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	body := rr.Body.String()
	for _, want := range []string{"Resistor kit", "Capacitor", "RK-1", fmt.Sprintf(`action="/parts/%d/assign"`, here), fmt.Sprintf(`name="bin_id" value="%d"`, binID), fmt.Sprintf(`name="return_to" value="/parts?bin=%d"`, binID)} {
		if !strings.Contains(body, want) {
			t.Errorf("results are missing %q: %s", want, body)
		}
	}
	// Only stock in THIS bin (6) is reported as already there, not the 4 in the other bin.
	// (The label is the raw key when no test in this run has initialised translations,
	// and the English text when one has.)
	if !regexp.MustCompile(`(AlreadyInThisBin|Already in this drawer): 6`).MatchString(body) {
		t.Errorf("expected the quantity already in this bin (6): %s", body)
	}

	// Search narrows the list.
	rr = getAs(r, fmt.Sprintf("/parts/picker?bin=%d&q=Capacitor", binID))
	if b := rr.Body.String(); !strings.Contains(b, "Capacitor") || strings.Contains(b, "Resistor kit") {
		t.Errorf("a search must filter the list: %s", b)
	}
	// Nothing found.
	rr = getAs(r, fmt.Sprintf("/parts/picker?bin=%d&q=zzzzzz", binID))
	if rr.Code != http.StatusOK || strings.Contains(rr.Body.String(), "<form") {
		t.Errorf("no match must render no add forms (code %d): %s", rr.Code, rr.Body.String())
	}
	for _, bad := range []string{"/parts/picker", "/parts/picker?bin=0", "/parts/picker?bin=abc"} {
		if rr := getAs(r, bad); rr.Code != http.StatusBadRequest {
			t.Errorf("%s: expected 400, got %d", bad, rr.Code)
		}
	}
}

func TestHandlePartAssign_ReturnTo(t *testing.T) {
	h, dbConn := setupPartTest(t)
	defer dbConn.Close()
	defer cleanupPartTest()
	ctx := context.Background()

	contID, _ := h.Queries.CreateContainer(ctx, db.CreateContainerParams{Name: "Rack"})
	binID, _ := h.Queries.CreateBin(ctx, db.CreateBinParams{Name: "A1", ContainerID: contID})
	partID, _ := h.Parts.CreatePart(ctx, parts.CreatePartRequest{Name: "Diode"})
	r := pickerRouter(h)

	post := func(returnTo string) *httptest.ResponseRecorder {
		form := url.Values{"bin_id": {fmt.Sprint(binID)}, "quantity": {"3"}}
		if returnTo != "" {
			form.Set("return_to", returnTo)
		}
		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/parts/%d/assign", partID), strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req = req.WithContext(auth.WithUser(req.Context(), auth.User{ID: 1, Role: "editor"}))
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)
		return rr
	}

	if rr := post(fmt.Sprintf("/parts?bin=%d", binID)); rr.Code != http.StatusSeeOther || rr.Header().Get("Location") != fmt.Sprintf("/parts?bin=%d", binID) {
		t.Fatalf("a bin return_to must be honoured, got %d %q", rr.Code, rr.Header().Get("Location"))
	}
	if lines, _ := h.Queries.GetPartAssignments(ctx, partID); len(lines) != 1 || lines[0].Quantity != 3 {
		t.Fatalf("stock was not added: %+v", lines)
	}
	// Anything else falls back to the part page: it can never be an open redirect.
	for _, evil := range []string{"https://evil.example/", "//evil.example", "/parts?bin=1&x=https://evil", "/settings", "/parts?bin=abc"} {
		rr := post(evil)
		if loc := rr.Header().Get("Location"); loc != fmt.Sprintf("/parts/%d", partID) {
			t.Errorf("return_to %q must be ignored, redirected to %q", evil, loc)
		}
	}
	if rr := post(""); rr.Header().Get("Location") != fmt.Sprintf("/parts/%d", partID) {
		t.Errorf("without return_to the part page is shown, got %q", rr.Header().Get("Location"))
	}
}
