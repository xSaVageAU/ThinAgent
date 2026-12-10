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
/** Interface registry from the host: {interfaces, problems}. */
let report = {interfaces: [], problems: []};

async function loadReport() {
    report = (await PluginSvc.Interfaces().catch(() => null)) ?? {interfaces: [], problems: []};
}

const stamp = (i) => (i ? `${i.rev}|${i.state}|${i.enabled}|${i.error}|${JSON.stringify(pluginProblems(i.manifest.id))}` : "");

const GROUPS = ["running", "failed", "disabled"];
const plural = (n, word) => `${n} ${word}${n === 1 ? "" : "s"}`;
const monogram = (name) => ((name ?? "").trim()[0] ?? "?").toUpperCase();

function matches(info, q) {
    if (filter !== "all" && info.state !== filter) return false;
    if (!q) return true;
    const m = info.manifest;
    const hay = [m.id, m.name, m.description, ...(m.contributes?.commands ?? []).map((c) => c.name)].join("\n").toLowerCase();
    return hay.includes(q);
}

// Running plugins first, then failures, then disabled ones.
function visible() {
    const items = infos.filter((i) => matches(i, query.trim().toLowerCase()));
    if (filter !== "all") return items;
    return [...GROUPS.flatMap((st) => items.filter((i) => i.state === st)), ...items.filter((i) => !GROUPS.includes(i.state))];
}

function keepSelectionVisible() {
    if (!visible().some((i) => i.manifest.id === selected)) selected = visible()[0]?.manifest.id ?? null;
}

function chip(text, title) {
    const c = el("span", {className: "hub-chip", textContent: text});
    if (title) c.title = title;
    return c;
}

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

function capabilityChips(m) {
    const c = m.contributes ?? {};
    const chips = [];
    const add = (text, title) => chips.push(chip(text, title));
    if (m.backend) add("Backend", "Runs a background process");
    if (m.ui) add("Interface", "Adds UI to the app");
    const prov = provided(m);
    if (m.defines?.length) add(`Defines ${m.defines.length}`, m.defines.map((d) => d.interface).join(", "));
    if (prov.length) add(`Provides ${prov.length}`, prov.map((p) => p.interface).join(", "));
    if (m.consumes?.length) add(`Needs ${m.consumes.length}`, m.consumes.map((x) => x.interface).join(", "));
    if (c.commands?.length) add(plural(c.commands.length, "command"), c.commands.map((x) => `/${x.name}`).join(", "));
    if (c.themes?.length) add(plural(c.themes.length, "theme"), c.themes.map((t) => t.label).join(", "));
    return chips;
}

// Everything a manifest provides: `provides`, then the legacy contributes.roles/hooks/events
// entries it does not repeat (same merge as the host).
function provided(m) {
    const c = m.contributes ?? {};
    const out = [...(m.provides ?? [])];
    const seen = new Set(out.map((p) => p.interface));
    const add = (p) => {
        if (!p.interface || p.interface === "*" || seen.has(p.interface)) return;
        seen.add(p.interface);
        out.push(p);
    };
    for (const r of c.roles ?? []) add({interface: r.role, default: r.default, description: r.description});
    for (const h of c.hooks ?? []) add({interface: h.hook, priority: h.priority});
    for (const e of c.events ?? []) add({interface: e});
    return out;
}

const ifaceInfo = (name) => report.interfaces.find((i) => i.name === name);
const pluginProblems = (id) => report.problems.filter((p) => p.pluginId === id);

function ifaceLabel(name, version) {
    return version ? `${name} v${version}` : name;
}

// One interface line: name, what kind it is, and who else takes part.
function ifaceItem(name, version, extra, description) {
    const info = ifaceInfo(name);
    const bits = [];
    if (info?.kind) bits.push(info.kind === "service" ? `service, ${info.cardinality}` : info.kind);
    if (extra) bits.push(extra);
    const item = el("div", {}, el("code", {textContent: ifaceLabel(name, version)}));
    if (bits.length) item.append(el("span", {className: "hint", textContent: ` ${bits.join(" · ")}`}));
    if (description) item.append(` ${description}`);
    return item;
}

