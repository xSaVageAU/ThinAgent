// Core UI plugin: usage stats, context pill, and Inspector sections.

function shortModel(m) {
    if (!m) return "";
    const parts = String(m).split("/");
    return parts[parts.length - 1];
}

function formatUsage(meta) {
    const bits = [];
    if (meta.model) bits.push(shortModel(meta.model) + (meta.upstream ? ` via ${meta.upstream}` : ""));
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
    // The selected LLM provider's current model and context window (models.current).
    /** @type {{id: string, contextLength: number}} */
    let current = {id: "", contextLength: 0};
    async function loadCurrentModel() {
        try {
            const res = await api.services.call("llm.provider", "models.current");
            current = {id: res?.id ?? "", contextLength: Number(res?.contextLength) || 0};
        } catch {
            current = {id: "", contextLength: 0};
        }
        api.requestRender();
    }
    loadCurrentModel();

    // Tools of every running tools.provider, grouped by plugin; reloaded when plugins change.
    /** @type {{pluginId: string, pluginName: string, tools: {name: string, description?: string}[]}[]} */
    let toolGroups = [];
    let toolsSeq = 0;
    async function loadTools() {
        const seq = ++toolsSeq;
        let providers = [];
        try {
            providers = await api.services.list("tools.provider");
        } catch {
            providers = [];
        }
        const groups = await Promise.all(providers.map(async (p) => {
            try {
                const res = await api.services.call({pluginId: p.pluginId}, "tools.list");
                const tools = (res?.tools ?? [])
                    .map((t) => ({name: t?.function?.name, description: t?.function?.description}))
                    .filter((t) => typeof t.name === "string" && t.name);
                return {pluginId: p.pluginId, pluginName: p.name || p.pluginId, tools};
            } catch {
                return null;
            }
        }));
        if (seq !== toolsSeq) return;
        toolGroups = groups.filter(Boolean);
        api.requestRender();
    }
    let toolsTimer = 0;
    api.services.onChange(() => {
        clearTimeout(toolsTimer);
        toolsTimer = setTimeout(() => {
            loadTools();
            loadCurrentModel();
        }, 100);
    });
    loadTools();

    // Inject minimal scoped styles for tool-call cards (removed automatically on unload).
    const style = document.createElement("style");
    style.textContent = `
.si-compact { display: flex; align-items: center; gap: 10px; margin-top: 10px; }
.si-compact-btn {
    padding: 5px 12px; border: 1px solid var(--border); border-radius: 8px;
    background: var(--surface); color: var(--text); font-size: 12px; cursor: pointer;
}
.si-compact-btn:hover:not(:disabled) { border-color: var(--accent); }
.si-compact-btn:disabled { opacity: 0.5; cursor: default; }
.si-compact-note { color: var(--faint); font-size: 11.5px; }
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

    // Decorate assistant messages with model/token/cost usage.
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
            for (const folder of [proj?.rootPath, ...(proj?.folders ?? [])].filter(Boolean)) {
                const p = document.createElement("div");
                p.className = "si-path";
                p.textContent = folder;
                p.title = folder;
                el.append(p);
            }
            // Instruction files the agent has been given in this chat (session meta, written by the runner).
            const instr = Object.keys(ctx.session?.meta?.projectState?.instructions ?? {});
            if (instr.length) {
                const names = instr.map((f) => f.split(/[\\/]/).slice(-2).join("/"));
                el.append(kv("Instructions", names.join(", "), instr.join("\n")));
            }
            const lastModel =
                [...(ctx.session?.messages ?? [])].reverse().find((m) => m.meta?.model)?.meta?.model ||
                ctx.getSetting?.("plugin.core.provider.openrouter.model") ||
                "deepseek/deepseek-chat";
            el.append(kv("Model", shortModel(lastModel), lastModel));

            // Runners provide agent.runner (or list it in the legacy contributes.roles).
            const runnerEntry = (m) =>
                (m.provides ?? []).find((x) => x.interface === "agent.runner") ??
                (m.contributes?.roles ?? []).find((r) => r.role === "agent.runner");
            const runners = (ctx.plugins ?? []).filter((p) => p.state === "running" && runnerEntry(p.manifest));
            // The runner that produced the last reply (meta.runner), else the session's binding,
            // else the global selection.
            const lastRunner = [...(ctx.session?.messages ?? [])].reverse().find((m) => m.meta?.runner)?.meta?.runner;
            const selectedId =
                lastRunner ?? ctx.session?.meta?.bindings?.["agent.runner"] ?? ctx.getSetting?.("role.agent.runner");
            const ranBy = (ctx.plugins ?? []).find((p) => p.manifest.id === lastRunner);
            const agent =
                ranBy ??
                runners.find((p) => p.manifest.id === selectedId) ??
                runners.find((p) => runnerEntry(p.manifest).default) ??
                runners[0];
            el.append(kv("Agent", agent ? agent.manifest.name : "Built-in Echo"));
        },
    });

    api.inspector.addSection({
        id: "context",
        title: "Context",
        order: 20,
        render(el, ctx) {
            const session = ctx.session;
            const msgs = session?.messages ?? [];
            let lastPrompt = 0;
            let lastCached = 0;
            let totalTok = 0;
            let totalCost = 0;
            let compactedSince = false; // a checkpoint is newer than the last usage report
            let lastModel = current.id || ctx.getSetting?.("plugin.core.provider.openrouter.model") || "";
            for (const m of msgs) {
                if (m.parts?.some((p) => p.data?.checkpoint) && !m.meta?.contextTokens) compactedSince = true;
                if (m.meta?.model) lastModel = m.meta.model;
                const u = m.meta?.usage;
                if (!u || typeof u !== "object") continue;
                const pt = u.prompt_tokens ?? 0;
                const tt = u.total_tokens ?? (pt + (u.completion_tokens ?? 0));
                // contextTokens is the last LLM call's prompt; usage sums every call of the run.
                // A compaction reply's usage is the summary call, not the chat's context.
                const compactionOnly = m.parts?.some((p) => p.data?.checkpoint) && !m.meta?.contextTokens;
                const used = compactionOnly ? 0 : m.meta?.contextTokens ?? (m.meta?.steps > 1 ? 0 : pt);
                if (used > 0) {
                    lastPrompt = used;
                    compactedSince = false;
                    lastCached =
                        u.cached_tokens ??
                        u.prompt_tokens_details?.cached_tokens ??
                        u.cache_read_input_tokens ??
                        0;
                }
                totalTok += tt;
                if (typeof u.cost === "number") totalCost += u.cost;
            }
            const maxCtx = current.contextLength || contextLimitFor(lastModel);
            const pct = maxCtx > 0 ? Math.min(100, Math.round((lastPrompt / maxCtx) * 100)) : 0;

            el.append(compactedSince
                ? kv("Compacted", "usage updates after the next reply")
                : kv(`${pct}% used`, `${fmtK(lastPrompt)} / ${fmtK(maxCtx)}`));

            const bar = document.createElement("div");
            bar.className = "si-bar-wrap";
            const fill = document.createElement("div");
            fill.className = "si-bar-fill" + (pct >= 90 ? " high" : pct >= 70 ? " warn" : "");
            fill.style.width = `${compactedSince ? 0 : pct}%`;
            bar.append(fill);
            el.append(bar);

            if (lastCached > 0 && lastPrompt > 0 && !compactedSince) {
                const hitPct = Math.min(100, Math.round((lastCached / lastPrompt) * 100));
                el.append(kv("Cached reads", `${fmtK(lastCached)} (${hitPct}%)`));
            }
            el.append(kv("Session tokens", totalTok > 0 ? Math.round(totalTok).toLocaleString() : "0"));
            el.append(kv("Session cost", totalCost > 0 ? (totalCost < 0.01 ? `$${totalCost.toFixed(4)}` : `$${totalCost.toFixed(3)}`) : "$0.00"));
            el.append(kv("Messages", String(msgs.length)));

            // Compact now: sends "/compact" in this chat, as if typed.
            const running = msgs.at(-1)?.status === "streaming";
            const row = document.createElement("div");
            row.className = "si-compact";
            const btn = document.createElement("button");
            btn.type = "button";
            btn.className = "si-compact-btn";
            btn.textContent = "Compact now";
            btn.title = "Summarise the conversation so far to free up context (same as typing /compact)";
            btn.disabled = !session || msgs.length < 4 || running;
            const note = document.createElement("span");
            note.className = "si-compact-note";
            note.textContent = !session ? "" : msgs.length < 4 ? "Nothing to compact yet"
                : pct >= 70 && !compactedSince ? "Context is getting full" : "";
            btn.addEventListener("click", async () => {
                btn.disabled = true;
                btn.textContent = "Compacting…";
                try {
                    await api.chat.send("/compact");
                } catch (e) {
                    btn.disabled = false;
                    btn.textContent = "Compact now";
                    note.textContent = String(e?.message ?? e);
                }
            });
            row.append(btn, note);
            el.append(row);
        },
    });

    api.inspector.addSection({
        id: "tools",
        title: "Tools",
        order: 30,
        render(el) {
            const groups = toolGroups;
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
        clearTimeout(toolsTimer);
        style.remove();
    };
}
