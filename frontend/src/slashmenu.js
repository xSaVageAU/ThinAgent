// Slash-command menu for the composer. Typing "/" at the start of the message
// lists the commands running plugins declare (contributes.commands), filtered as
// you type. Arrow keys move, Tab or Enter completes, Escape closes. Completing a
// command fills "/name " so its arguments can follow; Enter again sends.

/**
 * @param {HTMLTextAreaElement} input
 * @param {() => {name: string, description?: string, usage?: string}[]} getCommands
 * @param {() => void} onChange  called after the menu changes the input's value
 */
export function initSlashMenu(input, getCommands, onChange) {
    const menu = document.createElement("div");
    menu.className = "slash-menu";
    menu.setAttribute("role", "listbox");
    menu.hidden = true;
    input.closest(".composer-box").append(menu);

    let items = [];
    let index = 0;

    // The command word being typed, or null when the menu does not apply.
    const typedCommand = () => {
        const v = input.value;
        if (!v.startsWith("/") || /\s/.test(v) || input.selectionStart !== v.length) return null;
        return v.slice(1).toLowerCase();
    };

    const close = () => {
        menu.hidden = true;
        items = [];
    };

    const render = () => {
        menu.replaceChildren();
        items.forEach((c, i) => {
            const row = document.createElement("div");
            row.className = "slash-item" + (i === index ? " active" : "");
            row.setAttribute("role", "option");
            row.setAttribute("aria-selected", String(i === index));
            const name = document.createElement("span");
            name.className = "slash-name";
            name.textContent = c.usage || `/${c.name}`;
            const desc = document.createElement("span");
            desc.className = "slash-desc";
            desc.textContent = c.description || "";
            row.append(name, desc);
            row.addEventListener("mousedown", (e) => {
                e.preventDefault(); // keep focus in the input
                complete(c);
            });
            menu.append(row);
        });
        menu.hidden = items.length === 0;
    };

    const update = () => {
        const typed = typedCommand();
        if (typed === null) return close();
        const seen = new Set();
        items = getCommands()
            .filter((c) => c.name.toLowerCase().startsWith(typed))
            .filter((c) => !seen.has(c.name) && seen.add(c.name)) // several runners may declare one command
            .sort((a, b) => a.name.localeCompare(b.name));
        index = Math.min(index, Math.max(0, items.length - 1));
        render();
    };

    const complete = (c) => {
        input.value = `/${c.name} `;
        input.setSelectionRange(input.value.length, input.value.length);
        close();
        onChange();
    };

    input.addEventListener("input", update);
    input.addEventListener("blur", close);
    input.addEventListener("click", update);
    // Capture phase: runs before the composer's own Enter-to-send handler.
    input.addEventListener("keydown", (e) => {
        if (menu.hidden || items.length === 0) return;
        if (e.key === "ArrowDown" || e.key === "ArrowUp") {
            e.preventDefault();
            index = (index + (e.key === "ArrowDown" ? 1 : -1) + items.length) % items.length;
            render();
        } else if ((e.key === "Enter" && !e.shiftKey && !e.isComposing) || e.key === "Tab") {
            e.preventDefault();
            e.stopImmediatePropagation();
            complete(items[index]);
        } else if (e.key === "Escape") {
            e.preventDefault();
            e.stopImmediatePropagation();
            close();
        }
    }, true);

    return {close};
}
