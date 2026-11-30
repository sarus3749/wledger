package components

import (
	"bytes"
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/tuxedocurly/wledger/internal/db"
	"github.com/tuxedocurly/wledger/internal/i18n"
	"github.com/tuxedocurly/wledger/web"
)

func renderPartForm(t *testing.T, isEdit bool, part db.Part) string {
	t.Helper()
	if err := i18n.Init(); err != nil {
		t.Fatalf("i18n.Init failed: %v", err)
	}
	ctx := i18n.WithLocalizer(context.Background(), "en")
	var buf bytes.Buffer
	if err := PartForm(part, nil, nil, nil, nil, "/parts", isEdit).Render(ctx, &buf); err != nil {
		t.Fatalf("render part form: %v", err)
	}
	return buf.String()
}

func TestPartForm_ImageEditorMarkup(t *testing.T) {
	html := renderPartForm(t, false, db.Part{})
	for _, want := range []string{
		`id="image-editor"`, `id="image-editor-canvas"`, `id="image-editor-overlay"`,
		`id="image-editor-angle"`, `id="image-editor-aspect"`, `id="image-editor-apply"`,
		`id="image-edit-btn"`, "Crop and rotate",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("part form is missing %q", want)
		}
	}
	if !strings.Contains(html, "/static/js/image_editor.js?v="+web.AssetVersion()) {
		t.Error("the editor script must be referenced with the asset version")
	}
	// The editor dialog must live outside the <form>, so none of its controls are submitted.
	formEnd := strings.Index(html, "</form>")
	if dlg := strings.Index(html, `id="image-editor"`); formEnd < 0 || dlg < formEnd {
		t.Fatal("the image editor dialog must be rendered after the form closes")
	}
	// Creating a part has no current image to edit.
	if strings.Contains(html, `id="image-edit-current-btn"`) {
		t.Error("create form must not offer to edit a current image")
	}
}

func TestPartForm_EditCurrentImageButton(t *testing.T) {
	part := db.Part{ID: 3, Name: "ESP32"}
	part.ImagePath.String = "/uploads/images/part_1.jpg"
	part.ImagePath.Valid = true
	html := renderPartForm(t, true, part)
	if !strings.Contains(html, `id="image-edit-current-btn"`) || !strings.Contains(html, `data-src="/uploads/images/part_1.jpg"`) {
		t.Fatal("edit form with an image must offer to edit the current image")
	}
	// Editing a part without an image must not show the button.
	if strings.Contains(renderPartForm(t, true, db.Part{ID: 4}), `id="image-edit-current-btn"`) {
		t.Fatal("no current image: the button must be absent")
	}
}

func TestPartForm_PasteAndCameraControls(t *testing.T) {
	html := renderPartForm(t, false, db.Part{})
	for _, want := range []string{
		`id="image-paste-btn"`, `id="image-camera-btn"`, `id="image-capture-input"`, `capture="environment"`,
		`id="camera-capture"`, `id="camera-video"`, `id="camera-capture-btn"`, `id="camera-switch-btn"`,
		"Paste image", "Take photo",
		"/static/js/image_capture.js?v=" + web.AssetVersion(),
	} {
		if !strings.Contains(html, want) {
			t.Errorf("part form is missing %q", want)
		}
	}
	// The camera dialog is outside the form so none of its controls are submitted.
	formEnd := strings.Index(html, "</form>")
	if dlg := strings.Index(html, `id="camera-capture"`); formEnd < 0 || dlg < formEnd {
		t.Fatal("the camera dialog must be rendered after the form closes")
	}
	// Messages used by the script are translated server-side.
	if !strings.Contains(html, "data-error-camera=") || !strings.Contains(html, "data-error-no-image=") {
		t.Error("the camera dialog must carry its translated messages")
	}
}

func TestPartForm_WarnsBeforeLeavingWithUnsavedChanges(t *testing.T) {
	for _, isEdit := range []bool{false, true} {
		if html := renderPartForm(t, isEdit, db.Part{ID: 1, Name: "R"}); !strings.Contains(html, `id="part-form"`) || !strings.Contains(html, "data-warn-unsaved") {
			t.Errorf("part form (edit=%v) must opt in to the unsaved-changes warning", isEdit)
		}
	}
}

func TestGridPainter_WarnsBeforeLeavingWithUnsavedChanges(t *testing.T) {
	if err := i18n.Init(); err != nil {
		t.Fatalf("i18n.Init failed: %v", err)
	}
	ctx := i18n.WithLocalizer(context.Background(), "en")
	var buf bytes.Buffer
	if err := GridPainter(db.Controller{ID: 1, Name: "C"}, nil, nil, true).Render(ctx, &buf); err != nil {
		t.Fatalf("render painter: %v", err)
	}
	if !strings.Contains(buf.String(), `x-ref="gridForm" data-warn-unsaved`) {
		t.Error("the rack editor form must opt in to the unsaved-changes warning")
	}
}

func TestPartForm_HasSourcingTextarea(t *testing.T) {
	html := renderPartForm(t, true, db.Part{ID: 3, Name: "R", Sourcing: sql.NullString{String: "Amazon 405-1", Valid: true}})
	if !strings.Contains(html, `<textarea id="sourcing" name="sourcing"`) || !strings.Contains(html, ">Amazon 405-1</textarea>") {
		t.Error("the edit form must offer the sourcing field, prefilled")
	}
	if !strings.Contains(renderPartForm(t, false, db.Part{}), `name="sourcing"`) {
		t.Error("the create form must offer the sourcing field too")
	}
}
