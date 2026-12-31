import {Events, WML, Window} from "@wailsio/runtime";

import {initMenu, openAbout, syncTopbarMenu} from "./menu.js";
import {initHub, openHub, toggleHub} from "./hub.js";
import {decorateMessage, getCommands, getPlugins, initPlugins, notifySessionChange, notifyState, renderPluginPart, setAppState, setChatSender} from "./plugins.js";
import {operation} from "./operation.js";
import {action, region, view} from "./parts.js";
import {createMarkdownPart} from "./markdown.js";
import {createToolCardPart} from "./toolcard.js";
import {createNoticePart, isNoticeOnly} from "./notice.js";
import {startInlineEdit} from "./inlineedit.js";
import {initScrollButton} from "./scrollbutton.js";
import {initSlashMenu} from "./slashmenu.js";
import {openProjectDialog} from "./projectdialog.js";
import {initInspector, renderInspector, toggleInspector} from "./inspector.js";
import {getSetting, init as initSettings, onSettingChange, openSettings, setSetting, toggleSettings} from "./settings.js";
import {initModes, isPluginMode, syncModesTopbar} from "./modes.js";
import {agentById, agentFor, getAgents, initAgentPicker, refreshAgents} from "./agents.js";
import {backToChat, currentView, onViewChange, registerView, showView} from "./views.js";

// Enables data-wml-openURL links so they open in the system browser.
WML.Enable();

// Wails' frameless resize hit zone is `system.resizeHandleWidth` CSS px from the
// window edge. Keep the content gutter (style.css) wider than that so a
// scrollbar can never sit in the hit zone and swallow resize mouse events.
const resizeHandleWidth = Number(window._wails?.flags?.system?.resizeHandleWidth) || 4;
document.documentElement.style.setProperty("--resize-gutter", `${Math.max(6, Math.ceil(resizeHandleWidth) + 2)}px`);

const PENCIL_ICON = '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><path d="M4 20h4L19 9l-4-4L4 16z"/><path d="M13.5 6.5l4 4"/></svg>';
const TRASH_ICON =
    '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true">' +
    '<path d="M4 7h16M10 11v6M14 11v6M6 7l1 12a2 2 0 0 0 2 2h6a2 2 0 0 0 2-2l1-12M9 7V4h6v3"/></svg>';
const FOLDER_ICON =
    '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true">' +
    '<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/></svg>';
const PLUS_ICON =
    '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><path d="M12 5v14M5 12h14"/></svg>';
const SEND_ICON =
    '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><path d="M12 19V5M5 12l7-7 7 7"/></svg>';
const STOP_ICON =
    '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><rect x="6" y="6" width="12" height="12" rx="2" fill="currentColor" stroke="none"/></svg>';

const app = document.getElementById("app");

for (const [name, description, el] of [
    ["window", "The whole window, below the title bar", app.querySelector(".workspace")],
    ["topbar", "The title bar, with its menus and window buttons", document.getElementById("topbar")],
    ["sidebar", "The list of chats and projects", document.getElementById("sidebar")],
    ["chat", "The open chat: header, messages, and message box", app.querySelector(".chat")],
    ["chat.header", "The line above the messages", app.querySelector(".chat-top")],
    ["chat.messages", "The messages of the open chat", document.getElementById("messages")],
    ["chat.composer", "The message box and the controls under it", document.getElementById("composer")],
]) region(name, description, el);
const sidebarToggle = document.getElementById("toggle-sidebar");
const newProjectBtn = document.getElementById("new-project");
const newChatBtn = document.getElementById("new-chat");
const modeButtons = Array.from(document.querySelectorAll(".mode-btn"));
const sessionList = document.getElementById("session-list");
const sessionSearch = document.getElementById("session-search");
/** Lower-cased sidebar search text; empty shows everything. Titles only, over loaded summaries. */
let searchQuery = "";
const titleMatches = (s) => !searchQuery || (s.title ?? "").toLowerCase().includes(searchQuery);
const chatTitle = document.getElementById("chat-title");
const chatProject = document.getElementById("chat-project");
const thread = document.getElementById("thread");
const messages = document.getElementById("messages");
const composer = document.getElementById("composer");
const input = document.getElementById("input");
const sendBtn = document.getElementById("send");

// State. The backend (Go) is the source of truth; this is a view cache.
/** @type {{id: string, name: string, rootPath: string, folders?: string[], updatedAt: number}[]} */
let projects = [];
/** @type {{id: string, projectId?: string, title: string, updatedAt: number, count: number}[]} */
let summaries = [];
/** @type {{id: string, projectId?: string, title: string, messages: any[]} | null} null = draft chat. */
let active = null;
/** Project selected for a new draft chat ("" = no project). */
let draftProjectId = "";
/** Agent picked for a new chat ("" = the default of its tab). */
let draftAgent = "";
/** Workspace mode: "chats" for general sessions, "projects" for project work. */
let mode = "chats";
/** @type {Map<string, {runId: string, sessionId: string, messageId: string}>} keyed by sessionId */
const activeRuns = new Map();
/** @type {Set<string>} collapsed project group ids */
const collapsedProjects = new Set();

let error = "";
let freshId = null;
let startingRun = false;
/** @type {any[]} */
let bufferedEvents = [];

// Incremental DOM caches for the currently rendered session.
let renderedSessionId = null;
/** @type {Map<string, {wrap: HTMLElement, bubble: HTMLElement, body: HTMLElement, liveStatus: HTMLElement, status: HTMLElement, parts: Map<string, HTMLElement>, openGroup: {el: HTMLDetailsElement, label: HTMLElement, body: HTMLElement, parts: any[]} | null}>} */
const msgNodes = new Map();

const workStyle = () => getSetting("appearance.workStyle") || "interleaved";

const timeFmt = new Intl.DateTimeFormat(undefined, {hour: "numeric", minute: "2-digit"});
const activeId = () => active?.id ?? null;
const activeRun = () => (activeId() ? activeRuns.get(activeId()) ?? null : null);
const projectById = (id) => projects.find((p) => p.id === id) ?? null;
const projectPaths = (p) => [p.rootPath, ...(p.folders ?? [])].filter(Boolean).join("\n") || p.name;
const isProjectSession = (s) => Boolean(s?.projectId && projectById(s.projectId));
// Sessions a plugin started for itself (meta.owner) belong to that plugin, not Chats/Projects.
const isOwnedSession = (s) => typeof s?.meta?.owner === "string" && s.meta.owner !== "";
const isChatSession = (s) => !isProjectSession(s) && !isOwnedSession(s);

