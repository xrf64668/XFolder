"use strict";

function terminalAppearance() {
  const style = getComputedStyle(document.documentElement);
  const color = name => style.getPropertyValue(name).trim();
  const light = document.documentElement.dataset.theme !== "dark";
  return {
    fontSize: Math.round(parseFloat(style.fontSize) * 0.875),
    theme: {
      background: color("--panel"), foreground: color("--ink"), cursor: color("--accent"),
      selectionBackground: light ? "#528bff55" : color("--accent") + "50",
      ...(light ? { green: "#137746", yellow: "#916100", blue: "#1d4ed8", cyan: "#087785" } : {
        cursorAccent: color("--on-action"),
        red: color("--error"), green: "#9EC79A", yellow: color("--archive"),
        blue: color("--blue"), magenta: color("--violet"), cyan: color("--teal"),
        white: color("--ink"), brightBlack: color("--file"),
      }),
    },
  };
}

async function receiveTerminal(session, report, close) {
  const api = window.go.main.Browser;
  try {
    while (!session.closed) {
      const chunk = await api.ReadTerminal(session.id);
      if (!chunk || session.closed) break;
      // Wait for the parser before pulling more output, including in hidden tabs.
      const bytes = Uint8Array.from(atob(chunk), char => char.charCodeAt(0));
      await new Promise(resolve => session.term.write(bytes, resolve));
    }
  } catch (error) {
    if (!session.closed) report(String(error));
  } finally {
    close(session);
  }
}

