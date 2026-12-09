// Test mode: a minimal, self-contained full-window UI owned by a plugin.
// It demonstrates api.modes.register, the ctx.ui helpers (core Markdown and
// tool-call card renderers), inherited theme tokens, plugin storage, settings,
// and chat session observation. Replace all of this when building a real mode.

const CSS = `
.tm {
    min-height: 100%;
    padding: 22px 26px 40px;
    font-size: 13px;
}
.tm-head { display: flex; align-items: center; gap: 10px; margin-bottom: 6px; }
.tm-title { margin: 0; font-size: 20px; font-weight: 600; letter-spacing: -0.01em; }
.tm-badge {
    padding: 2px 8px; border-radius: 999px;
    background: rgba(var(--accent-rgb), 0.16); color: var(--accent);
    font-size: 11px; font-weight: 600;
}
.tm-plugin { font: 11px ui-monospace, Consolas, monospace; color: var(--faint); }
.tm-exit {
    margin-left: auto;
    padding: 6px 12px; border: 1px solid var(--border); border-radius: 8px;
    background: var(--surface); color: var(--text); font-size: 12.5px;
}
.tm-exit:hover { background: var(--surface-hover); }
.tm-lead { margin: 0 0 18px; max-width: 720px; color: var(--muted); line-height: 1.5; }
.tm-grid {
    display: grid; gap: 14px; align-items: start;
    grid-template-columns: repeat(auto-fit, minmax(280px, 1fr));
}
.tm-card {
    padding: 14px 16px; border: 1px solid var(--border); border-radius: 12px;
    background: var(--surface);
}
.tm-card h2 {
    margin: 0 0 10px; font-size: 11px; font-weight: 600;
    letter-spacing: 0.06em; text-transform: uppercase; color: var(--faint);
}
.tm-row { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
.tm-count {
    min-width: 56px; text-align: center; font-size: 26px; font-weight: 600;
    font-variant-numeric: tabular-nums; color: var(--accent);
}
.tm-btn {
    padding: 5px 11px; border: 1px solid var(--border); border-radius: 7px;
    background: var(--sidebar-bg); color: var(--text); font-size: 12.5px;
}
.tm-btn:hover { background: var(--surface-active); }
.tm-session { color: var(--text); line-height: 1.5; }
.tm-greeting { margin-bottom: 8px; font-size: 15px; font-weight: 500; }
.tm-input {
    width: 100%; padding: 7px 10px; border: 1px solid var(--border); border-radius: 8px;
    background: var(--bg); color: var(--text); outline: none;
}
.tm-input:focus { border-color: rgba(var(--accent-rgb), 0.55); }
.tm-swatches { display: flex; gap: 8px; }
.tm-swatch {
    flex: 1; height: 42px; border: 1px solid var(--border); border-radius: 8px;
}
.tm-hint { margin: 8px 0 0; color: var(--faint); font-size: 11.5px; line-height: 1.4; }
`;

