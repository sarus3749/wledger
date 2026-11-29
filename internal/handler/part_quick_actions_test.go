package handler

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/tuxedocurly/wledger/internal/auth"
	"github.com/tuxedocurly/wledger/internal/db"
	"github.com/tuxedocurly/wledger/internal/parts"
)

func quickActionRouter(h *Handler) http.Handler {
	r := chi.NewRouter()
	r.Post("/parts/{id}/duplicate", h.HandlePartDuplicate)
	r.Post("/parts/{id}/quick_stock", h.HandleQuickStockAdjust)
	return r
}

func postAs(r http.Handler, role, target string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, target, nil)
	req = req.WithContext(auth.WithUser(req.Context(), auth.User{ID: 1, Role: role}))
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	return rr
}

func TestHandlePartDuplicate(t *testing.T) {
	h, dbConn := setupPartTest(t)
	defer dbConn.Close()
	defer cleanupPartTest()
	ctx := context.Background()

	id, err := h.Parts.CreatePart(ctx, parts.CreatePartRequest{Name: "ESP32", Tags: []string{"mcu"}, BarcodeData: "B-1"})
	if err != nil {
		t.Fatalf("CreatePart: %v", err)
	}
	contID, _ := h.Queries.CreateContainer(ctx, db.CreateContainerParams{Name: "Rack"})
	binID, _ := h.Queries.CreateBin(ctx, db.CreateBinParams{Name: "A1", ContainerID: contID})
	_ = h.Queries.CreatePartAssignment(ctx, db.CreatePartAssignmentParams{PartID: id, BinID: sql.NullInt64{Int64: binID, Valid: true}, Quantity: 4})

	r := quickActionRouter(h)
	rr := postAs(r, "editor", fmt.Sprintf("/parts/%d/duplicate", id))
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("expected 303, got %d: %s", rr.Code, rr.Body.String())
	}
	loc := rr.Header().Get("Location")
	var newID int64
	if _, err := fmt.Sscanf(loc, "/parts/%d/edit", &newID); err != nil || newID == id || newID == 0 {
		t.Fatalf("expected a redirect to the new part's edit page, got %q", loc)
	}
	dup, err := h.Queries.GetPart(ctx, newID)
	if err != nil || !strings.HasPrefix(dup.Name, "ESP32") || dup.Name == "ESP32" {
		t.Fatalf("duplicate = %+v, err %v", dup, err)
	}
	if stock, _ := h.Queries.GetPartAssignments(ctx, newID); len(stock) != 1 || stock[0].Quantity != 4 {
		t.Fatalf("the stock must be copied, got %+v", stock)
	}

	// Duplicating twice works (the barcode is not copied, so there is no unique clash).
	if rr := postAs(r, "editor", fmt.Sprintf("/parts/%d/duplicate", id)); rr.Code != http.StatusSeeOther {
		t.Fatalf("second duplicate expected 303, got %d", rr.Code)
	}
	if rr := postAs(r, "editor", "/parts/99999/duplicate"); rr.Code != http.StatusNotFound {
		t.Fatalf("missing part expected 404, got %d", rr.Code)
	}
	if rr := postAs(r, "editor", "/parts/abc/duplicate"); rr.Code != http.StatusBadRequest {
		t.Fatalf("invalid id expected 400, got %d", rr.Code)
	}
}

