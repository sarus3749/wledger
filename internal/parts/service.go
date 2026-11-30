package parts

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/tuxedocurly/wledger/internal/audit"
	"github.com/tuxedocurly/wledger/internal/config"
	"github.com/tuxedocurly/wledger/internal/db"
	"github.com/tuxedocurly/wledger/internal/documents"
	"github.com/tuxedocurly/wledger/internal/images"
	"github.com/tuxedocurly/wledger/internal/stock"
	"github.com/tuxedocurly/wledger/internal/tags"
	"github.com/tuxedocurly/wledger/web/pages"
)

type Service interface {
	CreatePart(ctx context.Context, req CreatePartRequest) (int64, error)
	UpdatePart(ctx context.Context, req UpdatePartRequest) error
	DeletePart(ctx context.Context, id int64) error
	DeleteParts(ctx context.Context, ids []int64) error
	GetPart(ctx context.Context, id int64) (db.Part, error)
	ListParts(ctx context.Context, search string, page int, binID *int64) ([]pages.PartView, error)
	ListPartsFiltered(ctx context.Context, filter ListPartsFilter) ([]pages.PartView, error)
	GetPartDetail(ctx context.Context, id int64) (PartDetail, error)
	// DuplicatePart copies a part: fields, tags, links, image, documents and stock
	// (same bins, same quantities). The copy's name is the original plus nameSuffix and
	// its barcode is cleared, since barcodes are unique.
	DuplicatePart(ctx context.Context, id int64, nameSuffix string) (int64, error)
	// GetPartView returns one part as shown in the inventory list (totals, status, stock lines).
	GetPartView(ctx context.Context, id int64) (pages.PartView, error)
}

// ListPartsFilter specifies pagination, search, and hardware filters for listing parts.
// PageSize is how many parts a list page holds.
const PageSize = 20

type ListPartsFilter struct {
	Search       string
	Page         int
	BinID        *int64
	ControllerID *int64
	// HideZeroStock leaves out parts whose total stock is 0.
	HideZeroStock bool
}

type PartDetail struct {
	Part                 db.Part
	Stock                []db.GetPartAssignmentsRow
	Links                []db.PartLink
	Docs                 []db.PartDoc
	Controllers          []db.Controller
	StandaloneContainers []db.Container
}

type LinkDTO struct {
	ID    int64
	Label string
	URL   string
}

type DocUpload struct {
	File   io.Reader
	Header *multipart.FileHeader
}

type CreatePartRequest struct {
	Name         string
	Description  string
	PartNumber   string
	Manufacturer string
	Supplier     string
	// Sourcing is free text about where the part comes from (order, seller, price paid...).
	Sourcing          string
	BarcodeData       string
	UnitCost          float64
	ReorderLevel      int
	MinStockThreshold int
	Image             *DocUpload
	Links             []LinkDTO
	Documents         []DocUpload
	Tags              []string
}

type UpdatePartRequest struct {
	ID           int64
	Name         string
	Description  string
	PartNumber   string
	Manufacturer string
	Supplier     string
	// Sourcing is free text about where the part comes from (order, seller, price paid...).
	Sourcing          string
	BarcodeData       string
	UnitCost          float64
	ReorderLevel      int
	MinStockThreshold int
	Image             *DocUpload
	// CopyImageFromPart gives the part a copy of another part's image (used when no
	// image is uploaded in the same request).
	CopyImageFromPart int64
	RemoveImage       bool
	ExistingLinks     []LinkDTO
	NewLinks          []LinkDTO
	NewDocuments      []DocUpload
	Tags              []string
}

type service struct {
	database *sql.DB
	store    db.Store
	logger   *slog.Logger
	tags     tags.Service
	docs     documents.Service
}

func NewService(database *sql.DB, store db.Store, logger *slog.Logger, tags tags.Service, docs documents.Service) Service {
	return &service{
		database: database,
		store:    store,
		logger:   logger,
		tags:     tags,
		docs:     docs,
	}
}

