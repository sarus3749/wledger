package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/tuxedocurly/wledger/internal/config"
	"github.com/tuxedocurly/wledger/internal/db"
	"github.com/tuxedocurly/wledger/internal/projects"
)

// OptionalID distinguishes an absent JSON field from an explicit null (used to unlink a part).
type OptionalID struct {
	Set   bool
	Value *int64
}

// UnmarshalJSON records that the field was present, with a nil Value for null.
func (o *OptionalID) UnmarshalJSON(b []byte) error {
	o.Set = true
	if bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
		o.Value = nil
		return nil
	}
	var v int64
	if err := json.Unmarshal(b, &v); err != nil {
		return errors.New("part_id must be an integer or null")
	}
	o.Value = &v
	return nil
}

// CreateProjectPayload is the body of POST /api/v1/projects.
type CreateProjectPayload struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Status      string `json:"status"`
	GitHubRepo  string `json:"github_repo"`
}

// UpdateProjectPayload is the body of PATCH /api/v1/projects/{id}; omitted fields are kept.
type UpdateProjectPayload struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Status      *string `json:"status"`
	GitHubRepo  *string `json:"github_repo"`
}

// CreateBOMItemPayload is the body of POST /api/v1/projects/{id}/bom.
type CreateBOMItemPayload struct {
	PartID           *int64 `json:"part_id"`
	Designator       string `json:"designator"`
	MPN              string `json:"mpn"`
	Description      string `json:"description"`
	QuantityPerBoard *int64 `json:"quantity_per_board"`
	Notes            string `json:"notes"`
}

// UpdateBOMItemPayload is the body of PATCH /api/v1/projects/{id}/bom/{item_id}.
// Omitted fields are kept; "part_id": null unlinks the inventory part.
type UpdateBOMItemPayload struct {
	PartID           OptionalID `json:"part_id"`
	Designator       *string    `json:"designator"`
	MPN              *string    `json:"mpn"`
	Description      *string    `json:"description"`
	QuantityPerBoard *int64     `json:"quantity_per_board"`
	Notes            *string    `json:"notes"`
}

// BOMLocationResponse is a bin holding stock for a BOM line.
type BOMLocationResponse struct {
	BinID         int64  `json:"bin_id"`
	BinName       string `json:"bin_name,omitempty"`
	ContainerID   int64  `json:"container_id"`
	ContainerName string `json:"container_name,omitempty"`
	Quantity      int64  `json:"quantity"`
	Orphaned      bool   `json:"orphaned,omitempty"`
}

// BOMItemResponse is one BOM line with stock figures for the requested board count.
type BOMItemResponse struct {
	ID               int64                 `json:"id"`
	ProjectID        int64                 `json:"project_id"`
	PartID           *int64                `json:"part_id"`
	PartName         string                `json:"part_name,omitempty"`
	PartNumber       string                `json:"part_number,omitempty"`
	Designator       string                `json:"designator,omitempty"`
	MPN              string                `json:"mpn,omitempty"`
	Description      string                `json:"description,omitempty"`
	Notes            string                `json:"notes,omitempty"`
	QuantityPerBoard int64                 `json:"quantity_per_board"`
	RequiredQuantity int64                 `json:"required_quantity"`
	AvailableStock   int64                 `json:"available_stock"`
	ShortageQuantity int64                 `json:"shortage_quantity"`
	HasShortage      bool                  `json:"has_shortage"`
	Linked           bool                  `json:"linked"`
	UnitCost         float64               `json:"unit_cost,omitempty"`
	Locations        []BOMLocationResponse `json:"locations"`
}

// ProjectShortageResponse describes what blocks a build.
type ProjectShortageResponse struct {
	PartID           *int64 `json:"part_id"`
	Name             string `json:"name,omitempty"`
	Designators      string `json:"designators,omitempty"`
	RequiredQuantity int64  `json:"required_quantity"`
	AvailableStock   int64  `json:"available_stock"`
	ShortageQuantity int64  `json:"shortage_quantity"`
	Unlinked         bool   `json:"unlinked,omitempty"`
}

