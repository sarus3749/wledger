package parts

import (
	"context"
	"log/slog"
	"os"
	"testing"

	"github.com/tuxedocurly/wledger/internal/documents"
	"github.com/tuxedocurly/wledger/internal/tags"
)

func TestSourcing_CreateUpdateDuplicateAndAudit(t *testing.T) {
	database, s, dbCleanup := setupTestDB(t)
	defer dbCleanup()
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	svc := NewService(database, s, logger, tags.NewService(database, s), documents.NewService(s, logger))
	ctx := context.Background()

	id, err := svc.CreatePart(ctx, CreatePartRequest{Name: "Potentiomètre 3386P", Sourcing: "Amazon 402-2730739-0701143 · 05/06/2025"})
	if err != nil {
		t.Fatalf("CreatePart: %v", err)
	}
	p, _ := s.GetPart(ctx, id)
	if p.Sourcing.String != "Amazon 402-2730739-0701143 · 05/06/2025" {
		t.Fatalf("sourcing not stored on create: %+v", p.Sourcing)
	}

	// Updating the part without touching sourcing keeps it only when the caller passes it back.
	if err := svc.UpdatePart(ctx, UpdatePartRequest{ID: id, Name: "Potentiomètre 3386P", Sourcing: "Amazon, lot de 20, 12,99 €"}); err != nil {
		t.Fatalf("UpdatePart: %v", err)
	}
	p, _ = s.GetPart(ctx, id)
	if p.Sourcing.String != "Amazon, lot de 20, 12,99 €" {
		t.Fatalf("sourcing not updated: %+v", p.Sourcing)
	}
	// An empty value clears it.
	if err := svc.UpdatePart(ctx, UpdatePartRequest{ID: id, Name: "Potentiomètre 3386P"}); err != nil {
		t.Fatalf("UpdatePart: %v", err)
	}
	if p, _ = s.GetPart(ctx, id); p.Sourcing.Valid {
		t.Fatalf("an empty sourcing must clear the field, got %+v", p.Sourcing)
	}
	// The change is audited.
	var n int
	if err := database.QueryRow(`SELECT COUNT(*) FROM audit_logs WHERE entity_type = 'PART' AND CAST(new_value AS TEXT) LIKE '%sourcing%'`).Scan(&n); err != nil || n < 2 {
		t.Fatalf("sourcing changes must be audited, got %d (err %v)", n, err)
	}

	// A copy keeps where the part comes from.
	if err := svc.UpdatePart(ctx, UpdatePartRequest{ID: id, Name: "Potentiomètre 3386P", Sourcing: "AliExpress 8013"}); err != nil {
		t.Fatalf("UpdatePart: %v", err)
	}
	copyID, err := svc.DuplicatePart(ctx, id, "(copy)")
	if err != nil {
		t.Fatalf("DuplicatePart: %v", err)
	}
	if c, _ := s.GetPart(ctx, copyID); c.Sourcing.String != "AliExpress 8013" {
		t.Fatalf("the duplicate must carry the sourcing, got %+v", c.Sourcing)
	}
}