func (s *service) GetPart(ctx context.Context, id int64) (db.Part, error) {
	return s.store.GetPart(ctx, id)
}

// SanitizeFTSQuery converts arbitrary user search text into a safe SQLite FTS5
// MATCH query of lowercase double-quoted prefix terms (e.g. `"esp32"* "s3"*`).
// Syntax characters and standalone FTS5 boolean operators are stripped; it
// returns "" when no valid alphanumeric tokens remain.
func SanitizeFTSQuery(input string) string {
	rawTokens := strings.FieldsFunc(input, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})

	terms := make([]string, 0, len(rawTokens))
	for _, tok := range rawTokens {
		switch tok {
		case "AND", "OR", "NOT", "NEAR":
			continue
		}
		clean := strings.ToLower(strings.ReplaceAll(tok, `"`, ""))
		if clean == "" {
			continue
		}
		terms = append(terms, `"`+clean+`"*`)
	}
	return strings.Join(terms, " ")
}

func (s *service) ListParts(ctx context.Context, search string, page int, binID *int64) ([]pages.PartView, error) {
	return s.ListPartsFiltered(ctx, ListPartsFilter{
		Search: search,
		Page:   page,
		BinID:  binID,
	})
}

func (s *service) ListPartsFiltered(ctx context.Context, filter ListPartsFilter) ([]pages.PartView, error) {
	page := filter.Page
	if page < 1 {
		page = 1
	}
	limit := PageSize
	offset := (page - 1) * limit

	var binIDParam interface{}
	if filter.BinID != nil {
		binIDParam = sql.NullInt64{Int64: *filter.BinID, Valid: true}
	}

	var controllerIDParam interface{}
	if filter.ControllerID != nil {
		controllerIDParam = sql.NullInt64{Int64: *filter.ControllerID, Valid: true}
	}

	hideZero := int64(0)
	if filter.HideZeroStock {
		hideZero = 1
	}

	var viewParts []pages.PartView
	if strings.TrimSpace(filter.Search) != "" {
		// FTS5 Search
		query := SanitizeFTSQuery(filter.Search)
		if query == "" {
			return []pages.PartView{}, nil
		}
		rows, err := s.store.SearchParts(ctx, db.SearchPartsParams{
			Query:        sql.NullString{String: query, Valid: true},
			BinID:        binIDParam,
			ControllerID: controllerIDParam,
			HideZero:     hideZero,
			Limit:        int64(limit),
			Offset:       int64(offset),
		})
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			viewParts = append(viewParts, pages.PartView{
				ID:            row.ID,
				Name:          row.Name,
				Description:   row.Description,
				PartNumber:    row.PartNumber,
				ImagePath:     row.ImagePath,
				IsFavorite:    row.IsFavorite,
				UnitCost:      row.UnitCost,
				TotalStock:    row.TotalStock,
				ValidStock:    row.ValidStock,
				OrphanedStock: row.OrphanedStock,

				ReorderLevel:      row.ReorderLevel.Int64,
				MinStockThreshold: row.MinStockThreshold.Int64,
			})
		}
	} else {
		// Standard List
		rows, err := s.store.ListParts(ctx, db.ListPartsParams{
			BinID:        binIDParam,
			ControllerID: controllerIDParam,
			HideZero:     hideZero,
			Limit:        int64(limit),
			Offset:       int64(offset),
		})
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			viewParts = append(viewParts, pages.PartView{
				ID:            row.ID,
				Name:          row.Name,
				Description:   row.Description,
				PartNumber:    row.PartNumber,
				ImagePath:     row.ImagePath,
				IsFavorite:    row.IsFavorite,
				UnitCost:      row.UnitCost,
				TotalStock:    row.TotalStock,
				ValidStock:    row.ValidStock,
				OrphanedStock: row.OrphanedStock,

				ReorderLevel:      row.ReorderLevel.Int64,
				MinStockThreshold: row.MinStockThreshold.Int64,
			})
		}
	}
	s.attachStockDetails(ctx, viewParts)
	return viewParts, nil
}

