"use strict";

let macApplicationMenuQueued = false;
let macApplicationMenuSignature;

function scheduleMacApplicationMenu() {
  if (document.documentElement.dataset.platform !== "darwin" || macApplicationMenuQueued) return;
  macApplicationMenuQueued = true;
  queueMicrotask(() => {
    macApplicationMenuQueued = false;
    if (!commandSettings || document.documentElement.dataset.shelfWindow === "true") return;
    const groups = macApplicationMenu(() => {}, true);
    const signature = JSON.stringify(groups);
    if (signature === macApplicationMenuSignature) return;
    macApplicationMenuSignature = signature;
    window.go.main.Browser.SetMacApplicationMenu(signature).catch(() => {
      if (macApplicationMenuSignature === signature) macApplicationMenuSignature = undefined;
    });
  });
}

function bindMacApplicationMenu() {
  if (document.documentElement.dataset.platform !== "darwin") return;
  for (const event of ["focusin", "focusout"]) document.addEventListener(event, scheduleMacApplicationMenu);
  const observer = new MutationObserver(scheduleMacApplicationMenu);
  document.querySelectorAll("dialog").forEach(dialog => observer.observe(dialog, { attributes: true, attributeFilter: ["open"] }));
  window.runtime.EventsOn("xfolder:application-menu", id => {
    macApplicationMenu((item, run) => {
      if (item.id !== id || item.disabled) return;
      Promise.resolve().then(run).catch(error => panes[activePane].status(String(error?.message ?? error), true));
    });
  });
  scheduleMacApplicationMenu();
}

