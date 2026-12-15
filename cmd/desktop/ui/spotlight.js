"use strict";

async function startSpotlight() {
  const panel = document.querySelector("#spotlight");
  const form = panel.querySelector("form");
  const results = panel.querySelector(".spotlight-results");
  const status = panel.querySelector("[role=status]");
  const search = form.querySelector("button[type=submit]");
  const close = form.querySelector("[data-spotlight-close]");
  const scope = form.elements.scope;
  const directory = form.elements.folder;
  const field = form.elements.field;
  const bridge = () => window.go.main.Browser;
  const refreshFontScale = () => bridge().FontScale().then(applyAppFontScale).catch(() => {});
  window.addEventListener("focus", refreshFontScale);
  refreshFontScale();
  const preferences = ["scope", "folder", "field", "join", "extension", "uti", "keepOpen", "pinned", "thumbnail"];
  let running = false;
  let acting = false;
  let closing = false;
  let preferencesReady = false;
  let pendingPreferences = Promise.resolve();
  let previewObserver;
  let initialTag = "";

  function message(text, error = false) {
    status.textContent = text;
    status.hidden = !text;
    status.classList.toggle("error", error);
  }
  function directoryVisibility() {
    directory.closest("label").hidden = scope.value !== "folder";
  }
  function pin() {
    bridge().PinSpotlight(form.elements.pinned.checked).catch(error => message(String(error), true));
  }
  function prefs() {
    return Object.fromEntries(preferences.map(key => {
      const control = form.elements[key];
      return [key, control.type === "checkbox" ? control.checked : control.value];
    }));
  }
  function persist() {
    if (initialTag) return Promise.resolve();
    const current = prefs();
    pendingPreferences = pendingPreferences.catch(() => {}).then(() => bridge().SaveSpotlightPreferences(current));
    return pendingPreferences;
  }
  async function dismiss() {
    if (closing) return;
    if (running) {
      await bridge().CancelOperation().catch(() => {});
      return;
    }
    closing = true;
    previewObserver?.disconnect();
    if (preferencesReady) await persist().catch(() => {});
    await bridge().CloseSpotlightWindow();
  }
  scope.addEventListener("change", directoryVisibility);
  form.elements.pinned.addEventListener("change", pin);
  close.addEventListener("click", dismiss);
  form.addEventListener("change", event => {
    if (preferences.includes(event.target.name)) initialTag = "";
    if (preferencesReady && preferences.includes(event.target.name)) persist().catch(error => message(String(error), true));
  });
  document.addEventListener("keydown", event => {
    if (event.key === "Escape" || event.metaKey && event.key.toLowerCase() === "w") {
      event.preventDefault();
      dismiss();
    }
  });
  form.addEventListener("submit", async event => {
    event.preventDefault();
    if (running || acting || closing) return;
    if (preferencesReady) persist().catch(error => message(String(error), true));
    running = true;
    search.disabled = true;
    close.textContent = "取消";
    message("正在查询 Spotlight 索引…");
    previewObserver?.disconnect();
    results.replaceChildren();
    try {
      const useTag = initialTag && form.elements.terms.value === initialTag;
      const query = { ...prefs(), terms: useTag ? "" : form.elements.terms.value,
        exactTag: useTag ? initialTag : "", excluded: form.elements.excluded.value };
      const hits = await bridge().Spotlight(query);
      if (closing) return;
      const thumbnail = form.elements.thumbnail.value;
      results.dataset.thumbnail = thumbnail;
      if (thumbnail) {
        previewObserver = new IntersectionObserver((records, observer) => {
          for (const record of records) {
            if (!record.isIntersecting) continue;
            const row = record.target;
            observer.unobserve(row);
            bridge().SpotlightThumbnail(row.dataset.mediaPath).then(data => {
              if (!data || !row.isConnected) return;
              const image = document.createElement("img");
              image.src = data;
              image.alt = "";
              row.prepend(image);
            }).catch(() => {});
          }
        }, { root: results });
      }
      for (const hit of hits) {
        const row = document.createElement("li");
        const title = document.createElement("strong");
        const path = document.createElement("small");
        title.textContent = hit.name;
        path.textContent = hit.path;
        path.title = hit.path;
        const commands = document.createElement("div");
        for (const [action, label] of Object.entries({ current: "定位", tab: "新标签", window: "新窗口", preview: "预览", finder: "访达" })) {
          const button = document.createElement("button");
          button.type = "button";
          button.textContent = label;
          button.addEventListener("click", async () => {
            if (acting || closing || running) return;
            acting = button.disabled = true;
            try {
              await bridge().SpotlightAction(0, hit.path, action);
              if (["current", "tab", "window"].includes(action) && !form.elements.keepOpen.checked && !form.elements.pinned.checked) await dismiss();
            } catch (error) {
              message(String(error?.message ?? error), true);
            } finally {
              acting = button.disabled = false;
            }
          });
          commands.append(button);
        }
        row.append(title, path, commands);
        results.append(row);
        if (thumbnail && !hit.directory && /\.(?:png|jpe?g|gif|webp)$/i.test(hit.name)) {
          row.dataset.mediaPath = hit.path;
          previewObserver.observe(row);
        }
      }
      message(hits.length === 300 ? "只显示前 300 项" : hits.length ? `${hits.length} 项结果` : "没有匹配的索引结果");
    } catch (error) {
      message(String(error?.message ?? error), true);
    } finally {
      running = search.disabled = false;
      close.textContent = "关闭";
    }
  });
  search.disabled = true;
  try {
    const [saved, path, tag] = await Promise.all([bridge().SpotlightPreferences(),
      bridge().SpotlightDefaultFolder(), bridge().SpotlightInitialTag()]);
    if (closing) return;
    for (const key of preferences) {
      const control = form.elements[key];
      if (control.type === "checkbox") control.checked = Boolean(saved[key]);
      else if (key === "folder") control.value = saved[key] || path;
      else control.value = saved[key];
    }
    initialTag = tag;
    if (tag) {
      scope.value = "all";
      field.value = "tag";
      form.elements.terms.value = tag;
      form.elements.extension.value = form.elements.uti.value = "";
    }
    directoryVisibility();
    preferencesReady = true;
    pin();
    form.elements.terms.focus();
  } catch (error) {
    message(String(error?.message ?? error), true);
  } finally {
    search.disabled = false;
    if (initialTag && !closing) form.requestSubmit();
  }
}

startSpotlight();