// attachStockDetails fills each part's stock status and its per-bin stock lines.
func (s *service) attachStockDetails(ctx context.Context, views []pages.PartView) {
	if len(views) == 0 {
		return
	}
	byPart := map[int64][]pages.PartAssignmentView{}
	if rows, err := s.store.ListAssignmentsWithBins(ctx); err == nil {
		for _, r := range rows {
			byPart[r.PartID] = append(byPart[r.PartID], pages.PartAssignmentView{
				ID: r.AssignmentID, BinID: r.BinID, BinName: r.BinName,
				ContainerName: r.ContainerName, Quantity: r.Quantity,
			})
		}
	} else {
		s.logger.Warn("could not load stock lines for the parts list", "err", err)
	}
	for i := range views {
		views[i].Assignments = byPart[views[i].ID]
		views[i].Status = stock.Status(views[i].TotalStock, views[i].ReorderLevel, views[i].MinStockThreshold)
	}
}

func (s *service) GetPartDetail(ctx context.Context, id int64) (PartDetail, error) {
	p, err := s.store.GetPart(ctx, id)
	if err != nil {
		return PartDetail{}, err
	}

	stock, _ := s.store.GetPartAssignments(ctx, id)
	links, _ := s.store.GetPartLinks(ctx, id)
	docs, _ := s.store.GetPartDocs(ctx, id)
	controllers, _ := s.store.GetControllers(ctx)
	standaloneContainers, _ := s.store.GetStandaloneContainers(ctx)

	return PartDetail{
		Part:                 p,
		Stock:                stock,
		Links:                links,
		Docs:                 docs,
		Controllers:          controllers,
		StandaloneContainers: standaloneContainers,
	}, nil
}

func (s *service) CreatePart(ctx context.Context, req CreatePartRequest) (int64, error) {
	s.logger.Debug("starting part creation", "name", req.Name, "barcode", req.BarcodeData)
	var imagePath string
	if req.Image != nil && req.Image.File != nil {
		s.logger.Debug("processing image upload", "name", req.Name)
		if mf, ok := req.Image.File.(multipart.File); ok {
			fileName, err := images.ProcessUpload(mf, req.Image.Header)
			mf.Close() // Close after processing
			if err == nil {
				imagePath = config.UrlPrefixImages + fileName
				s.logger.Debug("image uploaded successfully", "path", imagePath)
			} else {
				s.logger.Warn("failed to process image upload", "err", err)
			}
		}
	}

	var newID int64
	var uploadedDocs []string

	err := s.store.ExecTx(ctx, func(q db.Querier) error {
		var err error
		newID, err = q.CreatePart(ctx, db.CreatePartParams{
			Name:              req.Name,
			Description:       sql.NullString{String: req.Description, Valid: req.Description != ""},
			PartNumber:        sql.NullString{String: req.PartNumber, Valid: req.PartNumber != ""},
			Manufacturer:      sql.NullString{String: req.Manufacturer, Valid: req.Manufacturer != ""},
			Supplier:          sql.NullString{String: req.Supplier, Valid: req.Supplier != ""},
			Sourcing:          sql.NullString{String: req.Sourcing, Valid: req.Sourcing != ""},
			BarcodeData:       sql.NullString{String: req.BarcodeData, Valid: req.BarcodeData != ""},
			UnitCost:          sql.NullFloat64{Float64: req.UnitCost, Valid: true},
			ReorderLevel:      sql.NullInt64{Int64: int64(req.ReorderLevel), Valid: true},
			MinStockThreshold: sql.NullInt64{Int64: int64(req.MinStockThreshold), Valid: true},
			ImagePath:         sql.NullString{String: imagePath, Valid: imagePath != ""},
		})

		if err != nil {
			return err
		}
		s.logger.Debug("base part record created", "id", newID)

		for _, l := range req.Links {
			if l.URL == "" {
				continue
			}
			err = s.docs.AddLink(ctx, q, newID, l.URL, l.Label)
			if err != nil {
				s.logger.Error("failed to create part link during creation", "err", err, "part_name", req.Name)
				return fmt.Errorf("failed to create link: %w", err)
			}
		}

		for _, du := range req.Documents {
			path, err := s.docs.UploadDocument(ctx, q, newID, du.File, du.Header.Filename)
			// Close if it's a closer (it usually is if it came from multipart)
			if closer, ok := du.File.(io.Closer); ok {
				closer.Close()
			}

			if err != nil {
				return fmt.Errorf("failed to upload document %s: %w", du.Header.Filename, err)
			}
			uploadedDocs = append(uploadedDocs, path)
		}

		s.logger.Debug("syncing tags", "id", newID, "tags", req.Tags)
		if err := s.tags.SyncTags(ctx, q, newID, req.Tags); err != nil {
			return fmt.Errorf("failed to sync tags: %w", err)
		}

		summary := map[string]any{
			"id":          newID,
			"name":        req.Name,
			"part_number": req.PartNumber,
		}
		audit.Log(ctx, q, "CREATE", "PART", newID, "Created part "+req.Name, nil, summary)

		return nil
	})

	if err != nil {
		s.cleanupFiles(imagePath != "", imagePath, uploadedDocs)
		return 0, err
	}

	return newID, nil
}

