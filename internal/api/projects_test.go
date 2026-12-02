package api_test

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/tuxedocurly/wledger/internal/api"
)

func TestAPI_ProjectsAndBOMManagement(t *testing.T) {
	h := newHarness(t, false, false)
	_, wr := seedUserAndToken(t, h.tokenSvc, h.store, "pw@example.com", "editor", "read,write", nil)
	_, ro := seedUserAndToken(t, h.tokenSvc, h.store, "pr@example.com", "viewer", "read", nil)

	// read scope cannot create
	if rr := doAPIRequest(t, h.handler, http.MethodPost, "/api/v1/projects", ro.Plaintext, map[string]any{"name": "x"}); rr.Code != http.StatusForbidden {
		t.Fatalf("read token create expected 403, got %d", rr.Code)
	}
	// name required
	if rr := doAPIRequest(t, h.handler, http.MethodPost, "/api/v1/projects", wr.Plaintext, map[string]any{"name": " "}); rr.Code != http.StatusBadRequest {
		t.Fatalf("empty name expected 400, got %d %s", rr.Code, rr.Body.String())
	}

	rr := doAPIRequest(t, h.handler, http.MethodPost, "/api/v1/projects", wr.Plaintext, map[string]any{
		"name": "Carte capteurs", "description": "v1", "github_repo": "https://github.com/acme/capteurs",
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("create project: %d %s", rr.Code, rr.Body.String())
	}
	var proj api.ProjectSummary
	decodeBody(t, rr, &proj)
	if proj.GitHubRepo != "acme/capteurs" || proj.Status != "draft" {
		t.Fatalf("unexpected project %+v", proj)
	}
	base := "/api/v1/projects/" + strconv.FormatInt(proj.ID, 10)

	// partial update keeps the other fields
	rr = doAPIRequest(t, h.handler, http.MethodPatch, base, wr.Plaintext, map[string]any{"status": "active"})
	if rr.Code != http.StatusOK {
		t.Fatalf("patch project: %d %s", rr.Code, rr.Body.String())
	}
	var detail api.ProjectDetailResponse
	decodeBody(t, rr, &detail)
	if detail.Status != "active" || detail.Name != "Carte capteurs" || detail.GitHubRepo != "acme/capteurs" {
		t.Fatalf("patch lost fields: %+v", detail.ProjectSummary)
	}
	if rr := doAPIRequest(t, h.handler, http.MethodPatch, base, wr.Plaintext, map[string]any{"status": "bogus"}); rr.Code != http.StatusBadRequest {
		t.Fatalf("bad status expected 400, got %d", rr.Code)
	}

	// part to link
	rr = doAPIRequest(t, h.handler, http.MethodPost, "/api/v1/parts", wr.Plaintext, map[string]any{"name": "Résistance 10k"})
	if rr.Code != http.StatusCreated {
		t.Fatalf("create part: %d %s", rr.Code, rr.Body.String())
	}
	var part api.PartDetailResponse
	decodeBody(t, rr, &part)

	// add BOM lines
	rr = doAPIRequest(t, h.handler, http.MethodPost, base+"/bom", wr.Plaintext, map[string]any{"part_id": part.ID, "designator": "R1", "quantity_per_board": 4})
	if rr.Code != http.StatusCreated {
		t.Fatalf("add bom: %d %s", rr.Code, rr.Body.String())
	}
	var line api.BOMItemResponse
	decodeBody(t, rr, &line)
	if line.PartID == nil || *line.PartID != part.ID || line.QuantityPerBoard != 4 {
		t.Fatalf("unexpected line %+v", line)
	}
	if rr := doAPIRequest(t, h.handler, http.MethodPost, base+"/bom", wr.Plaintext, map[string]any{}); rr.Code != http.StatusBadRequest {
		t.Fatalf("empty line expected 400, got %d", rr.Code)
	}
	if rr := doAPIRequest(t, h.handler, http.MethodPost, base+"/bom", wr.Plaintext, map[string]any{"part_id": 99999, "quantity_per_board": 1}); rr.Code == http.StatusCreated {
		t.Fatalf("unknown part must be rejected")
	}
	itemURL := base + "/bom/" + strconv.FormatInt(line.ID, 10)

	// partial edit keeps the link; null unlinks
	rr = doAPIRequest(t, h.handler, http.MethodPatch, itemURL, wr.Plaintext, map[string]any{"quantity_per_board": 6, "notes": "0805"})
	if rr.Code != http.StatusOK {
		t.Fatalf("patch line: %d %s", rr.Code, rr.Body.String())
	}
	decodeBody(t, rr, &line)
	if line.QuantityPerBoard != 6 || line.Notes != "0805" || line.PartID == nil || line.Designator != "R1" {
		t.Fatalf("patch line lost data: %+v", line)
	}
	rr = doAPIRequest(t, h.handler, http.MethodPatch, itemURL, wr.Plaintext, map[string]any{"part_id": nil})
	if rr.Code != http.StatusOK {
		t.Fatalf("unlink: %d %s", rr.Code, rr.Body.String())
	}
	line = api.BOMItemResponse{}
	decodeBody(t, rr, &line)
	if line.PartID != nil || line.Linked {
		t.Fatalf("expected unlinked line, got %+v", line)
	}

	// CSV import (raw body)
	csv := "Designator,MPN,Quantity,Description\nC1,GRM188,2,100nF\nC2,GRM188,1,100nF\n"
	req := httptest.NewRequest(http.MethodPost, base+"/bom/import", strings.NewReader(csv))
	req.Header.Set("Content-Type", "text/csv")
	req.Header.Set("Authorization", "Bearer "+wr.Plaintext)
	irr := httptest.NewRecorder()
	h.handler.ServeHTTP(irr, req)
	if irr.Code != http.StatusCreated {
		t.Fatalf("import: %d %s", irr.Code, irr.Body.String())
	}

	// detail with several boards: stock zero => shortages, not buildable
	rr = doAPIRequest(t, h.handler, http.MethodGet, base+"?boards=3", ro.Plaintext, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("get project: %d %s", rr.Code, rr.Body.String())
	}
	detail = api.ProjectDetailResponse{}
	decodeBody(t, rr, &detail)
	if detail.BoardCount != 3 || len(detail.Items) < 2 || detail.Buildable {
		t.Fatalf("unexpected detail: boards=%d items=%d buildable=%v", detail.BoardCount, len(detail.Items), detail.Buildable)
	}
	if rr := doAPIRequest(t, h.handler, http.MethodGet, base+"?boards=0", ro.Plaintext, nil); rr.Code != http.StatusBadRequest {
		t.Fatalf("boards=0 expected 400, got %d", rr.Code)
	}
	rr = doAPIRequest(t, h.handler, http.MethodGet, base+"/bom", ro.Plaintext, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("list bom: %d", rr.Code)
	}

	// delete a line, then a line of another project is 404
	if rr := doAPIRequest(t, h.handler, http.MethodDelete, itemURL, wr.Plaintext, nil); rr.Code != http.StatusOK {
		t.Fatalf("delete line: %d %s", rr.Code, rr.Body.String())
	}
	if rr := doAPIRequest(t, h.handler, http.MethodDelete, itemURL, wr.Plaintext, nil); rr.Code != http.StatusNotFound {
		t.Fatalf("second delete expected 404, got %d", rr.Code)
	}

	// delete project
	if rr := doAPIRequest(t, h.handler, http.MethodDelete, base, wr.Plaintext, nil); rr.Code != http.StatusOK {
		t.Fatalf("delete project: %d %s", rr.Code, rr.Body.String())
	}
	if rr := doAPIRequest(t, h.handler, http.MethodGet, base, wr.Plaintext, nil); rr.Code != http.StatusNotFound {
		t.Fatalf("deleted project expected 404, got %d", rr.Code)
	}
}
