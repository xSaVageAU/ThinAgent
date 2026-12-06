// Clock plugin: a top bar label that updates live and reacts to its settings.
export function activate(api) {
    const el = document.createElement("span");
    el.className = "topbar-label";
    el.style.cursor = "default";
    api.topbar.add(el, {side: "right", order: 10});

    const render = () => {
        const s = api.settings.all();
        const opts = {hour: "numeric", minute: "2-digit", hour12: !s.hour24};
        if (s.seconds) opts.second = "2-digit";
        el.textContent = new Date().toLocaleTimeString(undefined, opts);
        el.style.borderRadius = s.style === "pill" ? "999px" : "";
        el.style.background = s.style === "pill" ? "var(--surface)" : "";
        el.style.padding = s.style === "pill" ? "2px 10px" : "";
    };

    render();
    const timer = setInterval(render, 1000);
    api.settings.onChange(render);
    return () => clearInterval(timer); // dispose on reload/disable
}
