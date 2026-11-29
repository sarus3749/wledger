package images

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/disintegration/imaging"
)

// inTempDir runs a test from an empty working directory so the default relative
// upload directory (./app/uploads/images) is isolated.
func inTempDir(t *testing.T) {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })
	if err := Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
}

func widePNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 800, 400))
	for y := 0; y < 400; y++ {
		for x := 0; x < 800; x++ {
			img.Set(x, y, color.RGBA{R: 200, G: 30, B: 30, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func imageSize(t *testing.T, path string) (int, int) {
	t.Helper()
	img, err := imaging.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	b := img.Bounds()
	return b.Dx(), b.Dy()
}

func TestProcessUpload_ThumbnailKeepsAspectRatio(t *testing.T) {
	inTempDir(t)
	name, err := ProcessUpload(bytesMultipartFile{bytes.NewReader(widePNG(t))}, &multipart.FileHeader{Filename: "wide.png"})
	if err != nil {
		t.Fatalf("ProcessUpload: %v", err)
	}
	w, h := imageSize(t, filepath.Join("app/uploads/images", strings.TrimSuffix(name, ".jpg")+"_thumb.jpg"))
	if w != 300 || h != 150 {
		t.Fatalf("an 800x400 image must give a 300x150 thumbnail (no square crop), got %dx%d", w, h)
	}
}

func TestCopyImage_DuplicatesMainAndThumbnail(t *testing.T) {
	inTempDir(t)
	name, err := ProcessUpload(bytesMultipartFile{bytes.NewReader(widePNG(t))}, &multipart.FileHeader{Filename: "wide.png"})
	if err != nil {
		t.Fatalf("ProcessUpload: %v", err)
	}
	copyName, err := CopyImage("/uploads/images/" + name)
	if err != nil {
		t.Fatalf("CopyImage: %v", err)
	}
	if copyName == name {
		t.Fatal("the copy must have a new file name")
	}
	for _, f := range []string{copyName, strings.TrimSuffix(copyName, ".jpg") + "_thumb.jpg"} {
		if _, err := os.Stat(filepath.Join("app/uploads/images", f)); err != nil {
			t.Fatalf("expected %s on disk: %v", f, err)
		}
	}
	// Deleting the copy must not touch the original.
	DeleteByWebPath("/uploads/images/" + copyName)
	if _, err := os.Stat(filepath.Join("app/uploads/images", name)); err != nil {
		t.Fatalf("original image was removed with the copy: %v", err)
	}
	if _, err := CopyImage(""); err == nil {
		t.Fatal("copying an empty path must fail")
	}
	if _, err := CopyImage("/uploads/images/missing.jpg"); err == nil {
		t.Fatal("copying a missing file must fail")
	}
}

func TestRegenerateThumbnails_ReplacesCroppedThumbnails(t *testing.T) {
	inTempDir(t)
	name, err := ProcessUpload(bytesMultipartFile{bytes.NewReader(widePNG(t))}, &multipart.FileHeader{Filename: "wide.png"})
	if err != nil {
		t.Fatalf("ProcessUpload: %v", err)
	}
	thumb := filepath.Join("app/uploads/images", strings.TrimSuffix(name, ".jpg")+"_thumb.jpg")
	// Simulate an old square-cropped thumbnail.
	old := imaging.Thumbnail(image.NewRGBA(image.Rect(0, 0, 800, 400)), 300, 300, imaging.Lanczos)
	if err := imaging.Save(old, thumb); err != nil {
		t.Fatal(err)
	}
	if w, h := imageSize(t, thumb); w != 300 || h != 300 {
		t.Fatalf("setup: expected an old 300x300 thumbnail, got %dx%d", w, h)
	}

	n, err := RegenerateThumbnails()
	if err != nil || n != 1 {
		t.Fatalf("RegenerateThumbnails = %d, %v; want 1, nil", n, err)
	}
	if w, h := imageSize(t, thumb); w != 300 || h != 150 {
		t.Fatalf("thumbnail must be rebuilt as 300x150, got %dx%d", w, h)
	}
	// Thumbnails themselves are never treated as sources.
	if n, _ := RegenerateThumbnails(); n != 1 {
		t.Fatalf("a second run must still rebuild exactly the one main image, got %d", n)
	}
}