function isNearBottom() {
    return messages.scrollHeight - messages.scrollTop - messages.clientHeight < 90;
}

function scrollToBottom() {
    messages.scrollTop = messages.scrollHeight;
}

/** The slash commands on offer. */
const commands = view("chat.commands", "The list of slash commands", () => getCommands());

// ----- Sidebar Rendering ---------------------------------------------------

const makeSessionRow = view("sidebar.session", "A chat in the sidebar", (s) => {
    const row = document.createElement("div");
    const isLive = activeRuns.has(s.id);
    row.className = "session"
        + (s.id === activeId() ? " active" : "")
        + (isLive ? " streaming" : "");

    const main = document.createElement("button");
    main.type = "button";
    main.className = "session-main";
    main.dataset.id = s.id;
    main.setAttribute("aria-current", s.id === activeId() ? "true" : "false");

    if (isLive) {
        const dot = document.createElement("span");
        dot.className = "session-live-dot";
        dot.setAttribute("aria-label", "Streaming");
        main.append(dot);
    }

    const title = document.createElement("span");
    title.className = "session-title";
    title.textContent = s.title;

    const meta = document.createElement("span");
    meta.className = "session-meta";
    meta.textContent = timeFmt.format(s.updatedAt);

    main.append(title, meta);

    const ren = document.createElement("button");
    ren.type = "button";
    ren.className = "icon-btn session-rename";
    ren.dataset.rename = s.id;
    ren.title = "Rename chat";
    ren.setAttribute("aria-label", `Rename ${s.title}`);
    ren.innerHTML = PENCIL_ICON;

    const del = document.createElement("button");
    del.type = "button";
    del.className = "icon-btn session-delete";
    del.dataset.delete = s.id;
    del.title = "Delete chat";
    del.setAttribute("aria-label", `Delete ${s.title}`);
    del.innerHTML = TRASH_ICON;

    row.append(main, ren, del);
    return row;
});

function renderSidebarEmpty(text, actionLabel, action) {
    const wrap = document.createElement("div");
    wrap.className = "sidebar-empty";
    const msg = document.createElement("p");
    msg.textContent = text;
    wrap.append(msg);
    if (actionLabel) {
        const btn = document.createElement("button");
        btn.type = "button";
        btn.className = "btn-subtle";
        btn.textContent = actionLabel;
        btn.addEventListener("click", action);
        wrap.append(btn);
    }
    sessionList.append(wrap);
}

function renderSidebar() {
    notifyState();
    sessionList.replaceChildren();

    if (mode === "chats") {
        const all = summaries.filter(isChatSession);
        const chats = all.filter(titleMatches);
        if (all.length > 0 && chats.length === 0) {
            renderSidebarEmpty(`No chats match "${sessionSearch.value.trim()}".`, "Clear search", clearSearch);
            return;
        }
        if (chats.length === 0) {
            renderSidebarEmpty(
                "No chats yet. Ask a question, research something, or get help with setup and settings.",
                "New chat",
                () => startNewChat(""),
            );
            return;
        }
        for (const s of chats) sessionList.append(makeSessionRow(s));
        return;
    }

    if (projects.length === 0) {
        renderSidebarEmpty(
            "No project folders yet. Add a folder to start coding with its files.",
            "Add project folder",
            addProject,
        );
        return;
    }

    // While searching: projects whose name matches show all their chats; others show only
    // matching chats, and projects with neither are hidden.
    let shown = 0;
    for (const p of projects) {
        const nameMatches = !searchQuery || p.name.toLowerCase().includes(searchQuery);
        const projectChats = summaries.filter((s) => s.projectId === p.id && !isOwnedSession(s));
        const items = nameMatches ? projectChats : projectChats.filter(titleMatches);
        if (searchQuery && !nameMatches && items.length === 0) continue;
        shown++;
        const group = document.createElement("div");
        const collapsed = collapsedProjects.has(p.id) && !searchQuery;
        group.className = "project-group" + (collapsed ? " collapsed" : "");

        const head = document.createElement("div");
        head.className = "project-head" + (!active && draftProjectId === p.id ? " active" : "");

        const toggle = document.createElement("button");
        toggle.type = "button";
        toggle.className = "project-toggle";
        toggle.dataset.toggleProject = p.id;
        toggle.title = projectPaths(p);
        toggle.innerHTML = FOLDER_ICON;
        const name = document.createElement("span");
        name.className = "project-name";
        name.textContent = p.name;
        toggle.append(name);

        const addBtn = document.createElement("button");
        addBtn.type = "button";
        addBtn.className = "icon-btn project-action";
        addBtn.dataset.newInProject = p.id;
        addBtn.title = `New chat in ${p.name}`;
        addBtn.setAttribute("aria-label", `New chat in ${p.name}`);
        addBtn.innerHTML = PLUS_ICON;

        const editBtn = document.createElement("button");
        editBtn.type = "button";
        editBtn.className = "icon-btn project-action";
        editBtn.dataset.editProject = p.id;
        editBtn.title = `Edit ${p.name}: name and folders`;
        editBtn.setAttribute("aria-label", `Edit project ${p.name}`);
        editBtn.innerHTML = PENCIL_ICON;

        const delBtn = document.createElement("button");
        delBtn.type = "button";
        delBtn.className = "icon-btn project-action";
        delBtn.dataset.deleteProject = p.id;
        delBtn.title = `Remove project ${p.name}`;
        delBtn.setAttribute("aria-label", `Remove project ${p.name}`);
        delBtn.innerHTML = TRASH_ICON;

        head.append(toggle, addBtn, editBtn, delBtn);
        group.append(head);

        if (!collapsed) {
            const list = document.createElement("div");
            list.className = "project-sessions";
            if (items.length === 0) {
                const none = document.createElement("div");
                none.className = "project-empty";
                none.textContent = "No chats yet";
                list.append(none);
            } else {
                for (const s of items) list.append(makeSessionRow(s));
            }
            group.append(list);
        }
        sessionList.append(group);
    }
    if (searchQuery && shown === 0) {
        renderSidebarEmpty(`No projects or chats match "${sessionSearch.value.trim()}".`, "Clear search", clearSearch);
    }
}

