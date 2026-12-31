// Core UI plugin: the MCP servers, on this plugin's card in Settings > Integrations.

const STATES = {
    connected: {label: "Connected", dot: "running"},
    connecting: {label: "Connecting…", dot: "starting"},
    "signing-in": {label: "Waiting for sign-in in the browser…", dot: "starting"},
    "sign-in": {label: "Sign-in required", dot: "attention"},
    failed: {label: "Connection failed", dot: "failed"},
    disabled: {label: "Disabled", dot: "disabled"},
};
const TYPES = [{id: "stdio", label: "Local"}, {id: "http", label: "HTTP"}, {id: "sse", label: "SSE (legacy)"}];
const IMPORT_EXAMPLE = `{
  "mcpServers": {
    "filesystem": {
      "command": "npx",
      "args": ["-y", "@modelcontextprotocol/server-filesystem", "C:\\\\Data"]
    }
  }
}`;

export function activate(api) {
    const {el, field, seg, toggle} = api.ui.widgets;
    const style = el("style", {textContent: `
.mcp-list { display: flex; flex-direction: column; border-top: 1px solid var(--border); }
.mcp-server { display: flex; flex-direction: column; gap: 8px; padding: 12px 0; }
.mcp-server + .mcp-server { border-top: 1px solid var(--border); }
.mcp-row { display: flex; align-items: center; gap: 8px; }
.mcp-row .dot { flex: 0 0 auto; }
.dot.attention { background: #d8a03c; }
.mcp-text { flex: 1; min-width: 0; font-size: 13.5px; }
.mcp-text .hint { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.mcp-tools > summary { cursor: pointer; color: var(--muted); font-size: 12.5px; }
.mcp-tools .tool-list { margin-top: 6px; }
.mcp-tools .tool-check { display: flex; align-items: baseline; gap: 8px; padding: 3px 0; font-size: 13px; cursor: pointer; }
dialog.mcp-dialog { width: min(560px, calc(100vw - 32px)); max-height: calc(100vh - 48px); overflow-y: auto; }
.mcp-dialog textarea { font: 12.5px/1.5 ui-monospace, Consolas, monospace; }
.mcp-pairs { display: flex; flex-direction: column; align-items: flex-start; gap: 6px; }
.mcp-pairs .field-row { width: 100%; }
.mcp-advanced > summary { cursor: pointer; color: var(--muted); font-size: 12.5px; }
.mcp-advanced[open] > summary { margin-bottom: 12px; }
.mcp-advanced .field + .field { margin-top: 14px; }
`});
    document.head.append(style);

    /** @type {any[] | null} null until the first answer */
    let servers = null;
    let listError = "";
    /** What the settings page currently shows; a redrawn card brings a new one. */
    let box = null;
    const open = new Set(); // servers whose tools are shown
    const dialogs = new Set();

    const message = (e) => String(e?.message ?? e);
    const button = (label, onclick, className = "btn-subtle") => el("button", {type: "button", className, textContent: label, onclick});

    let seq = 0;
    async function refresh() {
        const n = ++seq;
        try {
            const res = await api.call("servers.list", {});
            if (n !== seq) return;
            servers = res?.servers ?? [];
            listError = "";
        } catch (e) {
            if (n !== seq) return;
            listError = message(e);
        }
        draw();
    }

    /** Run something for a server; an error is shown above the list. */
    async function act(method, params) {
        try {
            await api.call(method, params);
            await refresh();
        } catch (e) {
            await refresh();
            listError = message(e);
            draw();
        }
    }

    // ----- List --------------------------------------------------------------

    function toolList(s) {
        const on = s.tools.filter((t) => t.enabled).length;
        const details = el("details", {className: "mcp-tools", open: open.has(s.name)},
            el("summary", {textContent: on === s.tools.length ? `${on} tools` : `${on} of ${s.tools.length} tools enabled`}));
        details.addEventListener("toggle", () => details.open ? open.add(s.name) : open.delete(s.name));
        details.append(el("div", {className: "tool-list"}, ...s.tools.map((t) => {
            const input = el("input", {type: "checkbox", checked: t.enabled});
            input.addEventListener("change", () => act("servers.setTool", {name: s.name, tool: t.name, enabled: input.checked}));
            const summary = (t.description ?? "").split("\n")[0].split(/(?<=\.)\s/)[0];
            return el("label", {className: "tool-check", title: t.description ?? ""}, input,
                el("span", {}, t.name, summary ? el("span", {className: "hint", textContent: ` ${summary}`}) : ""));
        })));
        return details;
    }

    function serverRow(s) {
        const state = STATES[s.state] ?? {label: s.state, dot: ""};
        const where = s.type === "stdio" ? [s.command, ...(s.args ?? [])].join(" ") : s.url;
        const buttons = [];
        if (s.state === "sign-in") buttons.push(button("Sign in", () => act("servers.signIn", {name: s.name})));
        if (s.state === "signing-in") buttons.push(button("Cancel", () => act("servers.reconnect", {name: s.name})));
        if (s.state === "failed") buttons.push(button("Reconnect", () => act("servers.reconnect", {name: s.name})));
        if (s.state === "connected" && s.signedIn) buttons.push(button("Sign out", () => act("servers.signOut", {name: s.name})));
        const row = el("div", {className: "mcp-server"},
            el("div", {className: "mcp-row"},
                el("span", {className: `dot ${state.dot}`}),
                el("div", {className: "mcp-text"},
                    el("div", {className: "plugin-title"}, s.name, el("span", {className: "badge", textContent: TYPES.find((t) => t.id === s.type)?.label ?? s.type})),
                    el("div", {className: "hint", textContent: `${state.label} · ${where}`, title: where})),
                ...buttons,
                button("Edit", () => editServer(s)),
                button("Delete", () => deleteServer(s)),
                toggle(!s.disabled, (on) => act("servers.setEnabled", {name: s.name, enabled: on}), `Enable ${s.name}`)));
        row.dataset.server = s.name;
        if (s.error) row.append(el("div", {className: s.state === "sign-in" ? "hub-warn" : "hub-error", textContent: s.error[0].toUpperCase() + s.error.slice(1)}));
        if (s.state === "connected" && s.tools.length) row.append(toolList(s));
        return row;
    }

    function draw() {
        if (!box) return;
        const scroll = new Map([...box.querySelectorAll(".mcp-server")].map((r) => [r.dataset.server, r.querySelector(".tool-list")?.scrollTop ?? 0]));
        box.replaceChildren(
            el("div", {className: "group-head"},
                el("div", {className: "section-title", textContent: "Servers"}),
                el("div", {className: "field-row"}, button("Import JSON", importServers), button("+ Add server", () => editServer(null)))),
            ...(listError ? [el("div", {className: "hub-error", role: "alert", textContent: listError})] : []),
            servers?.length ? el("div", {className: "mcp-list"}, ...servers.map(serverRow))
                : el("div", {className: "hint", textContent: servers ? "No servers configured." : "Loading…"}));
        for (const r of box.querySelectorAll(".mcp-server")) {
            const list = r.querySelector(".tool-list");
            if (list) list.scrollTop = scroll.get(r.dataset.server) ?? 0;
        }
    }

    api.core.override("settings.pluginCard", (next, info, ...rest) => {
        const card = next(info, ...rest);
        if (info.manifest.id !== api.id || !info.enabled || info.state !== "running") return card;
        box = el("div", {className: "settings-group"});
        card.append(box);
        draw();
        return card;
    });

    // ----- Dialogs -----------------------------------------------------------

    /** A dialog whose main button runs submit(); it stays open while that fails. */
    function openDialog(title, content, submitLabel, submit) {
        const problem = el("div", {className: "hub-error", hidden: true, role: "alert"});
        const dialog = el("dialog", {className: "modal mcp-dialog"});
        const ok = el("button", {type: "submit", className: "pd-save", textContent: submitLabel});
        const form = el("form", {className: "pd-form"},
            el("div", {className: "pd-title", textContent: title}), ...content, problem,
            el("div", {className: "pd-actions"}, button("Cancel", () => dialog.close()), ok));
        form.addEventListener("submit", async (e) => {
            e.preventDefault();
            ok.disabled = true;
            try {
                await submit();
                dialog.close();
                refresh();
            } catch (err) {
                problem.textContent = message(err);
                problem.hidden = false;
            }
            ok.disabled = false;
        });
        dialog.append(form);
        dialog.setAttribute("aria-label", title);
        dialog.addEventListener("keydown", (e) => e.stopPropagation()); // keep app shortcuts out
        dialog.addEventListener("close", () => {
            dialogs.delete(dialog);
            dialog.remove();
        });
        dialogs.add(dialog);
        document.body.append(dialog);
        dialog.showModal();
        return dialog;
    }

    function deleteServer(s) {
        openDialog(`Delete ${s.name}?`,
            [el("div", {className: "confirm-text", textContent: "The server's settings, saved credentials, and sign-in will be deleted."})],
            "Delete", () => api.call("servers.delete", {name: s.name}));
    }

    function importServers() {
        const input = el("textarea", {className: "text", rows: 12, spellcheck: false, placeholder: IMPORT_EXAMPLE});
        openDialog("Import MCP servers", [
            field("Configuration (JSON)", input, undefined, "The mcpServers format used by Claude Desktop, Cursor, and other MCP clients."),
            el("div", {className: "hint", textContent: "Local servers are programs that start immediately and run with the permissions of the current user."}),
        ], "Import", () => api.call("servers.import", {text: input.value}));
        input.focus();
    }

    /** Rows of name and value. Saved values are not shown; an untouched one is kept. */
    function pairs(names, namePlaceholder) {
        const rows = el("div", {className: "mcp-pairs"});
        const add = button("+ Add", () => rows.insertBefore(line("", false), add).querySelector("input").focus());
        function line(name, saved) {
            const key = el("input", {type: "text", className: "text", value: name, placeholder: namePlaceholder, spellcheck: false, ariaLabel: "Name"});
            const value = el("input", {type: "password", className: "text", autocomplete: "off", ariaLabel: "Value", placeholder: saved ? "•••••••• (saved)" : "Value"});
            let touched = !saved;
            value.addEventListener("input", () => (touched = true));
            key.addEventListener("input", () => {
                touched = true;
                value.placeholder = "Value";
            });
            const row = el("div", {className: "field-row"}, key, value, button("Remove", () => row.remove()));
            row.read = () => ({name: key.value.trim(), value: touched ? value.value : null});
            return row;
        }
        rows.append(...names.map((n) => line(n, true)), add);
        rows.read = () => [...rows.children].filter((r) => r.read).map((r) => r.read()).filter((r) => r.name || r.value);
        return rows;
    }

    function editServer(s) {
        const text = (value, placeholder = "") => el("input", {type: "text", className: "text", value: value ?? "", placeholder, spellcheck: false});
        const name = text(s?.name, "e.g. github");
        let type = s?.type ?? "stdio";

        const command = text(s?.command, "e.g. npx");
        const args = el("textarea", {className: "text", rows: 4, spellcheck: false, value: (s?.args ?? []).join("\n"), placeholder: "-y\n@modelcontextprotocol/server-everything"});
        const cwd = text(s?.cwd, "User folder");
        const env = pairs(s?.env ?? [], "Name");
        const local = [
            field("Command", command),
            field("Arguments", args, undefined, "One per line. Stored unencrypted: use environment variables for credentials."),
            field("Environment variables", env, undefined, "Values are stored encrypted via Windows DPAPI."),
            field("Working directory", cwd),
        ];

        const url = text(s?.url, "https://example.com/mcp");
        const headers = pairs(s?.headers ?? [], "e.g. Authorization");
        const clientId = text(s?.oauthClientId);
        const secret = el("input", {type: "password", className: "text", autocomplete: "off", placeholder: s?.hasClientSecret ? "•••••••• (saved)" : "Not set"});
        let secretTouched = false;
        secret.addEventListener("input", () => (secretTouched = true));
        const oauth = el("details", {className: "mcp-advanced", open: Boolean(s?.oauthClientId)},
            el("summary", {textContent: "OAuth client"}),
            field("Client ID", clientId, undefined, "Only for servers without automatic client registration. Redirect URL: http://localhost:19421/callback"),
            field("Client secret", secret, undefined, "Stored encrypted via Windows DPAPI."));
        const remote = [
            field("URL", url),
            field("Headers", headers, undefined, "Optional. Servers that use OAuth offer sign-in after they are added. Values are stored encrypted via Windows DPAPI."),
            oauth,
        ];

        const show = () => {
            for (const f of local) f.hidden = type !== "stdio";
            for (const f of remote) f.hidden = type === "stdio";
            for (const f of [...local, ...remote]) f.style.display = f.hidden ? "none" : "";
            if (type === "sse") oauth.style.display = "none";
        };
        const picker = seg(TYPES, type, (id) => {
            type = id;
            show();
        });
        show();
        openDialog(s ? `Edit ${s.name}` : "Add MCP server",
            [field("Name", name), field("Type", picker, undefined, "Local: a program on this computer. HTTP: a remote server."), ...local, ...remote],
            s ? "Save" : "Add", () => api.call("servers.save", {
                original: s?.name ?? "",
                name: name.value,
                config: {
                    type,
                    command: command.value,
                    args: args.value.split("\n").map((a) => a.trim()).filter(Boolean),
                    cwd: cwd.value,
                    url: url.value,
                    oauthClientId: type === "http" ? clientId.value : "",
                },
                env: type === "stdio" ? env.read() : [],
                headers: type === "stdio" ? [] : headers.read(),
                clientSecret: secretTouched ? secret.value : null,
            }));
        name.focus();
    }

    api.events.on("servers.changed", refresh);
    refresh();
    return () => {
        style.remove();
        for (const d of [...dialogs]) d.close();
    };
}
