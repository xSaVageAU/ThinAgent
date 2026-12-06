// Small DOM builders shared by the Settings page and the Plugin Hub.

const BACK_ICON = '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><path d="M19 12H5M12 19l-7-7 7-7"/></svg>';

export function el(tag, props = {}, ...children) {
    const e = Object.assign(document.createElement(tag), props);
    e.append(...children);
    return e;
}

export function backButton(onClick, label = "Back to chat") {
    const icon = el("span", {className: "back-icon", innerHTML: BACK_ICON});
    return el("button", {type: "button", className: "back-btn", onclick: onClick}, icon, el("span", {textContent: label}));
}

/** Segmented control. Updates its own highlight, then calls onPick(id). */
export function seg(options, current, onPick) {
    const wrap = el("div", {className: "seg"});
    for (const o of options) {
        const b = el("button", {
            type: "button", textContent: o.label, className: o.id === current ? "on" : "",
            onclick: () => {
                for (const x of wrap.children) x.classList.toggle("on", x === b);
                onPick(o.id);
            },
        });
        wrap.append(b);
    }
    return wrap;
}

export function field(label, control, valueText, description) {
    const l = el("div", {className: "label"}, label);
    if (valueText !== undefined) l.append(el("span", {textContent: valueText}));
    const f = el("div", {className: "field"}, l);
    if (description) f.append(el("div", {className: "hint", textContent: description}));
    f.append(control);
    return f;
}

export function slider(min, max, step, value, onInput) {
    const r = el("input", {type: "range", min, max, step, value});
    r.addEventListener("input", () => onInput(Number(r.value)));
    return r;
}

export function toggle(checked, onChange, label) {
    const input = el("input", {type: "checkbox", checked});
    if (label) input.setAttribute("aria-label", label);
    input.addEventListener("change", () => onChange(input.checked));
    return el("label", {className: "switch"}, input, el("span", {className: "track"}));
}

export function row(label, control, description) {
    const text = el("div", {className: "row-text"}, el("div", {textContent: label}));
    if (description) text.append(el("div", {className: "hint", textContent: description}));
    return el("div", {className: "row"}, text, control);
}
