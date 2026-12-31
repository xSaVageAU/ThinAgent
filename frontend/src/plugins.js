import {Events} from "@wailsio/runtime";
import {operation} from "./operation.js";
import {callPart, listParts, onPartChange, override} from "./parts.js";
import * as PluginSvc from "../bindings/github.com/thinagent-project/thinagent/internal/plugins/service.js";
import {getSetting, onSettingChange, pluginSettings, registerSettingsSection, setPluginInfos, setSetting} from "./settings.js";
import {refreshHub} from "./hub.js";
import {refreshTopics} from "./topics.js";
import {registerInspectorSection} from "./inspector.js";
import {MODE_UI, registerMode} from "./modes.js";

// Plugin loader. Runs each plugin's UI module (ES module exporting activate(api)),
// and reloads it whenever the host reports a new revision, with no app restart.
//
// Plugin UI contract:
//   export function activate(api) { ...; return () => cleanup(); }
// Everything a plugin registers through `api` is removed automatically on reload/disable.

/** @type {Map<string, {rev: number, disposers: (() => void)[]}>} */
const loaded = new Map();
let infos = [];
let commands = [];
let rerender = () => {};
let synced = async () => {};
let chain = Promise.resolve();

/** @type {{pluginId: string, fn: (el: HTMLElement, message: object) => void}[]} */
let decorators = [];
/** @type {{pluginId: string, type: string, fn: (part: object, message: object) => HTMLElement | null}[]} */
let partRenderers = [];
/** @type {Set<(session: object | null) => void>} */
const sessionListeners = new Set();
/** @type {Set<() => void>} called after every plugin sync (start, stop, reload) */
const serviceListeners = new Set();
let currentSessionSnapshot = null;

export const getCommands = () => commands;

/** @type {((text: string) => Promise<void>) | null} set by the chat view */
let chatSender = null;
export function setChatSender(fn) {
    chatSender = fn;
}
export const getPlugins = () => infos;

/** @type {() => object} set by the chat view: what api.core.state() returns */
let appState = () => ({});
const stateListeners = new Set();
export function setAppState(fn) {
    appState = fn;
}

/** Called by the chat view whenever something in appState changed. */
export function notifyState() {
    if (stateListeners.size === 0) return;
    const state = appState();
    for (const cb of stateListeners) {
        try {
            cb(state);
        } catch (e) {
            console.error("[plugins] state listener failed", e);
        }
    }
}

// Plugins often change several parts at once; draw the result once.
let renderQueued = false;
onPartChange((p) => {
    if (p.kind !== "view" || renderQueued) return;
    renderQueued = true;
    queueMicrotask(() => {
        renderQueued = false;
        rerender();
    });
});

// Kept as elements: a plugin may move or replace the regions around them.
const SLOTS = {
    left: document.getElementById("topbar-left"),
    right: document.getElementById("topbar-right"),
    composer: document.getElementById("composer-bar"),
};

/** Called by main.js whenever the active session changes or a run finishes. */
export function notifySessionChange(session) {
    currentSessionSnapshot = session;
    for (const cb of sessionListeners) {
        try {
            cb(session);
        } catch (e) {
            console.error("[plugins] session listener failed", e);
        }
    }
}

/** Render a message part using a plugin-registered renderer if available. */
export function renderPluginPart(part, message) {
    for (let i = partRenderers.length - 1; i >= 0; i--) {
        const r = partRenderers[i];
        if (r.type !== part.type && r.type !== "*") continue;
        try {
            const el = r.fn(part, message);
            if (el) return el;
        } catch (e) {
            console.error(`[plugin ${r.pluginId}] part renderer failed`, e);
        }
    }
    return null;
}

/** Called by the chat view for each rendered message. */
export function decorateMessage(el, message) {
    for (const d of decorators) {
        try {
            d.fn(el, message);
        } catch (e) {
            console.error(`[plugin ${d.pluginId}] decorate failed`, e);
        }
    }
}

export function initPlugins({onChange, onSync}) {
    rerender = onChange;
    synced = onSync;
    Events.On("plugins:changed", () => sync());
    return sync();
}

/** Serialised so rapid change events never interleave loads. */
export function sync() {
    chain = chain.then(doSync).catch((e) => console.error("plugin sync failed", e));
    return chain;
}

