// The Plugins page: the plugins you added, what each one changes, and what a
// plugin can change at all. The app's own parts are under Settings by topic.

import * as PluginSvc from "../bindings/github.com/thinagent-project/thinagent/internal/plugins/service.js";
import {operation} from "./operation.js";
import {listParts, view} from "./parts.js";
import {confirmDialog, settingControl} from "./pluginsettings.js";
import {getReport, pluginName, problemsOf} from "./topics.js";
import {backToChat, currentView, registerView, showView, toggleView} from "./views.js";
import {backButton, el, toggle} from "./widgets.js";

const page = document.getElementById("hub-page");
const STATUS = {running: "On", disabled: "Off", failed: "Not working", starting: "Starting", replaced: "Replaced"};
const RELOAD_ICON = '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><path d="M20 11a8 8 0 1 0-2.3 5.7M20 5v6h-6"/></svg>';
const FOLDER_ICON = '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/></svg>';
const TRASH_ICON = '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><path d="M4 7h16M10 11v6M14 11v6M6 7l1 12a2 2 0 0 0 2 2h6a2 2 0 0 0 2-2l1-12M9 7V4h6v3"/></svg>';
const REFERENCE = ":reference";

/** @type {any[]} every plugin, core ones included */
let infos = [];
/** @type {{name: string, description: string, fixed?: boolean, overrides: string[]}[]} */
let operations = [];
let safeMode = false;
let selected = null; // plugin id, or REFERENCE
let notice = "";

const mine = () => infos.filter((i) => !i.core);

/** What a plugin changes, in plain words: [[what, details], ...]. */
function changes(info) {
    const m = info.manifest;
    const c = m.contributes ?? {};
    const out = [];
    const add = (label, items) => items.length && out.push([label, items]);
    const iface = (name) => getReport().interfaces.find((i) => i.name === name);
    const named = (p) => iface(p.interface)?.label || p.interface;
    const provided = m.provides ?? [];
    const kind = (p) => iface(p.interface)?.kind ?? "service";
    add("Replaces", (m.replaces ?? []).map(pluginName));
    add("Handles", (m.overrides ?? []).map((o) => operations.find((x) => x.name === o.operation)?.description ?? o.operation));
    const parts = listParts().filter((p) => p.overrides.includes(m.id));
    add("Changes on screen", parts.filter((p) => p.kind !== "action").map((p) => p.description));
    add("Changes what happens on", parts.filter((p) => p.kind === "action").map((p) => p.description));
    add("Adds agents", (c.agents ?? []).map((a) => a.name));
    add("Adds commands", (c.commands ?? []).map((x) => `/${x.name}`));
    add("Adds themes", (c.themes ?? []).map((t) => t.label));
    add("Provides", provided.filter((p) => kind(p) === "service").map((p) => p.description ? `${named(p)}: ${p.description}` : named(p)));
    add("Steps in", provided.filter((p) => kind(p) === "hook").map(named));
    add("Listens to", provided.filter((p) => kind(p) === "event").map(named));
    add("Adds for other plugins", (m.defines ?? []).map((d) => d.label || d.interface));
    return out;
}

function table(rows) {
    return el("div", {className: "kv-list"}, ...rows.map(([k, items]) => el("div", {className: "hub-kv"},
        el("span", {className: "k", textContent: k}),
        el("div", {className: "v hub-cmds"}, ...items.map((i) => el("div", {}, i))))));
}

function section(title, ...children) {
    return el("div", {className: "settings-group"}, el("div", {className: "section-title", textContent: title}),
        el("div", {className: "settings-card"}, ...children));
}

async function removePlugin(info) {
    const m = info.manifest;
    if (!(await confirmDialog(`Remove ${m.name}?`, "It stops now, and its folder is moved to plugins-removed next to the plugins folder, so you can put it back.", "Remove"))) return;
    try {
        notice = `${m.name} was removed. Its folder is now ${await PluginSvc.Remove(m.id)}`;
        selected = null;
    } catch (e) {
        notice = `Could not remove ${m.name}: ${e?.message ?? e}`;
    }
    await load();
}

