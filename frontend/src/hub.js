import * as PluginSvc from "../bindings/github.com/thinagent-project/thinagent/internal/plugins/service.js";
import {getSetting, setSetting} from "./settings.js";
import {backToChat, currentView, registerView, showView, toggleView} from "./views.js";
import {backButton, el, field, row, seg, slider, toggle} from "./widgets.js";

// Plugin Hub: full-page workspace to browse, filter, enable/disable, reload, and configure plugins.
// Master-detail: searchable/filterable list in the left rail, selected plugin detail on the right.

const page = () => document.getElementById("hub-page");

const STATUS = {running: "Running", disabled: "Disabled", failed: "Failed"};
const RELOAD_ICON = '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><path d="M20 11a8 8 0 1 0-2.3 5.7M20 5v6h-6"/></svg>';

/** @type {any[]} */
let infos = [];
let selected = null; // plugin id
let query = "";
let filter = "all"; // "all" | "running" | "disabled" | "failed"
let ui = null; // {filters, list, detail, count} - built once per open so the search box keeps focus

const stamp = (i) => (i ? `${i.rev}|${i.state}|${i.enabled}|${i.error}` : "");

function matches(info, q) {
    if (filter !== "all" && info.state !== filter) return false;
    if (!q) return true;
    const m = info.manifest;
    const hay = [m.id, m.name, m.description, ...(m.contributes?.commands ?? []).map((c) => c.name)].join("\n").toLowerCase();
    return hay.includes(q);
}

const visible = () => infos.filter((i) => matches(i, query.trim().toLowerCase()));

// ----- Detail pane -----------------------------------------------------------

function settingControl(info, s) {
    const key = `plugin.${info.manifest.id}.${s.key}`;
    const stored = getSetting(key);
    const cur = stored === undefined ? s.default : stored;
    switch (s.type) {
        case "bool":
            return row(s.label, toggle(!!cur, (v) => setSetting(key, v), s.label), s.description);
        case "enum":
            return field(s.label, seg(s.options.map((o) => ({id: o.value, label: o.label})), cur, (v) => setSetting(key, v)), undefined, s.description);
        case "number": {
            let out;
            const f = field(s.label, slider(s.min ?? 0, s.max ?? 100, s.step ?? 1, cur, (v) => {
                out.textContent = String(v);
                setSetting(key, v);
            }), String(cur), s.description);
            out = f.querySelector(".label span");
            return f;
        }
        case "secret": {
            const input = el("input", {
                type: "password",
                className: "text",
                placeholder: "Loading…",
                autocomplete: "off",
            });
            const clearBtn = el("button", {
                type: "button",
                className: "btn-subtle",
                textContent: "Clear",
                hidden: true,
                onclick: async () => {
                    await PluginSvc.SetSecret(info.manifest.id, s.key, "");
                    input.value = "";
                    input.placeholder = "Not set";
                    clearBtn.hidden = true;
                },
            });
            PluginSvc.HasSecret(info.manifest.id, s.key).then((has) => {
                input.placeholder = has ? "•••••••• (saved securely)" : "Not set";
                clearBtn.hidden = !has;
            }).catch(() => {
                input.placeholder = "Not set";
            });
            input.addEventListener("change", async () => {
                const v = input.value.trim();
                if (!v) return;
                await PluginSvc.SetSecret(info.manifest.id, s.key, v);
                input.value = "";
                input.placeholder = "•••••••• (saved securely)";
                clearBtn.hidden = false;
            });
            const wrap = el("div", {style: "display:flex;gap:8px;align-items:center"}, input, clearBtn);
            return field(s.label, wrap, undefined, s.description);
        }
        default: {
            const input = el("input", {type: "text", className: "text", value: cur ?? ""});
            input.addEventListener("change", () => setSetting(key, input.value));
            return field(s.label, input, undefined, s.description);
        }
    }
}

function section(title, ...children) {
    return el("div", {className: "hub-section"},
        el("div", {className: "section-title", textContent: title}),
        el("div", {className: "settings-card"}, ...children),
    );
}

function provides(m) {
    const c = m.contributes ?? {};
    const rows = [];
    const line = (k, v) => rows.push(el("div", {className: "hub-kv"}, el("span", {className: "k", textContent: k}), v));

    if (c.commands?.length) {
        const list = el("div", {className: "v hub-cmds"});
        for (const cmd of c.commands) {
            list.append(el("div", {}, el("code", {textContent: `/${cmd.name}`}), cmd.description ? ` ${cmd.description}` : ""));
        }
        line("Commands", list);
    }
    if (c.themes?.length) line("Themes", el("span", {className: "v", textContent: c.themes.map((t) => t.label).join(", ")}));
    if (c.settings?.length) line("Settings", el("span", {className: "v", textContent: `${c.settings.length} option${c.settings.length === 1 ? "" : "s"}`}));
    if (m.ui) line("Interface", el("span", {className: "v", textContent: "Adds UI to the app"}));
    if (m.backend) line("Backend", el("span", {className: "v", textContent: "Runs a background process"}));
    return rows;
}

