// Package mcpserver exposes the REST API as a Model Context Protocol (MCP) server over
// Streamable HTTP. Every tool call is replayed in-process against the REST API with the
// caller's own bearer token, so scopes, validation and audit logging behave exactly as for
// direct API calls (audit entries are recorded with the "api" source).
package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var pathParam = regexp.MustCompile(`\{([a-z_]+)\}`)

// Handler returns the MCP endpoint. api is the REST API router (paths like "/parts").
func Handler(api http.Handler, version string, logger *slog.Logger) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "wledger", Version: version}, nil)
	for _, t := range tools() {
		t := t
		server.AddTool(&mcp.Tool{
			Name:        t.Name,
			Description: t.Desc,
			InputSchema: schemaFor(t),
			Annotations: &mcp.ToolAnnotations{
				ReadOnlyHint:    t.ReadOnly,
				DestructiveHint: boolPtr(t.Destroys),
			},
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return call(ctx, api, t, req), nil
		})
	}

	streamable := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(strings.ToLower(auth), "bearer ") {
			unauthorized(w)
			return
		}
		// Reject unknown / revoked tokens up front with a cheap authenticated read.
		probe := httptest.NewRecorder()
		pr := httptest.NewRequest(http.MethodGet, "/controllers", nil)
		pr = pr.WithContext(freshRouting(r.Context()))
		pr.Header.Set("Authorization", auth)
		api.ServeHTTP(probe, pr)
		if probe.Code == http.StatusUnauthorized {
			unauthorized(w)
			return
		}
		streamable.ServeHTTP(w, r)
	})
}

// freshRouting drops the chi routing state inherited from the outer /mcp request. Without it the
// REST router would reuse the outer method and path (POST /mcp) instead of the replayed ones.
func freshRouting(ctx context.Context) context.Context {
	return context.WithValue(ctx, chi.RouteCtxKey, (*chi.Context)(nil))
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="wledger"`)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(`{"error":"a valid bearer API token is required"}`))
}

func boolPtr(b bool) *bool { return &b }

func schemaFor(t tool) map[string]any {
	props := map[string]any{}
	for name, p := range t.Props {
		entry := map[string]any{"description": p.Desc}
		if p.Type != "" {
			entry["type"] = p.Type
		}
		props[name] = entry
	}
	schema := map[string]any{"type": "object", "properties": props}
	if len(t.Required) > 0 {
		schema["required"] = t.Required
	}
	return schema
}

func call(ctx context.Context, api http.Handler, t tool, req *mcp.CallToolRequest) *mcp.CallToolResult {
	args := map[string]json.RawMessage{}
	if raw := req.Params.Arguments; len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return failure("arguments must be a JSON object")
		}
	}
	for _, name := range t.Required {
		if _, ok := args[name]; !ok {
			return failure(fmt.Sprintf("missing required argument %q", name))
		}
	}

	used := map[string]bool{}
	var pathErr string
	path := pathParam.ReplaceAllStringFunc(t.Path, func(m string) string {
		name := m[1 : len(m)-1]
		used[name] = true
		raw, ok := args[name]
		if !ok {
			pathErr = "missing required argument " + name
			return m
		}
		var id int64
		if err := json.Unmarshal(raw, &id); err != nil || id <= 0 {
			pathErr = name + " must be a positive integer"
		}
		return fmt.Sprint(id)
	})
	if pathErr != "" {
		return failure(pathErr)
	}

	q := url.Values{}
	for _, name := range t.Query {
		used[name] = true
		if raw, ok := args[name]; ok {
			q.Set(name, scalar(raw))
		}
	}
	target := path
	if len(q) > 0 {
		target += "?" + q.Encode()
	}

	var body io.Reader
	contentType := ""
	switch {
	case t.RawBody != "":
		used[t.RawBody] = true
		body = strings.NewReader(scalar(args[t.RawBody]))
		contentType = "text/csv"
	case t.Method != http.MethodGet && t.Method != http.MethodDelete:
		rest := map[string]json.RawMessage{}
		for k, v := range args {
			if !used[k] {
				rest[k] = v
			}
		}
		b, _ := json.Marshal(rest)
		body = bytes.NewReader(b)
		contentType = "application/json"
	}

	hreq := httptest.NewRequest(t.Method, target, body).WithContext(freshRouting(ctx))
	if contentType != "" {
		hreq.Header.Set("Content-Type", contentType)
	}
	if req.Extra != nil {
		if auth := req.Extra.Header.Get("Authorization"); auth != "" {
			hreq.Header.Set("Authorization", auth)
		}
	}
	rec := httptest.NewRecorder()
	api.ServeHTTP(rec, hreq)

	text := strings.TrimSpace(rec.Body.String())
	if text == "" {
		text = fmt.Sprintf(`{"status": %d}`, rec.Code)
	}
	res := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
	if rec.Code >= 400 {
		res.IsError = true
	}
	return res
}

func failure(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: msg}}}
}

// scalar renders a JSON value as plain text (strings unquoted).
func scalar(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return strings.TrimSpace(string(raw))
}
