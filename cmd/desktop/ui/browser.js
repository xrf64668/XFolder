"use strict";

if (navigator.userAgent.includes("Macintosh")) {
  document.documentElement.dataset.platform = "darwin";
  let preferenceChanged = false;
  const updateDisplayAccessibility = options => {
    document.documentElement.dataset.reduceMotion = String(options.reduceMotion);
    document.documentElement.toggleAttribute("data-reduce-transparency", options.reduceTransparency);
  };
  window.runtime.EventsOn("xfolder:display-accessibility", options => {
    preferenceChanged = true;
    updateDisplayAccessibility(options);
  });
  window.go.main.Browser.WatchMacDisplayAccessibility().then(options => {
    if (!preferenceChanged) updateDisplayAccessibility(options);
  });
}

const template = document.querySelector("#pane-template");
document.querySelector(".topbar").addEventListener("dblclick", event => {
  if (document.documentElement.dataset.platform !== "darwin" || event.button !== 0 ||
    event.target.closest("button, a, input, select, textarea, summary")) return;
  window.go.main.Browser.ToggleMacWindowFill();
});
const workspace = document.querySelector("#workspace");
const paneGrid = document.querySelector("#pane-grid");
const layoutChooser = document.querySelector("#workspace-layout");
const commands = document.querySelector(".commands");
const commandTarget = document.querySelector("#command-target");
const commandButtons = [...commands.querySelectorAll("[data-operation]")];
const stateWarning = document.querySelector("#state-warning");
const workspaceInspector = document.querySelector("#workspace-inspector");
const terminalPanel = bindTerminalPanel(() => ({ index: activePane, snapshot: panes[activePane].getState().snapshot }),
  (index, message) => panes[index].status(message, true));
const sharedPreview = createFilePreview(workspaceInspector);
bindPreviewDivider(document.querySelector("#preview-divider"), workspaceInspector);
const dateFormat = new Intl.DateTimeFormat("zh-CN", { dateStyle: "short", timeStyle: "short" });
const sizeFormat = new Intl.NumberFormat("zh-CN", { maximumFractionDigits: 1 });
// Hints avoid bridge calls for untouched rows. Only Go can validate a total.
const folderSizeHints = new Set();
const folderSizeLabels = new WeakMap();
function sizeKey(view, row) {
  return JSON.stringify([view.path, view.entries[row].name]);
}
function rememberSize(view, row) {
  const key = sizeKey(view, row);
  folderSizeHints.delete(key);
  folderSizeHints.add(key);
  if (folderSizeHints.size > 256) folderSizeHints.delete(folderSizeHints.values().next().value);
}
const folderSizeProgress = new Map();
window.runtime.EventsOn("xfolder:folder-size", (pane, revision, row, bytes) => {
  folderSizeProgress.get(`${pane}/${revision}/${row}`)?.(bytes);
});
const layoutPaneNames = {
  auto: ["左窗格", "右窗格"],
  single: ["窗格"],
  "two-columns": ["左窗格", "右窗格"],
  "two-rows": ["上窗格", "下窗格"],
  "left-split": ["左窗格", "右上窗格", "右下窗格"],
  "right-split": ["左上窗格", "左下窗格", "右窗格"],
  "top-split": ["上窗格", "左下窗格", "右下窗格"],
  "bottom-split": ["左上窗格", "右上窗格", "下窗格"],
  "three-columns": ["左窗格", "中间窗格", "右窗格"],
  "three-rows": ["上窗格", "中间窗格", "下窗格"],
  grid: ["左上窗格", "右上窗格", "左下窗格", "右下窗格"],
  "four-columns": ["第 1 列", "第 2 列", "第 3 列", "第 4 列"],
  "four-rows": ["第 1 行", "第 2 行", "第 3 行", "第 4 行"],
};
const panes = [];
let paneNames = layoutPaneNames.auto;
let activePane = 0;
let layoutBusy = false;
let focusPending = Promise.resolve();
let sidebarPending = Promise.resolve();
let addressPreferences = {};
let addressLoaded = false;
let homeDirectory = "";
let systemTrashAvailable = false;
let desktopMenuSignature;
let addressVisible = true;
let browsePreferences = { preview: "off" };
let browseOverridesPending = Promise.resolve();
let savedWorkspaceNames = [];
let folderDisplays = new Map();
let draggedEntry;
let fileDragSequence = 0;
let renameClick;
let sidebarBookmarks;
const sidebarRename = document.querySelector("#sidebar-rename");
const rightSidebar = document.querySelector("#right-sidebar");
const rightGroup = name => rightSidebar.querySelector(`[data-mirror="${name}"]`);
let commandSettings;
let desktopChrome;
let menuBarState = "";
let macDesktopState = "";
let fileColors = {};
let currentBookmarks = [];
let bookmarkGroups = [];
let recentRequest = 0;
let recentItems = {};
let workspaceTabsState = { active: 0, titles: [] };
let localMenuLocations = [];
let finderRequest = 0;
let finderActivityState = "";

function windowsKeys() {
  return browsePreferences.windowsKeys || document.documentElement.dataset.platform === "windows";
}

const windowsNavigationKeys = new Map([
  ["ArrowLeft", "back"], ["ArrowRight", "forward"], ["ArrowUp", "parent"],
]);

function formatSize(bytes) {
  const units = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"];
  let unit = 0;
  while (bytes >= 1024 && unit < units.length - 1) {
    bytes /= 1024;
    unit++;
  }
  return `${sizeFormat.format(bytes)} ${units[unit]}`;
}

function folderName(path) {
  const windowsPath = /^[a-z]:[\\/]|^\\\\/i.test(path);
  const normalized = windowsPath ? path.replaceAll("\\", "/") : path;
  const withoutTrailingSlash = normalized.replace(/\/+$/, "");
  return withoutTrailingSlash.slice(withoutTrailingSlash.lastIndexOf("/") + 1) || path;
}

const fileKinds = new Map(Object.entries({
  code: "c cc cpp cs css go h hpp htm html java js json jsx kt lua m mdx php py rb rs sh sql swift toml ts tsx vue xhtml xml yaml yml",
  document: "csv doc docx epub markdown md mdown mermaid mkd mkdn mkdown mdwn mmd numbers odf ods odt pages pdf ppt pptx rtf tex tsv txt xls xlsx",
  media: "aac aiff avi avif bmp flac gif heic jpeg jpg m4a m4b m4r mkv mov mp3 mp4 oga ogg ogv opus png svg svgz tiff wav webm webp",
}).flatMap(([kind, extensions]) => extensions.split(" ").map(extension => [extension, kind])));

function fileKind(name, directory) {
  if (directory) return "folder";
  if (archiveSuffix.test(name)) return "archive";
  const dot = name.lastIndexOf(".");
  const extension = dot >= 0 ? name.slice(dot + 1).toLowerCase() : "";
  return fileKinds.get(extension) ?? "system";
}

function transferTargets(source) {
  return paneNames.flatMap((_, index) => {
    const state = panes[index].getState();
    return index !== source && state.snapshot && !state.snapshot.missingPath ? [index] : [];
  });
}

function paneNavigationBusy() {
  return panes.slice(0, paneNames.length).some(pane => pane.getState().busy);
}

function isSlowRenameClick(event, row, wasSelected) {
  const previous = renameClick;
  renameClick = undefined;
  if (event.detail !== 1 || event.shiftKey || event.metaKey || event.ctrlKey || event.altKey) return false;
  const elapsed = event.timeStamp - previous?.time;
  if (wasSelected && previous?.row === row && elapsed >= 350 && elapsed <= 2000
      && event.target.closest(".file-name-label")) return true;
  renameClick = { row, time: event.timeStamp };
  return false;
}

function paneItemPath(path, parts) {
  if (!parts.length) return path;
  const separator = document.documentElement.dataset.platform === "windows" ? "\\" : "/";
  const root = path.endsWith(separator) ? path.slice(0, -1) : path;
  return [root, ...parts].join(separator);
}

function updateCommands() {
  const source = panes[activePane]?.getState();
  if (!source) return;
  const shared = browsePreferences.preview === "shared" || browsePreferences.preview === "shared-right";
  sharedPreview.update(shared && source.showInspector, source.previewSelection,
    browsePreferences.preview === "shared-right");
  const targets = transferTargets(activePane);
  const busy = layoutBusy || paneNavigationBusy();
  layoutChooser.disabled = busy || !source.snapshot;
  commandTarget.textContent = paneNames[activePane];
  sidebarBookmarks?.current();
  renderSidebarStart();
  [sidebarRename, rightGroup("rename")].forEach((section, side) => {
    const state = panes[sidebarPane(side)].getState();
    section.querySelectorAll("button").forEach(button => { button.disabled = !canRenameSelection(state); });
  });
  commandSettings?.renderToolbar();
  if (document.documentElement.dataset.platform === "darwin") {
    const menuTitle = browsePreferences.menuBarFolder && source.snapshot ? folderName(source.snapshot.path) : "XFolder";
    const next = String(Boolean(browsePreferences.menuBar)) + menuTitle;
    if (menuBarState !== next) {
      menuBarState = next;
      window.go.main.Browser.UpdateMenuBar(Boolean(browsePreferences.menuBar), menuTitle).catch(() => {});
    }
    const activity = browsePreferences.finderActivity ? source.snapshot?.path ?? "" : "disabled";
    if (activity !== finderActivityState) {
      finderActivityState = activity;
      window.go.main.Browser.UpdateFinderActivity(Boolean(browsePreferences.finderActivity), activePane, source.snapshot?.revision ?? 0)
        .catch(error => {
          if (finderActivityState === activity) finderActivityState = undefined;
          if (browsePreferences.finderActivity) showStateError(String(error?.message ?? error));
        });
    }
  }
  const expanded = Boolean(source.previewSelection?.parts.length);
  for (const button of commandButtons) {
    const { operation } = button.dataset;
    const transfer = operation === "copy" || operation === "move";
    button.disabled = !source.snapshot || busy || source.searching || Boolean(source.snapshot.missingPath)
      || (transfer && ((!source.rows.length && !expanded) || !targets.length))
      || (operation === "rename" && source.rows.length !== 1 && !expanded);
    if (transfer) {
      const [target] = targets;
      button.querySelector(".command-label").textContent = `${operation === "copy" ? "复制" : "移动"}到${targets.length === 1 ? paneNames[target] : "窗格…"}`;
      const arrow = button.querySelector(".transfer-arrow");
      arrow.hidden = paneNames.length !== 2 || targets.length !== 1;
      arrow.textContent = target === 0 ? "←" : "→";
    }
  }
  if (desktopChrome) {
    desktopChrome.render({ preview: browsePreferences.preview, hiddenStatus: browsePreferences.hideStatus,
      disabled: layoutChooser.disabled, actions: desktopActions() });
    terminalPanel.updateAvailability();
    for (const button of document.querySelectorAll(".sidebar [data-location]")) {
      const side = button.closest("#right-sidebar") ? 1 : 0;
      const current = panes[sidebarPane(side)].getState().snapshot?.path;
      button.setAttribute("aria-current", String(current === button.title));
    }
  }
}

function showStateError(error) {
  stateWarning.textContent = error ? `工作区状态无法保存或读取：${error}` : "";
  stateWarning.hidden = !error;
}

