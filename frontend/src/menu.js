import {Browser} from "@wailsio/runtime";
import {view} from "./parts.js";
import * as Info from "../bindings/github.com/thinagent-project/thinagent/internal/appinfo/service.js";

// App menu (the "ThinAgent" label in the top bar) and the About dialog.

const btn = document.getElementById("app-menu-btn");
const menu = document.getElementById("app-menu");
const modesBtn = document.getElementById("modes-menu-btn");
const modesMenu = document.getElementById("modes-menu");
const about = document.getElementById("about");

/** Submenus inside the app menu ("Modes", "Top bar buttons"). */
const SUBMENUS = [
    {wrap: document.getElementById("topbar-submenu-wrap"), btn: document.getElementById("topbar-submenu-btn"), menu: document.getElementById("topbar-submenu")},
    {wrap: document.getElementById("mode-submenu-wrap"), btn: document.getElementById("mode-submenu-btn"), menu: document.getElementById("mode-submenu")},
].filter((s) => s.wrap && s.btn && s.menu);
const topbarSubmenu = SUBMENUS.find((s) => s.menu.id === "topbar-submenu");

function setSubmenu(entry, open) {
    entry.menu.hidden = !open;
    entry.btn.setAttribute("aria-expanded", String(open));
}

function closeSubmenus(except) {
    for (const entry of SUBMENUS) {
        if (entry !== except) setSubmenu(entry, false);
    }
}

function setMenu(open) {
    menu.hidden = !open;
    btn.setAttribute("aria-expanded", String(open));
    if (!open) closeSubmenus();
}

/** Top bar "Modes" dropdown, independent of the app menu. */
function setModesMenu(open) {
    if (!modesBtn || !modesMenu) return;
    modesMenu.hidden = !open;
    modesBtn.setAttribute("aria-expanded", String(open));
}

/** Update checkbox states in the "Top bar buttons" submenu. */
export function syncTopbarMenu(visibility) {
    if (!topbarSubmenu) return;
    for (const item of topbarSubmenu.menu.querySelectorAll("[data-topbar-toggle]")) {
        const key = item.dataset.topbarToggle;
        item.setAttribute("aria-checked", String(visibility[key] !== false));
    }
}

/**
 * @param {Record<string, () => void>} actions keyed by data-action
 * @param {{onToggleTopbar?: (id: string) => void}} [opts]
 */
export function initMenu(actions, opts = {}) {
    btn.addEventListener("click", (e) => {
        e.stopPropagation();
        setModesMenu(false);
        setMenu(menu.hidden);
    });
    modesBtn?.addEventListener("click", (e) => {
        e.stopPropagation();
        setMenu(false);
        setModesMenu(modesMenu.hidden);
    });
    menu.addEventListener("click", (e) => {
        const toggle = e.target.closest("[data-topbar-toggle]");
        if (toggle) {
            e.stopPropagation();
            opts.onToggleTopbar?.(toggle.dataset.topbarToggle);
            return;
        }
        const trigger = e.target.closest(".submenu-trigger");
        if (trigger) {
            e.stopPropagation();
            const entry = SUBMENUS.find((s) => s.btn === trigger);
            if (entry) {
                const open = entry.menu.hidden;
                closeSubmenus(entry);
                setSubmenu(entry, open);
            }
            return;
        }
        const act = e.target.closest("[data-action]")?.dataset.action;
        if (!act) return;
        setMenu(false);
        actions[act]?.();
    });
    for (const entry of SUBMENUS) {
        entry.wrap.addEventListener("mouseenter", () => {
            closeSubmenus(entry);
            setSubmenu(entry, true);
        });
        entry.wrap.addEventListener("mouseleave", () => setSubmenu(entry, false));
    }
    document.addEventListener("click", () => {
        setMenu(false);
        setModesMenu(false);
    });
    document.addEventListener("keydown", (e) => {
        if (e.key === "Escape") {
            setMenu(false);
            setModesMenu(false);
        }
    });
    window.addEventListener("blur", () => {
        setMenu(false);
        setModesMenu(false);
    });

    about.addEventListener("click", (e) => {
        if (e.target === about) about.close();
    });
}

export const openAbout = view("about", "About dialog", async () => {
    const info = await Info.Info();
    about.replaceChildren();

    const body = document.createElement("div");
    body.className = "about-body";

    const logo = Object.assign(document.createElement("div"), {className: "about-logo", textContent: info.name[0]});
    const name = Object.assign(document.createElement("div"), {className: "about-name", textContent: info.name});
    const desc = Object.assign(document.createElement("div"), {className: "about-desc", textContent: info.description});
    const meta = Object.assign(document.createElement("div"), {
        className: "about-meta",
        textContent: `Version ${info.version} · ${info.license} licensed`,
    });
    const link = Object.assign(document.createElement("a"), {href: info.repository, textContent: "Source code"});
    link.addEventListener("click", (e) => {
        e.preventDefault();
        Browser.OpenURL(info.repository);
    });
    const ok = Object.assign(document.createElement("button"), {className: "about-ok", type: "button", textContent: "Close"});
    ok.addEventListener("click", () => about.close());

    body.append(logo, name, desc, meta, link, ok);
    about.append(body);
    about.showModal();
});
