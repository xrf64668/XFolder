"use strict";

function bindBookmarks(navs, editor, { activePath, preferences, open, contextMenu, updated, report }) {
  const form = editor.querySelector("form");
  const status = editor.querySelector("[role=status]");
  const api = () => window.go.main.Browser;
  let dragSource;
  let editing;
  let busy = false;
  const collapsedGroups = new Map();

  function current() {
    navs.forEach((nav, side) => nav.querySelectorAll("button[data-bookmark]").forEach(button => {
      button.setAttribute("aria-current", String(button.dataset.bookmark === activePath(side)));
    }));
  }
  async function update(task) {
    if (busy) return;
    busy = true;
    try {
      const view = await task();
      if (!view) return false;
      updated(view);
      return true;
    } catch (error) {
      const text = String(error?.message ?? error);
      if (editor.open) {
        status.hidden = false;
        status.textContent = text;
      } else report(text);
      return false;
    } finally { busy = false; }
  }
  function edit(entry, group) {
    if (document.querySelector("dialog[open]")) return;
    editing = { entry, group };
    form.reset();
    form.querySelector("h2").textContent = entry ? "编辑目录书签" : "编辑书签分组";
    form.querySelector(".bookmark-path").textContent = entry?.path ?? "";
    form.elements.name.value = entry?.details.name ?? group?.name ?? "";
    form.elements.group.value = entry?.details.group ?? "";
    form.elements.color.value = entry?.details.color ?? "";
    form.querySelector(".bookmark-entry-fields").hidden = !entry;
    form.elements.name.required = Boolean(group);
    form.querySelector("[data-bookmark-preview]").hidden = !entry || entry.unavailable || document.documentElement.dataset.platform !== "darwin";
    status.hidden = true;
    editor.showModal();
  }
  function makeEntry(entry, side) {
    const button = document.createElement("button");
    button.textContent = entry.name;
    button.title = entry.path;
    button.type = "button";
    button.className = "location";
    button.dataset.bookmark = entry.path;
    button.dataset.color = entry.details.color;
    button.setAttribute("aria-controls", "pane-position-menu");
    button.setAttribute("aria-expanded", "false");
    button.draggable = true;
    button.addEventListener("click", () => open(entry.path, side));
    const showActions = event => {
      event.preventDefault();
      contextMenu(event, button, entry, side, () => edit(entry),
        () => update(() => api().Library("bookmark-remove", 0, entry.path)));
    };
    button.addEventListener("contextmenu", showActions);
    button.addEventListener("keydown", event => {
      if (event.key === "ContextMenu" || (event.shiftKey && event.key === "F10")) showActions(event);
    });
    button.addEventListener("dragstart", event => {
      dragSource = entry;
      event.dataTransfer.setData("application/x-xfolder-bookmark", "bookmark");
      event.dataTransfer.effectAllowed = "move";
    });
    button.addEventListener("dragend", () => { dragSource = undefined; });
    dropTarget(button, entry.details.group, entry.path);
    return button;
  }
  function dropTarget(element, group, before = "") {
    element.addEventListener("dragover", event => {
      if (!dragSource) return;
      event.preventDefault();
      event.stopPropagation();
      event.dataTransfer.dropEffect = "move";
    });
    element.addEventListener("drop", event => {
      if (!dragSource) return;
      event.preventDefault();
      event.stopPropagation();
      const from = dragSource;
      dragSource = undefined;
      if (from.path === before) return;
      update(async () => {
        if (preferences().confirmBookmarkDrop && !await api().ConfirmAction(`调整「${from.name}」的位置？`)) return;
        return api().EditBookmark(from.path, { ...from.details, group }, before);
      });
    });
  }
  function render(view) {
    const forgetGroups = preferences().forgetBookmarkGroups;
    if (!forgetGroups) collapsedGroups.clear();
    navs.forEach((nav, side) => {
      nav.hidden = !view.bookmarks.length && !view.bookmarkGroups.length;
      const entries = view.bookmarks.filter(entry => !entry.details.group).map(entry => makeEntry(entry, side));
      const groups = view.bookmarkGroups.map(group => {
        const details = document.createElement("details");
        const summary = document.createElement("summary");
        details.dataset.bookmarkGroup = group.name;
        details.open = forgetGroups ? !collapsedGroups.get(group.name) : !group.collapsed;
        summary.textContent = group.name;
        summary.addEventListener("click", async event => {
          event.preventDefault();
          const collapsed = details.open;
          if (preferences().forgetBookmarkGroups) {
            collapsedGroups.set(group.name, collapsed);
            navs.forEach(other => other.querySelectorAll("[data-bookmark-group]").forEach(mirrored => {
              if (mirrored.dataset.bookmarkGroup === group.name) mirrored.open = !collapsed;
            }));
          } else {
            await update(() => api().EditBookmarkGroup("collapse", group.name, "", collapsed));
            const button = nav.querySelectorAll("details[data-bookmark-group]");
            [...button].find(item => item.dataset.bookmarkGroup === group.name)?.querySelector("summary").focus();
          }
        });
        summary.addEventListener("contextmenu", event => { event.preventDefault(); edit(null, group); });
        details.append(summary, ...view.bookmarks.filter(entry => entry.details.group === group.name).map(entry => makeEntry(entry, side)));
        dropTarget(summary, group.name);
        return details;
      });
      nav.replaceChildren(...entries, ...groups);
    });
    current();
  }
  form.addEventListener("submit", async event => {
    event.preventDefault();
    const { entry, group } = editing;
    const name = form.elements.name.value;
    const success = entry
      ? await update(() => api().EditBookmark(entry.path, { name, group: form.elements.group.value, color: form.elements.color.value }, ""))
      : await update(() => api().EditBookmarkGroup("rename", group.name, name, false));
    if (success) editor.close();
  });
  form.querySelector("[data-bookmark-remove]").addEventListener("click", async () => {
    const { entry, group } = editing;
    const done = entry ? await update(() => api().Library("bookmark-remove", 0, entry.path))
      : await update(() => api().EditBookmarkGroup("remove", group.name, "", false));
    if (done) editor.close();
  });
  form.querySelector("[data-bookmark-close]").addEventListener("click", () => { if (!busy) editor.close(); });
  navs.forEach(nav => dropTarget(nav, ""));
  form.querySelector("[data-bookmark-preview]").addEventListener("click", () => api().SpotlightAction(0, editing.entry.path, "preview")
    .catch(error => report(String(error?.message ?? error))));
  return { render, current, edit };
}