// ProjectDetailResponse is a project with its BOM evaluated for BoardCount boards.
type ProjectDetailResponse struct {
	ProjectSummary
	BoardCount int64                     `json:"board_count"`
	Buildable  bool                      `json:"buildable"`
	TotalCost  float64                   `json:"total_cost"`
	Items      []BOMItemResponse         `json:"bom"`
	Shortages  []ProjectShortageResponse `json:"shortages"`
}

func projectToSummary(p db.Project, bomCount int) ProjectSummary {
	s := ProjectSummary{
		ID:           p.ID,
		Name:         p.Name,
		Description:  p.Description.String,
		Status:       p.Status,
		BOMItemCount: int64(bomCount),
		GitHubRepo:   p.GithubRepo.String,
	}
	if p.CreatedAt.Valid {
		t := p.CreatedAt.Time.UTC()
		s.CreatedAt = &t
	}
	if p.UpdatedAt.Valid {
		t := p.UpdatedAt.Time.UTC()
		s.UpdatedAt = &t
	}
	return s
}

func bomRowToResponse(i projects.BOMItemDetail) BOMItemResponse {
	out := BOMItemResponse{
		ID:               i.ID,
		ProjectID:        i.ProjectID,
		PartID:           i.PartID,
		PartName:         i.PartName,
		PartNumber:       i.ResolvedPartNumber,
		Designator:       i.Designator,
		MPN:              i.MPN,
		Description:      i.Description,
		Notes:            i.Notes,
		QuantityPerBoard: i.QuantityPerBoard,
		RequiredQuantity: i.RequiredQuantity,
		AvailableStock:   i.AvailableStock,
		ShortageQuantity: i.ShortageQuantity,
		HasShortage:      i.HasShortage,
		Linked:           i.IsLinked,
		UnitCost:         i.UnitCost,
		Locations:        []BOMLocationResponse{},
	}
	for _, l := range i.Locations {
		out.Locations = append(out.Locations, BOMLocationResponse{
			BinID: l.BinID, BinName: l.BinName, ContainerID: l.ContainerID,
			ContainerName: l.ContainerName, Quantity: l.Quantity, Orphaned: l.IsOrphaned,
		})
	}
	return out
}

func bomItemRecord(it db.ProjectBomItem) BOMItemResponse {
	r := BOMItemResponse{
		ID:               it.ID,
		ProjectID:        it.ProjectID,
		Designator:       it.Designator.String,
		MPN:              it.Mpn.String,
		Description:      it.Description.String,
		Notes:            it.Notes.String,
		QuantityPerBoard: it.QuantityPerBoard,
		Linked:           it.PartID.Valid,
		Locations:        []BOMLocationResponse{},
	}
	if it.PartID.Valid {
		id := it.PartID.Int64
		r.PartID = &id
	}
	return r
}

func (h *apiHandler) projectsService(w http.ResponseWriter) (projects.Service, bool) {
	if h.deps.ProjectService == nil {
		writeError(w, http.StatusNotImplemented, "project service not configured")
		return nil, false
	}
	return h.deps.ProjectService, true
}

// loadProjectDetail renders a project with its BOM for boards boards.
func (h *apiHandler) loadProjectDetail(r *http.Request, svc projects.Service, id, boards int64) (ProjectDetailResponse, error) {
	d, err := svc.GetProjectDetail(r.Context(), id, boards)
	if err != nil {
		return ProjectDetailResponse{}, err
	}
	out := ProjectDetailResponse{
		ProjectSummary: projectToSummary(d.Project, len(d.Items)),
		BoardCount:     d.BoardCount,
		Buildable:      d.Buildable,
		TotalCost:      d.TotalCost,
		Items:          []BOMItemResponse{},
		Shortages:      []ProjectShortageResponse{},
	}
	for _, it := range d.Items {
		out.Items = append(out.Items, bomRowToResponse(it))
	}
	for _, s := range d.Shortages {
		out.Shortages = append(out.Shortages, ProjectShortageResponse{
			PartID: s.PartID, Name: s.DisplayName, Designators: s.Designators,
			RequiredQuantity: s.RequiredQuantity, AvailableStock: s.AvailableStock,
			ShortageQuantity: s.ShortageQuantity, Unlinked: s.Unlinked,
		})
	}
	return out, nil
}

