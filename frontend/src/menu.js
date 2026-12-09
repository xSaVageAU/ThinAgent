import {Browser} from "@wailsio/runtime";
import * as Info from "../bindings/github.com/thinagent-project/thinagent/internal/appinfo/service.js";

// App menu (the "ThinAgent" label in the top bar) and the About dialog.

const btn = document.getElementById("app-menu-btn");
const menu = document.getElementById("app-menu");
const subWrap = document.getElementById("topbar-submenu-wrap");
const subBtn = document.getElementById("topbar-submenu-btn");
const subMenu = document.getElementById("topbar-submenu");
const about = document.getElementById("about");

function setSubmenu(open) {
    if (!subMenu || !subBtn) return;
    subMenu.hidden = !open;
    subBtn.setAttribute("aria-expanded", String(open));
}

function setMenu(open) {
    menu.hidden = !open;
    btn.setAttribute("aria-expanded", String(open));
    if (!open) setSubmenu(false);
}

/** Update checkbox states in the "Top bar buttons" submenu. */
export function syncTopbarMenu(visibility) {
    if (!subMenu) return;
    for (const item of subMenu.querySelectorAll("[data-topbar-toggle]")) {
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
        setMenu(menu.hidden);
    });
    menu.addEventListener("click", (e) => {
        const toggle = e.target.closest("[data-topbar-toggle]");
        if (toggle) {
            e.stopPropagation();
            opts.onToggleTopbar?.(toggle.dataset.topbarToggle);
            return;
        }
        if (e.target.closest("#topbar-submenu-btn")) {
            e.stopPropagation();
            setSubmenu(subMenu.hidden);
            return;
        }
        const act = e.target.closest("[data-action]")?.dataset.action;
        if (!act) return;
        setMenu(false);
        actions[act]?.();
    });
    subWrap?.addEventListener("mouseenter", () => setSubmenu(true));
    subWrap?.addEventListener("mouseleave", () => setSubmenu(false));
    document.addEventListener("click", () => setMenu(false));
    document.addEventListener("keydown", (e) => {
        if (e.key === "Escape") setMenu(false);
    });
    window.addEventListener("blur", () => setMenu(false));

    about.addEventListener("click", (e) => {
        if (e.target === about) about.close();
    });
}

export async function openAbout() {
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
}
