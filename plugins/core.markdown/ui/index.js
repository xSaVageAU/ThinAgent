// Core UI plugin: lightweight, safe, streaming-friendly Markdown renderer for assistant text parts.

function esc(s) {
    return s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");
}

function renderInline(text) {
    // Extract inline code spans first so markdown syntax inside backticks is untouched.
    const codes = [];
    let s = text.replace(/`([^`\n]+)`/g, (_, code) => {
        const idx = codes.length;
        codes.push(`<code>${esc(code)}</code>`);
        return `\x00CODE${idx}\x00`;
    });
    s = esc(s);
    // Links [label](https://...)
    s = s.replace(/\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)/g, (_, label, url) => {
        return `<a href="${url}" data-wml-openURL="${url}" target="_blank" rel="noopener">${label}</a>`;
    });
    // Bold, italic, strikethrough
    s = s.replace(/\*\*([^*]+)\*\*/g, "<strong>$1</strong>");
    s = s.replace(/__([^_]+)__/g, "<strong>$1</strong>");
    s = s.replace(/(?<!\*)\*([^*\n]+)\*(?!\*)/g, "<em>$1</em>");
    s = s.replace(/~~([^~]+)~~/g, "<del>$1</del>");
    // Restore inline code spans
    s = s.replace(/\x00CODE(\d+)\x00/g, (_, i) => codes[Number(i)]);
    return s;
}

function renderMarkdown(src) {
    const text = (src ?? "").replace(/\r\n/g, "\n");
    const lines = text.split("\n");
    const out = [];
    let i = 0;

    while (i < lines.length) {
        const line = lines[i];

        // Fenced code block ```lang
        const fence = line.match(/^```([\w.+-]*)\s*$/);
        if (fence) {
            const lang = fence[1] || "";
            const codeLines = [];
            i++;
            while (i < lines.length && !/^```\s*$/.test(lines[i])) {
                codeLines.push(lines[i]);
                i++;
            }
            if (i < lines.length) i++; // consume closing ```
            const rawCode = codeLines.join("\n");
            out.push(
                `<div class="md-code">` +
                `<div class="md-code-head"><span>${esc(lang || "code")}</span>` +
                `<button type="button" class="md-copy">Copy</button></div>` +
                `<pre><code>${esc(rawCode)}</code></pre></div>`,
            );
            continue;
        }

        // Blank line
        if (line.trim() === "") {
            i++;
            continue;
        }

        // Heading
        const h = line.match(/^(#{1,4})\s+(.+)$/);
        if (h) {
            const lvl = h[1].length;
            out.push(`<h${lvl}>${renderInline(h[2].trim())}</h${lvl}>`);
            i++;
            continue;
        }

        // Horizontal rule
        if (/^(\s*[-*_]\s*){3,}$/.test(line)) {
            out.push("<hr>");
            i++;
            continue;
        }

        // Blockquote
        if (/^>\s?/.test(line)) {
            const bq = [];
            while (i < lines.length && /^>\s?/.test(lines[i])) {
                bq.push(renderInline(lines[i].replace(/^>\s?/, "")));
                i++;
            }
            out.push(`<blockquote>${bq.join("<br>")}</blockquote>`);
            continue;
        }

        // Unordered list
        if (/^\s*[-*+]\s+/.test(line)) {
            const items = [];
            while (i < lines.length && /^\s*[-*+]\s+/.test(lines[i])) {
                items.push(`<li>${renderInline(lines[i].replace(/^\s*[-*+]\s+/, ""))}</li>`);
                i++;
            }
            out.push(`<ul>${items.join("")}</ul>`);
            continue;
        }

        // Ordered list
        if (/^\s*\d+\.\s+/.test(line)) {
            const items = [];
            while (i < lines.length && /^\s*\d+\.\s+/.test(lines[i])) {
                items.push(`<li>${renderInline(lines[i].replace(/^\s*\d+\.\s+/, ""))}</li>`);
                i++;
            }
            out.push(`<ol>${items.join("")}</ol>`);
            continue;
        }

        // Paragraph (group consecutive plain lines)
        const para = [];
        while (
            i < lines.length &&
            lines[i].trim() !== "" &&
            !/^```/.test(lines[i]) &&
            !/^#{1,4}\s+/.test(lines[i]) &&
            !/^>\s?/.test(lines[i]) &&
            !/^\s*[-*+]\s+/.test(lines[i]) &&
            !/^\s*\d+\.\s+/.test(lines[i])
        ) {
            para.push(renderInline(lines[i]));
            i++;
        }
        if (para.length) out.push(`<p>${para.join("<br>")}</p>`);
    }

    return out.join("");
}

export function activate(api) {
    const style = document.createElement("style");
    style.textContent = `
.md { white-space: normal; line-height: 1.6; }
.md > :first-child { margin-top: 0; }
.md > :last-child { margin-bottom: 0; }
.md p { margin: 0.55em 0; }
.md h1, .md h2, .md h3, .md h4 { margin: 0.9em 0 0.4em; font-weight: 600; line-height: 1.3; }
.md h1 { font-size: 1.25em; }
.md h2 { font-size: 1.12em; }
.md h3 { font-size: 1.03em; }
.md h4 { font-size: 0.98em; color: var(--muted); }
.md ul, .md ol { margin: 0.45em 0; padding-left: 1.4em; }
.md li { margin: 0.2em 0; }
.md blockquote {
    margin: 0.6em 0; padding: 4px 12px;
    border-left: 3px solid var(--border); color: var(--muted);
}
.md hr { border: 0; border-top: 1px solid var(--border); margin: 0.9em 0; }
.md a { color: var(--accent); text-decoration: none; }
.md a:hover { text-decoration: underline; }
.md code {
    padding: 1px 5px; border-radius: 5px;
    background: var(--surface); border: 1px solid var(--border);
    font: 0.9em ui-monospace, Consolas, monospace;
}
.md-code {
    margin: 0.7em 0; border: 1px solid var(--border); border-radius: 10px;
    background: var(--sidebar-bg); overflow: hidden;
}
.md-code-head {
    display: flex; align-items: center; justify-content: space-between;
    padding: 5px 10px; border-bottom: 1px solid var(--border);
    font-size: 11px; color: var(--faint); font-family: ui-monospace, Consolas, monospace;
}
.md-copy {
    border: 0; background: none; color: var(--muted); font-size: 11px;
    padding: 2px 6px; border-radius: 5px; cursor: pointer;
}
.md-copy:hover { background: var(--surface-hover); color: var(--text); }
.md-code pre {
    margin: 0; padding: 10px 12px; overflow-x: auto;
    white-space: pre; font: 12.5px/1.5 ui-monospace, Consolas, monospace;
}
.md-code pre code { padding: 0; border: 0; background: none; font-size: inherit; }
`;
    document.head.append(style);

    api.messages.registerRenderer("text", (part, message) => {
        // Keep user prompts and plugin slash-command outputs verbatim plain text.
        if (message.role !== "assistant" || message.source) return null;

        const el = document.createElement("div");
        el.className = "part part-text md";
        let lastText = null;
        let rafPending = false;
        let latestPart = part;

        const paint = () => {
            rafPending = false;
            const t = latestPart.text ?? "";
            if (t === lastText) return;
            lastText = t;
            el.innerHTML = renderMarkdown(t);
        };

        el.addEventListener("click", async (e) => {
            const btn = e.target.closest(".md-copy");
            if (!btn) return;
            const code = btn.closest(".md-code")?.querySelector("pre code")?.textContent ?? "";
            await navigator.clipboard.writeText(code).catch(() => {});
            btn.textContent = "Copied";
            setTimeout(() => (btn.textContent = "Copy"), 1200);
        });

        el._update = (updatedPart) => {
            latestPart = updatedPart;
            if (!rafPending) {
                rafPending = true;
                requestAnimationFrame(paint);
            }
        };

        paint();
        return el;
    });

    return () => {
        style.remove();
    };
}
