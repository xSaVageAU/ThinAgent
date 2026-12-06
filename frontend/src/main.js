import {WML, Window} from "@wailsio/runtime";
import * as Chat from "../bindings/github.com/hearth-project/hearth/internal/chat/service.js";

import {initMenu, openAbout, syncTopbarMenu} from "./menu.js";
import {initHub, openHub, toggleHub} from "./hub.js";
import {decorateMessage, getCommands, initPlugins} from "./plugins.js";
import {getSetting, init as initSettings, openSettings, setSetting, toggleSettings} from "./settings.js";
import {backToChat, currentView, onViewChange, registerView, showView} from "./views.js";

// Enables data-wml-openURL links so they open in the system browser.
WML.Enable();

const TRASH_ICON =
    '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true">' +
    '<path d="M4 7h16M10 11v6M14 11v6M6 7l1 12a2 2 0 0 0 2 2h6a2 2 0 0 0 2-2l1-12M9 7V4h6v3"/></svg>';

const app = document.getElementById("app");
const sidebarToggle = document.getElementById("toggle-sidebar");
const newChatBtn = document.getElementById("new-chat");
const sessionList = document.getElementById("session-list");
const chatTitle = document.getElementById("chat-title");
const thread = document.getElementById("thread");
const messages = document.getElementById("messages");
const composer = document.getElementById("composer");
const input = document.getElementById("input");
const sendBtn = document.getElementById("send");

// State. The backend (Go) is the source of truth; this is a view cache.
/** @type {{id: string, title: string, updatedAt: number, count: number}[]} */
let summaries = [];
/** @type {{id: string, title: string, messages: {id: string, role: string, text: string, at: number}[]} | null} null = draft chat. */
let active = null;
let pending = null; // optimistic user message shown while the backend replies
let sending = false;
let error = "";
let freshId = null; // id of the message that should animate in

const timeFmt = new Intl.DateTimeFormat(undefined, {hour: "numeric", minute: "2-digit"});
const activeId = () => active?.id ?? null;

// ----- Rendering -----------------------------------------------------------

function renderSidebar() {
    sessionList.replaceChildren();

    for (const s of summaries) {
        const row = document.createElement("div");
        row.className = "session" + (s.id === activeId() ? " active" : "");

        const main = document.createElement("button");
        main.type = "button";
        main.className = "session-main";
        main.dataset.id = s.id;
        main.setAttribute("aria-current", s.id === activeId() ? "true" : "false");

        const title = document.createElement("span");
        title.className = "session-title";
        title.textContent = s.title;

        const meta = document.createElement("span");
        meta.className = "session-meta";
        meta.textContent = timeFmt.format(s.updatedAt);

        main.append(title, meta);

        const del = document.createElement("button");
        del.type = "button";
        del.className = "icon-btn session-delete";
        del.dataset.delete = s.id;
        del.title = "Delete chat";
        del.setAttribute("aria-label", `Delete ${s.title}`);
        del.innerHTML = TRASH_ICON;

        row.append(main, del);
        sessionList.append(row);
    }
}

function messageEl(m) {
    const wrap = document.createElement("div");
    wrap.className = `message ${m.role}` + (m.id === freshId ? " fresh" : "");

    const bubble = document.createElement("div");
    bubble.className = "bubble";
    bubble.textContent = m.text;
    if (m.source) bubble.classList.add("from-plugin");

    const time = document.createElement("time");
    time.className = "message-time";
    time.dateTime = new Date(m.at).toISOString();
    time.textContent = timeFmt.format(m.at);

    wrap.append(bubble, time);
    decorateMessage(wrap, m);
    return wrap;
}

function renderChat() {
    chatTitle.textContent = active ? active.title : "New chat";
    chatTitle.classList.toggle("placeholder", !active);
    thread.replaceChildren();

    const list = [...(active?.messages ?? [])];
    if (pending) list.push(pending);

    if (list.length === 0) {
        const empty = document.createElement("p");
        empty.className = "empty";
        empty.textContent = "Start a conversation below.";
        const cmds = getCommands();
        if (cmds.length) {
            const hint = document.createElement("div");
            hint.className = "cmd-hint";
            hint.append(Object.assign(document.createElement("div"), {textContent: "Commands from plugins"}));
            for (const c of cmds) {
                hint.append(Object.assign(document.createElement("div"), {textContent: `/${c.name} - ${c.description}`}));
            }
            empty.append(hint);
        }
        thread.append(empty);
    }
    for (const m of list) thread.append(messageEl(m));

    if (sending) {
        const typing = document.createElement("div");
        typing.className = "message assistant";
        typing.innerHTML = '<div class="bubble typing" aria-label="Assistant is replying">…</div>';
        thread.append(typing);
    }
    if (error) {
        const err = document.createElement("p");
        err.className = "error";
        err.textContent = error;
        thread.append(err);
    }
}

function render() {
    renderSidebar();
    renderChat();
    updateSendState();
}

function scrollToBottom() {
    messages.scrollTop = messages.scrollHeight;
}

// ----- Actions -------------------------------------------------------------

async function refreshSessions() {
    summaries = (await Chat.ListSessions()) ?? [];
}

async function selectSession(id) {
    if (sending) return;
    freshId = null;
    error = "";
    try {
        active = await Chat.GetSession(id);
    } catch (e) {
        error = String(e);
    }
    render();
    scrollToBottom();
    input.focus();
}

