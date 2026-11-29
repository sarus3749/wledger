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
	maxContainerRows = 64
	maxContainerCols = 64
	maxContainerBins = 1024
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

	r.Body = http.MaxBytesReader(w, r.Body, config.MaxUploadSizeParts)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "expected multipart/form-data with an \"image\" file")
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

// handleCreateContainer creates a standalone container laid out as a rows x cols
// grid and creates its bins in one call (row-major, led_index = y*cols+x).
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
	rows, cols := payload.Rows, payload.Cols
	if rows == 0 {
		rows = 4
	}
	if cols == 0 {
		cols = 4
	}
	if rows < 1 || cols < 1 || rows > maxContainerRows || cols > maxContainerCols || rows*cols > maxContainerBins {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("rows and cols must be between 1 and %d, with at most %d bins", maxContainerRows, maxContainerBins))
		return
	}

	id, err := h.deps.Hardware.CreateStandaloneContainer(r.Context(), name, rows, cols)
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
	bins := make([]gridBin, 0, rows*cols)
	for y := 0; y < rows; y++ {
		for x := 0; x < cols; x++ {
			idx := y*cols + x
			binName := fmt.Sprintf("%d-%d", y+1, x+1)
			if idx < len(payload.BinNames) {
				if n := strings.TrimSpace(payload.BinNames[idx]); n != "" {
					binName = n
				}
			}
			led := idx
			bins = append(bins, gridBin{X: x, Y: y, LedIndex: &led, Width: 1, Name: binName})
		}
	}
	gridJSON, _ := json.Marshal(bins)
	cfgJSON, _ := json.Marshal([]map[string]any{{
		"id":             id,
		"name":           name,
		"segment_id":     0,
		"position_index": 0,
		"config":         mapper.ContainerConfig{Type: "grid", Rows: rows, Cols: cols},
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

// handleUpdateBin renames a bin. Position and LED mapping are preserved.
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
	if payload.Name == nil || strings.TrimSpace(*payload.Name) == "" {
		writeError(w, http.StatusBadRequest, "bin name is required")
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
	if err := h.deps.Store.UpdateBin(r.Context(), db.UpdateBinParams{
		ID:       id,
		Name:     strings.TrimSpace(*payload.Name),
		LedIndex: bin.LedIndex,
		Width:    bin.Width,
		GridX:    bin.GridX,
		GridY:    bin.GridY,
	}); err != nil {
		writeMappedError(w, err, "failed to update bin")
		return
	}
	bin.Name = strings.TrimSpace(*payload.Name)
	writeJSON(w, http.StatusOK, binToResponse(bin))
}