function createPane(index) {
  const paneIndex = index;
  const element = template.content.firstElementChild.cloneNode(true);
  const listing = element.querySelector(".file-surface");
  const list = element.querySelector(".entries");
  const message = element.querySelector(".message");
  const side = element.querySelector(".pane-label");
  const heading = element.querySelector(".folder-title");
  const count = element.querySelector(".count");
  const sizeAction = element.querySelector(".selection-size-action");
  const footer = element.querySelector(".pane-footer");
  const displayButton = element.querySelector(".folder-display-button");
  const preview = createFilePreview(element.querySelector(".pane-inspector"));
  const tabs = element.querySelector(".tabs");
  const recovery = element.querySelector(".folder-recovery");
  const controls = Object.fromEntries(Array.from(element.querySelectorAll("[data-action]"), button => [button.dataset.action, button]));
  let snapshot;
  let busy = false;
  let selected = -1;
  let entryOrder = [];
  let entryRows = [];
  let ensureRow = index => entryRows[index];
  let listingVersion = 0;
  let iconObserver;
  let colorObserver;
  let display;
  let marked = new Set();
  let selectionAnchor = -1;
  let expandedSelection;
  let freeSpace;
  let selectedBytes = 0;
  let selectedFolders = [];
  let sizeGeneration = 0;
  let sizeJob;
  let folderSize;
  function reveal(found) {
    activate();
    setSnapshot(found.pane);
    showStateError(found.pane.stateError);
    if (found.selected >= 0 && ensureRow(found.selected)) selectRow(entryRows[found.selected]);
    else focusListing();
  }

  const onError = error => status(String(error?.message ?? error), true);
  async function openExpandedEntry(revision, parts) {
    if (busy || layoutBusy || element.hidden) return;
    activate();
    busy = true;
    updateCommands();
    try {
      const next = await window.go.main.Browser.OpenExpandedEntry(index, revision, parts);
      if (next) {
        setSnapshot(next);
        showStateError(next.stateError);
        focusListing();
      }
      if (browsePreferences.trackRecentFiles || browsePreferences.trackRecentFolders) refreshRecents();
    } catch (error) {
      onError(error);
    } finally {
      busy = false;
      updateCommands();
    }
  }
  const directoryTree = createDirectoryTree(index, {
    read: (revision, parts) => window.go.main.Browser.ExpandedDirectory(index, revision, parts),
    open: openExpandedEntry,
    click(event, entry, parts, button) {
      const wasSelected = expandedSelection?.button === button;
      const selection = selectExpandedEntry(entry, parts, button);
      if (selection && isSlowRenameClick(event, button, wasSelected && entry.hasInfo)) openOperation(index, "rename");
    },
    preview(entry, parts, button) {
      const selection = selectExpandedEntry(entry, parts, button);
      if (selection) openFullFilePreview(selection);
    },
    collapse(branch) {
      if (!expandedSelection || !branch.contains(expandedSelection.button)) return;
      clearExpandedSelection();
      updateBrowseContent();
      updateCommands();
    },
  });
  const address = createPaneAddress(element, index, navigate, {
    bookmarks: () => openLibrary("bookmarks"),
    items: () => commandButtons.map(button => ({
      text: button.textContent.trim(),
      disabled: button.disabled,
      run: () => openOperation(index, button.dataset.operation),
    })),
  });
  const fileView = createDesktopView(element, index, navigate, reveal, onError, setView);
  function setView(mode) {
    if (!display) return navigate("set-view", mode);
    runNavigation(async () => {
      const saved = await window.go.main.Browser.SaveFolderDisplay(index, snapshot.revision, { ...display, view: mode });
      applyFolderDisplay(saved, index);
      return snapshot;
    });
  }
  const search = createPaneSearch(element, index, () => snapshot, reveal, () => {
    updateCommands();
    updateFileView();
  });

  side.id = `pane-label-${index}`;
  heading.id = `pane-directory-${index}`;
  element.setAttribute("aria-labelledby", `${side.id} ${heading.id}`);
  element.hidden = true;
  paneGrid.append(element);

  function activate(persist = true) {
    if (element.hidden || (persist && layoutBusy)) return;
    const changed = activePane !== index;
    if (changed) renameClick = undefined;
    activePane = index;
    workspace.querySelector(".pane.active")?.classList.remove("active");
    element.classList.add("active");
    updateCommands();
    if (persist && changed) {
      const tab = snapshot?.tabId;
      focusPending = focusPending.then(async () => {
        if (activePane === index && snapshot?.tabId === tab) {
          showStateError(await window.go.main.Browser.Focus(index));
        }
      }).catch(error => showStateError(String(error)));
    }
  }

  function status(text, error = false, details = text) {
    message.textContent = text;
    message.title = details;
    message.classList.toggle("error", error);
    footer.hidden = Boolean(browsePreferences.hideStatus && !error);
  }

  function focusListing() {
    const row = list.hidden ? element.querySelector(".search-result") : expandedSelection?.button ?? list.querySelector(".entry[tabindex='0']");
    (row ?? listing).focus();
  }

  function updateCount() {
    const expandedEntry = expandedSelection?.entry;
    const selectedCount = marked.size + Number(Boolean(expandedEntry));
    const total = selectedBytes + (folderSize?.bytes ?? 0);
    const parts = sizeJob?.full ? [] : [`${snapshot.entries.length} 项`];
    if (selectedCount) parts.push(`已选 ${selectedCount} 项`);
    if (sizeJob?.full) {
      parts.unshift(total ? `已统计 ${formatSize(total)}` : "正在计算…");
    } else if (folderSize?.skipped) {
      parts.push(`≥ ${formatSize(total)}（跳过 ${folderSize.skipped} 个目录）`);
    } else if (folderSize || (selectedBytes && !selectedFolders.length)) {
      parts.push(formatSize(total));
    }
    if (!sizeJob?.full && freeSpace !== undefined) parts.push(`${formatSize(freeSpace)} 可用`);
    count.textContent = parts.join(" · ");
    sizeAction.hidden = browsePreferences.hideStatus || !selectedFolders.length || (sizeJob && !sizeJob.cacheOnly ? !sizeJob.full : Boolean(folderSize));
    sizeAction.textContent = sizeJob?.full ? "取消" : "计算大小";
    sizeAction.title = sizeJob?.full ? "停止统计所选目录" : "完整统计所选目录，文件较多时可能需要较长时间";
  }

  function stopSizeJob() {
    const job = sizeJob;
    if (!job) return;
    sizeJob = undefined;
    clearTimeout(job.timer);
    if (job.started && !job.cacheOnly) window.go.main.Browser.CancelFolderSizes(index, job.ticket).catch(() => {});
  }

  async function calculateSize(job) {
    if (sizeJob !== job) return;
    job.started = true;
    try {
      const api = window.go.main.Browser;
      const result = job.cacheOnly
        ? await api.CachedFolderSizes(index, snapshot.revision, selectedFolders)
        : await api.FolderSizes(index, snapshot.revision, selectedFolders, job.ticket, job.full);
      if (sizeJob !== job) return;
      folderSize = result.limited ? undefined : result;
      if (folderSize && !result.skipped) {
        for (const row of selectedFolders) rememberSize(snapshot, row);
      }
      if (selectedFolders.length === 1) {
        const row = selectedFolders[0];
        if (!folderSize || result.skipped) folderSizeHints.delete(sizeKey(snapshot, row));
        folderSizeLabels.get(snapshot.entries[row])?.(folderSize);
      }
      if (result.skipped) count.title = `已跳过 ${result.skipped} 个无法读取的目录，显示的是大小下限`;
    } catch (error) {
      if (sizeJob !== job) return;
      folderSize = undefined;
      count.title = String(error?.message ?? error);
      if (job.full) onError(error);
    } finally {
      if (sizeJob === job) {
        sizeJob = undefined;
        updateCount();
      }
    }
  }

  window.runtime.EventsOn("xfolder:selection-size", (pane, ticket, bytes) => {
    if (pane !== index || !sizeJob?.full || sizeJob.ticket !== ticket) return;
    folderSize = { bytes };
    updateCount();
  });
  sizeAction.addEventListener("click", () => {
    if (!selectedFolders.length) return;
    folderSize = undefined;
    count.title = "";
    if (sizeJob?.full) stopSizeJob();
    else {
      stopSizeJob();
      sizeJob = { ticket: ++sizeGeneration, full: true };
      calculateSize(sizeJob);
    }
    updateCount();
  });

  function previewRow() {
    return marked.has(selected) ? selected : marked.values().next().value ?? -1;
  }

  function currentPreviewSelection() {
    return expandedSelection ?? filePreviewSelection(index, snapshot, previewRow());
  }

  function showInspector() {
    const view = display?.view ?? snapshot?.viewMode;
    return !element.hidden && (search.active() || (view !== "gallery" &&
      (view !== "columns" || !isArchiveEntry(snapshot?.entries[previewRow()]))));
  }

  function updateBrowseContent() {
    preview.update(browsePreferences.preview === "pane" && showInspector(), currentPreviewSelection());
    if (!snapshot || element.hidden) return;
    stopSizeJob();
    folderSize = undefined;
    count.title = "";
    const expanded = expandedSelection?.entry;
    selectedBytes = expanded?.hasInfo && !expanded.directory ? expanded.size : 0;
    selectedFolders = [];
    for (const row of marked) {
      const entry = snapshot.entries[row];
      if (entry.directory && !entry.symlink) selectedFolders.push(row);
      else if (entry.hasInfo && !entry.directory) selectedBytes += entry.size;
    }
    const cacheOnly = !browsePreferences.folderSizes;
    // Session hints are empty after a restart. A selection can still have a
    // validated disk total even when automatic scanning is turned off.
    if (!browsePreferences.hideStatus && selectedFolders.length) {
      const job = { ticket: ++sizeGeneration, full: false, cacheOnly };
      sizeJob = job;
      job.timer = setTimeout(() => calculateSize(job), 300);
    }
    updateCount();
  }

  function configureBrowse() {
    count.hidden = Boolean(browsePreferences.hideStatus);
    footer.hidden = Boolean(browsePreferences.hideStatus && !message.classList.contains("error"));
    updateBrowseContent();
    if (!snapshot || element.hidden || browsePreferences.hideStatus) return;
    const revision = snapshot.revision;
    window.go.main.Browser.PaneSpace(index, revision).then(bytes => {
      if (snapshot?.revision !== revision) return;
      freeSpace = bytes;
      updateCount();
    }).catch(() => {});
  }

  function updateFileView() {
    fileView.update(snapshot && display ? { ...snapshot, viewMode: display.view } : snapshot, selected, search.active());
    preview.update(browsePreferences.preview === "pane" && showInspector(), currentPreviewSelection());
  }

  function observeNativeIcons() {
    iconObserver?.disconnect();
    if (element.hidden || !snapshot?.entries.length) return;
    const revision = snapshot.revision;
    iconObserver = new IntersectionObserver((records, observer) => {
      if (snapshot?.revision !== revision) return;
      const observed = records.filter(record => record.isIntersecting);
      const rows = observed.map(record => {
        observer.unobserve(record.target);
        return Number(record.target.dataset.index);
      });
      for (let start = 0; start < rows.length; start += 100) {
        window.go.main.Browser.ItemIcons(index, revision, rows.slice(start, start + 100)).then(icons => {
          if (snapshot?.revision !== revision) return;
          for (const [row, source] of Object.entries(icons ?? {})) {
            const icon = entryRows[Number(row)]?.querySelector(".entry-icon");
            if (!icon) continue;
            const image = document.createElement("img");
            image.className = "entry-icon custom-entry-icon";
            image.alt = "";
            image.src = source;
            icon.replaceWith(image);
          }
        }).catch(() => {});
      }
    }, { root: listing });
    entryRows.forEach(row => iconObserver.observe(row));
  }

  function observeColorDetails() {
    colorObserver?.disconnect();
    if (!fileColors.enabled || element.hidden || !snapshot?.entries.length) return;
    const revision = snapshot.revision;
    const preferences = fileColors;
    const pending = [];
    let reading = false;
    const observer = new IntersectionObserver(records => {
      for (const record of records) {
        if (!record.isIntersecting) continue;
        observer.unobserve(record.target);
        const row = Number(record.target.dataset.index);
        const entry = snapshot.entries[row];
        if (!entry || snapshot.revision !== revision) continue;
        const kind = fileKind(entry.name, entry.directory);
        const request = colorMetadataRequest(entry, kind, preferences);
        if (request) pending.push({ row, entry, kind, request, button: record.target });
      }
      if (pending.length && !reading) readVisibleDetails();
    }, { root: listing });
    colorObserver = observer;
    entryRows.forEach(row => observer.observe(row));

    async function readVisibleDetails() {
      reading = true;
      try {
        for (const item of pending) {
          if (element.hidden || colorObserver !== observer || snapshot.revision !== revision) break;
          const details = await window.go.main.Browser.FileColorDetails(index, revision, item.row, item.request).catch(() => null);
          if (details && item.button.isConnected && colorObserver === observer) {
            applyEntryColors(item.button, fileColorsFor(item.entry, item.kind, preferences, details));
          }
        }
      } finally {
        pending.length = 0;
        reading = false;
      }
    }
  }

  function applyEntryColors(row, colors) {
    if (colors.text) row.style.setProperty("--rule-text", colors.text);
    else row.style.removeProperty("--rule-text");
    if (colors.background) row.style.setProperty("--rule-background", colors.background);
    else row.style.removeProperty("--rule-background");
  }

  function createFolderSizeButton(view, entry, row, current) {
    const overlay = document.createElement("div");
    overlay.className = "folder-size-overlay";
    const button = document.createElement("button");
    button.type = "button";
    button.className = "folder-size-button entry-detail size-column";
    const key = sizeKey(view, row);
    let calculating = false;
    function show(result) {
      const size = result ? (result.skipped ? "≥ " : "") + formatSize(result.bytes) : "";
      button.textContent = size || "—";
      const note = result?.skipped ? ` · 已跳过 ${result.skipped} 个无法读取的目录` : "";
      button.title = size ? `${entry.name} · ${size}${note} · 点击更新` : "计算目录大小";
      button.setAttribute("aria-label", size ? `${entry.name} 大小 ${size}${note}，点击更新` : `计算 ${entry.name} 的大小`);
    }
    show();
    let pending = folderSizeHints.has(key);
    folderSizeLabels.set(entry, result => {
      pending = false;
      if (current() && !calculating) show(result);
    });
    if (pending) {
      window.go.main.Browser.CachedFolderSizes(index, view.revision, [row]).then(result => {
        if (!pending || !current()) return;
        if (result.limited) folderSizeHints.delete(key);
        else show(result);
      }).catch(() => {});
    }
    button.addEventListener("click", async () => {
      if (calculating || !current()) return;
      pending = false;
      calculating = true;
      button.setAttribute("aria-busy", "true");
      button.textContent = "排队中";
      button.title = "等待计算目录大小";
      const job = `${paneIndex}/${view.revision}/${row}`;
      const updateProgress = bytes => {
        if (!current()) return;
        button.textContent = bytes ? `≥ ${formatSize(bytes)}` : "计算中";
        button.title = `正在计算 ${entry.name}，已统计 ${formatSize(bytes)}`;
      };
      folderSizeProgress.set(job, updateProgress);
      try {
        const size = await window.go.main.Browser.FolderSize(index, view.revision, row);
        if (size.skipped) folderSizeHints.delete(key);
        else rememberSize(view, row);
        if (current()) {
          show(size);
          if (selectedFolders.length === 1 && selectedFolders[0] === row && !sizeJob) {
            folderSize = size;
            updateCount();
          }
        }
      } catch (error) {
        if (current()) {
          show();
          button.title = String(error?.message ?? error);
          onError(error);
        }
      } finally {
        if (folderSizeProgress.get(job) === updateProgress) folderSizeProgress.delete(job);
        calculating = false;
        button.removeAttribute("aria-busy");
      }
    });
    overlay.append(button);
    return overlay;
  }

  function setSnapshot(next) {
    const listingTicket = ++listingVersion;
    clearExpandedSelection();
    const previous = snapshot;
    const samePath = snapshot?.path === next.path && snapshot.tabId === next.tabId;
    if (!samePath || snapshot.showHidden !== next.showHidden) directoryTree.clear();
    const name = samePath ? snapshot.entries[selected]?.name : null;
    const markedNames = new Set(samePath ? [...marked].map(index => snapshot.entries[index].name) : []);
    const anchorName = samePath ? snapshot.entries[selectionAnchor]?.name : null;
    const offset = samePath ? listing.scrollTop : 0;
    if (snapshot?.path !== next.path) freeSpace = undefined;
    snapshot = next;
    display = snapshot.missingPath ? undefined : folderDisplays.get(snapshot.path);
    displayButton.disabled = Boolean(snapshot.missingPath);
    displayButton.title = display ? "当前文件夹已保存显示设置" : "保存当前文件夹的显示设置";
    element.classList.toggle("folder-hide-size", Boolean(display?.hideSize));
    element.classList.toggle("folder-hide-modified", Boolean(display?.hideModified));
    element.classList.toggle("folder-show-mode", Boolean(display?.showMode));
    element.classList.toggle("folder-hide-mode", Boolean(display?.hideMode));
    selected = snapshot.entries.findIndex(entry => entry.name === name);
    marked = new Set(snapshot.entries.flatMap((entry, index) => markedNames.has(entry.name) ? [index] : []));
    selectionAnchor = snapshot.entries.findIndex(entry => entry.name === anchorName);
    heading.textContent = folderName(snapshot.path);
    heading.title = snapshot.path;
    address.update(snapshot);
    controls.back.disabled = !snapshot.canBack;
    controls.forward.disabled = !snapshot.canForward;
    controls.parent.disabled = !snapshot.canParent;
    controls["toggle-hidden"].setAttribute("aria-pressed", String(snapshot.showHidden));
    recovery.hidden = !snapshot.missingPath;
    const recoveryLabel = recovery.querySelector("span");
    recoveryLabel.textContent = snapshot.missingPath ? `原目录不可用 · ${folderName(snapshot.missingPath)}` : "";
    recoveryLabel.title = snapshot.missingPath;
    renderTabs();
    const ordered = orderFolderEntries(snapshot.entries, display);
    entryOrder = ordered.map(item => item.index);
    entryRows = [];
    let group;
    let rendered = 0;
    const batchSize = 180;
    function appendRows(end) {
      const rows = document.createDocumentFragment();
      const buttons = [];
      for (; rendered < Math.min(end, ordered.length); rendered++) {
        const { entry, index, kind } = ordered[rendered];
        if (display?.group === "kind" && group !== kind) {
          group = kind;
          const label = document.createElement("li");
          label.className = "file-group";
          label.textContent = displayKinds[kind];
          rows.append(label);
        }
        const item = document.createElement("li");
        const row = document.createElement("button");
        const cell = document.createElement("span");
        const icon = document.createElement("span");
        const name = document.createElement("span");
        const size = document.createElement("span");
        const modified = document.createElement("span");
        const permissions = document.createElement("span");
        row.type = "button";
        row.className = "entry";
        row.draggable = !snapshot.missingPath && entry.hasInfo;
        row.tabIndex = index === (selected >= 0 ? selected : entryOrder[0]) ? 0 : -1;
        entryRows[index] = row;
        row.setAttribute("aria-pressed", String(marked.has(index)));
        row.dataset.index = index;
        applyEntryColors(row, fileColorsFor(entry, kind, fileColors));
        cell.className = "entry-name";
        icon.className = "entry-icon";
        icon.classList.add(kind);
        icon.classList.toggle("link", entry.symlink);
        icon.setAttribute("aria-hidden", "true");
        name.className = "file-name-label";
        name.textContent = entry.name;
        name.title = entry.name;
        cell.append(icon, name);
        size.className = "entry-detail size-column";
        modified.className = "entry-detail modified-column";
        size.textContent = entry.directory || !entry.hasInfo ? "—" : formatSize(entry.size);
        modified.textContent = entry.hasInfo ? dateFormat.format(new Date(entry.modified)) : "—";
        permissions.className = "entry-detail posix-mode";
        permissions.textContent = entry.mode || "—";
        row.append(cell, size, modified, permissions);
        item.append(row);
        if (!snapshot.missingPath && isArchiveEntry(entry)) {
          attachArchiveDisclosure(item, paneIndex, snapshot, index);
        } else if (!snapshot.missingPath && entry.directory && !entry.symlink && (display?.view || snapshot.viewMode || "list") === "list") {
          directoryTree.attach(item, [entry.name], snapshot.revision, () => listingVersion === listingTicket);
          if (entry.hasInfo) {
            size.textContent = "";
            row.after(createFolderSizeButton(snapshot, entry, index, () => listingVersion === listingTicket));
          }
        }
        rows.append(item);
        buttons.push(row);
      }
      list.append(rows);
      if (!element.hidden) {
        for (const button of buttons) {
          iconObserver?.observe(button);
          colorObserver?.observe(button);
        }
      }
    }
    list.replaceChildren();
    iconObserver?.disconnect();
    colorObserver?.disconnect();
    iconObserver = colorObserver = undefined;
    appendRows(Math.max(batchSize, entryOrder.indexOf(selected) + 1, Math.ceil(offset / 26) + batchSize));
    observeNativeIcons();
    observeColorDetails();
    ensureRow = row => {
      if (row !== undefined && !entryRows[row]) appendRows(entryOrder.indexOf(row) + 1);
      return entryRows[row];
    };
    function continueListing() {
      if (listingTicket !== listingVersion || rendered === ordered.length) return;
      appendRows(rendered + batchSize);
      if (rendered < ordered.length) requestAnimationFrame(continueListing);
    }
    if (rendered < ordered.length) requestAnimationFrame(continueListing);
    listing.scrollTop = offset;
    element.querySelector(".empty").hidden = snapshot.entries.length > 0;
    search.updated(previous, next);
    updateFileView();
    configureBrowse();
    updateCommands();
  }

  function renderTabs() {
    const items = snapshot.tabs.map((tab, index) => {
      const wrapper = document.createElement("div");
      const open = document.createElement("button");
      const close = document.createElement("button");
      const selected = index === snapshot.activeTab;
      wrapper.className = "tab";
      wrapper.classList.toggle("active", selected);
      wrapper.setAttribute("role", "presentation");
      open.type = close.type = "button";
      open.setAttribute("role", "tab");
      open.setAttribute("aria-selected", String(selected));
      open.tabIndex = selected ? 0 : -1;
      open.title = tab.path;
      open.textContent = `${tab.unavailable ? "! " : ""}${folderName(tab.path)}`;
      open.dataset.tab = "select";
      open.dataset.index = index;
      close.className = "tab-close";
      close.textContent = "×";
      close.setAttribute("aria-label", `关闭 ${folderName(tab.path)} 标签页`);
      close.dataset.tab = "close";
      close.dataset.index = index;
      close.hidden = snapshot.tabs.length === 1;
      wrapper.append(open, close);
      return wrapper;
    });
    tabs.replaceChildren(...items);
    const active = tabs.querySelector(".active");
    if (active) {
      const left = active.offsetLeft - tabs.offsetLeft;
      if (left < tabs.scrollLeft) tabs.scrollLeft = left;
      else if (left + active.offsetWidth > tabs.scrollLeft + tabs.clientWidth) tabs.scrollLeft = left + active.offsetWidth - tabs.clientWidth;
    }
  }

  function navigate(action, value = "", focusList = false) {
    return runNavigation(() => window.go.main.Browser.Navigate(index, action, value), focusList);
  }

  async function runNavigation(run, focusList) {
    if (busy || layoutBusy || element.hidden) return false;
    busy = true;
    updateCommands();
    element.setAttribute("aria-busy", "true");
    status("");
    try {
      const next = await run();
      setSnapshot(next);
      showStateError(next.stateError);
      if (browsePreferences.trackRecentFolders) refreshRecents();
      if (focusList) focusListing();
      return true;
    } catch (error) {
      status(String(error?.message ?? error), true);
      return false;
    } finally {
      busy = false;
      updateCommands();
      element.removeAttribute("aria-busy");
    }
  }

  function clearExpandedSelection() {
    expandedSelection?.button.setAttribute("aria-pressed", "false");
    expandedSelection = undefined;
  }

  function selectExpandedEntry(entry, parts, button) {
    if (!snapshot || element.hidden || layoutBusy) return;
    activate();
    clearExpandedSelection();
    for (const row of marked) entryRows[row]?.setAttribute("aria-pressed", "false");
    marked.clear();
    selected = selectionAnchor = -1;
    button.setAttribute("aria-pressed", "true");
    expandedSelection = { pane: index, snapshot, row: -1, entry, parts, button };
    updateBrowseContent();
    updateCommands();
    return expandedSelection;
  }

  function selectRow(row, mode = "single") {
    clearExpandedSelection();
    const index = Number(row.dataset.index);
    const before = new Set(marked);
    if (mode === "range") {
      const anchor = selectionAnchor >= 0 ? selectionAnchor : selected >= 0 ? selected : entryOrder[0];
      const start = entryOrder.indexOf(anchor);
      const end = entryOrder.indexOf(index);
      marked = new Set(entryOrder.slice(Math.min(start, end), Math.max(start, end) + 1));
      selectionAnchor = anchor;
    } else if (mode === "toggle") {
      if (marked.has(index)) marked.delete(index);
      else marked.add(index);
      selectionAnchor = index;
    } else if (mode === "all") {
      marked = new Set(snapshot.entries.map((_, index) => index));
      selectionAnchor = index;
    } else if (mode === "invert") {
      marked = new Set(entryOrder.filter(index => !before.has(index)));
      selectionAnchor = index;
    } else {
      marked = new Set([index]);
      selectionAnchor = index;
    }
    const previous = list.querySelector("[tabindex='0']");
    if (previous) previous.tabIndex = -1;
    for (const rowIndex of new Set([...before, ...marked])) {
      if (before.has(rowIndex) !== marked.has(rowIndex)) {
        entryRows[rowIndex]?.setAttribute("aria-pressed", String(marked.has(rowIndex)));
      }
    }
    row.tabIndex = 0;
    selected = index;
    updateBrowseContent();
    row.focus();
    updateCommands();
    updateFileView();
  }

  function enterRow(row) {
    openEntry(Number(row.dataset.index));
  }

  function openEntry(indexInPane) {
    const entry = snapshot.entries[indexInPane];
    if (entry.directory) navigate("enter", entry.name, true);
    else if (isArchiveEntry(entry)) openArchive(index, snapshot, [indexInPane], true);
    else window.go.main.Browser.OpenSelected(index, snapshot.revision, indexInPane)
      .then(() => { if (browsePreferences.trackRecentFiles) refreshRecents(); }).catch(onError);
  }

  element.addEventListener("focusin", () => activate());
  element.addEventListener("pointerdown", () => activate());
  element.addEventListener("click", event => {
    const tab = event.target.closest("[data-tab]");
    if (tab && snapshot) {
      activate();
      navigate(`${tab.dataset.tab}-tab`, tab.dataset.index ?? "").then(() => tabs.querySelector("[aria-selected='true']")?.focus());
    }
    const action = event.target.closest("[data-action]")?.dataset.action;
    if (action) {
      activate();
      if (action === "toggle-hidden") togglePaneHidden(index);
      else navigate(action);
    }
    if (event.target.closest(".directory-tree-entry")) return;
    const row = event.target.closest(".entry");
    if (row) {
      const wasSelected = marked.size === 1 && marked.has(Number(row.dataset.index));
      selectRow(row, event.shiftKey ? "range" : event.metaKey || event.ctrlKey ? "toggle" : "single");
      if (isSlowRenameClick(event, row, wasSelected)) openOperation(index, "rename");
      return;
    }
    renameClick = undefined;
    if (listing.contains(event.target) && !event.target.closest("button, a, input, select, textarea")) listing.focus();
  });
  tabs.addEventListener("keydown", event => {
    if (!snapshot || !event.target.matches("[role='tab']")) return;
    const direction = event.key === "ArrowLeft" ? -1 : event.key === "ArrowRight" ? 1 : 0;
    if (!direction) return;
    event.preventDefault();
    const next = (snapshot.activeTab + direction + snapshot.tabs.length) % snapshot.tabs.length;
    navigate("select-tab", String(next)).then(() => tabs.querySelector("[aria-selected='true']")?.focus());
  });
  list.addEventListener("dblclick", event => {
    renameClick = undefined;
    const row = event.target.closest(".entry");
    if (row) enterRow(row);
  });
  listing.addEventListener("dblclick", event => {
    if (browsePreferences.doubleClickParent && !event.target.closest("button, a, input, select, textarea, .columns, .archive-inline, .directory-branch")) {
      navigate("parent", "", true);
    }
  });
  list.addEventListener("dragstart", event => {
    renameClick = undefined;
    const row = event.target.closest(".entry[draggable='true'], .directory-tree-entry[draggable='true']");
    if (!row || busy) { event.preventDefault(); return; }
    const child = directoryTree.getRow(row);
    const rowIndex = child ? -1 : Number(row.dataset.index);
    const entry = child?.entry ?? snapshot.entries[rowIndex];
    const rows = child ? [] : marked.has(rowIndex) ? entryOrder.filter(index => marked.has(index)) : [rowIndex];
    if (child && !selectExpandedEntry(entry, child.parts, row)) { event.preventDefault(); return; }
    const source = { pane: index, revision: snapshot.revision, row: rowIndex, rows,
      directory: child ? entry.directory && !entry.symlink : rows.length === 1 && entry.directory };
    if (child) Object.assign(source, { entry, parts: child.parts });
    draggedEntry = source;
    if (event.isTrusted && rows.length <= 4096 && document.documentElement.dataset.platform === "darwin") {
      event.preventDefault();
      source.native = true;
      source.sequence = ++fileDragSequence;
      source.paths = child ? [paneItemPath(snapshot.path, child.parts)] : rows.map(row => paneItemPath(snapshot.path, [snapshot.entries[row].name]));
      const api = window.go.main.Browser;
      const start = child ? api.StartExpandedFileDrag(index, snapshot.revision, child.parts, source.sequence)
        : api.StartFileDrag(index, snapshot.revision, rows, source.sequence);
      start.then(started => {
        if (!started && draggedEntry === source) {
          finishFileDrag();
          status("拖放未启动，请重新拖动文件。", true);
        }
      }).catch(error => {
        if (draggedEntry === source) finishFileDrag();
        onError(error);
      });
      return;
    }
    event.dataTransfer.effectAllowed = "copyMove";
    event.dataTransfer.setData("application/x-xfolder-entry", "entry");
  });
  list.addEventListener("contextmenu", () => { renameClick = undefined; });
  list.addEventListener("keydown", event => {
    renameClick = undefined;
    if (event.defaultPrevented || (event.altKey && windowsKeys() && windowsNavigationKeys.has(event.key))) return;
    const row = event.target.closest(".entry");
    if (!row) return;
    if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "a") {
      event.preventDefault();
      selectRow(row, "all");
      return;
    }
    if (event.code === "Space" && (event.metaKey || event.ctrlKey)) {
      event.preventDefault();
      selectRow(row, "toggle");
      return;
    }
    if (event.code === "Space" && windowsKeys()) {
      event.preventDefault();
      selectRow(row, "toggle");
      return;
    }
    if (event.code === "Space" && document.documentElement.dataset.platform === "darwin") {
      event.preventDefault();
      if (!event.repeat) {
        previewSelectedItem(filePreviewSelection(index, snapshot, Number(row.dataset.index))).catch(onError);
      }
      return;
    }
    if (event.key === "Enter") {
      event.preventDefault();
      if (marked.size > 1 && !windowsKeys()) openBatchRename(index, snapshot, entryOrder.filter(index => marked.has(index)), browsePreferences.advancedRename);
      else { selectRow(row); enterRow(row); }
    }
    const forward = event.key === "ArrowDown" || (event.key === "ArrowRight" && ["icons", "gallery"].includes(fileView.mode()));
    const back = event.key === "ArrowUp" || (event.key === "ArrowLeft" && ["icons", "gallery"].includes(fileView.mode()));
    if (forward || back) {
      event.preventDefault();
      const next = ensureRow(entryOrder[entryOrder.indexOf(Number(row.dataset.index)) + (forward ? 1 : -1)]);
      if (next) selectRow(next, event.shiftKey ? "range" : "single");
    }
  });

  displayButton.addEventListener("click", () => openFolderDisplay(index, snapshot, display));
  return {
    activate, reveal, editAddress: address.edit, configureAddress: address.configure, navigate, status, setSnapshot, focusListing, openSearch: search.open,
    setHomeLocation(name, path) {
      controls.home.textContent = name || "主目录";
      controls.home.title = path || "前往主目录";
    },
    present(label) {
      element.hidden = label === undefined;
      if (element.hidden) {
        search.close();
        iconObserver?.disconnect();
        colorObserver?.disconnect();
        preview.update(false);
        stopSizeJob();
        return;
      }
      side.textContent = label;
      tabs.setAttribute("aria-label", `${label}标签页`);
      element.querySelector("[data-pane-position]").hidden = paneNames.length < 2;
    },
    openAddressDrop: source => runNavigation(() => source.parts?.length
      ? window.go.main.Browser.OpenExpandedAddressDrop(index, source.pane, source.revision, source.parts)
      : window.go.main.Browser.OpenAddressDrop(index, source.pane, source.revision, source.row), true),
    selectRow, configureBrowse,
    selectTreeRow(button) {
      const item = directoryTree.getRow(button);
      if (item) return selectExpandedEntry(item.entry, item.parts, button);
    },
    async revealTreeRow(revision, parts) {
      let found;
      const ok = await runNavigation(async () => {
        found = await window.go.main.Browser.RevealExpandedEntry(index, revision, parts);
        return found.pane;
      });
      if (!ok) return;
      if (found.selected >= 0 && ensureRow(found.selected)) selectRow(entryRows[found.selected]);
      return found;
    },
    openRow: enterRow, openEntry, openExpandedEntry, setView,
    selectEntries(mode) {
      const row = ensureRow(selected >= 0 ? selected : entryOrder[0]);
      if (row) selectRow(row, mode);
    },
    getState: () => ({ snapshot, selected, previewSelection: currentPreviewSelection(), showInspector: showInspector(), view: display?.view ?? snapshot?.viewMode ?? "list",
      rows: entryOrder.filter(index => marked.has(index)), busy, searching: search.active() }),
  };
}

