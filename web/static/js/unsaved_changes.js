// Warns before leaving a page whose forms have unsaved changes.
//
// A form opts in with the `data-warn-unsaved` attribute. Its fields are snapshotted once the
// page (and Alpine) is ready; leaving the page while the current values differ from the
// snapshot makes the browser ask for confirmation (the standard `beforeunload` dialog).
// Putting the values back, or saving, clears the warning. Fields (or their wrappers) marked
// `data-unsaved-ignore` are left out of the comparison.
(function () {
    const tracked = new Map(); // form -> Map(key -> value)
    let saving = false;

    function fieldState(el) {
        switch (el.type) {
            case 'checkbox':
            case 'radio':
                return el.checked ? '1:' + el.value : '0';
            case 'file':
                return Array.from(el.files || []).map(f => f.name + ':' + f.size).join(',');
            case 'select-multiple':
                return Array.from(el.selectedOptions).map(o => o.value).join(',');
            default:
                return el.value;
        }
    }

    // key = field name + its rank among the fields of that name (rows of a repeated list)
    function serialize(form) {
        const state = new Map();
        const seen = {};
        Array.from(form.elements).forEach((el) => {
            if (!el.name || el.disabled || el.closest('[data-unsaved-ignore]')) return;
            if (el.type === 'submit' || el.type === 'button' || el.type === 'reset') return;
            const rank = seen[el.name] = (seen[el.name] || 0) + 1;
            state.set(el.name + '#' + rank, fieldState(el));
        });
        return state;
    }

    function same(a, b) {
        if (a.size !== b.size) return false;
        for (const [k, v] of a) if (b.get(k) !== v) return false;
        return true;
    }

    function snapshot(form) {
        tracked.set(form, serialize(form));
    }

    function arm() {
        tracked.forEach((_, form) => { if (!form.isConnected) tracked.delete(form); });
        document.querySelectorAll('form[data-warn-unsaved]').forEach(snapshot);
    }

    function isDirty() {
        for (const [form, snap] of tracked) {
            if (form.isConnected && !same(serialize(form), snap)) return true;
        }
        return false;
    }

    window.addEventListener('beforeunload', (e) => {
        if (saving || !isDirty()) return;
        e.preventDefault();
        e.returnValue = ''; // required by some browsers; the text itself is not shown
        return '';
    });

    // A real submission (not cancelled by a handler such as a confirm()) is a save.
    document.addEventListener('submit', (e) => {
        if (!e.defaultPrevented && e.target.matches && e.target.matches('form[data-warn-unsaved]')) saving = true;
    });

    // A form that saves itself through htmx stays on the page: once that request succeeds its
    // values become the reference. Requests sent by fields inside the form (suggestions,
    // option lists...) are not saves and must not hide pending edits.
    document.addEventListener('htmx:afterRequest', (e) => {
        const form = e.detail && e.detail.elt;
        if (form && form.matches && form.matches('form[data-warn-unsaved]') && e.detail.successful) snapshot(form);
    });

    // Rows added or removed inside the form by htmx (e.g. deleting a saved link) are already
    // stored on the server: take the fields of the names whose number of rows changed as the
    // new reference, and leave every other pending edit alone.
    document.addEventListener('htmx:afterSettle', (e) => {
        const target = e.detail && e.detail.elt;
        const form = target && target.closest ? target.closest('form[data-warn-unsaved]') : null;
        const snap = form && tracked.get(form);
        if (!snap) return;
        const now = serialize(form);
        const names = (m) => { const c = {}; m.forEach((_, k) => { const n = k.slice(0, k.lastIndexOf('#')); c[n] = (c[n] || 0) + 1; }); return c; };
        const before = names(snap), after = names(now);
        new Set([...Object.keys(before), ...Object.keys(after)]).forEach((n) => {
            if (before[n] === after[n]) return;
            Array.from(snap.keys()).filter(k => k.slice(0, k.lastIndexOf('#')) === n).forEach(k => snap.delete(k));
            now.forEach((v, k) => { if (k.slice(0, k.lastIndexOf('#')) === n) snap.set(k, v); });
        });
    });

    // Snapshot after Alpine has filled in the form (tags, links, painter state...).
    document.addEventListener('alpine:initialized', () => setTimeout(arm, 0));
    window.addEventListener('load', () => setTimeout(arm, 0));

    window.WLEDgerUnsaved = {
        // For code that saves with form.submit(), which fires no `submit` event.
        markSaved() { saving = true; },
        refresh: arm,
        isDirty,
    };
})();
