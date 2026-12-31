// Agents: the list from core, the picker under the message box, and the Agents
// settings page. An agent is data: instructions, tools, and a model. The engine
// (an agent.runner plugin) is what runs it.

import {operation} from "./operation.js";
import {view} from "./parts.js";
import {confirmDialog} from "./pluginsettings.js";
import {openSettings, redrawSettings, registerSettingsSection} from "./settings.js";
import {getReport, pluginCards, pluginName, providerChoices} from "./topics.js";
import {el, field} from "./widgets.js";

const TABS = [{id: "chats", label: "Chats"}, {id: "projects", label: "Projects"}];

/** @type {{agents: any[], defaults: Record<string, string>}} */
let list = {agents: [], defaults: {}};

export const getAgents = () => list;
export const agentById = (id) => list.agents.find((a) => a.id === id);

export async function refreshAgents() {
    try {
        const res = await operation("agents.list");
        list = {agents: res?.agents ?? [], defaults: res?.defaults ?? {}};
    } catch (e) {
        console.error("could not list the agents", e);
    }
    redrawSettings("agents");
}

/** The agent a session runs on: its own, else its tab's default. Undefined when there is none. */
export function agentFor(session) {
    let id = session?.meta?.agent;
    if (!id) {
        // Chats from before agents existed name a runner plugin (see sessionAgent in agents.go).
        const runner = session?.meta?.bindings?.["agent.runner"];
        if (runner && runner !== "core.agent" && runner !== "core.agent-chat") id = runner;
    }
    if (id) return agentById(id) ?? {id, name: id, missing: true, runsOn: ""};
    return agentById(list.defaults[session?.projectId ? "projects" : "chats"]);
}

// ----- Picker ----------------------------------------------------------------

/**
 * @param {{bar: HTMLElement, current: () => any, picked: () => string, tab: () => string, pick: (id: string) => void}} chat
 * @returns {() => void} call it when the chat or the agents changed
 */
export function initAgentPicker({bar, current, picked, tab, pick}) {
    const label = el("span", {className: "ap-label"});
    const button = el("button", {type: "button", className: "ap-btn"}, label);
    button.setAttribute("aria-haspopup", "menu");
    const menu = el("div", {className: "menu ap-menu", hidden: true, role: "menu"});
    const wrap = el("div", {className: "ap-wrap"}, button, menu);
    wrap.dataset.order = "-1000"; // before what plugins add
    bar.append(wrap);

    const close = () => {
        menu.hidden = true;
        button.setAttribute("aria-expanded", "false");
    };
    const item = (name, hint, on, choose, disabled) => {
        const b = el("button", {type: "button", disabled: Boolean(disabled), onclick: () => {
            close();
            choose();
        }},
            el("span", {className: "check", textContent: "✓"}),
            el("span", {className: "ap-item"}, el("span", {textContent: name}), el("span", {className: "hint", textContent: hint})));
        b.setAttribute("role", "menuitemradio");
        b.setAttribute("aria-checked", String(on));
        return b;
    };
    const open = () => {
        const own = picked();
        const def = agentById(list.defaults[tab()]);
        menu.replaceChildren(
            ...(def ? [item(`Default (${def.name})`, `What new chats in ${tab() === "projects" ? "Projects" : "Chats"} use`, !own, () => pick(""))] : []),
            ...list.agents.map((a) => item(a.name, a.runsOn ? a.description ?? "" : `Needs ${pluginName(a.engine)}, which is not running`, own === a.id, () => pick(a.id), !a.runsOn)),
            el("hr"),
            el("button", {type: "button", role: "menuitem", textContent: "Edit agents…", onclick: () => {
                close();
                openSettings("agents");
            }}));
        menu.hidden = false;
        button.setAttribute("aria-expanded", "true");
    };
    button.addEventListener("click", (e) => {
        e.stopPropagation();
        if (menu.hidden) open();
        else close();
    });
    menu.addEventListener("click", (e) => e.stopPropagation());
    document.addEventListener("click", close);
    window.addEventListener("blur", close);
    wrap.addEventListener("keydown", (e) => {
        if (e.key !== "Escape" || menu.hidden) return;
        e.stopPropagation();
        close();
        button.focus();
    });

    const sync = view("chat.agentPicker", "The agent button under the message box; gets the button and the agent", (btn, agent) => {
        label.textContent = agent?.name ?? "No agent";
        btn.classList.toggle("warn", !agent || !agent.runsOn);
        btn.title = !agent ? "No agent can run. Turn on an agent engine in Settings > Agents."
            : agent.missing ? "This agent no longer exists. Choose another one."
                : `Agent: ${agent.name}${agent.description ? `. ${agent.description}` : ""}`;
    });
    return () => sync(button, current());
}

