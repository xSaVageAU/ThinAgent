// Core UI plugin: Memory section in the right-side Inspector + view/edit/add/delete modal.

export function activate(api) {
    const style = document.createElement("style");
    style.textContent = `
.mem-top {
    display: flex; align-items: center; justify-content: space-between; gap: 6px;
}
.mem-instr {
    display: inline-flex; align-items: center; gap: 5px;
    padding: 2px 7px; border-radius: 6px;
    background: rgba(76, 195, 138, 0.12); color: #4cc38a;
    font: 11px ui-monospace, Consolas, monospace;
}
.mem-btn {
    border: 1px solid var(--border); background: var(--surface); color: var(--muted);
    border-radius: 6px; padding: 2px 8px; font-size: 11px; cursor: pointer;
    transition: background 0.12s, color 0.12s;
}
.mem-btn:hover { background: var(--surface-hover); color: var(--text); }
.mem-btn.primary { background: var(--accent); color: var(--on-accent); border-color: transparent; }
.mem-btn.primary:hover { opacity: 0.9; }
.mem-btn.danger { color: #e5736b; }
.mem-btn.danger:hover { background: rgba(229, 115, 107, 0.15); }
.mem-group-lbl {
    font-size: 10.5px; text-transform: uppercase; letter-spacing: 0.04em;
    color: var(--faint); margin-top: 4px;
}
.mem-list { display: flex; flex-direction: column; gap: 2px; }
.mem-item {
    display: flex; flex-direction: column; gap: 1px; width: 100%;
    padding: 5px 7px; border: 0; border-radius: 7px;
    background: transparent; color: var(--text); text-align: left; cursor: pointer;
    transition: background 0.12s;
}
.mem-item:hover { background: var(--surface-hover); }
.mem-item-title {
    font-size: 12px; font-weight: 500;
    white-space: nowrap; overflow: hidden; text-overflow: ellipsis;
}
.mem-item-sum {
    font-size: 11px; color: var(--faint);
    white-space: nowrap; overflow: hidden; text-overflow: ellipsis;
}
dialog.mem-modal {
    width: min(560px, 90vw);
    padding: 0;
    border: 1px solid var(--border);
    border-radius: 14px;
    background: var(--bg);
    color: var(--text);
    box-shadow: 0 24px 64px rgba(0, 0, 0, 0.55);
    overflow: hidden;
}
dialog.mem-modal::backdrop {
    background: rgba(0, 0, 0, 0.55);
    backdrop-filter: blur(2px);
}
.mem-modal-head {
    display: flex; align-items: center; justify-content: space-between;
    padding: 12px 16px; border-bottom: 1px solid var(--border);
    background: var(--sidebar-bg);
    font-size: 13.5px; font-weight: 600;
}
.mem-form {
    padding: 14px 16px; display: flex; flex-direction: column; gap: 10px;
}
.mem-field { display: flex; flex-direction: column; gap: 4px; }
.mem-field label { font-size: 11.5px; color: var(--muted); }
.mem-field input, .mem-field select, .mem-field textarea {
    padding: 7px 10px; border: 1px solid var(--border); border-radius: 8px;
    background: var(--surface); color: var(--text); font-size: 13px; outline: none;
}
.mem-field textarea {
    min-height: 140px; resize: vertical;
    font: 12.5px/1.5 ui-monospace, Consolas, monospace;
}
.mem-field input:focus, .mem-field select:focus, .mem-field textarea:focus {
    border-color: rgba(var(--accent-rgb), 0.5);
}
.mem-actions {
    display: flex; align-items: center; justify-content: space-between; gap: 8px;
    padding-top: 4px;
}
.mem-actions-right { display: flex; gap: 8px; margin-left: auto; }
`;
    document.head.append(style);

    const dialog = document.createElement("dialog");
    dialog.className = "mem-modal";
    dialog.addEventListener("click", (e) => {
        if (e.target === dialog) dialog.close();
    });
    document.body.append(dialog);

    /** @type {Map<string, any>} */
    const cache = new Map();
    let seq = 0;

    function openEditor({projectId, existing, onDone}) {
        dialog.replaceChildren();
        const isEdit = Boolean(existing);

        const head = document.createElement("div");
        head.className = "mem-modal-head";
        const titleEl = document.createElement("span");
        titleEl.textContent = isEdit ? `Edit memory (${existing.scope}/${existing.id})` : "New memory";
        const closeBtn = document.createElement("button");
        closeBtn.type = "button";
        closeBtn.className = "mem-btn";
        closeBtn.textContent = "×";
        closeBtn.onclick = () => dialog.close();
        head.append(titleEl, closeBtn);

        const form = document.createElement("form");
        form.className = "mem-form";

        // Scope selector (locked on edit)
        const scopeWrap = document.createElement("div");
        scopeWrap.className = "mem-field";
        const scopeLbl = document.createElement("label");
        scopeLbl.textContent = "Scope";
        const scopeSel = document.createElement("select");
        if (projectId) {
            const optP = document.createElement("option");
            optP.value = "project";
            optP.textContent = "Project (this workspace only)";
            scopeSel.append(optP);
        }
        const optG = document.createElement("option");
        optG.value = "global";
        optG.textContent = "Global (all projects)";
        scopeSel.append(optG);
        scopeSel.value = existing?.scope || (projectId ? "project" : "global");
        scopeSel.disabled = isEdit;
        scopeWrap.append(scopeLbl, scopeSel);

        const titleWrap = document.createElement("div");
        titleWrap.className = "mem-field";
        const tLbl = document.createElement("label");
        tLbl.textContent = "Title";
        const tIn = document.createElement("input");
        tIn.type = "text";
        tIn.required = true;
        tIn.placeholder = "e.g. Windows Defender build gotcha";
        tIn.value = existing?.title ?? "";
        titleWrap.append(tLbl, tIn);

        const sumWrap = document.createElement("div");
        sumWrap.className = "mem-field";
        const sLbl = document.createElement("label");
        sLbl.textContent = "1-line summary (shown in the prompt index)";
        const sIn = document.createElement("input");
        sIn.type = "text";
        sIn.placeholder = "Concise reminder shown to the agent every turn";
        sIn.value = existing?.summary ?? "";
        sumWrap.append(sLbl, sIn);

        const bodyWrap = document.createElement("div");
        bodyWrap.className = "mem-field";
        const bLbl = document.createElement("label");
        bLbl.textContent = "Details (Markdown)";
        const bIn = document.createElement("textarea");
        bIn.placeholder = "Full details loaded on demand via memory_read...";
        bIn.value = existing?.content ?? "";
        bodyWrap.append(bLbl, bIn);

        const actions = document.createElement("div");
        actions.className = "mem-actions";
        if (isEdit) {
            const delBtn = document.createElement("button");
            delBtn.type = "button";
            delBtn.className = "mem-btn danger";
            delBtn.textContent = "Delete";
            delBtn.onclick = async () => {
                await api.call("memory.delete", {scope: existing.scope, projectId, id: existing.id});
                dialog.close();
                onDone();
            };
            actions.append(delBtn);
        }
        const right = document.createElement("div");
        right.className = "mem-actions-right";
        const cancelBtn = document.createElement("button");
        cancelBtn.type = "button";
        cancelBtn.className = "mem-btn";
        cancelBtn.textContent = "Cancel";
        cancelBtn.onclick = () => dialog.close();
        const saveBtn = document.createElement("button");
        saveBtn.type = "submit";
        saveBtn.className = "mem-btn primary";
        saveBtn.textContent = "Save";
        right.append(cancelBtn, saveBtn);
        actions.append(right);

        form.append(scopeWrap, titleWrap, sumWrap, bodyWrap, actions);
        form.addEventListener("submit", async (e) => {
            e.preventDefault();
            const title = tIn.value.trim();
            if (!title) return;
            await api.call("memory.save", {
                scope: scopeSel.value,
                projectId,
                id: existing?.id ?? "",
                title,
                summary: sIn.value.trim() || title,
                content: bIn.value.trim(),
            });
            dialog.close();
            onDone();
        });

        dialog.append(head, form);
        dialog.showModal();
        tIn.focus();
    }

    function paint(el, projectId, data, refresh) {
        el.replaceChildren();
        const top = document.createElement("div");
        top.className = "mem-top";

        if (data?.instructionsFile) {
            const badge = document.createElement("span");
            badge.className = "mem-instr";
            badge.textContent = data.instructionsFile;
            badge.title = `${data.instructionsFile} is auto-loaded into the system prompt for this project`;
            top.append(badge);
        } else {
            const sp = document.createElement("span");
            sp.className = "inspector-empty";
            sp.textContent = data ? "No AGENTS.md" : "Loading…";
            top.append(sp);
        }

        const addBtn = document.createElement("button");
        addBtn.type = "button";
        addBtn.className = "mem-btn";
        addBtn.textContent = "+ Add";
        addBtn.onclick = () => openEditor({projectId, existing: null, onDone: refresh});
        top.append(addBtn);
        el.append(top);

        if (!data) return;

        const proj = data.project ?? [];
        const glob = data.global ?? [];
        if (proj.length === 0 && glob.length === 0) {
            const empty = document.createElement("div");
            empty.className = "inspector-empty";
            empty.textContent = "No memories yet. Tell the agent to remember something or click + Add.";
            el.append(empty);
            return;
        }

        const renderGroup = (label, items) => {
            if (items.length === 0) return;
            const gl = document.createElement("div");
            gl.className = "mem-group-lbl";
            gl.textContent = `${label} (${items.length})`;
            el.append(gl);

            const list = document.createElement("div");
            list.className = "mem-list";
            for (const m of items) {
                const btn = document.createElement("button");
                btn.type = "button";
                btn.className = "mem-item";
                btn.title = m.summary || m.title;
                btn.onclick = async () => {
                    const full = await api.call("memory.get", {scope: m.scope, projectId, id: m.id});
                    openEditor({projectId, existing: full, onDone: refresh});
                };
                const t = document.createElement("div");
                t.className = "mem-item-title";
                t.textContent = m.title;
                const s = document.createElement("div");
                s.className = "mem-item-sum";
                s.textContent = m.summary || "";
                btn.append(t, s);
                list.append(btn);
            }
            el.append(list);
        };

        renderGroup("Project", proj);
        renderGroup("Global", glob);
    }

    api.inspector.addSection({
        id: "memory",
        title: "Memory",
        order: 25,
        render(el, ctx) {
            const projectId = ctx.project?.id || "";
            const projectRoot = ctx.project?.rootPath || "";
            const cacheKey = `${projectId}|${projectRoot}`;

            const refresh = () => {
                const mySeq = ++seq;
                api.call("memory.list", {projectId, projectRoot})
                    .then((res) => {
                        cache.set(cacheKey, res);
                        if (mySeq === seq && el.isConnected) {
                            paint(el, projectId, res, refresh);
                        }
                    })
                    .catch((e) => {
                        if (mySeq === seq && el.isConnected) {
                            el.textContent = "Memory error: " + String(e?.message ?? e);
                        }
                    });
            };

            paint(el, projectId, cache.get(cacheKey), refresh);
            refresh();
        },
    });

    return () => {
        style.remove();
        dialog.remove();
    };
}
