package dashboard

import (
	"context"
	"database/sql"
	"testing"

	"github.com/tuxedocurly/wledger/internal/db"
)

func TestEnrichContainers_SpansAndHoverContents(t *testing.T) {
	dbConn, err := db.Open("file:dash_enrich_test?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer dbConn.Close()
	if err := db.Migrate(dbConn); err != nil {
		t.Fatalf("migrate db: %v", err)
	}
	store := db.NewStore(dbConn)
	s := NewService(store)
	ctx := context.Background()
	_ = store.InitSettings(ctx)

	contID, _ := store.CreateContainer(ctx, db.CreateContainerParams{Name: "Rack", ControllerID: sql.NullInt64{}})
	wide, _ := store.CreateBin(ctx, db.CreateBinParams{Name: "Wide", ContainerID: contID,
		GridX: sql.NullInt64{Int64: 0, Valid: true}, GridY: sql.NullInt64{Int64: 0, Valid: true}})
	plain, _ := store.CreateBin(ctx, db.CreateBinParams{Name: "Plain", ContainerID: contID,
		GridX: sql.NullInt64{Int64: 2, Valid: true}, GridY: sql.NullInt64{Int64: 0, Valid: true}})
	if err := store.SetBinSpan(ctx, db.SetBinSpanParams{ColSpan: 2, RowSpan: 1, ID: wide}); err != nil {
		t.Fatalf("SetBinSpan: %v", err)
	}
	partA, _ := store.CreatePart(ctx, db.CreatePartParams{Name: "Alpha", ImagePath: sql.NullString{String: "/uploads/images/missing.jpg", Valid: true}})
	partB, _ := store.CreatePart(ctx, db.CreatePartParams{Name: "Beta"})
	for part, qty := range map[int64]int64{partA: 7, partB: 3} {
		_ = store.CreatePartAssignment(ctx, db.CreatePartAssignmentParams{PartID: part, BinID: sql.NullInt64{Int64: wide, Valid: true}, Quantity: qty})
	}
	// An empty assignment (0) must not be listed.
	zero, _ := store.CreatePart(ctx, db.CreatePartParams{Name: "Gone"})
	_ = store.CreatePartAssignment(ctx, db.CreatePartAssignmentParams{PartID: zero, BinID: sql.NullInt64{Int64: plain, Valid: true}, Quantity: 0})

	wallID, _ := s.CreateWall(ctx, "Wall", "")
	if err := s.UpdateWall(ctx, wallID, "Wall", "", []int64{contID}); err != nil {
		t.Fatalf("UpdateWall: %v", err)
	}

	// Option off (default): sizes are filled in, nothing else.
	walls, err := s.GetAllWallsWithContainers(ctx)
	if err != nil || len(walls) != 1 || len(walls[0].Containers) != 1 {
		t.Fatalf("walls = %+v, err %v", walls, err)
	}
	c := walls[0].Containers[0]
	if c.ShowLayout {
		t.Error("the layout option is off by default")
	}
	for _, b := range c.Bins {
		if b.Name == "Wide" {
			if cs, rs := b.Spans(); cs != 2 || rs != 1 {
				t.Errorf("Wide spans = %d x %d, want 2 x 1", cs, rs)
			}
		}
		if len(b.Contents) != 0 {
			t.Errorf("no contents are loaded while the option is off: %+v", b)
		}
	}

	// Option on: layout flag, contents (image falls back to the plain path when no thumbnail exists).
	if _, err := dbConn.Exec(`UPDATE settings SET dashboard_bin_hover = 1 WHERE id = 1`); err != nil {
		t.Fatalf("enable option: %v", err)
	}
	wc, err := s.GetWallWithContainers(ctx, wallID)
	if err != nil || len(wc) != 1 || !wc[0].ShowLayout {
		t.Fatalf("expected the layout flag, got %+v err %v", wc, err)
	}
	for _, b := range wc[0].Bins {
		switch b.Name {
		case "Wide":
			if len(b.Contents) != 2 || b.Contents[0].Name != "Alpha" || b.Contents[0].Quantity != 7 || b.Contents[0].ImagePath != "/uploads/images/missing.jpg" || b.Contents[1].Name != "Beta" {
				t.Errorf("Wide contents (sorted by name) = %+v", b.Contents)
			}
		case "Plain":
			if len(b.Contents) != 0 {
				t.Errorf("a zero-quantity assignment must not be listed: %+v", b.Contents)
			}
		}
	}
}
