// Shows a drawer's contents (parts, pictures, quantities) in a floating popup while the
// pointer or keyboard focus is on it. Each hoverable drawer carries a <template
// data-bin-contents> rendered by the server; this script only positions and shows it.
(function () {
    let popup = null;
    let owner = null;

    function ensurePopup() {
        if (popup) return popup;
        popup = document.createElement('div');
        popup.id = 'bin-hover-popup';
        popup.setAttribute('role', 'tooltip');
        // Inline styles: this element is created by script, so no stylesheet class can be relied on.
        popup.style.cssText = [
            'position:fixed', 'z-index:9999', 'display:none', 'width:18rem', 'max-width:90vw',
            'max-height:60vh', 'overflow:hidden', 'padding:0.75rem', 'border-radius:0.5rem',
            'border:1px solid var(--color-base-300)', 'background:var(--color-base-100)',
            'color:var(--color-base-content)', 'box-shadow:0 10px 30px rgba(0,0,0,.35)',
            'pointer-events:none',
        ].join(';');
        document.body.appendChild(popup);
        return popup;
    }

    function place(anchor) {
        const rect = anchor.getBoundingClientRect();
        const box = popup.getBoundingClientRect();
        const margin = 8;
        let top = rect.bottom + margin;
        if (top + box.height > window.innerHeight - margin) top = Math.max(margin, rect.top - box.height - margin);
        let left = rect.left + rect.width / 2 - box.width / 2;
        left = Math.min(Math.max(margin, left), window.innerWidth - box.width - margin);
        popup.style.top = `${top}px`;
        popup.style.left = `${left}px`;
    }

    function show(anchor) {
        const tpl = anchor.querySelector('template[data-bin-contents]');
        if (!tpl) return;
        const el = ensurePopup();
        el.replaceChildren(tpl.content.cloneNode(true));
        el.style.display = 'block';
        owner = anchor;
        place(anchor);
    }

    function hide() {
        if (popup) popup.style.display = 'none';
        owner = null;
    }

    document.addEventListener('mouseover', (ev) => {
        const anchor = ev.target.closest && ev.target.closest('[data-bin-hover]');
        if (anchor && anchor !== owner) show(anchor);
        else if (!anchor && owner) hide();
    });
    document.addEventListener('focusin', (ev) => {
        const anchor = ev.target.closest && ev.target.closest('[data-bin-hover]');
        if (anchor) show(anchor); else hide();
    });
    document.addEventListener('focusout', hide);
    document.addEventListener('keydown', (ev) => { if (ev.key === 'Escape') hide(); });
    // While scrolling, follow the drawer instead of closing: a pointer that stays on a
    // drawer keeps its popup, and the popup only closes once the drawer leaves the screen.
    window.addEventListener('scroll', () => {
        if (!owner) return;
        const r = owner.getBoundingClientRect();
        if (r.bottom < 0 || r.top > window.innerHeight) hide(); else place(owner);
    }, true);
    window.addEventListener('blur', hide);
})();
