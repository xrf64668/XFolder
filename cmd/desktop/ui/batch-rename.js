"use strict";

function bindBatchRename(dialog, updatePane, presetsChanged) {
  const form = dialog.querySelector("form");
  const fields = form.querySelector(".rename-fields");
  const list = dialog.querySelector(".rename-preview");
  const status = dialog.querySelector("[role=status]");
  const apply = form.querySelector("button[type=submit]");
  const close = form.querySelector("[data-rename-close]");
  const presets = form.elements.preset;
  const modeButton = form.querySelector("[data-rename-mode]");
  const bridge = () => window.go.main.Browser;
  const ruleControls = [...fields.querySelectorAll("[name]:not([name=preset], [name=presetName])")];
  const readRule = () => Object.fromEntries(
    ruleControls.map(control => [control.name, control.type === "checkbox" ? control.checked : control.type === "number" ? Number(control.value) : control.value]),
  );
  let source;
  let saved = [];
  let generation = 0;
  let running = false;
  let timer;

  function message(value, error = false) {
    status.textContent = value;
    status.hidden = !value;
    status.classList.toggle("error", error);
  }
  function itemList(items) {
    list.replaceChildren(...items.map(item => {
      const row = document.createElement("li");
      const label = document.createElement("span");
      const name = document.createElement("input");
      label.textContent = item.from;
      name.value = item.to;
      name.setAttribute("aria-label", `${item.from} 的新名称`);
      name.spellcheck = false;
      row.append(label, name);
      return row;
    }));
  }
  function names() {
    return [...list.querySelectorAll("input")].map(input => input.value);
  }
  function preview(edited = null) {
    const request = ++generation;
    apply.disabled = true;
    clearTimeout(timer);
    timer = setTimeout(async () => {
      try {
        const plan = await bridge().PlanRename(source.index, source.revision, source.rows, readRule(), edited);
        if (request !== generation || !dialog.open) return;
        if (edited === null) itemList(plan.items);
        const changed = plan.items.filter(item => item.from !== item.to).length;
        message(plan.problem || `${changed} 项将重命名`, Boolean(plan.problem));
        apply.disabled = Boolean(plan.problem) || !changed;
      } catch (error) {
        if (request === generation && dialog.open) message(String(error?.message ?? error), true);
      }
    }, 90);
  }

  async function editPresets(action, rule, initial = "") {
    const previous = source;
    try {
      const result = await bridge().RenamePresets(action, rule);
      presetsChanged(result);
      if (previous !== source || !dialog.open) return;
      saved = result;
      presets.replaceChildren(new Option("无预置", ""), ...saved.map(item => new Option(item.name, item.name)));
      presets.value = action === "save" ? rule.name : "";
      if (initial) {
        const preset = saved.find(item => item.name === initial);
        if (!preset) {
          message("该重命名预置已移除", true);
          return;
        }
        presets.value = preset.name;
        useRule(preset);
      }
      if (action !== "list") message(action === "save" ? "预置已保存" : "预置已移除");
    } catch (error) {
      if (previous === source && dialog.open) message(String(error?.message ?? error), true);
    } finally {
      if (initial && previous === source) fields.disabled = false;
    }
  }

  function showRules(show) {
    fields.hidden = !show;
    modeButton.setAttribute("aria-expanded", String(show));
  }
  modeButton.addEventListener("click", () => showRules(fields.hidden));
  fields.addEventListener("input", () => preview());
  list.addEventListener("input", () => preview(names()));
  function useRule(rule) {
    form.elements.presetName.value = rule.name;
    for (const control of ruleControls) {
      const value = rule[control.name];
      if (control.type === "checkbox") control.checked = Boolean(value);
      else if (control.type === "number" && !control.defaultValue && !value) control.value = "";
      else control.value = control.name === "step" ? value || 1 : value ?? control.defaultValue ?? "";
    }
    preview();
  }
  presets.addEventListener("change", () => {
    const rule = saved.find(item => item.name === presets.value);
    if (rule) useRule(rule);
  });
  form.querySelector("[data-rename-save]").addEventListener("click", () => {
    editPresets("save", { ...readRule(), name: form.elements.presetName.value.trim() });
  });
  form.querySelector("[data-rename-remove]").addEventListener("click", () => {
    if (presets.value) editPresets("remove", { name: presets.value });
  });
  form.querySelector("[data-rename-reset]").addEventListener("click", () => {
    form.reset();
    preview();
  });
  close.addEventListener("click", () => {
    if (running) bridge().CancelOperation().catch(error => message(String(error), true));
    else dialog.close();
  });
  dialog.addEventListener("cancel", event => {
    if (running) { event.preventDefault(); close.click(); }
  });
  dialog.addEventListener("close", () => {
    generation++;
    clearTimeout(timer);
  });
  form.addEventListener("submit", async event => {
    event.preventDefault();
    if (running || apply.disabled) return;
    running = true;
    const output = names();
    apply.disabled = fields.disabled = modeButton.disabled = true;
    list.querySelectorAll("input").forEach(input => { input.disabled = true; });
    close.textContent = "取消操作";
    message("正在重命名…");
    try {
      const result = await bridge().ApplyRename(source.index, source.revision, source.rows, output);
      updatePane(source.index, result.snapshot);
      list.textContent = "";
      const entry = document.createElement("li");
      const log = result.error
        ? [result.error, result.recovery && `恢复位置 ${result.recovery}`].filter(Boolean).join("\n")
        : `已重命名 ${result.changed} 项\n${source.original.map((name, index) => `${name} → ${output[index]}`).filter((line, index) => source.original[index] !== output[index]).join("\n")}`;
      entry.textContent = log;
      entry.className = "rename-log";
      list.append(entry);
      message(result.error ? "操作遇到错误" : "操作完成", Boolean(result.error));
    } catch (error) {
      message(String(error?.message ?? error), true);
    } finally {
      running = false;
      close.textContent = "关闭";
    }
  });

  return (index, snapshot, rows, advanced, preset = "") => {
    if (document.querySelector("dialog[open]")) return;
    source = { index, revision: snapshot.revision, rows, original: rows.map(row => snapshot.entries[row].name) };
    form.reset();
    fields.disabled = Boolean(preset);
    modeButton.disabled = false;
    showRules(advanced);
    list.replaceChildren();
    apply.disabled = true;
    message("");
    dialog.showModal();
    editPresets("list", {}, preset);
    if (!preset) preview();
  };
}

function bindRenameHistory(dialog) {
  const container = dialog.querySelector(".rename-history-items");
  const status = dialog.querySelector("[role=status]");
  dialog.querySelector("[data-rename-history-close]").addEventListener("click", () => dialog.close());
  return async () => {
    if (document.querySelector("dialog[open]")) return;
    container.replaceChildren();
    status.hidden = true;
    dialog.showModal();
    try {
      const records = await window.go.main.Browser.RenameHistory();
      for (const record of records) {
        const details = document.createElement("details");
        const heading = document.createElement("summary");
        const content = document.createElement("pre");
        heading.textContent = `${dateFormat.format(new Date(record.time))} · ${record.changed} 项`;
        content.textContent = [record.directory, record.error, record.recovery,
          ...(record.items ?? []).map(item => `${item.from} → ${item.to}`)].filter(Boolean).join("\n");
        details.append(heading, content);
        container.append(details);
      }
      if (!records.length) {
        status.textContent = "暂无批量重命名记录";
        status.hidden = false;
      }
    } catch (error) {
      status.textContent = String(error?.message ?? error);
      status.hidden = false;
    }
  };
}
