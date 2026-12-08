"use strict";

function createPaneAddress(pane, index, navigate, actions) {
  const form = pane.querySelector(".navigation");
  const bar = form.querySelector(".address");
  const track = bar.querySelector(".breadcrumbs");
  const editButton = bar.querySelector(".edit-address");
  const input = bar.querySelector(".path");
  const submit = bar.querySelector(".go");
  const operations = form.querySelector(".address-operations");
  const popup = document.createElement("div");
  const proposals = document.createElement("div");
  const menu = document.createElement("div");
  const overflow = button("…", "上层路径", "breadcrumb-overflow");
  popup.className = "address-popup";
  popup.dataset.addressPane = pane.dataset.addressPane = index;
  popup.hidden = true;
  proposals.id = `address-completions-${index}`;
  proposals.setAttribute("role", "listbox");
  proposals.setAttribute("aria-label", "目录补全");
  menu.id = `address-branches-${index}`;
  menu.className = "address-branches";
  menu.setAttribute("role", "group");
  menu.tabIndex = -1;
  popup.append(proposals, menu);
  document.body.append(popup);
  input.setAttribute("aria-controls", proposals.id);
  overflow.setAttribute("aria-controls", menu.id);
  overflow.setAttribute("aria-expanded", "false");

  let snapshot;
  let preferences = {};
  let home;
  let visible = true;
  let segments = [];
  let crumbs = [];
  let collapsed = [];
  let anchor;
  let kind;
  let editing = false;
  let suggestions = [];
  let active = -1;
  let generation = 0;
  let timer;
  let hoverTimer;

  function button(text, label, className) {
    const result = document.createElement("button");
    result.type = "button";
    result.className = className;
    result.textContent = text;
    if (label) {
      result.setAttribute("aria-label", label);
      result.title = label;
    }
    return result;
  }

  function dismiss() {
    clearTimeout(timer);
    clearTimeout(hoverTimer);
    generation++;
    if (anchor !== input) anchor?.setAttribute("aria-expanded", "false");
    anchor = undefined;
    kind = undefined;
    popup.hidden = true;
    input.setAttribute("aria-expanded", "false");
    input.removeAttribute("aria-activedescendant");
    suggestions = [];
    active = -1;
  }

  function position() {
    if (popup.hidden) return;
    if (anchor.hidden || !anchor.getClientRects().length) {
      dismiss();
      return;
    }
    const bounds = (kind === "completion" ? bar : anchor).getBoundingClientRect();
    const margin = 8;
    const gap = 4;
    const width = Math.min(window.innerWidth - 2 * margin, kind === "completion" ? Math.max(200, bounds.width) : 260);
    popup.style.width = `${width}px`;
    popup.style.left = `${Math.max(margin, Math.min(bounds.left, window.innerWidth - width - margin))}px`;
    const below = window.innerHeight - bounds.bottom - gap - margin;
    const above = bounds.top - gap - margin;
    const preferred = Math.min(288, popup.scrollHeight + 2);
    const placeAbove = below < preferred && above > below;
    popup.style.maxHeight = `${Math.max(0, Math.min(288, placeAbove ? above : below))}px`;
    popup.style.top = `${placeAbove ? bounds.top - gap - popup.offsetHeight : bounds.bottom + gap}px`;
  }

  function show(type, trigger) {
    dismiss();
    kind = type;
    anchor = trigger;
    anchor.setAttribute("aria-expanded", "true");
    proposals.hidden = kind !== "completion";
    menu.hidden = kind === "completion";
    popup.hidden = false;
    popup.scrollTop = 0;
  }

  function focus() {
    const current = track.querySelector("[aria-current='location']");
    (current?.getClientRects().length ? current : !overflow.hidden ? overflow : editButton).focus();
  }

  function setEditing(value) {
    dismiss();
    editing = value;
    input.hidden = submit.hidden = !value;
    form.hidden = !visible && !value;
    track.hidden = editButton.hidden = value;
    bar.classList.toggle("editing", value);
    input.value = snapshot?.path ?? "";
    if (!value) fitBreadcrumbs();
  }

  function edit() {
    if (!snapshot) return;
    if (!editing) setEditing(true);
    else dismiss();
    input.focus();
    input.select();
  }

  async function go(path) {
    dismiss();
    const wasEditing = editing;
    if (await navigate("go", path)) {
      if (editing) setEditing(false);
      focus();
    } else if (wasEditing && editing) input.focus();
    else if (!editing) focus();
  }

  function locationButton(segment, className, dropTarget = false) {
    const location = button("", "", className);
    const name = document.createElement("bdi");
    name.textContent = segment.name;
    location.append(name);
    location.title = segment.path;
    if (dropTarget) location.dataset.addressPath = segment.path;
    location.addEventListener("click", () => go(segment.path));
    return location;
  }

  function branchButton(segment, trigger) {
    const branch = button("›", `展开 ${segment.name} 的子目录`, "breadcrumb-branch");
    branch.setAttribute("aria-expanded", "false");
    branch.setAttribute("aria-controls", menu.id);
    branch.addEventListener("click", () => {
      clearTimeout(hoverTimer);
      if (anchor === branch && kind === "branch") dismiss();
      else openBranch(segment, trigger ?? branch);
    });
    if (!trigger) {
      branch.addEventListener("pointerenter", () => {
        if (preferences.expandOnHover && anchor !== branch) {
          hoverTimer = setTimeout(() => openBranch(segment, branch, false), 220);
        }
      });
      branch.addEventListener("pointerleave", () => clearTimeout(hoverTimer));
    }
    return branch;
  }

  function branchContents(label, children, takeFocus = true) {
    menu.setAttribute("aria-label", label);
    menu.replaceChildren(...children);
    popup.scrollTop = 0;
    position();
    if (takeFocus && !popup.hidden) (menu.querySelector("button") ?? menu).focus({ preventScroll: true });
  }

  function notice(text) {
    const message = document.createElement("div");
    message.className = "address-notice";
    message.setAttribute("role", "status");
    message.textContent = text;
    return message;
  }

  async function openBranch(segment, trigger, takeFocus = true) {
    show("branch", trigger);
    const request = generation;
    const label = `${segment.name} 的子目录`;
    branchContents(label, [notice("正在读取子目录…")], takeFocus);
    try {
      const children = await window.go.main.Browser.AddressChildren(index, snapshot.revision, segment.path);
      if (request !== generation) return;
      const items = children.map(child => locationButton(child, "address-choice"));
      branchContents(label, items.length ? items : [notice("没有可显示的子目录")], takeFocus);
    } catch (error) {
      if (request === generation) branchContents(label, [notice(`无法读取子目录（${error?.message ?? error}）`)], takeFocus);
    }
  }

  function renderBreadcrumbs() {
    const full = snapshot.breadcrumbs;
    const homeIndex = preferences.shortHome && home ? full.findIndex(segment => segment.path === home) : -1;
    segments = homeIndex >= 0 ? [{ ...full[homeIndex], name: "~" }, ...full.slice(homeIndex + 1)] : full;
    crumbs = segments.map((segment, i, all) => {
      const group = document.createElement("span");
      const location = locationButton(segment, "breadcrumb-location", true);
      const current = i === all.length - 1;
      group.className = "breadcrumb";
      if (current) {
        group.classList.add("current");
        location.setAttribute("aria-current", "location");
      }
      group.append(location, branchButton(segment));
      return group;
    });
    const label = preferences.collapseTail ? "后续路径" : "上层路径";
    overflow.title = label;
    overflow.setAttribute("aria-label", label);
    track.replaceChildren(...(preferences.collapseTail ? [...crumbs, overflow] : [overflow, ...crumbs]));
    fitBreadcrumbs();
  }

  function fitBreadcrumbs() {
    if (editing || form.hidden) return;
    track.classList.add("measuring");
    overflow.hidden = true;
    for (const crumb of crumbs) crumb.hidden = false;
    let count = 0;
    while (count < crumbs.length - 1 && track.scrollWidth > track.clientWidth) {
      overflow.hidden = false;
      crumbs[preferences.collapseTail ? crumbs.length - 1 - count : count].hidden = true;
      count++;
    }
    track.classList.remove("measuring");
    if (count !== collapsed.length && anchor === overflow) dismiss();
    collapsed = segments.slice(preferences.collapseTail ? segments.length - count : 0, preferences.collapseTail ? segments.length : count);
    position();
  }

  function showOverflow() {
    if (anchor === overflow && kind === "overflow") {
      dismiss();
      overflow.focus();
      return;
    }
    show("overflow", overflow);
    const rows = collapsed.map(segment => {
      const row = document.createElement("div");
      row.className = "address-ancestor";
      row.append(locationButton(segment, "address-choice", true), branchButton(segment, overflow));
      return row;
    });
    branchContents(overflow.title, rows);
  }

  operations.setAttribute("aria-controls", menu.id);
  operations.setAttribute("aria-expanded", "false");
  operations.addEventListener("click", () => {
    show("actions", operations);
    const items = actions.items().map(({ text, disabled, run }) => {
      const item = button(text, "", "address-choice");
      item.disabled = disabled;
      item.addEventListener("click", () => { dismiss(); operations.focus(); run(); });
      return item;
    });
    branchContents("文件操作", items);
  });
  form.querySelector("[data-address-refresh]").addEventListener("click", () => navigate("refresh"));
  form.querySelector(".address-bookmarks").addEventListener("click", actions.bookmarks);

  function queueCompletion(selectFirst = false) {
    dismiss();
    if (input.selectionStart !== input.selectionEnd) return;
    const caret = input.selectionStart;
    const text = input.value;
    const request = generation;
    timer = setTimeout(async () => {
      try {
        const items = await window.go.main.Browser.CompleteAddress(index, snapshot.revision, text.slice(0, caret), text.slice(caret));
        if (request !== generation || input.selectionStart !== caret || input.selectionEnd !== caret || !items.length) return;
        show("completion", input);
        suggestions = items;
        proposals.replaceChildren(...items.map((item, i) => {
          const option = document.createElement("div");
          option.id = `${proposals.id}-${i}`;
          option.className = "address-choice";
          option.setAttribute("role", "option");
          option.setAttribute("aria-selected", "false");
          option.textContent = item.name;
          option.title = item.insert + item.suffix;
          option.addEventListener("click", () => accept(item));
          return option;
        }));
        position();
        if (selectFirst) highlight(0);
      } catch {
        // Incomplete paths can refer to a parent directory that has not been typed yet.
      }
    }, selectFirst ? 0 : 65);
  }

  function highlight(i) {
    proposals.children[active]?.setAttribute("aria-selected", "false");
    active = i;
    const option = proposals.children[active];
    option.setAttribute("aria-selected", "true");
    input.setAttribute("aria-activedescendant", option.id);
    option.scrollIntoView({ block: "nearest" });
  }

  function accept(item) {
    input.value = item.insert + item.suffix;
    input.focus();
    input.setSelectionRange(item.insert.length, item.insert.length);
    if (item.suffix) dismiss();
    else queueCompletion();
  }

  editButton.addEventListener("click", edit);
  bar.addEventListener("click", event => {
    if (!editing && (event.target === track || event.target === bar || event.target.matches(".address-icon"))) edit();
  });
  overflow.addEventListener("click", showOverflow);
  form.addEventListener("submit", event => {
    event.preventDefault();
    if (editing) go(input.value);
  });
  input.addEventListener("compositionstart", dismiss);
  input.addEventListener("compositionend", () => queueCompletion());
  input.addEventListener("input", event => { if (!event.isComposing) queueCompletion(); });
  input.addEventListener("click", () => queueCompletion());
  input.addEventListener("keyup", event => {
    if (!event.isComposing && ["ArrowLeft", "ArrowRight", "Home", "End"].includes(event.key)) queueCompletion();
  });
  input.addEventListener("keydown", event => {
    if (event.isComposing || event.keyCode === 229) return;
    if (event.key === "Escape") {
      event.preventDefault();
      if (kind) dismiss();
      else {
        setEditing(false);
        editButton.focus();
      }
    } else if (event.key === "Enter") {
      event.preventDefault();
      const item = suggestions[active];
      go(item ? item.insert + item.suffix : input.value);
    } else if (event.key === "Tab" && !event.shiftKey && suggestions.length) {
      event.preventDefault();
      accept(suggestions[Math.max(0, active)]);
    } else if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      if (suggestions.length) {
        event.preventDefault();
        const last = suggestions.length - 1;
        highlight(event.key === "ArrowDown" ? (active === last ? 0 : active + 1) : (active <= 0 ? last : active - 1));
      } else if (event.key === "ArrowDown" && input.selectionStart === input.selectionEnd) {
        event.preventDefault();
        queueCompletion(true);
      }
    }
  });
  track.addEventListener("keydown", event => {
    if (event.key === "ArrowDown" && event.target.matches(".breadcrumb-branch, .breadcrumb-overflow")) {
      event.preventDefault();
      event.target.click();
    } else if (event.key === "Escape" && kind) {
      event.preventDefault();
      dismiss();
    }
  });
  popup.addEventListener("mousedown", event => {
    if (kind === "completion" && event.target.closest("[role='option']")) event.preventDefault();
  });
  menu.addEventListener("keydown", event => {
    if (event.key === "Escape") {
      event.preventDefault();
      const trigger = anchor;
      dismiss();
      trigger.focus();
    } else if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      const rows = [...menu.querySelectorAll(".address-choice")];
      if (!rows.length) return;
      event.preventDefault();
      const i = rows.indexOf(event.target.closest(".address-ancestor")?.firstElementChild ?? event.target);
      const next = event.key === "ArrowDown" ? (i + 1) % rows.length : (i > 0 ? i - 1 : rows.length - 1);
      rows[next].focus();
    }
  });

  function leave(event) {
    if (form.contains(event.target) || popup.contains(event.target)) return;
    if (editing) setEditing(false);
    else if (kind) dismiss();
  }

  document.addEventListener("pointerdown", leave);
  document.addEventListener("focusin", leave);
  new ResizeObserver(fitBreadcrumbs).observe(track);
  window.addEventListener("resize", position);
  document.addEventListener("scroll", event => {
    if (event.target.id === "pane-grid" && kind) dismiss();
  }, true);

  return {
    edit,
    configure(next, homeDirectory, isVisible) {
      preferences = next;
      home = homeDirectory;
      visible = isVisible;
      form.classList.toggle("bottom", preferences.bottom);
      form.classList.toggle("colored", preferences.colored);
      for (const control of form.querySelectorAll("[data-address-item]")) {
        control.hidden = Boolean(preferences[control.dataset.addressItem]);
      }
      for (const group of form.querySelectorAll(".navigation-buttons")) {
        group.hidden = !group.querySelector("button:not([hidden])");
      }
      setEditing(false);
      if (snapshot) renderBreadcrumbs();
    },
    update(next) {
      const changed = next.path !== snapshot?.path || next.tabId !== snapshot?.tabId;
      const newRevision = next.revision !== snapshot?.revision;
      snapshot = next;
      if (changed) {
        setEditing(false);
        renderBreadcrumbs();
      } else if (newRevision) {
        if (editing) queueCompletion();
        else dismiss();
      }
    },
  };
}
