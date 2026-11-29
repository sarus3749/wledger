package stock

import (
	"context"
	"database/sql"
	"testing"

	"github.com/tuxedocurly/wledger/internal/db"
)

func TestSetQuantity(t *testing.T) {
	conn, err := db.Open("file:set_quantity_test?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer conn.Close()
	if err := db.Migrate(conn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	store := db.NewStore(conn)
	ctx := context.Background()

	cont, _ := store.CreateContainer(ctx, db.CreateContainerParams{Name: "Rack"})
	bin, _ := store.CreateBin(ctx, db.CreateBinParams{Name: "A1", ContainerID: cont})
	part, _ := store.CreatePart(ctx, db.CreatePartParams{Name: "Diode"})
	_ = store.CreatePartAssignment(ctx, db.CreatePartAssignmentParams{PartID: part, BinID: sql.NullInt64{Int64: bin, Valid: true}, Quantity: 8})
	line, _ := store.GetAssignmentID(ctx, db.GetAssignmentIDParams{PartID: part, BinID: sql.NullInt64{Int64: bin, Valid: true}})
	audits := func() int {
		var n int
		_ = conn.QueryRow(`SELECT COUNT(*) FROM audit_logs WHERE action_type = 'STOCK_COUNT'`).Scan(&n)
		return n
	}

	before, err := SetQuantity(ctx, store, line, 11)
	if err != nil || before != 8 {
		t.Fatalf("SetQuantity = %d, %v; want 8, nil", before, err)
	}
	if got, _ := store.GetAssignment(ctx, line); got.Quantity != 11 {
		t.Errorf("quantity = %d, want 11", got.Quantity)
	}
	if audits() != 1 {
		t.Errorf("a change writes one STOCK_COUNT audit entry, got %d", audits())
	}

	// Setting the same value is a no-op and leaves no audit noise.
	if before, err = SetQuantity(ctx, store, line, 11); err != nil || before != 11 || audits() != 1 {
		t.Errorf("an unchanged count must not be audited (before %d, err %v, audits %d)", before, err, audits())
	}
	// 0 is a valid count.
	if _, err := SetQuantity(ctx, store, line, 0); err != nil {
		t.Errorf("zero is valid: %v", err)
	}
	if got, _ := store.GetAssignment(ctx, line); got.Quantity != 0 {
		t.Errorf("quantity = %d, want 0", got.Quantity)
	}
	if _, err := SetQuantity(ctx, store, line, -1); err == nil {
		t.Error("a negative quantity must be refused")
	}
	if _, err := SetQuantity(ctx, store, 99999, 3); err == nil {
		t.Error("an unknown stock line must be refused")
	}
	if got, _ := store.GetAssignment(ctx, line); got.Quantity != 0 {
		t.Errorf("refused calls must not change the stock, got %d", got.Quantity)
	}
}