panes.push(...Array.from({ length: 4 }, (_, index) => createPane(index)));
const paneDividers = bindPaneDividers(paneGrid, {
  blocked: () => layoutBusy || paneNavigationBusy() || Boolean(document.querySelector("dialog[open]:not(#servers[data-docked='true'])")),
  async save(layout, tracks) {
    try {
      showStateError(await window.go.main.Browser.SavePaneTracks(layout, tracks));
    } catch (error) {
      panes[activePane].status(String(error?.message ?? error), true);
    }
  },
});
updateCommands();

const dialog = document.querySelector("#file-operation");
const operationForm = dialog.querySelector("form");
const operationName = operationForm.elements.itemName;
const operationPane = operationForm.elements.targetPane;
const operationTemplate = operationForm.elements.fileTemplate;
const dropAction = operationForm.elements.dropAction;
const recoveryPath = operationForm.elements.recoveryPath;
const confirmOperation = dialog.querySelector(".operation-confirm");
const cancelOperation = dialog.querySelector(".operation-cancel");
const operationFeedback = dialog.querySelector(".operation-feedback");
const operationItem = dialog.querySelector(".operation-item");
const operationSourceLabel = dialog.querySelector(".operation-source-label");
const operationSource = dialog.querySelector(".operation-source");
const operationTarget = dialog.querySelector(".operation-target");
const operationLabels = {
  mkdir: ["新建文件夹", "已新建文件夹"],
  create: ["新建文件", "已新建文件"],
  rename: ["重命名", "已重命名"],
  copy: ["复制", "已复制"],
  move: ["移动", "已移动"],
  remove: ["移至恢复区", "已移至恢复区"],
  trash: ["移到废纸篓", "已移到废纸篓"],
};
let operation;
let operating = false;

const operationHeading = dialog.querySelector(".dialog-heading");
let operationDrag;

function centerOperationDialog() {
  operationDrag = undefined;
  dialog.removeAttribute("data-positioned");
  dialog.style.removeProperty("--operation-x");
  dialog.style.removeProperty("--operation-y");
}

operationHeading.addEventListener("pointerdown", event => {
  if (event.button !== 0 || !event.isPrimary || operationDrag) return;
  const bounds = dialog.getBoundingClientRect();
  // The opening scale changes the visible edges, but leaves the center fixed.
  const left = bounds.left + (bounds.width - dialog.offsetWidth) / 2;
  const top = bounds.top + (bounds.height - dialog.offsetHeight) / 2;
  operationHeading.setPointerCapture(event.pointerId);
  operationDrag = { pointer: event.pointerId, x: event.clientX - left, y: event.clientY - top };
});
operationHeading.addEventListener("pointermove", event => {
  if (operationDrag?.pointer !== event.pointerId) return;
  dialog.style.setProperty("--operation-x", `${event.clientX - operationDrag.x}px`);
  dialog.style.setProperty("--operation-y", `${event.clientY - operationDrag.y}px`);
  dialog.setAttribute("data-positioned", "");
});
for (const type of ["pointerup", "pointercancel", "lostpointercapture"]) {
  operationHeading.addEventListener(type, event => {
    if (operationDrag?.pointer === event.pointerId) operationDrag = undefined;
  });
}
operationHeading.addEventListener("dblclick", centerOperationDialog);