function clearSearch() {
    sessionSearch.value = "";
    searchQuery = "";
    renderSidebar();
    sessionSearch.focus();
}

// ----- Incremental Message & Part Rendering --------------------------------

const createPartNode = view("chat.part", "Any piece of a message: text, reasoning, a tool call, a notice", (part, message) => {
    const custom = renderPluginPart(part, message);
    if (custom) {
        custom.dataset.partId = part.id;
        return custom;
    }
    if (part.type === "text" || !part.type) {
        const md = createMarkdownPart(part, message);
        if (md) {
            md.dataset.partId = part.id;
            return md;
        }
    }
    if (part.type === "tool_call") {
        const card = createToolCardPart(part);
        card.dataset.partId = part.id;
        return card;
    }
    if (part.type === "notice") return createNoticePart(part);
    const el = document.createElement("div");
    el.className = `part part-${part.type || "text"}`;
    el.dataset.partId = part.id;
    if (part.type === "text" || !part.type) {
        el.textContent = part.text ?? "";
    } else if (part.type === "reasoning") {
        el.textContent = part.text ?? "";
    } else {
        el.textContent = part.text || JSON.stringify(part.data ?? {}, null, 2);
    }
    return el;
});

function baseName(p) {
    if (!p) return "";
    const parts = String(p).replace(/\\/g, "/").split("/").filter(Boolean);
    return parts[parts.length - 1] || p;
}

function parseToolArgs(raw) {
    try {
        return typeof raw === "string" ? JSON.parse(raw) : (raw ?? {});
    } catch {
        return {};
    }
}

const toolActivityLabel = view("chat.toolLabel", "What a running tool call is called, such as Reading main.go", (part) => {
    const d = part.data ?? {};
    const name = d.name || "";
    const args = parseToolArgs(d.arguments);
    const file = baseName(args.path);
    switch (name) {
        case "read_file":
            return file ? `Reading ${file}…` : "Reading file…";
        case "list_dir":
            return file && file !== "." ? `Exploring ${file}…` : "Exploring project…";
        case "grep_search":
            return args.pattern ? `Searching for "${String(args.pattern).slice(0, 28)}"…` : "Searching…";
        case "write_file": {
            const p = String(args.path || "").toLowerCase();
            const isDoc = p.endsWith(".md") || p.endsWith(".txt") || p.endsWith(".rst") || p.includes("docs/");
            const verb = isDoc ? "Writing" : "Creating";
            return file ? `${verb} ${file}…` : `${verb} file…`;
        }
        case "edit_file":
            return file ? `Editing ${file}…` : "Editing file…";
        case "run_shell":
            return "Running command…";
        default:
            return name ? `Running ${name}…` : "Working…";
    }
});

function formatDuration(ms) {
    if (typeof ms !== "number" || ms <= 0) return "";
    const sec = Math.max(1, Math.round(ms / 1000));
    if (sec < 60) return `${sec}s`;
    const min = Math.floor(sec / 60);
    const rem = sec % 60;
    return rem ? `${min}m ${rem}s` : `${min}m`;
}

function hasWorkParts(m) {
    return (m.parts ?? []).some((p) => p.type === "tool_call" || p.type === "reasoning");
}

function lastWorkIndex(parts) {
    let idx = -1;
    for (let i = 0; i < parts.length; i++) {
        if (parts[i].type === "tool_call" || parts[i].type === "reasoning") idx = i;
    }
    return idx;
}

function isWorkPart(p) {
    return p.type === "tool_call" || p.type === "reasoning";
}

const summarizeWorkBatch = view("chat.workSummary", "The line that sums up a group of tool calls", (parts) => {
    // If any tool in this batch is currently running, show its live activity label.
    for (let i = parts.length - 1; i >= 0; i--) {
        if (parts[i].type === "tool_call" && parts[i].data?.status === "running") {
            return {text: toolActivityLabel(parts[i]), active: true};
        }
    }
    const counts = {read: [], list: 0, grep: 0, write: [], edit: [], shell: 0, other: [], reasoning: 0};
    for (const p of parts) {
        if (p.type === "reasoning") {
            counts.reasoning++;
            continue;
        }
        if (p.type !== "tool_call") continue;
        const name = p.data?.name || "";
        const args = parseToolArgs(p.data?.arguments);
        const file = baseName(args.path);
        switch (name) {
            case "read_file": counts.read.push(file); break;
            case "list_dir": counts.list++; break;
            case "grep_search": counts.grep++; break;
            case "write_file": counts.write.push(file); break;
            case "edit_file": counts.edit.push(file); break;
            case "run_shell": counts.shell++; break;
            default: counts.other.push(name); break;
        }
    }
    const clauses = [];
    if (counts.read.length === 1 && counts.read[0]) clauses.push(`read ${counts.read[0]}`);
    else if (counts.read.length > 0) clauses.push(`read ${counts.read.length} file${counts.read.length === 1 ? "" : "s"}`);
    if (counts.list > 0) clauses.push(counts.list === 1 ? "explored project" : `explored ${counts.list} dirs`);
    if (counts.grep > 0) clauses.push(counts.grep === 1 ? "searched files" : `${counts.grep} searches`);
    if (counts.write.length === 1 && counts.write[0]) clauses.push(`wrote ${counts.write[0]}`);
    else if (counts.write.length > 0) clauses.push(`wrote ${counts.write.length} file${counts.write.length === 1 ? "" : "s"}`);
    if (counts.edit.length === 1 && counts.edit[0]) clauses.push(`edited ${counts.edit[0]}`);
    else if (counts.edit.length > 0) clauses.push(`edited ${counts.edit.length} file${counts.edit.length === 1 ? "" : "s"}`);
    if (counts.shell > 0) clauses.push(counts.shell === 1 ? "ran a command" : `ran ${counts.shell} commands`);
    if (counts.other.length > 0) clauses.push(`ran ${counts.other.length} tool${counts.other.length === 1 ? "" : "s"}`);

    if (clauses.length === 0) {
        return {text: counts.reasoning > 0 ? "Thought" : "Worked", active: false};
    }
    const joined = clauses.join(", ");
    return {text: joined.charAt(0).toUpperCase() + joined.slice(1), active: false};
});

