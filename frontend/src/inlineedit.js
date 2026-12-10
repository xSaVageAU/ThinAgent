// Inline text editing: swaps an element's text for an input in place.
// Enter or leaving the field saves; Escape or an empty value cancels.

/**
 * @param {HTMLElement} el      element whose text is edited (its content is restored afterwards)
 * @param {string} value        current value
 * @param {(next: string) => Promise<void> | void} onCommit  called with a changed, non-empty value
 */
export function startInlineEdit(el, value, onCommit) {
    if (el.querySelector("input.inline-edit")) return;
    const saved = [...el.childNodes];
    const input = document.createElement("input");
    input.type = "text";
    input.className = "inline-edit";
    input.value = value;
    input.setAttribute("aria-label", "New name");
    el.replaceChildren(input);
    input.focus();
    input.select();

    let done = false;
    const finish = async (commit) => {
        if (done) return;
        done = true;
        const next = input.value.trim();
        el.replaceChildren(...saved);
        if (commit && next && next !== value) await onCommit(next);
    };
    input.addEventListener("keydown", (e) => {
        e.stopPropagation(); // keep app shortcuts (Ctrl+N, Enter to send) out of the field
        if (e.key === "Enter") {
            e.preventDefault();
            finish(true);
        } else if (e.key === "Escape") {
            e.preventDefault();
            finish(false);
        }
    });
    input.addEventListener("blur", () => finish(true));
    // A click inside the field must not select or open what it sits on.
    input.addEventListener("click", (e) => e.stopPropagation());
}
