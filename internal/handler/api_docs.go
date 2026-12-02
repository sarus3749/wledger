package handler

import (
	"net/http"

	"github.com/tuxedocurly/wledger/internal/auth"
	"github.com/tuxedocurly/wledger/web/pages"
)

// HandleAPIDocs GET /api-docs renders the REST API reference.
func (h *Handler) HandleAPIDocs(w http.ResponseWriter, r *http.Request) {
	user := auth.GetUserFromRequest(r)
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	pages.APIDocs(user, scheme+"://"+r.Host).Render(r.Context(), w)
}
