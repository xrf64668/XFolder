"use strict";

const archiveSuffix = /\.(tar\.(gz|bz2|lz4|xz|lzma|zst|lz|z)|zip\.001|7z\.001|zip|7z|rar|xz|lz4|lzma|zst|tar|tgz|tbz2|tbz|gz|bz2|ar|deb|rpm|cab|cpio|iso|xar|wim|lha|lzh|lz|z)$/i;

function isArchiveEntry(entry) {
  return entry?.hasInfo && !entry.directory && !entry.symlink && archiveSuffix.test(entry.name);
}

function archiveFolderName(name) {
  const base = name.replace(archiveSuffix, "");
  return !base.trim() || base === "." || base === ".." ? "解压内容" : base;
}

function archiveMemberName(item) {
  if (item.directory) return item.name + "/";
  if (item.kind === "special") return item.name + " · 特殊条目，解压时跳过";
  if (item.linkTarget) return `${item.name} → ${item.linkTarget}`;
  return item.name;
}

async function renderArchiveMembers(container, pane, snapshot, index, current, { limit = 300, fallback, openMembers, parts = [] } = {}) {
  const name = parts.at(-1) ?? snapshot.entries[index].name;
  const status = document.createElement("p");
  status.setAttribute("role", "status");
  status.textContent = "正在读取归档…";
  container.replaceChildren(status);
  try {
    const items = await window.go.main.Browser.PreviewArchive(pane, snapshot.revision, index, parts, limit);
    if (!current()) return;
    const list = document.createElement("ul");
    list.setAttribute("aria-label", `${name} 内容`);
    for (const entry of (items ?? []).slice(0, limit)) {
      const row = document.createElement("li");
      row.textContent = archiveMemberName(entry);
      if (!entry.directory && !entry.kind) {
        const size = document.createElement("small");
        size.textContent = formatSize(entry.size);
        row.append(size);
      }
      list.append(row);
    }
    if (list.children.length) {
      container.replaceChildren(list);
      if (items.length > limit || items.at(-1)?.truncated) {
        const remaining = document.createElement("small");
        remaining.textContent = items.at(-1)?.truncated
          ? `仅预览前 ${list.children.length} 项`
          : `显示前 ${limit} 项，共 ${items.length} 项`;
        container.append(remaining);
      }
    } else {
      status.textContent = "归档为空";
    }
  } catch (error) {
    if (!current()) return;
    if (fallback) {
      await fallback();
      if (!current()) return;
    } else {
      status.textContent = String(error?.message ?? error);
    }
  }
  if (parts.length) return;
  const browse = document.createElement("button");
  browse.type = "button";
  browse.textContent = "浏览及解压…";
  browse.addEventListener("click", openMembers ?? (() => openArchive(pane, snapshot, [index], true)));
  container.append(browse);
}

function attachArchiveDisclosure(item, pane, snapshot, index) {
  const { name } = snapshot.entries[index];
  const members = document.createElement("div");
  members.id = `archive-members-${pane}-${snapshot.revision}-${index}`;
  members.className = "archive-inline";
  members.hidden = true;
  const toggle = document.createElement("button");
  toggle.type = "button";
  toggle.className = "entry-disclosure archive-disclosure";
  toggle.setAttribute("aria-label", `展开 ${name}`);
  toggle.setAttribute("aria-controls", members.id);
  toggle.setAttribute("aria-expanded", "false");
  let ticket = 0;
  toggle.addEventListener("click", () => {
    const request = ++ticket;
    const expanding = members.hidden;
    members.hidden = !expanding;
    toggle.setAttribute("aria-expanded", String(expanding));
    toggle.setAttribute("aria-label", `${expanding ? "收起" : "展开"} ${name}`);
    if (expanding) renderArchiveMembers(members, pane, snapshot, index, () => members.isConnected && request === ticket);
  });
  item.classList.add("entry-with-disclosure");
  item.prepend(toggle);
  item.append(members);
}

function archivePasswordOptions(select, names, label, selected) {
  const options = (names ?? []).map(name => new Option(name, name));
  if (selected && !(names ?? []).includes(selected)) options.push(new Option(`${selected}（当前不可用）`, selected));
  select.replaceChildren(new Option(label, ""), ...options);
  select.value = selected;
}