// ----- Settings page ---------------------------------------------------------

/** @type {null | {agent: any, isNew: boolean, error: string, tools: any[] | null, models: any[]}} the agent being edited */
let editing = null;

const allTools = (a) => (a.tools ?? []).includes("*");

function edit(agent, isNew = false) {
    const {source, pluginId, changed, runsOn, ...data} = structuredClone(agent);
    editing = {agent: data, isNew, error: "", tools: null, models: [], original: agent};
    loadChoices(editing);
    redrawSettings("agents");
}

/** What the form offers: every plugin's tools, and the models of the provider in use. */
async function loadChoices(form) {
    const providers = (await operation("service.list", {interface: "tools.provider"}).catch(() => [])) ?? [];
    form.tools = await Promise.all(providers.map(async (p) => {
        const res = await operation("service.call", {interface: "tools.provider", pluginId: p.pluginId, method: "tools.list", params: {}}).catch(() => null);
        const tools = (Array.isArray(res) ? res : res?.tools) ?? [];
        return {id: p.pluginId, name: p.name, replaces: p.replaces ?? [], tools: tools.map((t) => t.function ?? t).map((t) => ({name: t.name, description: t.description ?? ""}))};
    }));
    if (editing === form) drawTools?.();
    const at = {interface: "llm.provider", pluginId: form.agent.provider || undefined};
    const res = await operation("service.call", {...at, method: "models.list", params: {}}).catch(() => null);
    form.models = (Array.isArray(res) ? res : res?.models) ?? [];
    if (editing === form) drawModels?.();
}

let drawTools = null;
let drawModels = null;

function toolPicker(form) {
    const a = form.agent;
    const box = el("div", {className: "tool-list"});
    const has = (name) => a.tools.includes(name);
    const set = (name, on) => {
        a.tools = a.tools.filter((t) => t !== name);
        if (on) a.tools.push(name);
        drawTools();
    };
    const check = (label, hint, checked, onChange, className = "") => {
        const input = el("input", {type: "checkbox", checked});
        input.addEventListener("change", () => onChange(input.checked));
        return el("label", {className: `tool-check ${className}`}, input, el("span", {}, label, hint ? el("span", {className: "hint", textContent: ` ${hint}`}) : ""));
    };
    drawTools = () => {
        a.tools ??= [];
        const rows = [check("Every tool", "including those of plugins you add later", allTools(a), (on) => {
            a.tools = on ? ["*"] : [];
            drawTools();
        })];
        if (!allTools(a)) {
            const known = new Set();
            for (const p of form.tools ?? []) {
                known.add(p.id);
                p.replaces.forEach((r) => known.add(r));
                const whole = has(p.id) || p.replaces.some(has);
                rows.push(check(p.name, `all ${p.tools.length}`, whole, (on) => {
                    const drop = new Set([p.id, ...p.replaces, ...p.tools.map((t) => t.name)]);
                    a.tools = a.tools.filter((t) => !drop.has(t));
                    if (on) a.tools.push(p.id);
                    drawTools();
                }, "provider"));
                for (const t of p.tools) {
                    known.add(t.name);
                    if (!whole) rows.push(check(t.name, t.description.split(/(?<=\.)\s/)[0], has(t.name), (on) => set(t.name, on), "tool"));
                }
            }
            if (form.tools === null) rows.push(el("div", {className: "hint", textContent: "Loading tools…"}));
            // Kept, so an agent does not lose tools whose plugin is off right now.
            else for (const t of a.tools) if (!known.has(t)) rows.push(check(pluginName(t), "not available now", true, (on) => set(t, on), "provider"));
        }
        box.replaceChildren(...rows);
    };
    drawTools();
    return box;
}

