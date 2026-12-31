// Stands in for core.session-info ("replaces" in plugin.json): that plugin does
// not run while this one does, and comes back when this one is turned off.

export function activate(api) {
    api.inspector.addSection({
        id: "tokens",
        title: "Tokens",
        render(el, {session}) {
            const total = (session?.messages ?? []).reduce((n, m) => n + (m.meta?.usage?.total_tokens ?? m.meta?.usage?.totalTokens ?? 0), 0);
            el.textContent = `${total.toLocaleString()} in this chat`;
        },
    });
}
