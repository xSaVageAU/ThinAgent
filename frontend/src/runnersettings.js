// Which agent.runner the default shell's Chats and Projects tabs use.
// agent.runner is the interface core defines and calls, so choosing a runner
// per tab is core's business; no runner id is hard-coded here. Each message sent
// from a tab binds its session to that tab's runner: the user's choice, else a
// running runner whose manifest says it suits the tab (provides.tab), else none,
// which follows the selected runner.

import * as PluginSvc from "../bindings/github.com/thinagent-project/thinagent/internal/plugins/service.js";
import {getSetting, registerSettingsSection, setSetting} from "./settings.js";
import {el, field, seg} from "./widgets.js";

const RUNNER = "agent.runner";
const KEYS = {chats: "chats.runner", projects: "projects.runner"};

/** The user's choice for a tab ("chats" | "projects"), or "" for the default. */
function tabRunner(tab) {
    const v = getSetting(KEYS[tab]);
    return typeof v === "string" ? v : "";
}

/** The running runner that declares it suits a tab (the host lists defaults first, then by id). */
const suitedTo = (runners, tab) => runners.find((r) => r.tab === tab);

/** StartRun options for a message sent from a tab. */
export async function runOptionsFor(tab) {
    const id = tabRunner(tab) || suitedTo((await PluginSvc.ProvidersFor(RUNNER)) ?? [], tab)?.pluginId || "";
    return {bindings: {[RUNNER]: id}};
}

function renderAgents(container) {
    const card = el("div", {className: "settings-card"}, el("div", {className: "hint", textContent: "Loading agent runners…"}));
    container.append(
        el("div", {className: "settings-group"}, el("div", {className: "section-title", textContent: "Agent per tab"}), card),
    );
    Promise.all([PluginSvc.ProvidersFor(RUNNER), PluginSvc.ActiveProvider(RUNNER)]).then(([list, active]) => {
        const runners = list ?? [];
        const activeName = runners.find((r) => r.pluginId === active)?.name;
        const pick = (tab, label, hint) => {
            const cur = tabRunner(tab);
            const defName = suitedTo(runners, tab)?.name ?? activeName;
            const options = [
                {id: "", label: defName ? `Default (${defName})` : "Default"},
                ...runners.map((r) => ({id: r.pluginId, label: r.name || r.pluginId})),
            ];
            const opts = cur && !runners.some((r) => r.pluginId === cur)
                ? [...options, {id: cur, label: `${cur} (not running)`}]
                : options;
            return field(label, seg(opts, cur, (v) => setSetting(KEYS[tab], v)), undefined, hint);
        };
        card.replaceChildren(
            pick("chats", "Chats use", "General chats, without a project folder."),
            pick("projects", "Projects use", "Sessions inside a project folder."),
            el("div", {className: "hint", textContent: "Takes effect from the next message in each chat. Default is the agent made for that tab."}),
        );
    }).catch((e) => {
        card.replaceChildren(el("div", {className: "hint", textContent: `Could not list agent runners: ${e?.message || e}`}));
    });
}

registerSettingsSection({
    id: "agents",
    label: "Agents",
    subtitle: "Which agent runs in Chats and in Projects.",
    group: "General",
    render: renderAgents,
});