const liveActivityFor = view("chat.activity", "What a reply in progress says it is doing", (m) => {
    const parts = m.parts ?? [];
    for (let i = parts.length - 1; i >= 0; i--) {
        if (parts[i].type === "tool_call" && parts[i].data?.status === "running") {
            return toolActivityLabel(parts[i]);
        }
        if (parts[i].type === "reasoning") return "Thinking…";
        if (parts[i].type === "tool_call") return "Thinking…";
    }
    return "Thinking…";
});

function makeWorkDrawerEl(labelText, active = false) {
    const details = document.createElement("details");
    details.className = "work-drawer" + (active ? " is-working" : "");
    const summary = document.createElement("summary");
    summary.className = "work-summary";
    const label = document.createElement("span");
    label.className = "work-label";
    label.textContent = labelText;
    const chev = document.createElement("span");
    chev.className = "work-chevron";
    chev.setAttribute("aria-hidden", "true");
    chev.textContent = "›";
    summary.append(label, chev);
    const body = document.createElement("div");
    body.className = "work-body";
    details.append(summary, body);
    return {el: details, label, body};
}

function updateLiveStatus(entry, m) {
    const show = m.role === "assistant" && m.status === "streaming";
    entry.liveStatus.hidden = !show;
    if (show) {
        entry.liveStatus.textContent = liveActivityFor(m);
    }
}

function updateMessageStatus(entry, m) {
    entry.bubble.classList.toggle("from-plugin", Boolean(m.source));
    entry.wrap.classList.toggle("streaming", m.status === "streaming");
    updateLiveStatus(entry, m);

    if (m.status === "cancelled") {
        entry.status.textContent = "Stopped";
        entry.status.hidden = false;
    } else if (m.status === "error") {
        entry.status.textContent = m.error || "Error";
        entry.status.className = "message-status error";
        entry.status.hidden = false;
    } else {
        entry.status.textContent = "";
        entry.status.className = "message-status";
        entry.status.hidden = true;
    }
}

function populateMessageBody(entry, m) {
    entry.body.replaceChildren();
    entry.parts.clear();
    entry.openGroup = null;

    const parts = m.parts?.length ? m.parts : m.text ? [{id: `${m.id}-p0`, type: "text", text: m.text}] : [];
    const mode = workStyle();

    // User messages, plugin outputs, or "expanded" mode: render all parts chronologically inline.
    if (m.role !== "assistant" || m.source || mode === "expanded") {
        for (const p of parts) {
            const pn = createPartNode(p, m);
            entry.parts.set(p.id, pn);
            entry.body.append(pn);
        }
        return;
    }

    // "drawer" mode (Antigravity style): once finished, collapse all work up through the last
    // tool/reasoning part into one top-level "Worked for Xs" drawer. While streaming, use
    // interleaved rendering so text never flashes and disappears mid-turn!
    if (mode === "drawer" && m.status !== "streaming" && hasWorkParts(m)) {
        const splitAt = lastWorkIndex(parts);
        const dur = formatDuration(m.meta?.durationMs);
        const toolCount = parts.filter((p) => p.type === "tool_call").length;
        const label = dur
            ? `Worked for ${dur}`
            : toolCount > 0
                ? `Worked · ${toolCount} tool call${toolCount === 1 ? "" : "s"}`
                : "Thought";
        const drawer = makeWorkDrawerEl(label, false);
        for (let i = 0; i <= splitAt; i++) {
            const pn = createPartNode(parts[i], m);
            entry.parts.set(parts[i].id, pn);
            drawer.body.append(pn);
        }
        entry.body.append(drawer.el);
        for (let i = splitAt + 1; i < parts.length; i++) {
            const pn = createPartNode(parts[i], m);
            entry.parts.set(parts[i].id, pn);
            entry.body.append(pn);
        }
        return;
    }

    // "interleaved" mode (Claude Code style — also used during live streaming for "drawer"):
    // Text stays permanently in place; consecutive tool_call/reasoning parts group into
    // collapsible batches right between text blocks.
    for (const p of parts) {
        appendPartInterleaved(entry, m, p);
    }
}

function appendPartInterleaved(entry, m, p) {
    const pn = createPartNode(p, m);
    entry.parts.set(p.id, pn);

    if (m.role === "assistant" && !m.source && workStyle() !== "expanded" && isWorkPart(p)) {
        if (!entry.openGroup) {
            const d = makeWorkDrawerEl("", false);
            entry.openGroup = {...d, parts: []};
            entry.body.append(d.el);
        }
        entry.openGroup.parts.push(p);
        entry.openGroup.body.append(pn);
        const sum = summarizeWorkBatch(entry.openGroup.parts);
        entry.openGroup.label.textContent = sum.text;
        entry.openGroup.el.classList.toggle("is-working", sum.active);
    } else {
        entry.openGroup = null;
        entry.body.append(pn);
    }
    return pn;
}

function refreshWorkGroupSummaries(entry, m) {
    if (entry.openGroup) {
        const sum = summarizeWorkBatch(entry.openGroup.parts);
        entry.openGroup.label.textContent = sum.text;
        entry.openGroup.el.classList.toggle("is-working", sum.active);
    }
    updateLiveStatus(entry, m);
}

function messageText(m) {
    if (m.text) return m.text;
    return (m.parts ?? []).filter((p) => p.type === "text" || !p.type).map((p) => p.text ?? "").join("\n");
}

/** Buttons under a message; returns an element, or null for none. */
const messageActions = view("chat.messageActions", "The buttons under a message", (message) => {
    if (isNoticeOnly(message)) return null;
    const bar = document.createElement("div");
    bar.className = "msg-actions";

    const copy = document.createElement("button");
    copy.type = "button";
    copy.className = "msg-copy";
    copy.textContent = "Copy";
    copy.addEventListener("click", async () => {
        await navigator.clipboard.writeText(messageText(message)).catch(() => {});
        copy.textContent = "Copied";
        setTimeout(() => (copy.textContent = "Copy"), 1200);
    });

    bar.append(copy);
    if (message.role === "assistant") {
        // Shown only on the last reply (see .msg-retry in style.css).
        const retry = document.createElement("button");
        retry.type = "button";
        retry.className = "msg-retry";
        retry.textContent = "Retry";
        retry.title = "Run your last message again. This reply is replaced; files its tools changed stay changed.";
        retry.addEventListener("click", () => retryLast());
        bar.append(retry);
    }
    return bar;
});

function ensureMessageActions(entry, message) {
    if (entry.actions) return;
    entry.actions = messageActions(message);
    if (entry.actions) entry.wrap.append(entry.actions);
}

