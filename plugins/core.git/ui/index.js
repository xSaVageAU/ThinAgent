// Core UI plugin: Git status, branch, staged/unstaged/untracked files, line stats, and diff modal.

const BRANCH_ICON =
    '<svg class="git-icon" viewBox="0 0 24 24" aria-hidden="true">' +
    '<circle cx="6" cy="6" r="2.5"/><circle cx="18" cy="6" r="2.5"/><circle cx="6" cy="18" r="2.5"/>' +
    '<path d="M6 8.5v7M18 8.5c0 4-12 3-12 7"/></svg>';
const REFRESH_ICON =
    '<svg class="git-icon" viewBox="0 0 24 24" aria-hidden="true">' +
    '<path d="M20 11a8 8 0 1 0-2.3 5.7M20 5v6h-6"/></svg>';

function baseName(p) {
    const parts = String(p || "").split("/");
    return parts[parts.length - 1] || p;
}

const DIFF_TOKEN = /[\p{L}\p{N}_$]+|\s+|[^\s]/gu;

function tokenizeLine(text) {
    return text.match(DIFF_TOKEN) ?? [];
}

// LCS over tokens of a removed/added line pair. Returns per-token "changed" flags.
function diffTokens(a, b) {
    const n = a.length;
    const m = b.length;
    const del = new Array(n).fill(true);
    const add = new Array(m).fill(true);
    if (n * m > 250000) return [del, add]; // pathological line, keep it plain
    const cols = m + 1;
    const dp = new Uint32Array((n + 1) * cols);
    for (let i = n - 1; i >= 0; i--) {
        const row = i * cols;
        const next = row + cols;
        for (let j = m - 1; j >= 0; j--) {
            dp[row + j] = a[i] === b[j]
                ? dp[next + j + 1] + 1
                : Math.max(dp[next + j], dp[row + j + 1]);
        }
    }
    for (let i = 0, j = 0; i < n && j < m;) {
        if (a[i] === b[j]) {
            del[i] = false;
            add[j] = false;
            i++;
            j++;
        } else if (dp[(i + 1) * cols + j] >= dp[i * cols + j + 1]) i++;
        else j++;
    }
    // Whitespace stays plain: only differing visible tokens flare.
    for (let i = 0; i < n; i++) if (!a[i].trim()) del[i] = false;
    for (let j = 0; j < m; j++) if (!b[j].trim()) add[j] = false;
    // Bridge gaps: whitespace between two changed tokens is part of the same run.
    for (let i = 1; i < n - 1; i++) if (!a[i].trim() && del[i - 1] && del[i + 1]) del[i] = true;
    for (let j = 1; j < m - 1; j++) if (!b[j].trim() && add[j - 1] && add[j + 1]) add[j] = true;
    return [del, add];
}

// Pair each run of removed lines with the run of added lines right after it, so the
// exact changed words can be marked on both sides. Unpaired lines stay unmarked.
function annotateLineChanges(lines) {
    const marks = new Array(lines.length).fill(null);
    let i = 0;
    while (i < lines.length) {
        if (!lines[i].startsWith("-")) {
            i++;
            continue;
        }
        const dStart = i;
        while (i < lines.length && lines[i].startsWith("-")) i++;
        const aStart = i;
        while (i < lines.length && lines[i].startsWith("+")) i++;
        const pairs = Math.min(i - aStart, aStart - dStart);
        for (let k = 0; k < pairs; k++) {
            const dTokens = tokenizeLine(lines[dStart + k].slice(1));
            const aTokens = tokenizeLine(lines[aStart + k].slice(1));
            const [delMarks, addMarks] = diffTokens(dTokens, aTokens);
            marks[dStart + k] = {prefix: "-", tokens: dTokens, changed: delMarks};
            marks[aStart + k] = {prefix: "+", tokens: aTokens, changed: addMarks};
        }
    }
    return marks;
}

