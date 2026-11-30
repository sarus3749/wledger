package api_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/tuxedocurly/wledger/internal/api"
	"github.com/tuxedocurly/wledger/internal/config"
)

func pngBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 40, 30))
	for x := 0; x < 40; x++ {
		for y := 0; y < 30; y++ {
			img.Set(x, y, color.RGBA{R: 200, G: 30, B: 30, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func doMultipart(t *testing.T, h http.Handler, target, token, field, filename string, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if field != "" {
		fw, err := mw.CreateFormFile(field, filename)
		if err != nil {
			t.Fatalf("create form file: %v", err)
		}
		_, _ = fw.Write(data)
	}
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, target, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func TestAPI_PartImageUploadAndDelete(t *testing.T) {
	dir := t.TempDir()
	prev := config.DirUploadsImages
	config.DirUploadsImages = dir
	t.Cleanup(func() { config.DirUploadsImages = prev })

	h := newHarness(t, false, false)
	_, writeTok := seedUserAndToken(t, h.tokenSvc, h.store, "img@example.com", "editor", "read,write", nil)
	_, readTok := seedUserAndToken(t, h.tokenSvc, h.store, "imgro@example.com", "viewer", "read", nil)

	createRR := doAPIRequest(t, h.handler, http.MethodPost, "/api/v1/parts", writeTok.Plaintext, map[string]any{
		"name":  "Connecteur USB-C",
		"tags":  []string{"usb", "connecteur"},
		"links": []map[string]string{{"label": "Amazon", "url": "https://www.amazon.fr/dp/B0CL9F34GT"}},
	})
	if createRR.Code != http.StatusCreated {
		t.Fatalf("create part: %d %s", createRR.Code, createRR.Body.String())
	}
	var created api.PartDetailResponse
	decodeBody(t, createRR, &created)
	target := "/api/v1/parts/" + strconv.FormatInt(created.ID, 10) + "/image"

	// read scope cannot upload
	if rr := doMultipart(t, h.handler, target, readTok.Plaintext, "image", "p.png", pngBytes(t)); rr.Code != http.StatusForbidden {
		t.Fatalf("read token upload expected 403, got %d", rr.Code)
	}
	// missing field / unknown part / invalid image
	if rr := doMultipart(t, h.handler, target, writeTok.Plaintext, "", "", nil); rr.Code != http.StatusBadRequest {
		t.Fatalf("missing image field expected 400, got %d", rr.Code)
	}
	if rr := doMultipart(t, h.handler, "/api/v1/parts/9999/image", writeTok.Plaintext, "image", "p.png", pngBytes(t)); rr.Code != http.StatusNotFound {
		t.Fatalf("unknown part expected 404, got %d (%s)", rr.Code, rr.Body.String())
	}
	if rr := doMultipart(t, h.handler, target, writeTok.Plaintext, "image", "p.png", []byte("not an image")); rr.Code != http.StatusUnprocessableEntity {
		t.Fatalf("corrupt image expected 422, got %d (%s)", rr.Code, rr.Body.String())
	}
	if rr := doMultipart(t, h.handler, target, writeTok.Plaintext, "image", "p.txt", pngBytes(t)); rr.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad extension expected 422, got %d", rr.Code)
	}

	// valid upload
	rr := doMultipart(t, h.handler, target, writeTok.Plaintext, "image", "photo.png", pngBytes(t))
	if rr.Code != http.StatusOK {
		t.Fatalf("upload expected 200, got %d (%s)", rr.Code, rr.Body.String())
	}
	var withImg api.PartDetailResponse
	decodeBody(t, rr, &withImg)
	if !strings.HasPrefix(withImg.ImagePath, config.UrlPrefixImages) {
		t.Fatalf("unexpected image_path %q", withImg.ImagePath)
	}
	if _, err := os.Stat(filepath.Join(dir, filepath.Base(withImg.ImagePath))); err != nil {
		t.Fatalf("image file not written: %v", err)
	}
	// other fields untouched
	if len(withImg.Tags) != 2 || len(withImg.Links) != 1 || withImg.Name != "Connecteur USB-C" {
		t.Fatalf("image upload clobbered part data: %+v", withImg)
	}

	// delete image
	delRR := doAPIRequest(t, h.handler, http.MethodDelete, target, writeTok.Plaintext, nil)
	if delRR.Code != http.StatusOK {
		t.Fatalf("delete image expected 200, got %d (%s)", delRR.Code, delRR.Body.String())
	}
	var noImg api.PartDetailResponse
	decodeBody(t, delRR, &noImg)
	if noImg.ImagePath != "" || len(noImg.Tags) != 2 || len(noImg.Links) != 1 {
		t.Fatalf("unexpected part after image delete: %+v", noImg)
	}
	if _, err := os.Stat(filepath.Join(dir, filepath.Base(withImg.ImagePath))); !os.IsNotExist(err) {
		t.Fatalf("image file should be removed, stat err=%v", err)
	}
}

func TestAPI_ContainerCreateBinsAndStock(t *testing.T) {
	h := newHarness(t, false, false)
	_, writeTok := seedUserAndToken(t, h.tokenSvc, h.store, "hw@example.com", "editor", "read,write", nil)
	_, readTok := seedUserAndToken(t, h.tokenSvc, h.store, "hwro@example.com", "viewer", "read", nil)

	if rr := doAPIRequest(t, h.handler, http.MethodPost, "/api/v1/containers", readTok.Plaintext, map[string]any{"name": "x"}); rr.Code != http.StatusForbidden {
		t.Fatalf("read token create expected 403, got %d", rr.Code)
	}
	for _, bad := range []map[string]any{
		{"name": ""},
		{"name": "x", "rows": 100, "cols": 2},
		{"name": "x", "rows": -1, "cols": 2},
		{"name": "x", "rows": 64, "cols": 64},
	} {
		if rr := doAPIRequest(t, h.handler, http.MethodPost, "/api/v1/containers", writeTok.Plaintext, bad); rr.Code != http.StatusBadRequest {
			t.Fatalf("payload %v expected 400, got %d", bad, rr.Code)
		}
	}

	rr := doAPIRequest(t, h.handler, http.MethodPost, "/api/v1/containers", writeTok.Plaintext, map[string]any{
		"name": "Tiroir A", "rows": 2, "cols": 3, "bin_names": []string{"Résistances"},
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("create container expected 201, got %d (%s)", rr.Code, rr.Body.String())
	}
	var c api.ContainerResponse
	decodeBody(t, rr, &c)
	if c.Name != "Tiroir A" || len(c.Bins) != 6 {
		t.Fatalf("unexpected container: %+v", c)
	}
	names := map[string]bool{}
	for _, b := range c.Bins {
		names[b.Name] = true
		if b.LedIndex == nil || b.GridX == nil || b.GridY == nil {
			t.Fatalf("bin missing led/grid coordinates: %+v", b)
		}
	}
	if !names["Résistances"] || !names["1-2"] || !names["2-3"] {
		t.Fatalf("unexpected bin names: %v", names)
	}

	// GET single container
	cid := strconv.FormatInt(c.ID, 10)
	getRR := doAPIRequest(t, h.handler, http.MethodGet, "/api/v1/containers/"+cid, readTok.Plaintext, nil)
	if getRR.Code != http.StatusOK {
		t.Fatalf("get container expected 200, got %d", getRR.Code)
	}
	if rr := doAPIRequest(t, h.handler, http.MethodGet, "/api/v1/containers/9999", readTok.Plaintext, nil); rr.Code != http.StatusNotFound {
		t.Fatalf("unknown container expected 404, got %d", rr.Code)
	}

	// rename a bin
	binID := strconv.FormatInt(c.Bins[1].ID, 10)
	patchRR := doAPIRequest(t, h.handler, http.MethodPatch, "/api/v1/bins/"+binID, writeTok.Plaintext, map[string]any{"name": "Condensateurs"})
	if patchRR.Code != http.StatusOK {
		t.Fatalf("rename bin expected 200, got %d (%s)", patchRR.Code, patchRR.Body.String())
	}
	var renamed api.BinResponse
	decodeBody(t, patchRR, &renamed)
	if renamed.Name != "Condensateurs" || renamed.LedIndex == nil || *renamed.LedIndex != *c.Bins[1].LedIndex {
		t.Fatalf("unexpected renamed bin: %+v", renamed)
	}
	if rr := doAPIRequest(t, h.handler, http.MethodPatch, "/api/v1/bins/"+binID, writeTok.Plaintext, map[string]any{"name": " "}); rr.Code != http.StatusBadRequest {
		t.Fatalf("empty bin name expected 400, got %d", rr.Code)
	}
	if rr := doAPIRequest(t, h.handler, http.MethodPatch, "/api/v1/bins/9999", writeTok.Plaintext, map[string]any{"name": "x"}); rr.Code != http.StatusNotFound {
		t.Fatalf("unknown bin expected 404, got %d", rr.Code)
	}

	// resize: a neighbour in the way is refused (409), a free span is accepted and persisted
	var origin, right *api.BinResponse
	for i := range c.Bins {
		b := &c.Bins[i]
		if *b.GridX == 0 && *b.GridY == 0 {
			origin = b
		}
		if *b.GridX == 1 && *b.GridY == 0 {
			right = b
		}
	}
	if origin == nil || right == nil {
		t.Fatalf("expected bins at (0,0) and (1,0): %+v", c.Bins)
	}
	oid := strconv.FormatInt(origin.ID, 10)
	if rr := doAPIRequest(t, h.handler, http.MethodPatch, "/api/v1/bins/"+oid, writeTok.Plaintext, map[string]any{"col_span": 2}); rr.Code != http.StatusConflict {
		t.Fatalf("span over a neighbour expected 409, got %d (%s)", rr.Code, rr.Body.String())
	}
	if rr := doAPIRequest(t, h.handler, http.MethodPatch, "/api/v1/bins/"+oid, writeTok.Plaintext, map[string]any{"col_span": 0}); rr.Code != http.StatusBadRequest {
		t.Fatalf("span 0 expected 400, got %d", rr.Code)
	}
	if rr := doAPIRequest(t, h.handler, http.MethodPatch, "/api/v1/bins/"+oid, writeTok.Plaintext, map[string]any{}); rr.Code != http.StatusBadRequest {
		t.Fatalf("empty patch expected 400, got %d", rr.Code)
	}
	rid := strconv.FormatInt(right.ID, 10)
	if rr := doAPIRequest(t, h.handler, http.MethodPatch, "/api/v1/bins/"+rid, writeTok.Plaintext, map[string]any{"col_span": 3}); rr.Code != http.StatusOK && rr.Code != http.StatusConflict {
		t.Fatalf("unexpected status %d", rr.Code)
	}
	last := c.Bins[len(c.Bins)-1]
	lid := strconv.FormatInt(last.ID, 10)
	rr = doAPIRequest(t, h.handler, http.MethodPatch, "/api/v1/bins/"+lid, writeTok.Plaintext, map[string]any{"col_span": 1, "row_span": 1})
	if rr.Code != http.StatusOK {
		t.Fatalf("span 1x1 expected 200, got %d (%s)", rr.Code, rr.Body.String())
	}
	got := doAPIRequest(t, h.handler, http.MethodGet, "/api/v1/containers/"+cid, readTok.Plaintext, nil)
	var again api.ContainerResponse
	decodeBody(t, got, &again)
	for _, b := range again.Bins {
		if b.ID == last.ID && (b.ColSpan != 1 || b.RowSpan != 1) {
			t.Fatalf("unexpected spans after patch: %+v", b)
		}
	}

	// stock can be assigned into a bin of the new container
	partRR := doAPIRequest(t, h.handler, http.MethodPost, "/api/v1/parts", writeTok.Plaintext, map[string]any{"name": "MOSFET"})
	var part api.PartDetailResponse
	decodeBody(t, partRR, &part)
	assignRR := doAPIRequest(t, h.handler, http.MethodPost, "/api/v1/stock/assign", writeTok.Plaintext, map[string]any{
		"part_id": part.ID, "bin_id": c.Bins[0].ID, "quantity": 20,
	})
	if assignRR.Code != http.StatusOK && assignRR.Code != http.StatusCreated {
		t.Fatalf("assign stock expected 2xx, got %d (%s)", assignRR.Code, assignRR.Body.String())
	}

	// delete container
	if rr := doAPIRequest(t, h.handler, http.MethodDelete, "/api/v1/containers/"+cid, writeTok.Plaintext, nil); rr.Code != http.StatusOK {
		t.Fatalf("delete container expected 200, got %d (%s)", rr.Code, rr.Body.String())
	}
	if rr := doAPIRequest(t, h.handler, http.MethodGet, "/api/v1/containers/"+cid, readTok.Plaintext, nil); rr.Code != http.StatusNotFound {
		t.Fatalf("deleted container expected 404, got %d", rr.Code)
	}
}

func TestAPI_CompoundContainerWithWideDrawer(t *testing.T) {
	h := newHarness(t, false, false)
	_, writeTok := seedUserAndToken(t, h.tokenSvc, h.store, "cmp@example.com", "editor", "read,write", nil)

	// 4x4 drawers plus one wide drawer (4 LEDs) underneath.
	rr := doAPIRequest(t, h.handler, http.MethodPost, "/api/v1/containers", writeTok.Plaintext, map[string]any{
		"name": "Rangement",
		"sections": []map[string]any{
			{"rows": 4, "cols": 4},
			{"rows": 1, "cols": 1, "bin_width": 4},
		},
		"bin_names": []string{"A"},
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("compound create expected 201, got %d (%s)", rr.Code, rr.Body.String())
	}
	var c api.ContainerResponse
	decodeBody(t, rr, &c)
	if len(c.Bins) != 17 {
		t.Fatalf("expected 17 bins, got %d", len(c.Bins))
	}
	var wide, first *api.BinResponse
	for i := range c.Bins {
		b := &c.Bins[i]
		if b.Name == "A" {
			first = b
		}
		if b.Name == "S2-1-1" {
			wide = b
		}
	}
	if first == nil || *first.GridX != 0 || *first.GridY != 0 || *first.LedIndex != 0 || *first.Width != 1 {
		t.Fatalf("unexpected first bin: %+v", first)
	}
	// Second section starts after 4 rows plus the blank separator row, LEDs continue after the 16 first bins.
	if wide == nil || *wide.GridY != 5 || *wide.GridX != 0 || *wide.Width != 4 || *wide.LedIndex != 16 {
		t.Fatalf("unexpected wide bin: %+v", wide)
	}

	// The stored layout must round-trip as a compound container with both sections.
	cont, err := h.hwSvc.GetContainer(t.Context(), c.ID)
	if err != nil {
		t.Fatalf("get container: %v", err)
	}
	if !cont.ConfigJson.Valid || !strings.Contains(cont.ConfigJson.String, `"compound"`) ||
		strings.Count(cont.ConfigJson.String, `"rows"`) < 3 {
		t.Fatalf("unexpected stored config: %q", cont.ConfigJson.String)
	}

	for _, bad := range []map[string]any{
		{"name": "x", "sections": []map[string]any{{"rows": 0, "cols": 2}}},
		{"name": "x", "sections": []map[string]any{{"rows": 2, "cols": 2, "bin_width": 101}}},
		{"name": "x", "sections": []map[string]any{{"rows": 40, "cols": 40}}},
	} {
		if rr := doAPIRequest(t, h.handler, http.MethodPost, "/api/v1/containers", writeTok.Plaintext, bad); rr.Code != http.StatusBadRequest {
			t.Fatalf("payload %v expected 400, got %d", bad, rr.Code)
		}
	}
}

func TestAPI_PartImageCopyFromAnotherPart(t *testing.T) {
	dir := t.TempDir()
	prev := config.DirUploadsImages
	config.DirUploadsImages = dir
	t.Cleanup(func() { config.DirUploadsImages = prev })

	h := newHarness(t, false, false)
	_, writeTok := seedUserAndToken(t, h.tokenSvc, h.store, "copy@example.com", "editor", "read,write", nil)
	_, readTok := seedUserAndToken(t, h.tokenSvc, h.store, "copyro@example.com", "viewer", "read", nil)

	mk := func(name string) api.PartDetailResponse {
		rr := doAPIRequest(t, h.handler, http.MethodPost, "/api/v1/parts", writeTok.Plaintext, map[string]any{"name": name, "tags": []string{"t"}})
		if rr.Code != http.StatusCreated {
			t.Fatalf("create %s: %d %s", name, rr.Code, rr.Body.String())
		}
		var p api.PartDetailResponse
		decodeBody(t, rr, &p)
		return p
	}
	src, dst, bare := mk("source"), mk("target"), mk("no image")
	url := func(id int64) string { return "/api/v1/parts/" + strconv.FormatInt(id, 10) + "/image" }
	if rr := doMultipart(t, h.handler, url(src.ID), writeTok.Plaintext, "image", "edited.png", pngBytes(t)); rr.Code != http.StatusOK {
		t.Fatalf("seed source image: %d %s", rr.Code, rr.Body.String())
	}
	// the target already has another image, which must be replaced and its file removed
	rr := doMultipart(t, h.handler, url(dst.ID), writeTok.Plaintext, "image", "old.png", pngBytes(t))
	var old api.PartDetailResponse
	decodeBody(t, rr, &old)

	copyBody := func(id int64) map[string]any { return map[string]any{"copy_from_part_id": id} }
	if rr := doAPIRequest(t, h.handler, http.MethodPost, url(dst.ID), readTok.Plaintext, copyBody(src.ID)); rr.Code != http.StatusForbidden {
		t.Fatalf("read token expected 403, got %d", rr.Code)
	}
	if rr := doAPIRequest(t, h.handler, http.MethodPost, url(dst.ID), writeTok.Plaintext, copyBody(dst.ID)); rr.Code != http.StatusBadRequest {
		t.Fatalf("copy from itself expected 400, got %d", rr.Code)
	}
	if rr := doAPIRequest(t, h.handler, http.MethodPost, url(dst.ID), writeTok.Plaintext, copyBody(0)); rr.Code != http.StatusBadRequest {
		t.Fatalf("missing source expected 400, got %d", rr.Code)
	}
	if rr := doAPIRequest(t, h.handler, http.MethodPost, url(dst.ID), writeTok.Plaintext, copyBody(9999)); rr.Code != http.StatusNotFound {
		t.Fatalf("unknown source expected 404, got %d (%s)", rr.Code, rr.Body.String())
	}
	if rr := doAPIRequest(t, h.handler, http.MethodPost, url(dst.ID), writeTok.Plaintext, copyBody(bare.ID)); rr.Code != http.StatusUnprocessableEntity {
		t.Fatalf("source without image expected 422, got %d (%s)", rr.Code, rr.Body.String())
	}
	if rr := doAPIRequest(t, h.handler, http.MethodPost, "/api/v1/parts/9999/image", writeTok.Plaintext, copyBody(src.ID)); rr.Code != http.StatusNotFound {
		t.Fatalf("unknown target expected 404, got %d (%s)", rr.Code, rr.Body.String())
	}

	rr = doAPIRequest(t, h.handler, http.MethodPost, url(dst.ID), writeTok.Plaintext, copyBody(src.ID))
	if rr.Code != http.StatusOK {
		t.Fatalf("copy expected 200, got %d (%s)", rr.Code, rr.Body.String())
	}
	var got api.PartDetailResponse
	decodeBody(t, rr, &got)
	srcNow := doAPIRequest(t, h.handler, http.MethodGet, "/api/v1/parts/"+strconv.FormatInt(src.ID, 10), writeTok.Plaintext, nil)
	var srcPart api.PartDetailResponse
	decodeBody(t, srcNow, &srcPart)
	if got.ImagePath == "" || got.ImagePath == srcPart.ImagePath || got.ImagePath == old.ImagePath {
		t.Fatalf("the target needs its own copy of the image, got %q (source %q, old %q)", got.ImagePath, srcPart.ImagePath, old.ImagePath)
	}
	if _, err := os.Stat(filepath.Join(dir, filepath.Base(got.ImagePath))); err != nil {
		t.Fatalf("copied image file missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, filepath.Base(srcPart.ImagePath))); err != nil {
		t.Fatalf("the source image must stay in place: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, filepath.Base(old.ImagePath))); !os.IsNotExist(err) {
		t.Fatalf("the replaced image file should be removed, stat err=%v", err)
	}
	if got.Name != "target" || len(got.Tags) != 1 {
		t.Fatalf("copying an image clobbered the part: %+v", got)
	}
}

func TestAPI_PartSourcingRoundTrip(t *testing.T) {
	dir := t.TempDir()
	prev := config.DirUploadsImages
	config.DirUploadsImages = dir
	t.Cleanup(func() { config.DirUploadsImages = prev })

	h := newHarness(t, false, false)
	_, tok := seedUserAndToken(t, h.tokenSvc, h.store, "src@example.com", "editor", "read,write", nil)

	rr := doAPIRequest(t, h.handler, http.MethodPost, "/api/v1/parts", tok.Plaintext, map[string]any{"name": "Résistance 10 kΩ", "sourcing": "  Amazon 405-9684736-2057160 · 10/06/2025 "})
	if rr.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rr.Code, rr.Body.String())
	}
	var created api.PartDetailResponse
	decodeBody(t, rr, &created)
	if created.Sourcing != "Amazon 405-9684736-2057160 · 10/06/2025" {
		t.Fatalf("sourcing must be returned trimmed on create, got %q", created.Sourcing)
	}
	url := "/api/v1/parts/" + strconv.FormatInt(created.ID, 10)

	// A partial update of another field and an image upload both keep the sourcing.
	if rr := doAPIRequest(t, h.handler, http.MethodPut, url, tok.Plaintext, map[string]any{"description": "film carbone"}); rr.Code != http.StatusOK {
		t.Fatalf("update: %d %s", rr.Code, rr.Body.String())
	}
	if rr := doMultipart(t, h.handler, url+"/image", tok.Plaintext, "image", "p.png", pngBytes(t)); rr.Code != http.StatusOK {
		t.Fatalf("image: %d %s", rr.Code, rr.Body.String())
	}
	get := func() api.PartDetailResponse {
		var p api.PartDetailResponse
		decodeBody(t, doAPIRequest(t, h.handler, http.MethodGet, url, tok.Plaintext, nil), &p)
		return p
	}
	if got := get(); got.Sourcing != created.Sourcing || got.Description != "film carbone" {
		t.Fatalf("a partial update or an image upload must not touch the sourcing: %+v", got)
	}

	// It can be replaced and cleared.
	if rr := doAPIRequest(t, h.handler, http.MethodPut, url, tok.Plaintext, map[string]any{"sourcing": "AliExpress 8013"}); rr.Code != http.StatusOK {
		t.Fatalf("replace: %d", rr.Code)
	}
	if got := get(); got.Sourcing != "AliExpress 8013" {
		t.Fatalf("sourcing not replaced: %q", got.Sourcing)
	}
	if rr := doAPIRequest(t, h.handler, http.MethodPut, url, tok.Plaintext, map[string]any{"sourcing": ""}); rr.Code != http.StatusOK {
		t.Fatalf("clear: %d", rr.Code)
	}
	if got := get(); got.Sourcing != "" {
		t.Fatalf("sourcing not cleared: %q", got.Sourcing)
	}
}

func TestAPI_DeleteBin_OnlyWhenEmpty(t *testing.T) {
	h := newHarness(t, false, false)
	_, writeTok := seedUserAndToken(t, h.tokenSvc, h.store, "delbin@example.com", "editor", "read,write", nil)
	_, readTok := seedUserAndToken(t, h.tokenSvc, h.store, "delbinro@example.com", "viewer", "read", nil)

	rr := doAPIRequest(t, h.handler, http.MethodPost, "/api/v1/containers", writeTok.Plaintext, map[string]any{"name": "Rack", "rows": 1, "cols": 3})
	if rr.Code != http.StatusCreated {
		t.Fatalf("create container: %d %s", rr.Code, rr.Body.String())
	}
	var c api.ContainerResponse
	decodeBody(t, rr, &c)
	if len(c.Bins) != 3 {
		t.Fatalf("expected 3 bins, got %d", len(c.Bins))
	}
	partRR := doAPIRequest(t, h.handler, http.MethodPost, "/api/v1/parts", writeTok.Plaintext, map[string]any{"name": "R"})
	var part api.PartDetailResponse
	decodeBody(t, partRR, &part)
	if rr := doAPIRequest(t, h.handler, http.MethodPost, "/api/v1/stock/assign", writeTok.Plaintext, map[string]any{"part_id": part.ID, "bin_id": c.Bins[0].ID, "quantity": 5}); rr.Code != http.StatusOK && rr.Code != http.StatusCreated {
		t.Fatalf("assign stock: %d %s", rr.Code, rr.Body.String())
	}
	url := func(id int64) string { return "/api/v1/bins/" + strconv.FormatInt(id, 10) }

	if rr := doAPIRequest(t, h.handler, http.MethodDelete, url(c.Bins[1].ID), readTok.Plaintext, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("read token expected 403, got %d", rr.Code)
	}
	if rr := doAPIRequest(t, h.handler, http.MethodDelete, url(c.Bins[0].ID), writeTok.Plaintext, nil); rr.Code != http.StatusConflict {
		t.Fatalf("a bin with stock must be refused (409), got %d %s", rr.Code, rr.Body.String())
	}
	if rr := doAPIRequest(t, h.handler, http.MethodDelete, "/api/v1/bins/9999", writeTok.Plaintext, nil); rr.Code != http.StatusNotFound {
		t.Fatalf("unknown bin expected 404, got %d", rr.Code)
	}
	if rr := doAPIRequest(t, h.handler, http.MethodDelete, url(c.Bins[1].ID), writeTok.Plaintext, nil); rr.Code != http.StatusOK {
		t.Fatalf("an empty bin must be deletable, got %d %s", rr.Code, rr.Body.String())
	}
	var after api.ContainerResponse
	decodeBody(t, doAPIRequest(t, h.handler, http.MethodGet, "/api/v1/containers/"+strconv.FormatInt(c.ID, 10), writeTok.Plaintext, nil), &after)
	if len(after.Bins) != 2 {
		t.Fatalf("expected 2 bins after the deletion, got %d", len(after.Bins))
	}
	for _, b := range after.Bins {
		if b.ID == c.Bins[1].ID {
			t.Fatal("the deleted bin is still listed")
		}
	}
}
