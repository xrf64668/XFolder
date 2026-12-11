"use strict";

function serverProfileLabel(profile) {
  const icon = { network: "◎", folder: "▣", storage: "▤" }[profile.icon];
  return icon ? `${icon} ${profile.name}` : profile.name;
}

function bindServers(dialog, { active, refresh, shelfChanged, profilesChanged, localPaneDrop, draggedLocalEntry, editorApplication }) {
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
  const remove = dialog.querySelector("[data-server-remove]");
  const upload = dialog.querySelector("[data-server-upload]");
  const download = dialog.querySelector("[data-server-download]");
  const stash = dialog.querySelector("[data-server-shelf]");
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
  const localTarget = localDrop.querySelector(".server-local-target");
  const remoteDrop = dialog.querySelector("[data-server-remote-drop]");
  const localDrag = dialog.querySelector("[data-server-drag-local]");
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
  let connectionChange = 0;
  let startupError = "";
  let draft;
  let docking = false;

  const dock = dialog.querySelector("[data-server-dock]");
  dock.addEventListener("click", () => {
    if (running || docking) return;
    docking = true;
    const docked = dialog.dataset.docked === "true";
    dialog.close();
    dialog.dataset.docked = document.documentElement.dataset.remoteDocked = String(!docked);
    if (docked) dialog.showModal();
    else dialog.show();
    dock.textContent = docked ? "停靠" : "取消停靠";
    dock.title = docked ? "停靠在本地窗格旁" : "恢复为对话框";
    dock.focus();
  });

  function report(message, error = false) {
    status.textContent = message;
    status.hidden = !message;
    status.classList.toggle("error", error);
  }
  function setActive(view, name = connectedName, updateEditor = true) {
    browser = view;
    connectedName = view ? name : "";
    directory.querySelector("[data-server-connected]").textContent = connectedName;
    directory.hidden = !view;
    path.value = view?.path ?? "";
    selection = null;
    clearPreview();
    clearDraft();
    clearShare();
    updateCopyControls();
    updateLocalDrag();
    moveGroup.hidden = !view?.movable;
    moveButton.disabled = true;
    externalOpen.disabled = true;
    upload.disabled = active().rows.length !== 1 || !view?.writable;
    upload.textContent = view?.uniqueUpload ? "上传本地所选为副本" : "上传本地所选";
    download.disabled = stash.disabled = preview.disabled = true;
    edit.hidden = !view?.textEdit;
    edit.disabled = true;
    items.replaceChildren(...(view?.items ?? []).map(entry => {
      const row = document.createElement("li");
      const button = document.createElement("button");
      const details = document.createElement("small");
      button.type = "button";
      button.textContent = entry.directory ? entry.name + "/" : entry.name;
      button.disabled = !entry.regular && !entry.directory;
      button.className = "library-item";
      button.draggable = entry.regular;
      button.addEventListener("dragstart", event => {
        if (!entry.regular || running || !canLeaveDraft()) {
          event.preventDefault();
          return;
        }
        remotePayload = { view, entry };
        event.dataTransfer.effectAllowed = "copyMove";
        event.dataTransfer.setData(remoteType, entry.name);
      });
      button.addEventListener("dragend", () => { remotePayload = null; });
      if (entry.directory) bindDrop(button, remoteType,
        () => form.elements.moveFiles.checked && view.movable && remotePayload?.view === view,
        () => moveOnServer(view, remotePayload.entry, view.path.replace(/\/$/, "") + "/" + entry.name));
      button.addEventListener("click", () => {
        if (running || !canLeaveDraft()) return;
        if (entry.directory) {
          call(async () => setActive(await api().ListServer(view.path.replace(/\/$/, "") + "/" + entry.name)));
        } else {
          clearPreview();
          selection = entry;
          clearShare();
          items.querySelectorAll("button").forEach(other => other.setAttribute("aria-pressed", String(other === button)));
          download.disabled = stash.disabled = preview.disabled = false;
          edit.disabled = false;
          moveButton.disabled = false;
          externalOpen.disabled = false;
          updateCopyControls();
        }
      });
      details.textContent = entry.regular ? formatSize(entry.size) : "";
      row.append(button, details);
      return row;
    }));
    if (updateEditor) editor.open = !browser;
  }
  function updateLocalDrag() {
    const target = active();
    const entry = target.rows.length === 1 ? target.snapshot?.entries?.[target.rows[0]] : null;
    localDrag.hidden = !entry || entry.directory || entry.symlink;
    localDrag.textContent = entry?.name ?? "";
  }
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
  localDrag.addEventListener("dragstart", event => {
    if (running || localDrag.hidden || !canLeaveDraft()) {
      event.preventDefault();
      return;
    }
    localPayload = active();
    event.dataTransfer.effectAllowed = "copyMove";
    event.dataTransfer.setData(localType, localDrag.textContent);
  });
  localDrag.addEventListener("dragend", () => { localPayload = null; });
  bindDrop(remoteDrop, localType, () => localPayload && browser?.writable, () => uploadSelection(localPayload));
  bindDrop(remoteDrop, paneType, () => {
    const source = draggedLocalEntry();
    return dialog.dataset.docked === "true" && browser?.writable && source?.rows.length === 1 && !source.directory;
  }, () => {
    const source = draggedLocalEntry();
    return uploadSelection({ index: source.pane, snapshot: { revision: source.revision }, rows: source.rows });
  });
  bindDrop(localDrop, remoteType, () => browser && remotePayload?.view === browser,
    () => downloadSelection(remotePayload.entry));
  bindDrop(copySection, remoteType, () => browser && copyProfile.value && remotePayload?.view === browser,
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
    const entry = remotePayload.entry;
    call(() => downloadSelection(entry, target));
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
  function setFields(profile) {
    fingerprint.removeAttribute("aria-invalid");
    remove.disabled = !profile;
    for (const key of ["protocol", "name", "host", "port", "user", "fingerprint", "auth", "keyFile", "start", "program", "icon"]) {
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
    const result = Object.fromEntries(["protocol", "name", "host", "port", "user", "fingerprint", "auth", "keyFile", "start", "program", "icon"].map(name => {
      const control = form.elements[name];
      return [name, name === "port" ? Number(control.value) : control.value.trim()];
    }));
    if (result.protocol === "rclone") result.keyFile = form.elements.rcloneConfig.value.trim();
    if (!form.elements.remember.disabled && form.elements.remember.checked) {
      result.credential = saved.find(item => item.name === profiles.value)?.credential ?? "";
    }
    result.autoStartup = !form.elements.autoStartup.disabled && form.elements.autoStartup.checked;
    result.onDemand = !form.elements.onDemand.disabled && form.elements.onDemand.checked;
    return result;
  }
  function checkFingerprint(profile) {
    if (profile.protocol !== "sftp" || /^SHA256:[A-Za-z0-9+/]{43}$/.test(profile.fingerprint)) return true;
    fingerprint.setAttribute("aria-invalid", "true");
    fingerprint.focus();
    report(profile.fingerprint
      ? "主机指纹格式无效，请粘贴含 SHA256: 前缀的完整指纹。"
      : "请先向服务器管理员核对主机指纹，再粘贴完整的 SHA256 指纹。", true);
    return false;
  }
  fingerprint.addEventListener("input", () => fingerprint.removeAttribute("aria-invalid"));
  function protocolChanged(resetPort) {
    const protocol = form.elements.protocol.value;
    const auth = form.elements.auth.value;
    form.querySelector(".sftp-auth-options").hidden = protocol !== "sftp";
    form.querySelector(".rclone-options").hidden = protocol !== "rclone";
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
  }
  form.elements.protocol.addEventListener("change", () => protocolChanged(true));
  form.elements.auth.addEventListener("change", () => protocolChanged(false));
  form.elements.remember.addEventListener("change", () => protocolChanged(false));
  async function call(task) {
    if (running) return;
    running = true;
    report("");
    dialog.setAttribute("aria-busy", "true");
    close.textContent = "取消操作";
    dismissButton.title = "取消操作";
    dismissButton.setAttribute("aria-label", dismissButton.title);
    try { await task(); }
    catch (error) { report(String(error?.message ?? error), true); }
    finally {
      running = false;
      dialog.removeAttribute("aria-busy");
      close.textContent = "关闭";
      dismissButton.title = "关闭";
      dismissButton.setAttribute("aria-label", dismissButton.title);
    }
  }
  async function dismiss() {
    if (running) await api().CancelOperation().catch(() => {});
    else if (canLeaveDraft()) dialog.close();
  }
  profiles.addEventListener("change", () => { if (!running) setFields(saved.find(profile => profile.name === profiles.value)); });
  close.addEventListener("click", dismiss);
  dismissButton.addEventListener("click", dismiss);
  dialog.addEventListener("cancel", event => {
    if (running || !canLeaveDraft()) {
      event.preventDefault();
      if (running) dismiss();
    }
  });
  dialog.addEventListener("close", () => {
    if (docking) { docking = false; return; }
    dialog.dataset.docked = document.documentElement.dataset.remoteDocked = "false";
    dock.textContent = "停靠";
    dock.title = "停靠在本地窗格旁";
    form.elements.secret.value = copySecret.value = "";
    clearPreview();
    clearDraft();
    clearShare();
  });
  form.addEventListener("submit", event => {
    event.preventDefault();
    if (!canLeaveDraft()) return;
    const profile = readProfile();
    if (!checkFingerprint(profile)) return;
    call(async () => {
      connectionChange++;
      startupError = "";
      const secret = form.elements.secret.value;
      form.elements.secret.value = "";
      setActive(await api().ConnectServer(profile, secret), profile.name);
      report("已连接");
    });
  });
  dialog.querySelector("[data-server-save]").addEventListener("click", () => call(async () => {
    const profile = readProfile();
    if (!checkFingerprint(profile)) return;
    const secret = form.elements.secret.value;
    const remember = !form.elements.remember.disabled && form.elements.remember.checked;
    saved = await api().SaveServerProfile(profiles.value, profile, remember, secret);
    profilesChanged(saved);
    fillName(profile.name);
    if (!remember) form.elements.secret.value = secret;
    report("已保存服务器配置");
  }));
  remove.addEventListener("click", () => call(async () => {
    if (!profiles.value) return;
    saved = await api().ServerProfiles("remove", profiles.value, {});
    profilesChanged(saved);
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
  dialog.querySelector("[data-server-disconnect]").addEventListener("click", () => call(async () => {
    if (!canLeaveDraft()) return;
    connectionChange++;
    await api().DisconnectServer();
    setActive(null);
  }));
  async function uploadSelection(target) {
    if (!canLeaveDraft() || !browser?.writable || target.rows.length !== 1 || !target.snapshot) return;
    const move = form.elements.moveFiles.checked;
    const destination = await api().UploadPaneToServer(browser.path, target.index, target.snapshot.revision, target.rows[0], move);
    if (move) await refresh(target.index);
    setActive(await api().ListServer(browser.path));
    report(`已传输至 ${destination}`);
  }
  upload.addEventListener("click", () => call(() => uploadSelection(active())));
  dialog.querySelector("[data-rclone-configure]").addEventListener("click", () => call(async () => {
    await api().OpenRcloneConfiguration(form.elements.rcloneConfig.value.trim(), form.elements.program.value.trim());
  }));
  dialog.querySelector("[data-server-mount]").addEventListener("click", () => call(async () => {
    await api().MountNetworkShare(form.elements.shareURL.value.trim());
    document.querySelector("#refresh-locations").click();
    report("系统已收到挂载请求，授权完成后可从侧栏打开");
  }));
  stash.addEventListener("click", () => call(async () => {
    if (!selection || !browser) return;
    await api().AddRemoteToShelf(browser.path, selection.name);
    await shelfChanged();
    report("已缓存到暂存架");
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
  async function downloadSelection(entry, target = active()) {
    if (!entry || !target.snapshot || !browser) return;
    const move = form.elements.moveFiles.checked;
    const result = await api().DownloadServerToPane(browser.path, entry.name, target.index, target.snapshot.revision, move);
    await refresh(target.index);
    if (move) setActive(await api().ListServer(browser.path));
    report(result.recoveryPath ? `已下载至 ${result.destination}，原件保留在 ${result.recoveryPath}` : `已下载至 ${result.destination}`);
  }
  download.addEventListener("click", () => call(() => downloadSelection(selection)));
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
    if (document.querySelector("dialog[open]")) return;
    localTarget.title = localTarget.textContent = active().snapshot?.path ?? "";
    form.elements.moveFiles.checked = false;
    setActive(browser);
    dialog.showModal();
    call(async () => {
      saved = await api().ServerProfiles("list", "", {});
      const name = typeof requested === "string" ? requested : profiles.value || connectedName;
      fillName(name);
      const profile = saved.find(item => item.name === name);
      if (typeof requested === "string" && profile?.onDemand) {
        connectionChange++;
        startupError = "";
        setActive(await api().ConnectSavedServer(profile), name);
        report("已连接");
      } else if (startupError) {
        report(startupError, true);
      }
    });
  }
  async function start() {
    const before = connectionChange;
    try {
      const result = await api().ConnectStartupServer();
      if (result.name && connectionChange === before) setActive(result.directory, result.name, !dialog.open);
    } catch (error) {
      if (connectionChange !== before) return;
      startupError = `启动连接失败：${String(error?.message ?? error)}`;
      if (dialog.open && !running) report(startupError, true);
    }
  }
  return { open, start };
}