/** Core's message element. Its nodes are kept in msgNodes, so a reply can grow in place. */
const buildMessage = view("chat.message", "A whole message", (m) => {
    const wrap = document.createElement("div");
    wrap.className = `message ${m.role}` + (m.id === freshId ? " fresh" : "") + (isNoticeOnly(m) ? " notice-only" : "");
    wrap.dataset.msgId = m.id;

    const bubble = document.createElement("div");
    bubble.className = "bubble";

    const body = document.createElement("div");
    body.className = "message-body";

    const liveStatus = document.createElement("div");
    liveStatus.className = "live-status";
    liveStatus.hidden = true;

    bubble.append(body, liveStatus);

    const status = document.createElement("div");
    status.className = "message-status";
    status.hidden = true;

    const time = document.createElement("time");
    time.className = "message-time";
    time.dateTime = new Date(m.at).toISOString();
    time.textContent = timeFmt.format(m.at);

    wrap.append(bubble, status, time);

    const entry = {wrap, bubble, body, liveStatus, status, parts: new Map(), openGroup: null};
    populateMessageBody(entry, m);
    updateMessageStatus(entry, m);

    if (m.status !== "streaming") {
        decorateMessage(wrap, m);
        ensureMessageActions(entry, m);
    }
    msgNodes.set(m.id, entry);
    return wrap;
});

/**
 * The element of a message. When a plugin builds it without core's, core has no
 * nodes to update: the element's own _update(message) is called as the reply
 * grows, or the message is built again.
 */
function mountMessage(m) {
    const el = buildMessage(m);
    if (!msgNodes.has(m.id)) msgNodes.set(m.id, {custom: el});
    return el;
}

function updateCustomMessage(entry, m) {
    if (typeof entry.custom._update === "function") {
        entry.custom._update(m);
        return;
    }
    msgNodes.delete(m.id);
    const old = entry.custom;
    old.replaceWith(mountMessage(m));
}


function renderChatHeader() {
    chatTitle.textContent = active ? active.title : "New chat";
    chatTitle.classList.toggle("placeholder", !active);

    const pid = active ? active.projectId : draftProjectId;
    const proj = pid ? projectById(pid) : null;
    if (proj) {
        chatProject.textContent = proj.name;
        chatProject.title = projectPaths(proj);
        chatProject.hidden = false;
    } else {
        chatProject.hidden = true;
    }
}

const emptyChat = view("chat.empty", "What a chat without messages shows", () => {
    const empty = document.createElement("div");
    empty.className = "empty";
    const line = document.createElement("p");
    if (mode === "projects") {
        line.textContent = projects.length === 0
            ? "Add a project folder to start working on code."
            : "Start a chat in a project and ask for changes.";
    } else {
        line.textContent = "Start a conversation below.";
    }
    empty.append(line);
    const cmds = [...new Map(commands().map((c) => [c.name, c])).values()];
    if (cmds.length) {
        const hint = document.createElement("div");
        hint.className = "cmd-hint";
        hint.append(Object.assign(document.createElement("div"), {textContent: "Type / for commands"}));
        for (const c of cmds) {
            hint.append(Object.assign(document.createElement("div"), {textContent: `/${c.name} - ${c.description}`}));
        }
        empty.append(hint);
    }
    return empty;
});

