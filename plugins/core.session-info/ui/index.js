// Core UI plugin: renders tool_call message parts as collapsible cards and displays model/token/cost usage.

function argSummary(name, rawArgs) {
    try {
        const a = typeof rawArgs === "string" ? JSON.parse(rawArgs) : rawArgs;
        if (!a || typeof a !== "object") return "";
        if (a.path) return a.path;
        if (a.command) return a.command.length > 60 ? a.command.slice(0, 60) + "…" : a.command;
        const keys = Object.keys(a);
        if (keys.length) return String(a[keys[0]]).slice(0, 50);
    } catch {
        // ignore
    }
    return "";
}

function prettyArgs(rawArgs) {
    try {
        const a = typeof rawArgs === "string" ? JSON.parse(rawArgs) : rawArgs;
        return JSON.stringify(a, null, 2);
    } catch {
        return String(rawArgs ?? "");
    }
}

function shortModel(m) {
    if (!m) return "";
    const parts = String(m).split("/");
    return parts[parts.length - 1];
}

function formatUsage(meta) {
    const bits = [];
    if (meta.model) bits.push(shortModel(meta.model));
    const u = meta.usage;
    if (u && typeof u === "object") {
        const tok = u.total_tokens ?? ((u.prompt_tokens ?? 0) + (u.completion_tokens ?? 0));
        if (tok > 0) bits.push(`${Math.round(tok).toLocaleString()} tok`);
        if (typeof u.cost === "number" && u.cost > 0) {
            bits.push(u.cost < 0.01 ? `$${u.cost.toFixed(4)}` : `$${u.cost.toFixed(3)}`);
        }
    }
    if (typeof meta.steps === "number" && meta.steps > 1) {
        bits.push(`${meta.steps} steps`);
    }
    return bits.join(" · ");
}