function startNewChat() {
    if (sending) return;
    showView("chat");
    freshId = null;
    error = "";
    active = null;
    render();
    input.value = "";
    autosize();
    input.focus();
}

async function deleteSession(id) {
    await Chat.DeleteSession(id);
    if (activeId() === id) active = null;
    await refreshSessions();
    render();
}

async function sendMessage() {
    const text = input.value.trim();
    if (!text || sending) return;

    sending = true;
    error = "";
    pending = {id: "pending", role: "user", text, at: Date.now()};
    input.value = "";
    autosize();
    render();
    scrollToBottom();

    try {
        active = await Chat.SendMessage(activeId() ?? "", text);
        freshId = active.messages.at(-1)?.id ?? null;
    } catch (e) {
        error = String(e?.message ?? e);
        // A failed reply still saves the user's message; reload what was kept.
        if (activeId()) active = await Chat.GetSession(activeId()).catch(() => active);
    } finally {
        pending = null;
        sending = false;
    }
    await refreshSessions().catch(() => {});
    render();
    scrollToBottom();
    input.focus();
}

function toggleSidebar() {
    const collapsed = app.classList.toggle("collapsed");
    sidebarToggle.setAttribute("aria-expanded", String(!collapsed));
}

// ----- Input ---------------------------------------------------------------

function autosize() {
    input.style.height = "auto";
    input.style.height = `${input.scrollHeight}px`;
}

function updateSendState() {
    sendBtn.disabled = sending || input.value.trim().length === 0;
}

input.addEventListener("input", () => {
    autosize();
    updateSendState();
});

input.addEventListener("keydown", (e) => {
    if (e.key === "Enter" && !e.shiftKey && !e.isComposing) {
        e.preventDefault();
        sendMessage();
    }
});

composer.addEventListener("submit", (e) => {
    e.preventDefault();
    sendMessage();
});

// ----- Navigation ----------------------------------------------------------

const hubBtn = document.getElementById("open-hub");
const settingsBtn = document.getElementById("open-settings");
const appMenu = document.getElementById("app-menu");

const TOPBAR_BUTTONS = {
    plugins: hubBtn,
    settings: settingsBtn,
};

function syncTopbarButtons() {
    const vis = {};
    for (const [id, button] of Object.entries(TOPBAR_BUTTONS)) {
        const show = getSetting(`topbar.show.${id}`) !== false;
        vis[id] = show;
        button.hidden = !show;
    }
    syncTopbarMenu(vis);
}

function toggleTopbarButton(id) {
    if (!(id in TOPBAR_BUTTONS)) return;
    const currentlyShown = getSetting(`topbar.show.${id}`) !== false;
    setSetting(`topbar.show.${id}`, !currentlyShown);
    syncTopbarButtons();
}

registerView("chat", {
    onOpen: () => input.focus(),
});

onViewChange((view) => {
    const isPlugins = view === "plugins";
    const isSettings = view === "settings";
    hubBtn.classList.toggle("active", isPlugins);
    hubBtn.setAttribute("aria-pressed", String(isPlugins));
    settingsBtn.classList.toggle("active", isSettings);
    settingsBtn.setAttribute("aria-pressed", String(isSettings));
    sidebarToggle.disabled = view !== "chat";
});

newChatBtn.addEventListener("click", startNewChat);
settingsBtn.addEventListener("click", () => toggleSettings());
hubBtn.addEventListener("click", () => toggleHub());
sidebarToggle.addEventListener("click", toggleSidebar);

sessionList.addEventListener("click", (e) => {
    const del = e.target.closest("[data-delete]");
    if (del) {
        deleteSession(del.dataset.delete);
        return;
    }
    const main = e.target.closest(".session-main");
    if (main) selectSession(main.dataset.id);
});

document.addEventListener("keydown", (e) => {
    if (e.key === "Escape") {
        if (document.querySelector("dialog[open]") || !appMenu.hidden) return;
        if (e.target instanceof HTMLInputElement && e.target.type === "search" && e.target.value) return;
        if (currentView() !== "chat") {
            e.preventDefault();
            backToChat();
        }
        return;
    }
    if (!(e.ctrlKey || e.metaKey)) return;
    const key = e.key.toLowerCase();
    if (key === "n") {
        e.preventDefault();
        startNewChat();
    } else if (key === "b" && currentView() === "chat") {
        e.preventDefault();
        toggleSidebar();
    } else if (key === ",") {
        e.preventDefault();
        toggleSettings();
    }
});

// Custom window controls.
async function syncMaximised() {
    document.body.classList.toggle("is-maximised", await Window.IsMaximised().catch(() => false));
}
document.getElementById("winctl").addEventListener("click", async (e) => {
    const act = e.target.closest("[data-win]")?.dataset.win;
    if (act === "min") await Window.Minimise();
    else if (act === "max") { await Window.ToggleMaximise(); syncMaximised(); }
    else if (act === "close") await Window.Close();
});
window.addEventListener("resize", syncMaximised);
syncMaximised();

// macOS hidden-inset title bar needs room for the traffic lights.
if (/Mac/i.test(navigator.platform)) document.body.classList.add("is-mac");

initHub();
initSettings().then(() => {
    syncTopbarButtons();
    return initPlugins({onChange: render});
});
initMenu(
    {"new-chat": startNewChat, settings: () => openSettings(), plugins: () => openHub(), about: openAbout},
    {onToggleTopbar: toggleTopbarButton},
);
syncTopbarButtons();
render();
input.focus();
refreshSessions().then(render).catch((e) => {
    error = String(e);
    render();
});
