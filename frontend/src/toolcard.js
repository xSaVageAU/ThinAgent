// Core renderer for tool_call message parts.

import {view} from "./parts.js";

function argSummary(rawArgs) {
    try {
        const a = typeof rawArgs === "string" ? JSON.parse(rawArgs) : rawArgs;
        if (!a || typeof a !== "object") return "";
        if (a.path) return a.path;
        if (a.command) return a.command.length > 60 ? a.command.slice(0, 60) + "…" : a.command;
        const keys = Object.keys(a);
        if (keys.length) return String(a[keys[0]]).slice(0, 50);
    } catch {
        // ignore
    }
    return "";
}

function prettyArgs(rawArgs) {
    try {
        const a = typeof rawArgs === "string" ? JSON.parse(rawArgs) : rawArgs;
        return JSON.stringify(a, null, 2);
    } catch {
        return String(rawArgs ?? "");
    }
}

/** Create a collapsible tool-call card for a tool_call part. */
export const createToolCardPart = view("chat.toolCard", "Card of a tool call", (part) => {
    const d = part.data ?? {};
    const status = d.status || "running";
    const details = document.createElement("details");
    details.className = "tc-card";

    const summary = document.createElement("summary");
    const dot = document.createElement("span");
    dot.className = `tc-dot ${status}`;
    const name = document.createElement("span");
    name.className = "tc-name";
    name.textContent = d.name || "tool";
    const arg = document.createElement("span");
    arg.className = "tc-arg";
    arg.textContent = argSummary(d.arguments);
    const chev = document.createElement("span");
    chev.className = "tc-chev";
    chev.setAttribute("aria-hidden", "true");
    chev.textContent = "›";
    summary.append(dot, name, arg, chev);
    details.append(summary);

    const body = document.createElement("div");
    body.className = "tc-body";

    if (d.arguments) {
        const l1 = document.createElement("div");
        l1.className = "tc-label";
        l1.textContent = "Arguments";
        const p1 = document.createElement("pre");
        p1.className = "tc-pre";
        p1.textContent = prettyArgs(d.arguments);
        body.append(l1, p1);
    }
    if (d.output !== undefined) {
        const l2 = document.createElement("div");
        l2.className = "tc-label";
        l2.textContent = status === "error" ? "Error" : "Output";
        const p2 = document.createElement("pre");
        p2.className = "tc-pre";
        p2.textContent = d.output;
        body.append(l2, p2);
    }
    details.append(body);
    return details;
});