function macApplicationMenu(register, showKeys = false) {
  const api = window.go.main.Browser;
  const index = activePane;
  const pane = panes[index];
  const { snapshot, rows, busy, searching, previewSelection } = pane.getState();
  const modal = Boolean(document.querySelector("dialog[open]:not(#servers[data-docked='true'])"));
  const typing = document.activeElement?.matches("input, textarea, select, [contenteditable]");
  const notReady = !snapshot || layoutBusy || busy || paneNavigationBusy();
  const unavailable = notReady || Boolean(snapshot?.missingPath);
  const fileActionsDisabled = unavailable || searching;
  const row = rows.length === 1 ? rows[0] : -1;
  const entry = snapshot?.entries[row];
  const quickLookSelection = previewSelection?.parts.length ? previewSelection : filePreviewSelection(index, snapshot, row);
  const tabCount = snapshot?.tabs.length ?? 0;
  const closeWindowKey = tabCount < 2 && workspaceTabsState.titles.length < 2 ? "Meta+KeyW" : undefined;
  const display = folderDisplays.get(snapshot?.path);
  const view = display?.view ?? snapshot?.viewMode;
  const commands = commandOptions();
  const byID = new Map(commands.map(command => [command.id, command]));
  const bindings = showKeys ? commandSettings.bindings(commands) : new Map();
  const shortcuts = new Map();
  for (const [key, command] of bindings) {
    if (!shortcuts.has(command.id)) shortcuts.set(command.id, key);
  }

  const separator = { separator: true };
  const submenu = (label, children, icon) => children.length ? { label, children, icon } : undefined;
  const group = (label, children, role) => ({ label, children: children.filter(Boolean), role });
  const native = (label, role, key, icon) => ({ label, role, key, icon });
  function item(id, label, run, { disabled = false, checked, icon, key, inputs = false } = {}) {
    if (!showKeys || modal || (typing && !inputs) || (key && (windowsKeys() || bindings.has(key)))) key = undefined;
    const record = { id, label, disabled: modal || disabled, checked, icon, key };
    register(record, run);
    return record;
  }
  function command(id, label, icon, disabled = false, includeKey = true, checked) {
    const source = byID.get(id);
    if (!source) return undefined;
    const record = item(id, label ?? source.label, source.run, { icon, checked, inputs: source.inputs, disabled: disabled || source.disabled });
    if (includeKey && !modal && (!typing || source.inputs)) record.key = shortcuts.get(id);
    return record;
  }
  function browse(id, label, action, value, options = {}) {
    return item(id, label, () => pane.navigate(action, value, true), { ...options, disabled: notReady || options.disabled });
  }
  const setBrowse = prefs => saveBrowseOverrides(prefs, index);
  async function setSort(sort) {
    const settings = { view: view || "list", sort: "name", group: "none", ...display, ...sort };
    const saved = await api.SaveFolderDisplay(index, snapshot.revision, settings);
    applyFolderDisplay(saved);
  }

  const transfers = action => {
    const label = action === "copy" ? "复制到窗格" : "移动到窗格";
    const icon = action === "copy" ? "doc.on.doc" : "arrow.right.doc.on.clipboard";
    const targets = fileActionsDisabled || !rows.length ? [] : transferTargets(index);
    return submenu(label, targets.map(target => item(`${action}:${target}`, paneNames[target],
      () => openOperation(index, action, { targetPane: target }))), icon) ?? command(action, `${label}…`, icon, true, false);
  };
  const folders = (recentItems.folders ?? []).slice(0, 12);
  const files = (recentItems.files ?? []).slice(0, 12);
  const views = [["icons", "图标", "square.grid.2x2"], ["list", "列表", "list.bullet"],
    ["columns", "分栏", "rectangle.split.3x1"], ["gallery", "画廊", "rectangle.on.rectangle"]];
  const tabAction = (delta) => pane.navigate("select-tab", String((snapshot.activeTab + delta + tabCount) % tabCount), true);
  const inspectOff = browsePreferences.preview === "off" || !browsePreferences.preview;
  const layouts = [...layoutChooser.options].map(({ value, textContent }) => item(`layout:${value}`, textContent,
    () => changeWorkspace(() => api.SetLayout(value)), { checked: value === layoutChooser.value, disabled: notReady }));
  const userLocations = localMenuLocations.map(location => browse(`location:${location.path}`, location.name, "go", location.path, {
    icon: location.path === homeDirectory ? "house" : { 桌面: "display", 文稿: "doc", 下载: "arrow.down.circle" }[location.name],
  }));
  const commandGroup = (label, prefix) => submenu(label, commands.filter(source => source.id.startsWith(prefix))
    .map(source => command(source.id)));

  const browseSettingsOpen = () => document.querySelector("#browse-settings-open").click();
  const settings = item("settings", "设置…", browseSettingsOpen);
  const groups = [
    group("文件", [
      command("create", "新建文件…", "doc.badge.plus", searching),
      command("mkdir", "新建文件夹…", "folder.badge.plus", searching),
      item("open", "打开所选项目", () => pane.openEntry(row), { disabled: fileActionsDisabled || !entry, key: "Meta+KeyO", icon: "arrow.up.right.square" }),
      submenu("最近打开的文件", files.map(file => item(`recent-file:${file.path}`, file.name,
        () => api.OpenRecentFile(file.path).then(refreshRecents))), "clock"),
      separator,
      item("terminal", "在终端打开当前目录", () => terminalPanel.open(index, snapshot),
        { disabled: unavailable, icon: "terminal" }),
      item("editor", "在编辑器中打开", () => api.OpenTool(index, snapshot.revision, row, "editor", browsePreferences.editorApplication),
        { disabled: fileActionsDisabled || !entry || entry.directory || entry.symlink, icon: "square.and.pencil" }),
      transfers("copy"), transfers("move"),
      separator,
      item("rename", rows.length > 1 ? "批量重命名…" : "重命名…", () => rows.length > 1
        ? openBatchRename(index, snapshot, rows, browsePreferences.advancedRename) : openOperation(index, "rename"),
      { disabled: fileActionsDisabled || !rows.length, icon: "pencil" }),
      item("archive", "压缩为 ZIP 或 7Z…", () => openArchive(index, snapshot, rows, false),
        { disabled: fileActionsDisabled || !rows.length || rows.some(i => snapshot.entries[i].symlink), icon: "archivebox" }),
      item("extract", "解压归档…", () => openArchive(index, snapshot, rows, true),
        { disabled: fileActionsDisabled || !isArchiveEntry(entry), icon: "shippingbox" }),
      item("archive-settings", "归档设置…", () => document.querySelector("#archive-settings-open").click(), { icon: "gearshape" }),
      item("quick-look", "快速查看", () => previewSelectedItem(quickLookSelection),
        { disabled: fileActionsDisabled || !quickLookSelection, key: "Meta+KeyY", icon: "eye" }),
      separator,
      command("trash", "移至系统废纸篓…", "trash", searching),
      command("remove", "移至恢复区…", "arrow.uturn.backward.circle", searching),
    ]),
    group("编辑", [
      typing ? native("撤销", "undo:", "Meta+KeyZ") : command("undo", "撤销文件操作…", "arrow.uturn.backward"),
      ...(typing ? [native("重做", "redo:", "Shift+Meta+KeyZ")] : []),
      separator,
      native("剪切", "cut:", "Meta+KeyX", "scissors"), native("拷贝", "copy:", "Meta+KeyC", "doc.on.doc"),
      native("粘贴", "paste:", "Meta+KeyV", "clipboard"),
      typing ? native("全选", "selectAll:", "Meta+KeyA") : item("select-all", "全选文件", () => pane.selectEntries("all"),
        { disabled: fileActionsDisabled || !snapshot?.entries.length, key: "Meta+KeyA" }),
      item("invert", "反向选择文件", () => pane.selectEntries("invert"), { disabled: fileActionsDisabled || !snapshot?.entries.length }),
      item("copy-path", "拷贝路径", () => {
        const base = snapshot.path.replace(/\/$/, "");
        return window.runtime.ClipboardSetText(rows.length ? rows.map(i => `${base}/${snapshot.entries[i].name}`).join("\n") : snapshot.path);
      }, { disabled: unavailable, icon: "link" }),
      separator,
      command("search", "搜索文件名", "magnifyingglass"), command("spotlight", "Spotlight 搜索…", "sparkle.magnifyingglass"),
    ], "Edit"),
    group("显示", [
      browse("refresh", "刷新当前目录", "refresh", "", { key: "Meta+KeyR", icon: "arrow.clockwise" }),
      separator,
      ...views.map(([value, label, icon], order) => item(`view:${value}`, label, () => pane.setView(value),
        { disabled: fileActionsDisabled, checked: value === view, key: `Meta+Digit${order + 1}`, icon })),
      submenu("排序", [
        ...[["name", "名称"], ["size", "大小"], ["modified", "修改时间"], ["kind", "种类"]].map(([sort, label]) =>
          item(`sort:${sort}`, label, () => setSort({ sort }), { disabled: fileActionsDisabled, checked: sort === (display?.sort ?? "name") })),
        separator,
        item("descending", "降序", () => setSort({ descending: !display?.descending }), { disabled: fileActionsDisabled, checked: display?.descending }),
        item("group", "按种类分组", () => setSort({ group: display?.group === "kind" ? "none" : "kind" }), { disabled: fileActionsDisabled, checked: display?.group === "kind" }),
      ], "arrow.up.arrow.down"),
      item("folder-display", "文件夹显示设置…", () => openFolderDisplay(index, snapshot, display), { disabled: unavailable }),
      command("hidden", "显示隐藏项目", "eye.slash", false, true, snapshot?.showHidden),
      separator,
      item("sidebar", sidebar.hidden ? "显示侧栏" : "隐藏侧栏", () => sidebarToggle.click(), { disabled: sidebarToggle.disabled, icon: "sidebar.left" }),
      item("address-visible", addressVisible ? "隐藏地址栏" : "显示地址栏", () => visibilityButton.click(), { icon: "rectangle.topthird.inset.filled" }),
      item("address-settings", "地址栏设置…", () => preferencesButton.click(), { icon: "gearshape" }),
      submenu("预览位置", [["off", "关闭"], ["shared", "窗口底部"], ["shared-right", "窗口右侧"], ["pane", "各窗格底部"]].map(([value, title]) =>
        item(`preview:${value}`, title, () => setBrowse({ preview: value }), { checked: value === "off" ? inspectOff : browsePreferences.preview === value })), "sidebar.right"),
      item("status", browsePreferences.hideStatus ? "显示状态栏" : "隐藏状态栏", () => setBrowse({ hideStatus: !browsePreferences.hideStatus })),
      item("browse-settings", "浏览设置…", browseSettingsOpen, { icon: "gearshape" }),
      item("toolbar-settings", "自定义工具栏…", () => commandSettings.open("toolbar")),
      separator,
      native("进入全屏幕", "fullscreen", "Ctrl+Meta+KeyF", "arrow.up.left.and.arrow.down.right"),
    ]),
    group("前往", [
      browse("back", "后退", "back", "", { disabled: !snapshot?.canBack, key: "Meta+BracketLeft", icon: "chevron.left" }),
      browse("forward", "前进", "forward", "", { disabled: !snapshot?.canForward, key: "Meta+BracketRight", icon: "chevron.right" }),
      browse("parent", "上一级文件夹", "parent", "", { disabled: !snapshot?.canParent, key: "Meta+ArrowUp", icon: "chevron.up" }),
      browse("start", "返回窗格起始位置", "go", snapshot?.startingPath, { disabled: !snapshot?.startingPath, icon: "arrow.uturn.backward" }),
      separator,
      ...userLocations,
      item("system-trash", "打开系统废纸篓", () => api.OpenSystemTrash(), { disabled: !systemTrashAvailable, icon: "trash" }),
      submenu("目录书签", currentBookmarks.slice(0, 20).map(bookmark => command(`bookmark:${bookmark.path}`, bookmark.name, "folder", false, false))),
      submenu("最近访问位置", folders.map(folder => browse(`recent-folder:${folder.path}`, folder.name, "go", folder.path)), "clock"),
      separator,
      command("address", "前往路径…", "location"),
      command("bookmarks", "管理目录书签…", "bookmark"),
      command("servers", "服务器连接…", "network"),
    ]),
    group("快捷启动", [
      command("launch", "管理快捷启动…", "bolt"),
      ...quickLaunchItems.map(entry => command(`launch:${entry.name}`, entry.name, entry.type === "service" ? "gearshape" : "bolt")),
    ]),
    group("工作区", [
      command("workspaces", "管理工作区…", "square.grid.2x2"),
      item("workspace-save", "保存当前工作区…", () => { openLibrary("workspaces"); libraryForm.elements.workspaceName.focus(); },
        { disabled: notReady, key: "Meta+KeyS", icon: "square.and.arrow.down" }),
      submenu("恢复已保存的工作区", savedWorkspaceNames.map(name => command(`workspace:${name}`, name))),
      separator,
      item("workspace-new", "新建工作区标签页", () => changeWorkspaceTab("new"),
        { disabled: notReady || workspaceTabsState.titles.length >= 12, icon: "plus.rectangle" }),
      item("workspace-clone", "复制当前工作区到标签页", () => changeWorkspaceTab("clone"),
        { disabled: notReady || workspaceTabsState.titles.length >= 12 }),
      browse("tab-new", "新建窗格标签页", "new-tab", "", { key: "Meta+KeyT", icon: "plus" }),
      browse("tab-close", "关闭当前窗格标签页", "close-tab", String(snapshot?.activeTab),
        { disabled: tabCount < 2, key: "Meta+KeyW", inputs: true }),
    ]),
    group("工具", [
      command("sync", "比较文件夹…", "folder.badge.gearshape"),
      commandGroup("同步预置", "sync:"),
      separator,
      command("shelf", "暂存架", "tray"),
      command("floating-shelf", "独立暂存架", "tray.full"),
      command("recovery", "文件恢复记录…", "clock.arrow.circlepath"),
      command("colors", "文件着色规则…", "paintpalette"),
      separator,
      item("command-settings", "命令设置…", () => commandSettings.open(), { icon: "gearshape" }),
      submenu("更多命令", [
        commandGroup("书签分组", "bookmark-group:"),
        commandGroup("新建文件模板", "template:"),
        commandGroup("快速重命名预置", "rename-preset:"),
        command("file-panel"),
        command("desktop-toggle"),
      ].filter(Boolean), "ellipsis.circle"),
    ]),
    group("窗口", [
      item("new-window", "新建窗口", () => api.OpenWorkspaceWindow(false), { disabled: notReady, key: "Meta+KeyN", icon: "macwindow.badge.plus" }),
      item("clone-window", "复制当前工作区到新窗口", () => Promise.all([focusPending, sidebarPending]).then(() => api.OpenWorkspaceWindow(true)), { disabled: notReady }),
      submenu("窗格布局", layouts, "rectangle.split.2x1"),
      submenu("切换窗格", paneNames.map((name, target) => item(`pane:${target}`, name, () => { panes[target].activate(); panes[target].focusListing(); },
        { checked: target === index, disabled: notReady }))),
      separator,
      item("tab-previous", "上一个窗格标签页", () => tabAction(-1), { disabled: notReady || tabCount < 2 }),
      item("tab-next", "下一个窗格标签页", () => tabAction(1), { disabled: notReady || tabCount < 2 }),
      submenu("工作区标签页", workspaceTabsState.titles.map((title, target) => item(`workspace-tab:${target}`, title,
        () => changeWorkspaceTab("select", String(target)), { disabled: notReady, checked: target === workspaceTabsState.active }))),
      item("workspace-close", "关闭当前工作区标签页", () => changeWorkspaceTab("close", String(workspaceTabsState.active)),
        { disabled: notReady || workspaceTabsState.titles.length < 2, key: tabCount < 2 ? "Meta+KeyW" : undefined, inputs: true }),
      separator,
      native("最小化", "performMiniaturize:", "Meta+KeyM", "minus"), native("缩放", "performZoom:"),
      native("关闭窗口", "performClose:", modal ? undefined : closeWindowKey), native("全部前置", "arrangeInFront:"),
    ], "Window"),
    group("帮助", [
      command("check-updates", "检查更新…", "arrow.clockwise"),
      command("feedback", "意见反馈…", "bubble.left"),
      native("XFolder 使用指南", "guide", undefined, "book"),
      item("keys", "键盘快捷键…", () => commandSettings.open("keys"), { icon: "keyboard" }),
    ], "Help"),
  ];
  groups[0].settings = settings;
  return groups;
}