commands.addEventListener("click", event => {
  const button = event.target.closest("[data-operation]");
  if (button && !button.disabled) openOperation(activePane, button.dataset.operation);
});

function openOperation(index, action, { drop, dragged, paths = [], templateName = "", folderRow = null, targetPane } = {}) {
  const source = panes[index].getState();
  const transfer = action === "copy" || action === "move";
  const targets = drop ? [drop.pane] : transfer ? transferTargets(index).filter(target => targetPane === undefined || target === targetPane) : [];
  const target = panes[targets[0]]?.getState();
  if (layoutBusy || paneNavigationBusy() || (source.searching && !drop) || !source.snapshot || source.snapshot.missingPath
    || document.querySelector("dialog[open]:not(#servers[data-docked='true'])")) return;
  if (transfer && !target?.snapshot) return;
  const selected = source.previewSelection;
  let parts = dragged?.parts ?? [];
  if (!dragged && !paths.length && (action === "rename" || transfer)) parts = selected?.parts ?? [];
  const rows = dragged?.rows ?? (parts.length ? [] : source.rows);
  const row = rows[0] ?? -1;
  if (dragged && dragged.revision !== source.snapshot.revision) {
    panes[index].status("来源目录已变化，请重新拖放。", true);
    return;
  }
  const entry = parts.length ? (dragged?.entry ?? selected?.entry) : source.snapshot.entries[row];
  if (!entry && !paths.length && action !== "mkdir" && action !== "create") return;
  if (action === "rename" && !parts.length && rows.length !== 1) return;
  if (transfer && target.snapshot.missingPath) {
    panes[targets[0]].status("请先确认当前回退目录。", true);
    return;
  }
  const multiple = transfer || action === "remove" || action === "trash";
  operation = { action, pane: index, sourceRevision: source.snapshot.revision, targetRevision: target?.snapshot.revision ?? 0,
    row, folderRow, rows: multiple && !paths.length ? rows : [], parts, name: "", drop, paths };
  const needsName = action === "mkdir" || action === "rename" || action === "create";
  dialog.querySelector("h2").textContent = drop ? "拖放文件" : operationLabels[action][0];
  operationItem.textContent = paths.length ? paths.map(folderName).join("\n")
    : parts.length ? entry.name : rows.map(i => source.snapshot.entries[i].name).join("\n");
  operationItem.hidden = action === "mkdir" || action === "create";
  operationSourceLabel.textContent = needsName ? "位置" : "来源";
  const sourceParts = parts.length ? (needsName ? parts.slice(0, -1) : parts)
    : folderRow === null ? [] : [source.snapshot.entries[folderRow].name];
  operationSource.textContent = paths.length ? paths.join("\n") : paneItemPath(source.snapshot.path, sourceParts);
  operationTarget.textContent = drop?.path ?? target?.snapshot.path ?? "";
  operationTarget.parentElement.hidden = !transfer;
  const chooseTarget = !drop && targets.length > 1;
  operationPane.closest("label").hidden = !chooseTarget;
  operationPane.replaceChildren(...targets.map(targetIndex => new Option(paneNames[targetIndex], String(targetIndex))));
  operationPane.disabled = false;
  if (chooseTarget) {
    const placeholder = new Option("选择目标窗格", "", true, true);
    placeholder.disabled = true;
    operationPane.prepend(placeholder);
    operationPane.value = "";
    operationTarget.textContent = "";
  } else if (transfer && !drop) updateOperationPane();
  operationName.closest("label").hidden = !needsName;
  operationName.value = action === "rename" ? entry.name : "";
  operationName.disabled = false;
  operationName.required = needsName;
  operationTemplate.closest("label").hidden = action !== "create";
  operationTemplate.replaceChildren(new Option("空文件", ""));
  operationTemplate.disabled = false;
  if (action === "create") {
    const current = operation;
    window.go.main.Browser.FileTemplates().then(templates => {
      if (operation !== current || !dialog.open) return;
      for (const item of templates) {
        const option = new Option(item.name, item.name);
        option.dataset.suggestedName = item.suggestedName;
        operationTemplate.add(option);
      }
      if (templateName && templates.some(item => item.name === templateName)) {
        operationTemplate.value = templateName;
        operationTemplate.dispatchEvent(new Event("change"));
      }
    }).catch(error => {
      if (operation === current && dialog.open) feedback(String(error?.message ?? error), true);
    });
  }
  dropAction.closest("label").hidden = !drop;
  dropAction.value = action === "move" ? "move" : "copy";
  dropAction.disabled = false;
  recoveryPath.closest("label").hidden = true;
  operationFeedback.hidden = true;
  confirmOperation.disabled = chooseTarget;
  confirmOperation.hidden = false;
  confirmOperation.textContent = drop ? "确认" : operationLabels[action][0];
  cancelOperation.disabled = false;
  cancelOperation.textContent = "取消";
  renameClick = undefined;
  centerOperationDialog();
  dialog.showModal();
  if (needsName) {
    operationName.focus();
    operationName.select();
  } else if (chooseTarget) {
    operationPane.focus();
  } else {
    cancelOperation.focus();
  }
}

function updateOperationPane() {
  if (!operation || operationPane.value === "") return;
  const index = Number(operationPane.value);
  const { snapshot } = panes[index].getState();
  operation.targetPane = index;
  operation.targetRevision = snapshot.revision;
  operationTarget.textContent = snapshot.path;
  confirmOperation.disabled = false;
}
operationPane.addEventListener("change", updateOperationPane);
operationTemplate.addEventListener("change", () => {
  const name = operationTemplate.selectedOptions[0]?.dataset.suggestedName;
  if (name) {
    operationName.value = name;
    operationName.focus();
    operationName.select();
  }
});

function feedback(message, error = false) {
  operationFeedback.textContent = message;
  operationFeedback.hidden = false;
  operationFeedback.classList.toggle("error", error);
}

async function dismissOperation() {
  if (!operating) {
    dialog.close();
    return;
  }
  if (!await window.go.main.Browser.CancelOperation() || !operating) return;
  cancelOperation.disabled = true;
  feedback("正在取消并清理临时文件…");
}

cancelOperation.addEventListener("click", dismissOperation);
dialog.addEventListener("cancel", event => {
  event.preventDefault();
  dismissOperation();
});
operationForm.addEventListener("submit", async event => {
  event.preventDefault();
  if (operating || !operation || confirmOperation.disabled) return;
  operating = true;
  const request = { ...operation, action: operation.drop ? dropAction.value : operation.action, name: operationName.value, template: operationTemplate.value };
  operationName.disabled = true;
  operationPane.disabled = true;
  operationTemplate.disabled = true;
  dropAction.disabled = true;
  confirmOperation.disabled = true;
  feedback("正在处理…");
  try {
    const result = await window.go.main.Browser.Perform(request);
    result.panes.forEach((snapshot, index) => {
      panes[index].setSnapshot(snapshot);
      if (result.refreshError[index]) panes[index].status(`刷新失败：${result.refreshError[index]}`, true);
    });
    const failed = Boolean(result.error);
    let message = result.code === "conflict" ? "目标已存在，操作未覆盖任何项目。"
      : result.code === "cancelled" ? "操作已取消。"
      : result.error || operationLabels[request.action][1];
    const total = Math.max(request.paths.length, request.rows.length);
    if (total > 1) message += ` 已完成 ${result.completed} / ${total} 项。`;
    const refreshError = result.refreshError[request.pane];
    panes[request.pane].status([message, refreshError && `刷新失败：${refreshError}`].filter(Boolean).join(" "), failed || Boolean(refreshError));
    if (result.file.recoveryPath) {
      recoveryPath.value = result.file.recoveryPath;
      recoveryPath.closest("label").hidden = false;
    }
    if ((failed && (result.code !== "cancelled" || result.completed)) || result.recoveries?.length) {
      const recoveries = result.recoveries?.length > 1 ? result.recoveries.map(path => `原件保留在 ${path}`) : [];
      if (result.recoveries?.length === 1 && !result.file.recoveryPath) {
        recoveryPath.value = result.recoveries[0];
        recoveryPath.closest("label").hidden = false;
      }
      feedback([message, result.file.destination && `目标 ${result.file.destination}`, ...recoveries].filter(Boolean).join("\n"), failed);
      confirmOperation.hidden = true;
      cancelOperation.textContent = "关闭";
      cancelOperation.disabled = false;
      cancelOperation.focus();
    } else {
      dialog.close();
    }
  } catch (error) {
    feedback(String(error?.message ?? error), true);
    confirmOperation.hidden = true;
    cancelOperation.textContent = "关闭";
    cancelOperation.disabled = false;
  } finally {
    operating = false;
    operation = null;
  }
});

const libraryDialog = document.querySelector("#library-dialog");
const libraryList = libraryDialog.querySelector(".library-list");
const workspaceTabs = document.querySelector("#workspace-tabs");
const sidebarWorkspaces = document.querySelector("#sidebar-workspaces");
function sidebarPane(side) {
  if (!browsePreferences.sidebarOwnPane || !["auto", "two-columns"].includes(paneGrid.dataset.layout)) return activePane;
  return side || browsePreferences.sidebarSide === "right" ? 1 : 0;
}
sidebarBookmarks = bindBookmarks([document.querySelector("#sidebar-bookmarks"), document.querySelector("#right-bookmarks")], document.querySelector("#bookmark-editor"), {
  activePath: side => panes[sidebarPane(side)].getState().snapshot?.path,
  preferences: () => browsePreferences,
  open: (path, side) => changeWorkspace(() => window.go.main.Browser.Library("bookmark-open", sidebarPane(side), path)),
  contextMenu(event, button, entry, side, edit, remove) {
    const index = sidebarPane(side);
    const library = (action, pane = index) => changeWorkspace(() => window.go.main.Browser.Library(action, pane, entry.path));
    const tool = action => window.go.main.Browser.OpenBookmarkTool(entry.path, action,
      action === "terminal" ? browsePreferences.terminalApplication ?? "" : "")
      .catch(error => panes[index].status(String(error?.message ?? error), true));
    const onDisk = { disabled: entry.unavailable };
    panePositions.openContext(button, index, "目录书签", [
      { ...onDisk, label: "在当前窗格打开", run: () => library("bookmark-open") },
      { ...onDisk, label: "在新标签页中打开", run: () => library("bookmark-open-tab") },
      ...paneNames.flatMap((name, pane) => pane === index ? [] : [
        { ...onDisk, label: `在${name}打开`, run: () => library("bookmark-open", pane) },
      ]),
      { ...onDisk, label: "在终端打开", run: () => terminalPanel.open(index, null, -1, entry.path) },
      ...(browsePreferences.terminalApplication ? [{ ...onDisk, label: "在外部终端打开", run: () => tool("terminal") }] : []),
      { ...onDisk, label: document.documentElement.dataset.platform === "darwin" ? "在访达中显示" : "在系统文件管理器中显示", run: () => tool("reveal") },
      { label: "拷贝路径", run: () => window.runtime.ClipboardSetText(entry.path).catch(error => panes[index].status(String(error), true)) },
      { ...onDisk, label: "设为此窗格起始位置", run: () => library("bookmark-start") },
      { label: "编辑书签…", run: edit },
      { label: "移除书签", run: remove },
    ], event);
  },
  updated: view => {
    currentBookmarks = view.bookmarks;
    bookmarkGroups = view.bookmarkGroups;
    sidebarBookmarks.render(view);
    commandSettings?.renderToolbar();
  },
  report: message => panes[activePane].status(message, true),
});
const libraryForm = libraryDialog.querySelector(".workspace-save");
const librarySave = libraryForm.querySelector("button[type='submit']");
const libraryMessage = libraryDialog.querySelector(".library-feedback");
const bookmarkAdd = libraryDialog.querySelector(".bookmark-add");
let libraryMode = "";
let libraryBusy = false;

function setLibraryFeedback(message, error = false) {
  libraryMessage.textContent = message;
  libraryMessage.classList.toggle("error", error);
  libraryMessage.hidden = !message;
}

function applyWorkspaceView(view) {
  paneNames = layoutPaneNames[view.layout];
  activePane = view.activePane;
  paneGrid.dataset.layout = layoutChooser.value = view.layout;
  panes.forEach((pane, index) => pane.present(paneNames[index]));
  paneDividers.update(view.paneTracks);
  view.panes.forEach((snapshot, index) => panes[index].setSnapshot(snapshot));
  panes[activePane].activate(false);
  restoreSidebar(view.sidebar);
  showStateError(view.stateError);
}

function applyLibraryView(view) {
  folderDisplays = new Map(Object.entries(view.folderDisplays ?? {}));
  savedWorkspaceNames = view.workspaces;
  currentBookmarks = view.bookmarks;
  bookmarkGroups = view.bookmarkGroups;
  browsePreferences = view.browse;
  sidebarBookmarks.render(view);
  renderSidebarWorkspaces(savedWorkspaceNames);
  applyBrowsePreferences();
  applyWorkspaceView(view);
  if (!addressLoaded) {
    addressLoaded = true;
    addressPreferences = view.address;
    addressVisible = !addressPreferences.hidden;
    applyAddressPreferences();
  }
}

function renderSidebarWorkspaces(names) {
  desktopChrome?.renderWorkspaceNames(names);
  if (document.documentElement.dataset.platform === "darwin") {
    window.go.main.Browser.UpdateMacDesktopWorkspaces(names).catch(() => {});
  }
  [sidebarWorkspaces, rightGroup("workspaces")].forEach((section, side) => {
    section.hidden = !names.length;
    section.replaceChildren(...names.map(name => {
      const button = document.createElement("button");
      button.type = "button";
      button.className = "location";
      button.textContent = name;
      button.addEventListener("click", () => {
        changeWorkspace(() => window.go.main.Browser.Library("workspace-restore", sidebarPane(side), name));
      });
      return button;
    }));
  });
}

window.runtime.EventsOn("xfolder:desktop-workspace", name => {
  changeWorkspace(() => window.go.main.Browser.Library("workspace-restore", activePane, name));
});
window.runtime.EventsOn("xfolder:desktop-command", async (id, path) => {
  const pane = panes[activePane];
  if (browsePreferences.desktopMenu && await pane.navigate("go", path, true)) commandSettings.run(id);
});

function renderSidebarStart() {
  [document.querySelector("#sidebar-start"), rightGroup("start")].forEach((section, side) => {
    const path = panes[sidebarPane(side)].getState().snapshot?.startingPath;
    section.hidden = !path;
    if (!path || path === section.firstElementChild?.title) return;
    const button = document.createElement("button");
    button.type = "button";
    button.className = "location";
    button.textContent = `起始位置 · ${folderName(path)}`;
    button.title = path;
    button.addEventListener("click", () => panes[sidebarPane(side)].navigate("go", path, true));
    section.replaceChildren(button);
  });
}

function renderSidebarServers(profiles) {
  [document.querySelector("#sidebar-servers"), rightGroup("servers")].forEach(section => {
    section.hidden = !profiles.length;
    section.querySelector("div").replaceChildren(...profiles.map(profile => {
      const button = document.createElement("button");
      button.type = "button";
      button.className = "location";
      button.textContent = serverProfileLabel(profile);
      button.addEventListener("click", () => openServers(profile.name));
      return button;
    }));
  });
}

async function refreshFinderGroups() {
  if (document.documentElement.dataset.platform !== "darwin") return;
  const request = ++finderRequest;
  const favorites = Boolean(browsePreferences.showFinderFavorites);
  const searches = Boolean(browsePreferences.showFinderSearches);
  const tags = Boolean(browsePreferences.showFinderTags);
  const api = window.go.main.Browser;
  const items = favorites || searches || tags ? await api.FinderSidebar(favorites, searches, tags).catch(error => {
    if (request === finderRequest) panes[activePane].status(String(error?.message ?? error), true);
  }) : null;
  if (request !== finderRequest) return;
  for (const kind of ["favorites", "searches", "tags"]) {
    const group = `finder-${kind}`;
    const entries = items?.[kind] ?? [];
    [document.getElementById(group), rightGroup(group)].forEach((section, side) => {
      section.hidden = !entries.length;
      section.querySelector("div").replaceChildren(...entries.map(entry => {
        const button = document.createElement("button");
        button.type = "button";
        button.className = "location";
        button.textContent = entry.name;
        button.title = entry.path || entry.name;
        button.addEventListener("click", () => {
          const pane = panes[sidebarPane(side)];
          if (kind === "favorites") pane.navigate("go", entry.path, true);
          else (kind === "searches" ? api.OpenFinderSearch(entry.path) : api.OpenFinderTag(entry.name))
            .catch(error => pane.status(String(error?.message ?? error), true));
        });
        return button;
      }));
    });
  }
}

