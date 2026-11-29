// Adds two more ways to set a part's image besides picking a file: pasting from the
// clipboard (Ctrl+V or the Paste button) and taking a photo with the device camera.
// Both place the picture in the form's <input type="file" name="image"> and then open
// the crop/rotate editor so it can be adjusted before saving.
(function () {
    const form = document.getElementById('part-form');
    if (!form) return;
    const input = form.querySelector('input[type="file"][name="image"]');
    if (!input) return;

    const $ = (id) => document.getElementById(id);
    const pasteBtn = $('image-paste-btn');
    const cameraBtn = $('image-camera-btn');
    const fallbackInput = $('image-capture-input');
    const dlg = $('camera-capture');
    const video = $('camera-video');
    const captureBtn = $('camera-capture-btn');
    const switchBtn = $('camera-switch-btn');
    const cancelBtn = $('camera-cancel-btn');
    const errorBox = $('camera-error');

    const ALLOWED = { 'image/png': 'png', 'image/jpeg': 'jpg', 'image/webp': 'webp' };

    function message(key, fallback) {
        return (dlg && dlg.dataset[key]) || (form.dataset[key]) || fallback;
    }
    function toast(text, kind) {
        if (window.showToast) window.showToast(text, kind || 'alert-info');
    }

    // The server accepts jpg/png/webp only: anything else (gif, bmp, ...) is redrawn as PNG.
    async function normalize(blob, baseName) {
        const ext = ALLOWED[blob.type];
        if (ext) return new File([blob], `${baseName}.${ext}`, { type: blob.type, lastModified: Date.now() });
        const bmp = await createImageBitmap(blob);
        const canvas = document.createElement('canvas');
        canvas.width = bmp.width;
        canvas.height = bmp.height;
        canvas.getContext('2d').drawImage(bmp, 0, 0);
        const png = await new Promise((resolve) => canvas.toBlob(resolve, 'image/png'));
        return new File([png], `${baseName}.png`, { type: 'image/png', lastModified: Date.now() });
    }

    function useFile(file) {
        const dt = new DataTransfer();
        dt.items.add(file);
        input.files = dt.files;
        input.dispatchEvent(new Event('change', { bubbles: true }));
        // Let the editor open on the new picture so it can be cropped or straightened.
        document.dispatchEvent(new CustomEvent('wledger:edit-image'));
    }

    // ---- paste ------------------------------------------------------------
    function imageFrom(dataTransfer) {
        if (!dataTransfer) return null;
        for (const f of dataTransfer.files || []) {
            if (f.type.startsWith('image/')) return f;
        }
        for (const item of dataTransfer.items || []) {
            if (item.kind === 'file' && item.type.startsWith('image/')) return item.getAsFile();
        }
        return null;
    }

    document.addEventListener('paste', async (ev) => {
        if (dlg && dlg.open) return;
        const file = imageFrom(ev.clipboardData);
        if (!file) return; // plain text pastes behave normally
        const target = ev.target;
        const typing = target && target.matches && target.matches('input:not([type="file"]), textarea, [contenteditable="true"]');
        if (typing && ev.clipboardData.getData('text/plain')) return; // text + image: keep the text paste
        ev.preventDefault();
        try {
            useFile(await normalize(file, 'pasted-image'));
        } catch (e) {
            toast(message('errorPaste', 'Could not read the pasted image.'), 'alert-error');
        }
    });

    if (pasteBtn) {
        pasteBtn.addEventListener('click', async () => {
            if (!navigator.clipboard || !navigator.clipboard.read) {
                toast(message('hintPaste', 'Press Ctrl+V to paste an image.'));
                return;
            }
            try {
                const items = await navigator.clipboard.read();
                for (const item of items) {
                    const type = item.types.find((t) => t.startsWith('image/'));
                    if (type) {
                        useFile(await normalize(await item.getType(type), 'pasted-image'));
                        return;
                    }
                }
                toast(message('errorNoImage', 'No image found in the clipboard.'), 'alert-warning');
            } catch (e) {
                toast(message('hintPaste', 'Press Ctrl+V to paste an image.'));
            }
        });
    }

    // ---- camera -----------------------------------------------------------
    let stream = null;
    let facing = 'environment';

    function stopStream() {
        if (stream) stream.getTracks().forEach((t) => t.stop());
        stream = null;
        if (video) video.srcObject = null;
    }

    function showCameraError(text) {
        if (!errorBox) return toast(text, 'alert-error');
        errorBox.textContent = text;
        errorBox.classList.toggle('hidden', !text);
    }

    async function startStream() {
        stopStream();
        showCameraError('');
        stream = await navigator.mediaDevices.getUserMedia({
            video: { facingMode: { ideal: facing }, width: { ideal: 1920 }, height: { ideal: 1080 } },
            audio: false,
        });
        video.srcObject = stream;
        await video.play();
        if (switchBtn) {
            const cams = (await navigator.mediaDevices.enumerateDevices()).filter((d) => d.kind === 'videoinput');
            switchBtn.classList.toggle('hidden', cams.length < 2);
        }
    }

    async function openCamera() {
        if (!navigator.mediaDevices || !navigator.mediaDevices.getUserMedia || !dlg) {
            // No live camera API (for example an insecure page): hand over to the phone's camera app.
            if (fallbackInput) fallbackInput.click();
            else toast(message('errorCamera', 'The camera is not available.'), 'alert-error');
            return;
        }
        dlg.showModal();
        try {
            await startStream();
        } catch (e) {
            showCameraError(message('errorCamera', 'The camera is not available.'));
        }
    }

    if (cameraBtn) cameraBtn.addEventListener('click', openCamera);
    if (switchBtn) {
        switchBtn.addEventListener('click', async () => {
            facing = facing === 'environment' ? 'user' : 'environment';
            try { await startStream(); } catch (e) { showCameraError(message('errorCamera', 'The camera is not available.')); }
        });
    }
    if (captureBtn) {
        captureBtn.addEventListener('click', async () => {
            if (!stream || !video.videoWidth) return;
            const canvas = document.createElement('canvas');
            canvas.width = video.videoWidth;
            canvas.height = video.videoHeight;
            canvas.getContext('2d').drawImage(video, 0, 0);
            const blob = await new Promise((resolve) => canvas.toBlob(resolve, 'image/jpeg', 0.92));
            dlg.close();
            if (blob) useFile(new File([blob], 'photo.jpg', { type: 'image/jpeg', lastModified: Date.now() }));
        });
    }
    if (cancelBtn) cancelBtn.addEventListener('click', () => dlg.close());
    if (dlg) dlg.addEventListener('close', stopStream);

    if (fallbackInput) {
        fallbackInput.addEventListener('change', async () => {
            const f = fallbackInput.files && fallbackInput.files[0];
            if (!f) return;
            try { useFile(await normalize(f, 'photo')); } catch (e) { toast(message('errorPaste', 'Could not read the image.'), 'alert-error'); }
            fallbackInput.value = '';
        });
    }
})();
