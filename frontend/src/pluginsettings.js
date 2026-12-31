// Controls for the settings a plugin declares, shared by the Settings topics
// (core plugins) and the Plugins page (third-party ones).

import {operation} from "./operation.js";
import {view} from "./parts.js";
import {getSetting, setSetting} from "./settings.js";
import {el, field, row, seg, slider, toggle} from "./widgets.js";

function secretControl(info, s) {
    const at = {pluginId: info.manifest.id, key: s.key};
    const input = el("input", {type: "password", className: "text", placeholder: "Loading…", autocomplete: "off", ariaLabel: s.label});
    const clear = el("button", {type: "button", className: "btn-subtle", textContent: "Clear", hidden: true});
    const show = (saved) => {
        input.value = "";
        input.placeholder = saved ? "•••••••• (saved)" : "Not set";
        clear.hidden = !saved;
    };
    const save = async (value) => {
        try {
            await operation("secrets.set", {...at, value});
            show(value !== "");
        } catch (e) {
            input.value = "";
            input.placeholder = `Could not save: ${e?.message ?? e}`;
        }
    };
    clear.addEventListener("click", () => save(""));
    input.addEventListener("change", () => input.value.trim() && save(input.value.trim()));
    operation("secrets.has", at).then(show, () => show(false));
    return field(s.label, el("div", {className: "field-row"}, input, clear), undefined, s.description);
}

/** The control of one declared setting. */
export const settingControl = view("settings.control", "The control of one plugin setting", (info, s) => {
    const key = `plugin.${info.manifest.id}.${s.key}`;
    const cur = getSetting(key) ?? s.default;
    const set = (v) => setSetting(key, v);
    switch (s.type) {
        case "bool":
            return row(s.label, toggle(!!cur, set, s.label), s.description);
        case "enum":
            return field(s.label, seg(s.options.map((o) => ({id: o.value, label: o.label})), cur, set), undefined, s.description);
        case "number": {
            const f = field(s.label, slider(s.min ?? 0, s.max ?? 100, s.step ?? 1, cur, (v) => {
                f.querySelector(".label span").textContent = String(v);
                set(v);
            }), String(cur), s.description);
            return f;
        }
        case "secret":
            return secretControl(info, s);
        default: {
            const input = el("input", {type: "text", className: "text", value: cur ?? "", ariaLabel: s.label});
            input.addEventListener("change", () => set(input.value));
            return field(s.label, input, undefined, s.description);
        }
    }
});

/** A yes/no question before something the user may not expect. Resolves to true for yes. */
export function confirmDialog(title, text, yes) {
    return new Promise((resolve) => {
        const dialog = el("dialog", {className: "modal confirm-dialog"},
            el("div", {className: "pd-title", textContent: title}),
            el("div", {className: "confirm-text", textContent: text}),
            el("div", {className: "pd-actions"},
                el("button", {type: "button", className: "btn-subtle", textContent: "Cancel", onclick: () => dialog.close()}),
                el("button", {type: "button", className: "pd-save", textContent: yes, onclick: () => dialog.close("yes")})));
        dialog.setAttribute("aria-label", title);
        dialog.addEventListener("keydown", (e) => e.stopPropagation()); // keep app shortcuts out
        dialog.addEventListener("close", () => {
            dialog.remove();
            resolve(dialog.returnValue === "yes");
        });
        document.body.append(dialog);
        dialog.showModal();
    });
}
