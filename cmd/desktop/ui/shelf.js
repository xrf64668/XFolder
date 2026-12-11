"use strict";

function bindShelf(dialog, shelfButtons, { current, transfer, renamed }) {
  const list = dialog.querySelector("ul");
  const status = dialog.querySelector("[role=status]");
  const copy = dialog.querySelector("[data-shelf-copy]");
  const move = dialog.querySelector("[data-shelf-move]");
  const remove = dialog.querySelector("[data-shelf-remove]");
  const clear = dialog.querySelector("[data-shelf-clear]");
  const hashes = dialog.querySelector("[data-shelf-hashes]");
  const share = dialog.querySelector("[data-shelf-share]");
  const rename = dialog.querySelector("[data-shelf-rename]");
  const renameForm = dialog.querySelector(".shelf-rename");
  const fields = renameForm.querySelector(".shelf-rename-fields");
  const saveName = renameForm.querySelector("[type=submit]");
  const services = dialog.querySelector("[data-shelf-service]");
  const float = dialog.querySelector("[data-shelf-float]");
  const digest = dialog.querySelector(".shelf-digests");
  const bridge = () => window.go.main.Browser;
  let items = [];
  let queue = Promise.resolve();
  let renaming;

  function report(message, error = false) {
    status.textContent = message;
    status.hidden = !message;
    status.classList.toggle("error", error);
  }
  function selection() {
    return [...list.querySelectorAll("input:checked")].map(input => items[Number(input.value)]);
  }
  function controls() {
    const selected = selection();
    remove.disabled = !selected.length;
    copy.disabled = move.disabled = !selected.length || selected.some(item => item.unavailable);
    clear.disabled = !items.length;
    hashes.disabled = copy.disabled || selected.length > 32;
    rename.disabled = copy.disabled || selected.length > 100 || !renameForm.hidden;
    share.disabled = copy.disabled;
    services.disabled = copy.disabled || selected.length > 100;
    share.hidden = document.documentElement.dataset.platform !== "darwin";
  }
  function closeRename() {
    renaming = undefined;
    renameForm.hidden = true;
    controls();
  }
  function render(next) {
    const previous = new Set(selection().map(item => item.path));
    items = next;
    list.replaceChildren(...items.map((item, index) => {
      const row = document.createElement("li");
      const label = document.createElement("label");
      const checkbox = document.createElement("input");
      const name = document.createElement("span");
      const path = document.createElement("small");
      checkbox.type = "checkbox";
      checkbox.value = index;
      checkbox.checked = previous.has(item.path);
      name.textContent = item.name;
      path.textContent = item.unavailable ? `不可用 · ${item.path}` : item.path;
      path.title = item.path;
      label.append(checkbox, name, path);
      row.append(label);
      return row;
    }));
    shelfButtons.forEach(button => { button.textContent = items.length ? `暂存架 · ${items.length}` : "暂存架"; });
    dialog.querySelector(".shelf-empty").hidden = Boolean(items.length);
    controls();
  }
  function request(action, source = {}, paths = []) {
    const task = queue.then(async () => {
      try {
        const next = action === "add" && source.parts?.length
          ? await bridge().AddExpandedToShelf(source.pane, source.revision, source.parts)
          : action ? await bridge().ChangeShelf(action, source.pane ?? 0, source.revision ?? 0, source.rows ?? [], paths)
          : await bridge().ShelfItems();
        render(next);
        report("");
        return true;
      } catch (error) {
        report(String(error?.message ?? error), true);
        return false;
      }
    });
    queue = task;
    return task;
  }
  async function importItems(task) {
    try {
      render(await task());
      report("");
    } catch (error) {
      report(String(error?.message ?? error), true);
    }
  }
  float.addEventListener("click", () => bridge().OpenFloatingShelf()
    .then(() => dialog.close(), error => report(String(error?.message ?? error), true)));
  services.addEventListener("change", () => {
    const name = services.value;
    services.selectedIndex = 0;
    if (name) bridge().RunShelfService(name, selection().map(item => item.path))
      .catch(error => report(String(error?.message ?? error), true));
  });
  dialog.querySelector("[data-shelf-clipboard]").addEventListener("click", () => importItems(() => bridge().AddClipboardToShelf()));
  dialog.querySelector("[data-shelf-url]").addEventListener("click", () => importItems(() => bridge()
    .AddWebToShelf(dialog.querySelector(".shelf-url").value)));
  function send(action) {
    const items = selection();
    if (!items.length) return;
    const target = current();
    dialog.close();
    transfer(action, target, items.map(item => item.path));
  }
  list.addEventListener("change", () => {
    digest.hidden = true;
    closeRename();
  });
  rename.addEventListener("click", () => {
    renaming = selection();
    renameForm.hidden = false;
    fields.replaceChildren(...renaming.map(item => {
      const label = document.createElement("label");
      const input = document.createElement("input");
      label.textContent = item.name;
      label.title = item.path;
      input.name = "filename";
      input.required = true;
      input.spellcheck = false;
      input.value = item.name;
      label.append(input);
      return label;
    }));
    fields.querySelector("input").select();
    controls();
  });
  renameForm.querySelector("[data-shelf-rename-cancel]").addEventListener("click", closeRename);
  renameForm.addEventListener("submit", event => {
    event.preventDefault();
    if (!renaming || saveName.disabled) return;
    const source = renaming;
    const names = [...fields.querySelectorAll("input")].map(input => input.value);
    if (source.every((item, index) => item.name === names[index])) { closeRename(); return; }
    saveName.disabled = true;
    queue = queue.then(async () => {
      try {
        const next = source.length === 1 ? await bridge().RenameShelf(source[0].path, names[0])
          : await bridge().RenameShelfBatch(source.map(item => item.path), names);
        closeRename();
        render(next);
        digest.hidden = true;
        report("已重命名");
        renamed();
      } catch (error) {
        if (source.length > 1) {
          closeRename();
          render(await bridge().ShelfItems().catch(() => items));
          renamed();
        }
        report(String(error?.message ?? error), true);
      } finally {
        saveName.disabled = false;
      }
    });
  });
  share.addEventListener("click", () => bridge().ShareShelf(selection().map(item => item.path))
    .catch(error => report(String(error?.message ?? error), true)));
  hashes.addEventListener("click", async () => {
    const paths = selection().map(item => item.path);
    hashes.disabled = true;
    digest.hidden = true;
    report("正在计算哈希…");
    try {
      const items = await bridge().ShelfHashes(paths);
      digest.textContent = items.map(item => [item.path, ...(item.digests ?? []).map(value => `${value.algorithm} ${value.value}`)].join("\n")).join("\n\n");
      digest.hidden = false;
      report("");
    } catch (error) { report(String(error?.message ?? error), true); }
    finally { controls(); }
  });
  copy.addEventListener("click", () => send("copy"));
  move.addEventListener("click", () => send("move"));
  remove.addEventListener("click", () => request("remove", {}, selection().map(item => item.path)));
  clear.addEventListener("click", () => request("clear"));
  dialog.querySelector("[data-shelf-close]").addEventListener("click", () => {
    if (document.documentElement.dataset.shelfWindow === "true") window.runtime.Quit();
    else dialog.close();
  });
  dialog.querySelector("[data-shelf-add]").addEventListener("click", async () => {
    try {
      const path = await bridge().ChooseLocalFile();
      if (path && dialog.open) await request("add", {}, [path]);
    } catch (error) { report(String(error?.message ?? error), true); }
  });
  function open() {
    if (document.querySelector("dialog[open]")) return;
    dialog.querySelector(".shelf-target").textContent = current().path;
    digest.hidden = true;
    dialog.showModal();
    request();
    float.hidden = document.documentElement.dataset.shelfWindow === "true";
    if (document.documentElement.dataset.platform === "darwin") bridge().QuickLaunches("list", "", {})
      .then(commands => {
        const names = commands.filter(item => item.type === "service").map(item => item.name);
        services.replaceChildren(new Option("文件服务…", ""), ...names.map(name => new Option(name, name)));
        services.hidden = !names.length;
      }).catch(() => { services.hidden = true; });
  }
  shelfButtons.forEach(button => button.addEventListener("click", open));
  dialog.addEventListener("close", closeRename);
  return { open, add: (source, paths) => request("add", source, paths), drop: paths => request("drop", {}, paths), refresh: () => request() };
}
