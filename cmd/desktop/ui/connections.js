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
  const userCase = dialog.querySelector("[data-server-user-case]");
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
  const profileFields = ["protocol", "name", "host", "port", "user", "fingerprint", "auth", "keyFile", "publicKey", "start", "program", "icon"];
  let retryPassword = false;
  function updateLoginHints() {
    const user = form.elements.user.value.trim();
    userCase.hidden = form.elements.protocol.value !== "sftp" || user === "root" || !/^root$/i.test(user);
    const current = saved.find(item => item.name === profiles.value);
    const canReuse = current?.credential && current.auth === "password" && form.elements.remember.checked &&
      current.name === form.elements.name.value.trim() && current.user === user && current.host === form.elements.host.value.trim() &&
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
      report("正在获取主机指纹…");
      const digest = await api().SFTPHostFingerprint(profile.host, profile.port);
      report("");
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
      editor.inert = true;
      try {
        const view = await api().ConnectServer(profile, secret);
        retryPassword = false;
        form.elements.secret.value = "";
        setActive(view, profile.name);
        report("已连接");
      } finally {
        editor.inert = false;
      }
    });
  });
  dialog.querySelector("[data-server-save]").addEventListener("click", () => call(async () => {
    const profile = readProfile();
    if (!await checkFingerprint(profile)) return;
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
