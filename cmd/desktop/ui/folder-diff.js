"use strict";

function bindFolderDiff(dialog, refreshPanes) {
  const form = dialog.querySelector("form");
  const results = dialog.querySelector(".diff-items");
  const status = dialog.querySelector("[role=status]");
  const apply = dialog.querySelector("button[type=submit]");
  const close = dialog.querySelector("[data-diff-close]");
  const execute = dialog.querySelector("[data-diff-execute]");
  const direction = form.elements.direction;
  const confirm = form.elements.confirmChanges;
  const actionsUI = dialog.querySelector(".sync-options");
  const bridge = () => window.go.main.Browser;
  const fields = ["target", "include", "exclude", "hidden"].map(key => form.elements[key]);
  const reasons = {
    "left-only": "源窗格独有", "right-only": "对照窗格独有", "type-conflict": "类型冲突",
    "left-newer": "源窗格较新", "right-newer": "对照窗格较新", different: "同时间但内容不同", "special-item": "特殊项目",
  };
  const actions = {
    "copy-left": "复制到对照窗格", "copy-right": "复制到源窗格",
    "move-left": "移动到对照窗格", "move-right": "移动到源窗格",
    "recover-left": "将源窗格项目移至恢复区", "recover-right": "将对照窗格项目移至恢复区",
  };
  let source;
  let targets;
  let running = false;
  let items = [];
  const presets = form.elements.syncPreset;
  const presetPanel = form.querySelector(".sync-presets");
  const fixedPaths = [form.elements.syncLeft, form.elements.syncRight];
  let saved = [];
  const currentFilter = () => {
    const patterns = value => value.split(",").map(part => part.trim()).filter(Boolean);
    return { hidden: form.elements.hidden.checked, include: patterns(form.elements.include.value), exclude: patterns(form.elements.exclude.value) };
  };
  function listPresets(selected = "") {
    presets.replaceChildren(new Option("不使用预置", ""), ...saved.map(item => new Option(item.name, item.name)));
    presets.value = selected;
  }
  async function editPresets(action, rule = {}, chosen = "") {
    if (running) return;
    try {
      saved = await bridge().SyncPresets(action, rule);
      if (!dialog.open) return;
      listPresets(action === "save" ? rule.name : chosen);
      if (chosen && presets.value) {
        presets.dispatchEvent(new Event("change"));
        form.requestSubmit();
      }
      if (action !== "list") {
        document.dispatchEvent(new Event("sync-presets-change"));
        update(action === "save" ? "已保存同步预置" : "已移除同步预置");
      }
    } catch (error) { update(String(error?.message ?? error), true); }
  }
  function fillPair() {
    fixedPaths[0].value = source.snapshot.path;
    fixedPaths[1].value = targets[Number(form.elements.target.value)]?.snapshot.path ?? "";
  }
  function usesFixedPaths() {
    return Boolean(presets.value) || fixedPaths[0].value !== source.snapshot.path
      || fixedPaths[1].value !== (targets[Number(form.elements.target.value)]?.snapshot.path ?? "");
  }
  form.elements.target.addEventListener("change", () => {
    presets.value = "";
    fillPair();
  });
  presets.addEventListener("change", () => {
    clearPlan();
    const item = saved.find(record => record.name === presets.value);
    if (!item) { fillPair(); return; }
    form.elements.syncPresetName.value = item.name;
    fixedPaths[0].value = item.left;
    fixedPaths[1].value = item.right;
    form.elements.syncDirection.value = item.direction;
    form.elements.include.value = (item.filter.include ?? []).join(",");
    form.elements.exclude.value = (item.filter.exclude ?? []).join(",");
    form.elements.hidden.checked = item.filter.hidden;
  });
  [...fixedPaths, form.elements.syncDirection].forEach(control => control.addEventListener("change", clearPlan));
  form.querySelector("[data-sync-save]").addEventListener("click", () => editPresets("save", {
    name: form.elements.syncPresetName.value.trim(), left: fixedPaths[0].value, right: fixedPaths[1].value,
    direction: direction.value || form.elements.syncDirection.value, filter: currentFilter(),
  }));
  form.querySelector("[data-sync-remove]").addEventListener("click", () => {
    if (presets.value) editPresets("remove", { name: presets.value });
  });

  function picked() {
    return [...results.querySelectorAll("select")].flatMap(s => s.value ? [{ path: s.dataset.path, action: s.value }] : []);
  }
  function updateExecute() {
    execute.disabled = running || !confirm.checked || !picked().length;
  }
  function clearPlan() {
    items = [];
    confirm.checked = false;
    direction.value = "";
    actionsUI.hidden = true;
    execute.hidden = true;
    execute.disabled = true;
    results.replaceChildren();
  }
  fields.forEach(field => field.addEventListener("change", clearPlan));
  confirm.addEventListener("change", updateExecute);
  results.addEventListener("change", () => {
    confirm.checked = false;
    updateExecute();
  });
  direction.addEventListener("change", () => {
    results.querySelectorAll("select").forEach((control, index) => {
      const item = items[index];
      const side = direction.value === "both" ? item.kind.startsWith("left-") ? "left" : item.kind.startsWith("right-") ? "right" : ""
        : direction.value;
      const action = side ? `copy-${side}` : "";
      control.value = item.actions?.includes(action) ? action : "";
    });
    confirm.checked = false;
    updateExecute();
  });

  function update(message, error = false) {
    status.hidden = !message;
    status.textContent = message;
    status.classList.toggle("error", error);
  }
  function dismiss() {
    if (running) {
      update("正在取消…");
      bridge().CancelOperation().catch(error => update(String(error), true));
    } else dialog.close();
  }
  close.addEventListener("click", dismiss);
  dialog.addEventListener("cancel", event => {
    if (running) { event.preventDefault(); dismiss(); }
  });
  form.addEventListener("submit", async event => {
    event.preventDefault();
    if (running) return;
    const other = targets[Number(form.elements.target.value)];
    const filter = currentFilter();
    const controls = [...fields, ...presetPanel.querySelectorAll("input,select,button")];
    running = true;
    apply.disabled = true;
    controls.forEach(field => { field.disabled = true; });
    close.textContent = "取消";
    update("正在比较…");
    clearPlan();
    try {
      items = usesFixedPaths() || !other
        ? await bridge().CompareSyncPreset(fixedPaths[0].value, fixedPaths[1].value, filter)
        : await bridge().CompareFolders(source.index, source.snapshot.revision, other.index, other.snapshot.revision, filter);
      for (const entry of items) {
        const row = document.createElement("li");
        const name = document.createElement("span");
        const reason = document.createElement("small");
        name.textContent = entry.path + (entry.directory ? "/" : "");
        reason.textContent = reasons[entry.kind];
        row.append(name, reason);
        const choices = document.createElement("select");
        choices.dataset.path = entry.path;
        choices.setAttribute("aria-label", `${entry.path} 的处理方式`);
        choices.replaceChildren(new Option("忽略", ""), ...(entry.actions ?? []).map(action => new Option(actions[action], action)));
        choices.disabled = !entry.actions?.length;
        row.append(choices);
        results.append(row);
      }
      actionsUI.hidden = execute.hidden = !items.some(item => item.actions?.length);
      direction.value = form.elements.syncDirection.value;
      if (direction.value) direction.dispatchEvent(new Event("change"));
      update(items.length ? `${items.length} 项差异` : "两个文件夹内容一致");
    } catch (error) {
      update(String(error?.message ?? error), true);
    } finally {
      running = false;
      controls.forEach(field => { field.disabled = false; });
      apply.disabled = false;
      close.textContent = "关闭";
    }
  });
  execute.addEventListener("click", async () => {
    if (execute.disabled) return;
    const choices = picked();
    const other = targets[Number(form.elements.target.value)];
    running = true;
    form.querySelectorAll("select,input").forEach(control => { control.disabled = true; });
    apply.disabled = execute.disabled = true;
    close.textContent = "取消";
    update("正在同步…");
    try {
      const result = await bridge().ApplyFolderSync(choices);
      const snapshots = await refreshPanes(source.index, ...(other ? [other.index] : []));
      source.snapshot = snapshots[0];
      if (other) other.snapshot = snapshots[1];
      const info = [`已完成 ${result.completed} / ${choices.length} 项`, result.error,
        ...(result.recoveries ?? []).map(path => `原件保留在 ${path}`)].filter(Boolean).join("\n");
      update(info, Boolean(result.error));
    } catch (error) {
      update(String(error?.message ?? error), true);
    } finally {
      running = false;
      form.querySelectorAll("select,input").forEach(control => { control.disabled = false; });
      clearPlan();
      close.textContent = "关闭";
      apply.disabled = false;
    }
  });
  return (from, choices, preset = "") => {
    if (document.querySelector("dialog[open]")) return;
    source = from;
    targets = choices;
    dialog.querySelector(".diff-source").textContent = from.snapshot.path;
    form.elements.target.replaceChildren(...choices.map((choice, i) => new Option(`${choice.label} · ${choice.snapshot.path}`, String(i))));
    clearPlan();
    form.elements.syncDirection.value = "";
    form.elements.syncPresetName.value = "";
    fillPair();
    listPresets();
    presetPanel.open = Boolean(preset) || !choices.length;
    update("");
    dialog.showModal();
    editPresets("list", {}, preset);
  };
}
