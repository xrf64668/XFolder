"use strict";

function serverProfileLabel(profile) {
  const icon = { network: "◎", folder: "▣", storage: "▤" }[profile.icon];
  return icon ? `${icon} ${profile.name}` : profile.name;
}

function bindServers(dialog, { active, refresh, navigateLocal, profilesChanged, localPaneDrop, draggedLocalEntry, editorApplication }) {
  const form = dialog.querySelector("form");
  const profiles = form.elements.profile;
  const fingerprint = form.elements.fingerprint;
  const editor = dialog.querySelector(".server-profile");
  const directory = dialog.querySelector(".server-directory");
  const items = dialog.querySelector(".server-items");
  const status = dialog.querySelector("[role=status]");
  const close = dialog.querySelector("[data-server-close]");
  const dismissButton = dialog.querySelector(".server-dismiss");
  const secretLabel = dialog.querySelector("[data-server-secret-label]");
  const userCase = dialog.querySelector("[data-server-user-case]");
  const remove = dialog.querySelector("[data-server-remove]");
  const save = dialog.querySelector("[data-server-save]");
  const reconnect = dialog.querySelector("[data-server-reconnect]");
  const upload = dialog.querySelector("[data-server-upload]");
  const download = dialog.querySelector("[data-server-download]");
  const preview = dialog.querySelector("[data-server-preview]");
  const previewClear = dialog.querySelector("[data-server-preview-clear]");
  const previewText = dialog.querySelector(".server-preview");
  const edit = dialog.querySelector("[data-server-edit]");
  const editSection = dialog.querySelector(".server-edit");
  const editText = form.elements.serverText;
  const copySection = dialog.querySelector(".server-copy");
  const copyProfile = form.elements.copyProfile;
  const copyDirectory = form.elements.copyDirectory;
  const copySecret = form.elements.copySecret;
  const copy = dialog.querySelector("[data-server-copy]");
  const share = dialog.querySelector(".server-share");
  const shareLink = form.elements.publicLink;
  const copyLink = dialog.querySelector("[data-server-copy-link]");
  const path = form.elements.remotePath;
  const api = () => window.go.main.Browser;
  const localDrop = dialog.querySelector("[data-server-local-drop]");
  const localItems = localDrop.querySelector(".local-items");
  const localPath = form.elements.localPath;
  const settings = dialog.querySelector("[data-server-settings]");
  const chooser = dialog.querySelector(".server-chooser");
  const connections = chooser.querySelector('[aria-labelledby="servers-connected"]');
  const disconnected = chooser.querySelector('[aria-labelledby="servers-disconnected"]');
  const switchServer = dialog.querySelector("[data-server-switch]");
  const newServer = dialog.querySelector("[data-server-new]");
  const shell = bindServerShell(dialog, report);
  let local;
  const remoteDrop = dialog.querySelector("[data-server-remote-drop]");
  const moveGroup = dialog.querySelector("[data-remote-move-group]");
  const moveButton = dialog.querySelector("[data-server-move]");
  const externalOpen = dialog.querySelector("[data-server-external-open]");
  const externalActions = dialog.querySelector("[data-server-external-actions]");
  const localType = "application/x-xfolder-local-transfer";
  const paneType = "application/x-xfolder-entry";
  const remoteType = "application/x-xfolder-remote-transfer";
  let localPayload;
  let remotePayload;
  let saved = [];
  let browser;
  let selection;
  let running = false;
  let connectedName = "";
  let connectionId = "";
  let hasConnections = false;
  let liveEdit;
  let connectionChange = 0;
  let startupError = "";
  let draft;
  let remoteSelection = [];
  const transfers = bindServerTransfers(dialog.querySelector(".transfer-panel"), api, transfersCompleted, reconnectTransfer);
  const serverFooter = dialog.querySelector(".server-footer");
  const workspaceStatus = document.querySelector(".workspace-status");

  const dock = dialog.querySelector("[data-server-dock]");
  dock.addEventListener("click", () => {
    if (running) return;
    const docked = dialog.dataset.docked === "true";
    dialog.close();
    dialog.style.removeProperty("width");
    dialog.style.removeProperty("height");
    dialog.dataset.docked = document.documentElement.dataset.remoteDocked = String(!docked);
    if (docked) dialog.showModal();
    else dialog.show();
    dock.textContent = docked ? "停靠" : "取消停靠";
    dock.title = docked ? "停靠在本地窗格旁" : "恢复为对话框";
    dock.focus();
  });

  // Limit the overlay to the server panel so a docked connection leaves local panes usable.
  const progress = dialog.querySelector(".server-progress");
  const progressTitle = progress.querySelector("h2");
  const progressName = progress.querySelector("p");
  const cancelConnection = progress.querySelector("button");
  const cancelled = Symbol("connection cancelled");
  let cancelRequest;

  function cancelPendingConnection() {
    if (progress.hidden || cancelRequest) return;
    progressTitle.textContent = "正在取消…";
    cancelConnection.setAttribute("aria-disabled", "true");
    cancelRequest = api().CancelOperation().catch(() => false);
  }
  cancelConnection.addEventListener("click", cancelPendingConnection);
  progress.addEventListener("keydown", event => {
    if (event.key !== "Escape") return;
    event.preventDefault();
    cancelPendingConnection();
  });

  async function withConnectionProgress(title, name, task) {
    const previous = document.activeElement;
    progressTitle.textContent = title;
    progressName.textContent = progressName.title = name;
    form.inert = true;
    progress.hidden = false;
    cancelConnection.focus({ preventScroll: true });
    try {
      return await task();
    } catch (error) {
      if (cancelRequest && await cancelRequest) throw cancelled;
      throw error;
    } finally {
      cancelRequest = undefined;
      cancelConnection.removeAttribute("aria-disabled");
      progress.hidden = true;
      form.inert = false;
      if (form.contains(previous)) previous.focus({ preventScroll: true });
    }
  }

  function report(message, error = false) {
    status.textContent = message;
    status.hidden = !message;
    status.classList.toggle("error", error);
  }
  function showPage(page) {
    const files = page === "files";
    const choosing = page === "connections";
    const editing = page === "edit";
    dialog.dataset.serverPage = page;
    if (!editing) liveEdit = null;
    close.textContent = editing ? "取消" : "关闭";
    dialog.dataset.files = String(files);
    if (!files) {
      dialog.style.removeProperty("width");
      dialog.style.removeProperty("height");
    }
    chooser.hidden = newServer.hidden = !choosing;
    switchServer.hidden = editing || choosing || (!hasConnections && !saved.length);
    switchServer.textContent = files ? "切换服务器" : "服务器列表";
    directory.hidden = !files;
    settings.hidden = editing || choosing || !browser;
    settings.textContent = files ? "连接配置" : "返回文件";
    dialog.querySelector("#servers-title").textContent = editing ? "编辑服务器" : files ? connectedName : "服务器连接";
    editor.open = editing || page === "settings";
    editor.hidden = choosing;
    dialog.querySelector(".server-system-share").hidden = choosing || editing;
    profiles.parentElement.hidden = editing;
    remove.hidden = Boolean(liveEdit);
    save.textContent = editing ? "保存" : "保存配置";
    save.classList.toggle("server-primary", editing && !liveEdit);
    reconnect.hidden = !liveEdit;
    dialog.querySelector(".server-shell-notice").hidden = !liveEdit || !shell.hasSession(liveEdit.id);
    if (files) renderLocal();
    else dialog.querySelector(".server-body").scrollTop = 0;
  }
  settings.addEventListener("click", () => {
    if (!running && browser && canLeaveDraft()) showPage(directory.hidden ? "files" : "settings");
  });
  function activate(result, show = true) {
    connectionId = result.id;
    transfers.sync();
    hasConnections = true;
    externalActions.hidden = !result.hasDraft;
    if (show) form.elements.secret.value = "";
    copySecret.value = copyDirectory.value = form.elements.moveDirectory.value = "";
    form.elements.moveFiles.checked = false;
    copyProfile.value = "";
    copySection.open = false;
    localPayload = remotePayload = null;
    shell.activate(result.id, result.directory.shellId, result.name);
    setActive(result.directory, result.name, show);
  }
  async function disconnect(id) {
    if (!canLeaveDraft() || transferring(id)) return;
    connectionChange++;
    const draftPath = await api().DisconnectServer(id);
    shell.disconnect(id);
    if (id === connectionId) {
      connectionId = "";
      setActive(null, "", false);
    }
    await showConnections();
    if (draftPath) report("本地草稿保留在 " + draftPath);
  }
  async function connectSaved(profile) {
    if (!canLeaveDraft()) return;
    fillName(profile.name);
    connectionChange++;
    startupError = "";
    const needsPassword = (profile.protocol || "sftp") === "sftp" &&
      profile.auth === "password" && !profile.credential;
    if (needsPassword) {
      showPage("settings");
      form.elements.secret.focus();
      report("请输入 " + profile.name + " 的登录密码。");
      return;
    }
    try {
      activate(await withConnectionProgress("正在连接…", profile.name, () => api().ConnectSavedServer(profile)));
      report("已连接");
    } catch (error) {
      if (error === cancelled) throw error;
      showPage("settings");
      if (!form.querySelector(".server-password").hidden) form.elements.secret.focus();
      throw error;
    }
  }
  async function editServer(server) {
    if (!canLeaveDraft()) return;
    const edit = server.id ? await api().ServerProfileForEdit(server.id) : null;
    fillName(edit ? edit.previous : server.name);
    if (edit) setFields(edit.profile);
    liveEdit = edit;
    showPage("edit");
    updateLoginHints();
    form.elements.name.focus();
  }
  function connectionRow(server) {
    const row = document.createElement("li");
    const open = document.createElement("button");
    open.type = "button";
    open.className = "library-item";
    if (server.active) open.setAttribute("aria-current", "true");
    const icon = document.createElement("i");
    icon.className = "server-symbol";
    addDesktopIcon(icon, "server");
    const heading = document.createElement("span");
    heading.className = "server-row-name";
    const label = document.createElement("span");
    heading.append(label);
    const endpoint = document.createElement("small");
    const host = server.host.includes(":") && !server.host.startsWith("[") ? "[" + server.host + "]" : server.host;
    const account = server.protocol === "rclone" ? server.host :
      (server.user ? server.user + "@" : "") + host + (server.port ? ":" + server.port : "");
    const protocol = {webdav: "WebDAV", rclone: "rclone"}[server.protocol] || "SFTP";
    label.textContent = server.name;
    endpoint.textContent = protocol + " · " + account;
    const folder = server.path || server.start;
    open.title = [server.name, endpoint.textContent, folder].filter(Boolean).join("\n");
    open.append(icon, heading, endpoint);
    if (folder) {
      const pathLabel = document.createElement("small");
      pathLabel.className = "server-row-path";
      addDesktopIcon(pathLabel, "folder");
      pathLabel.append(folder);
      open.append(pathLabel);
    }
    if (server.active) {
      const current = document.createElement("strong");
      current.textContent = "当前";
      heading.append(current);
    }
    const editProfile = document.createElement("button");
    editProfile.type = "button";
    editProfile.className = "server-edit-profile";
    editProfile.textContent = "编辑";
    editProfile.setAttribute("aria-label", "编辑 " + server.name + " " + account);
    editProfile.onclick = () => call(() => editServer(server));

    const action = document.createElement("button");
    action.type = "button";
    action.className = server.id ? "server-end" : "server-connect";
    action.textContent = server.id ? "断开" : "连接";
    action.setAttribute("aria-label", action.textContent + " " + server.name + " " + account);
    row.append(open, editProfile, action);
    if (!server.id) {
      open.onclick = action.onclick = () => call(() => connectSaved(server));
      return row;
    }
    open.onclick = () => call(() => selectServer(server));
    action.onclick = () => call(() => disconnect(server.id));
    return row;
  }
  async function selectServer(server) {
    if (!canLeaveDraft()) return;
    connectionChange++;
    report("正在打开 " + server.name + "…");
    const result = await api().SelectServer(server.id);
    fillName(result.name);
    activate(result);
    report("");
  }
  async function showConnections() {
    const before = connectionChange;
    const panel = await api().ServerPanel();
    if (connectionChange !== before) return;
    saved = panel.saved.map(item => item.profile);
    fillName(profiles.value || connectedName);
    hasConnections = panel.connected.length > 0;
    const current = panel.connected.find(item => item.id === connectionId);
    if (current && current.name !== connectedName) {
      connectedName = current.name;
      dialog.querySelector("[data-shell-name]").textContent = connectedName;
    }
    copySecret.value = "";
    connections.replaceChildren(...panel.connected.map(connectionRow));
    disconnected.replaceChildren(...panel.saved.filter(item => !item.connected).map(item => connectionRow(item.profile)));
    connections.parentElement.hidden = !hasConnections;
    disconnected.parentElement.hidden = !disconnected.childElementCount;
    showPage(hasConnections || saved.length ? "connections" : "settings");
    return panel;
  }
  switchServer.onclick = () => {
    if (canLeaveDraft()) call(showConnections);
  };
  newServer.onclick = () => {
    if (running) return;
    report("");
    fillName("");
    showPage("settings");
    profiles.focus();
  };

  function fileRow(entry) {
    const row = document.createElement("li");
    const button = document.createElement("button");
    const details = document.createElement("small");
    button.type = "button";
    button.className = "library-item";
    button.title = entry.name;
    const label = document.createElement("span");
    label.textContent = entry.name;
    if (entry.directory) addDesktopIcon(button, "folder");
    else {
      const icon = document.createElement("i");
      icon.className = "server-file-icon";
      button.append(icon);
    }
    details.textContent = entry.directory ? "" : formatSize(entry.size);
    button.append(label, details);
    row.append(button);
    return {row, button};
  }

  function setActive(view, name = connectedName, updateEditor = true) {
    browser = view;
    connectedName = view ? name : "";
    path.value = view?.path ?? "";
    remoteSelection = [];
    selection = null;
    download.textContent = "← 下载";
    clearPreview();
    clearDraft();
    clearShare();
    updateCopyControls();
    moveGroup.hidden = !view?.movable;
    moveButton.disabled = true;
    externalOpen.disabled = true;
    upload.textContent = view?.uniqueUpload ? "上传副本 →" : "上传 →";
    upload.title = view && !view.writable ? "此服务器不支持安全上传" : "上传本地所选文件或文件夹";
    download.disabled = preview.disabled = true;
    edit.hidden = !view?.textEdit;
    edit.disabled = true;
    renderRemote(view);
    items.scrollTop = 0;
    if (updateEditor) showPage(view ? "files" : "settings");
    else {
      if (dialog.dataset.serverPage === "edit") return;
      settings.hidden = !view || !chooser.hidden;
      switchServer.hidden = (!hasConnections && !saved.length) || !chooser.hidden;
      if (view && !directory.hidden) renderLocal();
    }
  }

  // Keep ordinary click-to-select and directory navigation. Checkboxes are
  // additive, as are Cmd/Ctrl clicks. Range selection skips unsupported items.
  function multiSelect(list, entries, selected, allowed, changed) {
    let anchor;
    const controls = new Map();
    const chosen = new Set(selected);
    function sync() {
      for (const [i, {box, button}] of controls) {
        box.checked = chosen.has(i);
        button.setAttribute("aria-pressed", String(box.checked));
      }
      changed([...controls.keys()].filter(i => chosen.has(i)));
    }
    list.onkeydown = event => {
      if (!(event.metaKey || event.ctrlKey) || event.key.toLowerCase() !== "a") return;
      event.preventDefault();
      event.stopPropagation();
      if (running || !canLeaveDraft()) return;
      for (const i of controls.keys()) chosen.add(i);
      sync();
    };
    return (i, row, button) => {
      if (!allowed(entries[i])) return;
      const box = document.createElement("input");
      box.type = "checkbox";
      box.setAttribute("aria-label", "选择 " + entries[i].name);
      row.prepend(box);
      controls.set(i, {box, button});
      box.checked = chosen.has(i);
      button.setAttribute("aria-pressed", String(box.checked));
      function select(event) {
        if (running || !canLeaveDraft()) return event.preventDefault();
        const additive = event.currentTarget === box || event.metaKey || event.ctrlKey;
        if (!additive) chosen.clear();
        if (event.shiftKey && anchor != null) {
          for (let k = Math.min(anchor, i); k <= Math.max(anchor, i); k++) {
            if (controls.has(k)) chosen.add(k);
          }
        } else {
          if (chosen.has(i)) chosen.delete(i);
          else chosen.add(i);
          anchor = i;
        }
        sync();
      }
      button.onclick = box.onclick = select;
    };
  }

  function selectRemote(entries) {
    remoteSelection = entries;
    selection = entries.length === 1 && entries[0].regular ? entries[0] : null;
    clearPreview();
    clearShare();
    download.disabled = !entries.length || !local;
    download.textContent = "← 下载" + (entries.length > 1 ? " (" + entries.length + ")" : "");
    preview.disabled = edit.disabled = moveButton.disabled = externalOpen.disabled = !selection;
    updateCopyControls();
  }

  function renderRemote(view) {
    const top = items.scrollTop;
    dialog.querySelector("[data-remote-count]").textContent = (view?.items?.length ?? 0) + " 项";
    const entries = [...(view?.items ?? [])].sort((a, b) => Number(b.directory) - Number(a.directory) || a.name.localeCompare(b.name));
    const indices = remoteSelection.map(entry => entries.indexOf(entry));
    const bind = multiSelect(items, entries, indices, entry => entry.regular || entry.directory, rows => selectRemote(rows.map(i => entries[i])));
    items.replaceChildren(...entries.map((entry, i) => {
      const {row, button} = fileRow(entry);
      button.disabled = !entry.regular && !entry.directory;
      button.draggable = !button.disabled;
      bind(i, row, button);
      button.addEventListener("dragstart", event => {
        if (!button.draggable || running || !canLeaveDraft()) return event.preventDefault();
        const files = remoteSelection.includes(entry) ? remoteSelection : [entry];
        remotePayload = { view, files, entry: files.length === 1 && entry.regular ? entry : null };
        event.dataTransfer.effectAllowed = "copyMove";
        event.dataTransfer.setData(remoteType, entry.name);
      });
      button.addEventListener("dragend", () => { remotePayload = null; });
      if (entry.directory) {
        const folder = view.path.replace(/\/$/, "") + "/" + entry.name;
        bindDrop(button, remoteType,
          () => form.elements.moveFiles.checked && view.movable && remotePayload?.view === view && remotePayload.entry,
          () => moveOnServer(view, remotePayload.entry, folder));
        const select = button.onclick;
        button.onclick = event => {
          if (event.metaKey || event.ctrlKey || event.shiftKey) return select(event);
          if (!running && canLeaveDraft()) call(async () => setActive(await api().ListServer(folder)));
        };
      }
      return row;
    }));
    items.scrollTop = top;
  }

  function updateUpload() {
    const count = local?.rows.length || 0;
    upload.disabled = !browser?.writable || !count;
    upload.textContent = (browser?.uniqueUpload ? "上传副本" : "上传") + (count > 1 ? " (" + count + ")" : "") + " →";
  }

  function renderLocal(reset = false) {
    const target = active();
    const snapshot = target.snapshot;
    if (!snapshot) {
      local = null;
      localItems.replaceChildren();
      localPath.value = "";
      upload.disabled = download.disabled = true;
      return;
    }
    if (reset || local?.index !== target.index || local.snapshot !== snapshot) {
      const same = !reset && local?.index === target.index && local.snapshot.path === snapshot.path;
      const names = same && new Set(local.rows.map(i => local.snapshot.entries[i].name));
      const prior = new Set(target.rows);
      const allowed = entry => entry.hasInfo && !entry.symlink;
      const rows = [];
      snapshot.entries.forEach((entry, i) => {
        if (allowed(entry) && (same ? names.has(entry.name) : prior.has(i))) rows.push(i);
      });
      local = { index: target.index, snapshot, rows };
      localPath.value = snapshot.path;
      form.querySelector("[data-local-parent]").disabled = !snapshot.canParent;
      form.querySelector("[data-local-count]").textContent = snapshot.entries.length + " 项";
      const bind = multiSelect(localItems, snapshot.entries, rows, allowed, selected => {
        local.rows = selected;
        updateUpload();
      });
      const top = same ? localItems.scrollTop : 0;
      localItems.replaceChildren(...snapshot.entries.map((entry, i) => {
        const {row, button} = fileRow(entry);
        button.disabled = !entry.directory && !allowed(entry);
        button.draggable = allowed(entry);
        bind(i, row, button);
        if (entry.directory) {
          const select = button.onclick;
          button.onclick = event => {
            if (select && (event.metaKey || event.ctrlKey || event.shiftKey)) return select(event);
            goLocal("enter", entry.name);
          };
        }
        button.addEventListener("dragstart", event => {
          if (running || !button.draggable || !canLeaveDraft()) return event.preventDefault();
          localPayload = {index: target.index, snapshot, rows: local.rows.includes(i) ? local.rows : [i]};
          event.dataTransfer.effectAllowed = "copyMove";
          event.dataTransfer.setData(localType, entry.name);
        });
        button.addEventListener("dragend", () => { localPayload = null; });
        return row;
      }));
      localItems.scrollTop = top;
    }
    download.disabled = !remoteSelection.length;
    updateUpload();
  }

  function goLocal(action, value) {
    if (!local) return;
    call(async () => {
      if (!await navigateLocal(local.index, action, value)) throw new Error("无法打开本地目录，请检查路径和访问权限。");
      renderLocal(true);
    });
  }
  form.querySelector("[data-local-go]").onclick = () => goLocal("go", localPath.value);
  form.querySelector("[data-local-parent]").onclick = () => goLocal("parent");
  form.querySelector("[data-local-refresh]").onclick = () => goLocal("refresh");
  localPath.addEventListener("keydown", event => {
    if (event.key !== "Enter") return;
    event.preventDefault();
    goLocal("go", localPath.value);
  });
  dialog.addEventListener("pointerenter", () => {
    if (dialog.dataset.docked === "true" && !directory.hidden && !running) renderLocal();
  });
  form.querySelector("[data-server-refresh]").onclick = () => call(async () => {
    if (browser && canLeaveDraft()) setActive(await api().ListServer(browser.path));
  });

  function bindDrop(element, kind, enabled, transfer) {
    const accepts = types => types.includes(kind) ||
      (kind === paneType && draggedLocalEntry()?.native && (types.includes("Files") || types.includes("text/uri-list")));
    element.addEventListener("dragover", event => {
      if (running || !accepts(event.dataTransfer.types) || !enabled()) return;
      event.preventDefault();
      event.stopPropagation();
      event.dataTransfer.dropEffect = form.elements.moveFiles.checked ? "move" : "copy";
    });
    element.addEventListener("drop", event => {
      if (running || !accepts(event.dataTransfer.types) || !enabled()) return;
      event.preventDefault();
      event.stopPropagation();
      if (canLeaveDraft()) call(transfer);
    });
  }
  bindDrop(remoteDrop, localType, () => localPayload && browser?.writable, () => uploadSelection(localPayload));
  bindDrop(remoteDrop, paneType, () => {
    const source = draggedLocalEntry();
    return dialog.dataset.docked === "true" && browser?.writable && source?.rows.length > 0;
  }, () => {
    const source = draggedLocalEntry();
    return uploadSelection({ index: source.pane, snapshot: { revision: source.revision }, rows: source.rows });
  });
  bindDrop(localDrop, remoteType, () => browser && remotePayload?.view === browser,
    () => downloadSelection(remotePayload.files));
  bindDrop(copySection, remoteType, () => browser && copyProfile.value && remotePayload?.view === browser && remotePayload.entry,
    () => transferToServer(remotePayload.entry));
  function dockedPaneTarget(event) {
    if (!dialog.open || dialog.dataset.docked !== "true" || running || !remotePayload ||
      remotePayload.view !== browser || !event.dataTransfer.types.includes(remoteType) ||
      document.querySelector("dialog[open]:not(#servers[data-docked='true'])")) return null;
    return localPaneDrop(event.target);
  }
  document.addEventListener("dragover", event => {
    if (!dockedPaneTarget(event)) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = form.elements.moveFiles.checked ? "move" : "copy";
  });
  document.addEventListener("drop", event => {
    const target = dockedPaneTarget(event);
    if (!target || !canLeaveDraft()) return;
    event.preventDefault();
    const files = remotePayload.files;
    call(() => downloadSelection(files, target));
  });
  async function moveOnServer(view, entry, folder) {
    const location = await api().MoveServerFile(view.path, entry.name, folder);
    setActive(await api().ListServer(view.path));
    report(`已移动至 ${location}`);
  }
  moveButton.addEventListener("click", () => call(async () => {
    if (browser?.movable && selection && canLeaveDraft()) await moveOnServer(browser, selection, form.elements.moveDirectory.value.trim());
  }));
  moveGroup.addEventListener("keydown", event => {
    if (event.key === "Enter" && event.target.matches("input")) {
      event.preventDefault();
      moveButton.click();
    }
  });
  externalOpen.addEventListener("click", () => call(async () => {
    if (!browser || !selection || !canLeaveDraft()) return;
    const draftPath = await api().OpenExternalServerEditor(browser.path, selection.name, editorApplication());
    externalActions.hidden = false;
    report("草稿已打开：" + draftPath);
  }));
  dialog.querySelector("[data-server-external-publish]").addEventListener("click", () => call(async () => {
    const location = await api().PublishExternalServerEdit();
    externalActions.hidden = true;
    if (browser) setActive(await api().ListServer(browser.path));
    report("已提交草稿至 " + location);
  }));
  dialog.querySelector("[data-server-external-keep]").addEventListener("click", () => call(async () => {
    const draftPath = await api().KeepExternalServerDraft();
    externalActions.hidden = true;
    if (draftPath) report("本地草稿保留在 " + draftPath);
  }));
  function clearPreview() {
    previewText.textContent = "";
    previewText.hidden = previewClear.hidden = true;
  }
  function clearDraft() {
    if (draft) api().DiscardServerTextEditor(draft.token).catch(() => {});
    draft = null;
    editText.value = "";
    editSection.hidden = true;
  }
  function canLeaveDraft() {
    if (!draft || editText.value === draft.original) return true;
    report("请保存或放弃当前远程文本草稿。", true);
    return false;
  }
  function clearShare() {
    share.open = false;
    share.hidden = !browser?.shareable || !selection;
    shareLink.value = "";
    shareLink.parentElement.hidden = copyLink.hidden = true;
  }
  function fillName(name) {
    profiles.replaceChildren(new Option("新连接", ""), ...saved.map(profile => new Option(serverProfileLabel(profile), profile.name)));
    profiles.value = name;
    setFields(saved.find(profile => profile.name === name));
    const prior = copyProfile.value;
    copyProfile.replaceChildren(new Option("选择目标服务器", ""), ...saved.map(profile => new Option(`${profile.name} · ${profile.host}`, profile.name)));
    copyProfile.value = prior;
    if (!copyProfile.value) copyProfile.selectedIndex = 0;
    updateCopyControls();
  }
  function updateCopyControls() {
    copySection.hidden = !selection || copyProfile.options.length < 2;
    copy.disabled = !selection || !copyProfile.value || !copyDirectory.value.trim().startsWith("/");
  }
  copyProfile.addEventListener("change", () => {
    copySecret.value = "";
    copyDirectory.value = saved.find(profile => profile.name === copyProfile.value)?.start ?? "";
    updateCopyControls();
  });
  copyDirectory.addEventListener("input", updateCopyControls);
  copySection.addEventListener("keydown", event => {
    if (event.key === "Enter" && event.target.matches("input")) {
      event.preventDefault();
      copy.click();
    }
  });
  const profileFields = ["protocol", "name", "host", "port", "user", "fingerprint", "auth", "keyFile", "publicKey", "start", "program", "icon"];
  let retryPassword = false;
  function updateLoginHints() {
    const user = form.elements.user.value.trim();
    userCase.hidden = form.elements.protocol.value !== "sftp" || user === "root" || !/^root$/i.test(user);
    const current = liveEdit?.profile ?? saved.find(item => item.name === profiles.value);
    const canReuse = current?.credential && current.auth === "password" && form.elements.remember.checked &&
      (dialog.dataset.serverPage === "edit" || current.name === form.elements.name.value.trim()) &&
      current.user === user && current.host === form.elements.host.value.trim() &&
      current.port === Number(form.elements.port.value) && current.fingerprint === fingerprint.value.trim() &&
      (current.protocol || "sftp") === form.elements.protocol.value && current.auth === form.elements.auth.value;
    form.elements.secret.placeholder = canReuse ? "留空使用已保存的凭据" : "";
  }
  form.elements.user.addEventListener("input", updateLoginHints);
  form.elements.name.addEventListener("input", updateLoginHints);
  userCase.querySelector("button").addEventListener("click", () => {
    form.elements.user.value = "root";
    updateLoginHints();
    report("");
    (form.elements.auth.value === "agent" ? form.elements.user : form.elements.secret).focus();
  });
  function endpointChanged() {
    if (retryPassword) form.elements.secret.value = "";
    retryPassword = false;
    updateLoginHints();
  }
  for (const field of ["host", "port", "fingerprint"]) {
    form.elements[field].addEventListener("input", endpointChanged);
  }
  function setFields(profile) {
    retryPassword = false;
    fingerprint.removeAttribute("aria-invalid");
    remove.disabled = !profile;
    form.querySelector("[data-server-autosave]").hidden = Boolean(profile);
    for (const key of profileFields) {
      form.elements[key].value = profile?.[key] ?? ({ protocol: "sftp", port: 22, auth: "password" }[key] ?? "");
    }
    form.elements.protocol.value = profile?.protocol || "sftp";
    form.elements.secret.value = "";
    form.elements.remember.checked = Boolean(profile?.credential);
    form.elements.autoStartup.checked = Boolean(profile?.autoStartup);
    form.elements.onDemand.checked = Boolean(profile?.onDemand);
    form.elements.rcloneConfig.value = profile?.protocol === "rclone" ? profile.keyFile : "";
    protocolChanged(false);
  }
  function readProfile() {
    const result = Object.fromEntries(profileFields.map(name => {
      const control = form.elements[name];
      return [name, name === "port" ? Number(control.value) : control.value.trim()];
    }));
    if (result.protocol === "sftp") {
      if (!result.name && result.user && result.host) result.name = result.user + "@" + result.host;
      if (result.auth !== "key") result.keyFile = "";
    }
    if (result.protocol !== "sftp" || result.auth === "password") result.publicKey = "";
    if (result.protocol === "rclone") result.keyFile = form.elements.rcloneConfig.value.trim();
    if (!form.elements.remember.disabled && form.elements.remember.checked) {
      result.credential = saved.find(item => item.name === profiles.value)?.credential ?? "";
    }
    result.autoStartup = !form.elements.autoStartup.disabled && form.elements.autoStartup.checked;
    result.onDemand = !form.elements.onDemand.disabled && form.elements.onDemand.checked;
    return result;
  }
  // Recognise common connection strings only. Never run a pasted command or transfer files.
  form.elements.host.addEventListener("paste", event => {
    if (form.elements.protocol.value !== "sftp") return;
    const text = event.clipboardData.getData("text/plain").trim();
    const match = text.match(/^(?:(ssh|scp(?:\s+-r)?)\s+(?:(-[pP])\s*(\d{1,5})\s+)?)?([\w.-]+)@(\[[\da-fA-F:.]+\]|[\w.-]+)(:\S*\s+\S+)?$/);
    if (!match) return;
    const [, command, flag, port, user, host, transfer] = match;
    if (flag && flag !== (command?.startsWith("scp") ? "-P" : "-p")) return;
    if (Boolean(transfer) !== Boolean(command?.startsWith("scp")) || port && (+port < 1 || +port > 65535)) return;
    event.preventDefault();
    form.elements.host.value = host;
    form.elements.user.value = user;
    if (command) form.elements.port.value = port || 22;
    endpointChanged();
    report(transfer ? "已填入连接信息，未传输文件。" : "");
  });
  async function checkFingerprint(profile) {
    if (profile.protocol !== "sftp") return true;
    if (!profile.host || !profile.user || !Number.isInteger(profile.port) || profile.port < 1 || profile.port > 65535) {
      throw new Error("请填写主机、用户和有效端口。");
    }
    if (profile.auth === "key" && !profile.keyFile) throw new Error("请选择本机私钥文件。");
    if (profile.fingerprint) {
      if (/^SHA256:[A-Za-z0-9+/]{43}$/.test(profile.fingerprint)) return true;
      fingerprint.setAttribute("aria-invalid", "true");
      fingerprint.focus();
      throw new Error("主机指纹格式无效，请粘贴含 SHA256: 前缀的完整指纹。");
    }
    editor.inert = true;
    try {
      const digest = await withConnectionProgress("正在获取主机指纹…", profile.host,
        () => api().SFTPHostFingerprint(profile.host, profile.port));
      const prompt = document.getElementById("ssh-host-check");
      prompt.querySelector("p").textContent = profile.host + " · 端口 " + profile.port;
      prompt.querySelector("code").textContent = digest;
      prompt.returnValue = "";
      prompt.showModal();
      await new Promise(resolve => prompt.addEventListener("close", resolve, { once: true }));
      if (prompt.returnValue !== "trust") return false;
      profile.fingerprint = fingerprint.value = digest;
      return true;
    } finally {
      editor.inert = false;
    }
  }
  for (const [button, field] of [["private", "keyFile"], ["public", "publicKey"]]) {
    form.querySelector("[data-pick-" + button + "]").addEventListener("click", () => call(async () => {
      const selected = await api().ChooseSSHKey(field === "publicKey");
      if (selected) form.elements[field].value = selected;
    }));
  }
  fingerprint.addEventListener("input", () => fingerprint.removeAttribute("aria-invalid"));
  function protocolChanged(resetPort) {
    const protocol = form.elements.protocol.value;
    const auth = form.elements.auth.value;
    form.querySelector(".sftp-auth-options").hidden = protocol !== "sftp";
    form.querySelector(".rclone-options").hidden = protocol !== "rclone";
    form.elements.host.placeholder = protocol === "sftp" ? "主机地址，或粘贴 ssh -p 22 用户@主机" : "";
    form.elements.name.placeholder = protocol === "sftp" ? "留空使用 用户@主机" : "";
    form.querySelector(".server-public-key").hidden = auth === "password";
    form.querySelector(".server-key-file").hidden = auth !== "key";
    form.querySelector(".server-password").hidden = protocol === "rclone" || protocol === "sftp" && auth === "agent";
    secretLabel.textContent = protocol === "sftp" && auth === "key" ? "私钥口令" : "密码";
    form.querySelector(".server-port").hidden = protocol === "rclone";
    form.querySelector(".server-user").hidden = protocol === "rclone";
    form.querySelector(".server-host-label").textContent = protocol === "rclone" ? "rclone 远端别名" : "主机";
    const canRemember = protocol === "webdav" || protocol === "sftp" && auth !== "agent";
    form.elements.remember.disabled = !canRemember;
    form.querySelector("[data-server-remember]").hidden = !canRemember;
    const unattended = protocol === "rclone" || protocol === "sftp" && auth !== "password" ||
      canRemember && form.elements.remember.checked;
    form.querySelector("[data-server-automatic]").hidden = !unattended;
    form.elements.autoStartup.disabled = form.elements.onDemand.disabled = !unattended;
    if (resetPort) form.elements.port.value = protocol === "webdav" ? 443 : 22;
    updateLoginHints();
  }
  for (const field of ["protocol", "auth"]) {
    form.elements[field].addEventListener("change", () => {
      form.elements.secret.value = "";
      retryPassword = false;
      form.elements.remember.checked = false;
      protocolChanged(field === "protocol");
    });
  }
  form.elements.remember.addEventListener("change", () => protocolChanged(false));
  async function call(task) {
    if (running) return;
    running = true;
    report("");
    form.setAttribute("aria-busy", "true");
    close.textContent = "取消操作";
    dismissButton.title = "取消操作";
    dismissButton.setAttribute("aria-label", dismissButton.title);
    try { await task(); }
    catch (error) {
      if (error === cancelled) report("已取消连接");
      else report(String(error?.message ?? error), true);
    } finally {
      running = false;
      form.removeAttribute("aria-busy");
      close.textContent = dialog.dataset.serverPage === "edit" ? "取消" : "关闭";
      dismissButton.title = "关闭";
      dismissButton.setAttribute("aria-label", dismissButton.title);
    }
  }
  async function dismiss() {
    if (!progress.hidden) cancelPendingConnection();
    else if (running) await api().CancelOperation().catch(() => {});
    else if (dialog.dataset.serverPage === "edit") await call(showConnections);
    else if (canLeaveDraft()) dialog.close();
  }
  profiles.addEventListener("change", () => { if (!running) setFields(saved.find(profile => profile.name === profiles.value)); });
  close.addEventListener("click", dismiss);
  dismissButton.addEventListener("click", dismiss);
  dialog.addEventListener("cancel", event => {
    if (running || dialog.dataset.serverPage === "edit" || !canLeaveDraft()) {
      event.preventDefault();
      if (running || dialog.dataset.serverPage === "edit") dismiss();
    }
  });
  function resetClosedPanel() {
    if (workspaceStatus) transfers.attach(workspaceStatus);
    dialog.dataset.docked = document.documentElement.dataset.remoteDocked = "false";
    dock.textContent = "停靠";
    dock.title = "停靠在本地窗格旁";
    liveEdit = null;
    form.elements.secret.value = copySecret.value = "";
    clearPreview();
    clearDraft();
    clearShare();
  }
  dialog.addEventListener("close", () => {
    // The close event may arrive after a dock change or a quick reopen.
    if (!dialog.open) resetClosedPanel();
  });
  form.addEventListener("submit", event => {
    event.preventDefault();
    if (!editor.open || !canLeaveDraft()) return;
    if (dialog.dataset.serverPage === "edit") {
      save.click();
      return;
    }
    const profile = readProfile();
    const selected = saved.find(item => item.name === profiles.value) ?? {};
    const remember = !form.elements.remember.disabled && form.elements.remember.checked;
    call(async () => {
      if (profile.protocol === "sftp" && profile.auth === "password" &&
          !form.elements.secret.value && !profile.credential) {
        form.elements.secret.focus();
        throw new Error("请输入 SFTP 登录密码。");
      }
      if (!await checkFingerprint(profile)) return;
      connectionChange++;
      startupError = "";
      const secret = form.elements.secret.value;
      retryPassword = profile.protocol === "sftp" && profile.auth === "password" && Boolean(secret);
      if (!retryPassword) form.elements.secret.value = "";
      const result = await withConnectionProgress("正在连接…", profile.name || profile.host,
        () => api().ConnectAndSaveServer(selected, profile, remember, secret));
      retryPassword = false;
      form.elements.secret.value = "";
      if (result.profiles) {
        saved = result.profiles;
        fillName(result.view.name);
      }
      activate(result.view);
      if (result.profiles) profilesChanged(saved);
      report(result.warning || (result.profiles ? "已连接并保存服务器配置" : "已连接"), Boolean(result.warning));
    });
  });
  reconnect.addEventListener("click", () => call(async () => {
    if (!liveEdit || !canLeaveDraft() || transferring(liveEdit.id)) return;
    const profile = readProfile();
    const secret = form.elements.secret.value;
    const remember = !form.elements.remember.disabled && form.elements.remember.checked;
    if (profile.protocol === "sftp" && profile.auth === "password" &&
        !secret && !(remember && liveEdit.profile.credential)) {
      form.elements.secret.focus();
      throw new Error("请输入 SFTP 登录密码。");
    }
    if (!await checkFingerprint(profile)) return;
    connectionChange++;
    startupError = "";
    try {
      const result = await withConnectionProgress("正在重新连接…", profile.name || profile.host,
        () => api().SaveAndReconnectServer(liveEdit, profile, remember, secret));
      shell.disconnect(liveEdit.id);
      saved = result.profiles;
      fillName(result.view.name);
      activate(result.view);
      profilesChanged(saved);
      const draftNote = result.draft ? "本地草稿保留在 " + result.draft : "";
      report(["已保存并重新连接", draftNote, result.warning].filter(Boolean).join("。"), Boolean(result.warning));
    } finally {
      form.elements.secret.value = "";
    }
  }));
  save.addEventListener("click", () => call(async () => {
    const profile = readProfile();
    if (!await checkFingerprint(profile)) return;
    const secret = form.elements.secret.value;
    const remember = !form.elements.remember.disabled && form.elements.remember.checked;
    saved = liveEdit
      ? await api().SaveConnectedServerProfile(liveEdit, profile, remember, secret)
      : await api().SaveServerProfile(profiles.value, profile, remember, secret);
    profilesChanged(saved);
    if (dialog.dataset.serverPage === "edit") {
      const editedLive = Boolean(liveEdit);
      form.elements.secret.value = "";
      await showConnections();
      report(editedLive ? "已保存。当前连接保持不变，登录设置下次连接时生效。" : "已保存服务器配置");
      return;
    }
    switchServer.hidden = false;
    fillName(profile.name);
    if (!remember) form.elements.secret.value = secret;
    report("已保存服务器配置");
  }));
  remove.addEventListener("click", () => call(async () => {
    if (!profiles.value) return;
    saved = await api().ServerProfiles("remove", profiles.value, {});
    profilesChanged(saved);
    if (dialog.dataset.serverPage === "edit") return showConnections();
    switchServer.hidden = !hasConnections && !saved.length;
    fillName("");
  }));
  dialog.querySelector("[data-server-system]").addEventListener("click", () => call(async () => {
    await api().OpenNetworkShare(form.elements.shareURL.value);
    report("已交给系统文件管理器。挂载后可在侧栏刷新位置。");
  }));
  path.addEventListener("keydown", event => {
    if (event.key !== "Enter") return;
    event.preventDefault();
    dialog.querySelector("[data-server-go]").click();
  });
  dialog.querySelector("[data-server-go]").addEventListener("click", () => {
    if (canLeaveDraft()) call(async () => setActive(await api().ListServer(path.value)));
  });
  dialog.querySelector("[data-server-parent]").addEventListener("click", () => call(async () => {
    if (!canLeaveDraft()) return;
    const previous = browser.path.slice(0, browser.path.lastIndexOf("/")) || "/";
    setActive(await api().ListServer(previous));
  }));
  dialog.querySelector("[data-server-disconnect]").onclick = () => call(() => disconnect(connectionId));
  function transferring(id) {
    if (!transfers.busy(id)) return false;
    report("请先完成或取消这台服务器的传输。", true);
    return true;
  }

  function startTransfers(target, rows, files) {
    if (!target?.snapshot || !browser || !canLeaveDraft()) return;
    return transfers.start({connection: connectionId, directory: browser.path,
      pane: target.index, revision: target.snapshot.revision, move: form.elements.moveFiles.checked, rows, files});
  }
  function uploadSelection(target) {
    if (browser?.writable && target?.rows.length) return startTransfers(target, target.rows, []);
  }
  function downloadSelection(files, target = local) {
    if (files.length) return startTransfers(target, [], files);
  }
  upload.addEventListener("click", () => call(() => uploadSelection(local)));
  download.addEventListener("click", () => call(() => downloadSelection(remoteSelection)));

  // Reflect only confirmed publications. Never navigate back or reset a draft
  // when a background batch finishes in another directory.
  async function transfersCompleted(jobs) {
    const panes = new Map();
    let changed = false;
    for (const job of jobs) {
      if (!job.upload || job.move) {
        if (!panes.has(job.pane)) panes.set(job.pane, new Set());
        panes.get(job.pane).add(job.local);
      }
      if (connectionId !== job.connection || browser?.path !== job.directory) continue;
      browser.items ??= [];
      if (job.upload) {
        const name = job.destination.slice(job.destination.lastIndexOf("/") + 1);
        if (!browser.items.some(item => item.name === name)) {
          browser.items.push({name, directory: !!job.folder, regular: !job.folder, size: job.total});
          changed = true;
        }
      } else if (job.move) {
        browser.items = browser.items.filter(item => item.name !== job.name);
        if (remoteSelection.some(item => item.name === job.name)) selectRemote(remoteSelection.filter(item => item.name !== job.name));
        changed = true;
      }
    }
    if (changed) renderRemote(browser);
    for (const [index, folders] of panes) for (const folder of folders) await refresh(index, folder);
    if (panes.size && dialog.open && !directory.hidden) renderLocal();
  }
  dialog.querySelector("[data-rclone-configure]").addEventListener("click", () => call(async () => {
    await api().OpenRcloneConfiguration(form.elements.rcloneConfig.value.trim(), form.elements.program.value.trim());
  }));
  dialog.querySelector("[data-server-mount]").addEventListener("click", () => call(async () => {
    await api().MountNetworkShare(form.elements.shareURL.value.trim());
    document.querySelector("#refresh-locations").click();
    report("系统已收到挂载请求，授权完成后可从侧栏打开");
  }));
  previewClear.addEventListener("click", clearPreview);
  preview.addEventListener("click", () => call(async () => {
    if (!selection || !browser) return;
    clearPreview();
    const result = await api().PreviewServerText(browser.path, selection.name);
    if (!result.supported) {
      report("此文件无法作为 UTF-8 文本预览。");
      return;
    }
    previewText.textContent = result.text;
    previewText.hidden = previewClear.hidden = false;
    if (result.truncated) report("已显示文件开头的 32 KiB。");
  }));
  edit.addEventListener("click", () => call(async () => {
    if (!selection || !browser?.textEdit || !canLeaveDraft()) return;
    clearDraft();
    const next = await api().OpenServerTextEditor(browser.path, selection.name);
    const crlf = next.text.includes("\r\n");
    const remaining = next.text.replaceAll("\r\n", "");
    if (remaining.includes("\r") || crlf && remaining.includes("\n")) {
      await api().DiscardServerTextEditor(next.token);
      report("此文件使用混合或不受支持的换行符。", true);
      return;
    }
    editText.value = next.text;
    draft = { token: next.token, original: editText.value, crlf };
    editSection.hidden = false;
    editText.focus();
  }));
  dialog.querySelector("[data-server-discard-text]").addEventListener("click", () => {
    if (!running) clearDraft();
  });
  dialog.querySelector("[data-server-save-text]").addEventListener("click", () => call(async () => {
    if (!draft || editText.value === draft.original) return;
    const text = draft.crlf ? editText.value.replaceAll("\n", "\r\n") : editText.value;
    await api().SaveServerTextEditor(draft.token, text);
    clearDraft();
    clearPreview();
    report("已保存远程文本");
  }));
  dialog.querySelector("[data-server-share]").addEventListener("click", () => call(async () => {
    if (!selection || !browser?.shareable) return;
    shareLink.value = await api().CreateServerPublicLink(browser.path, selection.name);
    shareLink.parentElement.hidden = copyLink.hidden = false;
  }));
  copyLink.addEventListener("click", () => call(async () => {
    if (!shareLink.value) return;
    await window.runtime.ClipboardSetText(shareLink.value);
    report("已拷贝公开链接");
  }));
  async function transferToServer(entry) {
    if (!entry || !browser || !copyDirectory.value.trim().startsWith("/")) return;
    const secret = copySecret.value;
    copySecret.value = "";
    const target = saved.find(profile => profile.name === copyProfile.value);
    if (!target) return;
    const move = form.elements.moveFiles.checked;
    report(`正在传输到 ${target.name}…`);
    const location = await api().TransferBetweenServers(browser.path, entry.name, target, copyDirectory.value.trim(), secret, move);
    if (move) setActive(await api().ListServer(browser.path));
    report(`已传输到 ${target.name} · ${location}`);
  }
  copy.addEventListener("click", () => call(() => transferToServer(selection)));
  function open(requested) {
    if (running || document.querySelector("dialog[open]:not(#servers)") || !canLeaveDraft()) return;
    const shortcut = typeof requested === "string";
    local = null;
    form.elements.moveFiles.checked = false;
    call(async () => {
      // Show the window before loading so a slow or failed request is visible.
      if (!dialog.open && dialog.dataset.docked === "true") resetClosedPanel();
      showPage("connections");
      transfers.attach(serverFooter);
      if (!dialog.open) dialog.showModal();
      report("正在读取服务器列表…");
      const panel = await showConnections();
      report(startupError, Boolean(startupError));
      if (!shortcut || !panel) return;
      const record = panel.saved.find(item => item.profile.name === requested);
      if (record?.connected) {
        const matches = panel.connected.filter(item => item.name === requested);
        if (matches.length === 1) return selectServer(matches[0]);
        return;
      }
      showPage("settings");
      const profile = record?.profile;
      if (profile?.onDemand) return connectSaved(profile);
      fillName(requested);
    });
  }
  function reconnectTransfer(job) {
    if (!job || running || !canLeaveDraft() || document.querySelector("dialog[open]:not(#servers)")) return;
    call(async () => {
      if (!dialog.open) {
        resetClosedPanel();
        transfers.attach(serverFooter);
        showPage("connections");
        dialog.showModal();
      }
      try {
        const view = await withConnectionProgress("正在重新连接…", job.server,
          () => api().ReconnectTransferServer(job.id));
        fillName(view.name);
        activate(view);
        report("");
      } catch (error) {
        if (error === cancelled) throw error;
        const panel = await showConnections();
        if (panel) {
          const saved = panel.saved.find(item => item.profile.name === job.server);
          fillName(saved?.profile.name || "");
          showPage("settings");
          if (saved && !form.querySelector(".server-password").hidden) form.elements.secret.focus();
        }
        throw error;
      }
    });
  }
  async function start() {
    if (!dialog.open && workspaceStatus) transfers.attach(workspaceStatus);
    transfers.sync();
    const before = connectionChange;
    try {
      const result = await api().ConnectStartupServer();
      if (result.id && connectionChange === before) {
        activate(result, !dialog.open);
        if (dialog.open && !chooser.hidden) await call(showConnections);
      }
    } catch (error) {
      if (connectionChange !== before) return;
      startupError = `启动连接失败：${String(error?.message ?? error)}`;
      if (dialog.open && !running) report(startupError, true);
    }
  }
  return { open, start };
}
