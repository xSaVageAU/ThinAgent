// OpenRouter UI module: a compact model button in the composer bar that opens a
// searchable modal listing the catalogue served by the plugin backend.

const SORTS = [
    {id: "most-popular", label: "Most Popular"},
    {id: "newest", label: "Newest"},
    {id: "oldest", label: "Oldest"},
    {id: "top-weekly", label: "Top Weekly"},
];
const DEFAULT_SORT = SORTS[0].id;

// Model-type filters. The backend tags every model with a subset of these ids;
// keep the list in sync with modelCategoryOrder in main.go. Types the current
// API does not expose yet stay visible with a zero count.
const CATEGORIES = [
    {id: "all", label: "All"},
    {id: "text", label: "Text"},
    {id: "image", label: "Image"},
    {id: "video", label: "Video"},
    {id: "speech", label: "Speech"},
    {id: "decisions", label: "Decisions"},
    {id: "embeddings", label: "Embeddings"},
    {id: "rerank", label: "Rerank"},
    {id: "transcription", label: "Transcription"},
    {id: "audio", label: "Audio"},
];
const DEFAULT_CATEGORY = CATEGORIES[0].id;

export function activate(api) {
    const style = document.createElement("style");
    style.textContent = `
.or-model-wrap {
    display: inline-flex;
    align-items: center;
    min-width: 0;
}
.or-model-btn {
    display: inline-flex;
    align-items: center;
    gap: 7px;
    max-width: 200px;
    padding: 3px 10px;
    border: 1px solid var(--border);
    border-radius: 7px;
    background: var(--surface);
    color: var(--muted);
    font: inherit;
    font-size: 12px;
    cursor: pointer;
    outline: none;
    transition: border-color 0.15s, color 0.15s;
}
.or-model-btn:hover, .or-model-btn:focus-visible {
    border-color: rgba(var(--accent-rgb), 0.45);
    color: var(--text);
}
.or-model-btn::after {
    content: "";
    flex: 0 0 auto;
    width: 6px;
    height: 6px;
    border-right: 1.5px solid currentColor;
    border-bottom: 1.5px solid currentColor;
    transform: rotate(45deg) translateY(-1px);
}
.or-model-label {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
}
dialog.modal.or-models-modal {
    width: min(760px, calc(100vw - 32px));
    height: min(640px, calc(100vh - 64px));
    padding: 0;
    overflow: hidden;
}
dialog.or-models-modal[open] { display: flex; flex-direction: column; }
.or-models-head {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 12px 14px;
    border-bottom: 1px solid var(--border);
}
.or-models-heading { display: flex; flex-direction: column; gap: 1px; margin-right: 4px; }
.or-models-title { font-size: 14px; font-weight: 600; color: var(--text); }
.or-models-count { font-size: 11px; color: var(--muted); white-space: nowrap; }
.or-models-search {
    flex: 1;
    min-width: 0;
    padding: 7px 10px;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--surface);
    color: var(--text);
    font-size: 13px;
    outline: none;
}
.or-models-search:focus { border-color: rgba(var(--accent-rgb), 0.5); }
.or-models-sort {
    flex: 0 0 auto;
    width: 128px;
    padding: 7px 8px;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--surface);
    color: var(--muted);
    font: inherit;
    font-size: 12.5px;
    cursor: pointer;
    outline: none;
}
.or-models-sort:focus { border-color: rgba(var(--accent-rgb), 0.5); }
.or-models-sort option { background: var(--surface); color: var(--text); }
.or-models-icon {
    flex: 0 0 auto;
    padding: 6px 10px;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--surface);
    color: var(--muted);
    font: inherit;
    font-size: 12px;
    cursor: pointer;
}
.or-models-icon:hover { background: var(--surface-hover); color: var(--text); }
.or-models-tabs {
    display: flex;
    align-items: stretch;
    gap: 2px;
    padding: 0 10px;
    border-bottom: 1px solid var(--border);
    overflow-x: auto;
    scrollbar-width: none;
}
.or-models-tabs::-webkit-scrollbar { display: none; }
.or-models-tab {
    flex: 0 0 auto;
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 8px 8px 7px;
    border: 0;
    border-bottom: 2px solid transparent;
    background: transparent;
    color: var(--muted);
    font: inherit;
    font-size: 12px;
    white-space: nowrap;
    cursor: pointer;
}
.or-models-tab:hover { color: var(--text); }
.or-models-tab.active { color: var(--accent); border-bottom-color: var(--accent); }
.or-models-tab-count { color: var(--muted); font-size: 11px; font-variant-numeric: tabular-nums; }
.or-models-tab.active .or-models-tab-count { color: inherit; }
.or-models-tab[data-empty="1"] { opacity: 0.55; }
.or-models-status {
    padding: 8px 16px;
    font-size: 12px;
    color: #e5736b;
}
.or-models-status[hidden] { display: none; }
.or-models-list {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    padding: 6px;
}
.or-model-row {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    grid-template-areas: "name meta" "id meta";
    gap: 1px 12px;
    width: 100%;
    padding: 8px 10px;
    border: 1px solid transparent;
    border-radius: 8px;
    background: transparent;
    color: var(--text);
    text-align: left;
    font: inherit;
    cursor: pointer;
}
.or-model-row:hover, .or-model-row.active { background: var(--surface-hover); }
.or-model-row.current {
    border-color: rgba(var(--accent-rgb), 0.55);
    background: rgba(var(--accent-rgb), 0.08);
}
.or-model-row-name {
    grid-area: name;
    font-size: 13px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
}
.or-model-row-id {
    grid-area: id;
    font-size: 11px;
    color: var(--muted);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
}
.or-model-row-meta {
    grid-area: meta;
    align-self: center;
    max-width: 280px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: 11px;
    color: var(--muted);
}
.or-models-empty {
    padding: 32px 12px;
    text-align: center;
    font-size: 12.5px;
    color: var(--muted);
}
.or-models-foot {
    display: flex;
    gap: 8px;
    padding: 10px 14px;
    border-top: 1px solid var(--border);
}
.or-models-custom {
    flex: 1;
    min-width: 0;
    padding: 7px 10px;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--surface);
    color: var(--text);
    font-size: 12.5px;
    outline: none;
}
.or-models-custom:focus { border-color: rgba(var(--accent-rgb), 0.5); }
.or-models-use {
    padding: 7px 14px;
    border: 0;
    border-radius: 8px;
    background: var(--surface-active);
    color: var(--text);
    font: inherit;
    font-size: 12.5px;
    cursor: pointer;
}
.or-models-use:hover { background: rgba(var(--accent-rgb), 0.25); }
`;
    document.head.append(style);

    /** @type {{id: string, name: string, contextLength: number, promptPrice?: string, completionPrice?: string}[]} */
    let models = [];
    /** @type {"idle"|"loading"|"ready"|"error"} */
    let state = "idle";
    let loadError = "";
    let loadSeq = 0;
    let reloadTimer = 0;
    let sort = DEFAULT_SORT;
    let loadedSort = "";
    let category = DEFAULT_CATEGORY;

    const wrap = document.createElement("div");
    wrap.className = "or-model-wrap";

    const btn = document.createElement("button");
    btn.type = "button";
    btn.className = "or-model-btn";
    btn.title = "Choose OpenRouter model";
    btn.setAttribute("aria-haspopup", "dialog");
    const label = document.createElement("span");
    label.className = "or-model-label";
    btn.append(label);

    let dialog = null;
    let listEl = null;
    let searchEl = null;
    let statusEl = null;
    let countEl = null;
    let customEl = null;
    let sortEl = null;
    let tabsEl = null;

    const currentModel = () => (api.settings.get("model") || "deepseek/deepseek-chat").trim();

    // "Provider: Model" reads poorly in the compact composer button, so drop the prefix there.
    function shortName(name) {
        const idx = name.indexOf(": ");
        return idx >= 0 ? name.slice(idx + 2) : name;
    }

    function syncLabel() {
        const id = currentModel();
        const name = models.find((m) => m.id === id)?.name || id.split("/").pop() || id;
        label.textContent = shortName(name);
        btn.title = `OpenRouter model: ${id}`;
    }

    function formatContext(n) {
        if (!Number.isFinite(n) || n <= 0) return "";
        return new Intl.NumberFormat(undefined, {notation: "compact", maximumFractionDigits: 1}).format(n);
    }

    function formatPrice(raw) {
        if (raw === undefined || raw === null || String(raw).trim() === "") return "";
        const n = Number(raw);
        if (!Number.isFinite(n)) return "";
        if (n === 0) return "free";
        if (n < 0) return "variable";
        const perM = n * 1e6;
        return "$" + perM.toFixed(perM >= 1 ? 2 : 3).replace(/\.?0+$/, "");
    }

    function metaText(m) {
        const parts = [];
        const ctx = formatContext(m.contextLength);
        if (ctx) parts.push(`${ctx} context`);
        const pin = formatPrice(m.promptPrice);
        const pout = formatPrice(m.completionPrice);
        if (pin && pout) {
            parts.push(
                pin === pout && (pin === "free" || pin === "variable")
                    ? (pin === "free" ? "free" : "variable pricing")
                    : `${pin} in · ${pout} out per Mtok`,
            );
        }
        return parts.join(" · ");
    }

    function renderStatus() {
        if (!statusEl) return;
        statusEl.textContent = state === "error" ? `Could not load models: ${loadError}` : "";
        statusEl.hidden = state !== "error";
    }

    function setActive(row) {
        if (!listEl) return;
        for (const el of listEl.querySelectorAll(".or-model-row.active")) el.classList.remove("active");
        if (row) row.classList.add("active");
    }

    function moveActive(delta) {
        if (!listEl) return;
        const rows = [...listEl.querySelectorAll(".or-model-row")];
        if (!rows.length) return;
        let idx = rows.findIndex((r) => r.classList.contains("active"));
        idx = idx < 0 ? (delta > 0 ? 0 : rows.length - 1) : Math.max(0, Math.min(rows.length - 1, idx + delta));
        setActive(rows[idx]);
        rows[idx].scrollIntoView({block: "nearest"});
    }

    // Backend sends the classification; older backends only send modalities.
    function categoryIds(m) {
        if (Array.isArray(m.categories)) return m.categories;
        const out = new Set(m.outputModalities || []);
        const cats = [];
        if (out.has("text")) cats.push("text");
        if (out.has("image")) cats.push("image");
        if (out.has("video")) cats.push("video");
        if (out.has("audio")) cats.push("audio");
        return cats;
    }

    function renderTabs() {
        if (!tabsEl) return;
        const counts = {all: models.length};
        for (const c of CATEGORIES) counts[c.id] = counts[c.id] || 0;
        for (const m of models) {
            for (const id of categoryIds(m)) {
                if (id in counts) counts[id] += 1;
            }
        }

        tabsEl.replaceChildren();
        for (const c of CATEGORIES) {
            const tab = document.createElement("button");
            tab.type = "button";
            tab.className = "or-models-tab";
            tab.dataset.category = c.id;
            tab.setAttribute("role", "tab");
            tab.setAttribute("aria-selected", String(c.id === category));
            if (c.id === category) tab.classList.add("active");
            if (!counts[c.id]) tab.dataset.empty = "1";

            const name = document.createElement("span");
            name.textContent = c.label;
            const count = document.createElement("span");
            count.className = "or-models-tab-count";
            count.textContent = String(counts[c.id] || 0);
            tab.append(name, count);

            tab.addEventListener("click", () => {
                if (category === c.id) return;
                category = c.id;
                api.storage.set("category", category).catch(() => {});
                renderTabs();
                renderList();
            });
            tabsEl.append(tab);
        }
    }

    function renderList() {
        if (!listEl) return;
        const q = (searchEl.value || "").trim().toLowerCase();
        const current = currentModel();
        const base = category === "all" ? models : models.filter((m) => categoryIds(m).includes(category));
        const filtered = q
            ? base.filter((m) => m.id.toLowerCase().includes(q) || (m.name || "").toLowerCase().includes(q))
            : base;

        listEl.replaceChildren();
        countEl.textContent = models.length ? `${filtered.length} of ${base.length} models` : "";

        if (!filtered.length) {
            const empty = document.createElement("div");
            empty.className = "or-models-empty";
            const catLabel = CATEGORIES.find((c) => c.id === category)?.label || "";
            empty.textContent =
                state === "loading" ? "Loading models from OpenRouter…"
                : state === "error" ? "Model list unavailable. Enter a slug below."
                : q ? "No models match your search."
                : category !== "all" ? `No ${catLabel} models in this catalogue.`
                : "No models loaded yet.";
            listEl.append(empty);
            return;
        }

        const frag = document.createDocumentFragment();
        for (const m of filtered) {
            const row = document.createElement("button");
            row.type = "button";
            row.className = "or-model-row";
            row.dataset.model = m.id;
            if (m.id === current) row.classList.add("current");
            row.title = m.id;

            const name = document.createElement("span");
            name.className = "or-model-row-name";
            name.textContent = m.name || m.id;

            const id = document.createElement("span");
            id.className = "or-model-row-id";
            id.textContent = m.id;

            const meta = document.createElement("span");
            meta.className = "or-model-row-meta";
            meta.textContent = metaText(m);

            row.append(name, id, meta);
            frag.append(row);
        }
        listEl.append(frag);
        setActive(listEl.querySelector(".or-model-row.current") || listEl.querySelector(".or-model-row"));
    }

    function selectModel(id) {
        const next = String(id || "").trim();
        if (!next) return;
        api.settings.set("model", next);
        syncLabel();
        renderList();
        dialog?.close();
    }

    // reload bypasses the "already loaded" shortcut without forcing a network fetch:
    // the backend has just refreshed its cache and emits models.updated.
    async function loadModels({force = false, reload = false} = {}) {
        if (!force && !reload && state === "ready" && loadedSort === sort) return;
        const seq = ++loadSeq;
        const requestedSort = sort;
        if (loadedSort !== requestedSort) models = []; // don't show a previous ordering under a new sort label
        state = "loading";
        loadError = "";
        renderStatus();
        renderTabs();
        renderList();
        try {
            const res = await api.call("models.list", {refresh: force, sort: requestedSort});
            const list = Array.isArray(res) ? res : res?.models;
            if (!Array.isArray(list)) throw new Error("unexpected response from models.list");
            if (seq !== loadSeq) return;
            models = list.filter((m) => m && typeof m.id === "string" && m.id.trim());
            loadedSort = requestedSort;
            state = "ready";
            syncLabel();
        } catch (e) {
            if (seq !== loadSeq) return;
            state = "error";
            loadedSort = "";
            loadError = e?.message || String(e);
        } finally {
            if (seq === loadSeq) {
                renderStatus();
                renderTabs();
                renderList();
            }
        }
    }

    function useCustomSlug() {
        const slug = (customEl.value || "").trim();
        if (!slug) return;
        customEl.value = "";
        selectModel(slug);
    }

    function buildDialog() {
        dialog = document.createElement("dialog");
        dialog.className = "modal or-models-modal";
        const sortOptions = SORTS.map((s) => `<option value="${s.id}">${s.label}</option>`).join("");
        dialog.innerHTML = `
<div class="or-models-head">
    <div class="or-models-heading">
        <div class="or-models-title">Choose model</div>
        <div class="or-models-count"></div>
    </div>
    <input class="or-models-search" type="search" placeholder="Search models by name or slug…" autocomplete="off" spellcheck="false" aria-label="Search OpenRouter models" />
    <select class="or-models-sort" aria-label="Sort models">${sortOptions}</select>
    <button class="or-models-icon" type="button" data-refresh>Refresh</button>
    <button class="or-models-icon" type="button" data-close aria-label="Close">×</button>
</div>
<div class="or-models-tabs" role="tablist" aria-label="Model type"></div>
<div class="or-models-status" hidden></div>
<div class="or-models-list" aria-label="OpenRouter models"></div>
<div class="or-models-foot">
    <input class="or-models-custom" type="text" placeholder="Or enter a model slug (org/model)" autocomplete="off" spellcheck="false" aria-label="Custom model slug" />
    <button class="or-models-use" type="button">Use slug</button>
</div>`;
        searchEl = dialog.querySelector(".or-models-search");
        statusEl = dialog.querySelector(".or-models-status");
        countEl = dialog.querySelector(".or-models-count");
        listEl = dialog.querySelector(".or-models-list");
        customEl = dialog.querySelector(".or-models-custom");
        sortEl = dialog.querySelector(".or-models-sort");
        sortEl.value = sort;
        tabsEl = dialog.querySelector(".or-models-tabs");
        renderTabs();

        sortEl.addEventListener("change", () => {
            sort = sortEl.value;
            api.storage.set("sort", sort).catch(() => {});
            loadModels();
        });
        dialog.querySelector("[data-close]").addEventListener("click", () => dialog.close());
        dialog.querySelector("[data-refresh]").addEventListener("click", () => loadModels({force: true}));
        customEl.addEventListener("keydown", (e) => {
            if (e.key === "Enter") {
                e.preventDefault();
                useCustomSlug();
            }
        });
        dialog.querySelector(".or-models-use").addEventListener("click", useCustomSlug);
        searchEl.addEventListener("input", renderList);
        listEl.addEventListener("click", (e) => {
            const row = e.target.closest(".or-model-row");
            if (row) selectModel(row.dataset.model);
        });
        dialog.addEventListener("click", (e) => {
            if (e.target === dialog) dialog.close();
        });
        dialog.addEventListener("keydown", (e) => {
            if (e.key === "ArrowDown" || e.key === "ArrowUp") {
                if (document.activeElement === customEl) return;
                e.preventDefault();
                moveActive(e.key === "ArrowDown" ? 1 : -1);
            } else if (e.key === "Enter" && document.activeElement === searchEl) {
                e.preventDefault();
                listEl.querySelector(".or-model-row.active")?.click();
            }
        });

        document.body.append(dialog);
    }

    function openDialog() {
        if (!dialog) buildDialog();
        if (dialog.open) return;
        searchEl.value = "";
        renderStatus();
        renderTabs();
        renderList();
        dialog.showModal();
        searchEl.focus();
        loadModels();
    }

    btn.addEventListener("click", openDialog);
    api.settings.onChange(() => {
        syncLabel();
        renderList();
    });

    // The backend refreshes the catalogue in the background and emits this when
    // it lands, so an already-open picker picks up new models without reopening.
    api.events.on("models.updated", (data) => {
        if (!dialog?.open) return;
        if (data?.sort && data.sort !== sort) return;
        clearTimeout(reloadTimer);
        reloadTimer = setTimeout(() => loadModels({reload: true}), 150);
    });

    Promise.all([api.storage.get("sort"), api.storage.get("category")])
        .then(([savedSort, savedCategory]) => {
            let reload = false;
            if (typeof savedSort === "string" && savedSort !== sort && SORTS.some((s) => s.id === savedSort)) {
                sort = savedSort;
                if (sortEl) sortEl.value = sort;
                reload = true;
            }
            if (typeof savedCategory === "string" && CATEGORIES.some((c) => c.id === savedCategory)) {
                category = savedCategory;
            }
            if (dialog?.open) {
                renderTabs();
                if (reload) loadModels();
                else renderList();
            }
        })
        .catch(() => {});

    syncLabel();
    wrap.append(btn);
    api.composer.add(wrap, {order: 0});

    return () => {
        clearTimeout(reloadTimer);
        style.remove();
        dialog?.remove();
    };
}