async function refreshRecents() {
  const request = ++recentRequest;
  const hasTracking = browsePreferences.trackRecentFolders || browsePreferences.trackRecentFiles;
  const items = hasTracking ? await window.go.main.Browser.RecentItems().catch(() => null) : null;
  if (request !== recentRequest) return;
  recentItems = items ?? {};
  scheduleMacApplicationMenu();
  for (const [kind, group] of [["folders", "recent-folders"], ["files", "recent-files"]]) {
    const entries = items?.[kind] ?? [];
    [document.getElementById(group), rightGroup(group)].forEach((section, side) => {
      const links = section.querySelector("div");
      section.hidden = !entries.length;
      if (entries.length === links.children.length && entries.every((entry, index) => links.children[index].title === entry.path)) return;
      links.replaceChildren(...entries.map(entry => {
        const button = document.createElement("button");
        button.type = "button";
        button.className = "location";
        button.textContent = entry.name;
        button.title = entry.path;
        button.addEventListener("click", () => {
          const pane = panes[sidebarPane(side)];
          if (kind === "folders") pane.navigate("go", entry.path, true);
          else window.go.main.Browser.OpenRecentFile(entry.path).then(refreshRecents).catch(error => {
            pane.status(String(error?.message ?? error), true);
            refreshRecents();
          });
        });
        return button;
      }));
    });
  }
}

function renderLibrary(view) {
  savedWorkspaceNames = view.workspaces;
  currentBookmarks = view.bookmarks;
  bookmarkGroups = view.bookmarkGroups;
  sidebarBookmarks.render(view);
  renderSidebarWorkspaces(savedWorkspaceNames);
  const bookmarks = libraryMode === "bookmarks";
  const group = libraryDialog.dataset.bookmarkGroup;
  const entries = bookmarks ? view.bookmarks.filter(entry => !group || entry.details.group === group) : view.workspaces.map(name => ({ name }));
  const empty = libraryDialog.querySelector(".library-empty");
  empty.textContent = bookmarks ? "暂无书签" : "暂无已保存的工作区";
  empty.hidden = entries.length !== 0;
  bookmarkAdd.disabled = view.panes[activePane].missingPath !== "" || Boolean(view.stateError);
  libraryList.replaceChildren(...entries.map(entry => {
    const row = document.createElement("li");
    const open = document.createElement("button");
    const label = document.createElement("span");
    const remove = document.createElement("button");
    open.type = remove.type = "button";
    open.className = "library-item";
    open.classList.toggle("unavailable", Boolean(entry.unavailable));
    label.textContent = entry.name;
    open.append(label);
    if (bookmarks) {
      const details = document.createElement("small");
      details.textContent = `${entry.unavailable ? "目录不可用 · " : ""}${entry.path}`;
      details.title = entry.path;
      open.append(details);
    }
    open.addEventListener("click", () => callLibrary(bookmarks ? "bookmark-open" : "workspace-restore", entry.path ?? entry.name));
    remove.textContent = "移除";
    remove.setAttribute("aria-label", `移除 ${entry.name}`);
    remove.addEventListener("click", () => callLibrary(bookmarks ? "bookmark-remove" : "workspace-remove", entry.path ?? entry.name));
    row.append(open);
    if (bookmarks) {
      const edit = document.createElement("button");
      edit.type = "button";
      edit.textContent = "编辑";
      edit.addEventListener("click", () => {
        libraryDialog.close();
        sidebarBookmarks.edit(entry);
      });
      row.append(edit);
    }
    row.append(remove);
    return row;
  }));
}

async function callLibrary(action, value = "") {
  if (libraryBusy) return;
  libraryBusy = true;
  librarySave.disabled = true;
  setLibraryFeedback("");
  try {
    await Promise.all([focusPending, sidebarPending, paneDividers.settled()]);
    const view = await window.go.main.Browser.Library(action, activePane, value);
    const opens = action === "bookmark-open" || action === "workspace-restore";
    if (opens) applyLibraryView(view);
    if (opens && !view.stateError) {
      libraryDialog.close();
    } else {
      renderLibrary(view);
      if (view.stateError) setLibraryFeedback(view.stateError, true);
      else if (action === "workspace-save") {
        libraryForm.reset();
        setLibraryFeedback("工作区已保存");
      } else if (action === "bookmark-add") setLibraryFeedback("当前目录已加入书签");
    }
  } catch (error) {
    setLibraryFeedback(String(error?.message ?? error), true);
  } finally {
    libraryBusy = false;
    librarySave.disabled = false;
  }
}

function openLibrary(mode, filterGroup = "") {
  if (dialog.open || libraryDialog.open || addressSettings.open || libraryBusy || layoutBusy
    || panes.slice(0, paneNames.length).some(pane => !pane.getState().snapshot || pane.getState().busy)) return;
  libraryMode = mode;
  libraryDialog.dataset.bookmarkGroup = filterGroup;
  libraryDialog.querySelector("h2").textContent = mode === "bookmarks" ? "目录书签" : "工作区";
  bookmarkAdd.hidden = mode !== "bookmarks";
  libraryForm.hidden = mode !== "workspaces";
  libraryDialog.querySelector(".workspace-library-actions").hidden = mode !== "workspaces";
  libraryList.replaceChildren();
  libraryDialog.querySelector(".library-empty").hidden = true;
  libraryDialog.showModal();
  callLibrary("list");
}
document.querySelector(".library-commands").addEventListener("click", event => {
  const mode = event.target.closest("[data-library]")?.dataset.library;
  if (mode) openLibrary(mode);
});
libraryDialog.querySelector(".library-close").addEventListener("click", () => { if (!libraryBusy) libraryDialog.close(); });
libraryDialog.addEventListener("cancel", event => { if (libraryBusy) event.preventDefault(); });
bookmarkAdd.addEventListener("click", () => callLibrary("bookmark-add"));
libraryForm.addEventListener("submit", event => {
  event.preventDefault();
  callLibrary("workspace-save", libraryForm.elements.workspaceName.value);
});

function renderWorkspaceTabs(view) {
  workspaceTabsState = view;
  scheduleMacApplicationMenu();
  workspaceTabs.hidden = view.titles.length < 2;
  workspaceTabs.replaceChildren(...view.titles.map((title, index) => {
    const item = document.createElement("div");
    const select = document.createElement("button");
    const close = document.createElement("button");
    select.type = close.type = "button";
    select.textContent = title;
    select.dataset.workspaceTab = "select";
    select.setAttribute("aria-current", String(index === view.active));
    select.addEventListener("click", () => changeWorkspaceTab("select", String(index)));
    close.textContent = "×";
    close.setAttribute("aria-label", `关闭 ${title}`);
    close.addEventListener("click", () => changeWorkspaceTab("close", String(index)));
    item.append(select, close);
    return item;
  }));
}
async function changeWorkspaceTab(action, value = "") {
  let next;
  const done = await changeWorkspace(async () => {
    next = await window.go.main.Browser.WorkspaceTabs(action, value);
    return next;
  });
  if (done) {
    renderWorkspaceTabs(next);
    if (libraryDialog.open) libraryDialog.close();
    panes[activePane].focusListing();
  }
}
libraryDialog.querySelector(".workspace-library-actions").addEventListener("click", async event => {
  const button = event.target.closest("button");
  if (!button || libraryBusy) return;
  if (button.dataset.workspaceTab) {
    await changeWorkspaceTab(button.dataset.workspaceTab);
    return;
  }
  if (!button.dataset.workspaceWindow) return;
  libraryBusy = true;
  try {
    await Promise.all([focusPending, sidebarPending, paneDividers.settled()]);
    await window.go.main.Browser.OpenWorkspaceWindow(button.dataset.workspaceWindow === "clone");
    libraryDialog.close();
  } catch (error) {
    setLibraryFeedback(String(error?.message ?? error), true);
  } finally {
    libraryBusy = false;
  }
});

const addressSettings = document.querySelector("#address-settings");
const addressForm = addressSettings.querySelector("form");
const addressSave = addressForm.querySelector("button[type='submit']");
const visibilityButton = document.querySelector("#address-visibility");
const preferencesButton = document.querySelector("#address-settings-open");
const browseSettings = document.querySelector("#browse-settings");
const browseForm = browseSettings.querySelector("form");
const browseSave = browseForm.querySelector("button[type='submit']");
const browseStatus = browseForm.querySelector("[role='status']");
const browseCategories = [...browseForm.querySelectorAll("[data-category]")];
const fontScaleControl = browseForm.elements.fontScale;
const systemTheme = window.matchMedia("(prefers-color-scheme: dark)");
const nightPalettes = browseForm.querySelector(".night-palettes");
function applyTheme() {
  const preview = browseSettings.open;
  const mode = preview ? browseForm.elements.theme.value : browsePreferences.theme;
  const root = document.documentElement;
  root.dataset.theme = mode || (systemTheme.matches ? "dark" : "light");
  root.dataset.night = (preview ? browseForm.elements.nightPalette.value : browsePreferences.nightPalette) || "";
  nightPalettes.hidden = mode === "light";
  nightPalettes.querySelector("legend span").hidden = root.dataset.theme === "dark";
}
browseForm.elements.theme.addEventListener("change", applyTheme);
nightPalettes.addEventListener("change", applyTheme);

function saveBrowseOverrides(prefs, index = activePane) {
  browseOverridesPending = browseOverridesPending.catch(() => {}).then(async () => {
    const api = window.go.main.Browser;
    const next = { ...browsePreferences, ...prefs };
    // Preserve the latest saved font size when changing a different setting in this window.
    if (prefs.fontScale === undefined) delete next.fontScale;
    await api.SaveBrowsePreferences(next);
    applyLibraryView(await api.Library("list", index, ""));
  });
  return browseOverridesPending;
}
systemTheme.addEventListener("change", applyTheme);
applyTheme();
function selectBrowseCategory(category) {
  for (const button of browseCategories) button.setAttribute("aria-pressed", String(button.dataset.category === category));
  browseForm.querySelectorAll("[data-settings]").forEach(section => { section.hidden = section.dataset.settings !== category; });
}
browseCategories.forEach(button => button.addEventListener("click", () => selectBrowseCategory(button.dataset.category)));
document.querySelector("#touchbar-customize").addEventListener("click", () => window.go.main.Browser.CustomizeTouchBar().catch(() => {}));
const openHashes = bindFileHashes(document.querySelector("#file-hashes"));
const openTemplates = bindTemplateEditor(document.querySelector("#file-templates"));
bindArchiveSettings(document.querySelector("#archive-settings"), document.querySelector("#archive-settings-open"));
const openArchive = bindArchiveDialog(document.querySelector("#file-archive"), archiveFinished,
  (index, error) => panes[index].status(String(error?.message ?? error), true));
function refreshArchivePanes() {
  return Promise.all(panes.slice(0, paneNames.length).map(pane => pane.navigate("refresh")));
}
async function archiveFinished(index, result, message = `已写入 ${result.destination}`) {
  await refreshArchivePanes();
  const messages = [message];
  if (result.skipped) messages.unshift(`已跳过 ${result.skipped} 个特殊条目或无法还原的链接`);
  if (result.recovered) messages.push(`已将 ${result.recovered} 项原件移至恢复区`);
  if (result.recoveryNotice) messages.push(result.recoveryNotice);
  if (result.recoveryError) messages.push(`归档已保存，原件处理未完成：${result.recoveryError}`);
  panes[index].status(messages.join(" · "), Boolean(result.skipped || result.recoveryError));
}
let extractingArchive = false;
async function runDirectExtraction(index, message, run) {
  if (extractingArchive) return;
  extractingArchive = true;
  const pane = panes[index];
  pane.status(message);
  try {
    await run(window.go.main.Browser, pane);
  } catch (error) {
    pane.status(`解压失败：${error?.message ?? error}`, true);
  } finally {
    extractingArchive = false;
  }
}
function extractArchiveDirect(index, revision, row, parts, folder) {
  return runDirectExtraction(index, "正在解压…", async (api, pane) => {
    const result = folder === undefined
      ? await api.ExtractArchiveHere(index, revision, row, parts)
      : await api.ExtractArchiveToFolder(index, revision, row, parts, folder);
    if (!result.destination) return pane.status("已取消解压");
    await archiveFinished(index, result, `已解压到 ${result.destination}`);
  });
}
function extractArchiveToChosenDirectory(index, revision, row, parts) {
  return runDirectExtraction(index, "正在解压…", async (api, pane) => {
    const result = await api.ExtractArchiveToChosenDirectory(index, revision, row, parts);
    if (!result.destination) {
      pane.status("");
      return;
    }
    await archiveFinished(index, result, `已解压到 ${result.destination}`);
  });
}
function extractArchivesToFolders(index, snapshot, rows) {
  return runDirectExtraction(index, `正在解压 ${rows.length} 个压缩包…`, async (api, pane) => {
    const { revision, entries } = snapshot;
    const targets = rows.map(row => ({ row, folder: archiveFolderName(entries[row].name) }));
    const { completed, failures, skipped, cancelled = 0 } = await api.ExtractArchivesToFolders(index, revision, targets);
    if (completed) await refreshArchivePanes();
    const failed = failures ?? [];
    const remaining = rows.length - completed - failed.length - cancelled;
    const summary = [`已解压 ${completed} 个压缩包`];
    if (skipped) summary.push(`已跳过 ${skipped} 个特殊条目或无法还原的链接`);
    if (cancelled) summary.push(`已取消 ${cancelled} 个`);
    if (failed.length) summary.push(`失败 ${failed.length} 个`);
    if (remaining) summary.push(`未处理 ${remaining} 个`);
    const message = summary.join(" · ");
    const details = failed.map(item => `${entries[item.row].name}：${item.error}`);
    pane.status(message, failed.length > 0 || remaining > 0 || skipped > 0, [message, ...details].join("\n"));
  });
}
function directArchiveActions(index, snapshot, row, parts = []) {
  const { revision, entries, missingPath } = snapshot;
  const folder = archiveFolderName(parts.at(-1) ?? entries[row].name);
  const disabled = extractingArchive || Boolean(missingPath);
  return [
    { label: "解压到…", disabled, run: () => extractArchiveToChosenDirectory(index, revision, row, parts) },
    { label: "提取到当前目录", disabled, run: () => extractArchiveDirect(index, revision, row, parts) },
    { label: "解压到同名文件夹", disabled, run: () => extractArchiveDirect(index, revision, row, parts, folder) },
  ];
}
function applyFolderDisplay(saved, skip) {
  folderDisplays = new Map(Object.entries(saved ?? {}));
  panes.forEach((pane, index) => {
    const { snapshot } = pane.getState();
    if (snapshot && index !== skip) pane.setSnapshot(snapshot);
  });
}
let quickLaunchItems = [];
const quickLaunch = bindQuickLaunch(document.querySelector("#quick-launch"), {
  pane: () => ({ index: activePane, ...panes[activePane].getState() }),
  updated: items => { quickLaunchItems = items; commandSettings?.renderToolbar(); },
});
async function runQuickLaunchForPane(item, target) {
  try {
    await quickLaunch.run(item.name, target);
    if (item.type === "service") panes[target.index].status(`已调用「${item.name}」`);
  } catch (error) {
    panes[target.index].status(String(error?.message ?? error), true);
  }
}
document.querySelector("#quick-launch-open").addEventListener("click", quickLaunch.open);
quickLaunch.read();
async function openSpotlight() {
  try {
    await focusPending;
    await window.go.main.Browser.OpenSpotlightWindow();
  } catch (error) {
    panes[activePane].status(String(error?.message ?? error), true);
  }
}
window.runtime.EventsOn("xfolder:spotlight-reveal", (index, result) => {
  const pane = panes[index];
  if (pane && result.pane?.revision >= (pane.getState().snapshot?.revision ?? 0)) pane.reveal(result);
});
document.querySelector("#spotlight-open").addEventListener("click", openSpotlight);
const openRecoveries = bindRecoveries(document.querySelector("#file-recoveries"),
  () => ({ index: activePane, snapshot: panes[activePane].getState().snapshot }),
  result => {
    if (!result) return Promise.all(panes.slice(0, paneNames.length).map(pane => pane.navigate("refresh")));
    result.panes.forEach((snapshot, index) => {
      panes[index].setSnapshot(snapshot);
      if (result.refreshError[index]) panes[index].status(`刷新失败：${result.refreshError[index]}`, true);
    });
  });
