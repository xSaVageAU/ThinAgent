// Which agent.runner the default shell's Chats and Projects tabs use.
// agent.runner is the interface core defines and calls, so choosing a runner
// per tab is core's business; no runner id is hard-coded here. Each message sent
// from a tab binds its session to that tab's runner (or clears the binding for
// "Default", which follows the selected runner).

import * as PluginSvc from "../bindings/github.com/thinagent-project/thinagent/internal/plugins/service.js";
import {getSetting, registerSettingsSection, setSetting} from "./settings.js";
import {el, field, seg} from "./widgets.js";

const RUNNER = "agent.runner";
const KEYS = {chats: "chats.runner", projects: "projects.runner"};

/** The runner plugin id for a tab ("chats" | "projects"), or "" for the default. */
export function tabRunner(tab) {
    const v = getSetting(KEYS[tab]);
    return typeof v === "string" ? v : "";
}

/** StartRun options for a message sent from a tab. */
export function runOptionsFor(tab) {
    return {bindings: {[RUNNER]: tabRunner(tab)}};
}

function renderAgents(container) {
    const card = el("div", {className: "settings-card"}, el("div", {className: "hint", textContent: "Loading agent runners…"}));
    container.append(
        el("div", {className: "settings-group"}, el("div", {className: "section-title", textContent: "Agent per tab"}), card),
    );
    Promise.all([PluginSvc.ProvidersFor(RUNNER), PluginSvc.ActiveProvider(RUNNER)]).then(([list, active]) => {
        const runners = list ?? [];
        const activeName = runners.find((r) => r.pluginId === active)?.name;
        const options = [
            {id: "", label: activeName ? `Default (${activeName})` : "Default"},
            ...runners.map((r) => ({id: r.pluginId, label: r.name || r.pluginId})),
        ];
        const pick = (tab, label, hint) => {
            const cur = tabRunner(tab);
            const opts = cur && !runners.some((r) => r.pluginId === cur)
                ? [...options, {id: cur, label: `${cur} (not running)`}]
                : options;
            return field(label, seg(opts, cur, (v) => setSetting(KEYS[tab], v)), undefined, hint);
        };
        card.replaceChildren(
            pick("chats", "Chats use", "General chats, without a project folder."),
            pick("projects", "Projects use", "Sessions inside a project folder."),
            el("div", {className: "hint", textContent: "Takes effect from the next message in each chat. Default follows the selected agent runner."}),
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