async function doSync() {
    infos = (await PluginSvc.List()) ?? [];
    commands = (await PluginSvc.Commands()) ?? [];

    const active = new Map(infos.filter((i) => i.state === "running" && i.manifest.ui).map((i) => [i.manifest.id, i]));
    for (const id of [...loaded.keys()]) {
        if (!active.has(id) || loaded.get(id).rev !== active.get(id).rev) unload(id);
    }
    for (const [id, info] of active) {
        if (!loaded.has(id)) await load(info);
    }
    setPluginInfos(infos);
    await refreshTopics(infos);
    refreshHub(infos);
    rerender();
    await synced();
    for (const cb of serviceListeners) {
        try {
            cb();
        } catch (e) {
            console.error("[plugins] services listener failed", e);
        }
    }
}

function unload(id) {
    const entry = loaded.get(id);
    loaded.delete(id);
    decorators = decorators.filter((d) => d.pluginId !== id);
    partRenderers = partRenderers.filter((r) => r.pluginId !== id);
    for (const d of entry.disposers.reverse()) {
        try {
            d();
        } catch (e) {
            console.error(`[plugin ${id}] dispose failed`, e);
        }
    }
}

async function load(info) {
    const id = info.manifest.id;
    const entry = {rev: info.rev, disposers: []};
    loaded.set(id, entry);
    try {
        const url = `/plugins/${id}/ui/${info.manifest.ui.entry.replace(/^ui\//, "")}?v=${info.rev}`;
        const mod = await import(/* @vite-ignore */ url);
        const cleanup = await mod.activate?.(makeApi(info, entry));
        if (typeof cleanup === "function") entry.disposers.push(cleanup);
    } catch (e) {
        console.error(`[plugin ${id}] failed to activate`, e);
        unload(id);
    }
}