const openFolderDisplay = bindFolderDisplay(document.querySelector("#folder-display"), applyFolderDisplay);
const openFolderDiff = bindFolderDiff(document.querySelector("#folder-diff"), async (...indexes) => {
  await Promise.all(indexes.map(index => panes[index].navigate("refresh")));
  return indexes.map(index => panes[index].getState().snapshot);
});
const { open: openServers, start: startServer } = bindServers(document.querySelector("#servers"), {
  active: () => ({ index: activePane, ...panes[activePane].getState() }),
  refresh: (index, folder) => {
    const pane = panes[index];
    if (pane?.getState().snapshot?.path === folder) return pane.navigate("refresh");
  },
  navigateLocal: (index, action, value) => panes[index].navigate(action, value),
  profilesChanged: renderSidebarServers,
  editorApplication: () => browsePreferences.editorApplication ?? "",
  draggedLocalEntry: () => draggedEntry,
  localPaneDrop: node => {
    const surface = node.closest(".file-surface");
    const host = surface?.closest("[data-address-pane]");
    if (!host || layoutBusy) return null;
    const index = Number(host.dataset.addressPane);
    const { snapshot, busy } = panes[index].getState();
    return !busy && snapshot && !snapshot.missingPath ? { index, snapshot } : null;
  },
});
document.querySelector("#servers-open").addEventListener("click", openServers);
window.go.main.Browser.ServerProfiles("list", "", {}).then(renderSidebarServers).catch(() => {});
startServer();
const openFileColors = bindColorRules(document.querySelector("#file-colors"), preferences => {
  fileColors = preferences;
  workspace.classList.toggle("color-selected", Boolean(preferences.selected));
  panes.forEach(pane => {
    const { snapshot } = pane.getState();
    if (snapshot) pane.setSnapshot(snapshot);
  });
});
const openRenameHistory = bindRenameHistory(document.querySelector("#rename-history"));
let renamePresets = [];
const openBatchRename = bindBatchRename(document.querySelector("#batch-rename"),
  (index, snapshot) => panes[index].setSnapshot(snapshot), renderRenamePresets);

function canRenameSelection(source) {
  return Boolean(source?.snapshot && !source.snapshot.missingPath && !source.busy && !source.searching &&
    !layoutBusy && source.rows.length > 1);
}

function openRenamePreset(index, name) {
  const source = panes[index].getState();
  if (canRenameSelection(source)) openBatchRename(index, source.snapshot, source.rows, true, name);
}

function renderRenamePresets(items) {
  renamePresets = items;
  [sidebarRename, rightGroup("rename")].forEach((section, side) => {
    section.hidden = !items.length;
    const source = panes[sidebarPane(side)].getState();
    section.querySelector("div").replaceChildren(...items.map(item => {
      const button = document.createElement("button");
      button.type = "button";
      button.className = "location";
      button.textContent = item.name;
      button.disabled = !canRenameSelection(source);
      button.addEventListener("click", () => openRenamePreset(sidebarPane(side), item.name));
      return button;
    }));
  });
  commandSettings?.renderToolbar();
}
window.go.main.Browser.RenamePresets("list", {}).then(renderRenamePresets).catch(() => {});

function compareFromPane(index, preset = "") {
  const { snapshot } = panes[index].getState();
  if (!snapshot || snapshot.missingPath) return;
  openFolderDiff({ index, snapshot }, transferTargets(index).map(index => ({
    index, label: paneNames[index], snapshot: panes[index].getState().snapshot,
  })), preset);
}
document.querySelector("#compare-folders").addEventListener("click", () => compareFromPane(activePane));
function syncSavedFontScale(value) {
  browsePreferences.fontScale = normalizedAppFontScale(value);
  if (!browseSettings.open) applyAppFontScale(browsePreferences.fontScale);
}

function applyBrowsePreferences() {
  applyTheme();
  syncSavedFontScale(browsePreferences.fontScale);
  workspace.dataset.sidebarSide = browsePreferences.sidebarSide;
  workspace.dataset.preview = browsePreferences.preview;
  workspace.classList.toggle("mirror-sidebar", Boolean(browsePreferences.sidebarMirror));
  workspace.classList.toggle("mono-sidebar", Boolean(browsePreferences.sidebarMonochrome));
  workspace.classList.toggle("auto-hide-unmount", Boolean(browsePreferences.autoHideUnmount));
  document.documentElement.dataset.windowsKeys = String(windowsKeys());
  workspace.classList.toggle("hide-workspaces-group", Boolean(browsePreferences.hideSidebarWorkspaces));
  workspace.classList.toggle("hide-bookmarks-group", Boolean(browsePreferences.hideSidebarBookmarks));
  workspace.classList.toggle("hide-rename-group", Boolean(browsePreferences.hideSidebarRename));
  workspace.classList.toggle("hide-start-group", Boolean(browsePreferences.hideSidebarStart));
  workspace.classList.toggle("hide-servers-group", Boolean(browsePreferences.hideSidebarServers));
  workspace.classList.toggle("hide-volumes-group", Boolean(browsePreferences.hideVolumes));
  workspace.classList.toggle("hide-volume-capacity", Boolean(browsePreferences.hideVolumeCapacity));
  workspace.dataset.iconSize = browsePreferences.iconSize;
  workspace.dataset.paneFocusContrast = browsePreferences.paneFocusContrast ?? "";
  workspace.classList.toggle("highlight-pane-address", Boolean(browsePreferences.highlightPaneAddress));
  workspace.classList.toggle("hide-pane-border", Boolean(browsePreferences.hidePaneBorder));
  workspace.classList.toggle("square-pane-corners", Boolean(browsePreferences.squarePaneCorners));
  refreshRecents();
  refreshFinderGroups();
  panes.forEach(pane => pane.configureBrowse());
  if (document.documentElement.dataset.platform === "darwin") {
    const state = [Boolean(browsePreferences.desktopLayer), browsePreferences.desktopFolder ?? "", !browsePreferences.desktopWithoutIcons,
      Boolean(browsePreferences.desktopClickToShow), Boolean(browsePreferences.touchBar)];
    const encoded = JSON.stringify(state);
    if (encoded !== macDesktopState) {
      macDesktopState = encoded;
      const api = window.go.main.Browser;
      api.UpdateMacDesktop(...state.slice(0, 4)).catch(error => panes[activePane].status(String(error?.message ?? error), true));
      api.UpdateTouchBar(state[4]).catch(() => {});
    }
  }
  updateCommands();
}

browseForm.elements.startupLayout.replaceChildren(...[...layoutChooser.children].map(option => option.cloneNode(true)));
browseForm.elements.startupView.replaceChildren(...[...template.content.querySelector(".view-mode").children].map(option => option.cloneNode(true)));
document.querySelector("#browse-settings-open").addEventListener("click", () => {
  if (!addressLoaded || document.querySelector("dialog[open]")) return;
  browseForm.elements.startupWorkspace.replaceChildren(new Option("上次会话", "last"), new Option("新建会话", "new"),
    ...savedWorkspaceNames.map(name => new Option(name, `named:${name}`)));
  for (const control of browseForm.querySelectorAll("[name]")) {
    if (control.type === "radio") control.checked = control.value === (browsePreferences[control.name] ?? "");
    else if (control.type === "checkbox") control.checked = Boolean(browsePreferences[control.name]) !== control.hasAttribute("data-invert");
    else {
      control.value = browsePreferences[control.name] ?? "";
      if (control.name === "startupWorkspace" && !control.value) control.value = "last";
    }
  }
  fontScaleControl.value = normalizedAppFontScale(browsePreferences.fontScale);
  fontScaleControl.dataset.initialValue = fontScaleControl.value;
  browseStatus.hidden = true;
  selectBrowseCategory("appearance");
  browseSettings.showModal();
  applyTheme();
  refreshMacPermissions();
});

function refreshMacPermissions() {
  if (!browseSettings.open || document.documentElement.dataset.platform !== "darwin") return;
  const label = browseSettings.querySelector("[data-accessibility-status]");
  window.go.main.Browser.MacAccessibilityGranted().then(granted => {
    label.textContent = granted ? "辅助功能已授权" : "辅助功能未授权";
  }).catch(error => { label.textContent = String(error?.message ?? error); });
  const disk = browseSettings.querySelector("[data-disk-access-status]");
  window.go.main.Browser.MacDiskAccess().then(result => {
    disk.textContent = { readable: "受保护目录读取测试通过", denied: "系统阻止读取受保护目录",
      unknown: "当前无法确认受保护目录的读取权限" }[result] ?? "";
  }).catch(error => { disk.textContent = String(error?.message ?? error); });
}
browseSettings.querySelector("[data-mac-permissions]").addEventListener("click", async event => {
  const page = event.target.closest("[data-privacy-page]")?.dataset.privacyPage;
  if (!page) return;
  try {
    if (page === "request") await window.go.main.Browser.RequestMacAccessibility();
    else await window.go.main.Browser.OpenMacPrivacySettings(page);
    refreshMacPermissions();
  } catch (error) {
    browseStatus.textContent = String(error?.message ?? error);
    browseStatus.hidden = false;
  }
});
window.addEventListener("focus", refreshMacPermissions);
document.querySelector("#finder-activity-open").addEventListener("click", () => {
  window.go.main.Browser.RevealFinderActivity().catch(error => {
    browseStatus.textContent = String(error?.message ?? error);
    browseStatus.hidden = false;
  });
});
browseForm.querySelector(".operation-cancel").addEventListener("click", () => { if (!browseSave.disabled) browseSettings.close(); });
browseSettings.addEventListener("cancel", event => { if (browseSave.disabled) event.preventDefault(); });
fontScaleControl.addEventListener("change", () => applyAppFontScale(fontScaleControl.value));
browseSettings.addEventListener("close", () => {
  if (browseSettings.open) return;
  applyTheme();
  applyAppFontScale(browsePreferences.fontScale);
});
browseForm.addEventListener("submit", async event => {
  event.preventDefault();
  if (browseSave.disabled) return;
  const controls = [...browseForm.querySelectorAll("[name]")].filter(control => control.type !== "radio" || control.checked);
  const next = Object.fromEntries(controls.map(control => [
    control.name, control.type === "checkbox" ? control.checked !== control.hasAttribute("data-invert") : control.value,
  ]));
  if (next.fontScale === fontScaleControl.dataset.initialValue) delete next.fontScale;
  browseSave.disabled = true;
  try {
    await window.go.main.Browser.SaveBrowsePreferences(next);
    applyLibraryView(await window.go.main.Browser.Library("list", activePane, ""));
    browseSettings.close();
  } catch (error) {
    browseStatus.textContent = String(error?.message ?? error);
    browseStatus.hidden = false;
  } finally {
    browseSave.disabled = false;
  }
});

function applyAddressPreferences() {
  panes.forEach(pane => pane.configureAddress(addressPreferences, homeDirectory, addressVisible));
  visibilityButton.setAttribute("aria-pressed", String(addressVisible));
  scheduleMacApplicationMenu();
}

visibilityButton.addEventListener("click", () => {
  addressVisible = !addressVisible;
  applyAddressPreferences();
});
preferencesButton.addEventListener("click", () => {
  if (!addressLoaded || dialog.open || libraryDialog.open || addressSettings.open) return;
  for (const control of addressForm.querySelectorAll("input[name]")) {
    control.checked = Boolean(addressPreferences[control.name]) !== control.hasAttribute("data-invert");
  }
  addressForm.querySelector("[role='status']").hidden = true;
  addressSettings.showModal();
});
addressForm.querySelector(".operation-cancel").addEventListener("click", () => { if (!addressSave.disabled) addressSettings.close(); });
addressSettings.addEventListener("cancel", event => { if (addressSave.disabled) event.preventDefault(); });
addressForm.addEventListener("submit", async event => {
  event.preventDefault();
  if (addressSave.disabled) return;
  const next = Object.fromEntries([...addressForm.querySelectorAll("input[name]")].map(
    control => [control.name, control.checked !== control.hasAttribute("data-invert")],
  ));
  addressSave.disabled = true;
  try {
    await window.go.main.Browser.SaveAddressPreferences(next);
    addressPreferences = next;
    applyAddressPreferences();
    addressSettings.close();
  } catch (error) {
    const feedback = addressForm.querySelector("[role='status']");
    feedback.textContent = String(error?.message ?? error);
    feedback.hidden = false;
  } finally {
    addressSave.disabled = false;
  }
});

window.go.main.Browser.Library("list", 0, "").then(async view => {
  applyLibraryView(view);
  const initial = activePane;
  const found = await window.go.main.Browser.StartupSelection(initial);
  if (found.pane?.path) panes[initial].reveal(found);
}).catch(error => showStateError(String(error?.message ?? error)));
window.go.main.Browser.WorkspaceTabs("list", "").then(renderWorkspaceTabs).catch(error => showStateError(String(error?.message ?? error)));

async function changeWorkspace(run) {
  if (layoutBusy || paneNavigationBusy()) return false;
  layoutBusy = true;
  updateCommands();
  try {
    await Promise.all([focusPending, sidebarPending, paneDividers.settled()]);
    const view = await run();
    applyWorkspaceView(view);
    if (browsePreferences.trackRecentFolders) refreshRecents();
    return true;
  } catch (error) {
    panes[activePane].status(String(error?.message ?? error), true);
    return false;
  } finally {
    layoutBusy = false;
    updateCommands();
  }
}

layoutChooser.addEventListener("change", async () => {
  const value = layoutChooser.value;
  if (!await changeWorkspace(() => window.go.main.Browser.SetLayout(value))) layoutChooser.value = paneGrid.dataset.layout;
});

function expandedContextActions(index, selection) {
  if (!selection) return [];
  const pane = panes[index];
  const { snapshot, entry, parts } = selection;
  const pathname = paneItemPath(snapshot.path, parts);
  const withRow = action => async () => {
    try {
      const found = await pane.revealTreeRow(snapshot.revision, parts);
      if (!found) return;
      if (found.selected < 0) throw new Error("项目已变化，请刷新后重试。");
      await action?.(found.pane, found.selected);
    } catch (error) {
      pane.status(String(error?.message ?? error), true);
    }
  };
  return [
    ...(entry.directory && !entry.symlink ? [
      { label: "新建文件夹", run: withRow((_, folderRow) => openOperation(index, "mkdir", { folderRow })) },
      { label: "新建文件…", run: withRow((_, folderRow) => openOperation(index, "create", { folderRow })) },
    ] : []),
    { label: "打开", run: () => pane.openExpandedEntry(snapshot.revision, parts) },
    ...(isArchiveEntry(entry) ? [
      { label: "解压…", run: withRow((view, row) => openArchive(index, view, [row], true)) },
      ...directArchiveActions(index, snapshot, -1, parts),
    ] : []),
    { label: "完整预览…", disabled: entry.directory || entry.symlink, run: () => openFullFilePreview(selection) },
    { label: "复制到窗格…", disabled: !transferTargets(index).length, run: () => openOperation(index, "copy") },
    { label: "移动到窗格…", disabled: !transferTargets(index).length, run: () => openOperation(index, "move") },
    { label: "重命名", run: () => openOperation(index, "rename") },
    ...(systemTrashAvailable ? [{ label: operationLabels.trash[0] + "…", run: withRow(() => openOperation(index, "trash")) }] : []),
    { label: "移至恢复区…", run: withRow(() => openOperation(index, "remove")) },
    { label: "拷贝路径", run: () => window.runtime.ClipboardSetText(pathname).catch(error => pane.status(String(error), true)) },
    { label: "定位到所在文件夹", run: withRow() },
  ];
}

