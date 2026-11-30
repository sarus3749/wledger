package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/tuxedocurly/wledger/internal/config"
	"github.com/tuxedocurly/wledger/internal/db"
	"github.com/tuxedocurly/wledger/internal/hardware/mapper"
	"github.com/tuxedocurly/wledger/internal/parts"
)

const (
	maxContainerRows     = 64
	maxContainerCols     = 64
	maxContainerBins     = 1024
	maxContainerSections = 8
	maxBinWidth          = 100
)

// baseUpdateRequest builds an UpdatePartRequest that preserves every existing
// field (including tags and links) so that a media-only change does not
// clobber the rest of the part.
func (h *apiHandler) baseUpdateRequest(r *http.Request, id int64) (parts.UpdatePartRequest, parts.PartDetail, error) {
	existing, err := h.deps.Parts.GetPartDetail(r.Context(), id)
	if err != nil {
		return parts.UpdatePartRequest{}, parts.PartDetail{}, err
	}
	req := parts.UpdatePartRequest{
		ID:                id,
		Name:              existing.Part.Name,
		Description:       existing.Part.Description.String,
		PartNumber:        existing.Part.PartNumber.String,
		Manufacturer:      existing.Part.Manufacturer.String,
		Supplier:          existing.Part.Supplier.String,
		Sourcing:          existing.Part.Sourcing.String,
		BarcodeData:       existing.Part.BarcodeData.String,
		UnitCost:          existing.Part.UnitCost.Float64,
		ReorderLevel:      int(existing.Part.ReorderLevel.Int64),
		MinStockThreshold: int(existing.Part.MinStockThreshold.Int64),
		Tags:              h.loadPartTags(r.Context(), id, existing.Part.Tags.String),
	}
	for _, l := range existing.Links {
		req.ExistingLinks = append(req.ExistingLinks, parts.LinkDTO{ID: l.ID, Label: l.Label.String, URL: l.Url})
	}
	return req, existing, nil
}

