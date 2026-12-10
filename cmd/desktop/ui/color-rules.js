"use strict";

function basicColorMatch(entry, kind, rule) {
  if (rule.kind && rule.kind !== kind) return false;
  const name = entry.name.toLowerCase();
  if (rule.contains && rule.nameMatch !== "regex") {
    const pattern = rule.contains.toLowerCase();
    if (rule.nameMatch === "starts" ? !name.startsWith(pattern) : rule.nameMatch === "ends" ? !name.endsWith(pattern)
      : rule.nameMatch === "equals" ? name !== pattern : !name.includes(pattern)) return false;
  }
  if (rule.extensions && (entry.directory || !rule.extensions.split(",").some(suffix => name.endsWith("." + suffix.trim().replace(/^\./, "").toLowerCase())))) return false;
  if ((rule.minBytes || rule.maxBytes) && (entry.directory || !entry.hasInfo)) return false;
  if (rule.minBytes && entry.size < rule.minBytes || rule.maxBytes && entry.size > rule.maxBytes) return false;
  const modified = entry.modified.slice(0, 10);
  if ((rule.after || rule.before) && !entry.hasInfo) return false;
  return !(rule.after && modified < rule.after || rule.before && modified > rule.before);
}

const timeUnits = { s: 1, m: 60, h: 3600, d: 86400, w: 604800 };

function colorComparison(condition, actual) {
  const expression = condition?.trim();
  if (!expression) return true;
  const match = expression.match(/^(>=|<=|>|<|=)?\s*(\d+(?:\.\d+)?)\s*([smhdw]?)$/);
  if (!match || !Number.isFinite(actual)) return false;
  const [, operator, value, suffix] = match;
  const expected = Number(value) * (timeUnits[suffix] ?? 1);
  switch (operator) {
    case ">": return actual > expected;
    case "<": return actual < expected;
    case "<=": return actual <= expected;
    case "=": return actual === expected;
    default: return actual >= expected;
  }
}

function colorMetadataRequest(entry, kind, preferences) {
  if (!preferences.enabled || !entry.hasInfo) return null;
  const request = { dates: false, pixels: false, duration: false, patterns: [] };
  for (const rule of preferences.rules ?? []) {
    if (!basicColorMatch(entry, kind, rule)) continue;
    request.dates ||= Boolean(rule.createdAge || rule.addedAge);
    request.pixels ||= !entry.directory && Boolean(rule.width || rule.height);
    request.duration ||= !entry.directory && Boolean(rule.duration);
    if (rule.nameMatch === "regex" && rule.contains && !request.patterns.includes(rule.contains)) request.patterns.push(rule.contains);
  }
  return request.dates || request.pixels || request.duration || request.patterns.length ? request : null;
}

function fileColorsFor(entry, kind, preferences, details) {
  let text = "";
  let background = "";
  if (!preferences.enabled) return { text, background };
  const now = Date.now() / 1000;
  const age = timestamp => timestamp ? now - timestamp : NaN;
  for (const rule of preferences.rules ?? []) {
    if (!basicColorMatch(entry, kind, rule)) continue;
    if (rule.nameMatch === "regex" && rule.contains && !details?.matches?.includes(rule.contains)) continue;
    if (!colorComparison(rule.modifiedAge, age(entry.hasInfo ? Date.parse(entry.modified) / 1000 : 0))) continue;
    if (!colorComparison(rule.createdAge, age(details?.created)) || !colorComparison(rule.addedAge, age(details?.added))) continue;
    if (!colorComparison(rule.width, details?.width || NaN) || !colorComparison(rule.height, details?.height || NaN)) continue;
    if (!colorComparison(rule.duration, details?.duration || NaN)) continue;
    text = rule.text || text;
    background = rule.background || background;
    if (!preferences.combine) break;
  }
  return { text, background };
}

function bindColorRules(dialog, updated) {
  const form = dialog.querySelector("form");
  const fields = form.querySelector(".file-color-fields");
  const advanced = fields.querySelector(".color-advanced");
  const rules = form.elements.rule;
  const status = form.querySelector("[role=status]");
  const save = form.querySelector("button[type=submit]");
  const api = () => window.go.main.Browser;
  let draft;
  let saved = {};
  let editing = -1;

  function report(message) {
    status.textContent = message;
    status.hidden = !message;
  }
  function edit(index) {
    editing = index;
    const item = draft.rules[index];
    for (const control of fields.querySelectorAll("[name]")) {
      control.value = item?.[control.name] || "";
    }
    advanced.open = [...advanced.querySelectorAll("input")].some(control => control.value !== "");
    form.querySelector("[data-color-remove]").disabled = !item;
    rules.replaceChildren(new Option("新规则", "-1"), ...draft.rules.map((rule, position) => new Option(rule.name, String(position))));
    rules.value = String(index);
  }
  function commitRule() {
    const item = Object.fromEntries([...fields.querySelectorAll("[name]")].map(control => [
      control.name, control.type === "number" ? Number(control.value) : control.value.trim(),
    ]));
    if (!item.name) {
      return;
    }
    if (editing < 0) {
      draft.rules.push(item);
      edit(draft.rules.length - 1);
    } else {
      draft.rules[editing] = item;
      edit(editing);
    }
  }
  async function start() {
    saved = await api().FileColors();
    updated(saved);
  }
  rules.addEventListener("change", () => edit(Number(rules.value)));
  form.querySelector("[data-color-add]").addEventListener("click", commitRule);
  form.querySelector("[data-color-remove]").addEventListener("click", () => {
    draft.rules.splice(editing, 1);
    edit(-1);
  });
  form.querySelector("[data-color-up]").addEventListener("click", () => {
    if (editing <= 0) return;
    commitRule();
    [draft.rules[editing], draft.rules[editing - 1]] = [draft.rules[editing - 1], draft.rules[editing]];
    edit(editing - 1);
  });
  form.querySelector("[data-color-close]").addEventListener("click", () => { if (!save.disabled) dialog.close(); });
  form.addEventListener("submit", async event => {
    event.preventDefault();
    if (save.disabled) return;
    commitRule();
    for (const name of ["enabled", "selected", "combine"]) draft[name] = form.elements[name].checked;
    save.disabled = true;
    try {
      await api().SaveFileColors(draft);
      saved = draft;
      updated(saved);
      dialog.close();
    } catch (error) { report(String(error?.message ?? error)); }
    finally { save.disabled = false; }
  });
  start().catch(() => {});
  return () => {
    if (document.querySelector("dialog[open]")) return;
    draft = { ...saved, rules: (saved.rules ?? []).map(item => ({ ...item })) };
    for (const name of ["enabled", "selected", "combine"]) form.elements[name].checked = Boolean(draft[name]);
    edit(-1);
    report("");
    dialog.showModal();
  };
}
