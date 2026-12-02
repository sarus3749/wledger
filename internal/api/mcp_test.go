package api_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/tuxedocurly/wledger/internal/mcpserver"
)

type rpcResponse struct {
	Result struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	} `json:"result"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func TestMCP_ToolsReplayTheRESTAPI(t *testing.T) {
	h := newHarness(t, false, false)
	_, wr := seedUserAndToken(t, h.tokenSvc, h.store, "mcp@example.com", "editor", "read,write", nil)
	_, ro := seedUserAndToken(t, h.tokenSvc, h.store, "mcpro@example.com", "viewer", "read", nil)

	// The harness mounts the API under /api/v1; the MCP package replays paths like /parts.
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.URL.Path = "/api/v1" + r.URL.Path
		h.handler.ServeHTTP(w, r)
	})
	mcpHandler := mcpserver.Handler(api, "test", nil)

	rpc := func(token, method string, params any) (*httptest.ResponseRecorder, rpcResponse) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rr := httptest.NewRecorder()
		mcpHandler.ServeHTTP(rr, req)
		var out rpcResponse
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		return rr, out
	}
	callTool := func(token, name string, args map[string]any) rpcResponse {
		t.Helper()
		rr, out := rpc(token, "tools/call", map[string]any{"name": name, "arguments": args})
		if rr.Code != http.StatusOK || out.Error != nil {
			t.Fatalf("tools/call %s: %d %s", name, rr.Code, rr.Body.String())
		}
		return out
	}

	// No token / bad token -> 401.
	if rr, _ := rpc("", "tools/list", nil); rr.Code != http.StatusUnauthorized {
		t.Fatalf("no token expected 401, got %d", rr.Code)
	}
	if rr, _ := rpc("wlg_nope", "tools/list", nil); rr.Code != http.StatusUnauthorized {
		t.Fatalf("bad token expected 401, got %d", rr.Code)
	}

	// Tool list covers the main areas.
	rr, list := rpc(ro.Plaintext, "tools/list", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("tools/list: %d %s", rr.Code, rr.Body.String())
	}
	names := map[string]bool{}
	for _, tl := range list.Result.Tools {
		names[tl.Name] = true
	}
	for _, want := range []string{"list_parts", "create_project", "add_bom_item", "update_bom_item", "import_bom_csv", "build_project", "update_bin"} {
		if !names[want] {
			t.Errorf("tool %q missing", want)
		}
	}

	// A read-only token cannot write: the API's scope error comes back as a tool error.
	if res := callTool(ro.Plaintext, "create_project", map[string]any{"name": "Nope"}); !res.Result.IsError {
		t.Fatalf("read-only token must not create a project: %+v", res.Result)
	}

	// Full project + BOM workflow through the tools.
	res := callTool(wr.Plaintext, "create_project", map[string]any{"name": "Via MCP", "github_repo": "acme/board"})
	if res.Result.IsError {
		t.Fatalf("create_project: %s", res.Result.Content[0].Text)
	}
	var proj struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal([]byte(res.Result.Content[0].Text), &proj)
	if proj.ID == 0 {
		t.Fatalf("no project id in %s", res.Result.Content[0].Text)
	}

	res = callTool(wr.Plaintext, "create_part", map[string]any{"name": "Résistance 1k"})
	var part struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal([]byte(res.Result.Content[0].Text), &part)

	res = callTool(wr.Plaintext, "add_bom_item", map[string]any{"project_id": proj.ID, "part_id": part.ID, "designator": "R1", "quantity_per_board": 2})
	if res.Result.IsError {
		t.Fatalf("add_bom_item: %s", res.Result.Content[0].Text)
	}
	var line struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal([]byte(res.Result.Content[0].Text), &line)

	// part_id null unlinks (the partial-update semantics survive the MCP layer).
	res = callTool(wr.Plaintext, "update_bom_item", map[string]any{"project_id": proj.ID, "item_id": line.ID, "part_id": nil})
	if res.Result.IsError || !strings.Contains(res.Result.Content[0].Text, `"linked":false`) {
		t.Fatalf("unlink failed: %s", res.Result.Content[0].Text)
	}

	res = callTool(wr.Plaintext, "import_bom_csv", map[string]any{"project_id": proj.ID, "csv": "Designator,MPN,Quantity\nC1,GRM188,2\n"})
	if res.Result.IsError {
		t.Fatalf("import_bom_csv: %s", res.Result.Content[0].Text)
	}

	res = callTool(wr.Plaintext, "get_project", map[string]any{"project_id": proj.ID, "boards": 3})
	if res.Result.IsError || !strings.Contains(res.Result.Content[0].Text, `"board_count":3`) {
		t.Fatalf("get_project: %s", res.Result.Content[0].Text)
	}

	// Argument validation happens before the API is called.
	if res := callTool(wr.Plaintext, "get_project", map[string]any{}); !res.Result.IsError {
		t.Fatalf("missing project_id must be an error")
	}
	if res := callTool(wr.Plaintext, "get_project", map[string]any{"project_id": 0}); !res.Result.IsError {
		t.Fatalf("project_id 0 must be an error")
	}
}

func TestMCP_ReadToolsWithoutArguments(t *testing.T) {
	h := newHarness(t, false, false)
	_, wr := seedUserAndToken(t, h.tokenSvc, h.store, "mcp0@example.com", "editor", "read,write", nil)
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.URL.Path = "/api/v1" + r.URL.Path
		h.handler.ServeHTTP(w, r)
	})
	mcpHandler := mcpserver.Handler(api, "test", nil)
	for _, args := range []string{`{"name":"list_projects"}`, `{"name":"list_projects","arguments":{}}`, `{"name":"list_projects","arguments":null}`, `{"name":"list_racks"}`, `{"name":"list_parts"}`} {
		body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":` + args + `}`
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Authorization", "Bearer "+wr.Plaintext)
		rr := httptest.NewRecorder()
		mcpHandler.ServeHTTP(rr, req)
		var out rpcResponse
		if rr.Code != http.StatusOK {
			t.Errorf("%s -> HTTP %d %s", args, rr.Code, rr.Body.String())
			continue
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
			t.Errorf("%s -> undecodable response %q: %v", args, rr.Body.String(), err)
			continue
		}
		if out.Result.IsError || out.Error != nil {
			t.Errorf("%s -> %d %s", args, rr.Code, rr.Body.String())
		}
	}
}

