"use strict";

function bindPanePositions(grid, { blocked, move, focus, contextActions, hideContextDefaults }) {
  const menu = document.querySelector("#pane-position-menu");
  const targets = menu.querySelector(".pane-position-targets");
  const directions = menu.querySelector(".pane-position-directions");
  const contextual = menu.querySelector(".pane-context-actions");
  const directionButtons = [...menu.querySelectorAll("[data-pane-direction]")];
  const arrows = { ArrowLeft: "left", ArrowRight: "right", ArrowUp: "up", ArrowDown: "down" };
  let trigger;
  let sourcePosition;
  let placement;

  function positions() {
    return [...grid.querySelectorAll(":scope > .pane")].flatMap((element, index) => element.hidden ? [] : [{
      index, element, bounds: element.getBoundingClientRect(),
    }]).sort((a, b) => a.bounds.top - b.bounds.top || a.bounds.left - b.bounds.left);
  }

  function neighbor(source, direction, panes) {
    const horizontal = direction === "left" || direction === "right";
    const positive = direction === "right" || direction === "down";
    const [start, end, crossStart, crossEnd] = horizontal ? ["left", "right", "top", "bottom"] : ["top", "bottom", "left", "right"];
    const from = source.bounds;
    const matches = [];
    for (const pane of panes) {
      if (pane === source) continue;
      const to = pane.bounds;
      const gap = positive ? to[start] - from[end] : from[start] - to[end];
      const overlap = Math.min(to[crossEnd], from[crossEnd]) - Math.max(to[crossStart], from[crossStart]);
      if (gap < -0.5 || overlap <= 0.5) continue;
      const alignment = Math.abs((to[crossStart] + to[crossEnd]) - (from[crossStart] + from[crossEnd]));
      matches.push({ pane, gap, alignment });
    }
    matches.sort((a, b) => a.gap - b.gap || a.alignment - b.alignment);
    return matches[0]?.pane;
  }

  function close(restoreFocus = false) {
    if (!trigger) return;
    const button = trigger;
    trigger = undefined;
    button.setAttribute("aria-expanded", "false");
    menu.hidden = true;
    if (restoreFocus && button.hidden) focus(sourcePosition);
    else if (restoreFocus) button.focus();
  }

  function swap(source, target) {
    close();
    move(source.index, target.index);
  }

  function renderActions(actions) {
    contextual.replaceChildren();
    let host = contextual;
    let currentGroup = "";
    for (const action of actions) {
      const group = action.group ?? "";
      if (group !== currentGroup) {
        currentGroup = group;
        host = contextual;
        if (group) {
          host = document.createElement("div");
          host.className = "context-command-group";
          host.setAttribute("role", "group");
          host.setAttribute("aria-label", group);
          const heading = document.createElement("span");
          heading.className = "context-command-heading";
          heading.textContent = group;
          heading.setAttribute("aria-hidden", "true");
          host.append(heading);
          contextual.append(host);
        }
      }
      if (action.children) {
        const details = document.createElement("details");
        const summary = document.createElement("summary");
        summary.className = "address-choice context-submenu-label";
        summary.textContent = action.label;
        const submenu = document.createElement("div");
        submenu.className = "context-submenu-items";
        submenu.append(...action.children.map(makeChoice));
        details.append(summary, submenu);
        details.addEventListener("toggle", () => { if (trigger && details.isConnected) positionMenu(); });
        host.append(details);
      } else host.append(makeChoice(action));
    }
    contextual.hidden = !actions.length;
  }

  function makeChoice(action) {
    const choice = document.createElement("button");
    choice.type = "button";
    choice.className = "address-choice";
    if (action.icon) {
      const icon = document.createElement("span");
      icon.className = "context-command-icon";
      icon.setAttribute("aria-hidden", "true");
      icon.textContent = action.icon;
      choice.append(icon);
    }
    choice.append(action.label);
    choice.disabled = Boolean(action.disabled);
    choice.addEventListener("click", () => { close(); action.run(); });
    return choice;
  }

  function positionMenu() {
    const { x, y, alignRight } = placement;
    const left = alignRight ? x - menu.offsetWidth : x;
    menu.style.left = `${Math.max(8, Math.min(left, innerWidth - menu.offsetWidth - 8))}px`;
    menu.style.top = `${Math.max(8, Math.min(y, innerHeight - menu.offsetHeight - 8))}px`;
  }

  function placeMenu(x, y, alignRight) {
    placement = { x, y, alignRight };
    menu.hidden = false;
    menu.scrollTop = 0;
    positionMenu();
    const first = [...contextual.querySelectorAll("button:not(:disabled), summary")].find(control => control.getClientRects().length);
    (first ?? (targets.hidden ? null : targets.firstElementChild))?.focus({ preventScroll: true });
  }

  function openContext(button, index, label, actions, event) {
    if (blocked()) return;
    close();
    trigger = button;
    sourcePosition = index;
    trigger.setAttribute("aria-expanded", "true");
    menu.setAttribute("aria-label", label);
    directions.hidden = targets.hidden = true;
    renderActions(actions);
    const bounds = button.getBoundingClientRect();
    placeMenu(event.clientX || bounds.left, event.clientY || bounds.bottom, false);
  }

  function open(element, x, y, alignRight = false, row) {
    if (blocked()) return;
    const panes = positions();
    const source = panes.find(pane => pane.element === element);
    if (!source || (panes.length < 2 && alignRight)) return;
    const button = row ?? element.querySelector("[data-pane-position]");
    if (alignRight && button === trigger) { close(true); return; }
    close();
    const actions = alignRight ? [] : contextActions(source.index, row);
    trigger = button;
    sourcePosition = source.index;
    trigger.setAttribute("aria-expanded", "true");
    menu.setAttribute("aria-label", alignRight ? "窗格位置" : "快捷操作");
    renderActions(actions);
    directions.hidden = targets.hidden = panes.length < 2 || (!alignRight && hideContextDefaults());
    for (const control of directionButtons) {
      const target = neighbor(source, control.dataset.paneDirection, panes);
      control.disabled = !target;
      control.onclick = target ? () => swap(source, target) : null;
    }
    targets.replaceChildren(...panes.filter(pane => pane !== source).map(target => {
      const choice = document.createElement("button");
      choice.type = "button";
      choice.className = "address-choice";
      choice.textContent = `与${target.element.querySelector(".pane-label").textContent}交换`;
      choice.title = target.element.querySelector(".folder-title").title;
      choice.addEventListener("click", () => swap(source, target));
      return choice;
    }));
    placeMenu(x, y, alignRight);
  }

  grid.addEventListener("click", event => {
    const button = event.target.closest("[data-pane-position]");
    if (!button) return;
    const bounds = button.getBoundingClientRect();
    open(button.closest(".pane"), bounds.right, bounds.bottom + 4, true);
  });
  function openFileMenu(event) {
    if (event.defaultPrevented) return;
    if (!event.target.closest(".pane-header, .listing") || event.target.closest("input, select, textarea, a")) return;
    const row = event.target.closest(".entry, .directory-tree-entry");
    if (!row && event.target.closest("button")) return;
    const pane = event.target.closest(".pane");
    if (!pane || blocked()) return;
    event.preventDefault();
    const bounds = event.target.getBoundingClientRect();
    open(pane, event.clientX || bounds.left, event.clientY || bounds.bottom, false, row);
  }
  grid.addEventListener("contextmenu", openFileMenu);
  grid.addEventListener("keydown", event => {
    if (event.defaultPrevented || event.isComposing || blocked()) return;
    if (event.key === "ContextMenu" || (event.shiftKey && event.key === "F10")) {
      openFileMenu(event);
      return;
    }
    const element = event.target.closest(".pane");
    if (!element) return;
    const inListing = event.target.closest(".listing");
    if (event.key === "Escape" && inListing && !element.classList.contains("search-active")) {
      event.preventDefault();
      element.querySelector(".pane-tools [data-action=refresh]").focus();
    }
    if (event.key === "Tab" && inListing && !event.metaKey && !event.altKey && !event.ctrlKey) {
      const panes = positions();
      if (panes.length < 2) return;
      const index = panes.findIndex(pane => pane.element === element);
      const offset = event.shiftKey ? -1 : 1;
      event.preventDefault();
      focus(panes[(index + offset + panes.length) % panes.length].index);
    }
    const direction = arrows[event.key];
    if (direction && event.ctrlKey && event.shiftKey && !event.metaKey && !event.altKey
      && !event.target.closest("input, select, textarea, [contenteditable]")) {
      event.preventDefault();
      if (event.repeat) return;
      const panes = positions();
      const source = panes.find(pane => pane.element === element);
      if (!source) return;
      const target = neighbor(source, direction, panes);
      if (target) swap(source, target);
    }
  }, true);
  menu.addEventListener("keydown", event => {
    const target = event.target;
    const group = target.closest("details");
    if (event.key === "ArrowRight" && target.matches("summary") && group) {
      event.preventDefault();
      group.open = true;
      group.querySelector(".context-submenu-items button:not(:disabled)")?.focus();
    } else if ((event.key === "ArrowLeft" || event.key === "Escape") && group?.open) {
      event.preventDefault();
      group.open = false;
      group.querySelector("summary").focus();
    } else if (event.key === "Escape") {
      event.preventDefault();
      close(true);
    } else if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      const visible = [...menu.querySelectorAll("summary, button:not(:disabled)")].filter(item => item.getClientRects().length);
      const index = visible.indexOf(target);
      const delta = event.key === "ArrowDown" ? 1 : -1;
      visible[(index + delta + visible.length) % visible.length]?.focus();
    }
  });
  function closeOutside(event) {
    if (!trigger || menu.contains(event.target) || event.target.closest("[data-pane-position]")) return;
    close();
  }
  document.addEventListener("pointerdown", closeOutside);
  document.addEventListener("focusin", closeOutside);
  grid.addEventListener("scroll", () => close());
  window.addEventListener("resize", () => close());
  return { openContext };
}