export function activate(api) {
    // Inject minimal scoped styles for tool-call cards (removed automatically on unload).
    const style = document.createElement("style");
    style.textContent = `
.tc-card {
    margin: 0;
    border: 1px solid var(--border);
    border-radius: 7px;
    background: var(--sidebar-bg);
    font-size: 12px;
    overflow: hidden;
    transition: border-color 0.12s, background 0.12s;
}
.tc-card:hover { background: var(--surface); }
.tc-card[open] { margin: 4px 0; background: var(--sidebar-bg); }
.tc-card > summary {
    display: flex;
    align-items: center;
    gap: 7px;
    padding: 4px 9px;
    cursor: pointer;
    list-style: none;
    user-select: none;
}
.tc-card > summary::-webkit-details-marker { display: none; }
.tc-dot {
    width: 6px; height: 6px; border-radius: 50%; flex: 0 0 auto;
    background: var(--accent);
}
.tc-dot.running { animation: pulse-dot 1.1s ease-in-out infinite; }
.tc-dot.done { background: #4cc38a; }
.tc-dot.error { background: #e5736b; }
.tc-name { font-family: ui-monospace, Consolas, monospace; font-weight: 500; color: var(--text); }
.tc-arg {
    flex: 1; min-width: 0; color: var(--muted);
    font-family: ui-monospace, Consolas, monospace; font-size: 11.5px;
    white-space: nowrap; overflow: hidden; text-overflow: ellipsis;
}
.tc-chev {
    flex: 0 0 auto; font-size: 12px; color: var(--faint);
    transition: transform 0.14s var(--ease);
}
.tc-card[open] > summary .tc-chev { transform: rotate(90deg); }
.tc-body {
    border-top: 1px solid var(--border);
    padding: 7px 10px;
    display: flex; flex-direction: column; gap: 6px;
}
.tc-label { font-size: 10.5px; text-transform: uppercase; letter-spacing: 0.04em; color: var(--faint); }
.tc-pre {
    margin: 0; padding: 6px 8px; border-radius: 6px;
    background: var(--bg); color: var(--muted);
    font: 11.5px/1.45 ui-monospace, Consolas, monospace;
    max-height: 220px; overflow: auto; white-space: pre-wrap; overflow-wrap: anywhere;
}
.usage-badge {
    font-size: 11px; color: var(--faint); padding: 0 4px;
}
`;
    document.head.append(style);

    // 1. Register collapsible tool_call part renderer.
    api.messages.registerRenderer("tool_call", (part) => {
        const d = part.data ?? {};
        const status = d.status || "running";
        const details = document.createElement("details");
        details.className = "tc-card";

        const summary = document.createElement("summary");
        const dot = document.createElement("span");
        dot.className = `tc-dot ${status}`;
        const name = document.createElement("span");
        name.className = "tc-name";
        name.textContent = d.name || "tool";
        const arg = document.createElement("span");
        arg.className = "tc-arg";
        arg.textContent = argSummary(d.name, d.arguments);
        const chev = document.createElement("span");
        chev.className = "tc-chev";
        chev.setAttribute("aria-hidden", "true");
        chev.textContent = "›";
        summary.append(dot, name, arg, chev);
        details.append(summary);

        const body = document.createElement("div");
        body.className = "tc-body";

        if (d.arguments) {
            const l1 = document.createElement("div");
            l1.className = "tc-label";
            l1.textContent = "Arguments";
            const p1 = document.createElement("pre");
            p1.className = "tc-pre";
            p1.textContent = prettyArgs(d.arguments);
            body.append(l1, p1);
        }
        if (d.output !== undefined) {
            const l2 = document.createElement("div");
            l2.className = "tc-label";
            l2.textContent = status === "error" ? "Error" : "Output";
            const p2 = document.createElement("pre");
            p2.className = "tc-pre";
            p2.textContent = d.output;
            body.append(l2, p2);
        }
        details.append(body);
        return details;
    });

    // 2. Decorate assistant messages with model/token/cost usage.
    api.messages.decorate((el, message) => {
        if (!api.settings.all().showUsage) return;
        if (message.role !== "assistant" || !message.meta) return;
        const text = formatUsage(message.meta);
        if (!text) return;
        const badge = document.createElement("div");
        badge.className = "usage-badge";
        badge.textContent = text;
        el.append(badge);
    });

    // 3. Running session context & cost pill in the composer bar.
    const pill = document.createElement("span");
    pill.style.cssText = "margin-left:auto;font-size:11.5px;color:var(--faint);white-space:nowrap";
    pill.hidden = true;

    function updateSessionPill(session) {
        if (!api.settings.all().showUsage || !session?.messages?.length) {
            pill.hidden = true;
            return;
        }
        let totalCost = 0;
        let lastCtx = 0;
        for (const m of session.messages) {
            const u = m.meta?.usage;
            if (!u || typeof u !== "object") continue;
            if (typeof u.cost === "number") totalCost += u.cost;
            const ctx = u.prompt_tokens ?? u.total_tokens ?? 0;
            if (ctx > 0) lastCtx = ctx;
        }
        const bits = [];
        if (lastCtx > 0) {
            bits.push(lastCtx >= 1000 ? `${(lastCtx / 1000).toFixed(1)}k ctx` : `${Math.round(lastCtx)} ctx`);
        }
        if (totalCost > 0) {
            bits.push(totalCost < 0.01 ? `$${totalCost.toFixed(4)}` : `$${totalCost.toFixed(3)} session`);
        }
        if (bits.length === 0) {
            pill.hidden = true;
        } else {
            pill.textContent = bits.join(" · ");
            pill.hidden = false;
        }
    }

    api.composer.add(pill, {order: 100});
    updateSessionPill(api.chat.getSession());
    api.chat.onSessionChange(updateSessionPill);

    api.settings.onChange(() => {
        updateSessionPill(api.chat.getSession());
        api.requestRender();
    });

    return () => {
        style.remove();
    };
}