export function activate(api) {
    return api.modes.register({
        id: "sandbox",
        label: "Test mode",
        description: "A plugin-owned sandbox interface built from core parts.",
        order: 100,
        activate(root, {exit, ui}) {
            const body = ui.el("section", {className: "tm"});
            body.append(ui.el("style", {textContent: CSS}));

            // ----- Header ----------------------------------------------------
            const head = ui.el("header", {className: "tm-head"},
                ui.el("h1", {className: "tm-title", textContent: "Test mode"}),
                ui.el("span", {className: "tm-badge", textContent: "plugin-owned UI"}),
                ui.el("span", {className: "tm-plugin", textContent: api.id}),
                ui.el("button", {
                    type: "button",
                    className: "tm-exit",
                    textContent: "Back to default mode",
                    onclick: exit,
                }),
            );
            body.append(head, ui.el("p", {
                className: "tm-lead",
                textContent: "This whole workspace belongs to the plugin. The top bar, window controls, and theme "
                    + "tokens are still core; everything below is built here. Switch modes from ThinAgent → Modes.",
            }));

            const grid = ui.el("div", {className: "tm-grid"});

            // ----- Persisted counter ----------------------------------------
            const count = ui.el("span", {className: "tm-count", textContent: "0"});
            let n = 0;
            const setCount = (value) => {
                n = Number(value) || 0;
                count.textContent = String(n);
            };
            api.storage.get("count").then(setCount).catch(() => {});
            const bump = (delta) => {
                setCount(n + delta);
                api.storage.set("count", n).catch(() => {});
            };
            grid.append(ui.el("section", {className: "tm-card"},
                ui.el("h2", {textContent: "Plugin storage"}),
                ui.el("div", {className: "tm-row"},
                    count,
                    ui.el("button", {type: "button", className: "tm-btn", textContent: "+1", onclick: () => bump(1)}),
                    ui.el("button", {type: "button", className: "tm-btn", textContent: "−1", onclick: () => bump(-1)}),
                    ui.el("button", {type: "button", className: "tm-btn", textContent: "Reset", onclick: () => bump(-n)}),
                ),
                ui.el("p", {className: "tm-hint", textContent: "Persisted through api.storage; survives mode switches and restarts."}),
            ));

            // ----- Live session context -------------------------------------
            const sessionInfo = ui.el("div", {className: "tm-session"});
            const paintSession = (session) => {
                sessionInfo.textContent = session
                    ? `${session.title || "Untitled chat"} — ${session.messages?.length ?? 0} message(s)`
                    : "No active chat session.";
            };
            paintSession(api.chat.getSession());
            const offSession = api.chat.onSessionChange(paintSession);
            grid.append(ui.el("section", {className: "tm-card"},
                ui.el("h2", {textContent: "Chat context"}),
                sessionInfo,
                ui.el("p", {className: "tm-hint", textContent: "A mode can observe the shell's active session without rendering the chat UI."}),
            ));

            // ----- Core Markdown renderer ------------------------------------
            grid.append(ui.el("section", {className: "tm-card"},
                ui.el("h2", {textContent: "Core Markdown"}),
                ui.markdown(
                    "**Core renderer, plugin layout.**\n\n"
                    + "- `ctx.ui.markdown()` reuses the default mode's safe renderer\n"
                    + "- Links, `code`, lists, and fenced blocks work\n\n"
                    + "```js\napi.modes.register({ id, label, activate });\n```",
                ),
            ));

            // ----- Core tool-call card ---------------------------------------
            grid.append(ui.el("section", {className: "tm-card"},
                ui.el("h2", {textContent: "Core tool card"}),
                ui.toolCard({
                    id: "sample-tool",
                    type: "tool_call",
                    data: {
                        name: "read_file",
                        status: "done",
                        arguments: JSON.stringify({path: "AGENTS.md"}),
                        output: "# ThinAgent\n\nMinimal Windows desktop AI chat app.",
                    },
                }),
            ));

            // ----- Inherited theme tokens ------------------------------------
            const swatches = ui.el("div", {className: "tm-swatches"});
            for (const [token, label] of [
                ["--accent", "accent"],
                ["--bg", "bg"],
                ["--surface", "surface"],
                ["--sidebar-bg", "sidebar"],
                ["--text", "text"],
            ]) {
                const sw = ui.el("div", {
                    className: "tm-swatch",
                    title: `${label}: var(${token})`,
                });
                sw.style.background = `var(${token})`;
                swatches.append(sw);
            }
            grid.append(ui.el("section", {className: "tm-card"},
                ui.el("h2", {textContent: "Theme tokens"}),
                swatches,
                ui.el("p", {className: "tm-hint", textContent: "Themes and accent choices from Settings apply here automatically."}),
            ));

            // ----- Plugin settings -------------------------------------------
            const greeting = ui.el("div", {className: "tm-greeting"});
            const paintGreeting = () => {
                greeting.textContent = api.settings.get("greeting") || "";
            };
            paintGreeting();
            const offSettings = api.settings.onChange(paintGreeting);
            const greetingInput = ui.el("input", {
                type: "text",
                className: "tm-input",
                value: api.settings.get("greeting") || "",
                ariaLabel: "Greeting",
            });
            greetingInput.addEventListener("change", () => api.settings.set("greeting", greetingInput.value));
            grid.append(ui.el("section", {className: "tm-card"},
                ui.el("h2", {textContent: "Plugin settings"}),
                greeting,
                greetingInput,
                ui.el("p", {className: "tm-hint", textContent: "Declared in plugin.json; editable here and in the Plugin Hub."}),
            ));

            body.append(grid);
            root.append(body);

            return () => {
                offSession();
                offSettings();
            };
        },
    });
}