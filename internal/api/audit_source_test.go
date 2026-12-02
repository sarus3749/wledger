package api_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/tuxedocurly/wledger/internal/audit"
)

func TestAPI_AuditLogsRecordTheirSource(t *testing.T) {
	h := newHarness(t, false, false)
	_, wr := seedUserAndToken(t, h.tokenSvc, h.store, "src@example.com", "editor", "read,write", nil)

	if rr := doAPIRequest(t, h.handler, http.MethodPost, "/api/v1/parts", wr.Plaintext, map[string]any{"name": "Via API"}); rr.Code != http.StatusCreated {
		t.Fatalf("create part: %d %s", rr.Code, rr.Body.String())
	}
	// An action done without the API marker (the website) is recorded as web.
	audit.Log(context.Background(), h.store, "CREATE", "PART", 1, "from the site", nil, nil)

	logs, err := h.store.GetAllAuditLogs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var api, web int
	for _, l := range logs {
		switch l.Source {
		case "api":
			api++
		case "web":
			web++
		default:
			t.Fatalf("unexpected source %q", l.Source)
		}
	}
	if api == 0 || web == 0 {
		t.Fatalf("expected both sources, got api=%d web=%d", api, web)
	}
}