function renderDetail() {
    const d = ui.detail;
    d.replaceChildren();
    const info = infos.find((i) => i.manifest.id === selected);
    if (!info) {
        d.append(el("div", {className: "hub-empty", textContent: infos.length ? "Select a plugin" : "No plugins installed."}));
        return;
    }
    const m = info.manifest;

    const title = el("div", {className: "hub-title"},
        el("div", {className: "hub-name"}, m.name, el("span", {className: "plugin-ver", textContent: m.version ?? ""})),
        el("div", {className: "hub-id", textContent: m.id}));
    const actions = el("div", {className: "plugin-actions"},
        el("span", {className: `pill ${info.state}`, textContent: STATUS[info.state] ?? info.state}),
        el("button", {
            type: "button", className: "icon-btn", title: "Reload plugin", ariaLabel: "Reload plugin",
            innerHTML: RELOAD_ICON, disabled: !info.enabled,
            onclick: () => PluginSvc.Reload(m.id),
        }),
        toggle(info.enabled, (v) => PluginSvc.SetEnabled(m.id, v).catch(console.error), `Enable ${m.name}`));
    d.append(el("div", {className: "hub-head"}, title, actions));

    if (m.description) d.append(el("div", {className: "hub-desc", textContent: m.description}));
    if (info.error) d.append(el("div", {className: "hub-error", textContent: info.error}));

    const rows = provides(m);
    if (rows.length) d.append(section("Provides", ...rows));

    const defs = m.contributes?.settings ?? [];
    if (defs.length) {
        if (info.state === "running") d.append(section("Settings", ...defs.map((s) => settingControl(info, s))));
        else d.append(section("Settings", el("div", {className: "hint", textContent: "Enable the plugin to change its settings."})));
    }
}

// ----- List pane -------------------------------------------------------------

function select(id) {
    selected = id;
    renderList();
    renderDetail();
}

function renderFilters() {
    const hasFailed = infos.some((i) => i.state === "failed");
    if (filter === "failed" && !hasFailed) filter = "all";
    const opts = [
        {id: "all", label: "All"},
        {id: "running", label: "Running"},
        {id: "disabled", label: "Disabled"},
        ...(hasFailed ? [{id: "failed", label: "Failed"}] : []),
    ];
    ui.filters.replaceChildren();
    for (const o of opts) {
        ui.filters.append(el("button", {
            type: "button",
            className: "filter-pill" + (filter === o.id ? " on" : ""),
            textContent: o.label,
            onclick: () => {
                filter = o.id;
                const first = visible()[0];
                if (first && !visible().some((i) => i.manifest.id === selected)) selected = first.manifest.id;
                renderFilters();
                renderList();
                renderDetail();
            },
        }));
    }
}

function renderList() {
    const items = visible();
    ui.list.replaceChildren();
    for (const info of items) {
        const m = info.manifest;
        ui.list.append(el("button", {
            type: "button",
            className: `hub-item${m.id === selected ? " on" : ""}${info.enabled ? "" : " off"}`,
            onclick: () => select(m.id),
        }, el("span", {className: `dot ${info.state}`, title: STATUS[info.state] ?? info.state}), el("span", {className: "name", textContent: m.name})));
    }
    if (items.length === 0) {
        ui.list.append(el("div", {className: "hint hub-none", textContent: infos.length ? "No plugins match." : "No plugins found."}));
    }
    const on = infos.filter((i) => i.state === "running").length;
    const failed = infos.filter((i) => i.state === "failed").length;
    ui.count.textContent = `${infos.length} installed · ${on} running` + (failed ? ` · ${failed} failed` : "");
}

// ----- Page ------------------------------------------------------------------

function build() {
    const root = page();
    if (!root) return;
    root.replaceChildren();

    const search = el("input", {type: "search", className: "text", placeholder: "Search plugins", ariaLabel: "Search plugins", value: query});
    search.addEventListener("input", () => {
        query = search.value;
        const first = visible()[0];
        if (first && !visible().some((i) => i.manifest.id === selected)) selected = first.manifest.id;
        renderList();
        renderDetail();
    });
    const filters = el("div", {className: "hub-filters", role: "group", ariaLabel: "Filter plugins"});
    const list = el("div", {className: "hub-list"});
    const count = el("div", {className: "hint hub-count"});
    const detail = el("div", {className: "page-inner"});

    const rail = el("aside", {className: "page-rail hub-rail"},
        el("div", {className: "page-rail-head"}, backButton(backToChat)),
        el("div", {className: "page-rail-title", textContent: "Plugins"}),
        el("div", {className: "hub-controls"}, search, filters),
        el("div", {className: "page-rail-body"}, list),
        el("div", {className: "page-rail-foot"}, count),
    );

    ui = {filters, list, detail, count};
    root.append(rail, el("div", {className: "page-main"}, detail));
}

export function initHub() {
    registerView("plugins", {
        el: page(),
        onOpen: async (id) => {
            infos = (await PluginSvc.List().catch(() => [])) ?? [];
            query = "";
            filter = "all";
            selected = infos.some((i) => i.manifest.id === id) ? id : (infos[0]?.manifest.id ?? null);
            build();
            renderFilters();
            renderList();
            renderDetail();
        },
    });
}

export function openHub(id) {
    showView("plugins", id);
}

export function toggleHub(id) {
    if (id && currentView() === "plugins") {
        openHub(id);
        return;
    }
    toggleView("plugins", id);
}

/** Called by the plugin loader whenever the host reports new state. */
export function refreshHub(next) {
    const before = stamp(infos.find((i) => i.manifest.id === selected));
    infos = next;
    if (currentView() !== "plugins" || !ui) return;
    if (!infos.some((i) => i.manifest.id === selected)) selected = visible()[0]?.manifest.id ?? infos[0]?.manifest.id ?? null;
    renderFilters();
    renderList();
    // Re-render the detail only when the selected plugin actually changed, so edits in progress survive.
    if (stamp(infos.find((i) => i.manifest.id === selected)) !== before || !ui.detail.firstChild) renderDetail();
}
