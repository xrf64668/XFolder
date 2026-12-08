"use strict";

function bindRecoveries(dialog, active, refresh) {
  const list = dialog.querySelector("ul");
  const form = dialog.querySelector("form");
  const logs = dialog.querySelector(".file-operation-history");
  const history = dialog.querySelector("[data-operation-history]");
  const systemTrash = dialog.querySelector("[data-open-system-trash]");
  const status = dialog.querySelector("[role=status]");
  const apply = form.querySelector("button[type=submit]");
  let items = [];
  let selection;
  let target;
  let running = false;

  function report(text, error = false) {
    status.textContent = text;
    status.hidden = !text;
    status.classList.toggle("error", error);
  }
  function select(index) {
    selection = items[index];
    form.hidden = !selection;
    if (!selection) return;
    form.querySelector(".recovery-path").textContent = selection.path;
    form.querySelector(".original-path").textContent = selection.original;
    apply.disabled = selection.unavailable;
    form.elements.recoveryDestination.value = "original";
    form.querySelector(".current-path").textContent = target?.snapshot?.path ?? "";
    form.elements.recoveryDestination.options[1].disabled = !target?.snapshot || Boolean(target.snapshot.missingPath);
    list.querySelectorAll("button").forEach((button, i) => button.setAttribute("aria-pressed", String(i === index)));
  }
  async function load() {
    items = await window.go.main.Browser.Recoveries();
    list.replaceChildren(...items.map((item, index) => {
      const row = document.createElement("li");
      const button = document.createElement("button");
      button.type = "button";
      button.className = "library-item";
      button.textContent = (item.unavailable ? "不可用 · " : "") + item.original;
      button.addEventListener("click", () => { if (!running) select(index); });
      row.append(button);
      return row;
    }));
    dialog.querySelector(".recoveries-empty").hidden = Boolean(items.length);
    select(-1);
  }
  dialog.querySelector("[data-recoveries-close]").addEventListener("click", () => {
    if (!running) dialog.close();
  });
  dialog.addEventListener("cancel", event => { if (running) event.preventDefault(); });
  systemTrash.addEventListener("click", async () => {
    if (running) return;
    systemTrash.disabled = true;
    try {
      await window.go.main.Browser.OpenSystemTrash();
    } catch (error) {
      report(String(error?.message ?? error), true);
    } finally {
      systemTrash.disabled = false;
    }
  });
  form.addEventListener("submit", async event => {
    event.preventDefault();
    if (!selection || running) return;
    running = apply.disabled = true;
    form.elements.recoveryDestination.disabled = true;
    try {
      const current = form.elements.recoveryDestination.value === "current";
      const value = await window.go.main.Browser.RestoreRecovery(selection.path, current ? target.index : -1, current ? target.snapshot.revision : 0);
      await refresh();
      target = active();
      await load();
      report(`已恢复至 ${value}`);
    } catch (error) {
      report(String(error?.message ?? error), true);
    } finally {
      running = false;
      apply.disabled = Boolean(selection?.unavailable);
      form.elements.recoveryDestination.disabled = false;
    }
  });
  async function showHistory(expandLatest = false) {
    const entries = await window.go.main.Browser.FileOperationHistory();
    if (!dialog.open) return;
    const names = { mkdir: "新建文件夹", create: "新建文件", copy: "复制", move: "移动", rename: "重命名", remove: "移至恢复区", trash: operationLabels.trash[0] };
    let latest;
    logs.replaceChildren(...entries.map(entry => {
        const details = document.createElement("details");
        const title = document.createElement("summary");
        const text = document.createElement("pre");
        title.textContent = `${dateFormat.format(new Date(entry.time))} · ${names[entry.action] ?? entry.action} · ${entry.completed}/${entry.requested}`;
        text.textContent = [entry.error, ...(entry.items ?? []).map(item =>
          [item.source, item.destination && `→ ${item.destination}`, item.recovery && `恢复区 ${item.recovery}`, item.error, item.undone && "已撤销", item.undoError].filter(Boolean).join(" "))]
          .filter(Boolean).join("\n");
        details.append(title, text);
        if (entry.undoable) {
          const undo = document.createElement("button");
          undo.type = "button";
          undo.className = "operation-cancel";
          undo.textContent = `撤销 ${entry.undoable} 项`;
          undo.dataset.undoFileOperation = entry.id;
          undo.addEventListener("click", () => undoEntry(entry.id, undo));
          details.append(undo);
          if (expandLatest && !latest) {
            details.open = true;
            latest = undo;
          }
        }
        return details;
    }));
    if (!entries.length) logs.textContent = "暂无文件操作记录";
    logs.hidden = false;
    list.hidden = true;
    form.hidden = true;
    dialog.querySelector(".recoveries-empty").hidden = true;
    history.textContent = "查看恢复记录";
    latest?.focus();
  }

  async function undoEntry(id, button) {
    if (running) return;
    running = button.disabled = history.disabled = true;
    report("正在撤销…");
    try {
      const result = await window.go.main.Browser.UndoFileOperation(id);
      await refresh(result);
      target = active();
      await showHistory();
      const outcome = [result.completed && `已撤销 ${result.completed} 项。`,
        result.code === "conflict" ? "原位置已有同名项目，未覆盖文件。" : result.error,
        ...(result.recoveries ?? []).map(path => `已保留在 ${path}`)].filter(Boolean);
      report(outcome.join(" "), Boolean(result.error));
      const retry = [...logs.querySelectorAll("[data-undo-file-operation]")].find(control => control.dataset.undoFileOperation === id);
      if (retry) {
        retry.closest("details").open = true;
        retry.focus();
      } else history.focus();
    } catch (error) {
      report(String(error?.message ?? error), true);
    } finally {
      running = button.disabled = history.disabled = false;
    }
  }

  history.addEventListener("click", async () => {
    if (running) return;
    report("");
    try {
      if (logs.hidden) await showHistory();
      else {
        logs.hidden = true;
        list.hidden = false;
        select(-1);
        history.textContent = "文件操作日志";
        await load();
      }
    } catch (error) { report(String(error?.message ?? error), true); }
  });
  return (showUndo = false) => {
    if (document.querySelector("dialog[open]")) return;
    target = active();
    items = [];
    list.hidden = false;
    logs.hidden = true;
    history.textContent = "文件操作日志";
    list.replaceChildren();
    form.hidden = true;
    report("");
    dialog.showModal();
    const ready = showUndo === true ? showHistory(true) : load();
    ready.catch(error => report(String(error?.message ?? error), true));
  };
}