function renderChatFull() {
    renderChatHeader();
    thread.replaceChildren();
    msgNodes.clear();
    renderedSessionId = activeId();

    const list = active?.messages ?? [];
    if (list.length === 0) {
        thread.append(emptyChat());
    } else {
        for (const m of list) {
            thread.append(mountMessage(m));
        }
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
    renderChatFull();
    updateSendState();
    syncAgentPicker();
    notifySessionChange(active);
    renderInspector();
}

// ----- Live Streaming Event Handler ----------------------------------------

function handleChatEvent(rawEv) {
    if (startingRun) {
        bufferedEvents.push(rawEv);
        return;
    }
    const ev = Array.isArray(rawEv?.data) ? rawEv.data[0] : (rawEv?.data ?? rawEv);
    if (!ev || !ev.type) return;

    if (ev.type === "run.started") {
        activeRuns.set(ev.sessionId, {runId: ev.runId, sessionId: ev.sessionId, messageId: ev.messageId});
        const known = summaries.some((s) => s.id === ev.sessionId);
        if (!known) {
            Promise.all([refreshProjects(), refreshSessions()]).then(() => renderSidebar());
        } else {
            renderSidebar();
        }
        if (active && active.id === ev.sessionId && !active.messages?.some((m) => m.id === ev.messageId)) {
            operation("session.get", {id: ev.sessionId}).then((s) => {
                if (active && active.id === s.id) {
                    active = s;
                    renderChatFull();
                    thread.scrollTop = thread.scrollHeight;
                }
            }).catch(() => {});
        }
        updateSendState();
        return;
    }

    if (ev.type === "part.added" || ev.type === "part.delta" || ev.type === "part.updated") {
        if (!active || active.id !== ev.sessionId) return;
        const msg = active.messages.find((m) => m.id === ev.messageId);
        if (!msg) return;
        const mounted = msgNodes.get(ev.messageId);
        const entry = mounted?.custom ? null : mounted; // null: only the message itself changes below
        const stick = isNearBottom();

        if (ev.type === "part.added" && ev.part) {
            msg.parts = msg.parts ?? [];
            const added = {...ev.part};
            msg.parts.push(added);
            if (entry) {
                appendPartInterleaved(entry, msg, added);
                entry.wrap.classList.toggle("notice-only", isNoticeOnly(msg));
                updateLiveStatus(entry, msg);
            }
        } else if (ev.type === "part.delta") {
            msg.parts = msg.parts ?? [];
            let p = msg.parts.find((x) => x.id === ev.partId);
            if (!p) {
                p = {id: ev.partId, type: "text", text: ""};
                msg.parts.push(p);
            }
            p.text = (p.text ?? "") + (ev.delta ?? "");
            msg.text = msg.parts.filter((x) => x.type === "text").map((x) => x.text).join("\n");
            if (entry) {
                let pn = entry.parts.get(ev.partId);
                if (!pn) {
                    pn = appendPartInterleaved(entry, msg, {...p, text: ""});
                }
                if (typeof pn._update === "function") {
                    pn._update(p, msg);
                } else {
                    pn.append(document.createTextNode(ev.delta ?? ""));
                }
                updateLiveStatus(entry, msg);
            }
        } else if (ev.type === "part.updated" && ev.part) {
            const idx = msg.parts?.findIndex((x) => x.id === ev.part.id) ?? -1;
            if (idx >= 0) msg.parts[idx] = {...ev.part};
            if (entry) {
                if (entry.openGroup) {
                    const gi = entry.openGroup.parts.findIndex((x) => x.id === ev.part.id);
                    if (gi >= 0) entry.openGroup.parts[gi] = {...ev.part};
                }
                const old = entry.parts.get(ev.part.id);
                const fresh = createPartNode(ev.part, msg);
                entry.parts.set(ev.part.id, fresh);
                if (old) old.replaceWith(fresh);
                else entry.body.append(fresh);
                refreshWorkGroupSummaries(entry, msg);
            }
        }
        if (mounted?.custom) updateCustomMessage(mounted, msg);
        if (stick) scrollToBottom();
        return;
    }

    if (ev.type === "run.finished") {
        activeRuns.delete(ev.sessionId);
        if (active && active.id === ev.sessionId) {
            const msg = active.messages.find((m) => m.id === ev.messageId);
            if (msg) {
                msg.status = ev.status || "done";
                msg.error = ev.error || "";
                msg.source = ev.source || "";
                if (ev.meta) msg.meta = ev.meta;
                msg.text = (msg.parts ?? []).filter((x) => x.type === "text").map((x) => x.text).join("\n");
                const entry = msgNodes.get(ev.messageId);
                if (entry?.custom) {
                    updateCustomMessage(entry, msg);
                } else if (entry) {
                    if (workStyle() === "drawer" && hasWorkParts(msg)) {
                        populateMessageBody(entry, msg);
                    } else {
                        refreshWorkGroupSummaries(entry, msg);
                    }
                    updateMessageStatus(entry, msg);
                    decorateMessage(entry.wrap, msg);
                    ensureMessageActions(entry, msg);
                }
            }
        }
        Promise.all([refreshProjects(), refreshSessions()]).then(() => {
            renderSidebar();
            updateSendState();
            notifySessionChange(active);
            renderInspector();
        });
    }
}

// ----- Actions -------------------------------------------------------------

async function refreshProjects() {
    projects = (await operation("projects.list")) ?? [];
}

async function refreshSessions() {
    summaries = (await operation("sessions.list")) ?? [];
}

async function syncActiveRuns() {
    const list = (await operation("chat.activeRuns")) ?? [];
    activeRuns.clear();
    for (const r of list) activeRuns.set(r.sessionId, r);
}

// ----- Workspace Mode ------------------------------------------------------

const composerLocked = () => mode === "projects" && !activeId() && !draftProjectId;

function applyMode(next, persist = true) {
    mode = next === "projects" ? "projects" : "chats";
    if (persist) setSetting("workspace.mode", mode);
    app.dataset.mode = mode;
    for (const btn of modeButtons) {
        const on = btn.dataset.mode === mode;
        btn.classList.toggle("active", on);
        btn.setAttribute("aria-pressed", String(on));
    }
    newProjectBtn.hidden = mode !== "projects";
    newChatBtn.hidden = mode === "projects";
    sessionList.setAttribute("aria-label", mode === "projects" ? "Project sessions" : "Chat sessions");
    renderSidebar();
    updateSendState();
}

const setMode = action("tab.select", "Switch between Chats and Projects", (next) => {
    if (next !== "chats" && next !== "projects") return;
    if (next === mode) return;
    applyMode(next);
    const inMode = (s) => (mode === "projects" ? isProjectSession(s) && !isOwnedSession(s) : isChatSession(s));
    const recent = summaries.find(inMode);
    if (recent) selectSession(recent.id);
    else startNewChat(mode === "projects" ? projects[0]?.id ?? "" : "");
});

function initMode() {
    applyMode(getSetting("workspace.mode") === "projects" ? "projects" : "chats", false);
}

function newChatInMode() {
    if (mode !== "projects") return startNewChat("");
    const current = active?.projectId && projectById(active.projectId) ? active.projectId : "";
    startNewChat(current || projects[0]?.id || "");
}

const selectSession = action("chat.open", "Open a chat", async (id) => {
    showView("chat");
    freshId = null;
    error = "";
    try {
        active = await operation("session.get", {id});
    } catch (e) {
        error = String(e);
    }
    render();
    scrollToBottom();
    input.focus();
});

const startNewChat = action("chat.new", "Start a new chat", (projectId = "") => {
    showView("chat");
    freshId = null;
    error = "";
    active = null;
    draftAgent = "";
    draftProjectId = mode === "projects" ? projectId || projects[0]?.id || "" : "";
    render();
    input.value = "";
    autosize();
    input.focus();
});

const addProject = action("project.add", "Add a project", async () => {
    try {
        const folder = await operation("project.pickFolder");
        if (!folder) return;
        const proj = await operation("projects.create", {rootPath: folder});
        await refreshProjects();
        if (mode !== "projects") applyMode("projects");
        startNewChat(proj.id);
    } catch (e) {
        error = String(e?.message ?? e);
        render();
    }
});

const editProject = action("project.edit", "Edit a project", (id) => {
    const p = projectById(id);
    if (!p) return;
    openProjectDialog(p, {
        pickFolder: () => operation("project.pickFolder"),
        save: async (name, folders) => {
            await operation("project.update", {id, name, folders});
            await refreshProjects();
            renderSidebar();
            renderChatHeader();
            renderInspector();
        },
    });
});

const deleteProject = action("project.delete", "Remove a project", async (id) => {
    const activeDetached = active?.projectId === id;
    await operation("project.delete", {id});
    if (draftProjectId === id) draftProjectId = "";
    if (activeDetached) active = null;
    await Promise.all([refreshProjects(), refreshSessions()]);
    if (mode === "projects" && !active) {
        if (!activeDetached && draftProjectId && projectById(draftProjectId)) return render();
        const recent = summaries.find((s) => isProjectSession(s) && !isOwnedSession(s));
        if (recent) return selectSession(recent.id);
        return startNewChat(projects[0]?.id ?? "");
    }
    render();
});

const renameSession = action("chat.rename", "Rename a chat", async (id, title) => {
    try {
        await operation("session.rename", {id, title});
    } catch (e) {
        error = String(e?.message ?? e);
        render();
        return;
    }
    if (active?.id === id) active.title = title;
    const s = summaries.find((x) => x.id === id);
    if (s) s.title = title;
    renderChatHeader();
    renderSidebar();
    refreshSessions().then(renderSidebar).catch(() => {});
});

const deleteSession = action("chat.delete", "Delete a chat", async (id) => {
    const removed = activeId() === id ? active : null;
    await operation("session.delete", {id});
    activeRuns.delete(id);
    if (activeId() === id) {
        active = null;
        if (mode === "projects") {
            const pid = removed?.projectId;
            draftProjectId = pid && projectById(pid) ? pid : projects[0]?.id ?? "";
        }
    }
    await refreshSessions();
    render();
});

const stopRun = action("chat.stop", "Stop the reply in the open chat", async () => {
    const run = activeRun();
    if (run) await operation("chat.cancelRun", {runId: run.runId}).catch(() => {});
});

async function sendOrStop() {
    if (activeRun()) return stopRun();

    if (composerLocked()) return;
    const text = input.value.trim();
    if (!text) return;

    input.value = "";
    autosize();
    await sendText(text);
    input.focus();
}

/** Sends text in the open chat (or starts a chat) exactly as if the user had typed it. */
const sendText = action("chat.send", "Send a message in the open chat", async (text) => {
    error = "";
    startingRun = true;
    bufferedEvents = [];
    try {
        const projectId = active ? active.projectId ?? "" : draftProjectId ?? "";
        const start = await operation("chat.startRun", {
            sessionId: activeId() ?? "",
            projectId,
            text,
            // Only a new chat says which agent; an open one keeps its own.
            agent: !activeId() && draftAgent ? draftAgent : undefined,
        });
        active = start.session;
        draftAgent = "";
        activeRuns.set(start.session.id, {runId: start.runId, sessionId: start.session.id, messageId: start.messageId});
        freshId = start.session.messages.at(-2)?.id ?? null;

        // If we stayed in the same rendered session, append only the 2 new messages incrementally.
        if (renderedSessionId === start.session.id && msgNodes.size > 0) {
            const added = start.session.messages.slice(-2);
            for (const m of added) {
                if (!msgNodes.has(m.id)) thread.append(mountMessage(m));
            }
            renderChatHeader();
            renderSidebar();
            updateSendState();
        } else {
            render();
        }
        scrollToBottom();
        refreshSessions().then(renderSidebar).catch(() => {});
    } catch (e) {
        error = String(e?.message ?? e);
        render();
    } finally {
        startingRun = false;
        const queued = bufferedEvents;
        bufferedEvents = [];
        for (const ev of queued) handleChatEvent(ev);
    }
});

// Plugin UIs send in the open chat through api.chat.send (for example a "Compact" button).
setChatSender(async (text) => {
    const t = String(text ?? "").trim();
    if (!t) throw new Error("nothing to send");
    if (!activeId()) throw new Error("no chat is open");
    if (activeRun() || startingRun) throw new Error("a reply is still running in this chat");
    await sendText(t);
});

/** Runs the active chat's last user message again, replacing the reply after it. */
const retryLast = action("chat.retry", "Run the last message again", async () => {
    if (!active || activeRun() || startingRun) return;
    error = "";
    startingRun = true;
    bufferedEvents = [];
    try {
        const start = await operation("chat.retryRun", {sessionId: active.id});
        active = start.session;
        activeRuns.set(start.session.id, {runId: start.runId, sessionId: start.session.id, messageId: start.messageId});
        freshId = null;
        render();
        scrollToBottom();
        refreshSessions().then(renderSidebar).catch(() => {});
    } catch (e) {
        error = String(e?.message ?? e);
        render();
    } finally {
        startingRun = false;
        const queued = bufferedEvents;
        bufferedEvents = [];
        for (const ev of queued) handleChatEvent(ev);
    }
});

const toggleSidebar = action("sidebar.toggle", "Show or hide the sidebar", () => {
    const collapsed = app.classList.toggle("collapsed");
    sidebarToggle.setAttribute("aria-expanded", String(!collapsed));
});

// ----- Input ---------------------------------------------------------------

function autosize() {
    input.style.height = "auto";
    input.style.height = `${input.scrollHeight}px`;
}

function updateSendState() {
    const locked = composerLocked();
    input.disabled = locked;
    input.placeholder = locked
        ? "Add a project folder to start"
        : mode === "projects"
            ? "Message the project…"
            : "Message";
    const run = activeRun();
    if (run) {
        sendBtn.disabled = false;
        sendBtn.classList.add("is-stop");
        sendBtn.setAttribute("aria-label", "Stop response");
        sendBtn.title = "Stop response";
        sendBtn.innerHTML = STOP_ICON;
    } else {
        sendBtn.classList.remove("is-stop");
        sendBtn.setAttribute("aria-label", "Send message");
        sendBtn.title = "Send message";
        sendBtn.innerHTML = SEND_ICON;
        sendBtn.disabled = locked || input.value.trim().length === 0;
    }
}

input.addEventListener("input", () => {
    autosize();
    updateSendState();
});
initSlashMenu(input, commands, () => {
    autosize();
    updateSendState();
});

input.addEventListener("keydown", (e) => {
    if (e.key === "Enter" && !e.shiftKey && !e.isComposing) {
        e.preventDefault();
        if (!activeRun()) sendOrStop();
    }
});

composer.addEventListener("submit", (e) => {
    e.preventDefault();
    sendOrStop();
});

// ----- Navigation ----------------------------------------------------------

const hubBtn = document.getElementById("open-hub");
const settingsBtn = document.getElementById("open-settings");
const inspectorToggle = document.getElementById("toggle-inspector");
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
    vis.modes = getSetting("topbar.show.modes") !== false;
    syncTopbarMenu(vis);
    syncModesTopbar();
}

