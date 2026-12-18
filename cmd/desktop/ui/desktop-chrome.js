"use strict";

// These controls delegate navigation and file operations to the active pane.
const desktopIcons = {
  sidebar: '<rect x="3" y="5" width="18" height="14" rx="2"/><path d="M9 5v14"/>',
  workspaces: '<rect x="3" y="5" width="18" height="14" rx="2"/><path d="M3 9h18m-9-4v4"/>',
  layout: '<rect x="3" y="5" width="18" height="14" rx="2"/><path d="M11 5v14m0-7h10"/>',
  list: '<path d="M8 6h12M8 12h12M8 18h12M4 6h.01M4 12h.01M4 18h.01"/>',
  icons: '<rect x="4" y="4" width="6" height="6" rx="1"/><rect x="14" y="4" width="6" height="6" rx="1"/><rect x="4" y="14" width="6" height="6" rx="1"/><rect x="14" y="14" width="6" height="6" rx="1"/>',
  columns: '<rect x="3" y="5" width="18" height="14" rx="2"/><path d="M9 5v14m6-14v14"/>',
  gallery: '<rect x="3" y="4" width="18" height="12" rx="2"/><path d="M5 20h2m4 0h2m4 0h2"/>',
  add: '<path d="M12 5v14M5 12h14"/>',
  back: '<path d="m14 6-6 6 6 6"/>',
  forward: '<path d="m10 6 6 6-6 6"/>',
  search: '<circle cx="10.5" cy="10.5" r="6"/><path d="m15 15 4.5 4.5"/>',
  theme: '<path d="M20 14a8 8 0 1 1-10-10 8 8 0 0 0 10 10Z"/>',
  terminal: '<rect x="3" y="5" width="18" height="14" rx="2"/><path d="m7 9 3 3-3 3m6 0h4"/>',
  sync: '<path d="M20 8H5l4-4M4 16h15l-4 4"/>',
  tray: '<path d="M8 12H4l2-7h12l2 7h-4l-2 3h-4Zm-4 0v6a1 1 0 0 0 1 1h14a1 1 0 0 0 1-1v-6"/>',
  preview: '<path d="M2 12s3.5-6 10-6 10 6 10 6-3.5 6-10 6-10-6-10-6Z"/><circle cx="12" cy="12" r="2.5"/>',
  "preview-panel": '<rect x="3" y="5" width="18" height="14" rx="2"/><path d="M15 5v14"/>',
  rename: '<path d="m15 5 4 4M5 19l4-.8L20 7a1.4 1.4 0 0 0-2-2L7 16Z"/>',
  archive: '<rect x="4" y="4" width="16" height="4" rx="1"/><path d="M5 8v11h14V8m-9 4h4"/>',
  palette: '<path d="M12 3a9 9 0 1 0 0 18h2a2 2 0 0 0 1.4-3.4A1.5 1.5 0 0 1 16.5 15H19a2 2 0 0 0 2-2c0-5.5-4-10-9-10Z"/><path d="M7 12h.01M9 7h.01M14 7h.01M17 10h.01"/>',
  sort: '<path d="M8 5v14m-3-3 3 3 3-3m5 3V5m-3 3 3-3 3 3"/>',
  more: '<path d="M5 12h.01m7 0h.01m7 0h.01" stroke-width="3"/>',
  collapse: '<path d="m6 9 6 6 6-6"/>',
  close: '<path d="m6 6 12 12M18 6 6 18"/>',
  desktop: '<rect x="3" y="4" width="18" height="13" rx="2"/><path d="M12 17v4m-4 0h8"/>',
  server: '<rect x="4" y="4" width="16" height="7" rx="2"/><rect x="4" y="13" width="16" height="7" rx="2"/><path d="M8 8h.01m0 9h.01"/>',
  settings: '<path d="M4 6h16M4 12h16M4 18h16M8 4v4m8 2v4m-6 2v4"/>',
  refresh: '<path d="M20 8a8 8 0 1 0 0 8m0-12v5h-5"/>',
  feedback: '<path d="M5 4h14a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2h-9l-5 3v-3a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2Z"/><path d="M8 9h8m-8 4h5"/>',
  problem: '<circle cx="12" cy="12" r="9"/><path d="M12 7v6m0 3v.1"/>',
  idea: '<path d="M9 17c0-3-4-3-4-8a7 7 0 0 1 14 0c0 5-4 5-4 8Zm1 4h4"/>',
  activity: '<path d="M3 12h4l3-7 4 14 3-7h4"/>',
  home: '<path d="m3 11 9-7 9 7m-15-1v10h12V10m-8 10v-5h4v5"/>',
  folder: '<path d="M3 7a2 2 0 0 1 2-2h5l2 2h7a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2Z"/>',
  drive: '<path d="M4 13 6 6h12l2 7v5H4Zm0 0h16m-4 2.5h1"/>',
};

