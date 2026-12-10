// Scroll-to-bottom button for the chat thread. Shown when the user has
// scrolled up; marked when new content arrives below while they are away.
// Auto-scroll itself lives in main.js: it follows the stream only while the
// view is at the bottom, so scrolling up stops it and returning resumes it.

const SHOW_AFTER = 160; // px from the bottom

export function initScrollButton(scroller, content) {
    const btn = document.createElement("button");
    btn.type = "button";
    btn.className = "scroll-bottom";
    btn.title = "Scroll to the latest message";
    btn.setAttribute("aria-label", "Scroll to the latest message");
    btn.innerHTML = '<svg class="icon" viewBox="0 0 24 24" aria-hidden="true"><path d="M12 5v14M5 12l7 7 7-7"/></svg>';
    btn.hidden = true;
    scroller.parentElement.append(btn);

    const away = () => scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight > SHOW_AFTER;
    let lastHeight = scroller.scrollHeight;
    const sync = () => {
        const isAway = away();
        btn.hidden = !isAway;
        if (!isAway) btn.classList.remove("has-new");
        // Sit just above the scroll area's bottom edge (the composer's top).
        const host = scroller.parentElement;
        btn.style.bottom = `${host.clientHeight - scroller.offsetTop - scroller.clientHeight + 12}px`;
    };

    scroller.addEventListener("scroll", sync, {passive: true});
    btn.addEventListener("click", () => {
        scroller.scrollTo({top: scroller.scrollHeight, behavior: "smooth"});
        btn.classList.remove("has-new");
    });
    // Content grows while streaming: flag it when the user is reading further up.
    new ResizeObserver(() => {
        const grew = scroller.scrollHeight > lastHeight;
        lastHeight = scroller.scrollHeight;
        if (grew && away()) btn.classList.add("has-new");
        sync();
    }).observe(content);
    return sync;
}
