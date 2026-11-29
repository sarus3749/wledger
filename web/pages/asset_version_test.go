package pages

import (
	"bytes"
	"strings"
	"testing"

	"github.com/tuxedocurly/wledger/internal/auth"
	"github.com/tuxedocurly/wledger/internal/db"
	"github.com/tuxedocurly/wledger/web"
)

func TestLayout_AssetsAreVersioned(t *testing.T) {
	var buf bytes.Buffer
	admin := auth.User{ID: 1, Email: "a@test.com", Role: "admin"}
	if err := Settings(admin, db.Setting{Currency: "USD"}, nil).Render(renderCtx(t, "USD"), &buf); err != nil {
		t.Fatalf("render: %v", err)
	}
	html := buf.String()
	v := "?v=" + web.AssetVersion()
	for _, want := range []string{"/static/css/output.css" + v, "/static/js/theme.js" + v, "/static/vendor/htmx.min.js" + v} {
		if !strings.Contains(html, want) {
			t.Errorf("layout is missing versioned asset %q", want)
		}
	}
	if strings.Contains(html, `/static/js/theme.js"`) || strings.Contains(html, `output.css"`) {
		t.Error("layout still references an unversioned asset")
	}
}