function interfaces(m) {
    const rows = [];
    const line = (k, ...nodes) => rows.push(el("div", {className: "hub-kv"},
        el("span", {className: "k", textContent: k}), el("div", {className: "v hub-cmds"}, ...nodes)));

    if (m.defines?.length) {
        line("Defines", ...m.defines.map((d) => {
            const info = ifaceInfo(d.interface);
            const who = info?.providers?.length ? `provided by ${info.providers.join(", ")}` : "no providers";
            return ifaceItem(d.interface, d.version, who, d.description);
        }));
    }
    const prov = provided(m);
    if (prov.length) {
        line("Provides", ...prov.map((p) => {
            const info = ifaceInfo(p.interface);
            const extra = [];
            if (info?.kind === "hook") extra.push(`priority ${p.priority ?? 0}`);
            if (info?.active === m.id) extra.push("active");
            else if (p.default) extra.push("default");
            if (info?.definer && info.definer !== m.id) extra.push(`defined by ${info.definer}`);
            return ifaceItem(p.interface, p.version, extra.join(" · "), p.description);
        }));
    }
    if (m.consumes?.length) {
        line("Needs", ...m.consumes.map((c) => {
            const info = ifaceInfo(c.interface);
            const extra = [];
            if (c.optional) extra.push("optional");
            if (info?.kind === "service" && info.cardinality === "one" && info.active) extra.push(`uses ${info.active}`);
            else if (info?.kind === "service" && info.providers?.length) extra.push(`uses ${info.providers.join(", ")}`);
            return ifaceItem(c.interface, c.version, extra.join(" · "));
        }));
    }
    return rows;
}

function provides(m) {
    const c = m.contributes ?? {};
    const rows = [];
    const line = (k, ...nodes) => rows.push(el("div", {className: "hub-kv"},
        el("span", {className: "k", textContent: k}), el("div", {className: "v"}, ...nodes)));
    const tags = (...nodes) => el("div", {className: "hub-tags"}, ...nodes);

    if (c.commands?.length) {
        const list = el("div", {className: "hub-cmds"});
        for (const cmd of c.commands) {
            list.append(el("div", {}, el("code", {textContent: `/${cmd.name}`}), cmd.description ? ` ${cmd.description}` : ""));
        }
        line("Commands", list);
    }
    if (c.events?.includes("*")) line("Events", tags(chip("all run events")));
    if (c.themes?.length) line("Themes", tags(...c.themes.map((t) => chip(t.label))));
    return rows;
}

function renderDetail() {
    const d = ui.detail;
    d.replaceChildren();
    const info = infos.find((i) => i.manifest.id === selected);
    if (!info) {
        d.append(el("div", {className: "hub-empty"},
            el("div", {className: "hub-empty-title", textContent: infos.length ? "Select a plugin" : "No plugins installed"}),
            el("div", {className: "hub-empty-sub", textContent: infos.length ? "Pick one from the list to see what it provides and configure it." : "Plugin folders in the plugins directory appear here."})));
        return;
    }
    const m = info.manifest;

    const title = el("div", {className: "hub-title"},
        el("div", {className: "hub-name"},
            m.name,
            el("span", {className: "plugin-ver", textContent: m.version ?? ""}),
            el("span", {className: `pill ${info.state}`, textContent: STATUS[info.state] ?? info.state})),
        el("div", {className: "hub-id", textContent: m.id}));
    const actions = el("div", {className: "plugin-actions"},
        el("button", {
            type: "button", className: "icon-btn", title: "Reload plugin", ariaLabel: "Reload plugin",
            innerHTML: RELOAD_ICON, disabled: !info.enabled,
            onclick: () => PluginSvc.Reload(m.id),
        }),
        toggle(info.enabled, (v) => PluginSvc.SetEnabled(m.id, v).catch(console.error), `Enable ${m.name}`));
    d.append(el("div", {className: "hub-head"},
        el("div", {className: "hub-badge", textContent: monogram(m.name)}),
        title,
        actions));

    if (m.description) d.append(el("div", {className: "hub-desc", textContent: m.description}));
    if (info.error) d.append(el("div", {className: "hub-error", textContent: info.error}));
    const problems = pluginProblems(m.id);
    if (problems.length) {
        d.append(el("div", {className: "hub-warn"}, ...problems.map((p) => el("div", {textContent: p.message}))));
    }

    const chips = capabilityChips(m);
    if (chips.length) d.append(el("div", {className: "hub-chips"}, ...chips));

    const ifaceRows = interfaces(m);
    if (ifaceRows.length) d.append(section("Interfaces", ...ifaceRows));
    const rows = provides(m);
    if (rows.length) d.append(section("Contributes", ...rows));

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
                keepSelectionVisible();
                renderFilters();
                renderList();
                renderDetail();
            },
        }));
    }
}

