// Core renderer for "notice" parts: a system notice about the conversation
// (for example "Conversation compacted") rather than part of it. A slim, muted
// row with a status icon and title; the part's text (Markdown) is a detail that
// stays hidden until the user expands it.
//   part.data = {title, status: "running" | "done" | "error", detailLabel?}

import {renderMarkdown} from "./markdown.js";
import {view} from "./parts.js";

const ICONS = {
    done: '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M5 12.5l4.5 4.5L19 7.5"/></svg>',
    error: '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 8v5M12 16.5v.5"/><circle cx="12" cy="12" r="9"/></svg>',
};

/** True when every part of a message is a notice (it then renders without message chrome). */
export function isNoticeOnly(message) {
    const parts = message?.parts ?? [];
    return parts.length > 0 && parts.every((p) => p.type === "notice");
}

export const createNoticePart = view("chat.notice", "Notice about the conversation, such as a compaction", (part) => {
    const el = document.createElement("div");
    el.className = "part notice";
    el.dataset.partId = part.id;

    const row = document.createElement("div");
    row.className = "notice-row";
    const icon = document.createElement("span");
    icon.className = "notice-icon";
    const title = document.createElement("span");
    title.className = "notice-title";
    const toggle = document.createElement("button");
    toggle.type = "button";
    toggle.className = "notice-toggle";
    row.append(icon, title, toggle);

    const detail = document.createElement("div");
    detail.className = "notice-detail md";
    detail.hidden = true;
    el.append(row, detail);

    let open = false;
    let latest = part;
    let painted = null;
    const paintDetail = () => {
        const t = latest.text ?? "";
        if (open && t !== painted) {
            painted = t;
            detail.innerHTML = renderMarkdown(t);
        }
    };
    toggle.addEventListener("click", () => {
        open = !open;
        detail.hidden = !open;
        render();
    });

    function render() {
        const d = latest.data ?? {};
        const status = d.status || "done";
        el.dataset.status = status;
        icon.innerHTML = status === "running" ? '<span class="notice-spinner"></span>' : (ICONS[status] ?? ICONS.done);
        title.textContent = d.title || "Notice";
        const hasDetail = Boolean((latest.text ?? "").trim()) && status !== "running";
        toggle.hidden = !hasDetail;
        toggle.textContent = open ? "Hide" : (d.detailLabel || "Show details");
        if (!hasDetail) {
            open = false;
            detail.hidden = true;
        }
        paintDetail();
    }

    el._update = (p) => {
        latest = p;
        render();
    };
    render();
    return el;
});
