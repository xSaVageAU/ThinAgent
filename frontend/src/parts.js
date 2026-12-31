// Parts: everything the interface is made of has a name here, and a plugin can
// wrap or replace each one (api.core.override). Three kinds share one registry:
//
//   region  an area of the window, e.g. "sidebar"
//           override: (next, root, ctx) => cleanup?      next(root) shows core's own there
//   view    a function that builds or describes something, e.g. "chat.toolCard"
//           override: (next, ...args) => result          next(...args) is core's result
//   action  something the app does, e.g. "chat.send"
//           override: like view
//
// The newest override runs first, and next() goes to the one below it, down to
// core. An override that throws is logged and skipped, so a broken plugin costs
// its own change and nothing else.

/** @typedef {{name: string, description: string, kind: string, fn: Function, el?: HTMLElement, core?: HTMLElement,
 *             mounted?: () => void, overrides: {pluginId: string, fn: Function}[]}} Part */

/** @type {Map<string, Part>} */
const parts = new Map();
const listeners = new Set();

/** cb(part) after a part's overrides change. */
export function onPartChange(cb) {
    listeners.add(cb);
    return () => listeners.delete(cb);
}

function invoke(p, level, args) {
    if (level < 0) return p.fn(...args);
    const {fn, pluginId} = p.overrides[level];
    let below;
    const next = (...changed) => {
        below = {result: invoke(p, level - 1, changed.length ? changed : args)};
        return below.result;
    };
    try {
        return fn(next, ...args);
    } catch (e) {
        console.error(`[plugin ${pluginId}] override of ${p.name} failed`, e);
        // Never do the thing twice: next() may already have run.
        return below ? below.result : next();
    }
}

function define(kind, name, description, fn) {
    if (parts.has(name)) throw new Error(`part ${name} is already defined`);
    const p = {name, description, kind, fn, overrides: []};
    parts.set(name, p);
    return p;
}

/** Name a function that builds or describes something. Call the returned function instead of fn. */
export function view(name, description, fn) {
    const p = define("view", name, description, fn);
    return (...args) => invoke(p, p.overrides.length - 1, args);
}

/** Name something the app does. */
export function action(name, description, fn) {
    const p = define("action", name, description, fn);
    return (...args) => invoke(p, p.overrides.length - 1, args);
}

/**
 * Name an area of the window. Its present children become core's version of it:
 * they stay in the document, hidden, while a plugin shows its own instead, so
 * core code can keep updating them.
 */
export function region(name, description, el) {
    const p = define("region", name, description, null);
    p.el = el;
    p.core = document.createElement("div");
    p.core.className = "region-core";
    p.core.append(...el.childNodes);
    el.append(p.core);
}

function mountRegion(p) {
    p.mounted?.();
    const cleanups = [];
    const roots = [];
    const show = (level, target) => {
        if (level < 0) {
            p.core.hidden = false;
            target.append(p.core);
            return;
        }
        const {fn, pluginId} = p.overrides[level];
        const root = document.createElement("div");
        root.className = "region-plugin";
        root.dataset.plugin = pluginId;
        target.append(root);
        roots.push(root);
        try {
            const cleanup = fn((into = root) => show(level - 1, into), root, {name: p.name, element: p.el});
            if (typeof cleanup === "function") cleanups.push([pluginId, cleanup]);
        } catch (e) {
            console.error(`[plugin ${pluginId}] override of ${p.name} failed`, e);
            p.el.append(p.core); // it may sit inside root
            root.remove();
            show(level - 1, target);
        }
    };
    p.mounted = () => {
        for (const [pluginId, cleanup] of cleanups.reverse()) {
            try {
                cleanup();
            } catch (e) {
                console.error(`[plugin ${pluginId}] cleanup of ${p.name} failed`, e);
            }
        }
        p.el.append(p.core);
        for (const r of roots) r.remove();
        p.mounted = undefined;
    };
    p.core.hidden = p.overrides.length > 0;
    show(p.overrides.length - 1, p.el);
}

/** Put a plugin's version of a part in place. Returns a function that takes it out again. */
export function override(pluginId, name, fn) {
    const p = parts.get(name);
    if (!p) throw new Error(`core has no part named "${name}"; api.core.parts() lists them`);
    if (typeof fn !== "function") throw new Error(`override of ${name} needs a function`);
    const entry = {pluginId, fn};
    p.overrides.push(entry);
    changed(p);
    return () => {
        const i = p.overrides.indexOf(entry);
        if (i < 0) return;
        p.overrides.splice(i, 1);
        changed(p);
    };
}

function changed(p) {
    if (p.kind === "region") mountRegion(p);
    for (const cb of listeners) cb(p);
}

/**
 * Run a view or action by name. For a plugin that overrides it, the call starts
 * after that plugin, as it does for operations on the backend.
 */
export function callPart(pluginId, name, args) {
    const p = parts.get(name);
    if (!p || p.kind === "region") throw new Error(`core has no view or action named "${name}"`);
    const own = p.overrides.findIndex((o) => o.pluginId === pluginId);
    return invoke(p, (own >= 0 ? own : p.overrides.length) - 1, args);
}

/** Every part, with the plugins that changed it. */
export function listParts() {
    return [...parts.values()]
        .map((p) => ({name: p.name, kind: p.kind, description: p.description, overrides: p.overrides.map((o) => o.pluginId)}))
        .sort((a, b) => a.name.localeCompare(b.name));
}
