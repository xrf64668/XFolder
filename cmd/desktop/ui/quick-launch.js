"use strict";

function bindQuickLaunch(dialog, { pane, updated }) {
  const form = dialog.querySelector("form");
  const latest = dialog.querySelector(".quick-launch-items");
  const status = dialog.querySelector("[role=status]");
  const save = form.querySelector("button[type=submit]");
  const api = () => window.go.main.Browser;
  let items = [];
  let selected = "";
  let busy = false;

  function report(value, failed = false) {
    status.hidden = !value;
    status.textContent = value;
    status.classList.toggle("error", failed);
  }
  function edit(item) {
    form.reset();
    selected = item?.name ?? "";
    form.querySelector("[data-launch-remove]").disabled = !item;
    for (const [key, value] of Object.entries(item ?? {})) {
      form.elements[key].value = key === "args" ? (value ?? []).join("\n") : value;
    }
    updateType();
  }
  function updateType() {
    const service = form.elements.type.value === "service";
    form.elements.type.querySelector('option[value="service"]').disabled = document.documentElement.dataset.platform !== "darwin";
    form.querySelector("[data-launch-program]").textContent = service ? "服务名称"
      : form.elements.type.value === "shortcut" ? "快捷指令名称" : "程序路径";
    form.querySelector("[data-launch-service-help]").hidden = !service;
    form.elements.args.disabled = service;
    form.elements.args.closest("label").hidden = service;
  }
  form.elements.type.addEventListener("change", updateType);
  async function run(name, target = pane()) {
    if (!target.snapshot || target.snapshot.missingPath) throw new Error("请先选择有效的窗格目录");
    await api().RunQuickLaunch(name, target.index, target.snapshot.revision, target.rows);
  }
  function render(next) {
    items = next;
    updated(items);
    if (!dialog.open) return;
    latest.replaceChildren(...items.map(item => {
      const li = document.createElement("li");
      const launch = document.createElement("button");
      const configure = document.createElement("button");
      launch.type = configure.type = "button";
      launch.textContent = [item.icon, item.name].filter(Boolean).join(" ");
      launch.className = "library-item";
      launch.disabled = item.type === "service" && (document.documentElement.dataset.platform !== "darwin" || !pane().rows.length);
      configure.textContent = "编辑";
      configure.addEventListener("click", () => edit(item));
      launch.addEventListener("click", async () => {
        try { await run(item.name); dialog.close(); }
        catch (error) { report(String(error?.message ?? error), true); }
      });
      li.append(launch, configure);
      return li;
    }));
  }
  async function change(action, item = {}) {
    if (busy) return;
    busy = save.disabled = true;
    try {
      render(await api().QuickLaunches(action, selected, item));
      if (action !== "list") {
        edit(action === "save" ? items.find(entry => entry.name === item.name) : null);
        report(action === "save" ? "已保存快捷启动" : "已移除快捷启动");
      }
    } catch (error) {
      if (dialog.open) report(String(error?.message ?? error), true);
    } finally { busy = save.disabled = false; }
  }
  form.addEventListener("submit", event => {
    event.preventDefault();
    const data = Object.fromEntries(new FormData(form));
    data.name = data.name.trim();
    data.args = data.args ? data.args.split("\n") : [];
    change("save", data);
  });
  form.querySelector("[data-launch-remove]").addEventListener("click", () => change("remove"));
  form.querySelector("[data-launch-new]").addEventListener("click", () => edit(null));
  dialog.querySelector("[data-launch-close]").addEventListener("click", () => { if (!busy) dialog.close(); });
  return {
    open() {
      if (document.querySelector("dialog[open]")) return;
      edit(null);
      report("");
      dialog.showModal();
      render(items);
      change("list");
    },
    run,
    read: () => change("list"),
  };
}