function agentForm(container) {
    const form = editing;
    const a = form.agent;
    const text = (key, placeholder = "") => {
        const input = el("input", {type: "text", className: "text", value: a[key] ?? "", placeholder});
        input.addEventListener("input", () => (a[key] = input.value));
        return input;
    };
    const choose = (key, options) => {
        const s = el("select", {className: "text"}, ...options.map((o) => el("option", {value: o.id, textContent: o.label})));
        s.value = a[key] ?? "";
        s.addEventListener("change", () => (a[key] = s.value));
        return s;
    };
    const prompt = el("textarea", {className: "text agent-prompt", rows: 10, value: a.prompt ?? "", spellcheck: false});
    prompt.addEventListener("input", () => (a.prompt = prompt.value));

    const models = el("datalist", {id: "agent-models"});
    drawModels = () => models.replaceChildren(...form.models.map((m) => el("option", {value: m.id, label: m.name ?? m.id})));
    drawModels();
    const model = text("model", "The model chosen under the message box");
    model.setAttribute("list", "agent-models");

    const steps = el("input", {type: "number", className: "text", min: 0, max: 500, value: a.maxSteps || "", placeholder: "The engine's default"});
    steps.addEventListener("input", () => (a.maxSteps = Math.max(0, Number.parseInt(steps.value, 10) || 0)));

    const providersOf = (iface) => getReport().interfaces.find((i) => i.name === iface)?.providers ?? [];
    const pickPlugin = (key, iface, none) => {
        const ids = [...new Set([...providersOf(iface), ...(a[key] ? [a[key]] : [])])];
        return ids.length > 1 || a[key] ? choose(key, [{id: "", label: none}, ...ids.map((id) => ({id, label: pluginName(id)}))]) : null;
    };
    const provider = pickPlugin("provider", "llm.provider", "The selected provider");
    const engine = pickPlugin("engine", "agent.runner", "The selected engine");

    const done = () => {
        editing = drawTools = drawModels = null;
        document.activeElement?.blur();
    };
    const fail = (e) => {
        problem.textContent = String(e?.message ?? e);
        problem.hidden = false;
    };
    const problem = el("div", {className: "hub-error", hidden: true, role: "alert"});
    const save = el("button", {type: "button", className: "pd-save", textContent: form.isNew ? "Create agent" : "Save", onclick: async () => {
        try {
            await operation("agents.save", a);
            done();
            await refreshAgents();
        } catch (e) {
            fail(e);
        }
    }});
    const cancel = el("button", {type: "button", className: "btn-subtle", textContent: "Cancel", onclick: () => {
        done();
        redrawSettings("agents");
    }});

    container.append(
        el("div", {className: "settings-card"},
            field("Name", text("name")),
            field("Description", text("description", "Shown when choosing an agent")),
            field("Instructions", prompt, undefined, "What the agent is told at the start of every chat. A change applies from the next message.")),
        el("div", {className: "settings-card"},
            field("Tools", toolPicker(form)),
            field("Model", el("div", {}, model, models)),
            ...(provider ? [field("Model provider", provider)] : []),
            field("Most steps per reply", steps, undefined, "How often the agent may call the model again after using tools."),
            ...(engine ? [field("Engine", engine, undefined, "The plugin that runs this agent.")] : [])),
        problem,
        el("div", {className: "pd-actions"}, cancel, save));
}

