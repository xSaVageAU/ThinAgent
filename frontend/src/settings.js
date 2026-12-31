import {Events} from "@wailsio/runtime";
import {operation} from "./operation.js";
import {action, view} from "./parts.js";
import {backToChat, currentView, registerView, showView, toggleView} from "./views.js";
import {backButton, el, field, seg, slider} from "./widgets.js";

// Stored settings, the appearance they control, and the Settings page: a list of
// pages by topic. This file has the Appearance page; agents.js adds Agents, and
// topics.js the pages that show the plugins behind each topic.
// Everything is kept as flat dotted keys:
//   appearance.<key>        how the app looks
//   agents.<key>            the user's agents and defaults
//   plugin.<id>.<key>       a plugin's own settings

export const THEMES = [
    {id: "dusk", label: "Dusk"},
    {id: "graphite", label: "Graphite"},
    {id: "midnight", label: "Midnight"},
    {id: "nord", label: "Nord"},
    {id: "solarized-dark", label: "Solarized Dark"},
    {id: "paper", label: "Paper"},
    {id: "light", label: "Light"},
];

export const ACCENTS = [
    {id: "blue", rgb: "124, 156, 255"},
    {id: "teal", rgb: "74, 190, 176"},
    {id: "green", rgb: "112, 190, 120"},
    {id: "amber", rgb: "230, 168, 70"},
    {id: "violet", rgb: "168, 132, 240"},
    {id: "rose", rgb: "232, 116, 150"},
];

const DEFAULTS = {theme: "dusk", accent: "blue", density: "compact", sidebarWidth: 224, fontSize: 14.5, workStyle: "interleaved"};
const PREFIX = "appearance.";

let raw = {}; // every stored key
let values = {...DEFAULTS};
let pluginThemes = []; // {id: "plugin:<pid>:<tid>", label, dark, vars}
const listeners = new Set(); // (key, value) => void, for non-appearance keys

/**
 * @typedef {{id: string, label: string, subtitle?: string, group?: string, order?: number,
 *            render: (container: HTMLElement) => void}} Section
 */
/** @type {Section[]} in the order they were added; of two with one id, the later shows */
const sections = [];
let activeSection = "appearance";

// ----- Generic access (also used by the plugin API) ---------------------------

export const getSetting = (key) => raw[key];

const store = (key, value) => operation("settings.put", {key, value}).catch(console.error);

export function setSetting(key, value) {
    raw[key] = value;
    store(key, value);
    for (const cb of listeners) cb(key, value);
}

export function onSettingChange(cb) {
    listeners.add(cb);
    return () => listeners.delete(cb);
}

/** Effective values of a plugin's declared settings (stored value or default). */
export function pluginSettings(info) {
    const out = {};
    for (const s of info.manifest.contributes?.settings ?? []) {
        const v = raw[`plugin.${info.manifest.id}.${s.key}`];
        out[s.key] = v === undefined ? s.default : v;
    }
    return out;
}

// ----- Pages -----------------------------------------------------------------

/** Add a page. One with an id already in use takes its place until removed. */
export function registerSettingsSection(section) {
    sections.push(section);
    if (currentView() === "settings") render();
    return () => {
        const i = sections.indexOf(section);
        if (i >= 0) sections.splice(i, 1);
        if (currentView() === "settings") render();
    };
}

/** The pages to show, sorted. */
const pages = view("settings.pages", "Which settings pages there are", () => {
    const byId = new Map();
    for (const s of sections) byId.set(s.id, s);
    return [...byId.values()].sort((a, b) => (a.order ?? 100) - (b.order ?? 100));
});

// ----- Plugin registries -----------------------------------------------------

export function setPluginInfos(infos) {
    const themes = [];
    for (const i of infos) {
        if (i.state !== "running") continue;
        for (const t of i.manifest.contributes?.themes ?? []) {
            themes.push({id: `plugin:${i.manifest.id}:${t.id}`, label: t.label, dark: t.dark, vars: t.vars ?? {}});
        }
    }
    pluginThemes = themes;
    apply(values);
    if (currentView() === "settings") render();
}

