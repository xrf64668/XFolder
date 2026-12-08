"use strict";

function bindFolderDisplay(dialog, apply) {
  const form = dialog.querySelector("form");
  const status = dialog.querySelector("[role=status]");
  const submit = form.querySelector("button[type=submit]");
  const reset = form.querySelector("[data-display-reset]");
  const close = form.querySelector("[data-display-close]");
  let source;

  async function save(display) {
    if (submit.disabled) return;
    submit.disabled = close.disabled = reset.disabled = true;
    status.hidden = true;
    try {
      const updated = await window.go.main.Browser.SaveFolderDisplay(source.index, source.revision, display);
      apply(updated);
      dialog.close();
    } catch (error) {
      status.hidden = false;
      status.textContent = String(error?.message ?? error);
    } finally {
      submit.disabled = close.disabled = false;
      reset.disabled = !source.saved;
    }
  }
  form.addEventListener("submit", event => {
    event.preventDefault();
    const display = Object.fromEntries([...form.querySelectorAll("[name]")].map(control => [
      control.name, control.type === "checkbox" ? control.checked : control.value,
    ]));
    display.hideMode = display.mode === "hide";
    display.showMode = display.mode === "show";
    delete display.mode;
    save(display);
  });
  close.addEventListener("click", () => dialog.close());
  reset.addEventListener("click", () => save(null));
  dialog.addEventListener("cancel", event => {
    if (submit.disabled) event.preventDefault();
  });
  return (index, snapshot, saved) => {
    if (!snapshot || snapshot.missingPath || document.querySelector("dialog[open]")) return;
    source = { index, revision: snapshot.revision, saved };
    dialog.querySelector(".display-path").textContent = snapshot.path;
    form.reset();
    form.elements.view.value = snapshot.viewMode || "list";
    if (saved) {
      for (const control of form.querySelectorAll("[name]")) {
        if (control.type === "checkbox") control.checked = Boolean(saved[control.name]);
        else if (Object.hasOwn(saved, control.name)) control.value = saved[control.name];
      }
      form.elements.mode.value = saved.hideMode ? "hide" : saved.showMode ? "show" : "auto";
    }
    status.hidden = true;
    reset.disabled = !saved;
    dialog.showModal();
  };
}

const displayKinds = { folder: "文件夹", code: "代码", document: "文档", media: "媒体", archive: "归档", system: "其他" };
const filenameCollator = new Intl.Collator(undefined, { numeric: true, sensitivity: "base" });

function orderFolderEntries(entries, display) {
  const ordered = entries.map((entry, index) => ({
    entry, index, kind: fileKind(entry.name, entry.directory),
  }));
  if (!display) return ordered;
  return ordered.sort((a, b) => {
    const names = filenameCollator.compare(a.entry.name, b.entry.name);
    if (display.group === "kind" && a.kind !== b.kind) {
      if (a.kind === "folder") return -1;
      if (b.kind === "folder") return 1;
      return filenameCollator.compare(displayKinds[a.kind], displayKinds[b.kind]);
    }
    if (a.entry.directory !== b.entry.directory) return a.entry.directory ? -1 : 1;
    const value = display.sort === "modified" ? Date.parse(a.entry.modified) - Date.parse(b.entry.modified)
      : display.sort === "size" ? a.entry.size - b.entry.size
      : display.sort === "kind" ? filenameCollator.compare(displayKinds[a.kind], displayKinds[b.kind]) : names;
    return (value || names) * (display.descending ? -1 : 1);
  });
}