func (h *apiHandler) handleGetProject(w http.ResponseWriter, r *http.Request) {
	svc, ok := h.projectsService(w)
	if !ok {
		return
	}
	id, err := parsePositiveID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	boards := int64(1)
	if raw := r.URL.Query().Get("boards"); raw != "" {
		n, perr := strconv.ParseInt(raw, 10, 64)
		if perr != nil || n < 1 || n > 100000 {
			writeError(w, http.StatusBadRequest, "boards must be a positive integer")
			return
		}
		boards = n
	}
	out, err := h.loadProjectDetail(r, svc, id, boards)
	if err != nil {
		writeMappedError(w, err, "failed to load project")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *apiHandler) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	svc, ok := h.projectsService(w)
	if !ok {
		return
	}
	var p CreateProjectPayload
	if err := decodeJSON(r, &p, false); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	created, err := svc.CreateProject(r.Context(), projects.CreateProjectRequest{
		Name: p.Name, Description: p.Description, Status: p.Status, GitHubRepo: p.GitHubRepo,
	})
	if err != nil {
		writeMappedError(w, err, "failed to create project")
		return
	}
	writeJSON(w, http.StatusCreated, projectToSummary(created, 0))
}

func (h *apiHandler) handleUpdateProject(w http.ResponseWriter, r *http.Request) {
	svc, ok := h.projectsService(w)
	if !ok {
		return
	}
	id, err := parsePositiveID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var p UpdateProjectPayload
	if err := decodeJSON(r, &p, false); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if p.Name == nil && p.Description == nil && p.Status == nil && p.GitHubRepo == nil {
		writeError(w, http.StatusBadRequest, "provide name, description, status or github_repo")
		return
	}
	cur, err := svc.GetProject(r.Context(), id)
	if err != nil {
		writeMappedError(w, err, "failed to load project")
		return
	}
	req := projects.UpdateProjectRequest{
		ID: id, Name: cur.Name, Description: cur.Description.String,
		Status: cur.Status, GitHubRepo: cur.GithubRepo.String,
	}
	if p.Name != nil {
		req.Name = *p.Name
	}
	if p.Description != nil {
		req.Description = *p.Description
	}
	if p.Status != nil {
		req.Status = *p.Status
	}
	if p.GitHubRepo != nil {
		req.GitHubRepo = *p.GitHubRepo
	}
	if err := svc.UpdateProject(r.Context(), req); err != nil {
		writeMappedError(w, err, "failed to update project")
		return
	}
	out, err := h.loadProjectDetail(r, svc, id, 1)
	if err != nil {
		writeMappedError(w, err, "failed to load project")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *apiHandler) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	svc, ok := h.projectsService(w)
	if !ok {
		return
	}
	id, err := parsePositiveID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := svc.DeleteProject(r.Context(), id); err != nil {
		writeMappedError(w, err, "failed to delete project")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (h *apiHandler) handleListBOM(w http.ResponseWriter, r *http.Request) {
	svc, ok := h.projectsService(w)
	if !ok {
		return
	}
	id, err := parsePositiveID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	out, err := h.loadProjectDetail(r, svc, id, 1)
	if err != nil {
		writeMappedError(w, err, "failed to load BOM")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"bom": out.Items, "count": len(out.Items)})
}

func (h *apiHandler) handleCreateBOMItem(w http.ResponseWriter, r *http.Request) {
	svc, ok := h.projectsService(w)
	if !ok {
		return
	}
	pid, err := parsePositiveID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var p CreateBOMItemPayload
	if err := decodeJSON(r, &p, false); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	qty := int64(1)
	if p.QuantityPerBoard != nil {
		qty = *p.QuantityPerBoard
	}
	item, err := svc.AddBOMItem(r.Context(), projects.AddBOMItemRequest{
		ProjectID: pid, PartID: p.PartID, Designator: p.Designator, MPN: p.MPN,
		Description: p.Description, QuantityPerBoard: qty, Notes: p.Notes,
	})
	if err != nil {
		writeMappedError(w, err, "failed to add BOM item")
		return
	}
	writeJSON(w, http.StatusCreated, bomItemRecord(item))
}

func (h *apiHandler) handleUpdateBOMItem(w http.ResponseWriter, r *http.Request) {
	svc, ok := h.projectsService(w)
	if !ok {
		return
	}
	pid, err := parsePositiveID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	iid, err := parsePositiveID(chi.URLParam(r, "item_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var p UpdateBOMItemPayload
	if err := decodeJSON(r, &p, false); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !p.PartID.Set && p.Designator == nil && p.MPN == nil && p.Description == nil && p.QuantityPerBoard == nil && p.Notes == nil {
		writeError(w, http.StatusBadRequest, "provide at least one field to change")
		return
	}
	cur, err := svc.GetBOMItem(r.Context(), iid)
	if err != nil {
		writeMappedError(w, err, "failed to load BOM item")
		return
	}
	if cur.ProjectID != pid {
		writeError(w, http.StatusNotFound, "BOM item not found in this project")
		return
	}
	req := projects.UpdateBOMItemRequest{
		ProjectID: pid, ID: iid, Designator: cur.Designator.String, MPN: cur.Mpn.String,
		Description: cur.Description.String, QuantityPerBoard: cur.QuantityPerBoard, Notes: cur.Notes.String,
	}
	if cur.PartID.Valid {
		v := cur.PartID.Int64
		req.PartID = &v
	}
	if p.PartID.Set {
		req.PartID = p.PartID.Value
	}
	if p.Designator != nil {
		req.Designator = *p.Designator
	}
	if p.MPN != nil {
		req.MPN = *p.MPN
	}
	if p.Description != nil {
		req.Description = *p.Description
	}
	if p.QuantityPerBoard != nil {
		req.QuantityPerBoard = *p.QuantityPerBoard
	}
	if p.Notes != nil {
		req.Notes = *p.Notes
	}
	if err := svc.UpdateBOMItem(r.Context(), req); err != nil {
		writeMappedError(w, err, "failed to update BOM item")
		return
	}
	item, err := svc.GetBOMItem(r.Context(), iid)
	if err != nil {
		writeMappedError(w, err, "failed to load BOM item")
		return
	}
	writeJSON(w, http.StatusOK, bomItemRecord(item))
}

func (h *apiHandler) handleDeleteBOMItem(w http.ResponseWriter, r *http.Request) {
	svc, ok := h.projectsService(w)
	if !ok {
		return
	}
	pid, err := parsePositiveID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	iid, err := parsePositiveID(chi.URLParam(r, "item_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := svc.DeleteBOMItem(r.Context(), pid, iid); err != nil {
		writeMappedError(w, err, "failed to delete BOM item")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": iid})
}

// handleImportBOM imports a CSV BOM. The body is the raw CSV (text/csv) or a multipart form with a "file" field.
func (h *apiHandler) handleImportBOM(w http.ResponseWriter, r *http.Request) {
	svc, ok := h.projectsService(w)
	if !ok {
		return
	}
	pid, err := parsePositiveID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, config.MaxUploadSizeParts)
	var src io.Reader = r.Body
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		f, _, ferr := r.FormFile("file")
		if ferr != nil {
			writeError(w, http.StatusBadRequest, "multipart field \"file\" is required")
			return
		}
		defer f.Close()
		src = f
	}
	res, err := svc.ImportCSV(r.Context(), pid, src)
	if err != nil {
		writeMappedError(w, err, "failed to import BOM")
		return
	}
	items := make([]BOMItemResponse, 0, len(res.Items))
	for _, it := range res.Items {
		items = append(items, bomItemRecord(it))
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"imported": res.ImportedCount, "matched": res.MatchedCount,
		"unmatched": res.UnmatchedCount, "items": items,
	})
}

func (h *apiHandler) handleLocateBOMItem(w http.ResponseWriter, r *http.Request) {
	svc, ok := h.projectsService(w)
	if !ok {
		return
	}
	pid, err := parsePositiveID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	iid, err := parsePositiveID(chi.URLParam(r, "item_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := svc.LocateBOMItemForProject(r.Context(), pid, iid); err != nil {
		writeMappedError(w, err, "failed to locate BOM item")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "locating", "bom_item_id": iid})
}