function bindArchiveSettings(dialog, open) {
  const form = dialog.querySelector("form");
  const apply = form.querySelector("button[type=submit]");
  const close = form.querySelector(".operation-cancel");
  const status = form.querySelector("[role=status]");
  const password = form.elements.passwordName;
  const automatic = form.elements.trySavedPasswords;
  const unlockButton = form.querySelector("[data-archive-password-unlock]");
  const bridge = () => window.go.main.Browser;
  function failed(error) {
    status.textContent = String(error?.message ?? error);
    status.hidden = false;
    status.classList.add("error");
  }
  function showPasswordCatalog(catalog, selected) {
    password.parentElement.hidden = !catalog.available && !selected;
    automatic.parentElement.hidden = !catalog.available;
    unlockButton.hidden = !catalog.locked;
    archivePasswordOptions(password, catalog.names, "不加密", selected);
  }
  open.addEventListener("click", async () => {
    if (open.disabled || document.querySelector("dialog[open]")) return;
    open.disabled = true;
    status.hidden = true;
    try {
      const prefs = await bridge().ArchivePreferences();
      if (document.querySelector("dialog[open]")) return;
      for (const control of form.querySelectorAll("[name]")) {
        if (control.type === "checkbox") control.checked = Boolean(prefs[control.name]);
        else control.value = prefs[control.name] || "";
      }
      password.parentElement.hidden = !prefs.passwordName;
      automatic.parentElement.hidden = true;
      unlockButton.hidden = true;
      archivePasswordOptions(password, [], "不加密", prefs.passwordName);
      try {
        showPasswordCatalog(await bridge().ArchivePasswordCatalog(), prefs.passwordName);
      } catch (error) {
        failed(error);
      }
      if (!document.querySelector("dialog[open]")) dialog.showModal();
    } catch (error) {
      failed(error);
      if (!document.querySelector("dialog[open]")) dialog.showModal();
      apply.disabled = true;
      return;
    } finally {
      open.disabled = false;
    }
    apply.disabled = false;
  });
  unlockButton.addEventListener("click", async () => {
    apply.disabled = close.disabled = unlockButton.disabled = true;
    status.hidden = true;
    try {
      showPasswordCatalog(await bridge().UnlockArchivePasswordCatalog(), password.value);
    } catch (error) {
      failed(error);
    } finally {
      apply.disabled = close.disabled = unlockButton.disabled = false;
    }
  });
  close.addEventListener("click", () => { if (!close.disabled) dialog.close(); });
  dialog.addEventListener("cancel", event => { if (close.disabled) event.preventDefault(); });
  form.addEventListener("submit", async event => {
    event.preventDefault();
    if (apply.disabled) return;
    apply.disabled = close.disabled = true;
    const prefs = Object.fromEntries([...form.querySelectorAll("[name]")].map(control => [
      control.name, control.type === "checkbox" ? control.checked : control.type === "number" ? Number(control.value) : control.value,
    ]));
    try {
      await bridge().SaveArchivePreferences(prefs);
      dialog.close();
    } catch (error) {
      failed(error);
    } finally {
      apply.disabled = close.disabled = false;
    }
  });
}

