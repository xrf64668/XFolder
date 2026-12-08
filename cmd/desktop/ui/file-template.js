"use strict";

function bindTemplateEditor(dialog) {
  const form = dialog.querySelector("form");
  const { previous, source, text, encoding } = form.elements;
  const status = dialog.querySelector("[role=status]");
  const remove = dialog.querySelector("[data-template-delete]");
  const save = form.querySelector("button[type=submit]");
  let items = [];
  let busy = false;
  const bridge = () => window.go.main.Browser;

  function feedback(message = "", failed = false) {
    status.hidden = !message;
    status.textContent = message;
    status.classList.toggle("error", failed);
  }
  function displaySource() {
    text.disabled = encoding.disabled = Boolean(source.value);
  }
  function displayItem() {
    const item = items.find(item => item.name === previous.value);
    for (const key of ["name", "filename", "source", "text", "encoding"]) {
      form.elements[key].value = item?.[key] ?? (key === "encoding" ? "utf8" : "");
    }
    remove.disabled = !item;
    displaySource();
    feedback();
  }
  async function refresh(selected = "") {
    items = await bridge().FileTemplates();
    previous.replaceChildren(new Option("新建模板", ""), ...items.map(item => new Option(item.name, item.name)));
    previous.value = selected;
    displayItem();
  }
  async function action(run) {
    if (busy) return;
    busy = true;
    save.disabled = true;
    try {
      await run();
    } catch (error) {
      feedback(String(error?.message ?? error), true);
    } finally {
      save.disabled = false;
      busy = false;
    }
  }

  previous.addEventListener("change", displayItem);
  dialog.querySelector("[data-template-close]").addEventListener("click", () => { if (!busy) dialog.close(); });
  dialog.addEventListener("cancel", event => { if (busy) event.preventDefault(); });
  dialog.querySelector("[data-template-pick]").addEventListener("click", () => action(async () => {
    const path = await bridge().ChooseLocalFile();
    if (path) source.value = path;
    displaySource();
  }));
  dialog.querySelector("[data-template-clear]").addEventListener("click", () => {
    source.value = "";
    displaySource();
  });
  remove.addEventListener("click", () => action(async () => {
    if (!previous.value) return;
    await bridge().RemoveFileTemplate(previous.value);
      document.dispatchEvent(new Event("file-templates-change"));
    await refresh();
    feedback("模板已移除");
  }));
  form.addEventListener("submit", event => {
    event.preventDefault();
    action(async () => {
      const item = Object.fromEntries(["name", "filename", "source", "text", "encoding"].map(key => [key, form.elements[key].value]));
      await bridge().SaveFileTemplate(previous.value, item);
      document.dispatchEvent(new Event("file-templates-change"));
      await refresh(item.name.trim());
      feedback("模板已保存");
    });
  });
  return () => {
    if (document.querySelector("dialog[open]")) return;
    dialog.showModal();
    action(() => refresh());
  };
}