function addDesktopIcon(control, name) {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("aria-hidden", "true");
  svg.setAttribute("class", "chrome-icon");
  svg.innerHTML = desktopIcons[name];
  control.prepend(svg);
}

function bindDesktopChrome(options) {
  const root = document.documentElement;
  const previews = [...document.querySelectorAll("[data-chrome-preview]")];
  const commands = [...document.querySelectorAll("[data-chrome-command]")];
  const menus = [...document.querySelectorAll(".chrome-menu")];
  const results = document.querySelector("[data-saved-workspaces]");
  const workspaceStrip = document.querySelector(".chrome-workspace-strip");
  const layoutItems = document.querySelector(".chrome-layout-grid");
  const layoutSummary = layoutItems.previousElementSibling;
  const previewSummary = document.querySelector("#chrome-preview summary");
  const previewToggle = document.querySelector("#preview-toggle");
  const previewPositionKey = "xfolder.desktop.previewPosition";
  const previewPositions = previews.map(button => button.dataset.chromePreview).filter(mode => mode !== "off");
  const toolbarStatus = document.querySelector(".workspace-status");
  let workspaceNames = [];
  let previewMode = "off";
  let lastPreviewPosition = "shared-right";
  let previewDisabled = true;
  let previewChanging = false;
  try {
    const saved = localStorage.getItem(previewPositionKey);
    if (previewPositions.includes(saved)) lastPreviewPosition = saved;
  } catch {}
  document.querySelectorAll("[data-icon]").forEach(control => addDesktopIcon(control, control.dataset.icon));

  function closeMenus(except) {
    for (const menu of menus) if (menu !== except) menu.open = false;
  }

  function updatePreviewControls() {
    const shown = previewMode !== "off";
    const unavailable = previewDisabled || previewChanging;
    previewToggle.disabled = previewDisabled;
    previewToggle.setAttribute("aria-disabled", String(unavailable));
    previewToggle.setAttribute("aria-pressed", String(shown));
    previewToggle.title = shown ? "隐藏预览" : "显示预览";
    previewSummary.classList.toggle("is-on", shown);
    for (const button of previews) {
      button.disabled = unavailable;
      button.setAttribute("aria-pressed", String(button.dataset.chromePreview === previewMode));
    }
  }

  async function changePreview(mode) {
    if (previewDisabled || previewChanging || mode === previewMode) return;
    previewChanging = true;
    updatePreviewControls();
    try { await options.preview(mode); }
    finally {
      previewChanging = false;
      updatePreviewControls();
    }
  }

  previewToggle.addEventListener("click", () => {
    closeMenus();
    changePreview(previewMode === "off" ? lastPreviewPosition : "off");
  });
  document.addEventListener("pointerdown", event => closeMenus(event.target.closest(".chrome-menu")));
  document.addEventListener("focusin", event => closeMenus(event.target.closest(".chrome-menu")));
  document.addEventListener("keydown", event => {
    if (event.key !== "Escape") return;
    const open = menus.find(menu => menu.open);
    if (!open) return;
    event.preventDefault();
    open.open = false;
    open.querySelector("summary").focus();
  });

  function selectAppearance(attribute, values, fallback) {
    const controls = [...document.querySelectorAll(`button[data-${attribute}]`)];
    const key = `xfolder.desktop.${attribute}`;
    function apply(value) {
      root.dataset[attribute] = value;
      for (const control of controls) control.setAttribute("aria-pressed", String(control.dataset[attribute] === value));
    }
    let saved;
    try { saved = localStorage.getItem(key); } catch {}
    apply(values.includes(saved) ? saved : fallback);
    for (const control of controls) control.addEventListener("click", () => {
      const value = control.dataset[attribute];
      apply(value);
      try { localStorage.setItem(key, value); } catch {}
    });
  }
  selectAppearance("accent", ["blue", "teal", "violet"], "blue");
  selectAppearance("density", ["compact", "standard", "roomy"], "standard");

  const layouts = [...options.layout.options].map(option => {
    const control = document.createElement("button");
    control.type = "button";
    control.className = "chrome-layout-choice";
    const diagram = document.createElement("span");
    diagram.className = "layout-diagram";
    diagram.dataset.layout = option.value;
    diagram.setAttribute("aria-hidden", "true");
    diagram.replaceChildren(...Array.from({ length: options.paneCount(option.value) }, () => document.createElement("i")));
    const label = document.createElement("span");
    label.textContent = option.textContent;
    control.append(diagram, label);
    control.addEventListener("click", () => {
      closeMenus();
      layoutSummary.focus();
      options.layout.value = option.value;
      options.layout.dispatchEvent(new Event("change"));
    });
    layoutItems.append(control);
    return { option, control };
  });

  for (const button of commands) button.addEventListener("click", () => {
    const summary = button.closest(".chrome-menu")?.querySelector("summary");
    closeMenus();
    summary?.focus();
    options.run(button.dataset.chromeCommand);
  });
  for (const button of previews) button.addEventListener("click", () => {
    closeMenus();
    previewSummary.focus();
    changePreview(button.dataset.chromePreview);
  });

  function workspaceButton(name, inMenu) {
    const button = document.createElement("button");
    const label = document.createElement("span");
    button.type = "button";
    button.className = `${inMenu ? "chrome-choice" : "chrome-button chrome-workspace-tab"} chrome-workspace-name`;
    button.dataset.workspaceName = name;
    label.textContent = button.title = name;
    button.append(label);
    button.addEventListener("click", () => {
      closeMenus();
      if (inMenu) document.querySelector("#chrome-workspaces summary").focus();
      options.run(`workspace:${name}`);
    });
    return button;
  }

  return {
    renderWorkspaceNames(names) {
      if (names.length === workspaceNames.length && names.every((name, index) => workspaceNames[index] === name)) return;
      workspaceNames = [...names];
      workspaceStrip.hidden = !names.length;
      workspaceStrip.replaceChildren(...names.map(name => workspaceButton(name, false)));
      results.replaceChildren(...names.map(name => workspaceButton(name, true)));
    },
    render({ preview, hiddenStatus, disabled, actions }) {
      for (const button of [...workspaceStrip.children, ...results.children]) {
        const action = actions.get(`workspace:${button.dataset.workspaceName}`);
        button.disabled = !action || Boolean(action.disabled);
      }
      for (const button of commands) {
        const action = actions.get(button.dataset.chromeCommand);
        button.disabled = !action || Boolean(action.disabled);
        if (button.dataset.chromeCommand === "desktop-toggle") button.hidden = !action || action.disabled;
      }
      previewMode = previewPositions.includes(preview) ? preview : "off";
      if (previewMode !== "off" && previewMode !== lastPreviewPosition) {
        lastPreviewPosition = previewMode;
        try { localStorage.setItem(previewPositionKey, previewMode); } catch {}
      }
      previewDisabled = disabled;
      updatePreviewControls();
      layoutSummary.setAttribute("aria-label", `窗格布局 · ${options.layout.selectedOptions[0]?.textContent ?? ""}`);
      layoutSummary.title = options.layout.selectedOptions[0]?.textContent ?? "";
      for (const { option, control } of layouts) {
        control.disabled = disabled;
        control.setAttribute("aria-pressed", String(option.value === options.layout.value));
      }
      toolbarStatus.hidden = hiddenStatus;
    },
  };
}