function toggleTopbarButton(id) {
    if (id !== "modes" && !(id in TOPBAR_BUTTONS)) return;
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
    if (inspectorToggle) inspectorToggle.disabled = view !== "chat";
});

newProjectBtn.addEventListener("click", addProject);
newChatBtn.addEventListener("click", newChatInMode);
for (const btn of modeButtons) btn.addEventListener("click", () => setMode(btn.dataset.mode));
settingsBtn.addEventListener("click", () => toggleSettings());
hubBtn.addEventListener("click", () => toggleHub());
sidebarToggle.addEventListener("click", toggleSidebar);
if (inspectorToggle) inspectorToggle.addEventListener("click", () => toggleInspector());

chatTitle.title = "Double-click to rename";
chatTitle.addEventListener("dblclick", () => {
    if (!active) return;
    const id = active.id;
    startInlineEdit(chatTitle, active.title, (title) => renameSession(id, title));
});

sessionSearch.addEventListener("input", () => {
    searchQuery = sessionSearch.value.trim().toLowerCase();
    renderSidebar();
});
sessionSearch.addEventListener("keydown", (e) => {
    e.stopPropagation(); // keep app shortcuts out of the field
    if (e.key === "Escape" && sessionSearch.value) {
        e.preventDefault();
        clearSearch();
    }
});

