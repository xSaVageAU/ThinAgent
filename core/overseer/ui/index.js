// Overseer UI: an Inspector section listing the actions checked in this chat.
// Harmless calls that pass at once are not listed.

const QUESTIONS = {
    fits_request: "matches request",
    needs_permission: "requires permission",
    unsafe: "unsafe",
    stuck: "no progress",
};

export function activate(api) {
    const style = document.createElement("style");
    style.textContent = `
.ov-list { display: flex; flex-direction: column; gap: 8px; max-height: 260px; overflow-y: auto; }
.ov-item { display: grid; grid-template-columns: 14px 1fr; gap: 2px 8px; font-size: 12px; }
.ov-mark { color: #4cc38a; font-weight: 600; }
.ov-item.blocked .ov-mark { color: #e5736b; }
.ov-action {
    font: 11.5px ui-monospace, Consolas, monospace; color: var(--text);
    overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
}
.ov-note { grid-column: 2; color: var(--faint); font-size: 11px; overflow-wrap: anywhere; }
.ov-item.blocked .ov-note { color: var(--muted); }
`;
    document.head.append(style);

    /** @type {Map<string, any[]>} session id -> checks, newest first */
    const cache = new Map();

    function paint(el, checks) {
        el.replaceChildren();
        if (!checks?.length) {
            const none = document.createElement("div");
            none.className = "inspector-empty";
            none.textContent = "No reviewed tool calls.";
            el.append(none);
            return;
        }
        const list = document.createElement("div");
        list.className = "ov-list";
        for (const c of checks) {
            const item = document.createElement("div");
            item.className = "ov-item" + (c.allowed ? "" : " blocked");
            const mark = document.createElement("span");
            mark.className = "ov-mark";
            mark.textContent = c.outcome === "Redirected" ? "↻" : c.allowed ? "✓" : "✕";
            mark.title = c.outcome ? c.outcome : c.allowed ? "Allowed" : "Blocked";
            const action = document.createElement("span");
            action.className = "ov-action";
            action.textContent = c.action || c.tool;
            action.title = c.outcome ? c.action : `${c.tool}: ${c.action}`;
            const note = document.createElement("span");
            note.className = "ov-note";
            const time = c.ms ? `${(c.ms / 1000).toFixed(1)}s` : "fixed rule";
            note.textContent = c.outcome ? `${c.outcome} · ${time}` : c.allowed ? `Allowed · ${time}` : `Blocked: ${c.reason} · ${time}`;
            note.title = [
                ...Object.entries(c.scores ?? {}).map(([k, v]) => `${QUESTIONS[k] ?? k}: ${Math.round(v * 100)}%`),
                c.model ?? "",
            ].filter(Boolean).join("\n");
            item.append(mark, action, note);
            list.append(item);
        }
        el.append(list);
    }

    let shown = {el: null, id: ""}; // what the Inspector currently shows
    function load({el, id}) {
        if (!id) return;
        api.call("overseer.recent", {sessionId: id}).then((res) => {
            cache.set(id, res?.checks ?? []);
            if (el.isConnected) paint(el, cache.get(id));
        }).catch(() => {});
    }
    api.inspector.addSection({
        id: "overseer",
        title: "Overseer",
        order: 35,
        render(el, ctx) {
            shown = {el, id: ctx.session?.id ?? ""};
            paint(el, cache.get(shown.id));
            load(shown);
        },
    });
    api.events.on("checked", (data) => {
        if (data?.sessionId === shown.id) load(shown);
    });

    return () => style.remove();
}