const drawPlugin = view("plugins.details", "The details of a plugin on the Plugins page", (info, container) => {
    const m = info.manifest;
    const icon = (title, innerHTML, onclick, disabled = false) => el("button", {type: "button", className: "icon-btn", title, ariaLabel: title, innerHTML, disabled, onclick});
    const broken = m.id.startsWith("invalid:");
    container.append(el("div", {className: "hub-head"},
        el("div", {className: "hub-title"},
            el("div", {className: "hub-name"}, m.name || m.id,
                el("span", {className: "plugin-ver", textContent: m.version ?? ""}),
                el("span", {className: `pill ${info.state}`, textContent: STATUS[info.state] ?? info.state})),
            el("div", {className: "hub-desc", textContent: m.description ?? ""})),
        el("div", {className: "plugin-actions"},
            icon("Open its folder", FOLDER_ICON, () => PluginSvc.OpenFolder(m.id).catch(console.error)),
            icon("Remove", TRASH_ICON, () => removePlugin(info)),
            ...(broken ? [] : [
                icon("Reload", RELOAD_ICON, () => PluginSvc.Reload(m.id), !info.enabled || safeMode),
                toggle(info.enabled, (on) => PluginSvc.SetEnabled(m.id, on).catch(console.error), `Turn ${m.name} on or off`)]))));
    if (info.error) container.append(el("div", {className: "hub-error", textContent: info.error}));
    for (const p of problemsOf(m.id)) container.append(el("div", {className: "hub-warn", textContent: p.message}));

    const rows = changes(info);
    if (rows.length) container.append(section(info.state === "running" ? "What it changes" : "What it changes when on", table(rows)));
    const settings = m.contributes?.settings ?? [];
    if (settings.length) {
        container.append(section("Settings", ...(info.state === "running"
            ? settings.map((s) => settingControl(info, s))
            : [el("div", {className: "hint", textContent: "Turn the plugin on to change its settings."})])));
    }
    container.append(el("details", {className: "tech"}, el("summary", {textContent: "Technical details"}),
        table([
            ["Id", [m.id]],
            ["Folder", [info.dir ?? ""]],
            ["Runs", [m.backend ? "A program of its own" : "No program of its own", ...(m.ui ? ["Code in the app's window"] : [])]],
            ...[["Operations", (m.overrides ?? []).map((o) => o.operation)],
                ["Parts", listParts().filter((p) => p.overrides.includes(m.id)).map((p) => p.name)],
                ["Provides", (m.provides ?? []).map((p) => p.interface)],
                ["Needs", (m.consumes ?? []).map((x) => x.interface + (x.optional ? " (optional)" : ""))]].filter(([, v]) => v.length),
        ])));
});

function drawReference(container) {
    container.append(el("div", {className: "page-head"},
        el("h1", {className: "page-title", textContent: "What plugins can change"}),
        el("p", {className: "page-subtitle", textContent: "Everything below can be wrapped or replaced by a plugin. The name in small type is what it uses in its code."})));
    const by = (ids) => ids.length ? el("span", {className: "badge on", textContent: `Changed by ${ids.map(pluginName).join(", ")}`}) : "";
    const list = (title, rows, hint) => {
        const s = section(title, ...rows.map(([what, name, ids]) => el("div", {className: "ref-row"},
            el("div", {}, what, " ", by(ids)), el("code", {textContent: name}))));
        if (hint) s.children[0].after(el("div", {className: "hint", textContent: hint}));
        container.append(s);
    };
    const parts = listParts();
    const partRows = (kind) => parts.filter((p) => p.kind === kind).map((p) => [p.description, p.name, p.overrides]);
    list("The app's own plugins", infos.filter((i) => i.core).map((i) => [i.manifest.name, i.manifest.id, i.replacedBy ? [i.replacedBy] : []]),
        "Each can be replaced as a whole by a plugin that lists it under replaces.");
    list("Areas of the window", partRows("region"));
    list("What is shown", partRows("view"));
    list("What the window does", partRows("action"));
    list("What the app does", operations.filter((o) => !o.fixed).map((o) => [o.description, o.name, o.overrides]),
        "For every caller: the window, agents, and other plugins.");
    list("Fixed", operations.filter((o) => o.fixed).map((o) => [o.description, o.name, []]),
        "How plugins are run and reached. These stay the app's, so that you can always turn a plugin off.");
}

