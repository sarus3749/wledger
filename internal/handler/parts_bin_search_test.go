package handler

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/tuxedocurly/wledger/internal/auth"
	"github.com/tuxedocurly/wledger/internal/db"
)

func TestHandlePartsList_BinFilter(t *testing.T) {
	h, dbConn := setupPartTest(t)
	defer dbConn.Close()
	defer cleanupPartTest()

	ctx := context.Background()

	// Setup
	ctrl, _ := h.Queries.CreateController(ctx, db.CreateControllerParams{Name: "C1", IpAddress: "1.2.3.4"})
	cont, _ := h.Queries.CreateContainer(ctx, db.CreateContainerParams{Name: "Cont1", ControllerID: sql.NullInt64{Int64: ctrl.ID, Valid: true}})
	binA, _ := h.Queries.CreateBin(ctx, db.CreateBinParams{Name: "Bin A", ContainerID: cont})
	binB, _ := h.Queries.CreateBin(ctx, db.CreateBinParams{Name: "Bin B", ContainerID: cont})

	// Create Parts
	p1, _ := h.Queries.CreatePart(ctx, db.CreatePartParams{Name: "Part A"})
	p2, _ := h.Queries.CreatePart(ctx, db.CreatePartParams{Name: "Part B"})

	// Assign
	h.Queries.CreatePartAssignment(ctx, db.CreatePartAssignmentParams{PartID: p1, BinID: sql.NullInt64{Int64: binA, Valid: true}, Quantity: 10})
	h.Queries.CreatePartAssignment(ctx, db.CreatePartAssignmentParams{PartID: p2, BinID: sql.NullInt64{Int64: binB, Valid: true}, Quantity: 10})

	// Request with Bin A Filter
	req := httptest.NewRequest("GET", "/parts?bin="+strings.TrimSpace(strconv.FormatInt(binA, 10)), nil)

	// Mock User
	user := auth.User{ID: 1, Email: "admin@test.com", Role: "admin"}
	req = req.WithContext(auth.WithUser(req.Context(), user))

	rr := httptest.NewRecorder()
	h.HandlePartsList(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", rr.Code)
	}

	body := rr.Body.String()
	// Should contain Part A but NOT Part B
	if !strings.Contains(body, "Part A") {
		t.Errorf("expected Part A in response, got body: %s", body)
	}
	if strings.Contains(body, "Part B") {
		t.Error("Part B should not be in response")
	}
}

func TestHandlePartsList_HidesZeroStockUnlessToggled(t *testing.T) {
	h, dbConn := setupPartTest(t)
	defer dbConn.Close()
	defer cleanupPartTest()
	ctx := context.Background()

	cont, _ := h.Queries.CreateContainer(ctx, db.CreateContainerParams{Name: "Cont"})
	bin, _ := h.Queries.CreateBin(ctx, db.CreateBinParams{Name: "Bin", ContainerID: cont})
	inStock, _ := h.Queries.CreatePart(ctx, db.CreatePartParams{Name: "Zebra Stocked"})
	_, _ = h.Queries.CreatePart(ctx, db.CreatePartParams{Name: "Zebra Empty"})
	emptied, _ := h.Queries.CreatePart(ctx, db.CreatePartParams{Name: "Zebra Emptied"})
	_ = h.Queries.CreatePartAssignment(ctx, db.CreatePartAssignmentParams{PartID: inStock, BinID: sql.NullInt64{Int64: bin, Valid: true}, Quantity: 3})
	_ = h.Queries.CreatePartAssignment(ctx, db.CreatePartAssignmentParams{PartID: emptied, BinID: sql.NullInt64{Int64: bin, Valid: true}, Quantity: 0})

	get := func(target string) string {
		req := httptest.NewRequest("GET", target, nil)
		req = req.WithContext(auth.WithUser(req.Context(), auth.User{ID: 1, Email: "a@test.com", Role: "admin"}))
		rr := httptest.NewRecorder()
		h.HandlePartsList(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("%s: expected 200, got %d", target, rr.Code)
		}
		return rr.Body.String()
	}

	for _, target := range []string{"/parts", "/parts?q=Zebra"} {
		body := get(target)
		if !strings.Contains(body, "Zebra Stocked") {
			t.Errorf("%s: the part in stock must be listed", target)
		}
		if strings.Contains(body, "Zebra Empty") || strings.Contains(body, "Zebra Emptied") {
			t.Errorf("%s: parts at zero stock must be hidden by default", target)
		}
		if strings.Contains(body, "data-show-zero checked") || strings.Contains(body, `checked data-show-zero`) {
			t.Errorf("%s: the toggle must be off by default", target)
		}
	}
	for _, target := range []string{"/parts?zero=1", "/parts?q=Zebra&zero=1"} {
		body := get(target)
		for _, want := range []string{"Zebra Stocked", "Zebra Empty", "Zebra Emptied"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: %q must be listed when out-of-stock parts are shown", target, want)
			}
		}
		if !strings.Contains(body, "checked") {
			t.Errorf("%s: the toggle must be on", target)
		}
	}
}
