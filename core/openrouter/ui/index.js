// Core UI plugin: sign-in below the API key field in Settings > Models.

export function activate(api) {
    const {el} = api.ui;
    /** Redraws the field shown last; the Settings page has one at a time. */
    let refresh = () => {};

    const message = (mark, text, failed = false) => {
        const m = el("span", {className: failed ? "hint err" : "hint", role: "status"}, text);
        m.style.cssText = "display: flex; align-items: center; gap: 8px; margin: 0;";
        if (mark) {
            const dot = el("span", {className: mark});
            dot.style.flex = "0 0 auto";
            m.prepend(dot);
        }
        return m;
    };

    api.core.override("settings.control", (next, info, s) => {
        if (info.manifest.id !== api.id || s.key !== "apiKey") return next();

        const root = el("div", {className: "field"});
        const bar = el("div", {className: "field-row"});
        let last = {};
        let complete = false; // shown until the user does something else here

        const keyField = () => {
            const f = next();
            f.addEventListener("click", () => {
                if (!complete) return;
                complete = false;
                draw(last);
            });
            return f;
        };
        const draw = (status) => {
            // The key may just have been saved: build core's field anew to show it.
            if (last.waiting && !status.waiting) root.firstChild.replaceWith(keyField());
            last = status;
            bar.style.display = status.available || status.waiting ? "" : "none"; // .field-row overrides hidden
            if (status.waiting) {
                bar.replaceChildren(
                    el("button", {type: "button", className: "btn-subtle", textContent: "Cancel", onclick: () => act("auth.cancel")}),
                    message("notice-spinner", "Waiting for sign-in in the browser…"));
                return;
            }
            bar.replaceChildren(el("button", {type: "button", className: "btn-subtle", textContent: "Sign in with OpenRouter", onclick: () => act("auth.start")}));
            if (status.error) bar.append(message("", status.error, true));
            else if (complete) bar.append(message("dot running", "Sign-in complete. API key saved."));
        };
        /** ended: the sign-in has just ended by itself, so without an error it worked. */
        const act = async (method, ended = false) => {
            try {
                const status = await api.call(method, {});
                if (ended || method !== "auth.status") complete = ended && !status.waiting && !status.error;
                draw(status);
            } catch (e) {
                complete = false;
                draw({available: true, waiting: false, error: e?.message ?? String(e)});
            }
        };

        root.append(keyField(), bar);
        bar.style.display = "none";
        refresh = (ended) => act("auth.status", ended);
        refresh();
        return root;
    });
    api.events.on("auth.changed", () => refresh(true));
    api.settings.onChange(() => refresh()); // the base URL decides whether sign-in is offered
}
