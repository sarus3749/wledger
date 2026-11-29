package parts

import (
	"bytes"
	"context"
	"database/sql"
	"log/slog"
	"mime/multipart"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/tuxedocurly/wledger/internal/config"
	"github.com/tuxedocurly/wledger/internal/db"
	"github.com/tuxedocurly/wledger/internal/documents"
	"github.com/tuxedocurly/wledger/internal/images"
	"github.com/tuxedocurly/wledger/internal/tags"
)

func TestDuplicatePart_CopiesEverything(t *testing.T) {
	database, s, dbCleanup := setupTestDB(t)
	defer dbCleanup()
	_ = os.RemoveAll("./app")
	defer os.RemoveAll("./app")
	if err := images.Init(); err != nil {
		t.Fatalf("images.Init failed: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	svc := NewService(database, s, logger, tags.NewService(database, s), documents.NewService(s, logger))
	ctx := context.Background()

	srcID, err := svc.CreatePart(ctx, CreatePartRequest{
		Name:              "MOSFET IRLZ44N",
		Description:       "N-channel",
		PartNumber:        "IRLZ44N",
		Manufacturer:      "Infineon",
		Supplier:          "Amazon",
		BarcodeData:       "BARCODE-UNIQUE",
		UnitCost:          0.6,
		ReorderLevel:      10,
		MinStockThreshold: 3,
		Tags:              []string{"mosfet", "power"},
		Links:             []LinkDTO{{URL: "https://example.com/irlz44n", Label: "Datasheet page"}},
		Image: &DocUpload{
			File:   nopMultipartFile{bytes.NewReader(encodeTestJPEG(t))},
			Header: &multipart.FileHeader{Filename: "cover.jpg"},
		},
		Documents: []DocUpload{{
			File:   nopMultipartFile{bytes.NewReader([]byte("datasheet text"))},
			Header: &multipart.FileHeader{Filename: "notes.txt"},
		}},
	})
	if err != nil {
		t.Fatalf("CreatePart: %v", err)
	}
	contID, _ := s.CreateContainer(ctx, db.CreateContainerParams{Name: "Rack"})
	binA, _ := s.CreateBin(ctx, db.CreateBinParams{Name: "A1", ContainerID: contID})
	binB, _ := s.CreateBin(ctx, db.CreateBinParams{Name: "A2", ContainerID: contID})
	for bin, qty := range map[int64]int64{binA: 20, binB: 5} {
		if err := s.CreatePartAssignment(ctx, db.CreatePartAssignmentParams{PartID: srcID, BinID: sql.NullInt64{Int64: bin, Valid: true}, Quantity: qty}); err != nil {
			t.Fatalf("seed stock: %v", err)
		}
	}
	// Orphaned stock (bin deleted) has no location, so it must not be copied.
	_ = s.CreatePartAssignment(ctx, db.CreatePartAssignmentParams{PartID: srcID, BinID: sql.NullInt64{}, Quantity: 7})

	newID, err := svc.DuplicatePart(ctx, srcID, "(copy)")
	if err != nil {
		t.Fatalf("DuplicatePart: %v", err)
	}
	if newID == srcID {
		t.Fatal("the duplicate must be a new part")
	}

	src, _ := s.GetPart(ctx, srcID)
	dup, err := s.GetPart(ctx, newID)
	if err != nil {
		t.Fatalf("GetPart duplicate: %v", err)
	}
	if dup.Name != "MOSFET IRLZ44N (copy)" {
		t.Errorf("name = %q", dup.Name)
	}
	if dup.BarcodeData.Valid {
		t.Errorf("barcode is unique and must not be copied, got %q", dup.BarcodeData.String)
	}
	if dup.PartNumber != src.PartNumber || dup.Manufacturer != src.Manufacturer || dup.Supplier != src.Supplier ||
		dup.UnitCost != src.UnitCost || dup.ReorderLevel != src.ReorderLevel || dup.MinStockThreshold != src.MinStockThreshold ||
		dup.Description != src.Description {
		t.Errorf("fields differ: %+v vs %+v", dup, src)
	}

	// Image: a separate file set, so editing one never touches the other.
	if !dup.ImagePath.Valid || dup.ImagePath.String == src.ImagePath.String {
		t.Fatalf("duplicate needs its own image path, got %q (source %q)", dup.ImagePath.String, src.ImagePath.String)
	}
	for _, p := range []string{dup.ImagePath.String, strings.TrimSuffix(dup.ImagePath.String, ".jpg") + "_thumb.jpg"} {
		if _, err := os.Stat(filepath.Join(config.DirUploadsImages, filepath.Base(p))); err != nil {
			t.Errorf("image file %s missing: %v", p, err)
		}
	}

	// Tags and links.
	tagRows, _ := s.GetTagsForPart(ctx, newID)
	var names []string
	for _, tr := range tagRows {
		names = append(names, tr.Name)
	}
	sort.Strings(names)
	if strings.Join(names, ",") != "mosfet,power" {
		t.Errorf("tags = %v", names)
	}
	links, _ := s.GetPartLinks(ctx, newID)
	if len(links) != 1 || links[0].Url != "https://example.com/irlz44n" || links[0].Label.String != "Datasheet page" {
		t.Errorf("links = %+v", links)
	}

	// Documents: copied to a new file.
	srcDocs, _ := s.GetPartDocs(ctx, srcID)
	dupDocs, _ := s.GetPartDocs(ctx, newID)
	if len(dupDocs) != 1 || dupDocs[0].FileName != "notes.txt" || dupDocs[0].FilePath == srcDocs[0].FilePath {
		t.Fatalf("docs = %+v (source %+v)", dupDocs, srcDocs)
	}
	if data, err := os.ReadFile(filepath.Join(config.DirUploadsDocs, filepath.Base(dupDocs[0].FilePath))); err != nil || string(data) != "datasheet text" {
		t.Errorf("document copy content = %q, err %v", data, err)
	}

	// Stock: same bins and quantities, orphaned stock left behind.
	stock, _ := s.GetPartAssignments(ctx, newID)
	got := map[int64]int64{}
	for _, a := range stock {
		if !a.BinID.Valid {
			t.Errorf("orphaned stock must not be copied: %+v", a)
			continue
		}
		got[a.BinID.Int64] = a.Quantity
	}
	if len(got) != 2 || got[binA] != 20 || got[binB] != 5 {
		t.Errorf("stock = %v, want {%d:20 %d:5}", got, binA, binB)
	}

	// The source is untouched.
	if after, _ := s.GetPart(ctx, srcID); after.Name != "MOSFET IRLZ44N" || !after.BarcodeData.Valid {
		t.Errorf("source part was modified: %+v", after)
	}
	if srcStock, _ := s.GetPartAssignments(ctx, srcID); len(srcStock) != 3 {
		t.Errorf("source stock lines = %d, want 3", len(srcStock))
	}

	// Deleting the duplicate must not break the original's files.
	if err := svc.DeletePart(ctx, newID); err != nil {
		t.Fatalf("DeletePart duplicate: %v", err)
	}
	if _, err := os.Stat(filepath.Join(config.DirUploadsImages, filepath.Base(src.ImagePath.String))); err != nil {
		t.Errorf("original image removed with the duplicate: %v", err)
	}
	if _, err := os.Stat(filepath.Join(config.DirUploadsDocs, filepath.Base(srcDocs[0].FilePath))); err != nil {
		t.Errorf("original document removed with the duplicate: %v", err)
	}
}

func TestDuplicatePart_MissingPartAndBareName(t *testing.T) {
	database, s, dbCleanup := setupTestDB(t)
	defer dbCleanup()
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	svc := NewService(database, s, logger, tags.NewService(database, s), documents.NewService(s, logger))
	ctx := context.Background()

	if _, err := svc.DuplicatePart(ctx, 99999, "(copy)"); err == nil {
		t.Fatal("duplicating a missing part must fail")
	}
	id, _ := svc.CreatePart(ctx, CreatePartRequest{Name: "Plain"})
	dupID, err := svc.DuplicatePart(ctx, id, "  ")
	if err != nil {
		t.Fatalf("DuplicatePart: %v", err)
	}
	if dup, _ := s.GetPart(ctx, dupID); dup.Name != "Plain" || dup.ImagePath.Valid {
		t.Errorf("a blank suffix keeps the name and a part without image stays without image: %+v", dup)
	}
}
