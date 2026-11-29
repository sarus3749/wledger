package web

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
)

//go:embed static
var embeddedStatic embed.FS

// StaticFS exposes the embedded static assets rooted at the static directory,
// suitable for serving under /static/ via http.StripPrefix("/static/", ...).
var StaticFS fs.FS = mustSub(embeddedStatic, "static")

func mustSub(fsys fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		panic(err)
	}
	return sub
}

// assetVersion identifies the exact content of the embedded static assets. It is
// appended to asset URLs so that browsers and reverse-proxy caches never serve an
// outdated (or previously missing) file after an upgrade.
var assetVersion = computeAssetVersion(StaticFS)

func computeAssetVersion(fsys fs.FS) string {
	h := sha256.New()
	_ = fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		data, readErr := fs.ReadFile(fsys, path)
		if readErr != nil {
			return nil
		}
		h.Write([]byte(path))
		h.Write([]byte{0})
		h.Write(data)
		h.Write([]byte{0})
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))[:10]
}

// AssetVersion returns the short content hash of the embedded static assets.
func AssetVersion() string { return assetVersion }

// Static returns the URL of an embedded asset (for example "/static/js/app.js")
// with the content version appended as a cache-busting query string.
func Static(path string) string { return path + "?v=" + assetVersion }