func (s *service) UpdatePart(ctx context.Context, req UpdatePartRequest) error {
	s.logger.Debug("starting part update", "id", req.ID, "name", req.Name)
	oldPart, err := s.store.GetPart(ctx, req.ID)
	if err != nil {
		return fmt.Errorf("part not found: %w", err)
	}

	newImagePath := oldPart.ImagePath.String
	uploadedNewImage := false
	if req.Image != nil && req.Image.File != nil {
		s.logger.Debug("processing new image upload", "id", req.ID)
		if mf, ok := req.Image.File.(multipart.File); ok {
			fileName, err := images.ProcessUpload(mf, req.Image.Header)
			mf.Close() // Close after processing
			if err == nil {
				newImagePath = config.UrlPrefixImages + fileName
				uploadedNewImage = true
				s.logger.Debug("new image uploaded", "id", req.ID, "path", newImagePath)
			} else {
				s.logger.Warn("failed to process new image upload", "err", err)
			}
		}
	}

	if req.CopyImageFromPart > 0 && !uploadedNewImage {
		if src, srcErr := s.store.GetPart(ctx, req.CopyImageFromPart); srcErr == nil && src.ImagePath.Valid && src.ImagePath.String != "" {
			if name, copyErr := images.CopyImage(src.ImagePath.String); copyErr == nil {
				newImagePath = config.UrlPrefixImages + name
				uploadedNewImage = true
			} else {
				s.logger.Warn("could not copy the source part image", "from", req.CopyImageFromPart, "err", copyErr)
			}
		}
	}

	removedImage := false
	if req.RemoveImage && !uploadedNewImage && newImagePath != "" {
		newImagePath = ""
		removedImage = true
	}

	var uploadedDocs []string

	err = s.store.ExecTx(ctx, func(q db.Querier) error {
		err := q.UpdatePart(ctx, db.UpdatePartParams{
			Name:              req.Name,
			Description:       sql.NullString{String: req.Description, Valid: req.Description != ""},
			PartNumber:        sql.NullString{String: req.PartNumber, Valid: req.PartNumber != ""},
			Manufacturer:      sql.NullString{String: req.Manufacturer, Valid: req.Manufacturer != ""},
			Supplier:          sql.NullString{String: req.Supplier, Valid: req.Supplier != ""},
			Sourcing:          sql.NullString{String: req.Sourcing, Valid: req.Sourcing != ""},
			BarcodeData:       sql.NullString{String: req.BarcodeData, Valid: req.BarcodeData != ""},
			UnitCost:          sql.NullFloat64{Float64: req.UnitCost, Valid: true},
			ReorderLevel:      sql.NullInt64{Int64: int64(req.ReorderLevel), Valid: true},
			MinStockThreshold: sql.NullInt64{Int64: int64(req.MinStockThreshold), Valid: true},
			ImagePath:         sql.NullString{String: newImagePath, Valid: newImagePath != ""},
			ID:                req.ID,
		})

		if err != nil {
			return err
		}

		var ownedLinkIDs map[int64]bool
		if len(req.ExistingLinks) > 0 {
			existingLinks, err := q.GetPartLinks(ctx, req.ID)
			if err != nil {
				return fmt.Errorf("failed to load part links: %w", err)
			}
			ownedLinkIDs = make(map[int64]bool, len(existingLinks))
			for _, existing := range existingLinks {
				ownedLinkIDs[existing.ID] = true
			}
		}

		for _, l := range req.ExistingLinks {
			if l.ID < 0 {
				return fmt.Errorf("invalid link id %d", l.ID)
			}
			if l.ID == 0 {
				continue
			}
			if !ownedLinkIDs[l.ID] {
				return fmt.Errorf("link id %d does not belong to part %d", l.ID, req.ID)
			}
			trimmedURL := strings.TrimSpace(l.URL)
			if trimmedURL == "" {
				continue
			}
			validURL, err := documents.ValidateLinkURL(trimmedURL)
			if err != nil {
				return fmt.Errorf("failed to update link: %w", err)
			}
			s.logger.Debug("updating existing link", "id", req.ID, "link_id", l.ID, "url", validURL)
			err = q.UpdatePartLink(ctx, db.UpdatePartLinkParams{
				Url:   validURL,
				Label: sql.NullString{String: l.Label, Valid: l.Label != ""},
				ID:    l.ID,
			})
			if err != nil {
				return fmt.Errorf("failed to update link: %w", err)
			}
		}

		for _, l := range req.NewLinks {
			if l.URL == "" {
				continue
			}
			err = s.docs.AddLink(ctx, q, req.ID, l.URL, l.Label)
			if err != nil {
				return fmt.Errorf("failed to create link: %w", err)
			}
		}

		for _, du := range req.NewDocuments {
			path, err := s.docs.UploadDocument(ctx, q, req.ID, du.File, du.Header.Filename)
			// Close if it's a closer
			if closer, ok := du.File.(io.Closer); ok {
				closer.Close()
			}

			if err != nil {
				return fmt.Errorf("failed to upload document %s: %w", du.Header.Filename, err)
			}
			uploadedDocs = append(uploadedDocs, path)
		}

		if err := s.tags.SyncTags(ctx, q, req.ID, req.Tags); err != nil {
			return fmt.Errorf("failed to sync tags: %w", err)
		}

		// Calculate Diff
		oldDiff := make(map[string]any)
		newDiff := make(map[string]any)

		if oldPart.Name != req.Name {
			oldDiff["name"] = oldPart.Name
			newDiff["name"] = req.Name
		}
		if oldPart.Description.String != req.Description {
			oldDiff["description"] = oldPart.Description.String
			newDiff["description"] = req.Description
		}
		if oldPart.PartNumber.String != req.PartNumber {
			oldDiff["part_number"] = oldPart.PartNumber.String
			newDiff["part_number"] = req.PartNumber
		}
		if oldPart.Manufacturer.String != req.Manufacturer {
			oldDiff["manufacturer"] = oldPart.Manufacturer.String
			newDiff["manufacturer"] = req.Manufacturer
		}
		if oldPart.Supplier.String != req.Supplier {
			oldDiff["supplier"] = oldPart.Supplier.String
			newDiff["supplier"] = req.Supplier
		}
		if oldPart.Sourcing.String != req.Sourcing {
			oldDiff["sourcing"] = oldPart.Sourcing.String
			newDiff["sourcing"] = req.Sourcing
		}
		if oldPart.BarcodeData.String != req.BarcodeData {
			oldDiff["barcode_data"] = oldPart.BarcodeData.String
			newDiff["barcode_data"] = req.BarcodeData
		}
		if oldPart.UnitCost.Float64 != req.UnitCost {
			oldDiff["unit_cost"] = oldPart.UnitCost.Float64
			newDiff["unit_cost"] = req.UnitCost
		}
		if int(oldPart.ReorderLevel.Int64) != req.ReorderLevel {
			oldDiff["reorder_level"] = oldPart.ReorderLevel.Int64
			newDiff["reorder_level"] = req.ReorderLevel
		}
		if int(oldPart.MinStockThreshold.Int64) != req.MinStockThreshold {
			oldDiff["min_stock"] = oldPart.MinStockThreshold.Int64
			newDiff["min_stock"] = req.MinStockThreshold
		}

		if len(oldDiff) > 0 {
			audit.Log(ctx, q, "UPDATE", "PART", req.ID, "Updated details", oldDiff, newDiff)
		}

		return nil
	})

	if err != nil {
		s.cleanupFiles(uploadedNewImage, newImagePath, uploadedDocs)
		return fmt.Errorf("failed to update part: %w", err)
	}

	if (uploadedNewImage || removedImage) && oldPart.ImagePath.Valid {
		images.DeleteByWebPath(oldPart.ImagePath.String)
	}

	return nil
}

