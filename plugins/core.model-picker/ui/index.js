// Model picker: a composer-bar button that opens a catalogue of every running
// `llm.provider` (version 2) plugin, using only the public plugin API.
//   models.list {sort, refresh}  -> model rows
//   models.current {}            -> {id}: the provider's model
//   models.select {id}           -> the provider stores its new model
// Choosing a row selects that model and makes the plugin the selected provider
// (api.services.select). Favorites are this plugin's own setting, keyed by
// provider, so the Favorites tab aggregates every plugged-in provider.

const ROLE = "llm.provider";
const FAVORITES = "favorites";

// This plugin's own settings (not declared, so the Hub does not show them).
const KEY_SORT = "sort";
const KEY_CATEGORY = "category";
const KEY_PROVIDER = "provider";
const KEY_FAVORITES = "favorites";

const SORTS = [
    {id: "most-popular", label: "Most Popular"},
    {id: "newest", label: "Newest"},
    {id: "top-weekly", label: "Top Weekly"},
];
const DEFAULT_SORT = SORTS[0].id;

// Model-type filters. Providers tag rows with a subset of these ids; a row
// without `categories` is classified from its output modalities instead.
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
    const getSetting = (k) => api.settings.get(k);
    const setSetting = (k, v) => api.settings.set(k, v);

    /** @type {{id: string, name: string}[]} */
    let providers = [];
    let activeId = "";
    /** @type {Map<string, string>} provider id -> its current model id */
    const currentModels = new Map();
    /** @type {Map<string, () => void>} provider id -> models.updated subscription */
    const updateSubs = new Map();
    let provider = "";
    let sort = DEFAULT_SORT;
    let category = DEFAULT_CATEGORY;
    /** @type {Record<string, string[]>} provider id -> favorite model ids */
    let favorites = {};
    /** @type {Map<string, {sort: string, state: "idle"|"loading"|"ready"|"error", error: string, models: any[], seq: number}>} */
    const catalogues = new Map();
    let loadSeq = 0;

    const wrap = document.createElement("div");
    wrap.className = "mp-wrap";
    wrap.hidden = true;

    const btn = document.createElement("button");
    btn.type = "button";
    btn.className = "mp-btn";
    btn.setAttribute("aria-haspopup", "dialog");
    const label = document.createElement("span");
    label.className = "mp-label";
    btn.append(label);

    let dialog = null;
    let listEl = null;
    let searchEl = null;
    let statusEl = null;
    let countEl = null;
    let customEl = null;
    let sortEl = null;
    let providersEl = null;
    let tabsEl = null;

    // "Provider: Model" reads poorly in the compact composer button, so drop the prefix there.
    function shortName(name) {
        const idx = name.indexOf(": ");
        return idx >= 0 ? name.slice(idx + 2) : name;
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

    // Backends may send a classification; older ones only send modalities.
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

    function providerName(id) {
        return providers.find((p) => p.id === id)?.name || id;
    }

    function catalogue(pid) {
        return catalogues.get(pid) || {sort: "", state: "idle", error: "", models: [], seq: 0};
    }

    function activeProviderId() {
        if (activeId && providers.some((p) => p.id === activeId)) return activeId;
        return providers[0]?.id ?? "";
    }

    function providerModel(pid) {
        return currentModels.get(pid) ?? "";
    }

    async function loadCurrentModel(pid) {
        try {
            const res = await api.services.call({pluginId: pid}, "models.current");
            const id = typeof res?.id === "string" ? res.id.trim() : "";
            currentModels.set(pid, id);
        } catch {
            currentModels.delete(pid);
        }
    }

    // Providers emit "models.updated" when a background catalogue refresh lands.
    function syncUpdateSubs() {
        const ids = new Set(providers.map((p) => p.id));
        for (const [pid, off] of updateSubs) {
            if (!ids.has(pid)) {
                off();
                updateSubs.delete(pid);
            }
        }
        for (const pid of ids) {
            if (updateSubs.has(pid)) continue;
            updateSubs.set(pid, api.events.on("models.updated", (data) => onModelsUpdated(pid, data), {plugin: pid}));
        }
    }

    function onModelsUpdated(pid, data) {
        if (data?.sort && data.sort !== sort) return;
        if (dialog?.open && (provider === FAVORITES || provider === pid)) {
            loadProvider(pid, {reload: true}).then(() => {
                syncLabel();
                renderAll();
            });
        }
    }

    function syncLabel() {
        const pid = activeProviderId();
        if (!pid) {
            label.textContent = "No provider";
            btn.title = "No LLM provider plugin is running";
            return;
        }
        const id = providerModel(pid);
        const name = catalogue(pid).models.find((m) => m.id === id)?.name || id.split("/").pop() || id;
        label.textContent = id ? shortName(name) : "Choose model";
        btn.title = id ? `${providerName(pid)} model: ${id}` : `Choose a ${providerName(pid)} model`;
    }

    function loadFavorites() {
        const raw = getSetting(KEY_FAVORITES);
        const out = {};
        if (raw && typeof raw === "object" && !Array.isArray(raw)) {
            for (const [pid, ids] of Object.entries(raw)) {
                if (Array.isArray(ids)) out[pid] = ids.filter((id) => typeof id === "string" && id.trim());
            }
        }
        favorites = out;
    }

    function isFavorite(pid, id) {
        return Array.isArray(favorites[pid]) && favorites[pid].includes(id);
    }

    function toggleFavorite(pid, id) {
        const list = Array.isArray(favorites[pid]) ? [...favorites[pid]] : [];
        const idx = list.indexOf(id);
        if (idx >= 0) list.splice(idx, 1);
        else list.push(id);
        const next = {...favorites};
        if (list.length) next[pid] = list;
        else delete next[pid];
        favorites = next;
        setSetting(KEY_FAVORITES, favorites);
        renderAll();
    }

    async function refreshProviders() {
        let list = [];
        try {
            list = await api.services.list(ROLE);
        } catch {
            list = [];
        }
        providers = (Array.isArray(list) ? list : []).map((p) => ({id: p.pluginId, name: p.name || p.pluginId}));
        const ids = new Set(providers.map((p) => p.id));
        try {
            activeId = await api.services.active(ROLE);
        } catch {
            activeId = "";
        }
        await Promise.all(providers.map((p) => loadCurrentModel(p.id)));
        syncUpdateSubs();
        if (provider && provider !== FAVORITES && !ids.has(provider)) provider = "";
        if (!provider) {
            const saved = getSetting(KEY_PROVIDER);
            if (saved === FAVORITES || ids.has(saved)) {
                provider = saved;
            } else {
                provider = ids.has(activeId) ? activeId : (providers[0]?.id ?? "");
            }
        }
        wrap.hidden = providers.length === 0;
        syncLabel();
    }

    function markLoading(pid) {
        const c = catalogue(pid);
        // A new ordering must not render the previous one under the new label.
        if (c.sort !== sort) catalogues.set(pid, {sort, state: "loading", error: "", models: [], seq: c.seq});
        else catalogues.set(pid, {...c, state: "loading", error: ""});
    }

    async function loadProvider(pid, {force = false, reload = false} = {}) {
        const c = catalogue(pid);
        if (!force && !reload && c.state === "ready" && c.sort === sort) return c.models;
        const seq = ++loadSeq;
        markLoading(pid);
        catalogues.set(pid, {...catalogue(pid), seq});
        try {
            const res = await api.services.call({pluginId: pid}, "models.list", {sort, refresh: force});
            const list = Array.isArray(res) ? res : res?.models;
            if (!Array.isArray(list)) throw new Error("unexpected response from models.list");
            const cur = catalogue(pid);
            if (cur.seq !== seq) return cur.models;
            const models = list.filter((m) => m && typeof m.id === "string" && m.id.trim());
            catalogues.set(pid, {sort, state: "ready", error: "", models, seq});
            return models;
        } catch (e) {
            const cur = catalogue(pid);
            if (cur.seq !== seq) return cur.models;
            catalogues.set(pid, {sort, state: "error", error: e?.message || String(e), models: [], seq});
            return [];
        }
    }

    function viewModels() {
        if (provider === FAVORITES) {
            const out = [];
            for (const p of providers) {
                const c = catalogue(p.id);
                const byId = new Map(c.models.map((m) => [m.id, m]));
                for (const id of favorites[p.id] ?? []) {
                    const m = byId.get(id) || {id, name: id};
                    out.push({...m, providerId: p.id, providerName: p.name});
                }
            }
            return out;
        }
        const p = providers.find((x) => x.id === provider);
        if (!p) return [];
        return catalogue(p.id).models.map((m) => ({...m, providerId: p.id, providerName: p.name}));
    }

    function renderStatus() {
        if (!statusEl) return;
        const errors = [];
        const targets = provider === FAVORITES ? providers.map((p) => p.id) : (provider ? [provider] : []);
        for (const pid of targets) {
            const c = catalogue(pid);
            if (c.state === "error") errors.push(providers.length > 1 ? `${providerName(pid)}: ${c.error}` : c.error);
        }
        statusEl.textContent = errors.length ? `Could not load models: ${errors.join("; ")}` : "";
        statusEl.hidden = !errors.length;
    }

    function renderProviders() {
        if (!providersEl) return;
        providersEl.replaceChildren();
        const favCount = providers.reduce((n, p) => n + (favorites[p.id]?.length ?? 0), 0);
        const items = [
            {id: FAVORITES, label: "Favorites", count: favCount},
            ...providers.map((p) => {
                const c = catalogue(p.id);
                return {id: p.id, label: p.name, count: c.state === "ready" ? c.models.length : 0};
            }),
        ];
        for (const item of items) {
            const tab = document.createElement("button");
            tab.type = "button";
            tab.className = "mp-provider";
            tab.dataset.provider = item.id;
            tab.setAttribute("role", "tab");
            tab.setAttribute("aria-selected", String(item.id === provider));
            if (item.id === provider) tab.classList.add("active");

            const name = document.createElement("span");
            name.textContent = item.label;
            tab.append(name);
            if (item.count) {
                const count = document.createElement("span");
                count.className = "mp-provider-count";
                count.textContent = String(item.count);
                tab.append(count);
            }

            tab.addEventListener("click", () => {
                if (provider === item.id) return;
                provider = item.id;
                setSetting(KEY_PROVIDER, provider);
                renderAll();
                loadCurrent();
            });
            providersEl.append(tab);
        }
    }

    function renderTabs() {
        if (!tabsEl) return;
        const models = viewModels();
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
            tab.className = "mp-tab";
            tab.dataset.category = c.id;
            tab.setAttribute("role", "tab");
            tab.setAttribute("aria-selected", String(c.id === category));
            if (c.id === category) tab.classList.add("active");
            if (!counts[c.id]) tab.dataset.empty = "1";

            const name = document.createElement("span");
            name.textContent = c.label;
            const count = document.createElement("span");
            count.className = "mp-tab-count";
            count.textContent = String(counts[c.id] || 0);
            tab.append(name, count);

            tab.addEventListener("click", () => {
                if (category === c.id) return;
                category = c.id;
                setSetting(KEY_CATEGORY, category);
                renderTabs();
                renderList();
            });
            tabsEl.append(tab);
        }
    }

    function renderList() {
        if (!listEl) return;
        const q = (searchEl.value || "").trim().toLowerCase();
        const all = viewModels();
        const base = category === "all" ? all : all.filter((m) => categoryIds(m).includes(category));
        const filtered = q
            ? base.filter((m) => m.id.toLowerCase().includes(q) || (m.name || "").toLowerCase().includes(q))
            : base;

        listEl.replaceChildren();
        countEl.textContent = provider === FAVORITES
            ? `${filtered.length} favorite${filtered.length === 1 ? "" : "s"}`
            : all.length ? `${filtered.length} of ${base.length} models` : "";

        if (!filtered.length) {
            const empty = document.createElement("div");
            empty.className = "mp-empty";
            const catLabel = CATEGORIES.find((c) => c.id === category)?.label || "";
            const loading = provider === FAVORITES
                ? providers.some((p) => catalogue(p.id).state === "loading")
                : catalogue(provider).state === "loading";
            const failed = provider === FAVORITES
                ? providers.length > 0 && providers.every((p) => catalogue(p.id).state === "error")
                : catalogue(provider).state === "error";
            empty.textContent =
                loading ? (provider === FAVORITES ? "Loading favorites…" : `Loading models from ${providerName(provider)}…`)
                : failed ? "Model list unavailable. Enter a slug below."
                : provider === FAVORITES && !q && category === "all"
                    ? "No favorites yet. Star a model to pin it here."
                : q ? "No models match your search."
                : category !== "all" ? `No ${catLabel} models in this catalogue.`
                : "No models loaded yet.";
            listEl.append(empty);
            return;
        }

        const frag = document.createDocumentFragment();
        for (const m of filtered) {
            const row = document.createElement("div");
            row.className = "mp-row";
            row.dataset.model = m.id;
            row.dataset.provider = m.providerId;
            row.setAttribute("role", "option");
            row.tabIndex = -1;
            if (m.id === providerModel(m.providerId)) row.classList.add("current");
            row.title = m.id;

            const name = document.createElement("span");
            name.className = "mp-row-name";
            name.textContent = m.name || m.id;

            const id = document.createElement("span");
            id.className = "mp-row-id";
            id.textContent = m.id;

            const meta = document.createElement("span");
            meta.className = "mp-row-meta";
            const metaParts = [];
            if (provider === FAVORITES) metaParts.push(m.providerName);
            const detail = metaText(m);
            if (detail) metaParts.push(detail);
            meta.textContent = metaParts.join(" · ");

            const star = document.createElement("button");
            star.type = "button";
            const fav = isFavorite(m.providerId, m.id);
            star.className = "mp-star" + (fav ? " on" : "");
            star.textContent = fav ? "★" : "☆";
            star.setAttribute("aria-pressed", String(fav));
            star.setAttribute("aria-label", `${fav ? "Remove" : "Add"} ${m.id} ${fav ? "from" : "to"} favorites`);
            star.addEventListener("click", (e) => {
                e.stopPropagation();
                toggleFavorite(m.providerId, m.id);
            });

            row.append(name, id, meta, star);
            frag.append(row);
        }
        listEl.append(frag);
        setActive(listEl.querySelector(".mp-row.current") || listEl.querySelector(".mp-row"));
    }

    function renderAll() {
        renderStatus();
        renderProviders();
        renderTabs();
        renderList();
        if (customEl) {
            const pid = customProvider();
            customEl.placeholder = pid ? `Or enter a model slug for ${providerName(pid)}` : "Enter a model slug";
        }
    }

    function setActive(row) {
        if (!listEl) return;
        for (const el of listEl.querySelectorAll(".mp-row.active")) el.classList.remove("active");
        if (row) row.classList.add("active");
    }

    function moveActive(delta) {
        if (!listEl) return;
        const rows = [...listEl.querySelectorAll(".mp-row")];
        if (!rows.length) return;
        let idx = rows.findIndex((r) => r.classList.contains("active"));
        idx = idx < 0 ? (delta > 0 ? 0 : rows.length - 1) : Math.max(0, Math.min(rows.length - 1, idx + delta));
        setActive(rows[idx]);
        rows[idx].scrollIntoView({block: "nearest"});
    }

    async function selectModel(pid, id) {
        const next = String(id || "").trim();
        if (!next || !pid) return;
        try {
            await api.services.call({pluginId: pid}, "models.select", {id: next});
            await api.services.select(ROLE, pid);
        } catch (e) {
            if (statusEl) {
                statusEl.textContent = `Could not select ${next}: ${e?.message || e}`;
                statusEl.hidden = false;
            }
            return;
        }
        currentModels.set(pid, next);
        activeId = pid;
        syncLabel();
        renderList();
        dialog?.close();
    }

    function customProvider() {
        if (provider !== FAVORITES && provider) return provider;
        return activeProviderId();
    }

    function useCustomSlug() {
        const pid = customProvider();
        const slug = (customEl.value || "").trim();
        if (!pid || !slug) return;
        customEl.value = "";
        selectModel(pid, slug);
    }

    async function loadCurrent({force = false, reload = false} = {}) {
        if (!providers.length) {
            renderAll();
            return;
        }
        const targets = provider === FAVORITES ? providers.map((p) => p.id) : (provider ? [provider] : []);
        if (!targets.length) {
            renderAll();
            return;
        }
        for (const pid of targets) {
            const c = catalogue(pid);
            if (!force && !reload && c.state === "ready" && c.sort === sort) continue;
            markLoading(pid);
        }
        renderAll();
        await Promise.all(targets.map((pid) => loadProvider(pid, {force, reload})));
        syncLabel();
        renderAll();
    }

    function buildDialog() {
        dialog = document.createElement("dialog");
        dialog.className = "modal mp-modal";
        const sortOptions = SORTS.map((s) => `<option value="${s.id}">${s.label}</option>`).join("");
        dialog.innerHTML = `
<div class="mp-head">
    <div class="mp-heading">
        <div class="mp-title">Choose model</div>
        <div class="mp-count"></div>
    </div>
    <input class="mp-search" type="search" placeholder="Search models by name or slug…" autocomplete="off" spellcheck="false" aria-label="Search models" />
    <select class="mp-sort" aria-label="Sort models">${sortOptions}</select>
    <button class="mp-icon" type="button" data-refresh>Refresh</button>
    <button class="mp-icon" type="button" data-close aria-label="Close">×</button>
</div>
<div class="mp-providers" role="tablist" aria-label="Provider"></div>
<div class="mp-tabs" role="tablist" aria-label="Model type"></div>
<div class="mp-status" hidden></div>
<div class="mp-list" role="listbox" aria-label="Models"></div>
<div class="mp-foot">
    <input class="mp-custom" type="text" placeholder="Or enter a model slug (org/model)" autocomplete="off" spellcheck="false" aria-label="Custom model slug" />
    <button class="mp-use" type="button">Use slug</button>
</div>`;
        searchEl = dialog.querySelector(".mp-search");
        statusEl = dialog.querySelector(".mp-status");
        countEl = dialog.querySelector(".mp-count");
        listEl = dialog.querySelector(".mp-list");
        customEl = dialog.querySelector(".mp-custom");
        sortEl = dialog.querySelector(".mp-sort");
        sortEl.value = sort;
        providersEl = dialog.querySelector(".mp-providers");
        tabsEl = dialog.querySelector(".mp-tabs");

        sortEl.addEventListener("change", () => {
            sort = sortEl.value;
            setSetting(KEY_SORT, sort);
            catalogues.clear();
            renderAll();
            loadCurrent();
        });
        dialog.querySelector("[data-close]").addEventListener("click", () => dialog.close());
        dialog.querySelector("[data-refresh]").addEventListener("click", () => loadCurrent({force: true}));
        customEl.addEventListener("keydown", (e) => {
            if (e.key === "Enter") {
                e.preventDefault();
                useCustomSlug();
            }
        });
        dialog.querySelector(".mp-use").addEventListener("click", useCustomSlug);
        searchEl.addEventListener("input", renderList);
        listEl.addEventListener("click", (e) => {
            const row = e.target.closest(".mp-row");
            if (row) selectModel(row.dataset.provider, row.dataset.model);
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
                listEl.querySelector(".mp-row.active")?.click();
            }
        });

        document.body.append(dialog);
    }

    async function openDialog() {
        if (!dialog) buildDialog();
        if (dialog.open) return;
        loadFavorites();
        searchEl.value = "";
        renderAll();
        dialog.showModal();
        searchEl.focus();
        await refreshProviders();
        renderAll();
        loadCurrent();
    }

    btn.addEventListener("click", openDialog);
    wrap.append(btn);
    api.composer.add(wrap, {order: -100});

    const css = document.createElement("link");
    css.rel = "stylesheet";
    css.href = new URL("./style.css", import.meta.url).href;
    document.head.append(css);

    const savedSort = getSetting(KEY_SORT);
    if (SORTS.some((s) => s.id === savedSort)) sort = savedSort;
    const savedCategory = getSetting(KEY_CATEGORY);
    if (CATEGORIES.some((c) => c.id === savedCategory)) category = savedCategory;
    loadFavorites();

    api.settings.onChange(() => {
        loadFavorites();
        if (dialog?.open) renderAll();
    });

    // Providers started, stopped or reloaded, a provider was selected, or a
    // provider's settings changed (its model may have changed in the Hub).
    let pending = 0;
    api.services.onChange(() => {
        clearTimeout(pending);
        pending = setTimeout(() => {
            refreshProviders().then(() => {
                if (dialog?.open) loadCurrent();
            });
        }, 50);
    });

    refreshProviders();
    syncLabel();

    return () => {
        clearTimeout(pending);
        for (const off of updateSubs.values()) off();
        wrap.remove();
        dialog?.remove();
        css.remove();
    };
}