export function activate(api) {
    const style = document.createElement("style");
    style.textContent = `
.git-icon {
    width: 13px; height: 13px; flex: 0 0 auto;
    fill: none; stroke: currentColor; stroke-width: 1.9;
    stroke-linecap: round; stroke-linejoin: round;
}
.git-head {
    display: flex; align-items: center; justify-content: space-between; gap: 6px;
}
.git-branch {
    display: inline-flex; align-items: center; gap: 5px;
    font: 12px ui-monospace, Consolas, monospace; color: var(--text);
    min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
}
.git-ab { font-size: 11px; color: var(--faint); margin-left: 4px; }
.git-refresh {
    border: 0; background: none; color: var(--faint); padding: 3px;
    border-radius: 6px; display: grid; place-items: center; cursor: pointer;
}
.git-refresh:hover { background: var(--surface-hover); color: var(--text); }
.git-summary {
    display: flex; align-items: center; justify-content: space-between; gap: 8px;
    padding: 4px 0;
}
.git-stats {
    display: inline-flex; align-items: center; gap: 6px;
    font: 12px ui-monospace, Consolas, monospace;
}
.git-add { color: #4cc38a; }
.git-del { color: #e5736b; }
.git-btn {
    border: 1px solid var(--border); background: var(--surface); color: var(--muted);
    border-radius: 6px; padding: 2px 8px; font-size: 11px; cursor: pointer;
    transition: background 0.12s, color 0.12s;
}
.git-btn:hover { background: var(--surface-hover); color: var(--text); }
.git-group-label {
    font-size: 10.5px; text-transform: uppercase; letter-spacing: 0.04em;
    color: var(--faint); margin-top: 4px;
}
.git-files { display: flex; flex-direction: column; gap: 1px; }
.git-file {
    display: flex; align-items: center; gap: 6px; width: 100%;
    padding: 3px 6px; border: 0; border-radius: 6px;
    background: transparent; color: var(--text); font-size: 12px;
    text-align: left; cursor: pointer; transition: background 0.12s;
}
.git-file:hover { background: var(--surface-hover); }
.git-code {
    width: 14px; flex: 0 0 auto; text-align: center;
    font: 11px ui-monospace, Consolas, monospace; font-weight: 600;
}
.git-code.staged { color: #4cc38a; }
.git-code.mod { color: #e6a846; }
.git-code.untracked { color: var(--accent); }
.git-fname {
    flex: 1; min-width: 0; white-space: nowrap; overflow: hidden; text-overflow: ellipsis;
}
.git-fstat {
    flex: 0 0 auto; font: 11px ui-monospace, Consolas, monospace;
    display: inline-flex; gap: 4px;
}
dialog.git-diff-modal {
    width: min(860px, 90vw);
    max-height: 82vh;
    padding: 0;
    border: 1px solid var(--border);
    border-radius: 14px;
    background: var(--bg);
    color: var(--text);
    box-shadow: 0 24px 64px rgba(0, 0, 0, 0.55);
    overflow: hidden;
}
dialog.git-diff-modal[open] {
    display: flex;
    flex-direction: column;
}
dialog.git-diff-modal::backdrop {
    background: rgba(0, 0, 0, 0.55);
    backdrop-filter: blur(2px);
}
.git-modal-head {
    flex: 0 0 auto;
    display: flex; align-items: center; justify-content: space-between; gap: 12px;
    padding: 12px 16px; border-bottom: 1px solid var(--border);
    background: var(--sidebar-bg);
}
.git-modal-title {
    font: 13px ui-monospace, Consolas, monospace; font-weight: 600; color: var(--text);
    overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
}
.git-modal-close {
    border: 0; background: none; color: var(--muted); font-size: 18px; line-height: 1;
    width: 26px; height: 26px; border-radius: 6px; cursor: pointer;
}
.git-modal-close:hover { background: var(--surface-hover); color: var(--text); }
.git-diff-body {
    flex: 1 1 auto;
    min-height: 0;
    overflow-y: auto;
    padding: 12px 14px;
    display: flex;
    flex-direction: column;
    gap: 12px;
    scrollbar-width: thin;
    scrollbar-color: var(--surface-active) transparent;
}
.git-diff-file {
    flex: 0 0 auto;
    border: 1px solid var(--border);
    border-radius: 10px;
    background: var(--sidebar-bg);
    overflow: hidden;
}
.git-diff-file > summary {
    position: sticky;
    top: 0;
    z-index: 1;
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 12px;
    background: var(--surface);
    border-bottom: 1px solid var(--border);
    cursor: pointer;
    list-style: none;
    user-select: none;
}
.git-diff-file:not([open]) > summary { border-bottom: 0; }
.git-diff-file > summary::-webkit-details-marker { display: none; }
.git-diff-file-chev {
    color: var(--faint); font-size: 13px; transition: transform 0.14s var(--ease);
}
.git-diff-file[open] > summary .git-diff-file-chev { transform: rotate(90deg); }
.git-diff-file-name {
    flex: 1; min-width: 0;
    font: 12.5px ui-monospace, Consolas, monospace; font-weight: 600; color: var(--text);
    white-space: nowrap; overflow: hidden; text-overflow: ellipsis;
}
.git-diff-lines {
    overflow-x: auto;
    padding: 6px 0;
    font: 12px/1.5 ui-monospace, Consolas, monospace;
    scrollbar-width: thin;
    scrollbar-color: var(--surface-active) transparent;
}
.git-diff-line {
    padding: 0 12px;
    white-space: pre;
    min-width: max-content;
}
.git-diff-line.add { background: rgba(76, 195, 138, 0.12); color: #8fe3b8; }
.git-diff-line.del { background: rgba(229, 115, 107, 0.12); color: #f2a29c; }
.git-diff-line.hunk { background: rgba(var(--accent-rgb), 0.1); color: var(--accent); margin-top: 6px; padding-top: 2px; padding-bottom: 2px; }
.git-diff-line.hunk:first-child { margin-top: 0; }
.git-diff-line.meta { color: var(--faint); }
.git-diff-word { border-radius: 2px; }
.git-diff-line.add .git-diff-word {
    background: rgba(76, 195, 138, 0.45);
    color: #e2fff1;
}
.git-diff-line.del .git-diff-word {
    background: rgba(229, 115, 107, 0.45);
    color: #ffe6e3;
}
`;
    document.head.append(style);

    const dialog = document.createElement("dialog");
    dialog.className = "git-diff-modal";
    dialog.addEventListener("click", (e) => {
        if (e.target === dialog) dialog.close();
    });
    document.body.append(dialog);

    async function openDiff(rootPath, file, staged, untracked) {
        dialog.replaceChildren();
        const head = document.createElement("div");
        head.className = "git-modal-head";
        const title = document.createElement("div");
        title.className = "git-modal-title";
        title.textContent = file ? `${file}${staged ? " (staged)" : untracked ? " (new)" : ""}` : "Working tree diff";
        const close = document.createElement("button");
        close.type = "button";
        close.className = "git-modal-close";
        close.textContent = "×";
        close.onclick = () => dialog.close();
        head.append(title, close);

        const body = document.createElement("div");
        body.className = "git-diff-body";
        body.innerHTML = '<div class="git-diff-line meta">Loading diff…</div>';
        dialog.append(head, body);
        dialog.showModal();

        try {
            const res = await api.call("git.diff", {path: rootPath, file: file || "", staged: !!staged, untracked: !!untracked});
            const diffText = String(res?.diff ?? "(no diff)").replace(/\r\n/g, "\n");
            body.replaceChildren();

            // Split unified diff into per-file sections so multi-file diffs are clearly separated.
            const sections = [];
            let cur = null;
            for (const line of diffText.split("\n")) {
                if (line.startsWith("diff --git ")) {
                    const m = line.match(/^diff --git a\/(.+?) b\/(.+)$/);
                    cur = {name: m ? m[2] : line.slice(11), lines: [], add: 0, del: 0};
                    sections.push(cur);
                    continue;
                }
                if (!cur) {
                    cur = {name: file || "Diff", lines: [], add: 0, del: 0};
                    sections.push(cur);
                }
                if (line.startsWith("index ") || line.startsWith("--- ") || line.startsWith("+++ ")) {
                    continue;
                }
                if (line.startsWith("+")) cur.add++;
                else if (line.startsWith("-")) cur.del++;
                cur.lines.push(line);
            }

            if (!file && sections.length > 1) {
                title.textContent = `Working tree diff (${sections.length} files)`;
            }

            for (const sec of sections) {
                const det = document.createElement("details");
                det.className = "git-diff-file";
                det.open = true;

                const sum = document.createElement("summary");
                const chev = document.createElement("span");
                chev.className = "git-diff-file-chev";
                chev.textContent = "›";
                const fname = document.createElement("span");
                fname.className = "git-diff-file-name";
                fname.textContent = sec.name;
                fname.title = sec.name;
                const st = document.createElement("span");
                st.className = "git-fstat";
                if (sec.add > 0) {
                    const a = document.createElement("span");
                    a.className = "git-add";
                    a.textContent = `+${sec.add}`;
                    st.append(a);
                }
                if (sec.del > 0) {
                    const d = document.createElement("span");
                    d.className = "git-del";
                    d.textContent = `-${sec.del}`;
                    st.append(d);
                }
                sum.append(chev, fname, st);
                det.append(sum);

                const linesEl = document.createElement("div");
                linesEl.className = "git-diff-lines";
                const marks = annotateLineChanges(sec.lines);
                sec.lines.forEach((line, idx) => {
                    const row = document.createElement("div");
                    let cls = "git-diff-line";
                    if (line.startsWith("@@")) cls += " hunk";
                    else if (line.startsWith("+")) cls += " add";
                    else if (line.startsWith("-")) cls += " del";
                    row.className = cls;
                    const mark = marks[idx];
                    if (mark) {
                        row.append(mark.prefix);
                        for (let t = 0; t < mark.tokens.length; t++) {
                            if (!mark.changed[t]) {
                                row.append(mark.tokens[t]);
                                continue;
                            }
                            let text = mark.tokens[t];
                            while (t + 1 < mark.tokens.length && mark.changed[t + 1]) text += mark.tokens[++t];
                            const spot = document.createElement("span");
                            spot.className = "git-diff-word";
                            spot.textContent = text;
                            row.append(spot);
                        }
                    } else {
                        row.textContent = line || " ";
                    }
                    linesEl.append(row);
                });
                det.append(linesEl);
                body.append(det);
            }
        } catch (e) {
            body.replaceChildren();
            const err = document.createElement("div");
            err.className = "git-diff-line del";
            err.textContent = String(e?.message ?? e);
            body.append(err);
        }
    }

    /** @type {Map<string, any>} */
    const cache = new Map();
    let seq = 0;

    function paintStatus(el, rootPath, data, refreshFn) {
        el.replaceChildren();
        if (!data) {
            const loading = document.createElement("div");
            loading.className = "inspector-empty";
            loading.textContent = "Checking repository…";
            el.append(loading);
            return;
        }
        if (!data.isRepo) {
            const msg = document.createElement("div");
            msg.className = "inspector-empty";
            msg.textContent = "Not a Git repository.";
            el.append(msg);
            return;
        }

        // Branch header + refresh button
        const head = document.createElement("div");
        head.className = "git-head";
        const br = document.createElement("span");
        br.className = "git-branch";
        br.innerHTML = BRANCH_ICON;
        const brName = document.createElement("span");
        brName.textContent = data.branch || "HEAD";
        br.append(brName);
        if (data.ahead || data.behind) {
            const ab = document.createElement("span");
            ab.className = "git-ab";
            ab.textContent = `${data.ahead ? `↑${data.ahead}` : ""}${data.ahead && data.behind ? " " : ""}${data.behind ? `↓${data.behind}` : ""}`;
            br.append(ab);
        }
        const refBtn = document.createElement("button");
        refBtn.type = "button";
        refBtn.className = "git-refresh";
        refBtn.title = "Refresh Git status";
        refBtn.innerHTML = REFRESH_ICON;
        refBtn.onclick = refreshFn;
        head.append(br, refBtn);
        el.append(head);

        const files = data.files ?? [];
        if (files.length === 0) {
            const clean = document.createElement("div");
            clean.className = "inspector-empty";
            clean.textContent = "Working tree clean";
            el.append(clean);
            return;
        }

        // Total +added / -deleted summary + View diff button
        const sum = document.createElement("div");
        sum.className = "git-summary";
        const stats = document.createElement("span");
        stats.className = "git-stats";
        if (data.added > 0) {
            const a = document.createElement("span");
            a.className = "git-add";
            a.textContent = `+${data.added}`;
            stats.append(a);
        }
        if (data.deleted > 0) {
            const d = document.createElement("span");
            d.className = "git-del";
            d.textContent = `-${data.deleted}`;
            stats.append(d);
        }
        if (!data.added && !data.deleted) {
            const c = document.createElement("span");
            c.style.color = "var(--faint)";
            c.textContent = `${files.length} changed`;
            stats.append(c);
        }
        const viewBtn = document.createElement("button");
        viewBtn.type = "button";
        viewBtn.className = "git-btn";
        viewBtn.textContent = "View diff";
        viewBtn.onclick = () => openDiff(rootPath, "", false, false);
        sum.append(stats, viewBtn);
        el.append(sum);

        const renderGroup = (title, items, kind) => {
            if (items.length === 0) return;
            const lbl = document.createElement("div");
            lbl.className = "git-group-label";
            lbl.textContent = `${title} (${items.length})`;
            el.append(lbl);

            const list = document.createElement("div");
            list.className = "git-files";
            for (const f of items) {
                const btn = document.createElement("button");
                btn.type = "button";
                btn.className = "git-file";
                btn.title = f.path;
                btn.onclick = () => openDiff(rootPath, f.path, kind === "staged", kind === "untracked");

                const code = document.createElement("span");
                code.className = `git-code ${kind}`;
                code.textContent = kind === "untracked" ? "?" : (f.code?.[0] || "M");

                const name = document.createElement("span");
                name.className = "git-fname";
                name.textContent = baseName(f.path);

                btn.append(code, name);
                if (f.added > 0 || f.deleted > 0) {
                    const st = document.createElement("span");
                    st.className = "git-fstat";
                    if (f.added > 0) {
                        const a = document.createElement("span");
                        a.className = "git-add";
                        a.textContent = `+${f.added}`;
                        st.append(a);
                    }
                    if (f.deleted > 0) {
                        const d = document.createElement("span");
                        d.className = "git-del";
                        d.textContent = `-${f.deleted}`;
                        st.append(d);
                    }
                    btn.append(st);
                }
                list.append(btn);
            }
            el.append(list);
        };

        renderGroup("Staged", files.filter((f) => f.staged), "staged");
        renderGroup("Modified", files.filter((f) => f.unstaged), "mod");
        renderGroup("Untracked", files.filter((f) => f.untracked), "untracked");
    }

    api.inspector.addSection({
        id: "git",
        title: "Git",
        order: 35,
        render(el, ctx) {
            const rootPath = ctx.project?.rootPath;
            if (!rootPath) {
                const empty = document.createElement("div");
                empty.className = "inspector-empty";
                empty.textContent = "Select a project folder to inspect Git status.";
                el.append(empty);
                return;
            }

            const fetchAndPaint = () => {
                const mySeq = ++seq;
                api.call("git.status", {path: rootPath})
                    .then((res) => {
                        cache.set(rootPath, res);
                        if (mySeq === seq && el.isConnected) {
                            paintStatus(el, rootPath, res, fetchAndPaint);
                        }
                    })
                    .catch((e) => {
                        if (mySeq === seq && el.isConnected) {
                            el.textContent = "Git error: " + String(e?.message ?? e);
                        }
                    });
            };

            paintStatus(el, rootPath, cache.get(rootPath), fetchAndPaint);
            fetchAndPaint();
        },
    });

    return () => {
        style.remove();
        dialog.remove();
    };
}
