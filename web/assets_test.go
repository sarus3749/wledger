package web

import (
	"io/fs"
	"testing"
	"testing/fstest"
)

func TestStaticFS_RequiredAssetsExist(t *testing.T) {
	if StaticFS == nil {
		t.Fatal("StaticFS is nil")
	}

	required := []string{
		"vendor/htmx.min.js",
		"vendor/alpine.min.js",
		"vendor/Sortable.min.js",
		"vendor/html5-qrcode.min.js",
		"js/toast.js",
		"js/barcode_scanner.js",
		"css/output.css",
	}

	for _, name := range required {
		data, err := fs.ReadFile(StaticFS, name)
		if err != nil {
			t.Errorf("fs.ReadFile(StaticFS, %q) failed: %v", name, err)
			continue
		}
		if len(data) == 0 {
			t.Errorf("embedded asset %q is empty", name)
		}
	}
}

func TestAssetVersion_ChangesWithContent(t *testing.T) {
	a := computeAssetVersion(fstest.MapFS{"js/app.js": {Data: []byte("one")}})
	same := computeAssetVersion(fstest.MapFS{"js/app.js": {Data: []byte("one")}})
	edited := computeAssetVersion(fstest.MapFS{"js/app.js": {Data: []byte("two")}})
	renamed := computeAssetVersion(fstest.MapFS{"js/other.js": {Data: []byte("one")}})
	if a != same {
		t.Fatal("version must be deterministic for identical content")
	}
	if a == edited || a == renamed {
		t.Fatal("version must change when a file's content or name changes")
	}
	if len(a) != 10 {
		t.Fatalf("expected a 10 character version, got %q", a)
	}
}

func TestStatic_AppendsVersion(t *testing.T) {
	if AssetVersion() == "" {
		t.Fatal("embedded assets must have a version")
	}
	if got, want := Static("/static/js/image_editor.js"), "/static/js/image_editor.js?v="+AssetVersion(); got != want {
		t.Fatalf("Static() = %q, want %q", got, want)
	}
}