function agentRow(a) {
    const badges = TABS.filter((t) => list.defaults[t.id] === a.id).map((t) => ({text: `Default for ${t.label}`, on: true}));
    if (a.changed) badges.push({text: "Changed by you"});
    else if (a.source === "user") badges.push({text: "Yours"});
    else if (a.source === "plugin") badges.push({text: `From ${pluginName(a.pluginId)}`});
    const button = (label, onclick, title = "") => el("button", {type: "button", className: "btn-subtle", textContent: label, title, onclick});
    const remove = async () => {
        const undo = a.changed;
        const ok = await confirmDialog(undo ? `Undo your changes to ${a.name}?` : `Delete ${a.name}?`,
            undo ? "It goes back to how it came." : "Chats that use it will ask you to choose another agent.", undo ? "Undo changes" : "Delete");
        if (!ok) return;
        await operation("agents.delete", {id: a.id}).catch(console.error);
        await refreshAgents();
    };
    const tools = allTools(a) ? "Every tool" : a.tools?.length ? `Tools: ${a.tools.map(pluginName).join(", ")}` : "No tools";
    const row = el("div", {className: "agent-row"},
        el("div", {className: "agent-text"},
            el("div", {className: "plugin-title"}, a.name, ...badges.map((b) => el("span", {className: "badge" + (b.on ? " on" : ""), textContent: b.text}))),
            el("div", {className: "hint", textContent: a.runsOn ? a.description ?? "" : `Cannot run: needs ${a.engine ? pluginName(a.engine) : "an agent engine"}`}),
            el("div", {className: "hint", textContent: [tools, a.model].filter(Boolean).join(" · ")})),
        button("Edit", () => edit(a)),
        button("Duplicate", () => {
            const {id, tab, ...copy} = a;
            edit({...copy, name: `${a.name} copy`}, true);
        }));
    if (a.changed || a.source === "user") row.append(button(a.changed ? "Undo changes" : "Delete", remove));
    row.dataset.agent = a.id;
    return row;
}

function renderAgents(container) {
    if (editing) {
        container.querySelector(".page-title").textContent = editing.isNew ? "New agent" : `Edit ${editing.original.name}`;
        container.querySelector(".page-subtitle")?.remove();
        agentForm(container);
        return;
    }
    const defaults = TABS.map((t) => {
        const s = el("select", {className: "text", ariaLabel: `Agent for ${t.label}`},
            ...list.agents.filter((a) => a.runsOn || a.id === list.defaults[t.id]).map((a) => el("option", {value: a.id, textContent: a.name})));
        s.value = list.defaults[t.id] ?? "";
        s.addEventListener("change", async () => {
            s.blur();
            await operation("agents.setDefault", {tab: t.id, id: s.value}).catch(console.error);
            await refreshAgents();
        });
        return field(`${t.label} use`, s);
    });
    const add = el("button", {type: "button", className: "btn-subtle", textContent: "+ New agent", onclick: () => edit({name: "", tools: ["*"]}, true)});
    container.append(
        el("div", {className: "settings-card two-col"}, ...defaults),
        el("div", {className: "settings-group"},
            el("div", {className: "group-head"}, el("div", {className: "section-title", textContent: "Your agents"}), add),
            el("div", {className: "settings-card agent-list"}, ...list.agents.map(agentRow),
                ...(list.agents.length ? [] : [el("div", {className: "hint", textContent: "No agents. Create one, or turn the engine below back on."})]))),
        el("div", {className: "settings-group"},
            el("div", {className: "section-title", textContent: "Engine"}), ...providerChoices("agents"), ...pluginCards("agents")));
}

registerSettingsSection({
    id: "agents",
    label: "Agents",
    subtitle: "Who answers you: instructions, tools, and a model. Choose one for a chat under the message box.",
    order: 10,
    render: renderAgents,
});
