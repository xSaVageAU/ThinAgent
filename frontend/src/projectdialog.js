// "Edit project" dialog: the project's name and its folders. The first folder
// is the main one (commands start there); the rest are folders the agent also
// knows about and may work in.

import {view} from "./parts.js";
import {el} from "./widgets.js";

/**
 * @param {{id: string, name: string, rootPath: string, folders?: string[]}} project
 * @param {{pickFolder: () => Promise<string>, save: (name: string, folders: string[]) => Promise<void>}} actions
 */
export const openProjectDialog = view("project.dialog", "Dialog for a project's name and folders", (project, {pickFolder, save}) => {
    let folders = [project.rootPath, ...(project.folders ?? [])].filter(Boolean);

    const name = el("input", {type: "text", className: "pd-name", value: project.name, ariaLabel: "Project name"});
    const list = el("div", {className: "pd-folders"});
    const problem = el("div", {className: "pd-error", hidden: true});
    problem.setAttribute("role", "alert");
    const fail = (e) => {
        problem.textContent = String(e?.message ?? e);
        problem.hidden = false;
    };

    function renderFolders() {
        list.replaceChildren(...folders.map((path, i) => {
            const row = el("div", {className: "pd-folder"},
                el("div", {className: "pd-path", title: path},
                    el("div", {className: "pd-base", textContent: path.split(/[\\/]/).filter(Boolean).pop() ?? path}),
                    el("div", {className: "pd-full", textContent: path})));
            if (i === 0) {
                row.append(el("span", {className: "pd-main", textContent: "Main", title: "Commands start in this folder"}));
            } else {
                row.append(el("button", {
                    type: "button", className: "btn-subtle", textContent: "Make main",
                    onclick: () => {
                        folders = [path, ...folders.filter((f) => f !== path)];
                        renderFolders();
                    },
                }));
            }
            row.append(el("button", {
                type: "button", className: "icon-btn pd-remove", textContent: "×",
                title: folders.length === 1 ? "A project needs at least one folder" : "Remove from this project (the folder itself is not deleted)",
                ariaLabel: `Remove ${path} from this project`, disabled: folders.length === 1,
                onclick: () => {
                    folders = folders.filter((f) => f !== path);
                    renderFolders();
                },
            }));
            return row;
        }));
    }

    const add = el("button", {
        type: "button", className: "btn-subtle pd-add", textContent: "+ Add folder",
        onclick: async () => {
            problem.hidden = true;
            try {
                const path = await pickFolder();
                if (path && !folders.some((f) => f.toLowerCase() === path.toLowerCase())) folders.push(path);
                renderFolders();
            } catch (e) {
                fail(e);
            }
        },
    });
    const saveBtn = el("button", {type: "submit", className: "pd-save", textContent: "Save"});
    const form = el("form", {className: "pd-form"},
        el("div", {className: "pd-title", textContent: "Edit project"}),
        el("label", {className: "pd-label"}, "Name", name),
        el("div", {className: "pd-head"}, el("span", {className: "pd-label", textContent: "Folders"}), add),
        list,
        el("div", {className: "hint", textContent: "The agent is told about every folder and reads its AGENTS.md or CLAUDE.md. Changes apply from the next message in each chat."}),
        problem,
        el("div", {className: "pd-actions"},
            el("button", {type: "button", className: "btn-subtle", textContent: "Cancel", onclick: () => dialog.close()}),
            saveBtn));
    const dialog = el("dialog", {className: "modal project-dialog"}, form);
    dialog.setAttribute("aria-label", "Edit project");

    form.addEventListener("submit", async (e) => {
        e.preventDefault();
        problem.hidden = true;
        saveBtn.disabled = true;
        try {
            await save(name.value.trim(), folders);
            dialog.close();
        } catch (err) {
            fail(err);
            saveBtn.disabled = false;
        }
    });
    dialog.addEventListener("keydown", (e) => e.stopPropagation()); // keep app shortcuts out
    dialog.addEventListener("close", () => dialog.remove());

    renderFolders();
    document.body.append(dialog);
    dialog.showModal();
});
