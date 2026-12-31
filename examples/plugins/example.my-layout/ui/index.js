// Changing how the app looks and behaves, with api.core.override. Every area,
// renderer, and action of the interface has a name: Plugins > What plugins can
// change lists them.

const CSS = `
.ml { flex: 1; min-height: 0; display: flex; flex-direction: column; gap: 2px; padding: 12px 8px; overflow-y: auto; }
.ml-head { display: flex; justify-content: space-between; align-items: center; padding: 0 8px 8px; font-size: 13px; font-weight: 600; }
.ml button { border: 0; border-radius: 8px; background: none; color: var(--muted); padding: 7px 10px; font-size: 13px; text-align: left; }
.ml button:hover, .ml button.on { background: var(--surface-hover); color: var(--text); }
.ml-quote { align-self: stretch; padding: 2px 0 2px 14px; border-left: 3px solid var(--accent); font-size: var(--font-size); line-height: 1.55; white-space: pre-wrap; }
`;

export function activate(api) {
    const {el} = api.ui;
    const style = el("style", {textContent: CSS});
    document.head.append(style);

    // A region: draw your own version into root. next() would show core's.
    api.core.override("sidebar", (next, root) => {
        const list = el("div", {className: "ml"});
        root.append(list);
        const draw = ({sessions = [], session} = api.core.state()) => {
            list.replaceChildren(
                el("div", {className: "ml-head"}, "Everything",
                    el("button", {type: "button", textContent: "+ New", onclick: () => api.core.call("chat.new")})),
                ...sessions.map((s) => el("button", {
                    type: "button", textContent: s.title, className: s.id === session?.id ? "on" : "",
                    onclick: () => api.core.call("chat.open", s.id),
                    oncontextmenu: (e) => {
                        e.preventDefault();
                        if (confirm(`Delete "${s.title}"?`)) api.core.call("chat.delete", s.id);
                    },
                })));
        };
        draw();
        return api.core.onState(draw); // called when the region goes back to core
    });

    // A view: your messages as quotes; replies stay as core draws them.
    api.core.override("chat.message", (next, message) =>
        message.role === "user" ? el("div", {className: "ml-quote", textContent: message.text}) : next());

    // An action: change what goes in, then let core go ahead.
    api.core.override("chat.send", (next, text) => next(text.replaceAll(":shrug:", "¯\\_(ツ)_/¯")));

    return () => style.remove();
}