function bindArchiveDialog(dialog, onFinished, onError) {
  const form = dialog.querySelector("form");
  const rows = dialog.querySelector(".archive-items");
  const selectAll = dialog.querySelector("[data-archive-select-all]");
  const options = dialog.querySelector(".archive-options");
  const source = dialog.querySelector(".archive-source");
  const status = dialog.querySelector("[role=status]");
  const apply = dialog.querySelector("button[type=submit]");
  const close = dialog.querySelector("[data-archive-close]");
  const external = dialog.querySelector("[data-archive-external]");
  const reload = dialog.querySelector("[data-archive-reload]");
  const password = form.elements.archivePassword;
  const passwordCatalog = form.querySelector(".archive-passwords");
  const preset = form.elements.archivePasswordPreset;
  const passwordName = form.elements.archivePasswordName;
  const savePassword = form.querySelector("[data-archive-password-save]");
  const removePassword = form.querySelector("[data-archive-password-remove]");
  const unlockPassword = form.querySelector("[data-archive-password-unlock]");
  const handleVolume = form.elements.volumeMiB;
  const directory = form.elements.outputDirectory;
  const recoverExtracted = form.elements.recoverExtractedSource;
  const bridge = () => window.go.main.Browser;
  let selection;
  let working = false;
  let generation = 0;
  let managingPasswords = false;
  let opening = false;
  const pageSize = 300;
  let members = [];
  let offset = 0;
  const selectedNames = new Set();
  const pager = document.createElement("div");
  const previous = document.createElement("button");
  const next = document.createElement("button");
  const range = document.createElement("span");
  previous.type = next.type = "button";
  previous.textContent = "上一页";
  next.textContent = "下一页";
  pager.append(previous, range, next);
  pager.hidden = true;
  rows.after(pager);
  previous.addEventListener("click", () => renderPage(offset - pageSize));
  next.addEventListener("click", () => renderPage(offset + pageSize));

  function renderPage(start) {
    offset = start;
    const end = Math.min(start + pageSize, members.length);
    pager.hidden = members.length <= pageSize;
    previous.disabled = start === 0;
    next.disabled = end === members.length;
    range.textContent = ` ${start + 1}–${end} / ${members.length} `;
    const page = document.createDocumentFragment();
    for (const item of members.slice(start, end)) {
      const label = document.createElement("label");
      const check = document.createElement("input");
      check.type = "checkbox";
      check.value = item.name;
      check.checked = selectedNames.has(item.name);
      const text = document.createElement("span");
      text.textContent = archiveMemberName(item) + (item.size ? ` · ${formatSize(item.size)}` : "");
      label.append(check, text);
      page.append(label);
    }
    rows.replaceChildren(page);
    rows.scrollTop = 0;
  }

  function clearMembers() {
    members = [];
    selectedNames.clear();
    pager.hidden = true;
    rows.replaceChildren();
  }

  function feedback(text = "", failed = false) {
    status.textContent = text;
    status.hidden = !text;
    status.classList.toggle("error", failed);
  }
  function selectionChanged() {
    const selected = selectedNames.size;
    selectAll.checked = selected > 0 && selected === members.length;
    selectAll.indeterminate = selected > 0 && !selectAll.checked;
    const partial = selected > 0 && !selectAll.checked;
    apply.textContent = partial ? `提取 ${selected} 项` : "解压全部";
    recoverExtracted.disabled = partial;
  }
  function selectArchiveMembers(checked) {
    selectedNames.clear();
    if (checked) for (const item of members) selectedNames.add(item.name);
    for (const input of rows.querySelectorAll("input")) input.checked = checked;
    selectionChanged();
  }
  selectAll.addEventListener("change", () => selectArchiveMembers(selectAll.checked));
  dialog.addEventListener("keydown", event => {
    if (selectAll.disabled || event.defaultPrevented || event.altKey || event.shiftKey ||
        !(event.metaKey || event.ctrlKey) || event.code !== "KeyA" ||
        event.target.matches("input:not([type=checkbox]), textarea, select, [contenteditable]")) return;
    event.preventDefault();
    selectArchiveMembers(true);
  });
  async function dismiss() {
    if (managingPasswords) return;
    if (!working) dialog.close();
    else {
      close.disabled = true;
      await bridge().CancelOperation().catch(() => {});
      feedback("正在取消…");
    }
  }
  close.addEventListener("click", dismiss);
  dialog.addEventListener("cancel", event => {
    if (managingPasswords) event.preventDefault();
    if (working) { event.preventDefault(); dismiss(); }
  });
  dialog.addEventListener("close", () => {
    if (dialog.open) return;
    generation++;
    clearMembers();
    password.value = "";
    passwordName.value = "";
    preset.value = "";
  });
  function passwordControls() {
    close.disabled = managingPasswords;
    selectAll.disabled = working || managingPasswords || !selection?.browsing || !rows.childElementCount;
    preset.disabled = managingPasswords || working;
    password.disabled = Boolean(preset.value) || managingPasswords || working;
    savePassword.disabled = password.disabled || !password.value || !passwordName.value.trim();
    removePassword.disabled = preset.disabled || !preset.value;
    unlockPassword.disabled = preset.disabled;
  }
  async function loadPasswords(ticket, selected = "", unlock = false) {
    const catalog = unlock ? await bridge().UnlockArchivePasswordCatalog() : await bridge().ArchivePasswordCatalog();
    if (!dialog.open || ticket !== generation) return false;
    passwordCatalog.hidden = !catalog.available && !selected;
    unlockPassword.hidden = !catalog.locked;
    archivePasswordOptions(preset, catalog.names, "手动输入", selected);
    passwordControls();
    return (catalog.names ?? []).includes(selected);
  }
  async function managePassword(task) {
    if (working || managingPasswords) return;
    const ticket = generation;
    managingPasswords = true;
    passwordControls();
    try { await task(ticket); }
    catch (error) {
      if (dialog.open && ticket === generation) feedback(String(error?.message ?? error), true);
    }
    finally { managingPasswords = false; passwordControls(); }
  }
  preset.addEventListener("change", () => {
    if (preset.value) password.value = "";
    passwordControls();
  });
  password.addEventListener("input", passwordControls);
  passwordName.addEventListener("input", passwordControls);
  unlockPassword.addEventListener("click", () => managePassword(ticket => loadPasswords(ticket, preset.value, true)));
  savePassword.addEventListener("click", () => managePassword(async ticket => {
    const name = passwordName.value.trim();
    await bridge().SaveArchivePassword(name, password.value);
    if (!dialog.open || ticket !== generation) return;
    password.value = "";
    passwordName.value = "";
    const found = await loadPasswords(ticket, name);
    if (dialog.open && ticket === generation) {
      feedback(found ? "密码已保存" : "密码已保存，暂时无法从列表中读取", !found);
    }
  }));
  removePassword.addEventListener("click", () => managePassword(async ticket => {
    const name = preset.value;
    if (!await bridge().ConfirmAction(`删除已保存的归档密码「${name}」？`)) return;
    await bridge().RemoveArchivePassword(name);
    if (!dialog.open || ticket !== generation) return;
    await loadPasswords(ticket);
    if (dialog.open && ticket === generation) feedback("已删除已保存密码");
  }));
  rows.addEventListener("change", event => {
    if (event.target.checked) selectedNames.add(event.target.value);
    else selectedNames.delete(event.target.value);
    selectionChanged();
  });
  external.addEventListener("click", () => {
    const { pane, revision, indices } = selection;
    bridge().OpenSelected(pane, revision, indices[0]).catch(error => feedback(String(error), true));
  });
  form.addEventListener("submit", async event => {
    event.preventDefault();
    if (working || managingPasswords || apply.disabled) return;
    const { pane, revision, indices, browsing } = selection;
    const name = form.elements.destination.value;
    working = true;
    passwordControls();
    apply.disabled = external.disabled = true;
    close.textContent = "取消";
    feedback("正在处理…");
    try {
      const result = browsing
        ? await bridge().ExtractArchive(pane, revision, indices[0], name, selectAll.checked ? [] : [...selectedNames], password.value, preset.value, !recoverExtracted.disabled && recoverExtracted.checked)
        : await bridge().CreateArchive(pane, revision, indices, name, {
          ...Object.fromEntries(["ignoreHidden", "ignoreTemporary", "omitRoot", "recoverCreatedSources"].map(key => [key, form.elements[key].checked])),
          password: password.value, volumeMiB: Number(form.elements.volumeMiB.value), directory: directory.value.trim(),
        }, preset.value);
      if (browsing && !result.destination) { feedback("已取消解压"); return; }
      dialog.close();
      await onFinished(pane, result);
    } catch (error) {
      feedback(String(error?.message ?? error), true);
    } finally {
      working = false;
      passwordControls();
      close.disabled = apply.disabled = external.disabled = false;
      close.textContent = "关闭";
    }
  });
  reload.addEventListener("click", () => readMembers());
  return async (pane, snapshot, indices, browsing) => {
    if (working || opening || document.querySelector("dialog[open]")) return;
    const entry = snapshot.entries[indices[0]];
    if (!entry) return;
    const single = indices.length === 1;
    let prefs = {};
    let name = archiveFolderName(entry.name);
    opening = true;
    try {
      prefs = await bridge().ArchivePreferences();
      if (document.querySelector("dialog[open]")) return;
      if (!browsing) {
        const extension = entry.name.lastIndexOf(".");
        const base = prefs.stripExtension && !entry.directory && extension > 0 ? entry.name.slice(0, extension) : entry.name;
        name = `${single ? base : "归档"}.${prefs.format}`;
        if (prefs.createDirectly) {
          const result = await bridge().CreateArchive(pane, snapshot.revision, indices, name, {
            ...prefs, omitRoot: Boolean(prefs.omitRoot && single && entry.directory),
          }, prefs.passwordName);
          await onFinished(pane, result);
          return;
        }
      }
    } catch (error) {
      if (!browsing) {
        onError(pane, error);
        return;
      }
      if (document.querySelector("dialog[open]")) return;
    } finally {
      opening = false;
    }
    selection = { pane, revision: snapshot.revision, indices, browsing };
    const ticket = ++generation;
    rows.hidden = !browsing;
    selectAll.parentElement.hidden = !browsing;
    selectAll.checked = selectAll.indeterminate = false;
    options.hidden = browsing;
    reload.hidden = !browsing;
    handleVolume.disabled = browsing;
    handleVolume.parentElement.hidden = browsing;
    handleVolume.value = prefs.volumeMiB || "";
    directory.parentElement.hidden = browsing;
    directory.disabled = browsing;
    directory.value = prefs.directory ?? "";
    recoverExtracted.parentElement.hidden = !browsing;
    recoverExtracted.disabled = !browsing;
    recoverExtracted.checked = Boolean(prefs.recoverExtractedSource);
    external.hidden = !browsing;
    password.value = "";
    passwordName.value = "";
    const defaultPassword = browsing ? "" : prefs.passwordName ?? "";
    unlockPassword.hidden = true;
    archivePasswordOptions(preset, [], "手动输入", defaultPassword);
    passwordCatalog.hidden = !defaultPassword;
    clearMembers();
    source.textContent = indices.length === 1 ? entry.name : `${indices.length} 个项目`;
    dialog.querySelector("h2").textContent = browsing ? "浏览与解压" : "创建 ZIP 或 7Z";
    form.elements.destination.value = name;
    form.elements.omitRoot.disabled = indices.length !== 1 || !entry.directory;
    form.elements.omitRoot.checked = Boolean(prefs.omitRoot) && !form.elements.omitRoot.disabled;
    form.elements.ignoreHidden.checked = Boolean(prefs.ignoreHidden);
    form.elements.ignoreTemporary.checked = Boolean(prefs.ignoreTemporary);
    form.elements.recoverCreatedSources.checked = Boolean(prefs.recoverCreatedSources);
    apply.textContent = browsing ? "解压全部" : "创建";
    apply.disabled = browsing;
    feedback(browsing ? "正在读取目录…" : "");
    dialog.showModal();
    passwordControls();
    loadPasswords(ticket, defaultPassword).catch(error => { if (dialog.open && ticket === generation) feedback(String(error?.message ?? error), true); });
    if (browsing) await readMembers(ticket);
  };

  async function readMembers(ticket = generation) {
    if (working || managingPasswords || !selection?.browsing) return;
    const { pane, revision, indices } = selection;
    working = true;
    passwordControls();
    close.textContent = "取消";
    clearMembers();
    selectionChanged();
    apply.disabled = reload.disabled = true;
    feedback("正在读取目录…");
    try {
      const items = await bridge().ListArchive(pane, revision, indices[0], password.value, preset.value);
      if (ticket !== generation) return;
      members = items;
      renderPage(0);
      feedback(items.length ? "" : "归档为空");
      selectionChanged();
      apply.disabled = false;
    } catch (error) {
      if (ticket === generation) feedback(String(error?.message ?? error), true);
    } finally {
      working = false;
      passwordControls();
      close.textContent = "关闭";
      close.disabled = reload.disabled = false;
    }
  }
}
