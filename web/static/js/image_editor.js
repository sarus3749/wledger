// Client-side image editor for the part form: free rotation + crop.
// The edited result replaces the file in the form's <input type="file" name="image">,
// so the server receives an ordinary (already cropped/rotated) upload.
(function () {
    const MAX_OUTPUT_EDGE = 2048; // cap the uploaded size; the server downsizes to 1024 anyway
    const MIN_CROP = 24;          // preview pixels
    const HANDLE = 14;            // corner hit radius in preview pixels
    const PREVIEW_MAX_W = 640;
    const PREVIEW_MAX_H = 480;

    const dlg = document.getElementById('image-editor');
    const form = document.getElementById('part-form');
    if (!dlg || !form) return;
    const input = form.querySelector('input[type="file"][name="image"]');
    if (!input) return;

    const $ = (id) => document.getElementById(id);
    const stage = $('image-editor-stage');
    const base = $('image-editor-canvas');
    const overlay = $('image-editor-overlay');
    const angleRange = $('image-editor-angle');
    const angleNum = $('image-editor-angle-num');
    const aspectSel = $('image-editor-aspect');
    const errorBox = $('image-editor-error');
    const editBtn = $('image-edit-btn');
    const editCurrentBtn = $('image-edit-current-btn');
    const thumb = $('image-edit-preview');
    const bctx = base.getContext('2d');
    const octx = overlay.getContext('2d');

    const state = {
        img: null, name: 'image', angle: 0, scale: 1,
        W: 0, H: 0,                       // rotated bounding box, natural pixels
        crop: { x: 0, y: 0, w: 0, h: 0 }, // preview pixels
        aspect: null,                     // width/height or null (free)
        drag: null, objectUrl: null,
    };

    function rad(deg) { return (deg * Math.PI) / 180; }
    function clamp(v, lo, hi) { return Math.min(hi, Math.max(lo, v)); }

    function showError(msg) {
        if (!errorBox) return;
        errorBox.textContent = msg || '';
        errorBox.classList.toggle('hidden', !msg);
    }

    // Bounding box of the image rotated by the current angle (natural pixels).
    function boundingBox(w, h, deg) {
        const c = Math.abs(Math.cos(rad(deg)));
        const s = Math.abs(Math.sin(rad(deg)));
        return { W: w * c + h * s, H: w * s + h * c };
    }

    function layout() {
        const img = state.img;
        const bb = boundingBox(img.naturalWidth, img.naturalHeight, state.angle);
        state.W = bb.W;
        state.H = bb.H;
        // Measure the surrounding box, not the stage itself: the stage is sized from the
        // previous canvas, so using it would make the preview shrink on every change.
        const host = stage.parentElement ? stage.parentElement.clientWidth - 16 : PREVIEW_MAX_W;
        const avail = Math.min(PREVIEW_MAX_W, Math.max(240, host || PREVIEW_MAX_W));
        state.scale = Math.min(avail / bb.W, PREVIEW_MAX_H / bb.H, 1);
        const cw = Math.max(1, Math.round(bb.W * state.scale));
        const ch = Math.max(1, Math.round(bb.H * state.scale));
        for (const c of [base, overlay]) {
            c.width = cw;
            c.height = ch;
            c.style.width = cw + 'px';
            c.style.height = ch + 'px';
        }
        stage.style.width = cw + 'px';
        stage.style.height = ch + 'px';
    }

    // Largest centred rectangle of the given aspect (w/h) that fits inside the
    // rotated image, i.e. without the empty corners that free rotation creates.
    function insetRect(aspect) {
        const w = state.img.naturalWidth;
        const h = state.img.naturalHeight;
        const c = Math.abs(Math.cos(rad(state.angle)));
        const s = Math.abs(Math.sin(rad(state.angle)));
        const a = aspect || w / h;
        const hh = Math.min(w / (a * c + s), h / (a * s + c)) * state.scale;
        const ww = hh * a;
        return { x: (overlay.width - ww) / 2, y: (overlay.height - hh) / 2, w: ww, h: hh };
    }

    // Largest centred rectangle of the given aspect inside the whole preview.
    function fitRect(aspect) {
        const cw = overlay.width;
        const ch = overlay.height;
        if (!aspect) return { x: 0, y: 0, w: cw, h: ch };
        let w = cw;
        let h = w / aspect;
        if (h > ch) { h = ch; w = h * aspect; }
        return { x: (cw - w) / 2, y: (ch - h) / 2, w, h };
    }

    function resetCrop() {
        state.crop = fitRect(state.aspect);
    }

    function drawBase() {
        const img = state.img;
        bctx.clearRect(0, 0, base.width, base.height);
        bctx.save();
        bctx.translate(base.width / 2, base.height / 2);
        bctx.rotate(rad(state.angle));
        bctx.drawImage(img, -img.naturalWidth * state.scale / 2, -img.naturalHeight * state.scale / 2,
            img.naturalWidth * state.scale, img.naturalHeight * state.scale);
        bctx.restore();
    }

    function drawOverlay() {
        const { x, y, w, h } = state.crop;
        const cw = overlay.width;
        const ch = overlay.height;
        octx.clearRect(0, 0, cw, ch);
        octx.fillStyle = 'rgba(0,0,0,0.55)';
        octx.beginPath();
        octx.rect(0, 0, cw, ch);
        octx.rect(x, y, w, h);
        octx.fill('evenodd');
        octx.strokeStyle = '#fff';
        octx.lineWidth = 2;
        octx.strokeRect(x + 1, y + 1, w - 2, h - 2);
        octx.strokeStyle = 'rgba(255,255,255,0.45)';
        octx.lineWidth = 1;
        octx.beginPath();
        for (let i = 1; i <= 2; i++) {
            octx.moveTo(x + (w * i) / 3, y); octx.lineTo(x + (w * i) / 3, y + h);
            octx.moveTo(x, y + (h * i) / 3); octx.lineTo(x + w, y + (h * i) / 3);
        }
        octx.stroke();
        octx.fillStyle = '#fff';
        for (const [px, py] of [[x, y], [x + w, y], [x, y + h], [x + w, y + h]]) {
            octx.fillRect(px - 5, py - 5, 10, 10);
        }
    }

    function redraw() {
        if (!state.img) return;
        drawBase();
        drawOverlay();
    }

    function setAngle(deg, resetFrame = true) {
        let a = Number(deg);
        if (!Number.isFinite(a)) a = 0;
        a = Math.round(clamp(a, -180, 180) * 10) / 10;
        state.angle = a;
        angleRange.value = String(a);
        angleNum.value = String(a);
        layout();
        if (resetFrame) resetCrop();
        redraw();
    }

    // ---- crop interaction -------------------------------------------------
    function pointerPos(ev) {
        const r = overlay.getBoundingClientRect();
        return {
            x: ((ev.clientX - r.left) / r.width) * overlay.width,
            y: ((ev.clientY - r.top) / r.height) * overlay.height,
        };
    }

    function hitTest(p) {
        const { x, y, w, h } = state.crop;
        const corners = { nw: [x, y], ne: [x + w, y], sw: [x, y + h], se: [x + w, y + h] };
        for (const [name, [cx, cy]] of Object.entries(corners)) {
            if (Math.hypot(p.x - cx, p.y - cy) <= HANDLE) return name;
        }
        if (p.x >= x && p.x <= x + w && p.y >= y && p.y <= y + h) return 'move';
        return null;
    }

    function resizeFromCorner(corner, p) {
        const cw = overlay.width;
        const ch = overlay.height;
        const o = state.drag.origin;
        // The corner opposite to the one being dragged stays fixed.
        const fx = corner.includes('w') ? o.x + o.w : o.x;
        const fy = corner.includes('n') ? o.y + o.h : o.y;
        let px = clamp(p.x, 0, cw);
        let py = clamp(p.y, 0, ch);
        let w = Math.max(MIN_CROP, Math.abs(px - fx));
        let h = Math.max(MIN_CROP, Math.abs(py - fy));
        if (state.aspect) {
            // Keep the ratio: follow the larger movement, then clamp to the preview.
            if (w / state.aspect > h) h = w / state.aspect; else w = h * state.aspect;
            const dirX = px >= fx ? 1 : -1;
            const dirY = py >= fy ? 1 : -1;
            const maxW = dirX > 0 ? cw - fx : fx;
            const maxH = dirY > 0 ? ch - fy : fy;
            if (w > maxW) { w = maxW; h = w / state.aspect; }
            if (h > maxH) { h = maxH; w = h * state.aspect; }
            px = fx + dirX * w;
            py = fy + dirY * h;
        }
        state.crop = { x: Math.min(fx, px), y: Math.min(fy, py), w, h };
        if (!state.aspect) {
            state.crop.x = clamp(state.crop.x, 0, cw - state.crop.w);
            state.crop.y = clamp(state.crop.y, 0, ch - state.crop.h);
        }
    }

    overlay.addEventListener('pointerdown', (ev) => {
        if (!state.img) return;
        const p = pointerPos(ev);
        const hit = hitTest(p);
        if (!hit) return;
        overlay.setPointerCapture(ev.pointerId);
        state.drag = { mode: hit, start: p, origin: { ...state.crop } };
        ev.preventDefault();
    });

    overlay.addEventListener('pointermove', (ev) => {
        if (!state.img) return;
        const p = pointerPos(ev);
        if (!state.drag) {
            const hit = hitTest(p);
            overlay.style.cursor = hit === 'move' ? 'move' : hit ? (hit === 'nw' || hit === 'se' ? 'nwse-resize' : 'nesw-resize') : 'default';
            return;
        }
        if (state.drag.mode === 'move') {
            const o = state.drag.origin;
            state.crop = {
                x: clamp(o.x + p.x - state.drag.start.x, 0, overlay.width - o.w),
                y: clamp(o.y + p.y - state.drag.start.y, 0, overlay.height - o.h),
                w: o.w, h: o.h,
            };
        } else {
            resizeFromCorner(state.drag.mode, p);
        }
        drawOverlay();
    });

    const endDrag = (ev) => {
        if (state.drag && overlay.hasPointerCapture(ev.pointerId)) overlay.releasePointerCapture(ev.pointerId);
        state.drag = null;
    };
    overlay.addEventListener('pointerup', endDrag);
    overlay.addEventListener('pointercancel', endDrag);

    // ---- controls ---------------------------------------------------------
    angleRange.addEventListener('input', () => setAngle(angleRange.value));
    angleNum.addEventListener('change', () => setAngle(angleNum.value));
    $('image-editor-left').addEventListener('click', () => setAngle(wrapAngle(state.angle - 90)));
    $('image-editor-right').addEventListener('click', () => setAngle(wrapAngle(state.angle + 90)));
    $('image-editor-reset').addEventListener('click', () => {
        state.aspect = null;
        aspectSel.value = 'free';
        setAngle(0);
    });
    $('image-editor-auto').addEventListener('click', () => {
        state.crop = insetRect(state.aspect);
        drawOverlay();
    });
    aspectSel.addEventListener('change', () => {
        const v = aspectSel.value;
        if (v === 'free') {
            state.aspect = null;
        } else {
            const [a, b] = v.split(':').map(Number);
            state.aspect = a / b;
        }
        resetCrop();
        drawOverlay();
    });

    function wrapAngle(a) {
        if (a > 180) return a - 360;
        if (a < -180) return a + 360;
        return a;
    }

    // ---- open / apply / close ---------------------------------------------
    function releaseObjectUrl() {
        if (state.objectUrl) {
            URL.revokeObjectURL(state.objectUrl);
            state.objectUrl = null;
        }
    }

    function loadImage(blob) {
        return new Promise((resolve, reject) => {
            releaseObjectUrl();
            state.objectUrl = URL.createObjectURL(blob);
            const img = new Image();
            img.onload = () => resolve(img);
            img.onerror = () => reject(new Error('decode'));
            img.src = state.objectUrl;
        });
    }

    async function open(blob, name) {
        showError('');
        try {
            state.img = await loadImage(blob);
        } catch (e) {
            state.img = null;
            window.showToast && window.showToast(dlg.dataset.errorLoad || 'Could not open this image.', 'alert-error');
            return;
        }
        state.name = (name || 'image').replace(/\.[^.]+$/, '') || 'image';
        state.aspect = null;
        aspectSel.value = 'free';
        if (!dlg.open) dlg.showModal();
        setAngle(0);
    }

    function exportBlob() {
        const { x, y, w, h } = state.crop;
        const nx = x / state.scale;
        const ny = y / state.scale;
        const nw = Math.max(1, w / state.scale);
        const nh = Math.max(1, h / state.scale);
        const f = Math.min(1, MAX_OUTPUT_EDGE / Math.max(nw, nh));
        const out = document.createElement('canvas');
        out.width = Math.max(1, Math.round(nw * f));
        out.height = Math.max(1, Math.round(nh * f));
        const ctx = out.getContext('2d');
        ctx.fillStyle = '#ffffff'; // JPEG has no alpha; empty corners become white
        ctx.fillRect(0, 0, out.width, out.height);
        ctx.scale(f, f);
        ctx.translate(-nx, -ny);
        ctx.translate(state.W / 2, state.H / 2);
        ctx.rotate(rad(state.angle));
        ctx.drawImage(state.img, -state.img.naturalWidth / 2, -state.img.naturalHeight / 2);
        return new Promise((resolve) => out.toBlob(resolve, 'image/jpeg', 0.92));
    }

    async function apply() {
        const blob = await exportBlob();
        if (!blob) {
            showError(dlg.dataset.errorLoad || 'Could not export the image.');
            return;
        }
        const file = new File([blob], state.name + '.jpg', { type: 'image/jpeg', lastModified: Date.now() });
        const dt = new DataTransfer();
        dt.items.add(file);
        input.files = dt.files;
        updateThumb(file);
        editBtn.disabled = false;
        dlg.close();
    }

    function updateThumb(file) {
        if (!thumb) return;
        if (thumb.dataset.url) URL.revokeObjectURL(thumb.dataset.url);
        const url = URL.createObjectURL(file);
        thumb.dataset.url = url;
        thumb.src = url;
        thumb.closest('[data-image-edit-thumb]')?.classList.remove('hidden');
    }

    $('image-editor-apply').addEventListener('click', apply);
    $('image-editor-cancel').addEventListener('click', () => dlg.close());
    dlg.addEventListener('close', () => { releaseObjectUrl(); state.img = null; state.drag = null; });

    editBtn.addEventListener('click', () => {
        const f = input.files && input.files[0];
        if (f) open(f, f.name);
    });
    input.addEventListener('change', () => {
        const f = input.files && input.files[0];
        editBtn.disabled = !f;
        if (f) updateThumb(f);
    });
    if (editCurrentBtn) {
        editCurrentBtn.addEventListener('click', async () => {
            try {
                const res = await fetch(editCurrentBtn.dataset.src, { credentials: 'same-origin' });
                if (!res.ok) throw new Error(String(res.status));
                const name = editCurrentBtn.dataset.src.split('/').pop() || 'image.jpg';
                await open(await res.blob(), name);
            } catch (e) {
                window.showToast && window.showToast(dlg.dataset.errorLoad || 'Could not open this image.', 'alert-error');
            }
        });
    }
    // Other scripts (paste, camera) ask the editor to open on the file they just set.
    document.addEventListener('wledger:edit-image', () => {
        const f = input.files && input.files[0];
        if (f && !dlg.open) open(f, f.name);
    });
    editBtn.disabled = !(input.files && input.files.length);
})();