func (s *service) DeletePart(ctx context.Context, id int64) error {
	p, err := s.store.GetPart(ctx, id)
	if err != nil {
		return err
	}

	if p.ImagePath.Valid {
		images.DeleteByWebPath(p.ImagePath.String)
	}

	docs, err := s.store.GetPartDocs(ctx, id)
	if err == nil {
		for _, doc := range docs {
			if strings.HasPrefix(doc.FilePath, config.UrlPrefixUploads) {
				relPath := strings.TrimPrefix(doc.FilePath, config.UrlPrefixUploads)
				diskPath := filepath.Join(config.DirUploads, relPath)
				os.Remove(diskPath)
			}
		}
	}

	summary := map[string]any{
		"id":          p.ID,
		"name":        p.Name,
		"part_number": p.PartNumber.String,
	}
	audit.Log(ctx, s.store, "DELETE", "PART", id, "Deleted part", summary, nil)
	return s.store.DeletePart(ctx, id)
}

func (s *service) DeleteParts(ctx context.Context, ids []int64) error {
	return s.store.ExecTx(ctx, func(q db.Querier) error {
		for _, id := range ids {
			// Get part for audit and cleanup
			p, err := q.GetPart(ctx, id)
			if err != nil {
				return err
			}

			// Delete files (non-transactional, but better than leaving them)
			if p.ImagePath.Valid {
				images.DeleteByWebPath(p.ImagePath.String)
			}
			docs, _ := q.GetPartDocs(ctx, id)
			for _, doc := range docs {
				if strings.HasPrefix(doc.FilePath, config.UrlPrefixUploads) {
					relPath := strings.TrimPrefix(doc.FilePath, config.UrlPrefixUploads)
					diskPath := filepath.Join(config.DirUploads, relPath)
					os.Remove(diskPath)
				}
			}

			summary := map[string]any{
				"id":          p.ID,
				"name":        p.Name,
				"part_number": p.PartNumber.String,
			}
			audit.Log(ctx, q, "DELETE", "PART", id, "Deleted part (Bulk)", summary, nil)

			if err := q.DeletePart(ctx, id); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *service) cleanupFiles(uploadedNewImage bool, imagePath string, uploadedDocs []string) {
	if uploadedNewImage && imagePath != "" {
		images.DeleteByWebPath(imagePath)
	}
	for _, p := range uploadedDocs {
		rel := strings.TrimPrefix(p, config.UrlPrefixUploads)
		relPath := filepath.Join(config.DirUploads, rel)
		os.Remove(relPath)
	}
}

func (s *service) DuplicatePart(ctx context.Context, id int64, nameSuffix string) (int64, error) {
	src, err := s.store.GetPart(ctx, id)
	if err != nil {
		return 0, fmt.Errorf("part not found: %w", err)
	}

	// Copy the image files first; they are removed again if the database work fails.
	imagePath := ""
	if src.ImagePath.Valid && src.ImagePath.String != "" {
		if name, copyErr := images.CopyImage(src.ImagePath.String); copyErr == nil {
			imagePath = config.UrlPrefixImages + name
		} else {
			s.logger.Warn("could not copy part image while duplicating", "id", id, "err", copyErr)
		}
	}

	newName := src.Name
	if suffix := strings.TrimSpace(nameSuffix); suffix != "" {
		newName = src.Name + " " + suffix
	}

	var newID int64
	var copiedDocs []string
	err = s.store.ExecTx(ctx, func(q db.Querier) error {
		var err error
		newID, err = q.CreatePart(ctx, db.CreatePartParams{
			Name:              newName,
			Description:       src.Description,
			PartNumber:        src.PartNumber,
			Manufacturer:      src.Manufacturer,
			Supplier:          src.Supplier,
			Sourcing:          src.Sourcing,
			UnitCost:          src.UnitCost,
			ReorderLevel:      src.ReorderLevel,
			MinStockThreshold: src.MinStockThreshold,
			ImagePath:         sql.NullString{String: imagePath, Valid: imagePath != ""},
			BarcodeData:       sql.NullString{}, // unique per part: never copied
		})
		if err != nil {
			return err
		}

		links, err := q.GetPartLinks(ctx, id)
		if err != nil {
			return err
		}
		for _, l := range links {
			if err := q.CreatePartLink(ctx, db.CreatePartLinkParams{PartID: newID, Url: l.Url, Label: l.Label}); err != nil {
				return fmt.Errorf("failed to copy link: %w", err)
			}
		}

		docs, err := q.GetPartDocs(ctx, id)
		if err != nil {
			return err
		}
		for _, d := range docs {
			path, err := s.docs.CopyDocument(ctx, q, newID, d.FilePath, d.FileName)
			if err != nil {
				return err
			}
			copiedDocs = append(copiedDocs, path)
		}

		tagRows, err := q.GetTagsForPart(ctx, id)
		if err != nil {
			return err
		}
		names := make([]string, 0, len(tagRows))
		for _, t := range tagRows {
			names = append(names, t.Name)
		}
		if err := s.tags.SyncTags(ctx, q, newID, names); err != nil {
			return fmt.Errorf("failed to copy tags: %w", err)
		}

		assignments, err := q.GetPartAssignments(ctx, id)
		if err != nil {
			return err
		}
		for _, a := range assignments {
			if !a.BinID.Valid { // orphaned stock has no location to copy
				continue
			}
			if err := q.CreatePartAssignment(ctx, db.CreatePartAssignmentParams{PartID: newID, BinID: a.BinID, Quantity: a.Quantity}); err != nil {
				return fmt.Errorf("failed to copy stock: %w", err)
			}
		}

		audit.Log(ctx, q, "CREATE", "PART", newID, "Duplicated part "+src.Name, nil, map[string]any{
			"id": newID, "name": newName, "duplicated_from": id,
		})
		return nil
	})
	if err != nil {
		s.cleanupFiles(imagePath != "", imagePath, copiedDocs)
		return 0, err
	}
	return newID, nil
}

func (s *service) GetPartView(ctx context.Context, id int64) (pages.PartView, error) {
	p, err := s.store.GetPart(ctx, id)
	if err != nil {
		return pages.PartView{}, err
	}
	view := pages.PartView{
		ID: p.ID, Name: p.Name, Description: p.Description, PartNumber: p.PartNumber,
		ImagePath: p.ImagePath, IsFavorite: p.IsFavorite, UnitCost: p.UnitCost,
		ReorderLevel: p.ReorderLevel.Int64, MinStockThreshold: p.MinStockThreshold.Int64,
	}
	rows, err := s.store.GetPartAssignments(ctx, id)
	if err != nil {
		return pages.PartView{}, err
	}
	for _, r := range rows {
		view.TotalStock += r.Quantity
		if r.BinID.Valid {
			view.ValidStock += r.Quantity
		} else {
			view.OrphanedStock += r.Quantity
		}
	}
	views := []pages.PartView{view}
	s.attachStockDetails(ctx, views)
	return views[0], nil
}