func TestHandleQuickStockAdjust(t *testing.T) {
	h, dbConn := setupPartTest(t)
	defer dbConn.Close()
	defer cleanupPartTest()
	ctx := context.Background()

	partID, _ := h.Queries.CreatePart(ctx, db.CreatePartParams{
		Name:              "Resistor",
		ReorderLevel:      sql.NullInt64{Int64: 10, Valid: true},
		MinStockThreshold: sql.NullInt64{Int64: 3, Valid: true},
	})
	otherID, _ := h.Queries.CreatePart(ctx, db.CreatePartParams{Name: "Other"})
	contID, _ := h.Queries.CreateContainer(ctx, db.CreateContainerParams{Name: "Rack"})
	binA, _ := h.Queries.CreateBin(ctx, db.CreateBinParams{Name: "A1", ContainerID: contID})
	binB, _ := h.Queries.CreateBin(ctx, db.CreateBinParams{Name: "A2", ContainerID: contID})
	assign := func(part, bin, qty int64) int64 {
		_ = h.Queries.CreatePartAssignment(ctx, db.CreatePartAssignmentParams{PartID: part, BinID: sql.NullInt64{Int64: bin, Valid: true}, Quantity: qty})
		id, _ := h.Queries.GetAssignmentID(ctx, db.GetAssignmentIDParams{PartID: part, BinID: sql.NullInt64{Int64: bin, Valid: true}})
		return id
	}
	lineA := assign(partID, binA, 8)
	foreign := assign(otherID, binB, 1)

	r := quickActionRouter(h)
	url := func(part, line int64, delta string) string {
		return fmt.Sprintf("/parts/%d/quick_stock?assignment_id=%d&delta=%s", part, line, delta)
	}

	// +1: 8 -> 9, still between critical (3) and low (10): "low".
	rr := postAs(r, "editor", url(partID, lineA, "1"))
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	body := rr.Body.String()
	if !strings.Contains(body, fmt.Sprintf(`id="qs-%d"`, partID)) || !strings.Contains(body, "Stock: 9") || !strings.Contains(body, `data-stock-status="low"`) {
		t.Fatalf("unexpected fragment: %s", body)
	}
	if !strings.Contains(body, "hx-post") {
		t.Fatal("an editor must get the +/- buttons")
	}

	// -20 is accepted, clamps at 0 and the status turns critical; "-" is then disabled.
	rr = postAs(r, "editor", url(partID, lineA, "-20"))
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	body = rr.Body.String()
	if !strings.Contains(body, "Stock: 0") || !strings.Contains(body, `data-stock-status="critical"`) || !strings.Contains(body, "disabled") {
		t.Fatalf("expected an empty, critical stock with the minus disabled: %s", body)
	}

	// Guard rails.
	for name, target := range map[string]string{
		"another part's line": url(partID, foreign, "1"),
		"unknown line":        url(partID, 99999, "1"),
	} {
		if rr := postAs(r, "editor", target); rr.Code != http.StatusNotFound {
			t.Errorf("%s: expected 404, got %d", name, rr.Code)
		}
	}
	for name, target := range map[string]string{
		"zero delta":    url(partID, lineA, "0"),
		"huge delta":    url(partID, lineA, "5000"),
		"text delta":    url(partID, lineA, "abc"),
		"no assignment": fmt.Sprintf("/parts/%d/quick_stock?delta=1", partID),
		"bad part id":   "/parts/abc/quick_stock?assignment_id=1&delta=1",
	} {
		if rr := postAs(r, "editor", target); rr.Code != http.StatusBadRequest {
			t.Errorf("%s: expected 400, got %d", name, rr.Code)
		}
	}
	if line, _ := h.Queries.GetAssignment(ctx, foreign); line.Quantity != 1 {
		t.Errorf("a rejected request must not change another part's stock, got %d", line.Quantity)
	}

	// A viewer only sees the number: no buttons.
	rr = postAs(r, "viewer", url(partID, lineA, "1"))
	if rr.Code != http.StatusOK || strings.Contains(rr.Body.String(), "hx-post") {
		t.Errorf("viewer fragment must have no controls (code %d): %s", rr.Code, rr.Body.String())
	}

	// Several bins: a menu lists every stock line.
	lineB := assign(partID, binB, 5)
	rr = postAs(r, "editor", url(partID, lineB, "1"))
	body = rr.Body.String()
	for _, want := range []string{fmt.Sprintf(`data-assignment="%d"`, lineA), fmt.Sprintf(`data-assignment="%d"`, lineB), "A1", "A2"} {
		if !strings.Contains(body, want) {
			t.Errorf("multi-bin menu is missing %q: %s", want, body)
		}
	}
}
