// Full-window UI modes.
//
// The default mode is the chat shell (sidebar, thread, composer, inspector,
// pages) plus every slot normal plugins register into. A plugin can add further
// modes from its UI module:
//
//   api.modes.register({ id, label, description?, order?, activate(root, ctx) })
//
// `activate` builds the whole interface inside `root` and returns a cleanup
// function. The top bar and its window controls stay core-owned; the current
// theme is inherited through CSS custom properties, so a mode can reuse core
// components and theme tokens without extra setup.

import {createMarkdownPart, renderMarkdown} from "./markdown.js";
import {createToolCardPart} from "./toolcard.js";
import {action} from "./parts.js";
import {getSetting, setSetting} from "./settings.js";
import {backToChat} from "./views.js";
import * as widgets from "./widgets.js";

const PERSIST_KEY = "modes.active";

/** @type {Map<string, {key: string, id: string, pluginId: string, label: string, description: string, order: number, activate: Function}>} */
const modes = new Map();
const listeners = new Set();
let activeId = "";
let activeCleanup = null;

/** Core renderers and DOM helpers a mode may reuse. */
export const MODE_UI = Object.freeze({
    el: widgets.el,
    widgets,
    renderMarkdown,
    /** Markdown block from a string, or a core text part from {id, text}. */
    markdown(input, message = {role: "assistant"}) {
        if (typeof input === "string") {
            const el = document.createElement("div");
            el.className = "part part-text md";
            el.innerHTML = renderMarkdown(input);
            return el;
        }
        return createMarkdownPart(input, message);
    },
    /** Core collapsible tool-call card from a tool_call part. */
    toolCard: (part) => createToolCardPart(part),
});

const appEl = () => document.getElementById("app");
const rootEl = () => document.getElementById("mode-root");
// Looked up once: a plugin may take the top bar out of view.
const byId = Object.fromEntries(["mode-submenu", "modes-menu", "mode-submenu-wrap", "mode-submenu-btn", "modes-menu-btn", "modes-menu-wrap"]
    .map((id) => [id, document.getElementById(id)]));
/** Every menu that lists the available modes: the app-menu submenu and the top bar dropdown. */
const modeMenus = () => [byId["mode-submenu"], byId["modes-menu"]];
const modeMenuWrap = () => byId["mode-submenu-wrap"];

export const currentModeId = () => activeId;
export const isPluginMode = () => activeId !== "";
export const listModes = () => [...modes.values()]
    .sort((a, b) => a.order - b.order || a.label.localeCompare(b.label));

export function onModeChange(cb) {
    listeners.add(cb);
    return () => listeners.delete(cb);
}

/**
 * Register a mode owned by a plugin. Ids only need to be unique within that
 * plugin; the registry and the persisted setting use "<pluginId>:<id>".
 * Returns an unregister function, also wired into the plugin's disposers.
 */
export function registerMode(def) {
    if (!def || typeof def.activate !== "function" || !def.id) {
        throw new Error("mode requires {id, label, activate(root, ctx)}");
    }
    const pluginId = def.pluginId || "unknown";
    const key = `${pluginId}:${def.id}`;
    modes.set(key, {
        key,
        id: String(def.id),
        pluginId,
        label: def.label || String(def.id),
        description: def.description || "",
        order: Number(def.order) || 0,
        activate: def.activate,
    });
    syncSwitcher();
    notify();
    if (getSetting(PERSIST_KEY) === key) activateMode(key);
    return () => {
        if (!modes.delete(key)) return;
        // Keep modes.active when an active mode disappears because its plugin is
        // reloading: the re-registered mode restores itself. Explicit exit clears it.
        if (activeId === key) leaveMode(false);
        syncSwitcher();
        notify();
    };
}

