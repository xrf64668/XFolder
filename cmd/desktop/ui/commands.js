"use strict";

function bindCommandPreferences(dialog, toolbar, available, hideDefault, updateNativeMenu) {
  const form = dialog.querySelector("form");
  const collections = form.querySelector(".command-collections");
  const command = form.elements.command;
  const keySource = form.elements.keySource;
  const status = form.querySelector("[role=status]");
  const save = form.querySelector("button[type=submit]");
  const mode = form.elements.mode;
  const blank = () => ({ toolbar: [], menu: [], shortcuts: {}, global: [], hideDefaultToolbar: false,
    hideDefaultMenu: false, hideMenuIcons: false, hideMenuSelection: false, collapseQuickLaunches: false });
  const usesMacKeys = () => navigator.userAgent.includes("Macintosh") && document.documentElement.dataset.windowsKeys !== "true";
  let preferences = blank();
  let edit;
  let index = -1;

  function message(text, error = false) {
    status.hidden = !text;
    status.textContent = text;
    status.classList.toggle("error", error);
  }
  function collect() {
    return new Map(available().map(item => [item.id, item]));
  }
  function lookup(items, id) {
    return items.get(id) ?? { label: id, disabled: true, run: () => {} };
  }
  function keyName(event) {
    const code = event.code || (/^[a-z]$/i.test(event.key) ? `Key${event.key.toUpperCase()}` : event.key);
    if (!(event.metaKey || event.ctrlKey || event.altKey)
      || !/^(?:Key[A-Z]|Digit[0-9]|F[0-9]+|Arrow[A-Za-z]+|Space|Period)$/.test(code)) return "";
    return [event.ctrlKey && "Ctrl", event.altKey && "Alt", event.shiftKey && "Shift",
      event.metaKey && "Meta", code].filter(Boolean).join("+");
  }
  function resolved(keys, item) {
    const primary = keys[item.id];
    if (primary) return primary;
    if (!item.defaultKey) return [];
    const [code] = item.defaultKey.split("+").slice(-1);
    const mac = usesMacKeys();
    return [mac && item.defaultKey.startsWith("Primary+Shift") ? `Shift+Meta+${code}`
      : item.defaultKey.replace("Primary", mac ? "Meta" : "Ctrl")];
  }
  function allBindings(items, keys) {
    const result = new Map();
    for (const item of items.values()) {
      for (const key of resolved(keys, item)) {
        if (!key) continue;
        if (result.has(key)) throw new Error(`${key} 已分配给 ${result.get(key).label}`);
        result.set(key, item);
      }
    }
    return result;
  }
  function reserved(key) {
    return /^(?:Ctrl\+Shift\+Arrow|(?:Meta|Ctrl)\+KeyA$|(?:Meta|Ctrl)\+Space$)/.test(key);
  }
  function eventRun(item) {
    if (item.disabled) return;
    Promise.resolve().then(item.run).catch(error => message(String(error?.message ?? error), true));
  }
  function renderToolbar() {
    hideDefault(preferences.hideDefaultToolbar);
    const items = collect();
    updateNativeMenu(preferences.menu.map(slot => ({
      id: slot.command, label: lookup(items, slot.command).label, requiresSelection: lookup(items, slot.command).requiresSelection,
    })));
    let previous = "";
    const signature = JSON.stringify(preferences.toolbar.map(slot => [slot.command, slot.group, lookup(items, slot.command).label]));
    if (toolbar.dataset.signature === signature) {
      [...toolbar.children].forEach((button, index) => { button.disabled = Boolean(lookup(items, preferences.toolbar[index].command).disabled); });
      return;
    }
    toolbar.dataset.signature = signature;
    toolbar.replaceChildren(...preferences.toolbar.map(slot => {
      const item = lookup(items, slot.command);
      const button = document.createElement("button");
      button.type = "button";
      button.textContent = item.label;
      button.disabled = Boolean(item.disabled);
      if (slot.group !== previous) {
        button.classList.add("command-group-start");
        if (slot.group) button.title = slot.group;
        previous = slot.group;
      }
      button.addEventListener("click", () => eventRun(lookup(collect(), slot.command)));
      return button;
    }));
    toolbar.hidden = !toolbar.children.length;
  }
  function renderEditor() {
    const items = collect();
    collections.hidden = mode.value === "keys";
    form.querySelector(".command-keys").hidden = mode.value !== "keys";
    if (mode.value === "keys") {
      const prior = keySource.value;
      keySource.replaceChildren(...[...items.values()].map(item => new Option(item.label, item.id)));
      keySource.value = items.has(prior) ? prior : (items.keys().next().value ?? "");
      setKeyFields(items);
      return;
    }
    form.querySelector("[data-default-toolbar]").hidden = mode.value !== "toolbar";
    form.elements.keepDefaultToolbar.checked = !edit.hideDefaultToolbar;
    form.querySelector("[data-menu-preferences]").hidden = mode.value !== "menu";
    form.querySelector("[data-menu-icon]").hidden = mode.value !== "menu";
    form.elements.keepDefaultMenu.checked = !edit.hideDefaultMenu;
    form.elements.showMenuIcons.checked = !edit.hideMenuIcons;
    form.elements.showMenuSelection.checked = !edit.hideMenuSelection;
    form.elements.expandQuickLaunches.checked = !edit.collapseQuickLaunches;
    const slots = edit[mode.value];
    command.replaceChildren(...[...items.values()].filter(item => !slots.some(slot => slot.command === item.id)).map(item => new Option(item.label, item.id)));
    const select = form.elements.ordered;
    select.replaceChildren(...slots.map((slot, position) => new Option([slot.group, lookup(items, slot.command).label].filter(Boolean).join(" · "), String(position))));
    select.selectedIndex = index;
    form.elements.group.value = slots[index]?.group ?? "";
    form.elements.menuIcon.value = slots[index]?.icon ?? "";
  }
  function setKeyFields(items = collect()) {
    const item = items.get(keySource.value);
    const keys = item ? resolved(edit.shortcuts, item) : [];
    form.elements.primary.value = keys[0] ?? "";
    form.elements.secondary.value = keys[1] ?? "";
    const id = keySource.value;
    const canBeGlobal = ["workspaces", "launch", "shelf", "file-panel", "desktop-toggle"].includes(id) || id.startsWith("launch:");
    form.querySelector("[data-global-shortcuts]").hidden = !["darwin", "windows", "linux"].includes(document.documentElement.dataset.platform) || !canBeGlobal;
    form.elements.globalShortcut.checked = edit.global.includes(id);
  }
  function changeOrder(delta) {
    const rows = edit[mode.value];
    const to = index + delta;
    if (!rows[index] || !rows[to]) return;
    [rows[index], rows[to]] = [rows[to], rows[index]];
    index = to;
    renderEditor();
  }
  form.elements.keepDefaultToolbar.addEventListener("change", () => {
    edit.hideDefaultToolbar = !form.elements.keepDefaultToolbar.checked;
  });
  const menuToggles = {
    keepDefaultMenu: "hideDefaultMenu",
    showMenuIcons: "hideMenuIcons",
    showMenuSelection: "hideMenuSelection",
    expandQuickLaunches: "collapseQuickLaunches",
  };
  for (const [field, option] of Object.entries(menuToggles)) {
    form.elements[field].addEventListener("change", event => { edit[option] = !event.target.checked; });
  }
  mode.addEventListener("change", () => { index = -1; renderEditor(); });
  form.elements.ordered.addEventListener("change", () => { index = form.elements.ordered.selectedIndex; renderEditor(); });
  keySource.addEventListener("change", () => setKeyFields());
  form.elements.globalShortcut.addEventListener("change", () => {
    const id = keySource.value;
    edit.global = edit.global.filter(previous => previous !== id);
    if (form.elements.globalShortcut.checked) edit.global.push(id);
  });
  form.querySelector("[data-command-add]").addEventListener("click", () => {
    if (!command.value) return;
    const rows = edit[mode.value];
    const slot = { command: command.value, group: form.elements.group.value.trim() };
    if (mode.value === "menu") slot.icon = form.elements.menuIcon.value.trim();
    rows.push(slot);
    index = rows.length - 1;
    renderEditor();
  });
  form.elements.group.addEventListener("change", () => {
    const row = edit[mode.value]?.[index];
    if (row) { row.group = form.elements.group.value.trim(); renderEditor(); }
  });
  form.elements.menuIcon.addEventListener("change", event => {
    const row = edit.menu[index];
    if (mode.value === "menu" && row) row.icon = event.target.value.trim();
  });
  form.querySelector("[data-command-up]").addEventListener("click", () => changeOrder(-1));
  form.querySelector("[data-command-down]").addEventListener("click", () => changeOrder(1));
  form.querySelector("[data-command-remove]").addEventListener("click", () => {
    if (index >= 0) edit[mode.value].splice(index, 1);
    index = -1;
    renderEditor();
  });
  form.querySelector("[data-command-reset]").addEventListener("click", () => {
    edit = blank();
    index = -1;
    renderEditor();
  });
  for (const field of ["primary", "secondary"]) {
    const control = form.elements[field];
    control.addEventListener("keydown", event => {
      if (event.key === "Tab" || event.key === "Escape") return;
      event.preventDefault();
      event.stopPropagation();
      if (["Backspace", "Delete"].includes(event.key)) control.value = "";
      else {
        const key = keyName(event);
        if (!key || reserved(key)) return;
        control.value = key;
      }
      edit.shortcuts[keySource.value] = [form.elements.primary.value, form.elements.secondary.value];
    });
  }
  form.querySelector("[data-command-close]").addEventListener("click", () => { if (!save.disabled) dialog.close(); });
  form.addEventListener("submit", async event => {
    event.preventDefault();
    save.disabled = true;
    try {
      allBindings(collect(), edit.shortcuts);
      await window.go.main.Browser.SaveCommandPreferences(edit);
      preferences = edit;
      renderToolbar();
      dialog.close();
    } catch (error) { message(String(error?.message ?? error), true); }
    finally { save.disabled = false; }
  });
  document.addEventListener("keydown", event => {
    if (event.defaultPrevented || event.repeat || event.isComposing || document.querySelector("dialog[open]")) return;
    const key = keyName(event);
    if (!key || reserved(key)) return;
    let item;
    try { item = allBindings(collect(), preferences.shortcuts).get(key); }
    catch { return; }
    if (!item || item.disabled || !item.inputs && event.target.matches?.("input,textarea,select,[contenteditable]")) return;
    event.preventDefault();
    eventRun(item);
  });
  window.go.main.Browser.CommandPreferences().then(saved => {
    preferences = { ...blank(), ...saved, toolbar: saved.toolbar ?? [], menu: saved.menu ?? [], shortcuts: saved.shortcuts ?? {}, global: saved.global ?? [] };
    renderToolbar();
  }).catch(error => message(String(error), true));
  return {
    open(section) {
      if (document.querySelector("dialog[open]")) return;
      if (["toolbar", "menu", "keys"].includes(section)) mode.value = section;
      edit = structuredClone(preferences);
      index = -1;
      message("");
      renderEditor();
      dialog.showModal();
    },
    renderToolbar,
    bindings(items) {
      try { return allBindings(new Map(items.map(item => [item.id, item])), preferences.shortcuts); }
      catch { return new Map(); }
    },
    run(id) {
      const item = collect().get(id);
      if (item && !document.querySelector("dialog[open]")) eventRun(item);
    },
    menu() {
      const items = collect();
      return preferences.menu.map(slot => {
        const item = lookup(items, slot.command);
        return { id: slot.command, label: item.label, group: slot.group, icon: preferences.hideMenuIcons ? "" : slot.icon,
          requiresSelection: item.requiresSelection,
          disabled: item.disabled, run: () => eventRun(item) };
      });
    },
    menuOptions() {
      return { hideDefaults: preferences.hideDefaultMenu, hideIcons: preferences.hideMenuIcons,
        hideSelection: preferences.hideMenuSelection, collapseQuickLaunches: preferences.collapseQuickLaunches };
    },
  };
}
