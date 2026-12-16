"use strict";

function bindTerminalPanel(currentPane, report) {
  const panel = document.querySelector("#terminal-panel");
  const toggleButton = document.querySelector('[data-chrome-command="terminal"]');
  const statusButton = document.querySelector("#terminal-status");
  const sessionCount = statusButton.querySelector("span");
  const views = panel.querySelector(".terminal-views");
  const tabs = panel.querySelector(".terminal-tabs");
  const divider = panel.querySelector(".terminal-divider");
  const api = window.go.main.Browser;
  const sessions = [];
  let active;
  let lastShown;
  let collapsedPath;

  function appearance() {
    const style = getComputedStyle(document.documentElement);
    const color = name => style.getPropertyValue(name).trim();
    const light = document.documentElement.dataset.theme !== "dark";
    return {
      fontSize: Math.round(parseFloat(style.fontSize) * 0.875),
      theme: {
        background: color("--panel"), foreground: color("--ink"), cursor: color("--accent"),
        selectionBackground: "#528bff55",
        ...(light && { green: "#137746", yellow: "#916100", blue: "#1d4ed8", cyan: "#087785" }),
      },
    };
  }

  function fit() {
    if (!panel.hidden && active && views.clientWidth && views.clientHeight) active.fit.fit();
  }
  new ResizeObserver(fit).observe(views);
  new MutationObserver(() => {
    const options = appearance();
    for (const session of sessions) session.term.options = options;
    fit();
  }).observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme", "style"] });

  function updateAvailability() {
    statusButton.disabled = !sessions.length && toggleButton.disabled;
  }

  function updateStatus() {
    updateAvailability();
    statusButton.setAttribute("aria-expanded", String(!panel.hidden));
    statusButton.setAttribute("aria-label", sessions.length ? `终端，${sessions.length} 个会话` : "终端");
    statusButton.title = active ? "收起终端" : lastShown ? "展开上次使用的终端" : "在当前目录新建终端";
    sessionCount.hidden = !sessions.length;
    sessionCount.textContent = String(sessions.length);
  }

  function show(session) {
    active = session;
    panel.hidden = !active;
    updateStatus();
    toggleButton.setAttribute("aria-expanded", String(!panel.hidden));
    toggleButton.title = panel.hidden ? "在内置终端打开当前目录" : "收起终端";
    if (!active) {
      collapsedPath = currentPane().snapshot?.path;
      if (document.activeElement !== toggleButton) {
        (statusButton.closest("[hidden]") ? toggleButton : statusButton).focus();
      }
      return;
    }
    lastShown = active;
    for (const item of sessions) {
      item.view.hidden = item !== active;
      item.tab.setAttribute("aria-pressed", String(item === active));
    }
    active.tab.scrollIntoView({ block: "nearest", inline: "nearest" });
    fit();
    active.term.focus();
  }

  function close(session) {
    const index = sessions.indexOf(session);
    if (index < 0) return;
    sessions.splice(index, 1);
    if (session === lastShown) lastShown = sessions[index] ?? sessions.at(-1);
    session.closed = true;
    if (session.id) api.CloseTerminal(session.id).catch(error => report(session.index, String(error)));
    session.term.dispose();
    session.tab.remove();
    session.view.remove();
    if (active === session) show(sessions[index] ?? sessions.at(-1));
    else updateStatus();
  }

  async function receive(session) {
    try {
      while (!session.closed) {
        const chunk = await api.ReadTerminal(session.id);
        if (!chunk || session.closed) break;
        // Wait for the parser before pulling more output, including in hidden tabs.
        const bytes = Uint8Array.from(atob(chunk), char => char.charCodeAt(0));
        await new Promise(resolve => session.term.write(bytes, resolve));
      }
    } catch (error) {
      if (!session.closed) report(session.index, String(error));
    } finally {
      close(session);
    }
  }

  async function open(index, snapshot, row = -1, bookmark = "") {
    if (!bookmark && (!snapshot || snapshot.missingPath)) return;
    const view = document.createElement("div");
    const tab = document.createElement("button");
    tab.type = "button";
    tab.textContent = "启动中…";
    const term = new Terminal({
      ...appearance(), fontFamily: 'Menlo, Consolas, "Liberation Mono", monospace',
      cursorBlink: true, scrollback: 5000, minimumContrastRatio: 4.5,
    });
    const fitAddon = new FitAddon.FitAddon();
    const session = { term, fit: fitAddon, view, tab, index };
    term.loadAddon(fitAddon);
    tab.addEventListener("click", () => show(session));
    sessions.push(session);
    tabs.append(tab);
    views.append(view);
    try {
      term.open(view);
      show(session);
      const started = api.StartTerminal(index, snapshot?.revision ?? 0, row, bookmark, term.cols, term.rows);
      // Serialize keypresses and resizes, even if the shell is still starting.
      let pending = started.catch(() => null);
      function send(action) {
        pending = pending.then(async info => {
          if (info && !session.closed) {
            try { await action(info.id); }
            catch (error) { if (!session.closed) report(index, String(error)); }
          }
          return info;
        });
      }
      term.onData(data => send(id => api.WriteTerminal(id, data)));
      term.onResize(({ cols, rows }) => send(id => api.ResizeTerminal(id, cols, rows)));
      term.attachCustomKeyEventHandler(event => {
        if (event.type !== "keydown" || !(event.metaKey || (event.ctrlKey && event.shiftKey))) return true;
        if (event.code === "KeyC" && term.hasSelection()) {
          event.preventDefault();
          window.runtime.ClipboardSetText(term.getSelection()).catch(error => report(index, String(error)));
          return false;
        }
        if (event.code === "KeyV") {
          event.preventDefault();
          window.runtime.ClipboardGetText().then(text => {
            if (!session.closed && active === session) term.paste(text);
          }).catch(error => report(index, String(error)));
          return false;
        }
        return true;
      });
      const info = await started;
      if (session.closed) return await api.CloseTerminal(info.id);
      session.id = info.id;
      session.path = info.path;
      const name = info.path.split(/[\\/]/).pop() || info.path;
      tab.textContent = sessions.some(item => item.tab.textContent === name) ? name + " · " + info.id : name;
      tab.title = info.shell + " · " + info.path;
      receive(session);
    } catch (error) {
      close(session);
      report(index, String(error?.message ?? error));
    }
  }

  function toggle() {
    if (active) return show(null);
    const { index, snapshot } = currentPane();
    const existing = lastShown && collapsedPath === snapshot?.path ? lastShown :
      sessions.findLast(item => item.path === snapshot?.path) ?? (sessions.length >= 12 ? lastShown : null);
    if (existing) show(existing);
    else return open(index, snapshot);
  }

  statusButton.addEventListener("click", () => {
    // Resume the previous tab even if the file pane has navigated elsewhere.
    if (active) show(null);
    else if (lastShown) show(lastShown);
    else toggleButton.click();
  });
  views.addEventListener("keydown", event => event.stopPropagation());
  panel.querySelector('[data-icon="add"]').addEventListener("click", () => {
    const { index, snapshot } = currentPane();
    open(index, snapshot);
  });
  panel.querySelector('[data-icon="collapse"]').addEventListener("click", () => show(null));
  panel.querySelector('[data-icon="close"]').addEventListener("click", () => close(active));

  function setHeight(height) {
    panel.style.setProperty("--terminal-height", Math.max(120, Math.min(innerHeight * 0.6, height)) + "px");
  }
  divider.addEventListener("pointerdown", event => {
    if (event.button !== 0) return;
    divider.setPointerCapture(event.pointerId);
    divider.classList.add("dragging");
  });
  divider.addEventListener("pointermove", event => {
    if (divider.hasPointerCapture(event.pointerId)) setHeight(panel.getBoundingClientRect().bottom - event.clientY);
  });
  divider.addEventListener("lostpointercapture", () => divider.classList.remove("dragging"));
  divider.addEventListener("dblclick", () => panel.style.removeProperty("--terminal-height"));
  divider.addEventListener("keydown", event => {
    if (!["ArrowUp", "ArrowDown"].includes(event.key)) return;
    event.preventDefault();
    setHeight(panel.offsetHeight + (event.key === "ArrowUp" ? 24 : -24));
  });
  return { open, toggle, updateAvailability };
}
