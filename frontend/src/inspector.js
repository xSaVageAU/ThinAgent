import {action, region, view} from "./parts.js";
import {getSetting, setSetting} from "./settings.js";

// Right-side Inspector panel: plugin-extensible section registry with per-section visibility toggles.

const CUSTOMIZE_ICON =
    '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true">' +
    '<path d="M4 6h16M4 12h16M4 18h16"/><circle cx="9" cy="6" r="2" fill="currentColor"/><circle cx="15" cy="12" r="2" fill="currentColor"/><circle cx="11" cy="18" r="2" fill="currentColor"/></svg>';

/** @type {{key: string, pluginId: string, pluginName: string, id: string, title: string, order: number, render: (el: HTMLElement, ctx: object) => void}[]} */
let sections = [];
let getContext = () => ({});
let isOpen = true;
let showCustomize = false;

// Core's version of the inspector region draws into its own element, so a plugin
// can replace the region without core painting over it.
const panel = document.getElementById("inspector");
const content = document.createElement("div");
content.className = "inspector-content";
panel.append(content);
region("inspector", "The side panel on the right", panel);
const toggleBtn = document.getElementById("toggle-inspector");

/** The sections to show, in order. */
const sectionsToShow = view("inspector.sections", "Which side panel sections show, and in what order", (list) => list);

function hiddenSet() {
    const raw = getSetting("inspector.hidden");
    return new Set(Array.isArray(raw) ? raw : []);
}

function toggleSectionVisible(key, visible) {
    const set = hiddenSet();
    if (visible) set.delete(key);
    else set.add(key);
    setSetting("inspector.hidden", [...set]);
    renderInspector();
}

export function registerInspectorSection(pluginId, {id, title, order = 0, render}, pluginName = pluginId) {
    const key = `${pluginId}:${id}`;
    sections = sections.filter((s) => s.key !== key);
    sections.push({key, pluginId, pluginName, id, title, order, render});
    sections.sort((a, b) => a.order - b.order || a.title.localeCompare(b.title));
    renderInspector();
    return () => {
        sections = sections.filter((s) => s.key !== key);
        renderInspector();
    };
}

export function initInspector({contextProvider}) {
    getContext = contextProvider;
    isOpen = getSetting("inspector.open") !== false;
    syncOpenState();
    renderInspector();
}

export function isInspectorOpen() {
    return isOpen;
}

export const toggleInspector = action("inspector.toggle", "Show or hide the side panel", (force) => {
    isOpen = typeof force === "boolean" ? force : !isOpen;
    setSetting("inspector.open", isOpen);
    syncOpenState();
    if (isOpen) renderInspector();
});

function syncOpenState() {
    const btn = toggleBtn;
    const app = document.getElementById("app");
    if (app) app.classList.toggle("inspector-open", isOpen);
    panel.hidden = !isOpen;
    if (btn) {
        btn.classList.toggle("active", isOpen);
        btn.setAttribute("aria-pressed", String(isOpen));
    }
}

export function renderInspector() {
    const root = content;
    if (!isOpen) return;
    root.replaceChildren();

    const body = document.createElement("div");
    body.className = "inspector-body";

    // Header with customize button
    const head = document.createElement("div");
    head.className = "bar inspector-head";
    const title = document.createElement("span");
    title.className = "sidebar-label";
    title.textContent = "Inspector";

    const custBtn = document.createElement("button");
    custBtn.type = "button";
    custBtn.className = "icon-btn" + (showCustomize ? " active" : "");
    custBtn.title = "Customize inspector sections";
    custBtn.setAttribute("aria-label", "Customize inspector sections");
    custBtn.setAttribute("aria-pressed", String(showCustomize));
    custBtn.innerHTML = CUSTOMIZE_ICON;
    custBtn.addEventListener("click", () => {
        showCustomize = !showCustomize;
        renderInspector();
    });

    head.append(title, custBtn);
    body.append(head);

    const hidden = hiddenSet();

    // Optional inline section visibility toggles
    if (showCustomize) {
        const cust = document.createElement("div");
        cust.className = "inspector-customize";
        const heading = document.createElement("div");
        heading.className = "inspector-cust-title";
        heading.textContent = "Visible sections";
        cust.append(heading);

        if (sections.length === 0) {
            const none = document.createElement("div");
            none.className = "inspector-empty";
            none.textContent = "No sections registered.";
            cust.append(none);
        } else {
            const groups = new Map();
            for (const s of sections) {
                if (!groups.has(s.pluginId)) groups.set(s.pluginId, {name: s.pluginName || s.pluginId, items: []});
                groups.get(s.pluginId).items.push(s);
            }
            let first = true;
            for (const {name, items} of groups.values()) {
                const groupHead = document.createElement("div");
                groupHead.className = "inspector-cust-group" + (first ? " first" : "");
                groupHead.textContent = name;
                cust.append(groupHead);
                first = false;
                for (const s of items) {
                    const row = document.createElement("label");
                    row.className = "inspector-toggle-row";
                    const cb = document.createElement("input");
                    cb.type = "checkbox";
                    cb.checked = !hidden.has(s.key);
                    cb.addEventListener("change", () => toggleSectionVisible(s.key, cb.checked));
                    const label = document.createElement("span");
                    label.textContent = s.title;
                    row.append(cb, label);
                    cust.append(row);
                }
            }
        }
        body.append(cust);
    }

    const scroll = document.createElement("div");
    scroll.className = "inspector-scroll";
    const ctx = getContext();

    let rendered = 0;
    for (const s of sectionsToShow([...sections])) {
        if (hidden.has(s.key)) continue;
        const sec = document.createElement("section");
        sec.className = "inspector-section";
        sec.dataset.section = s.key;

        const secHead = document.createElement("div");
        secHead.className = "inspector-section-title";
        secHead.textContent = s.title;

        const secBody = document.createElement("div");
        secBody.className = "inspector-section-body";
        try {
            s.render(secBody, ctx);
        } catch (e) {
            console.error(`[inspector ${s.key}] render failed`, e);
        }

        if (secBody.childElementCount === 0 && !secBody.textContent.trim()) {
            continue;
        }
        sec.append(secHead, secBody);
        scroll.append(sec);
        rendered++;
    }

    if (rendered === 0) {
        const empty = document.createElement("div");
        empty.className = "inspector-empty";
        empty.textContent = sections.length
            ? "All sections hidden. Click the sliders icon above to enable them."
            : "No inspector sections available.";
        scroll.append(empty);
    }

    body.append(scroll);
    root.append(body);
}
