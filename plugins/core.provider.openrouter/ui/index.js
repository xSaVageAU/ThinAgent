// OpenRouter UI module: adds a compact model switcher to the composer bar.

const PRESETS = [
    {id: "deepseek/deepseek-chat", label: "DeepSeek Chat"},
    {id: "deepseek/deepseek-r1", label: "DeepSeek R1"},
    {id: "anthropic/claude-haiku-5.5", label: "Claude Haiku 5.5"},
    {id: "anthropic/claude-sonnet-4", label: "Claude Sonnet 4"},
    {id: "openai/gpt-4.1-mini", label: "GPT-4.1 Mini"},
];

export function activate(api) {
    const style = document.createElement("style");
    style.textContent = `
.or-model-wrap {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-size: 12px;
    color: var(--muted);
}
.or-model-select {
    appearance: none;
    -webkit-appearance: none;
    padding: 3px 22px 3px 8px;
    border: 1px solid var(--border);
    border-radius: 7px;
    background: var(--surface) url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='12' height='12' viewBox='0 0 24 24' fill='none' stroke='%23888' stroke-width='2'%3E%3Cpath d='M6 9l6 6 6-6'/%3E%3C/svg%3E") no-repeat right 6px center;
    color: var(--muted);
    font-size: 12px;
    cursor: pointer;
    outline: none;
    transition: border-color 0.15s, color 0.15s;
}
.or-model-select:hover, .or-model-select:focus {
    border-color: rgba(var(--accent-rgb), 0.45);
    color: var(--text);
}
.or-model-select option {
    background: var(--surface);
    color: var(--text);
}
`;
    document.head.append(style);

    const wrap = document.createElement("div");
    wrap.className = "or-model-wrap";

    const select = document.createElement("select");
    select.className = "or-model-select";
    select.title = "OpenRouter model";
    select.setAttribute("aria-label", "OpenRouter model");

    function syncOptions(current) {
        const cur = (current || "deepseek/deepseek-chat").trim();
        select.replaceChildren();
        let matched = false;
        for (const p of PRESETS) {
            const opt = document.createElement("option");
            opt.value = p.id;
            opt.textContent = p.label;
            if (p.id === cur) {
                opt.selected = true;
                matched = true;
            }
            select.append(opt);
        }
        if (!matched && cur) {
            const custom = document.createElement("option");
            custom.value = cur;
            custom.textContent = cur.split("/").pop() || cur;
            custom.selected = true;
            select.prepend(custom);
        }
        const other = document.createElement("option");
        other.value = "__custom__";
        other.textContent = "Custom model…";
        select.append(other);
    }

    select.addEventListener("change", () => {
        if (select.value === "__custom__") {
            const cur = api.settings.get("model") || "deepseek/deepseek-chat";
            const next = window.prompt("Enter OpenRouter model slug (e.g. deepseek/deepseek-chat):", cur);
            if (next && next.trim()) {
                api.settings.set("model", next.trim());
                syncOptions(next.trim());
            } else {
                syncOptions(cur);
            }
            return;
        }
        api.settings.set("model", select.value);
    });

    syncOptions(api.settings.get("model"));
    api.settings.onChange((s) => syncOptions(s.model));

    wrap.append(select);
    api.composer.add(wrap, {order: 0});

    return () => {
        style.remove();
    };
}
