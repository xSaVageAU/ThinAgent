// Settings by topic. A plugin names its topic in plugin.json ("settingsPage"),
// so everything about models is under Models whichever plugin it comes from. Each
// page shows its plugins as cards: what they do, on or off, and their settings.

import * as PluginSvc from "../bindings/github.com/thinagent-project/thinagent/internal/plugins/service.js";
import {operation} from "./operation.js";
import {view} from "./parts.js";
import {confirmDialog, settingControl} from "./pluginsettings.js";
import {redrawSettings, registerSettingsSection} from "./settings.js";
import {el, field, seg, toggle} from "./widgets.js";

/** @type {{id: string, label: string, subtitle: string, order: number}[]} */
const TOPICS = [
    {id: "models", label: "Models", subtitle: "Where models come from, and how you choose one.", order: 20},
    {id: "tools", label: "Tools", subtitle: "What agents can do, and what is checked before they do it.", order: 30},
    {id: "memory", label: "Memory", subtitle: "What agents remember between chats.", order: 40},
    {id: "panels", label: "Panels", subtitle: "What the side panel shows.", order: 50},
    {id: "connections", label: "Connections", subtitle: "Other programs that can use this app.", order: 60},
];

/** @type {any[]} */
let infos = [];
let report = {interfaces: [], problems: []};
/** @type {Map<string, () => void>} pages for topics only plugins name */
const extraPages = new Map();

export const getReport = () => report;
export const pluginName = (id) => infos.find((i) => i.manifest.id === id)?.manifest.name ?? id;
export const problemsOf = (id) => report.problems.filter((p) => p.pluginId === id);

const topicOf = (info) => info.manifest.settingsPage || "";
/** Whether anything belongs on a page; third-party plugins only while they run. */
const onPage = (page) => infos.filter((i) => topicOf(i) === page && (i.core || i.state === "running"));

async function setEnabled(info, on, control) {
    const m = info.manifest;
    if (!on && m.offNote && !(await confirmDialog(`Turn off ${m.name}?`, m.offNote, "Turn off"))) {
        control.querySelector("input").checked = true;
        return;
    }
    await PluginSvc.SetEnabled(m.id, on).catch(console.error);
}

const pluginCard = view("settings.pluginCard", "The card of a plugin on a settings page", (info) => {
    const m = info.manifest;
    const card = el("div", {className: "settings-card plugin-card"});
    card.dataset.plugin = m.id;
    const name = el("div", {className: "plugin-title"}, m.name);
    if (!info.core) name.append(el("span", {className: "badge", textContent: "Plugin"}));
    const control = info.state === "replaced" ? "" : toggle(info.enabled, (on) => setEnabled(info, on, control), `Turn ${m.name} on or off`);
    card.append(el("div", {className: "row"},
        el("div", {className: "row-text"}, name, el("div", {className: "hint", textContent: m.description ?? ""})), control));

    if (info.state === "replaced") {
        card.append(el("div", {className: "note", textContent: `Replaced by the plugin ${pluginName(info.replacedBy)}. Turn that off under Plugins to use this one again.`}));
        return card;
    }
    if (info.error) card.append(el("div", {className: "hub-error", textContent: info.error}));
    if (!info.enabled) return card;
    for (const p of problemsOf(m.id)) card.append(el("div", {className: "hub-warn", textContent: p.message}));
    const settings = m.contributes?.settings ?? [];
    if (settings.length) card.append(el("div", {className: "plugin-settings"}, ...settings.map((s) => settingControl(info, s))));
    return card;
});

/** A choice for each one-provider interface of a page that has more than one provider. */
export function providerChoices(page) {
    const out = [];
    for (const i of report.interfaces) {
        if (i.settingsPage !== page || i.cardinality !== "one" || i.providers.length < 2) continue;
        out.push(el("div", {className: "settings-card"}, field(
            i.label || i.name,
            seg(i.providers.map((id) => ({id, label: pluginName(id)})), i.active, (id) =>
                operation("service.select", {interface: i.name, pluginId: id}).catch(console.error)),
            undefined,
            "More than one plugin can do this. Choose the one to use.",
        )));
    }
    return out;
}

export function pluginCards(page) {
    return onPage(page).map((i) => pluginCard(i));
}

function renderTopic(id, container) {
    const cards = [...providerChoices(id), ...pluginCards(id)];
    container.append(...cards);
    if (!cards.length) container.append(el("div", {className: "hint", textContent: "Nothing here yet."}));
}

for (const t of TOPICS) registerSettingsSection({...t, render: (c) => renderTopic(t.id, c)});

const KNOWN = new Set(["appearance", "agents", ...TOPICS.map((t) => t.id)]);

/** Called by the plugin loader whenever the host reports new state. */
export async function refreshTopics(next) {
    infos = next;
    report = (await PluginSvc.Interfaces().catch(() => null)) ?? {interfaces: [], problems: []};
    // A plugin may name a topic of its own: it becomes a page while the plugin runs.
    const wanted = new Set(infos.filter((i) => topicOf(i) && !KNOWN.has(topicOf(i)) && i.state === "running").map(topicOf));
    for (const [id, remove] of extraPages) {
        if (wanted.has(id)) continue;
        remove();
        extraPages.delete(id);
    }
    for (const id of wanted) {
        if (extraPages.has(id)) continue;
        const label = id.charAt(0).toUpperCase() + id.slice(1).replaceAll("-", " ");
        extraPages.set(id, registerSettingsSection({id, label, group: "Plugins", order: 200, render: (c) => renderTopic(id, c)}));
    }
    redrawSettings();
}
