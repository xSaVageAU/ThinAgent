// A2A mode: server status and delegated sessions.
//
// A2A-delegated sessions are hidden from the default Chats/Projects sidebar;
// this mode is their only entry point. It is a read-only monitor: external
// agents own the runs, and the A2A server keeps running while this mode is closed.

const CSS = `
.a2a {
    min-height: 100%;
    display: flex;
    flex-direction: column;
    gap: 16px;
    padding: 22px 26px 32px;
    font-size: 13px;
}
.a2a-head { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
.a2a-title { margin: 0; font-size: 20px; font-weight: 600; letter-spacing: -0.01em; }
.a2a-pill {
    display: inline-flex; align-items: center; gap: 5px;
    padding: 2px 8px; border-radius: 999px;
    font-size: 11px; font-weight: 600;
}
.a2a-pill.on { background: rgba(76, 195, 138, 0.14); color: #4cc38a; }
.a2a-pill.off { background: rgba(229, 115, 107, 0.14); color: #e5736b; }
.a2a-addr {
    font: 11.5px ui-monospace, Consolas, monospace;
    color: var(--muted);
    padding: 2px 7px; border: 1px solid var(--border); border-radius: 6px;
    background: var(--surface);
}
.a2a-head-actions { margin-left: auto; display: flex; gap: 8px; }
.a2a-btn {
    padding: 6px 12px; border: 1px solid var(--border); border-radius: 8px;
    background: var(--surface); color: var(--text); font-size: 12.5px;
}
.a2a-btn:hover { background: var(--surface-hover); }
.a2a-lead { margin: 0; max-width: 760px; color: var(--muted); line-height: 1.5; }
.a2a-body {
    display: grid; gap: 16px; align-items: stretch;
    grid-template-columns: minmax(260px, 340px) minmax(0, 1fr);
    flex: 1; min-height: 340px;
}
.a2a-card {
    display: flex; flex-direction: column; min-height: 0;
    border: 1px solid var(--border); border-radius: 12px;
    background: var(--surface); overflow: hidden;
}
.a2a-card-head {
    display: flex; align-items: center; gap: 8px;
    padding: 11px 14px; border-bottom: 1px solid var(--border);
    font-size: 11px; font-weight: 600; letter-spacing: 0.06em;
    text-transform: uppercase; color: var(--faint);
}
.a2a-card-head .count {
    margin-left: auto; font-variant-numeric: tabular-nums;
    letter-spacing: 0; text-transform: none; color: var(--muted);
}
.a2a-error {
    margin: 10px 14px; padding: 8px 10px; border-radius: 8px;
    background: rgba(229, 115, 107, 0.12); color: #e5736b;
    font-size: 12px; line-height: 1.4;
}
.a2a-sessions { flex: 1; min-height: 0; overflow-y: auto; padding: 6px; }
.a2a-session {
    display: block; width: 100%; padding: 8px 10px;
    border: 0; border-radius: 8px; background: transparent;
    color: var(--text); text-align: left; cursor: pointer;
}
.a2a-session:hover { background: var(--surface-hover); }
.a2a-session.on { background: var(--surface-active); }
.a2a-session-top { display: flex; align-items: center; gap: 7px; }
.a2a-session-title {
    flex: 1; min-width: 0; font-size: 12.5px; font-weight: 500;
    white-space: nowrap; overflow: hidden; text-overflow: ellipsis;
}
.a2a-session-meta {
    margin-top: 3px; display: flex; align-items: center; gap: 6px;
    font-size: 11px; color: var(--faint); font-variant-numeric: tabular-nums;
}
.a2a-dot { width: 6px; height: 6px; border-radius: 50%; background: #4cc38a; flex: 0 0 auto; }
.a2a-src {
    padding: 1px 6px; border-radius: 999px;
    background: rgba(var(--accent-rgb), 0.14); color: var(--accent);
    font-size: 10px; font-weight: 600;
}
.a2a-empty {
    padding: 22px 18px; color: var(--faint); font-size: 12.5px; line-height: 1.5;
}
.a2a-detail { display: flex; flex-direction: column; min-height: 0; }
.a2a-detail-head { padding: 13px 16px; border-bottom: 1px solid var(--border); }
.a2a-detail-title {
    margin: 0; font-size: 15px; font-weight: 600; line-height: 1.3;
    white-space: nowrap; overflow: hidden; text-overflow: ellipsis;
}
.a2a-detail-sub {
    margin-top: 5px; display: flex; align-items: center; gap: 8px; flex-wrap: wrap;
    font-size: 11.5px; color: var(--faint);
}
.a2a-detail-sub code {
    font: 11px ui-monospace, Consolas, monospace;
    color: var(--muted); white-space: nowrap; overflow: hidden; text-overflow: ellipsis;
}
.a2a-transcript { flex: 1; min-height: 0; overflow-y: auto; padding: 14px 16px 22px; }
.a2a-msg + .a2a-msg { margin-top: 16px; }
.a2a-msg-role {
    font-size: 10.5px; font-weight: 600; letter-spacing: 0.06em;
    text-transform: uppercase; color: var(--faint);
}
.a2a-msg.assistant .a2a-msg-role { color: var(--accent); }
.a2a-msg-body { margin-top: 5px; color: var(--text); line-height: 1.5; }
.a2a-msg-body .part + .part { margin-top: 8px; }
.a2a-msg-status { margin-left: 7px; font-size: 10.5px; color: var(--faint); text-transform: none; letter-spacing: 0; }
.a2a-reasoning {
    padding: 7px 9px; border-left: 2px solid var(--border);
    color: var(--muted); font-size: 12px; line-height: 1.45; white-space: pre-wrap;
}
.a2a-placeholder {
    flex: 1; display: grid; place-content: center; gap: 8px;
    padding: 30px; text-align: center;
}
.a2a-placeholder strong { font-size: 14px; font-weight: 600; color: var(--text); }
.a2a-placeholder span { max-width: 380px; color: var(--faint); font-size: 12.5px; line-height: 1.5; }
@media (max-width: 760px) {
    .a2a-body { grid-template-columns: 1fr; }
    .a2a-card { max-height: 320px; }
}
`;

