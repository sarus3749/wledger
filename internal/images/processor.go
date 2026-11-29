package images

import (
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/disintegration/imaging"
	"github.com/tuxedocurly/wledger/internal/config"
	_ "golang.org/x/image/webp"
)

const (
	maxImageDimension = 8192
	maxImagePixels    = 36_000_000
	thumbMaxEdge      = 300
)

func Init() error {
	// Ensure directory exists on startup
	return os.MkdirAll(config.DirUploadsImages, 0755)
}

// ProcessUpload handles the file upload, resize, and saving
// Returns the filename (e.g. "part_12345.jpg").
// The handler is responsible for prepending the web path.
func ProcessUpload(file multipart.File, header *multipart.FileHeader) (string, error) {
	if header == nil {
		return "", fmt.Errorf("missing upload header")
	}

	// Validate extension before reading/decoding image data
	ext := strings.ToLower(filepath.Ext(header.Filename))
	if ext != ".jpg" && ext != ".jpeg" && ext != ".png" && ext != ".webp" {
		return "", fmt.Errorf("unsupported file type: %s", ext)
	}

	// Inspect header dimensions first to reject decompression bombs before full decode
	cfg, _, err := image.DecodeConfig(file)
	if err != nil {
		return "", fmt.Errorf("failed to inspect image dimensions: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return "", fmt.Errorf("invalid image dimensions: %dx%d", cfg.Width, cfg.Height)
	}
	if cfg.Width > maxImageDimension || cfg.Height > maxImageDimension {
		return "", fmt.Errorf("image dimensions %dx%d exceed maximum %d", cfg.Width, cfg.Height, maxImageDimension)
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxImagePixels {
		return "", fmt.Errorf("image pixel count %d exceeds maximum %d", int64(cfg.Width)*int64(cfg.Height), maxImagePixels)
	}

	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", fmt.Errorf("failed to rewind image stream: %w", err)
	}

	// Decode image
	img, err := imaging.Decode(file)
	if err != nil {
		return "", fmt.Errorf("failed to decode image: %w", err)
	}

	timestamp := time.Now().UnixNano()
	baseName := fmt.Sprintf("part_%d", timestamp)
	fileName := baseName + ".jpg" // Standardize to JPG

	// Main Image (Fit within 1024x1024)
	mainImg := imaging.Fit(img, 1024, 1024, imaging.Lanczos)

	// Thumbnail (fit within 300x300, aspect ratio preserved so nothing is cropped)
	thumbImg := imaging.Fit(img, thumbMaxEdge, thumbMaxEdge, imaging.Lanczos)

	// Save
	if err := saveJPG(mainImg, fileName); err != nil {
		return "", err
	}
	if err := saveJPG(thumbImg, baseName+"_thumb.jpg"); err != nil {
		return "", err
	}

	return fileName, nil
}

func saveJPG(img image.Image, name string) error {
	path := filepath.Join(config.DirUploadsImages, name)
	out, err := os.Create(path)
	if err != nil {
		return err
	}
	defer out.Close()
	return jpeg.Encode(out, img, &jpeg.Options{Quality: 85})
}

// DeleteByWebPath takes the full web path (e.g., "/uploads/images/part_123.jpg")
// and removes the corresponding files from the file system.
func DeleteByWebPath(webPath string) {
	if webPath == "" {
		return
	}

	// Extract filename: "/uploads/images/part_123.jpg" -> "part_123.jpg"
	fileName := filepath.Base(webPath)

	// Safety check: avoids accidentally trying to delete directories
	if fileName == "." || fileName == "/" || fileName == "images" {
		return
	}

	// Delete Main Image
	os.Remove(filepath.Join(config.DirUploadsImages, fileName))

	// Delete Thumbnail
	ext := filepath.Ext(fileName)
	base := strings.TrimSuffix(fileName, ext)
	os.Remove(filepath.Join(config.DirUploadsImages, base+"_thumb.jpg"))
}

// CopyImage duplicates a stored part image (and its thumbnail) under a new name and
// returns the new file name (the caller prepends the web path, as with ProcessUpload).
func CopyImage(webPath string) (string, error) {
	if webPath == "" {
		return "", fmt.Errorf("empty image path")
	}
	srcName := filepath.Base(webPath)
	if srcName == "." || srcName == "/" || srcName == "images" {
		return "", fmt.Errorf("invalid image path %q", webPath)
	}
	ext := filepath.Ext(srcName)
	srcBase := strings.TrimSuffix(srcName, ext)

	newBase := fmt.Sprintf("part_%d", time.Now().UnixNano())
	newName := newBase + ext
	if err := copyFile(filepath.Join(config.DirUploadsImages, srcName), filepath.Join(config.DirUploadsImages, newName)); err != nil {
		return "", err
	}
	// The thumbnail is optional: older images may not have one.
	thumbSrc := filepath.Join(config.DirUploadsImages, srcBase+"_thumb.jpg")
	if _, err := os.Stat(thumbSrc); err == nil {
		if err := copyFile(thumbSrc, filepath.Join(config.DirUploadsImages, newBase+"_thumb.jpg")); err != nil {
			os.Remove(filepath.Join(config.DirUploadsImages, newName))
			return "", err
		}
	}
	return newName, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(dst)
		return err
	}
	return out.Close()
}

// RegenerateThumbnails rebuilds every part thumbnail from its main image using the
// current (non-cropping) rules. Older thumbnails were square center-crops, which cut
// off parts of the component. It returns how many thumbnails were rewritten.
func RegenerateThumbnails() (int, error) {
	entries, err := os.ReadDir(config.DirUploadsImages)
	if err != nil {
		return 0, err
	}
	rebuilt := 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, "part_") || strings.HasSuffix(name, "_thumb.jpg") {
			continue
		}
		f, err := os.Open(filepath.Join(config.DirUploadsImages, name))
		if err != nil {
			continue
		}
		img, err := imaging.Decode(f)
		f.Close()
		if err != nil {
			continue
		}
		thumb := imaging.Fit(img, thumbMaxEdge, thumbMaxEdge, imaging.Lanczos)
		base := strings.TrimSuffix(name, filepath.Ext(name))
		if err := saveJPG(thumb, base+"_thumb.jpg"); err != nil {
			return rebuilt, err
		}
		rebuilt++
	}
	return rebuilt, nil
}

// ThumbURL returns the web path of an uploaded image's thumbnail when it exists on
// disk, and the image's own path otherwise.
func ThumbURL(webPath string) string {
	if webPath == "" || !strings.HasPrefix(webPath, config.UrlPrefixImages) {
		return webPath
	}
	name := filepath.Base(webPath)
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	if ext == "" || strings.HasSuffix(base, "_thumb") {
		return webPath
	}
	if info, err := os.Stat(filepath.Join(config.DirUploadsImages, base+"_thumb.jpg")); err != nil || info.IsDir() {
		return webPath
	}
	return config.UrlPrefixImages + base + "_thumb.jpg"
}