/** Switch to a mode key ("<pluginId>:<id>"); "" returns to the default shell. */
export const activateMode = action("mode.show", "Switch to a full-window mode, or back", (key = "") => {
    const next = key && modes.has(key) ? key : "";
    if (next === activeId) return;

    if (!next) {
        leaveMode(true);
        return;
    }
    teardown();

    const mode = modes.get(next);
    const app = appEl();
    const root = rootEl();
    if (app) {
        app.dataset.uiMode = "plugin";
        app.dataset.modeId = next;
    }
    if (root) {
        root.hidden = false;
        root.dataset.modeId = next;
        root.replaceChildren();
    }

    activeId = next;
    try {
        const cleanup = mode.activate(root, {
            id: mode.id,
            label: mode.label,
            pluginId: mode.pluginId,
            exit: () => activateMode(""),
            ui: MODE_UI,
        });
        if (activeId !== next) {
            // The mode exited or switched itself during activation.
            if (typeof cleanup === "function") cleanup();
            return;
        }
        activeCleanup = typeof cleanup === "function" ? cleanup : null;
    } catch (e) {
        console.error(`[mode ${next}] activate failed`, e);
        teardown();
        leaveMode(true);
        return;
    }
    setSetting(PERSIST_KEY, next);
    syncSwitcher();
    notify();
});

export function initModes() {
    for (const menu of modeMenus()) {
        menu.addEventListener("click", (e) => {
            const item = e.target.closest("[data-mode-key]");
            if (item) activateMode(item.dataset.modeKey);
        });
    }
    const app = appEl();
    if (app && !app.dataset.uiMode) app.dataset.uiMode = "default";

    // A persisted mode may already be registered (plugin sync can beat init).
    const saved = getSetting(PERSIST_KEY);
    if (saved && modes.has(saved)) activateMode(saved);
    else syncSwitcher();
}

function teardown() {
    const cleanup = activeCleanup;
    activeCleanup = null;
    if (cleanup) {
        try {
            cleanup();
        } catch (e) {
            console.error("[modes] cleanup failed", e);
        }
    }
    const root = rootEl();
    if (root) {
        root.replaceChildren();
        root.hidden = true;
        delete root.dataset.modeId;
    }
}

function leaveMode(clearPersisted) {
    teardown();
    activeId = "";
    const app = appEl();
    if (app) {
        app.dataset.uiMode = "default";
        delete app.dataset.modeId;
    }
    if (clearPersisted) setSetting(PERSIST_KEY, "");
    backToChat();
    syncSwitcher();
    notify();
}

/** Show/hide the top bar "Modes" button (needs modes, and `topbar.show.modes`). */
export function syncModesTopbar() {
    const button = byId["modes-menu-btn"];
    const topWrap = byId["modes-menu-wrap"];
    if (!button || !topWrap) return;
    topWrap.hidden = modes.size === 0 || getSetting("topbar.show.modes") === false;
    const active = modes.get(activeId);
    button.classList.toggle("active", Boolean(active));
    button.title = active ? `Current mode: ${active.label}` : "Workspace mode";
}

function syncSwitcher() {
    const wrap = modeMenuWrap();
    const menus = modeMenus();
    if (!wrap || menus.length === 0) return;

    const items = listModes();
    wrap.hidden = items.length === 0;
    if (items.length === 0) {
        for (const menu of menus) menu.hidden = true;
        byId["mode-submenu-btn"]?.setAttribute("aria-expanded", "false");
        byId["modes-menu-btn"]?.setAttribute("aria-expanded", "false");
    }
    syncModesTopbar();

    const labels = new Map();
    for (const m of items) labels.set(m.label, (labels.get(m.label) || 0) + 1);

    const rows = [{key: "", label: "Default"}, ...items.map((m) => ({
        key: m.key,
        label: labels.get(m.label) > 1 ? `${m.label} (${m.pluginId})` : m.label,
    }))];
    for (const menu of menus) {
        menu.replaceChildren();
        for (const row of rows) {
            const item = document.createElement("button");
            item.type = "button";
            item.setAttribute("role", "menuitemradio");
            item.setAttribute("aria-checked", String(row.key === activeId));
            item.dataset.modeKey = row.key;

            const check = document.createElement("span");
            check.className = "check";
            check.setAttribute("aria-hidden", "true");
            check.textContent = "✓";

            const label = document.createElement("span");
            label.textContent = row.label;
            item.append(check, label);
            menu.append(item);
        }
    }

    const active = modes.get(activeId);
    const trigger = byId["mode-submenu-btn"];
    if (trigger) trigger.title = active ? `Current mode: ${active.label}` : "Workspace mode";
}

function notify() {
    for (const cb of listeners) {
        try {
            cb(activeId);
        } catch (e) {
            console.error("[modes] listener failed", e);
        }
    }
}