function itemRow(info) {
    const m = info.manifest;
    return el("button", {
        type: "button",
        className: `hub-item${m.id === selected ? " on" : ""}${info.enabled ? "" : " off"}`,
        onclick: () => select(m.id),
    },
        el("span", {className: "hub-tile", textContent: monogram(m.name)}),
        el("span", {className: "hub-item-text"},
            el("span", {className: "hub-item-name"},
                el("span", {className: "name", textContent: m.name}),
                el("span", {className: "plugin-ver", textContent: m.version ?? ""})),
            el("span", {className: "hub-item-desc", textContent: m.description ?? ""})),
        pluginProblems(m.id).length
            ? el("span", {className: "hub-warn-mark", textContent: "!", title: pluginProblems(m.id).map((p) => p.message).join("\n")})
            : "",
        el("span", {className: `dot ${info.state}`, title: STATUS[info.state] ?? info.state}));
}

function renderList() {
    const items = visible();
    ui.list.replaceChildren();
    if (filter === "all") {
        for (const st of GROUPS) {
            const group = items.filter((i) => i.state === st);
            if (!group.length) continue;
            ui.list.append(el("div", {className: "hub-group-title"},
                el("span", {textContent: STATUS[st]}),
                el("span", {className: "hub-group-count", textContent: String(group.length)})));
            for (const info of group) ui.list.append(itemRow(info));
        }
        for (const info of items.filter((i) => !GROUPS.includes(i.state))) ui.list.append(itemRow(info));
    } else {
        for (const info of items) ui.list.append(itemRow(info));
    }
    if (items.length === 0) {
        ui.list.append(el("div", {className: "hint hub-none", textContent: infos.length ? "No plugins match." : "No plugins found."}));
    }
    const on = infos.filter((i) => i.state === "running").length;
    const failed = infos.filter((i) => i.state === "failed").length;
    ui.stats.textContent = `${infos.length} installed · ${on} running` + (failed ? ` · ${failed} failed` : "");
}

// ----- Page ------------------------------------------------------------------

function build() {
    const root = page();
    if (!root) return;
    root.replaceChildren();

    const search = el("input", {type: "search", className: "text", placeholder: "Search plugins", ariaLabel: "Search plugins", value: query});
    search.addEventListener("input", () => {
        query = search.value;
        keepSelectionVisible();
        renderList();
        renderDetail();
    });
    const filters = el("div", {className: "hub-filters", role: "group", ariaLabel: "Filter plugins"});
    const list = el("div", {className: "hub-list"});
    const stats = el("div", {className: "hint hub-rail-sub"});
    const detail = el("div", {className: "page-inner"});

    const rail = el("aside", {className: "page-rail hub-rail"},
        el("div", {className: "page-rail-head"}, backButton(backToChat)),
        el("div", {className: "hub-rail-head"},
            el("div", {className: "page-rail-title", textContent: "Plugins"}),
            stats),
        el("div", {className: "hub-controls"}, search, filters),
        el("div", {className: "page-rail-body"}, list),
    );

    ui = {filters, list, detail, stats};
    root.append(rail, el("div", {className: "page-main"}, detail));
}

export function initHub() {
    registerView("plugins", {
        el: page(),
        onOpen: async (id) => {
            infos = (await PluginSvc.List().catch(() => [])) ?? [];
            await loadReport();
            query = "";
            filter = "all";
            selected = infos.some((i) => i.manifest.id === id) ? id : (visible()[0]?.manifest.id ?? null);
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
export async function refreshHub(next) {
    const before = stamp(infos.find((i) => i.manifest.id === selected));
    infos = next;
    await loadReport();
    if (currentView() !== "plugins" || !ui) return;
    if (!infos.some((i) => i.manifest.id === selected)) selected = visible()[0]?.manifest.id ?? null;
    renderFilters();
    renderList();
    // Re-render the detail only when the selected plugin actually changed, so edits in progress survive.
    if (stamp(infos.find((i) => i.manifest.id === selected)) !== before || !ui.detail.firstChild) renderDetail();
}
