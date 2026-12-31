// Lightweight workspace view switcher ("chat" | "settings" | "plugins").
// Keeps the chat DOM mounted while hidden so scroll position and draft input survive.

import {action} from "./parts.js";

const views = new Map();
let current = "chat";
const listeners = new Set();

export const currentView = () => current;

/**
 * @param {string} name
 * @param {{el?: HTMLElement | null, onOpen?: (...args: any[]) => void, onClose?: () => void}} def
 */
export function registerView(name, def) {
    views.set(name, def);
}

export function onViewChange(cb) {
    listeners.add(cb);
    return () => listeners.delete(cb);
}

export const showView = action("view.show", "Switch between chat, settings, and plugins", (name, ...args) => {
    const prev = current;
    if (prev !== name) {
        views.get(prev)?.onClose?.();
        const prevEl = views.get(prev)?.el;
        if (prevEl) prevEl.hidden = true;
    }

    current = name;
    const app = document.getElementById("app");
    if (app) app.dataset.view = name;

    const next = views.get(name);
    if (next?.el) next.el.hidden = false;
    next?.onOpen?.(...args);

    for (const cb of listeners) cb(name, prev);
});

export function toggleView(name, ...args) {
    if (current === name) showView("chat");
    else showView(name, ...args);
}

export function backToChat() {
    if (current !== "chat") showView("chat");
}