// handleSetPartImage replaces a part's image. Body: multipart/form-data with an
// "image" file field (jpg, jpeg, png or webp).
func (h *apiHandler) handleSetPartImage(w http.ResponseWriter, r *http.Request) {
	if h.deps.Parts == nil {
		writeError(w, http.StatusNotImplemented, "parts service not configured")
		return
	}
	id, err := parsePositiveID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	// JSON body {"copy_from_part_id": N}: give the part a copy of another part's image
	// (e.g. one that was cropped or rotated in the editor), without uploading anything.
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		var payload SetPartImagePayload
		if err := decodeJSON(r, &payload, false); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if payload.CopyFromPartID <= 0 || payload.CopyFromPartID == id {
			writeError(w, http.StatusBadRequest, "copy_from_part_id must be another part's id")
			return
		}
		src, err := h.loadPartDetail(r.Context(), payload.CopyFromPartID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeError(w, http.StatusNotFound, "source part not found")
				return
			}
			writeError(w, http.StatusInternalServerError, "failed to load source part")
			return
		}
		if src.ImagePath == "" {
			writeError(w, http.StatusUnprocessableEntity, "the source part has no image")
			return
		}
		req, existing, err := h.baseUpdateRequest(r, id)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeError(w, http.StatusNotFound, "part not found")
				return
			}
			writeError(w, http.StatusInternalServerError, "failed to load part")
			return
		}
		req.CopyImageFromPart = payload.CopyFromPartID
		if err := h.deps.Parts.UpdatePart(r.Context(), req); err != nil {
			h.writePartServiceError(w, err, "failed to copy the part image")
			return
		}
		updated, err := h.loadPartDetail(r.Context(), id)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to load updated part")
			return
		}
		if updated.ImagePath == existing.Part.ImagePath.String {
			writeError(w, http.StatusUnprocessableEntity, "the image could not be copied")
			return
		}
		writeJSON(w, http.StatusOK, updated)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, config.MaxUploadSizeParts)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "expected multipart/form-data with an \"image\" file, or JSON {\"copy_from_part_id\": N}")
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, header, err := r.FormFile("image")
	if err != nil {
		writeError(w, http.StatusBadRequest, "missing \"image\" file field")
		return
	}

	req, existing, err := h.baseUpdateRequest(r, id)
	if err != nil {
		file.Close()
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "part not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load part")
		return
	}
	req.Image = &parts.DocUpload{File: file, Header: header}

	if err := h.deps.Parts.UpdatePart(r.Context(), req); err != nil {
		h.writePartServiceError(w, err, "failed to set part image")
		return
	}

	updated, err := h.loadPartDetail(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load updated part")
		return
	}
	// The part service silently keeps the old image when processing fails,
	// so detect that here and report it to the caller.
	if updated.ImagePath == existing.Part.ImagePath.String {
		writeError(w, http.StatusUnprocessableEntity, "invalid image: use jpg, jpeg, png or webp (max 8192px per side)")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

// handleDeletePartImage removes a part's image.
func (h *apiHandler) handleDeletePartImage(w http.ResponseWriter, r *http.Request) {
	if h.deps.Parts == nil {
		writeError(w, http.StatusNotImplemented, "parts service not configured")
		return
	}
	id, err := parsePositiveID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	req, _, err := h.baseUpdateRequest(r, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "part not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load part")
		return
	}
	req.RemoveImage = true
	if err := h.deps.Parts.UpdatePart(r.Context(), req); err != nil {
		h.writePartServiceError(w, err, "failed to remove part image")
		return
	}
	updated, err := h.loadPartDetail(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load updated part")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *apiHandler) containerResponse(r *http.Request, c db.Container) (ContainerResponse, error) {
	item := ContainerResponse{
		ID:            c.ID,
		Name:          c.Name,
		SegmentID:     c.SegmentID,
		PositionIndex: c.PositionIndex,
		Bins:          []BinResponse{},
	}
	if c.ControllerID.Valid {
		v := c.ControllerID.Int64
		item.ControllerID = &v
	}
	bins, err := h.loadContainerBins(r.Context(), c.ID)
	if err != nil {
		return item, err
	}
	for _, b := range bins {
		item.Bins = append(item.Bins, binToResponse(b))
	}
	return item, nil
}

// handleCreateContainer creates a standalone container and its bins in one call.
// A single rows x cols grid is the default; "sections" builds a compound layout.
func (h *apiHandler) handleCreateContainer(w http.ResponseWriter, r *http.Request) {
	if h.deps.Hardware == nil {
		writeError(w, http.StatusNotImplemented, "hardware service not configured")
		return
	}
	var payload CreateContainerPayload
	if err := decodeJSON(r, &payload, false); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	name := strings.TrimSpace(payload.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "container name is required")
		return
	}

	sections := payload.Sections
	compound := len(sections) > 0
	if !compound {
		rows, cols := payload.Rows, payload.Cols
		if rows == 0 {
			rows = 4
		}
		if cols == 0 {
			cols = 4
		}
		sections = []ContainerSectionPayload{{Rows: rows, Cols: cols, BinWidth: payload.BinWidth}}
	}
	if len(sections) > maxContainerSections {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("at most %d sections are allowed", maxContainerSections))
		return
	}
	totalBins := 0
	for i := range sections {
		sec := &sections[i]
		if sec.BinWidth == 0 {
			sec.BinWidth = 1
		}
		if sec.Rows < 1 || sec.Cols < 1 || sec.Rows > maxContainerRows || sec.Cols > maxContainerCols ||
			sec.BinWidth < 1 || sec.BinWidth > maxBinWidth {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("rows and cols must be between 1 and %d and bin_width between 1 and %d", maxContainerRows, maxBinWidth))
			return
		}
		totalBins += sec.Rows * sec.Cols
		if totalBins > maxContainerBins {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("at most %d bins are allowed", maxContainerBins))
			return
		}
	}

	id, err := h.deps.Hardware.CreateStandaloneContainer(r.Context(), name, sections[0].Rows, sections[0].Cols)
	if err != nil {
		writeMappedError(w, err, "failed to create container")
		return
	}

	type gridBin struct {
		ContainerIndex int    `json:"container_index"`
		X              int    `json:"x"`
		Y              int    `json:"y"`
		LedIndex       *int   `json:"led_index"`
		Width          int    `json:"width"`
		Name           string `json:"name"`
	}
	bins := make([]gridBin, 0, totalBins)
	nameIdx, led, yBase := 0, 0, 0
	cfgSections := make([]mapper.Section, 0, len(sections))
	for si, sec := range sections {
		cfgSections = append(cfgSections, mapper.Section{Rows: sec.Rows, Cols: sec.Cols})
		for y := 0; y < sec.Rows; y++ {
			for x := 0; x < sec.Cols; x++ {
				binName := fmt.Sprintf("%d-%d", y+1, x+1)
				if si > 0 {
					binName = fmt.Sprintf("S%d-%s", si+1, binName)
				}
				if nameIdx < len(payload.BinNames) {
					if n := strings.TrimSpace(payload.BinNames[nameIdx]); n != "" {
						binName = n
					}
				}
				nameIdx++
				l := led
				bins = append(bins, gridBin{X: x, Y: yBase + y, LedIndex: &l, Width: sec.BinWidth, Name: binName})
				led += sec.BinWidth
			}
		}
		// The UI leaves one blank row between compound sections.
		yBase += sec.Rows + 1
	}

	cfg := mapper.ContainerConfig{Type: "grid", Rows: sections[0].Rows, Cols: sections[0].Cols}
	if compound {
		cfg = mapper.ContainerConfig{Type: "compound", Rows: sections[0].Rows, Cols: sections[0].Cols, Sections: cfgSections}
	}
	gridJSON, _ := json.Marshal(bins)
	cfgJSON, _ := json.Marshal([]map[string]any{{
		"id":             id,
		"name":           name,
		"segment_id":     0,
		"position_index": 0,
		"config":         cfg,
	}})

	if _, err := h.deps.Hardware.SaveStandaloneGrid(r.Context(), id, string(gridJSON), string(cfgJSON)); err != nil {
		// Do not leave a half-built container behind.
		_ = h.deps.Hardware.DeleteContainer(r.Context(), id)
		writeMappedError(w, err, "failed to create container bins")
		return
	}

	c, err := h.deps.Hardware.GetContainer(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load container")
		return
	}
	resp, err := h.containerResponse(r, c)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load container bins")
		return
	}
	writeJSON(w, http.StatusCreated, resp)
}

