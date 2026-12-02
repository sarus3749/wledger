package pages

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/tuxedocurly/wledger/internal/auth"
)

func TestAPIDocsRendersEveryEndpoint(t *testing.T) {
	var buf bytes.Buffer
	if err := APIDocs(auth.User{}, "https://wledger.example").Render(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "https://wledger.example/api/v1") {
		t.Fatalf("base URL missing")
	}
	for _, g := range APIReference {
		for _, e := range g.Endpoints {
			if !strings.Contains(out, "/api/v1"+e.Path) {
				t.Errorf("endpoint %s %s not rendered", e.Method, e.Path)
			}
		}
	}
}