sessionList.addEventListener("click", (e) => {
    const delProj = e.target.closest("[data-delete-project]");
    if (delProj) {
        deleteProject(delProj.dataset.deleteProject);
        return;
    }
    const editProj = e.target.closest("[data-edit-project]");
    if (editProj) {
        editProject(editProj.dataset.editProject);
        return;
    }
    const newInProj = e.target.closest("[data-new-in-project]");
    if (newInProj) {
        collapsedProjects.delete(newInProj.dataset.newInProject);
        startNewChat(newInProj.dataset.newInProject);
        return;
    }
    const togProj = e.target.closest("[data-toggle-project]");
    if (togProj) {
        const pid = togProj.dataset.toggleProject;
        if (collapsedProjects.has(pid)) collapsedProjects.delete(pid);
        else collapsedProjects.add(pid);
        renderSidebar();
        return;
    }
    const ren = e.target.closest("[data-rename]");
    if (ren) {
        const id = ren.dataset.rename;
        const s = summaries.find((x) => x.id === id);
        if (s) startInlineEdit(ren.closest(".session"), s.title, (title) => renameSession(id, title));
        return;
    }
    const del = e.target.closest("[data-delete]");
    if (del) {
        deleteSession(del.dataset.delete);
        return;
    }
    const main = e.target.closest(".session-main");
    if (main) selectSession(main.dataset.id);
});

const handleKey = action("app.key", "Keyboard shortcuts of the app; gets the keydown event", (e) => {
    // A plugin mode owns its own interface and keyboard handling.
    if (isPluginMode()) return;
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
        newChatInMode();
    } else if (key === "b" && currentView() === "chat") {
        e.preventDefault();
        toggleSidebar();
    } else if (key === "i" && currentView() === "chat") {
        e.preventDefault();
        toggleInspector();
    } else if (key === ",") {
        e.preventDefault();
        toggleSettings();
    }
});
document.addEventListener("keydown", (e) => handleKey(e));

// Custom window controls.
async function syncMaximised() {
    document.body.classList.toggle("is-maximised", await Window.IsMaximised().catch(() => false));
}
const windowControl = action("window.control", "Minimise (min), maximise (max), or close the window", async (act) => {
    if (act === "min") await Window.Minimise();
    else if (act === "max") { await Window.ToggleMaximise(); syncMaximised(); }
    else if (act === "close") await Window.Close();
});
document.getElementById("winctl").addEventListener("click", (e) => {
    const act = e.target.closest("[data-win]")?.dataset.win;
    if (act) windowControl(act);
});
window.addEventListener("resize", syncMaximised);
syncMaximised();

Events.On("chat:event", handleChatEvent);
initScrollButton(messages, thread);

const currentTab = () => ((active ? active.projectId : draftProjectId) ? "projects" : "chats");
/** The agent the open chat runs on, or the one a new chat would. */
const currentAgent = () => (active ? agentFor(active) : agentById(draftAgent) ?? agentFor({projectId: draftProjectId}));

const pickAgent = action("chat.setAgent", "Choose the agent of the open chat; an empty id follows the tab's default", async (id) => {
    if (!active) {
        draftAgent = id;
    } else {
        const meta = {...active.meta, agent: id || undefined};
        await operation("session.setMeta", {id: active.id, key: "agent", value: id || null});
        if (meta.bindings) {
            // How earlier versions stored the choice.
            await operation("session.setMeta", {id: active.id, key: "bindings", value: null});
            delete meta.bindings;
        }
        active.meta = meta;
    }
    syncAgentPicker();
    renderInspector();
    notifyState();
});

const syncAgentPicker = initAgentPicker({
    bar: document.getElementById("composer-bar"),
    current: currentAgent,
    picked: () => (active ? active.meta?.agent : draftAgent) || "",
    tab: currentTab,
    pick: (id) => pickAgent(id).catch((e) => {
        error = String(e?.message ?? e);
        render();
    }),
});

setAppState(() => ({
    projects,
    sessions: summaries,
    session: active,
    projectId: (active ? active.projectId : draftProjectId) || "",
    tab: mode,
    view: currentView(),
    running: [...activeRuns.values()],
    agents: getAgents().agents,
    agent: currentAgent(),
}));
onViewChange(() => notifyState());

initHub();
onSettingChange((k) => {
    if (k === "*" || k.startsWith("agents.") || k.startsWith("role.")) refreshAgents().then(syncAgentPicker);
    if (k === "appearance.workStyle" || k === "*") renderChatFull();
    if (k === "*") {
        syncTopbarButtons();
        toggleInspector(getSetting("inspector.open") !== false);
        renderInspector();
    }
});
initSettings().then(() => {
    initMode();
    initModes();
    syncTopbarButtons();
    initInspector({
        contextProvider: () => {
            const pid = active ? active.projectId : draftProjectId;
            return {
                session: active,
                project: pid ? projectById(pid) : null,
                agent: currentAgent(),
                plugins: getPlugins(),
                getSetting,
            };
        },
    });
    return initPlugins({
        onChange: render,
        // A plugin that came or went may answer these differently.
        onSync: async () => {
            await Promise.all([refreshAgents(), refreshProjects(), refreshSessions()]).catch(console.error);
            renderSidebar();
            renderChatHeader();
            syncAgentPicker();
            renderInspector();
        },
    });
});
initMenu(
    {"new-chat": newChatInMode, settings: () => openSettings(), plugins: () => openHub(), about: openAbout},
    {onToggleTopbar: toggleTopbarButton},
);
syncTopbarButtons();
render();
input.focus();
Promise.all([refreshProjects(), refreshSessions(), syncActiveRuns()])
    .then(render)
    .catch((e) => {
        error = String(e);
        render();
    });