// ----- Applying appearance ---------------------------------------------------

let appliedVars = [];

const apply = action("appearance.apply", "Put the theme, colours, and sizes in effect; gets the values", () => {
    const root = document.documentElement;
    for (const k of appliedVars) root.style.removeProperty(k);
    appliedVars = [];
    root.style.removeProperty("color-scheme");

    const pt = pluginThemes.find((t) => t.id === values.theme);
    if (pt) {
        root.dataset.theme = "plugin";
        for (const [k, v] of Object.entries(pt.vars)) {
            root.style.setProperty(`--${k}`, v);
            appliedVars.push(`--${k}`);
        }
        root.style.colorScheme = pt.dark ? "dark" : "light";
    } else {
        // Unknown theme (e.g. its plugin is gone) falls back to the default without forgetting the choice.
        root.dataset.theme = THEMES.some((t) => t.id === values.theme) ? values.theme : "dusk";
    }

    const accent = ACCENTS.find((a) => a.id === values.accent) ?? ACCENTS[0];
    root.style.setProperty("--accent-rgb", accent.rgb);
    root.style.setProperty("--on-accent", "#14161c");
    root.style.setProperty("--sidebar-w", `${values.sidebarWidth}px`);
    root.style.setProperty("--row-pad", values.density === "compact" ? "6px" : "10px");
    root.style.setProperty("--font-size", `${values.fontSize}px`);
});

function setAppearance(key, value) {
    values[key] = value;
    raw[PREFIX + key] = value;
    apply(values);
    store(PREFIX + key, value);
    for (const cb of listeners) cb(PREFIX + key, value);
}

// ----- Built-in Appearance section -------------------------------------------

function renderAppearance(container) {
    const themes = [...THEMES, ...pluginThemes];

    const sw = el("div", {className: "swatches"});
    for (const a of ACCENTS) {
        const b = el("button", {
            type: "button",
            className: "swatch" + (a.id === values.accent ? " on" : ""),
            title: a.id,
            ariaLabel: a.id,
        });
        b.style.setProperty("--c", `rgb(${a.rgb})`);
        b.addEventListener("click", () => {
            setAppearance("accent", a.id);
            for (const x of sw.children) x.classList.toggle("on", x === b);
        });
        sw.append(b);
    }

    const colourCard = el("div", {className: "settings-card"},
        field("Theme", seg(themes, values.theme, (v) => setAppearance("theme", v))),
        field("Accent colour", sw),
    );

    let widthOut;
    const widthField = field(
        "Sidebar width",
        slider(180, 340, 2, values.sidebarWidth, (v) => {
            widthOut.textContent = `${v} px`;
            setAppearance("sidebarWidth", v);
        }),
        `${values.sidebarWidth} px`,
    );
    widthOut = widthField.querySelector(".label span");

    let sizeOut;
    const sizeField = field(
        "Text size",
        slider(12.5, 18, 0.5, values.fontSize, (v) => {
            sizeOut.textContent = `${v} px`;
            setAppearance("fontSize", v);
        }),
        `${values.fontSize} px`,
    );
    sizeOut = sizeField.querySelector(".label span");

    const layoutCard = el("div", {className: "settings-card"},
        field("Agent work display", seg(
            [
                {id: "interleaved", label: "Interleaved"},
                {id: "drawer", label: "Drawer"},
                {id: "expanded", label: "Expanded"},
            ],
            values.workStyle,
            (v) => setAppearance("workStyle", v),
        ), undefined, "Interleaved groups tool batches between text (Claude style). Drawer collapses all work when done (Antigravity style). Expanded shows every step inline."),
        field("Chat list density", seg(
            [{id: "compact", label: "Compact"}, {id: "comfortable", label: "Comfortable"}],
            values.density,
            (v) => setAppearance("density", v),
        )),
        widthField,
        sizeField,
    );

    container.append(
        el("div", {className: "settings-group"}, el("div", {className: "section-title", textContent: "Theme & colour"}), colourCard),
        el("div", {className: "settings-group"}, el("div", {className: "section-title", textContent: "Layout & typography"}), layoutCard),
    );
}

