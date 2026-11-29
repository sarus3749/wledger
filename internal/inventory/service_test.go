package inventory

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/tuxedocurly/wledger/internal/db"
)

type fixture struct {
	svc      Service
	store    db.Store
	conn     *sql.DB
	rack     int64
	otherRck int64
	a1, b1   int64 // bins of rack, reading order: a1 then b1
	c1       int64 // bin of the other rack
	pR, pC   int64 // parts
	lineR    int64 // assignment of pR in a1
	lineC    int64 // assignment of pC in a1
	lineB    int64 // assignment of pR in b1
}

func setup(t *testing.T, name string) *fixture {
	t.Helper()
	conn, err := db.Open("file:" + name + "?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	if err := db.Migrate(conn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	store := db.NewStore(conn)
	ctx := context.Background()
	f := &fixture{svc: NewService(store, slog.New(slog.NewTextHandler(io.Discard, nil))), store: store, conn: conn}

	f.rack, _ = store.CreateContainer(ctx, db.CreateContainerParams{Name: "Rack A"})
	f.otherRck, _ = store.CreateContainer(ctx, db.CreateContainerParams{Name: "Rack B"})
	pos := func(x, y int64) (sql.NullInt64, sql.NullInt64) {
		return sql.NullInt64{Int64: x, Valid: true}, sql.NullInt64{Int64: y, Valid: true}
	}
	// Created in the "wrong" order on purpose: the plan must follow reading order, not ids.
	x, y := pos(1, 0)
	f.b1, _ = store.CreateBin(ctx, db.CreateBinParams{Name: "B1", ContainerID: f.rack, GridX: x, GridY: y})
	x, y = pos(0, 0)
	f.a1, _ = store.CreateBin(ctx, db.CreateBinParams{Name: "A1", ContainerID: f.rack, GridX: x, GridY: y})
	x, y = pos(0, 0)
	f.c1, _ = store.CreateBin(ctx, db.CreateBinParams{Name: "C1", ContainerID: f.otherRck, GridX: x, GridY: y})

	f.pR, _ = store.CreatePart(ctx, db.CreatePartParams{Name: "Resistor"})
	f.pC, _ = store.CreatePart(ctx, db.CreatePartParams{Name: "Capacitor"})
	assign := func(part, bin, qty int64) int64 {
		_ = store.CreatePartAssignment(ctx, db.CreatePartAssignmentParams{PartID: part, BinID: sql.NullInt64{Int64: bin, Valid: true}, Quantity: qty})
		id, _ := store.GetAssignmentID(ctx, db.GetAssignmentIDParams{PartID: part, BinID: sql.NullInt64{Int64: bin, Valid: true}})
		return id
	}
	f.lineR = assign(f.pR, f.a1, 10)
	f.lineC = assign(f.pC, f.a1, 4)
	f.lineB = assign(f.pR, f.b1, 7)
	assign(f.pC, f.c1, 3)
	return f
}

func (f *fixture) qty(t *testing.T, line int64) int64 {
	t.Helper()
	a, err := f.store.GetAssignment(context.Background(), line)
	if err != nil {
		t.Fatalf("GetAssignment: %v", err)
	}
	return a.Quantity
}

func TestStart_PlansBinsInReadingOrder(t *testing.T) {
	f := setup(t, "inv_start")
	ctx := context.Background()

	rackID := f.rack
	sid, err := f.svc.Start(ctx, 0, &rackID)
	if err != nil {
		t.Fatalf("Start rack: %v", err)
	}
	bins, _ := f.store.GetInventorySessionBins(ctx, sid)
	if len(bins) != 2 || bins[0].BinName != "A1" || bins[0].Position != 1 || bins[1].BinName != "B1" || bins[1].Position != 2 {
		t.Fatalf("plan must follow the rack's reading order (A1, B1), got %+v", bins)
	}
	if bins[0].ContainerName != "Rack A" || bins[0].Status != "pending" {
		t.Errorf("unexpected plan row: %+v", bins[0])
	}
	if s, _ := f.store.GetInventorySession(ctx, sid); s.ScopeName != "Rack A" || !s.ScopeContainerID.Valid {
		t.Errorf("scope = %+v", s)
	}

	all, err := f.svc.Start(ctx, 0, nil)
	if err != nil {
		t.Fatalf("Start all: %v", err)
	}
	if bins, _ = f.store.GetInventorySessionBins(ctx, all); len(bins) != 3 || bins[0].ContainerName != "Rack A" || bins[2].ContainerName != "Rack B" {
		t.Fatalf("all racks: bins must be grouped by rack name, got %+v", bins)
	}

	empty, _ := f.store.CreateContainer(ctx, db.CreateContainerParams{Name: "Empty rack"})
	if _, err := f.svc.Start(ctx, 0, &empty); !errors.Is(err, ErrNoBins) {
		t.Errorf("a rack without bins: expected ErrNoBins, got %v", err)
	}
	missing := int64(9999)
	if _, err := f.svc.Start(ctx, 0, &missing); err == nil {
		t.Error("an unknown rack must be refused")
	}
}

func TestValidate_ReplacesStockAndWalksOn(t *testing.T) {
	f := setup(t, "inv_validate")
	ctx := context.Background()
	rackID := f.rack
	sid, _ := f.svc.Start(ctx, 0, &rackID)

	step, err := f.svc.Step(ctx, sid, nil)
	if err != nil {
		t.Fatalf("Step: %v", err)
	}
	if step.Bin.BinName != "A1" || step.Position != 1 || step.Total != 2 || step.PrevPos != nil || step.NextPos == nil || *step.NextPos != 2 {
		t.Fatalf("first step = %+v", step)
	}
	if len(step.Lines) != 2 || step.Lines[0].PartName != "Capacitor" || step.Lines[0].Expected != 4 || step.Lines[1].PartName != "Resistor" || step.Lines[1].Expected != 10 {
		t.Fatalf("lines (sorted by part name) = %+v", step.Lines)
	}

	// Resistors: really 12 (was 10). Capacitors: line not submitted, so left as it is.
	next, err := f.svc.Validate(ctx, sid, 1, map[int64]int64{f.lineR: 12})
	if err != nil || next == nil || *next != 2 {
		t.Fatalf("Validate = %v, %v; want next position 2", next, err)
	}
	if got := f.qty(t, f.lineR); got != 12 {
		t.Errorf("the counted quantity must replace the stock, got %d", got)
	}
	if got := f.qty(t, f.lineC); got != 4 {
		t.Errorf("a line that was not submitted must be unchanged, got %d", got)
	}
	var audits int
	_ = f.conn.QueryRow(`SELECT COUNT(*) FROM audit_logs WHERE action_type = 'STOCK_COUNT'`).Scan(&audits)
	if audits != 1 {
		t.Errorf("only the changed line is audited, got %d STOCK_COUNT entries", audits)
	}
	counts, _ := f.store.ListInventoryCounts(ctx, sid)
	if len(counts) != 2 {
		t.Fatalf("every line of the bin is recorded, got %+v", counts)
	}
	for _, c := range counts {
		if c.PartName == "Resistor" && (c.Expected != 10 || c.Counted != 12) {
			t.Errorf("resistor count = %+v", c)
		}
		if c.PartName == "Capacitor" && (c.Expected != 4 || c.Counted != 4) {
			t.Errorf("capacitor count = %+v", c)
		}
	}

	// Step 2 shows the next bin, with a way back.
	step, _ = f.svc.Step(ctx, sid, nil)
	if step.Bin.BinName != "B1" || step.Done != 1 || step.PrevPos == nil || *step.PrevPos != 1 {
		t.Fatalf("second step = %+v", step)
	}
	if step.NextPos != nil {
		t.Errorf("B1 is the last pending drawer, so there is no next one (got %d)", *step.NextPos)
	}
	// Going back and counting bin 1 again replaces its counts rather than duplicating them.
	pos1 := 1
	if back, err := f.svc.Step(ctx, sid, &pos1); err != nil || back.Lines[1].Expected != 12 {
		t.Fatalf("going back shows the updated stock, got %+v err %v", back, err)
	}
	if _, err := f.svc.Validate(ctx, sid, 1, map[int64]int64{f.lineR: 12, f.lineC: 5}); err != nil {
		t.Fatalf("revalidate: %v", err)
	}
	if counts, _ = f.store.ListInventoryCounts(ctx, sid); len(counts) != 2 {
		t.Errorf("recounting a bin must replace its counts, got %d rows", len(counts))
	}

	// Last bin completes the session.
	next, err = f.svc.Validate(ctx, sid, 2, map[int64]int64{f.lineB: 0})
	if err != nil || next != nil {
		t.Fatalf("the last bin returns no next position, got %v err %v", next, err)
	}
	if got := f.qty(t, f.lineB); got != 0 {
		t.Errorf("a counted 0 sets the stock to 0, got %d", got)
	}
	if _, err := f.svc.Step(ctx, sid, nil); !errors.Is(err, ErrSessionFinished) {
		t.Errorf("a finished session has nothing to count, got %v", err)
	}
	if _, err := f.svc.Validate(ctx, sid, 2, map[int64]int64{f.lineB: 9}); !errors.Is(err, ErrSessionFinished) {
		t.Errorf("a finished session is read-only, got %v", err)
	}
	if got := f.qty(t, f.lineB); got != 0 {
		t.Errorf("a refused validation must not touch the stock, got %d", got)
	}

	sum, err := f.svc.Summary(ctx, sid)
	if err != nil {
		t.Fatalf("Summary: %v", err)
	}
	if !sum.Session.FinishedAt.Valid || sum.BinsDone != 2 || sum.BinsSkipped != 0 || sum.BinsPending != 0 {
		t.Errorf("summary totals = %+v", sum)
	}
	// Resistor +2, Capacitor +1 (second pass), Resistor in B1 -7.
	if len(sum.Discrepancies) != 3 {
		t.Errorf("discrepancies = %+v", sum.Discrepancies)
	}
}

func TestValidate_RejectsNegativeCountsAtomically(t *testing.T) {
	f := setup(t, "inv_negative")
	ctx := context.Background()
	rackID := f.rack
	sid, _ := f.svc.Start(ctx, 0, &rackID)

	_, err := f.svc.Validate(ctx, sid, 1, map[int64]int64{f.lineR: 50, f.lineC: -1})
	if !errors.Is(err, ErrInvalidCount) {
		t.Fatalf("expected ErrInvalidCount, got %v", err)
	}
	if f.qty(t, f.lineR) != 10 || f.qty(t, f.lineC) != 4 {
		t.Error("a rejected submission must not change any line")
	}
	if counts, _ := f.store.ListInventoryCounts(ctx, sid); len(counts) != 0 {
		t.Errorf("nothing is recorded for a rejected submission: %+v", counts)
	}
	bins, _ := f.store.GetInventorySessionBins(ctx, sid)
	if bins[0].Status != "pending" {
		t.Errorf("the bin stays pending, got %q", bins[0].Status)
	}
	if _, err := f.svc.Validate(ctx, sid, 99, nil); !errors.Is(err, ErrBinNotInSession) {
		t.Errorf("an unknown position: expected ErrBinNotInSession, got %v", err)
	}
}

func TestSkipAndFinish(t *testing.T) {
	f := setup(t, "inv_skip")
	ctx := context.Background()
	rackID := f.rack
	sid, _ := f.svc.Start(ctx, 0, &rackID)

	next, err := f.svc.Skip(ctx, sid, 1)
	if err != nil || next == nil || *next != 2 {
		t.Fatalf("Skip = %v, %v", next, err)
	}
	if f.qty(t, f.lineR) != 10 {
		t.Error("skipping must not touch the stock")
	}
	next, err = f.svc.Skip(ctx, sid, 2)
	if err != nil || next != nil {
		t.Fatalf("skipping the last pending bin completes the session, got %v err %v", next, err)
	}
	sum, _ := f.svc.Summary(ctx, sid)
	if !sum.Session.FinishedAt.Valid || sum.BinsSkipped != 2 || sum.BinsDone != 0 || len(sum.Counts) != 0 {
		t.Errorf("summary = %+v", sum)
	}

	// Finishing early leaves pending bins as they are.
	sid2, _ := f.svc.Start(ctx, 0, &rackID)
	if _, err := f.svc.Validate(ctx, sid2, 1, map[int64]int64{f.lineR: 11}); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if err := f.svc.Finish(ctx, sid2); err != nil {
		t.Fatalf("Finish: %v", err)
	}
	if sum, _ = f.svc.Summary(ctx, sid2); !sum.Session.FinishedAt.Valid || sum.BinsPending != 1 || sum.BinsDone != 1 {
		t.Errorf("early finish summary = %+v", sum)
	}
	if err := f.svc.Finish(ctx, 9999); err == nil {
		t.Error("finishing an unknown session must fail")
	}

	list, err := f.svc.ListSessions(ctx, 10)
	if err != nil || len(list) != 2 || list[0].ID != sid2 {
		t.Fatalf("sessions (newest first) = %+v err %v", list, err)
	}
	if list[0].TotalBins != 2 || list[0].DoneBins != 1 || list[0].Discrepancies != 1 {
		t.Errorf("session counters = %+v", list[0])
	}
}