function makeApi(info, entry) {
    const id = info.manifest.id;
    const key = (k) => `plugin.${id}.${k}`;
    const all = () => pluginSettings(infos.find((i) => i.manifest.id === id) ?? info);
    const op = (name, params) => operation(name, params, id);
    return {
        id,
        /**
         * Core itself. Whatever core does or shows, a plugin can do or show instead:
         *   parts()                       every part of the interface: {name, kind, description, overrides}
         *   override(name, fn)            wrap or replace one; fn(next, ...args), where next is core's own
         *                                 (or the next plugin's). For a region: fn(next, root, ctx) => cleanup
         *   call(name, ...args)           run an action or view, e.g. call("chat.open", id)
         *   operation(name, params)       a core operation, e.g. operation("sessions.list")
         *   state() / onState(cb)         what the app shows now: projects, sessions, session, tab, ...
         * To override an operation for every caller, name it under "overrides" in plugin.json.
         */
        core: {
            parts: listParts,
            override(name, fn) {
                const off = override(id, name, fn);
                entry.disposers.push(off);
                return off;
            },
            call: (name, ...args) => callPart(id, name, args),
            operation: op,
            state: () => appState(),
            onState(cb) {
                stateListeners.add(cb);
                const off = () => stateListeners.delete(cb);
                entry.disposers.push(off);
                return off;
            },
        },
        /** Add an element to the top bar. side: "left" | "right". */
        topbar: {
            add(el, {side = "right", order = 0} = {}) {
                const slot = SLOTS[side] ?? SLOTS.right;
                el.dataset.order = String(order);
                slot.append(el);
                [...slot.children].sort((a, b) => Number(a.dataset.order ?? 0) - Number(b.dataset.order ?? 0)).forEach((c) => slot.append(c));
                const remove = () => el.remove();
                entry.disposers.push(remove);
                return remove;
            },
        },
        /** Add a compact control to the bar beneath the composer. */
        composer: {
            add(el, {order = 0} = {}) {
                const slot = SLOTS.composer;
                el.dataset.order = String(order);
                slot.append(el);
                [...slot.children].sort((a, b) => Number(a.dataset.order ?? 0) - Number(b.dataset.order ?? 0)).forEach((c) => slot.append(c));
                const remove = () => el.remove();
                entry.disposers.push(remove);
                return remove;
            },
        },
        /** Observe the currently open chat session. */
        chat: {
            getSession: () => currentSessionSnapshot,
            /**
             * Send text in the open chat as if the user typed it (it shows as their message
             * and runs on the tab's agent). Rejects when no chat is open or a reply is running.
             */
            send: (text) => (chatSender ? chatSender(text) : Promise.reject(new Error("chat view not ready"))),
            /** cb(event) for every step of every reply: run.started, part.added, part.delta, part.updated, run.finished. */
            onEvent(cb) {
                const off = Events.On("chat:event", (ev) => cb(Array.isArray(ev?.data) ? ev.data[0] : (ev?.data ?? ev)));
                entry.disposers.push(off);
                return off;
            },
            onSessionChange(cb) {
                sessionListeners.add(cb);
                const off = () => sessionListeners.delete(cb);
                entry.disposers.push(off);
                return off;
            },
        },
        /** Settings declared in plugin.json (`contributes.settings`). */
        settings: {
            all,
            /** A declared setting (stored value or default), or any other key this plugin stored. */
            get: (k) => {
                const declared = all();
                return k in declared ? declared[k] : getSetting(key(k));
            },
            set: (k, v) => setSetting(key(k), v),
            /** cb(allSettings) fires after any of this plugin's settings change. */
            onChange(cb) {
                const off = onSettingChange((changed) => {
                    if (changed === "*" || changed.startsWith(`plugin.${id}.`)) cb(all());
                });
                entry.disposers.push(off);
                return off;
            },
            /** Add a page to Settings: {id?, label, subtitle?, order?, render(container)}. An id of core's replaces that page. */
            addPage(sec) {
                const off = registerSettingsSection({group: "Plugins", ...sec, id: sec.id || id, order: sec.order ?? 200});
                entry.disposers.push(off);
                return off;
            },
        },
        messages: {
            /** fn(messageElement, message) may append UI to each rendered message. */
            decorate(fn) {
                decorators.push({pluginId: id, fn});
                rerender();
                entry.disposers.push(rerender);
            },
            /** fn(part, message) -> HTMLElement renders a message part of `partType` (or "*"). */
            registerRenderer(partType, fn) {
                partRenderers.push({pluginId: id, type: partType, fn});
                rerender();
                entry.disposers.push(rerender);
            },
        },
        /** Register a collapsible/toggleable section in the right-side Inspector panel. */
        inspector: {
            addSection(def) {
                const off = registerInspectorSection(id, def, info.manifest.name);
                entry.disposers.push(off);
                return off;
            },
        },
        /**
         * Register a full-window mode: {id, label, description?, order?, activate(root, ctx)}.
         * `activate` owns the whole workspace root and returns a cleanup function.
         */
        modes: {
            register(def) {
                const off = registerMode({...def, pluginId: id});
                entry.disposers.push(off);
                return off;
            },
        },
        /** Core DOM builders and renderers a plugin UI (or a mode) may reuse. */
        ui: MODE_UI,
        /** Ask the chat view to re-render (e.g. after a setting changed). */
        requestRender: () => rerender(),
        /**
         * Subscribe to events this plugin's backend emits with `host.Notify("ui.emit", ...)`.
         * cb(data) fires for `name` only; removed automatically on reload/unload.
         */
        events: {
            /** {plugin} listens to another plugin's backend events instead of this plugin's. */
            on(name, cb, {plugin = id} = {}) {
                const off = Events.On("plugin:event", (ev) => {
                    const msg = ev?.data ?? ev;
                    if (msg?.pluginId !== plugin || msg?.name !== name) return;
                    try {
                        cb(msg.data);
                    } catch (e) {
                        console.error(`[plugin ${id}] event ${name} handler failed`, e);
                    }
                });
                entry.disposers.push(off);
                return off;
            },
        },
        /** Lightweight per-plugin persistent JSON store (backed by plugin-data/<id>/state.json). */
        storage: {
            get: (k) => op("state.get", {key: k}),
            set: (k, v) => op("state.set", {key: k, value: v}),
            delete: (k) => op("state.set", {key: k, value: null}),
        },
        /** Call a method on this plugin's own backend process. */
        call: (method, params) => PluginSvc.Call(id, method, params),
        /**
         * Reach other plugins' services, resolved like a backend's service.call.
         * call(target, method, params): target is an interface name (its selected provider)
         * or {pluginId} / {interface, pluginId}. A cardinality-many service needs a pluginId.
         */
        services: {
            /** Running providers of an interface: [{pluginId, name, default, description, version}]. */
            list: async (iface) => (await op("service.list", {interface: iface})) ?? [],
            /** The selected provider of a cardinality-one service, or "". */
            active: async (iface) => (await op("service.active", {interface: iface})) || "",
            call(target, method, params = {}) {
                const t = typeof target === "string" ? {interface: target} : (target ?? {});
                return op("service.call", {interface: t.interface, pluginId: t.pluginId, method, params});
            },
            /** Make pluginId the selected provider of a cardinality-one service. */
            select: (iface, pluginId) => op("service.select", {interface: iface, pluginId}),
            /** cb() when providers may have changed: plugins started, stopped, reloaded, a provider
             *  was selected, or a plugin's settings changed. */
            onChange(cb) {
                serviceListeners.add(cb);
                const offSettings = onSettingChange((changed) => {
                    if (changed === "*" || changed.startsWith("role.") || changed.startsWith("plugin.")) cb();
                });
                const off = () => {
                    serviceListeners.delete(cb);
                    offSettings();
                };
                entry.disposers.push(off);
                return off;
            },
        },
    };
}
