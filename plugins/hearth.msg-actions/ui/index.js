// Message Actions plugin: decorates every rendered message.
export function activate(api) {
    api.messages.decorate((el, message) => {
        const bar = document.createElement("div");
        bar.style.cssText = "display:flex;gap:8px;align-items:center";

        const copy = document.createElement("button");
        copy.type = "button";
        copy.textContent = "Copy";
        copy.style.cssText = "border:0;background:none;color:var(--faint);font-size:11px;padding:0 4px;cursor:pointer";
        copy.addEventListener("click", async () => {
            await navigator.clipboard.writeText(message.text);
            copy.textContent = "Copied";
            setTimeout(() => (copy.textContent = "Copy"), 1200);
        });
        bar.append(copy);

        if (api.settings.all().charCount) {
            const n = document.createElement("span");
            n.style.cssText = "color:var(--faint);font-size:11px";
            n.textContent = `${message.text.length} chars`;
            bar.append(n);
        }
        el.append(bar);
    });
    // Re-render messages when the setting changes.
    api.settings.onChange(() => api.requestRender());
}