const panePositions = bindPanePositions(paneGrid, {
  blocked: () => layoutBusy || paneNavigationBusy() || Boolean(document.querySelector("dialog[open]:not(#servers[data-docked='true'])")),
  focus: index => panes[index].focusListing(),
  hideContextDefaults: () => Boolean(commandSettings?.menuOptions().hideDefaults),
  contextActions(index, row) {
    const pane = panes[index];
    if (row?.matches(".directory-tree-entry")) return expandedContextActions(index, pane.selectTreeRow(row));
    pane.activate();
    if (row && row.getAttribute("aria-pressed") !== "true") pane.selectRow(row);
    const { snapshot, rows } = pane.getState();
    if (!snapshot) return [];
    const menuSettings = commandSettings?.menuOptions() ?? {};
    const custom = (commandSettings?.menu() ?? []).filter(item => row || !item.requiresSelection);
    if (menuSettings.hideDefaults) return custom.length ? custom : [
      { label: "编辑右键菜单…", run: () => commandSettings.open("menu") },
    ];
    const launchActions = quickLaunchItems.filter(item => !custom.some(command => command.id === `launch:${item.name}`) &&
      (item.type !== "service" || (row && document.documentElement.dataset.platform === "darwin"))).map(item => ({
        label: item.name, icon: menuSettings.hideIcons ? "" : item.icon, disabled: Boolean(snapshot.missingPath),
        run: () => runQuickLaunchForPane(item, { index, snapshot, rows: row ? rows : [] }),
      }));
    const separator = document.documentElement.dataset.platform === "windows" ? "\\" : "/";
    const directory = snapshot.path.endsWith(separator) ? snapshot.path : snapshot.path + separator;
    const path = row ? rows.map(index => directory + snapshot.entries[index].name).join("\n") : snapshot.path;
    const rowIndex = row ? Number(row.dataset.index) : -1;
    const setStart = async clear => {
      try {
        const next = await window.go.main.Browser.SetPaneStart(index, snapshot.revision, rowIndex, clear);
        pane.setSnapshot(next);
        pane.status(clear ? "已取消固定起始位置" : `起始位置已设为 ${next.startingPath}`);
        showStateError(next.stateError);
      } catch (error) {
        pane.status(String(error?.message ?? error), true);
      }
    };
    const runTool = (action, application = "") => window.go.main.Browser.OpenTool(index, snapshot.revision, rowIndex, action, application)
      .catch(error => pane.status(String(error?.message ?? error), true));
    const iconSupported = row && rows.length === 1 && !snapshot.entries[rowIndex].symlink;
    const iconScope = document.documentElement.dataset.platform === "darwin" ? "系统图标" : "自定义图标";
    const setIcon = async reset => {
      try {
        const api = window.go.main.Browser;
        const image = reset ? "" : await api.ChooseLocalFile();
        if (!reset && !image) return;
        await api.SetItemIcon(index, snapshot.revision, rowIndex, image);
        await pane.navigate("refresh");
        pane.status(reset ? "已恢复默认图标" : `已设置${iconScope}`);
      } catch (error) {
        pane.status(String(error?.message ?? error), true);
      }
    };
    const folderRow = row && rows.length === 1 && snapshot.entries[rowIndex].directory && !snapshot.entries[rowIndex].symlink ? rowIndex : null;
    const fileCreation = !row || folderRow !== null ? [
      { label: "新建文件夹", disabled: Boolean(snapshot.missingPath), run: () => openOperation(index, "mkdir", { folderRow }) },
      { label: "新建文件…", disabled: Boolean(snapshot.missingPath), run: () => openOperation(index, "create", { folderRow }) },
      ...(browsePreferences.showFileTemplates ? fileCommandTemplates.map(item => ({
        label: `新建 ${item.name}…`, disabled: Boolean(snapshot.missingPath),
        run: () => openOperation(index, "create", { templateName: item.name, folderRow }),
      })) : []),
    ] : [];
    const archiveActions = [];
    if (row && rows.length && rows.every(index => isArchiveEntry(snapshot.entries[index]))) {
      if (rows.length === 1) {
        archiveActions.push(
          { label: "解压…", disabled: Boolean(snapshot.missingPath), run: () => openArchive(index, snapshot, [rowIndex], true) },
          ...directArchiveActions(index, snapshot, rowIndex),
        );
      } else {
        archiveActions.push({
          label: "解压到同名文件夹", disabled: extractingArchive || Boolean(snapshot.missingPath),
          run: () => extractArchivesToFolders(index, snapshot, rows),
        });
      }
    }
    return [
      ...fileCreation,
      ...(row ? [
        { label: "打开", run: () => pane.openRow(row) },
        ...archiveActions,
        { label: menuSettings.hideSelection ? "复制到窗格…" : `复制 ${rows.length} 项到窗格…`, disabled: !transferTargets(index).length || Boolean(snapshot.missingPath), run: () => openOperation(index, "copy") },
        { label: menuSettings.hideSelection ? "移动到窗格…" : `移动 ${rows.length} 项到窗格…`, disabled: !transferTargets(index).length || Boolean(snapshot.missingPath), run: () => openOperation(index, "move") },
        ...(systemTrashAvailable ? [{ label: operationLabels.trash[0] + "…", disabled: Boolean(snapshot.missingPath), run: () => openOperation(index, "trash") }] : []),
        { label: "移至恢复区…", disabled: Boolean(snapshot.missingPath), run: () => openOperation(index, "remove") },
        { label: "重命名", disabled: rows.length !== 1 || Boolean(snapshot.missingPath), run: () => openOperation(index, "rename") },
        ...(rows.length > 1 ? [{ label: "批量重命名…", disabled: Boolean(snapshot.missingPath), run: () => openBatchRename(index, snapshot, rows, browsePreferences.advancedRename) }] : []),
        ...(canRenameSelection(pane.getState()) ? renamePresets.map(item => ({
          label: `快速重命名 · ${item.name}`, run: () => openRenamePreset(index, item.name),
        })) : []),
        { label: "文件哈希…", disabled: !rows.length || rows.length > 2 || rows.some(i => snapshot.entries[i].directory || snapshot.entries[i].symlink), run: () => openHashes(index, snapshot.revision, rows) },
        { label: "创建 ZIP／7Z…", disabled: Boolean(snapshot.missingPath) || rows.some(i => snapshot.entries[i].symlink), run: () => openArchive(index, snapshot, rows, false) },
      ] : [
        { label: "管理文件模板…", run: openTemplates },
        { label: "文件着色规则…", run: openFileColors },
        { label: "文件恢复记录…", run: openRecoveries },
        { label: "批量重命名日志…", run: openRenameHistory },
        { label: "文件夹显示设置…", disabled: Boolean(snapshot.missingPath), run: () => openFolderDisplay(index, snapshot, folderDisplays.get(snapshot.path)) },
        { label: "比较文件夹…", disabled: Boolean(snapshot.missingPath), run: () => compareFromPane(index) },
      ]),
      ...(!row || snapshot.entries[rowIndex].directory
        ? [{ label: "设为起始位置", disabled: Boolean(snapshot.missingPath), run: () => setStart(false) }]
        : []),
      ...(snapshot.startingPath ? [{ label: "取消固定起始位置", run: () => setStart(true) }] : []),
      { label: "在终端打开", disabled: Boolean(snapshot.missingPath), run: () => terminalPanel.open(index, snapshot, rowIndex) },
      ...(browsePreferences.terminalApplication ? [{ label: "在外部终端打开", disabled: Boolean(snapshot.missingPath),
        run: () => runTool("terminal", browsePreferences.terminalApplication) }] : []),
      ...(row ? [
        { label: "完整预览…", disabled: rows.length !== 1 || snapshot.entries[rowIndex].directory || snapshot.entries[rowIndex].symlink, run: () => openFullFilePreview(filePreviewSelection(index, snapshot, rowIndex)) },
        { label: "在编辑器打开", disabled: rows.length !== 1 || snapshot.entries[rowIndex].directory || snapshot.entries[rowIndex].symlink, run: () => runTool("editor", browsePreferences.editorApplication) },
        { label: document.documentElement.dataset.platform === "darwin" ? "在访达中显示" : "在系统文件管理器中显示", run: () => runTool("reveal") },
      ] : []),
      { label: "拷贝路径", run: () => window.runtime.ClipboardSetText(path).catch(error => pane.status(String(error), true)) },
      ...(row && document.documentElement.dataset.platform === "darwin" ? [{
        label: "系统分享…", run: () => window.go.main.Browser.ShareSelected(index, snapshot.revision, rows)
          .catch(error => pane.status(String(error?.message ?? error), true)),
      }] : []),
      ...(iconSupported ? [
        { label: `设置${iconScope}…`, run: () => setIcon(false) },
        { label: "恢复默认图标", run: () => setIcon(true) },
      ] : []),
      ...custom,
      ...(menuSettings.collapseQuickLaunches && launchActions.length ? [{ label: "快捷启动", children: launchActions }] : launchActions),
    ];
  },
  async move(source, target) {
    const from = panes[source].getState().snapshot;
    const to = panes[target].getState().snapshot;
    if (!from || !to) return;
    if (await changeWorkspace(() => window.go.main.Browser.SwapPanes(source, target, from.revision, to.revision))) {
      panes[target].focusListing();
    }
  },
});

function dropDestination(node, source) {
  if (!node || layoutBusy || document.querySelector("dialog[open]:not(#servers[data-docked='true'])")) return null;
  const host = node.closest("[data-address-pane]");
  if (!host) return null;
  const pane = Number(host.dataset.addressPane);
  const state = panes[pane].getState();
  if (!state.snapshot || state.busy) return null;
  const segment = node.closest("[data-address-path]");
  if (segment) return { pane, path: segment.dataset.addressPath, control: segment };
  if (node.matches(".address, .breadcrumbs, .address-icon")) {
    return !source || source.directory ? { pane, control: node.closest(".address") } : null;
  }
  const surface = node.closest(".file-surface");
  if (surface && state.snapshot.path && source?.pane !== pane) return { pane, path: state.snapshot.path, control: surface };
  return null;
}

let dropIndicator;
function showDropIndicator(next) {
  if (dropIndicator === next) return;
  dropIndicator?.removeAttribute("data-drop-active");
  dropIndicator = next;
  dropIndicator?.setAttribute("data-drop-active", "");
}

function finishFileDrag() {
  draggedEntry = undefined;
  showDropIndicator(null);
}

function handleLocalFileDrop(targetNode, source, move) {
  const target = dropDestination(targetNode, source);
  if (!target) return;
  if (target.path) {
    openOperation(source.pane, move ? "move" : "copy", { drop: { pane: target.pane, path: target.path }, dragged: source });
  } else {
    panes[target.pane].openAddressDrop(source);
  }
}

document.addEventListener("dragover", event => {
  const types = event.dataTransfer.types;
  const source = types.includes("application/x-xfolder-entry") ||
    (draggedEntry?.native && (types.includes("Files") || types.includes("text/uri-list"))) ? draggedEntry : null;
  const externalFiles = types.includes("Files") ||
    (document.documentElement.dataset.platform === "linux" && types.includes("text/uri-list"));
  if (!source && !externalFiles) return;
  if (source?.native) source.move = event.shiftKey;
  const target = dropDestination(event.target, source);
  showDropIndicator(target?.control);
  if (!target) return;
  event.preventDefault();
  event.dataTransfer.dropEffect = source && event.shiftKey && target.path ? "move" : "copy";
});
document.addEventListener("dragleave", event => {
  if (dropIndicator && !dropIndicator.contains(event.relatedTarget)) showDropIndicator(null);
});
document.addEventListener("dragend", () => {
  if (!draggedEntry?.native) finishFileDrag();
});
window.runtime.EventsOn("xfolder:file-drag-ended", sequence => {
  if (draggedEntry?.sequence !== sequence) return;
  showDropIndicator(null);
  setTimeout(() => { if (draggedEntry?.sequence === sequence) finishFileDrag(); }, 700);
});
document.addEventListener("drop", event => {
  showDropIndicator(null);
  event.preventDefault();
  if (!draggedEntry || !event.dataTransfer.types.includes("application/x-xfolder-entry")) return;
  handleLocalFileDrop(event.target, draggedEntry, event.shiftKey);
});
window.runtime.OnFileDrop((x, y, paths) => {
  showDropIndicator(null);
  if (!paths.length) return;
  const node = document.elementFromPoint(x, y);
  if (draggedEntry?.native && paths.join("\n").normalize("NFC") === draggedEntry.paths.join("\n").normalize("NFC")) {
    if (node?.closest("#servers[data-docked='true'] [data-server-remote-drop]")) return;
    const source = draggedEntry;
    handleLocalFileDrop(node, source, source.move);
    finishFileDrag();
    return;
  }
  const target = dropDestination(node, null);
  if (!target) return;
  if (target.path) openOperation(target.pane, "copy", { drop: { pane: target.pane, path: target.path }, paths });
  else if (paths.length === 1) panes[target.pane].navigate("go", paths[0], true);
  else panes[target.pane].status("请拖入一个文件夹来打开。", true);
}, false);

const sidebar = document.querySelector("#desktop-sidebar");
const locations = document.querySelector("#desktop-locations");
const volumes = document.querySelector("#volume-locations");
const refreshLocations = document.querySelector("#refresh-locations");
const sidebarToggle = document.querySelector("#sidebar-toggle");
const sidebarRoom = window.matchMedia("(min-width: 64rem)");
let manualSidebar = false;
let savedSidebar;

function showSidebar(show) {
  sidebar.hidden = !show;
  rightSidebar.hidden = !show || browsePreferences.sidebarSide !== "both";
  workspace.classList.toggle("has-sidebar", show);
  sidebarToggle.setAttribute("aria-pressed", String(show));
  scheduleMacApplicationMenu();
}

function restoreSidebar(value) {
  savedSidebar = value;
  manualSidebar = typeof value === "boolean";
  showSidebar(!sidebarToggle.disabled && (manualSidebar ? value : sidebarRoom.matches));
}

function installPlatform(info) {
  homeDirectory = info.home;
  localMenuLocations = info.locations.filter(location => !location.volume);
  panes.forEach(pane => pane.setHomeLocation(info.homeName, homeDirectory));
  systemTrashAvailable = Boolean(info.trash);
  const trashButton = document.querySelector("[data-open-system-trash]");
  trashButton.hidden = !systemTrashAvailable;
  if (info.platform === "windows") {
    trashButton.textContent = "打开系统回收站";
    operationLabels.trash = ["移到回收站", "已移到回收站，可在回收站还原。"];
  }
  document.documentElement.dataset.platform = info.platform;
  document.documentElement.dataset.windowsKeys = String(windowsKeys());
  document.documentElement.dataset.mica = String(info.mica);
  document.querySelector("#spotlight-open").hidden = info.platform !== "darwin";
  document.querySelectorAll("[data-mac-only]").forEach(control => { control.hidden = info.platform !== "darwin"; });
  if (info.platform === "darwin") window.go.main.Browser.UpdateMacDesktopWorkspaces(savedWorkspaceNames).catch(() => {});
  const makeLocation = (location, side) => {
    const button = document.createElement("button");
    const label = document.createElement("span");
    button.type = "button";
    button.className = "location";
    button.title = location.path;
    button.dataset.location = "";
    label.textContent = location.name;
    button.append(label);
    addDesktopIcon(button, location.volume ? "drive" : location.path === homeDirectory ? "home" : "folder");
    if (location.total > 0) {
      const capacity = document.createElement("progress");
      const free = document.createElement("small");
      capacity.max = location.total;
      capacity.value = location.total - location.free;
      capacity.setAttribute("aria-label", `${location.name} 已使用容量`);
      free.textContent = `${formatSize(location.free)} 可用`;
      button.append(capacity, free);
      capacity.className = free.className = "volume-capacity";
    }
    button.addEventListener("click", () => {
      panes[sidebarPane(side)].navigate("go", location.path, true);
      if (!sidebarRoom.matches) showSidebar(false);
    });
    if (!location.unmountable) return button;
    const row = document.createElement("div");
    row.className = "mounted-location";
    const unmount = document.createElement("button");
    unmount.type = "button";
    unmount.className = "volume-eject";
    unmount.textContent = "⏏";
    unmount.title = `卸载 ${location.name}`;
    unmount.setAttribute("aria-label", unmount.title);
    unmount.addEventListener("click", async () => {
      unmount.disabled = true;
      try {
        if (!browsePreferences.skipUnmountConfirm && !await window.go.main.Browser.ConfirmAction(`卸载 ${location.name}？\n${location.path}`)) return;
        await window.go.main.Browser.UnmountVolume(location.path);
        await loadPlatformInfo();
        await Promise.all(panes.slice(0, paneNames.length).map(pane => pane.navigate("refresh")));
      } catch (error) {
        panes[activePane].status(String(error?.message ?? error), true);
      } finally {
        unmount.disabled = false;
      }
    });
    row.append(button, unmount);
    return row;
  };
  for (const [local, drives, side] of [[locations, volumes, 0], [rightGroup("local"), rightGroup("volumes"), 1]]) {
    local.replaceChildren(...info.locations.filter(location => !location.volume).map(location => makeLocation(location, side)));
    drives.replaceChildren(...info.locations.filter(location => location.volume).map(location => makeLocation(location, side)));
  }
  sidebarToggle.disabled = !info.locations.length;
  if (info.locations.length) restoreSidebar(savedSidebar);
  updateCommands();
}