const sourceLabels = {
    antigravity: "Antigravity",
    "claude-code": "Claude Code",
    claude: "Claude Code",
    a2a: "A2A",
    mcp: "A2A",
};

function sourceLabel(raw) {
    if (!raw) return "A2A";
    const key = String(raw).trim().toLowerCase();
    return sourceLabels[key] || raw;
}

const timeFmt = new Intl.DateTimeFormat(undefined, {hour: "numeric", minute: "2-digit"});
const dateFmt = new Intl.DateTimeFormat(undefined, {month: "short", day: "numeric"});

function formatTime(ms) {
    if (!ms) return "";
    const d = new Date(ms);
    const now = new Date();
    const sameDay = d.toDateString() === now.toDateString();
    return sameDay ? timeFmt.format(d) : dateFmt.format(d);
}

export function activate(api) {
    return api.modes.register({
        id: "a2a",
        label: "A2A",
        description: "A2A server status and sessions delegated by external agents.",
        order: 20,
        activate(root, {exit, ui}) {
            const body = ui.el("section", {className: "a2a"});
            body.append(ui.el("style", {textContent: CSS}));

            const statusPill = ui.el("span", {className: "a2a-pill off", textContent: "Offline"});
            const addrEl = ui.el("code", {className: "a2a-addr", textContent: "starting…"});
            const countEl = ui.el("span", {className: "count", textContent: "0"});
            const errorEl = ui.el("div", {className: "a2a-error", hidden: true});

            const refreshBtn = ui.el("button", {
                type: "button",
                className: "a2a-btn",
                textContent: "Refresh",
                onclick: () => refresh(),
            });
            const backBtn = ui.el("button", {
                type: "button",
                className: "a2a-btn",
                textContent: "Back to chats",
                onclick: exit,
            });

            body.append(
                ui.el("header", {className: "a2a-head"},
                    ui.el("h1", {className: "a2a-title", textContent: "A2A"}),
                    statusPill,
                    addrEl,
                    ui.el("div", {className: "a2a-head-actions"}, refreshBtn, backBtn),
                ),
                ui.el("p", {
                    className: "a2a-lead",
                    textContent: "External agents delegate tasks over the local A2A endpoint. "
                        + "Delegated sessions live here instead of Chats and Projects, and keep "
                        + "running while you switch modes.",
                }),
                errorEl,
            );

            const sessionListEl = ui.el("div", {className: "a2a-sessions"});
            const detailEl = ui.el("section", {className: "a2a-card a2a-detail"});
            body.append(ui.el("div", {className: "a2a-body"},
                ui.el("aside", {className: "a2a-card"},
                    ui.el("div", {className: "a2a-card-head"},
                        ui.el("span", {textContent: "Delegated sessions"}),
                        countEl,
                    ),
                    sessionListEl,
                ),
                detailEl,
            ));
            root.append(body);

            let status = {listening: false, addr: ""};
            let sessions = [];
            let selectedId = "";
            let detail = null;
            let busy = false;

            function paintStatus() {
                statusPill.textContent = status.listening ? "Listening" : "Offline";
                statusPill.className = `a2a-pill ${status.listening ? "on" : "off"}`;
                addrEl.textContent = status.addr || "not listening";
                addrEl.title = status.addr ? `http://${status.addr}` : "The A2A server is not listening";
            }

            function paintList() {
                countEl.textContent = String(sessions.length);
                sessionListEl.replaceChildren();
                if (sessions.length === 0) {
                    sessionListEl.append(ui.el("div", {
                        className: "a2a-empty",
                        textContent: "No delegated sessions yet. Point an external agent at the "
                            + "A2A endpoint and its tasks will show up here.",
                    }));
                    return;
                }
                for (const s of sessions) {
                    const row = ui.el("button", {
                        type: "button",
                        className: `a2a-session${s.id === selectedId ? " on" : ""}`,
                    });
                    row.setAttribute("aria-current", String(s.id === selectedId));

                    const top = ui.el("div", {className: "a2a-session-top"});
                    if (s.live) top.append(ui.el("span", {className: "a2a-dot", title: "Streaming"}));
                    top.append(ui.el("span", {className: "a2a-session-title", textContent: s.title || "Untitled task"}));

                    const meta = ui.el("div", {className: "a2a-session-meta"},
                        ui.el("span", {className: "a2a-src", textContent: sourceLabel(s.source)}),
                        ui.el("span", {textContent: formatTime(s.updatedAt)}),
                        ui.el("span", {textContent: `${s.count} message${s.count === 1 ? "" : "s"}`}),
                    );
                    row.append(top, meta);
                    row.addEventListener("click", () => select(s.id));
                    sessionListEl.append(row);
                }
            }

            function messageNode(ui, m) {
                const wrap = ui.el("div", {className: `a2a-msg ${m.role || "assistant"}`});
                const head = ui.el("div", {},
                    ui.el("span", {className: "a2a-msg-role", textContent: m.role || "assistant"}),
                );
                if (m.status && m.status !== "done" && m.status !== "complete") {
                    head.append(ui.el("span", {className: "a2a-msg-status", textContent: m.status}));
                }
                const content = ui.el("div", {className: "a2a-msg-body"});
                const parts = m.parts ?? [];
                for (const part of parts) {
                    if (!part) continue;
                    if (part.type === "tool_call") {
                        content.append(ui.toolCard(part));
                    } else if ((part.type === "text" || !part.type) && part.text) {
                        // Plain string input renders any role; the part-object form
                        // only renders assistant text.
                        content.append(ui.markdown(part.text));
                    } else if (part.type === "reasoning" && part.text) {
                        content.append(ui.el("div", {className: "a2a-reasoning", textContent: part.text}));
                    } else if (part.text) {
                        content.append(ui.el("pre", {textContent: part.text}));
                    }
                }
                if (parts.length === 0 && m.text) content.append(ui.markdown(m.text));
                wrap.append(head, content);
                return wrap;
            }

            function paintDetail() {
                const keepScroll = detailEl.scrollHeight - detailEl.scrollTop - detailEl.clientHeight < 80;
                detailEl.replaceChildren();

                if (!selectedId) {
                    detailEl.append(ui.el("div", {className: "a2a-placeholder"},
                        ui.el("strong", {textContent: "Select a delegated session"}),
                        ui.el("span", {
                            textContent: "Its transcript is read-only. External agents keep sending and "
                                + "receiving on the same A2A context.",
                        }),
                    ));
                    return;
                }

                if (!detail?.session) {
                    detailEl.append(ui.el("div", {className: "a2a-placeholder"},
                        ui.el("strong", {textContent: detail?.error ? "Could not load session" : "Loading…"}),
                        detail?.error ? ui.el("span", {textContent: detail.error}) : ui.el("span", {textContent: ""}),
                    ));
                    return;
                }

                const s = detail.session;
                const source = sourceLabel(s.meta?.["a2a.source"]);
                const sub = ui.el("div", {className: "a2a-detail-sub"},
                    ui.el("span", {className: "a2a-src", textContent: source}),
                    ui.el("code", {textContent: s.id}),
                    ui.el("span", {textContent: `${s.messages?.length ?? 0} messages`}),
                );
                if (detail.live) sub.append(ui.el("span", {className: "a2a-pill on", textContent: "Streaming"}));
                detailEl.append(ui.el("div", {className: "a2a-detail-head"},
                    ui.el("h2", {className: "a2a-detail-title", textContent: s.title || "Untitled task"}),
                    sub,
                ));

                const transcript = ui.el("div", {className: "a2a-transcript"});
                const messages = s.messages ?? [];
                if (messages.length === 0) {
                    transcript.append(ui.el("div", {className: "a2a-empty", textContent: "No messages yet."}));
                } else {
                    for (const m of messages) transcript.append(messageNode(ui, m));
                }
                detailEl.append(transcript);
                if (keepScroll) detailEl.scrollTop = detailEl.scrollHeight;
            }

            async function select(id) {
                selectedId = id;
                detail = null;
                paintList();
                paintDetail();
                await loadDetail();
            }

            async function loadDetail() {
                if (!selectedId) return;
                try {
                    detail = await api.call("ui.session", {id: selectedId});
                } catch (e) {
                    detail = {error: String(e?.message ?? e)};
                }
                paintDetail();
            }

            async function refresh() {
                if (busy) return;
                busy = true;
                let failed = "";
                try {
                    status = await api.call("ui.status").catch((e) => {
                        failed = String(e?.message ?? e);
                        return status;
                    }) ?? status;
                    const list = await api.call("ui.sessions").catch((e) => {
                        failed = String(e?.message ?? e);
                        return null;
                    });
                    if (list) sessions = Array.isArray(list.sessions) ? list.sessions : [];
                    paintStatus();
                    paintList();

                    if (selectedId) {
                        const row = sessions.find((s) => s.id === selectedId);
                        if (!row) {
                            selectedId = "";
                            detail = null;
                            paintDetail();
                        } else if (!detail || detail.live || detail.error) {
                            await loadDetail();
                        }
                    }
                } finally {
                    errorEl.hidden = !failed;
                    errorEl.textContent = failed;
                    busy = false;
                }
            }

            const timer = setInterval(refresh, 2000);
            paintDetail();
            refresh();

            return () => clearInterval(timer);
        },
    });
}
