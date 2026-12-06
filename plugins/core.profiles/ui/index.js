// Core UI plugin: Profiles topbar quick switcher + Settings → Profiles manager page.

function summarizeProfile(p) {
    const s = p.settings ?? {};
    const bits = [];
    const theme = s["appearance.theme"];
    if (theme) bits.push(String(theme).split(":").pop());
    const ws = s["appearance.workStyle"];
    if (ws) bits.push(ws);
    const model = s["plugin.core.provider.openrouter.model"];
    if (model) bits.push(String(model).split("/").pop());
    const dis = Array.isArray(s["plugins.disabled"]) ? s["plugins.disabled"].length : 0;
    if (dis > 0) bits.push(`${dis} disabled`);
    return bits;
}

export function activate(api) {
    const style = document.createElement("style");
    style.textContent = `
.prof-top-select {
    --wails-draggable: no-drag;
    appearance: none;
    -webkit-appearance: none;
    padding: 3px 22px 3px 9px;
    border: 1px solid var(--border);
    border-radius: 7px;
    background: var(--surface) url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='12' height='12' viewBox='0 0 24 24' fill='none' stroke='%23888' stroke-width='2'%3E%3Cpath d='M6 9l6 6 6-6'/%3E%3C/svg%3E") no-repeat right 6px center;
    color: var(--muted);
    font-size: 12px;
    cursor: pointer;
    outline: none;
    max-width: 150px;
    transition: border-color 0.15s, color 0.15s;
}
.prof-top-select:hover, .prof-top-select:focus {
    border-color: rgba(var(--accent-rgb), 0.45);
    color: var(--text);
}
.prof-top-select option { background: var(--surface); color: var(--text); }

.prof-create {
    display: flex; flex-direction: column; gap: 10px;
}
.prof-create-row {
    display: flex; gap: 8px; flex-wrap: wrap;
}
.prof-input {
    flex: 1; min-width: 160px;
    padding: 7px 10px; border: 1px solid var(--border); border-radius: 8px;
    background: var(--bg); color: var(--text); font-size: 13px; outline: none;
}
.prof-input:focus { border-color: rgba(var(--accent-rgb), 0.5); }

.prof-btn {
    padding: 6px 12px; border: 1px solid var(--border); border-radius: 8px;
    background: var(--surface-hover); color: var(--text); font-size: 12.5px; cursor: pointer;
    transition: opacity 0.12s, background 0.12s;
}
.prof-btn:hover { background: var(--surface-active); }
.prof-btn.primary { background: var(--accent); color: var(--on-accent); border-color: transparent; font-weight: 500; }
.prof-btn.primary:hover { opacity: 0.9; }
.prof-btn.danger { color: #e5736b; }
.prof-btn.danger:hover { background: rgba(229, 115, 107, 0.16); }

.prof-list { display: flex; flex-direction: column; gap: 10px; }
.prof-card {
    display: flex; align-items: flex-start; justify-content: space-between; gap: 14px;
    padding: 12px 14px; border: 1px solid var(--border); border-radius: 10px;
    background: var(--bg);
}
.prof-card.active { border-color: rgba(var(--accent-rgb), 0.5); }
.prof-info { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 4px; }
.prof-name-row { display: flex; align-items: center; gap: 8px; }
.prof-name { font-size: 14px; font-weight: 600; color: var(--text); }
.prof-badge {
    padding: 1px 7px; border-radius: 999px;
    background: rgba(var(--accent-rgb), 0.18); color: var(--accent);
    font-size: 11px; font-weight: 500;
}
.prof-desc { font-size: 12.5px; color: var(--muted); }
.prof-pills { display: flex; flex-wrap: wrap; gap: 5px; margin-top: 2px; }
.prof-pill {
    padding: 2px 7px; border-radius: 6px;
    background: var(--surface); border: 1px solid var(--border);
    font-size: 11px; color: var(--muted);
}
.prof-meta { font-size: 11px; color: var(--faint); }
.prof-actions { display: flex; align-items: center; gap: 6px; flex: 0 0 auto; }
`;
    document.head.append(style);

    let state = {activeId: "", profiles: []};
    let pageContainer = null;

    // 1. Topbar quick switcher
    const topSelect = document.createElement("select");
    topSelect.className = "prof-top-select";
    topSelect.title = "Switch profile";
    topSelect.setAttribute("aria-label", "Switch profile");

    function syncTopbar() {
        topSelect.replaceChildren();
        const header = document.createElement("option");
        header.value = "";
        header.textContent = state.profiles.length ? "Profiles" : "No profiles";
        header.selected = !state.activeId;
        topSelect.append(header);

        for (const p of state.profiles) {
            const opt = document.createElement("option");
            opt.value = p.id;
            opt.textContent = p.name;
            if (p.id === state.activeId) opt.selected = true;
            topSelect.append(opt);
        }
        const saveOpt = document.createElement("option");
        saveOpt.value = "__save__";
        saveOpt.textContent = "+ Save current…";
        topSelect.append(saveOpt);
    }

    topSelect.addEventListener("change", async () => {
        const val = topSelect.value;
        if (val === "__save__") {
            const name = window.prompt("Save current configuration as profile:");
            if (name && name.trim()) {
                await api.call("profiles.save", {name: name.trim(), description: ""});
                await refresh();
            } else {
                syncTopbar();
            }
            return;
        }
        if (val) {
            await api.call("profiles.apply", {id: val});
            await refresh();
        }
    });

    api.topbar.add(topSelect, {side: "right", order: -20});

    // 2. Settings → Profiles page
    function renderPage(container) {
        pageContainer = container;
        container.replaceChildren();

        // Save current card
        const createGroup = document.createElement("div");
        createGroup.className = "settings-group";
        const createTitle = document.createElement("div");
        createTitle.className = "section-title";
        createTitle.textContent = "Save current configuration";

        const createCard = document.createElement("div");
        createCard.className = "settings-card prof-create";

        const form = document.createElement("form");
        form.className = "prof-create";

        const row = document.createElement("div");
        row.className = "prof-create-row";

        const nameIn = document.createElement("input");
        nameIn.type = "text";
        nameIn.className = "prof-input";
        nameIn.placeholder = "Profile name (e.g. Coding Haiku, Deep Research)";
        nameIn.required = true;

        const descIn = document.createElement("input");
        descIn.type = "text";
        descIn.className = "prof-input";
        descIn.placeholder = "Short description (optional)";

        const saveBtn = document.createElement("button");
        saveBtn.type = "submit";
        saveBtn.className = "prof-btn primary";
        saveBtn.textContent = "Save Profile";

        row.append(nameIn, descIn, saveBtn);
        form.append(row);

        const note = document.createElement("div");
        note.className = "prof-meta";
        note.textContent = "Snapshots enabled/disabled plugins, plugin settings, theme, work style, and Inspector layout. API keys in the secrets store are never included.";
        form.append(note);

        form.addEventListener("submit", async (e) => {
            e.preventDefault();
            const name = nameIn.value.trim();
            if (!name) return;
            await api.call("profiles.save", {name, description: descIn.value.trim()});
            nameIn.value = "";
            descIn.value = "";
            await refresh();
        });

        createCard.append(form);
        createGroup.append(createTitle, createCard);
        container.append(createGroup);

        // Saved profiles card
        const listGroup = document.createElement("div");
        listGroup.className = "settings-group";
        const listTitle = document.createElement("div");
        listTitle.className = "section-title";
        listTitle.textContent = `Saved profiles (${state.profiles.length})`;

        const listCard = document.createElement("div");
        listCard.className = "settings-card prof-list";

        if (state.profiles.length === 0) {
            const empty = document.createElement("div");
            empty.className = "prof-meta";
            empty.textContent = "No profiles saved yet. Save your current setup above to switch configurations in one click.";
            listCard.append(empty);
        } else {
            for (const p of state.profiles) {
                const isActive = p.id === state.activeId;
                const card = document.createElement("div");
                card.className = "prof-card" + (isActive ? " active" : "");

                const info = document.createElement("div");
                info.className = "prof-info";

                const nameRow = document.createElement("div");
                nameRow.className = "prof-name-row";
                const nm = document.createElement("span");
                nm.className = "prof-name";
                nm.textContent = p.name;
                nameRow.append(nm);
                if (isActive) {
                    const b = document.createElement("span");
                    b.className = "prof-badge";
                    b.textContent = "Active";
                    nameRow.append(b);
                }
                info.append(nameRow);

                if (p.description) {
                    const d = document.createElement("div");
                    d.className = "prof-desc";
                    d.textContent = p.description;
                    info.append(d);
                }

                const pills = summarizeProfile(p);
                if (pills.length) {
                    const pr = document.createElement("div");
                    pr.className = "prof-pills";
                    for (const text of pills) {
                        const pl = document.createElement("span");
                        pl.className = "prof-pill";
                        pl.textContent = text;
                        pr.append(pl);
                    }
                    info.append(pr);
                }

                if (p.updated) {
                    const meta = document.createElement("div");
                    meta.className = "prof-meta";
                    meta.textContent = `Updated ${p.updated}`;
                    info.append(meta);
                }

                const acts = document.createElement("div");
                acts.className = "prof-actions";

                const applyBtn = document.createElement("button");
                applyBtn.type = "button";
                applyBtn.className = "prof-btn primary";
                applyBtn.textContent = "Apply";
                applyBtn.onclick = async () => {
                    await api.call("profiles.apply", {id: p.id});
                    await refresh();
                };

                const updBtn = document.createElement("button");
                updBtn.type = "button";
                updBtn.className = "prof-btn";
                updBtn.textContent = "Update";
                updBtn.title = "Overwrite this profile with your current settings";
                updBtn.onclick = async () => {
                    await api.call("profiles.save", {id: p.id, name: p.name, description: p.description || ""});
                    await refresh();
                };

                const delBtn = document.createElement("button");
                delBtn.type = "button";
                delBtn.className = "prof-btn danger";
                delBtn.textContent = "Delete";
                delBtn.onclick = async () => {
                    await api.call("profiles.delete", {id: p.id});
                    await refresh();
                };

                acts.append(applyBtn, updBtn, delBtn);
                card.append(info, acts);
                listCard.append(card);
            }
        }

        listGroup.append(listTitle, listCard);
        container.append(listGroup);
    }

    api.settings.addPage({
        id: "profiles",
        label: "Profiles",
        subtitle: "Save and switch between complete plugin and appearance configurations.",
        group: "General",
        render: renderPage,
    });

    async function refresh() {
        try {
            const res = await api.call("profiles.list", {});
            state = {
                activeId: res?.activeId ?? "",
                profiles: res?.profiles ?? [],
            };
        } catch (e) {
            console.error("[core.profiles] list failed", e);
        }
        syncTopbar();
        if (pageContainer && pageContainer.isConnected) {
            renderPage(pageContainer);
        }
    }

    refresh();

    return () => {
        style.remove();
    };
}