function drawEmpty(container) {
    container.append(el("div", {className: "hub-empty"},
        el("div", {className: "hub-empty-title", textContent: "No plugins yet"}),
        el("div", {className: "hub-empty-sub", textContent: "A plugin is a folder. Put one in the plugins folder and it starts at once. You can also ask an agent to write one for you."}),
        el("div", {}, el("button", {type: "button", className: "pd-save", textContent: "Open the plugins folder", onclick: () => PluginSvc.OpenFolder("").catch(console.error)}))));
}

function draw() {
    const list = mine();
    if (selected !== REFERENCE && !list.some((i) => i.manifest.id === selected)) selected = list[0]?.manifest.id ?? null;
    const top = page.querySelector(".page-main")?.scrollTop ?? 0;
    const open = page.querySelector("details.tech")?.open;
    const same = page.dataset.selected === String(selected);

    const pick = (id) => () => {
        selected = id;
        notice = "";
        draw();
    };
    const rail = el("aside", {className: "page-rail"},
        el("div", {className: "page-rail-head"}, backButton(backToChat)),
        el("div", {className: "page-rail-title", textContent: "Plugins"}),
        el("div", {className: "page-rail-body"},
            el("div", {className: "hub-list"}, ...list.map((i) => el("button", {
                type: "button", className: `hub-item${i.manifest.id === selected ? " on" : ""}${i.enabled ? "" : " off"}`, onclick: pick(i.manifest.id),
            },
                el("span", {className: "hub-item-text"}, el("span", {className: "name", textContent: i.manifest.name || i.manifest.id})),
                problemsOf(i.manifest.id).length ? el("span", {className: "hub-warn-mark", textContent: "!"}) : "",
                el("span", {className: `dot ${i.state}`, title: STATUS[i.state] ?? i.state})))),
            el("nav", {className: "page-nav rail-links"},
                el("button", {type: "button", className: "page-nav-item", textContent: "Open the plugins folder", onclick: () => PluginSvc.OpenFolder("").catch(console.error)}),
                el("button", {type: "button", className: "page-nav-item" + (selected === REFERENCE ? " on" : ""), textContent: "What plugins can change", onclick: pick(REFERENCE)}))));

    const inner = el("div", {className: "page-inner"});
    if (safeMode) inner.append(el("div", {className: "hub-warn", textContent: "Safe mode: your plugins are off until you start the app normally."}));
    if (notice) inner.append(el("div", {className: "note", textContent: notice}));
    if (selected === REFERENCE) drawReference(inner);
    else if (!selected) drawEmpty(inner);
    else drawPlugin(list.find((i) => i.manifest.id === selected), inner);

    page.replaceChildren(rail, el("div", {className: "page-main"}, inner));
    page.dataset.selected = String(selected);
    if (same) {
        page.querySelector(".page-main").scrollTop = top;
        const tech = page.querySelector("details.tech");
        if (tech && open) tech.open = true;
    }
}

async function load() {
    [infos, operations, safeMode] = await Promise.all([
        PluginSvc.List().catch(() => []).then((x) => x ?? []),
        operation("core.operations").catch(() => []).then((x) => x ?? []),
        PluginSvc.SafeMode().catch(() => false),
    ]);
    if (currentView() === "plugins") draw();
}

export function initHub() {
    registerView("plugins", {
        el: page,
        onOpen: (id) => {
            if (id) selected = id;
            notice = "";
            load();
        },
    });
}

export const openHub = (id) => showView("plugins", id);

export const toggleHub = (id) => (id && currentView() === "plugins" ? openHub(id) : toggleView("plugins", id));

/** Called by the plugin loader whenever the host reports new state. */
export function refreshHub(next) {
    infos = next;
    if (currentView() !== "plugins") return;
    // Text being typed into a setting survives; it is saved when the field is left.
    if (page.contains(document.activeElement) && document.activeElement.matches("input:not([type=checkbox], [type=range])")) return;
    load();
}