registerSettingsSection({
    id: "appearance",
    label: "Appearance",
    subtitle: "Theme, accent colour, density, and text size.",
    order: 0,
    render: renderAppearance,
});

// ----- The Settings page -----------------------------------------------------

const page = document.getElementById("settings-page");

/** True while the user types on the page: drawing it again would take the text away. */
const typing = () => page.contains(document.activeElement) &&
    document.activeElement.matches("textarea, select, input:not([type=checkbox], [type=range])");

const drawSection = view("settings.section", "The contents of a settings page", (section, container) => section.render(container));

const drawPage = view("settings.page", "The whole Settings page", (root, list, current, open) => {
    const nav = el("nav", {className: "page-nav", ariaLabel: "Settings pages"});
    let group;
    for (const s of list) {
        if (s.group && s.group !== group) nav.append(el("div", {className: "page-nav-group", textContent: s.group}));
        group = s.group;
        nav.append(el("button", {
            type: "button",
            className: "page-nav-item" + (s === current ? " on" : ""),
            textContent: s.label,
            onclick: () => open(s.id),
        }));
    }
    const inner = el("div", {className: "page-inner"});
    if (current) {
        const head = el("div", {className: "page-head"}, el("h1", {className: "page-title", textContent: current.label}));
        if (current.subtitle) head.append(el("p", {className: "page-subtitle", textContent: current.subtitle}));
        inner.append(head);
        drawSection(current, inner);
    }
    root.append(
        el("aside", {className: "page-rail"},
            el("div", {className: "page-rail-head"}, backButton(backToChat)),
            el("div", {className: "page-rail-title", textContent: "Settings"}),
            el("div", {className: "page-rail-body"}, nav)),
        el("div", {className: "page-main"}, inner),
    );
});

let drawn = ""; // the page last drawn, to keep its scroll position

function render() {
    if (typing()) return;
    const list = pages();
    const current = list.find((s) => s.id === activeSection) ?? list[0];
    activeSection = current?.id ?? "";
    const top = drawn === activeSection ? page.querySelector(".page-main")?.scrollTop : 0;
    page.replaceChildren();
    drawPage(page, list, current, (id) => {
        activeSection = id;
        document.activeElement?.blur();
        render();
    });
    drawn = activeSection;
    const main = page.querySelector(".page-main");
    if (main && top) main.scrollTop = top;
}

/** Draw the page again, for pages whose contents arrived or changed. */
export function redrawSettings(sectionId) {
    if (currentView() === "settings" && (!sectionId || sectionId === activeSection)) render();
}

export async function reloadSettings() {
    try {
        raw = (await operation("settings.all")) ?? {};
        values = {...DEFAULTS};
        for (const k of Object.keys(DEFAULTS)) if (raw[PREFIX + k] !== undefined) values[k] = raw[PREFIX + k];
        const legacyTheme = String(values.theme || "").match(/^plugin:hearth\.themes-extra:(.+)$/);
        if (legacyTheme && THEMES.some((t) => t.id === legacyTheme[1])) {
            values.theme = legacyTheme[1];
            raw[PREFIX + "theme"] = values.theme;
            store(PREFIX + "theme", values.theme);
        }
        // Legacy (2026-12-10): the model picker moved from core into the core.model-picker
        // plugin; carry its saved filters and favorites over once.
        for (const k of ["sort", "category", "provider", "favorites"]) {
            const from = raw[`models.${k}`];
            const to = `plugin.core.model-picker.${k}`;
            if (from !== undefined && from !== null && raw[to] === undefined) {
                raw[to] = from;
                store(to, from);
            }
        }
    } catch (e) {
        console.error(e);
    }
    apply(values);
    for (const cb of listeners) cb("*", raw);
    if (currentView() === "settings") render();
}

export async function init() {
    await reloadSettings();
    Events.On("settings:changed", () => reloadSettings());

    registerView("settings", {
        el: page,
        onOpen: (sectionId) => {
            if (sectionId) activeSection = sectionId;
            render();
        },
    });
}

export function openSettings(sectionId) {
    showView("settings", sectionId);
}

export function toggleSettings() {
    toggleView("settings");
}