func (h *apiHandler) handleGetContainer(w http.ResponseWriter, r *http.Request) {
	if h.deps.Hardware == nil {
		writeError(w, http.StatusNotImplemented, "hardware service not configured")
		return
	}
	id, err := parsePositiveID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	c, err := h.deps.Hardware.GetContainer(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "container not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load container")
		return
	}
	resp, err := h.containerResponse(r, c)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load container bins")
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *apiHandler) handleDeleteContainer(w http.ResponseWriter, r *http.Request) {
	if h.deps.Hardware == nil {
		writeError(w, http.StatusNotImplemented, "hardware service not configured")
		return
	}
	id, err := parsePositiveID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := h.deps.Hardware.DeleteContainer(r.Context(), id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "container not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to delete container")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
}

// handleUpdateBin renames and/or resizes (col_span/row_span) a bin. Position and LED mapping are preserved.
func (h *apiHandler) handleUpdateBin(w http.ResponseWriter, r *http.Request) {
	if h.deps.Store == nil {
		writeError(w, http.StatusNotImplemented, "store not configured")
		return
	}
	id, err := parsePositiveID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var payload UpdateBinPayload
	if err := decodeJSON(r, &payload, false); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if payload.Name == nil && payload.ColSpan == nil && payload.RowSpan == nil {
		writeError(w, http.StatusBadRequest, "provide name, col_span or row_span")
		return
	}
	if payload.Name != nil && strings.TrimSpace(*payload.Name) == "" {
		writeError(w, http.StatusBadRequest, "bin name must not be empty")
		return
	}
	for _, sp := range []*int64{payload.ColSpan, payload.RowSpan} {
		if sp != nil && (*sp < 1 || *sp > 64) {
			writeError(w, http.StatusBadRequest, "col_span and row_span must be between 1 and 64")
			return
		}
	}
	bin, err := h.deps.Store.GetBin(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "bin not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load bin")
		return
	}
	if payload.Name != nil {
		name := strings.TrimSpace(*payload.Name)
		if err := h.deps.Store.UpdateBin(r.Context(), db.UpdateBinParams{
			ID:       id,
			Name:     name,
			LedIndex: bin.LedIndex,
			Width:    bin.Width,
			GridX:    bin.GridX,
			GridY:    bin.GridY,
		}); err != nil {
			writeMappedError(w, err, "failed to update bin")
			return
		}
		bin.Name = name
	}
	if payload.ColSpan != nil || payload.RowSpan != nil {
		cs, rs := maxInt64(bin.ColSpan, 1), maxInt64(bin.RowSpan, 1)
		if payload.ColSpan != nil {
			cs = *payload.ColSpan
		}
		if payload.RowSpan != nil {
			rs = *payload.RowSpan
		}
		siblings, err := h.deps.Store.GetBinsByContainer(r.Context(), bin.ContainerID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to load container bins")
			return
		}
		for _, o := range siblings {
			if o.ID == bin.ID {
				continue
			}
			ocs, ors := maxInt64(o.ColSpan, 1), maxInt64(o.RowSpan, 1)
			if !bin.GridX.Valid || !bin.GridY.Valid || !o.GridX.Valid || !o.GridY.Valid {
				continue
			}
			bx, by, ox, oy := bin.GridX.Int64, bin.GridY.Int64, o.GridX.Int64, o.GridY.Int64
			if bx < ox+ocs && ox < bx+cs && by < oy+ors && oy < by+rs {
				writeError(w, http.StatusConflict, fmt.Sprintf("that size would cover bin %q", o.Name))
				return
			}
		}
		if err := h.deps.Store.SetBinSpan(r.Context(), db.SetBinSpanParams{ColSpan: cs, RowSpan: rs, ID: bin.ID}); err != nil {
			writeMappedError(w, err, "failed to resize bin")
			return
		}
		bin.ColSpan, bin.RowSpan = cs, rs
	}
	writeJSON(w, http.StatusOK, binToResponse(bin))
}

// handleDeleteBin removes a drawer that holds no stock. A drawer with stock is refused (409):
// move or remove its stock first, so deleting a drawer can never orphan quantities.
func (h *apiHandler) handleDeleteBin(w http.ResponseWriter, r *http.Request) {
	if h.deps.Store == nil {
		writeError(w, http.StatusNotImplemented, "store not configured")
		return
	}
	id, err := parsePositiveID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	bin, err := h.deps.Store.GetBin(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "bin not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load bin")
		return
	}
	lines, err := h.deps.Store.ListBinStockLines(r.Context(), sql.NullInt64{Int64: id, Valid: true})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to check the bin stock")
		return
	}
	for _, l := range lines {
		if l.Quantity > 0 {
			writeError(w, http.StatusConflict, fmt.Sprintf("bin %q still holds stock (%s): move it first", bin.Name, l.PartName))
			return
		}
	}
	if err := h.deps.Store.DeleteBin(r.Context(), id); err != nil {
		writeMappedError(w, err, "failed to delete bin")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}