function bindTerminalInput(session, started, isActive, report) {
  const api = window.go.main.Browser;
  const term = session.term;
  // Serialize keypresses and resizes, even if the shell is still starting.
  let pending = started.catch(() => null);
  function send(action) {
    pending = pending.then(async info => {
      if (info && !session.closed) {
        try { await action(info.id); }
        catch (error) { if (!session.closed) report(String(error)); }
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
      window.runtime.ClipboardSetText(term.getSelection()).catch(error => report(String(error)));
      return false;
    }
    if (event.code === "KeyV") {
      event.preventDefault();
      window.runtime.ClipboardGetText().then(text => {
        if (!session.closed && isActive()) term.paste(text);
      }).catch(error => report(String(error)));
      return false;
    }
    return true;
  });
}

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

  function fit() {
    if (!panel.hidden && active && views.clientWidth && views.clientHeight) active.fit.fit();
  }
  new ResizeObserver(fit).observe(views);
  new MutationObserver(() => {
    const options = terminalAppearance();
    for (const session of sessions) session.term.options = options;
    fit();
  }).observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme", "data-night", "data-accent", "style"] });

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
      item.select.setAttribute("aria-pressed", String(item === active));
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

  async function open(index, snapshot, row = -1, bookmark = "") {
    if (!bookmark && (!snapshot || snapshot.missingPath)) return;
    const view = document.createElement("div");
    const tab = document.createElement("div");
    tab.className = "terminal-tab";
    const select = document.createElement("button");
    const label = document.createElement("span");
    label.textContent = "启动中…";
    select.append(label);
    const end = document.createElement("button");
    select.type = end.type = "button";
    end.className = "terminal-tab-close";
    end.setAttribute("aria-label", "关闭正在启动的终端");
    addDesktopIcon(end, "close");
    tab.append(select, end);
    const term = new Terminal({
      ...terminalAppearance(), fontFamily: 'Menlo, Consolas, "Liberation Mono", monospace',
      cursorBlink: true, scrollback: 5000, minimumContrastRatio: 4.5,
    });
    const fitAddon = new FitAddon.FitAddon();
    const session = { term, fit: fitAddon, view, tab, select, index };
    term.loadAddon(fitAddon);
    select.addEventListener("click", () => show(session));
    end.addEventListener("click", () => {
      const background = active !== session;
      close(session);
      if (background) active?.term.focus();
    });
    sessions.push(session);
    tabs.append(tab);
    views.append(view);
    try {
      term.open(view);
      show(session);
      const started = api.StartTerminal(index, snapshot?.revision ?? 0, row, bookmark, term.cols, term.rows);
      bindTerminalInput(session, started, () => active === session, error => report(index, error));
      const info = await started;
      if (session.closed) return await api.CloseTerminal(info.id);
      session.id = info.id;
      session.path = info.path;
      const name = info.path.split(/[\\/]/).pop() || info.path;
      label.textContent = name;
      if (sessions.some(item => item !== session && item.select.textContent === name)) {
        select.append(" · " + info.id);
      }
      select.title = info.shell + " · " + info.path;
      end.title = "关闭终端 " + select.textContent;
      end.setAttribute("aria-label", end.title);
      if (active === session) tab.scrollIntoView({ block: "nearest", inline: "nearest" });
      receiveTerminal(session, error => report(index, error), close);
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

function bindServerShell(dialog, report) {
  const panel = dialog.querySelector(".server-shell");
  const toggle = dialog.querySelector("[data-server-shell]");
  const view = panel.querySelector(".terminal-views");
  const api = window.go.main.Browser;
  const fail = error => report(String(error?.message ?? error), true);
  const sessions = new Map();
  let current;
  let activeId;
  let connection;

  function fit() {
    if (current && view.clientWidth && view.clientHeight) current.fit.fit();
  }
  new ResizeObserver(fit).observe(view);
  new MutationObserver(() => {
    for (const session of sessions.values()) session.term.options = terminalAppearance();
    fit();
  }).observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme", "data-night", "data-accent", "style"] });
  function display(visible) {
    if (current) current.visible = visible;
    panel.hidden = !visible;
    toggle.setAttribute("aria-expanded", String(visible));
    if (visible) {
      fit();
      current?.term.focus();
    }
  }
  function close(session) {
    if (!session || session.closed) return;
    sessions.delete(session.owner);
    session.closed = true;
    if (session.id) api.CloseTerminal(session.id).catch(fail);
    session.term.dispose();
    session.container.remove();
    if (session === current) {
      current = null;
      display(false);
    }
  }
  toggle.addEventListener("click", async () => {
    if (!connection) return;
    if (current) return display(panel.hidden);
    report("");
    const term = new Terminal({
      ...terminalAppearance(), fontFamily: 'Menlo, Consolas, "Liberation Mono", monospace',
      cursorBlink: true, scrollback: 5000, minimumContrastRatio: 4.5,
    });
    const session = { term, fit: new FitAddon.FitAddon(), owner: activeId, container: document.createElement("div") };
    sessions.set(activeId, session);
    const reportError = error => { if (session === current) fail(error); };
    current = session;
    try {
      term.loadAddon(session.fit);
      panel.hidden = false;
      view.append(session.container);
      term.open(session.container);
      display(true);
      const started = api.StartServerShell(connection, term.cols, term.rows);
      bindTerminalInput(session, started, () => session === current && dialog.dataset.files === "true" && !panel.hidden && dialog.open, reportError);
      const info = await started;
      if (session.closed) return await api.CloseTerminal(info.id);
      session.id = info.id;
      receiveTerminal(session, reportError, close);
    } catch (error) {
      if (!session.closed) reportError(error);
      close(session);
    }
  });
  view.addEventListener("keydown", event => event.stopPropagation());
  panel.querySelector("[data-shell-hide]").onclick = () => display(false);
  panel.querySelector("[data-shell-end]").onclick = () => close(current);
  const divider = panel.querySelector(".terminal-divider");
  divider.onpointerdown = e => { if (!e.button) divider.setPointerCapture(e.pointerId); };
  divider.onpointermove = e => {
    if (divider.hasPointerCapture(e.pointerId)) panel.style.setProperty("--shell-height", (panel.getBoundingClientRect().bottom - e.clientY) + "px");
  };
  divider.ondblclick = () => panel.style.removeProperty("--shell-height");
  return {
    hasSession(id) { return sessions.has(id); },
    activate(id, shellId, name) {
      if (current) current.container.hidden = true;
      activeId = id;
      connection = shellId;
      current = sessions.get(id);
      if (current) current.container.hidden = false;
      toggle.hidden = !shellId;
      panel.querySelector("[data-shell-name]").textContent = name;
      display(Boolean(current?.visible));
    },
    disconnect(id) {
      close(sessions.get(id));
      if (activeId === id) {
        activeId = connection = null;
        toggle.hidden = true;
      }
    },
  };
}