// The MCP endpoint is mounted on a chi router in production; replayed API calls must not
// inherit that router's method/path state.
func TestMCP_ReplayUnderChiRouter(t *testing.T) {
	h := newHarness(t, false, false)
	_, wr := seedUserAndToken(t, h.tokenSvc, h.store, "mcpchi@example.com", "editor", "read,write", nil)
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.URL.Path = "/api/v1" + r.URL.Path
		h.handler.ServeHTTP(w, r)
	})
	outer := chi.NewRouter()
	outer.Handle("/mcp", mcpserver.Handler(api, "test", nil))

	call := func(name string, args map[string]any) rpcResponse {
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
		req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Authorization", "Bearer "+wr.Plaintext)
		rr := httptest.NewRecorder()
		outer.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("%s: HTTP %d %s", name, rr.Code, rr.Body.String())
		}
		var out rpcResponse
		if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s: undecodable response %q: %v", name, rr.Body.String(), err)
		}
		if out.Error != nil {
			t.Fatalf("%s: JSON-RPC error %q", name, out.Error.Message)
		}
		if len(out.Result.Content) == 0 {
			t.Fatalf("%s: empty tool result", name)
		}
		return out
	}

	if res := call("list_projects", map[string]any{}); res.Result.IsError {
		t.Fatalf("list_projects under chi: %s", res.Result.Content[0].Text)
	}
	if res := call("list_racks", nil); res.Result.IsError {
		t.Fatalf("list_racks under chi: %s", res.Result.Content[0].Text)
	}
	res := call("create_project", map[string]any{"name": "Under chi"})
	var proj struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal([]byte(res.Result.Content[0].Text), &proj)
	if res.Result.IsError || proj.ID == 0 {
		t.Fatalf("create_project under chi: %s", res.Result.Content[0].Text)
	}
	if res := call("get_project", map[string]any{"project_id": proj.ID}); res.Result.IsError {
		t.Fatalf("get_project under chi: %s", res.Result.Content[0].Text)
	}
}