sidebarToggle.addEventListener("click", () => {
  const visible = sidebar.hidden;
  restoreSidebar(visible);
  sidebarPending = sidebarPending.then(async () => {
    showStateError(await window.go.main.Browser.SetSidebar(visible));
  }).catch(error => showStateError(String(error)));
});
sidebarRoom.addEventListener("change", event => {
  if (!manualSidebar && !sidebarToggle.disabled) showSidebar(event.matches);
});
async function loadPlatformInfo() {
  if (refreshLocations.disabled) return;
  refreshLocations.disabled = true;
  try {
    const info = await window.go.main.Browser.DesktopInfo();
    installPlatform(info);
    await refreshFinderGroups();
    if (addressLoaded) applyAddressPreferences();
  } catch (error) {
    panes[activePane].status(String(error?.message ?? error), true);
  } finally {
    refreshLocations.disabled = false;
  }
}
refreshLocations.addEventListener("click", loadPlatformInfo);
rightGroup("refresh").addEventListener("click", loadPlatformInfo);
loadPlatformInfo();

let syncCommandItems = [];
let fileCommandTemplates = [];

function refreshCommandOptions() {
  const api = window.go.main.Browser;
  api.SyncPresets("list", {}).then(items => { syncCommandItems = items; commandSettings?.renderToolbar(); }).catch(() => {});
  api.FileTemplates().then(items => { fileCommandTemplates = items; commandSettings?.renderToolbar(); }).catch(() => {});
}
document.addEventListener("sync-presets-change", refreshCommandOptions);
document.addEventListener("file-templates-change", refreshCommandOptions);

async function togglePaneHidden(index) {
  if (!await panes[index].navigate("toggle-hidden")) return;
  if (!browsePreferences.hiddenScope || browsePreferences.hiddenScope === "tab") return;
  try {
    applyLibraryView(await window.go.main.Browser.Library("list", index, ""));
  } catch (error) {
    panes[index].status(String(error?.message ?? error), true);
  }
}

function commandOptions() {
  const index = activePane;
  const pane = panes[index];
  const { snapshot, rows, busy, searching, previewSelection } = pane.getState();
  const unavailable = !snapshot || snapshot.missingPath || layoutBusy || busy;
  const expanded = Boolean(previewSelection?.parts.length);
  const transferDisabled = unavailable || searching || (!rows.length && !expanded) || !transferTargets(index).length;
  const command = (id, label, run, defaultKey, disabled = false, inputs = false) => ({ id, label, run, defaultKey, disabled, inputs });
  const operation = (id, label, key, disabled) => command(id, label, () => openOperation(index, id), key, disabled);
  return [
    command("address", "编辑地址栏", pane.editAddress, "Primary+KeyL", unavailable, true),
    command("search", "搜索文件名", pane.openSearch, "Primary+KeyF", unavailable, true),
    command("spotlight", "Spotlight 搜索", openSpotlight, document.documentElement.dataset.platform === "darwin" ? "Primary+Shift+KeyF" : "", document.documentElement.dataset.platform !== "darwin"),
    ...(document.documentElement.dataset.platform === "darwin" ? [command("file-panel", "让系统打开或保存面板跳到当前文件夹",
      () => panes[activePane].status("在命令设置中为此项指定系统快捷键，再在打开或保存面板内按该快捷键。"), "", unavailable),
      command("desktop-toggle", "显示或恢复桌面窗口", () => window.go.main.Browser.ToggleMacDesktop(), "", !browsePreferences.desktopLayer)] : []),
    command("workspaces", "工作区", () => openLibrary("workspaces"), "Primary+Shift+KeyW", unavailable),
    command("check-updates", "检查更新…", openReleaseUpdates),
    command("bookmarks", "目录书签", () => openLibrary("bookmarks"), "", unavailable),
    command("launch", "快捷启动", quickLaunch.open, "Primary+Shift+KeyG"),
    command("sync", "比较文件夹", () => compareFromPane(index), "Primary+Shift+KeyD", unavailable),
    command("recovery", "文件恢复记录", openRecoveries),
    command("undo", "查看可撤销的文件操作", () => openRecoveries(true), "Primary+KeyZ"),
    command("colors", "文件着色规则", openFileColors),
    command("servers", "服务器连接", openServers),
    command("hidden", "切换隐藏项", () => togglePaneHidden(index), "Primary+Shift+Period", unavailable),
    operation("mkdir", "新建文件夹", "", unavailable),
    operation("create", "新建文件", "Primary+Shift+KeyN", unavailable),
    operation("rename", "重命名", "", unavailable || (rows.length !== 1 && !expanded)),
    operation("remove", "移至恢复区", "", unavailable || !rows.length),
    ...(systemTrashAvailable ? [operation("trash", operationLabels.trash[0], "", unavailable || !rows.length)] : []),
    operation("copy", "复制到窗格", "Primary+Shift+KeyC", transferDisabled),
    operation("move", "移动到窗格", "Primary+Shift+KeyM", transferDisabled),
    ...[...layoutChooser.options].map(option => command(`layout:${option.value}`, option.textContent,
      () => changeWorkspace(() => window.go.main.Browser.SetLayout(option.value)), "", unavailable)),
    ...currentBookmarks.map(item => command(`bookmark:${item.path}`, item.name, () => changeWorkspace(
      () => window.go.main.Browser.Library("bookmark-open", index, item.path)), "", unavailable || item.unavailable)),
    ...bookmarkGroups.map(item => command(`bookmark-group:${item.name}`, item.name, () => openLibrary("bookmarks", item.name), "", unavailable)),
    ...savedWorkspaceNames.map(name => command(`workspace:${name}`, name, () => changeWorkspace(
      () => window.go.main.Browser.Library("workspace-restore", index, name)), "", unavailable)),
    ...quickLaunchItems.filter(item => item.type !== "service" || document.documentElement.dataset.platform === "darwin")
      .map(item => ({
        ...command(`launch:${item.name}`, item.type === "service" ? item.name : [item.icon, item.name].filter(Boolean).join(" "),
          () => runQuickLaunchForPane(item, { index, snapshot, rows }), "",
          unavailable || (item.type === "service" && !rows.length)),
        requiresSelection: item.type === "service",
      })),
    ...syncCommandItems.map(item => command(`sync:${item.name}`, item.name, () => compareFromPane(index, item.name), "", unavailable)),
    ...fileCommandTemplates.map(item => command(`template:${item.name}`, `新建 ${item.name}`, () => openOperation(index, "create", { templateName: item.name }), "", unavailable)),
    ...renamePresets.map(item => ({
      ...command(`rename-preset:${item.name}`, `快速重命名 · ${item.name}`, () => openRenamePreset(index, item.name), "",
        !canRenameSelection({ snapshot, rows, busy, searching })),
      requiresSelection: true,
    })),
  ];
}
commandSettings = bindCommandPreferences(document.querySelector("#command-settings"), document.querySelector(".custom-toolbar"), commandOptions,
  hidden => { document.querySelector(".chrome-file-tools").hidden = hidden; }, menu => {
    if (document.documentElement.dataset.platform !== "darwin") return;
    scheduleMacApplicationMenu();
    const items = browsePreferences.desktopMenu ? menu.filter(item => !item.requiresSelection)
      .map(({ id, label }) => ({ id, label })) : [];
    const signature = JSON.stringify(items);
    if (desktopMenuSignature === signature) return;
    desktopMenuSignature = signature;
    window.go.main.Browser.UpdateMacDesktopMenu(items).catch(() => { desktopMenuSignature = undefined; });
  });
document.querySelector("#command-settings-open").addEventListener("click", commandSettings.open);

function desktopActions() {
  const index = activePane;
  const pane = panes[index];
  const { snapshot, rows, searching, previewSelection } = pane.getState();
  const disabled = layoutChooser.disabled || Boolean(snapshot?.missingPath);
  const filesUnavailable = disabled || searching || !rows.length;
  const actions = new Map(commandOptions().map(action => [action.id, action]));
  const add = (id, label, run, disabled = false) => actions.set(id, { id, label, run, disabled });
  const click = id => () => document.querySelector(`#${id}`).click();
  const onMac = document.documentElement.dataset.platform === "darwin";
  add("global-search", onMac ? "聚焦搜索" : "搜索文件名", onMac ? openSpotlight : pane.openSearch, !onMac && disabled);
  add("back", "后退", () => pane.navigate("back", "", true), disabled || !snapshot?.canBack);
  add("forward", "前进", () => pane.navigate("forward", "", true), disabled || !snapshot?.canForward);
  add("save-workspace", "保存当前工作区…", () => {
    openLibrary("workspaces");
    if (libraryDialog.open) libraryForm.elements.workspaceName.focus();
  }, disabled);
  add("new-workspace-tab", "新建工作区标签页", () => changeWorkspaceTab("new"), disabled || workspaceTabsState.titles.length >= 12);
  add("theme", "切换深浅色", () => saveBrowseOverrides({ theme: document.documentElement.dataset.theme === "dark" ? "light" : "dark" }), disabled);
  add("terminal", "切换内置终端", terminalPanel.toggle, disabled);
  add("rename-selection", "重命名…", () => rows.length > 1
    ? openBatchRename(index, snapshot, rows, browsePreferences.advancedRename) : openOperation(index, "rename"),
    disabled || searching || (!rows.length && !previewSelection?.parts.length));
  add("archive-selection", "压缩为 ZIP 或 7Z…", () => openArchive(index, snapshot, rows, false),
    filesUnavailable || rows.some(row => snapshot.entries[row].symlink));
  add("hash-selection", "文件哈希…", () => openHashes(index, snapshot.revision, rows),
    filesUnavailable || rows.length > 2 || rows.some(row => snapshot.entries[row].directory || snapshot.entries[row].symlink));
  add("folder-display", "文件夹显示和排序…", () => openFolderDisplay(index, snapshot, folderDisplays.get(snapshot.path)), disabled);
  add("settings", "浏览设置…", click("browse-settings-open"), !addressLoaded);
  add("address-toggle", "显示或隐藏地址栏", click("address-visibility"));
  add("address-settings", "地址栏设置…", click("address-settings-open"), !addressLoaded);
  add("archive-settings", "归档设置…", click("archive-settings-open"));
  add("command-settings", "命令设置…", click("command-settings-open"));
  return actions;
}

async function runDesktopAction(id) {
  if (document.querySelector("dialog[open]:not(#servers[data-docked='true'])")) return;
  const action = desktopActions().get(id);
  if (!action || action.disabled) return;
  try { await action.run(); }
  catch (error) { panes[activePane].status(String(error?.message ?? error), true); }
}

desktopChrome = bindDesktopChrome({
  layout: layoutChooser,
  paneCount: layout => layoutPaneNames[layout].length,
  run: runDesktopAction,
  preview: async mode => {
    if (mode === browsePreferences.preview || layoutChooser.disabled) return;
    try { await saveBrowseOverrides({ preview: mode }); }
    catch (error) { panes[activePane].status(String(error?.message ?? error), true); }
  },
});
desktopChrome.renderWorkspaceNames(savedWorkspaceNames);
updateCommands();
const toolbarMore = document.querySelector("#toolbar-more");
const toolbarCommands = document.querySelector("#toolbar-commands");
function closeToolbarCommands(restoreFocus = false) {
  toolbarCommands.hidden = true;
  toolbarMore.setAttribute("aria-expanded", "false");
  if (restoreFocus) toolbarMore.focus();
}
toolbarMore.addEventListener("click", () => {
  if (!toolbarCommands.hidden) { closeToolbarCommands(); return; }
  const bounds = toolbarMore.getBoundingClientRect();
  toolbarCommands.replaceChildren(...[...desktopActions().values()].map(item => {
    const button = document.createElement("button");
    button.type = "button";
    button.className = "address-choice";
    button.textContent = item.label;
    button.disabled = Boolean(item.disabled);
    button.addEventListener("click", () => { closeToolbarCommands(true); runDesktopAction(item.id); });
    return button;
  }));
  toolbarCommands.hidden = false;
  toolbarCommands.style.top = `${Math.min(bounds.bottom + 4, innerHeight - toolbarCommands.offsetHeight - 8)}px`;
  toolbarCommands.style.left = `${Math.max(8, Math.min(bounds.left, innerWidth - toolbarCommands.offsetWidth - 8))}px`;
  toolbarMore.setAttribute("aria-expanded", "true");
  toolbarCommands.querySelector("button:not(:disabled)")?.focus();
});
document.addEventListener("pointerdown", event => {
  if (!toolbarCommands.hidden && !toolbarCommands.contains(event.target) && !toolbarMore.contains(event.target)) closeToolbarCommands();
});
toolbarCommands.addEventListener("keydown", event => {
  if (event.key === "Escape") { event.preventDefault(); closeToolbarCommands(true); }
});
window.addEventListener("resize", () => closeToolbarCommands());
window.addEventListener("focus", async () => {
  if (!addressLoaded || layoutBusy || paneNavigationBusy()) return;
  const modal = document.querySelector("dialog[open]");
  try {
    const api = window.go.main.Browser;
    if (modal) {
      const scale = await api.FontScale();
      if (modal.open) syncSavedFontScale(scale);
      return;
    }
    const view = await api.Library("list", activePane, "");
    if (layoutBusy || paneNavigationBusy() || document.querySelector("dialog[open]")) return;
    const settingsChanged = ["hiddenScope", "forgetHidden", "hideDSStore", "theme", "nightPalette"].some(key => view.browse[key] !== browsePreferences[key]);
    const visibilityChanged = view.panes.some((pane, index) => {
      const current = panes[index]?.getState().snapshot;
      return current && pane.showHidden !== current.showHidden;
    });
    if (settingsChanged || visibilityChanged) applyLibraryView(view);
    else syncSavedFontScale(view.browse.fontScale);
  } catch (error) {
    showStateError(String(error?.message ?? error));
  }
});
window.runtime.EventsOn("xfolder:system-command", id => commandSettings.run(id));
window.runtime.EventsOn("xfolder:native-error", error => panes[activePane].status(error, true));
window.runtime.EventsOn("xfolder:desktop-directory", path => panes[activePane].navigate("go", path, true));
bindMacApplicationMenu();
refreshCommandOptions();

document.addEventListener("keydown", event => {
  if (event.defaultPrevented || layoutBusy || document.querySelector("dialog[open]")) return;
  if (event.key === "F5") {
    event.preventDefault();
    panes[activePane].navigate("refresh");
  }
  if (windowsKeys() && !event.target.matches("input,select,textarea") && !panes[activePane].getState().searching) {
    if (event.key === "Delete") {
      event.preventDefault();
      const nativeWindowsTrash = document.documentElement.dataset.platform === "windows" && systemTrashAvailable;
      openOperation(activePane, nativeWindowsTrash ? "trash" : "remove");
      return;
    }
    if (event.key === "F2") {
      event.preventDefault();
      openOperation(activePane, "rename");
    }
    if (event.key === "Backspace") {
      event.preventDefault();
      panes[activePane].navigate("parent");
      return;
    }
    const action = windowsNavigationKeys.get(event.key);
    if (event.altKey && action) {
      event.preventDefault();
      panes[activePane].navigate(action);
    }
  }
});
