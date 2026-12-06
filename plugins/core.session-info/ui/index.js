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
.si-row {
    display: flex; align-items: center; justify-content: space-between; gap: 8px;
    font-size: 12px; color: var(--muted);
}
.si-row .val {
    color: var(--text); font-variant-numeric: tabular-nums;
    white-space: nowrap; overflow: hidden; text-overflow: ellipsis; max-width: 155px;
}
.si-path {
    font: 11px ui-monospace, Consolas, monospace; color: var(--faint);
    white-space: nowrap; overflow: hidden; text-overflow: ellipsis;
}
.si-bar-wrap {
    height: 5px; border-radius: 999px; background: var(--surface-active); overflow: hidden;
    margin: 2px 0 4px;
}
.si-bar-fill {
    height: 100%; border-radius: 999px; background: var(--accent);
    transition: width 0.25s var(--ease);
}
.si-bar-fill.warn { background: #e6a846; }
.si-bar-fill.high { background: #e5736b; }
.si-tool-group { font-size: 12px; }
.si-tool-group > summary {
    display: flex; align-items: center; justify-content: space-between; gap: 6px;
    padding: 3px 0; cursor: pointer; list-style: none; color: var(--text);
}
.si-tool-group > summary::-webkit-details-marker { display: none; }
.si-tool-group > summary .cnt { color: var(--faint); font-variant-numeric: tabular-nums; }
.si-tool-list {
    display: flex; flex-direction: column; gap: 2px;
    padding: 4px 0 4px 10px; border-left: 1px solid var(--border); margin-top: 2px;
}
.si-tool-item {
    font: 11.5px ui-monospace, Consolas, monospace; color: var(--muted);
}
.si-file-item {
    display: flex; align-items: center; justify-content: space-between; gap: 6px;
    font-size: 12px; color: var(--text);
}
.si-file-item .dir {
    font-size: 11px; color: var(--faint);
    white-space: nowrap; overflow: hidden; text-overflow: ellipsis;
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

    // 4. Right-side Inspector sections (individually toggleable in the Inspector header).
    function contextLimitFor(model) {
        const m = String(model || "").toLowerCase();
        if (m.includes("claude")) return 200_000;
        if (m.includes("gemini")) return 1_000_000;
        if (m.includes("gpt-4.1") || m.includes("gpt-5")) return 1_000_000;
        if (m.includes("deepseek")) return 128_000;
        return 128_000;
    }

    function fmtK(n) {
        if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`;
        if (n >= 1_000) return `${(n / 1_000).toFixed(1)}k`;
        return String(Math.round(n));
    }

    function kv(label, val, title) {
        const row = document.createElement("div");
        row.className = "si-row";
        const k = document.createElement("span");
        k.textContent = label;
        const v = document.createElement("span");
        v.className = "val";
        v.textContent = val;
        if (title) v.title = title;
        row.append(k, v);
        return row;
    }

    api.inspector.addSection({
        id: "environment",
        title: "Environment",
        order: 10,
        render(el, ctx) {
            const proj = ctx.project;
            el.append(kv("Project", proj ? proj.name : "General", proj?.rootPath || ""));
            if (proj?.rootPath) {
                const p = document.createElement("div");
                p.className = "si-path";
                p.textContent = proj.rootPath;
                p.title = proj.rootPath;
                el.append(p);
            }
            const lastModel =
                [...(ctx.session?.messages ?? [])].reverse().find((m) => m.meta?.model)?.meta?.model ||
                ctx.getSetting?.("plugin.core.provider.openrouter.model") ||
                "deepseek/deepseek-chat";
            el.append(kv("Model", shortModel(lastModel), lastModel));

            const agent = (ctx.plugins ?? []).find(
                (p) => p.state === "running" && (p.manifest.contributes?.roles ?? []).some((r) => r.role === "agent.runner"),
            );
            el.append(kv("Agent", agent ? agent.manifest.name : "Built-in Echo"));
        },
    });

    api.inspector.addSection({
        id: "context",
        title: "Context",
        order: 20,
        render(el, ctx) {
            const msgs = ctx.session?.messages ?? [];
            let lastPrompt = 0;
            let lastCached = 0;
            let totalTok = 0;
            let totalCost = 0;
            let lastModel = ctx.getSetting?.("plugin.core.provider.openrouter.model") || "";
            for (const m of msgs) {
                if (m.meta?.model) lastModel = m.meta.model;
                const u = m.meta?.usage;
                if (!u || typeof u !== "object") continue;
                const pt = u.prompt_tokens ?? 0;
                const tt = u.total_tokens ?? (pt + (u.completion_tokens ?? 0));
                if (pt > 0) {
                    lastPrompt = pt;
                    lastCached =
                        u.cached_tokens ??
                        u.prompt_tokens_details?.cached_tokens ??
                        u.cache_read_input_tokens ??
                        0;
                } else if (tt > 0) {
                    lastPrompt = tt;
                }
                totalTok += tt;
                if (typeof u.cost === "number") totalCost += u.cost;
            }
            const maxCtx = contextLimitFor(lastModel);
            const pct = maxCtx > 0 ? Math.min(100, Math.round((lastPrompt / maxCtx) * 100)) : 0;

            el.append(kv(`${pct}% used`, `${fmtK(lastPrompt)} / ${fmtK(maxCtx)}`));

            const bar = document.createElement("div");
            bar.className = "si-bar-wrap";
            const fill = document.createElement("div");
            fill.className = "si-bar-fill" + (pct >= 90 ? " high" : pct >= 70 ? " warn" : "");
            fill.style.width = `${pct}%`;
            bar.append(fill);
            el.append(bar);

            if (lastCached > 0 && lastPrompt > 0) {
                const hitPct = Math.min(100, Math.round((lastCached / lastPrompt) * 100));
                el.append(kv("Cached reads", `${fmtK(lastCached)} (${hitPct}%)`));
            }
            el.append(kv("Session tokens", totalTok > 0 ? Math.round(totalTok).toLocaleString() : "0"));
            el.append(kv("Session cost", totalCost > 0 ? (totalCost < 0.01 ? `$${totalCost.toFixed(4)}` : `$${totalCost.toFixed(3)}`) : "$0.00"));
            el.append(kv("Messages", String(msgs.length)));
        },
    });

    api.inspector.addSection({
        id: "tools",
        title: "Tools",
        order: 30,
        render(el, ctx) {
            const groups = ctx.tools ?? [];
            const total = groups.reduce((acc, g) => acc + (g.tools?.length ?? 0), 0);
            if (total === 0) {
                const empty = document.createElement("div");
                empty.className = "inspector-empty";
                empty.textContent = "No tool plugins enabled.";
                el.append(empty);
                return;
            }
            el.append(kv("Available", `${total} from ${groups.length} plugin${groups.length === 1 ? "" : "s"}`));
            for (const g of groups) {
                const det = document.createElement("details");
                det.className = "si-tool-group";
                const sum = document.createElement("summary");
                const name = document.createElement("span");
                name.textContent = `› ${g.pluginName || g.pluginId}`;
                const cnt = document.createElement("span");
                cnt.className = "cnt";
                cnt.textContent = String(g.tools?.length ?? 0);
                sum.append(name, cnt);
                det.append(sum);

                const list = document.createElement("div");
                list.className = "si-tool-list";
                for (const t of g.tools ?? []) {
                    const item = document.createElement("div");
                    item.className = "si-tool-item";
                    item.textContent = t.name;
                    if (t.description) item.title = t.description;
                    list.append(item);
                }
                det.append(list);
                el.append(det);
            }
        },
    });

    api.inspector.addSection({
        id: "files",
        title: "Files touched",
        order: 40,
        render(el, ctx) {
            const seen = new Map();
            for (const m of ctx.session?.messages ?? []) {
                for (const p of m.parts ?? []) {
                    if (p.type !== "tool_call") continue;
                    const name = p.data?.name;
                    if (name !== "write_file" && name !== "edit_file") continue;
                    try {
                        const a = typeof p.data.arguments === "string" ? JSON.parse(p.data.arguments) : p.data.arguments;
                        if (a?.path) seen.set(a.path, name);
                    } catch {
                        // ignore
                    }
                }
            }
            if (seen.size === 0) return;
            for (const [full] of [...seen.entries()].reverse()) {
                const norm = String(full).replace(/\\/g, "/");
                const idx = norm.lastIndexOf("/");
                const file = idx >= 0 ? norm.slice(idx + 1) : norm;
                const dir = idx >= 0 ? norm.slice(0, idx) : "";
                const row = document.createElement("div");
                row.className = "si-file-item";
                row.title = full;
                const f = document.createElement("span");
                f.textContent = file;
                row.append(f);
                if (dir) {
                    const d = document.createElement("span");
                    d.className = "dir";
                    d.textContent = dir;
                    row.append(d);
                }
                el.append(row);
            }
        },
    });

    return () => {
        style.remove();
    };
}
