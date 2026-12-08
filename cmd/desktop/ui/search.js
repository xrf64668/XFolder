"use strict";

function createPaneSearch(element, index, snapshot, onReveal, onChange) {
  const bar = element.querySelector(".pane-search");
  const input = bar.querySelector(".search-query");
  const mode = bar.querySelector(".search-mode");
  const recursive = bar.querySelector(".search-recursive");
  const results = element.querySelector(".search-results");
  const normal = element.querySelector(".entries");
  const columns = element.querySelector(".columns");
  const empty = element.querySelector(".empty");
  const message = element.querySelector(".message");
  const openButton = element.querySelector("[data-search-open]");
  let generation = 0;
  let timer;
  let searching = false;

  const bridge = () => window.go.main.Browser;

  function feedback(text, error = false) {
    message.textContent = message.title = text;
    message.classList.toggle("error", error);
  }

  function showResults(show) {
    normal.hidden = columns.hidden = show;
    results.hidden = !show;
    empty.hidden = show || (snapshot()?.entries.length ?? 0) > 0;
    element.classList.toggle("search-active", searching);
  }

  function close(restoreFocus = false) {
    if (!searching) return;
    searching = false;
    generation++;
    clearTimeout(timer);
    bridge().CancelSearch(index).catch(() => {});
    bar.hidden = true;
    input.value = "";
    results.replaceChildren();
    showResults(false);
    feedback("");
    onChange();
    if (restoreFocus) openButton.focus();
  }

  function open() {
    if (!snapshot() || snapshot().missingPath) return;
    searching = true;
    bar.hidden = false;
    showResults(Boolean(input.value));
    input.focus();
    input.select();
    onChange();
  }

  function submit() {
    const current = ++generation;
    const view = snapshot();
    const request = { query: input.value, mode: mode.value, recursive: recursive.checked };
    clearTimeout(timer);
    results.replaceChildren();
    const hasQuery = request.mode === "keyword" ? Boolean(request.query.trim()) : Boolean(request.query);
    showResults(hasQuery);
    if (!hasQuery || !view || view.missingPath) {
      bridge().CancelSearch(index).catch(() => {});
      feedback("");
      return;
    }
    feedback("正在搜索…");
    const run = async () => {
      try {
        const result = await bridge().Search(index, view.revision, request);
        if (!searching || generation !== current || snapshot()?.revision !== view.revision) return;
        results.replaceChildren(...result.hits.map(hit => {
          const item = document.createElement("li");
          const button = document.createElement("button");
          const label = document.createElement("span");
          const location = document.createElement("small");
          button.type = "button";
          button.className = "search-result";
          button.title = hit.relative;
          label.textContent = hit.name;
          location.textContent = hit.relative === hit.name ? (hit.directory ? "文件夹" : "当前目录") : hit.relative;
          button.append(label, location);
          button.addEventListener("click", async () => {
            if (!searching || generation !== current || snapshot()?.revision !== view.revision) return;
            try {
              const found = await bridge().RevealSearch(index, view.revision, hit.relative);
              if (!searching || generation !== current) return;
              close();
              onReveal(found);
            } catch (error) {
              if (generation === current) feedback(String(error?.message ?? error), true);
            }
          });
          item.append(button);
          return item;
        }));
        const summary = result.hits.length ? `${result.hits.length} 项匹配` : "没有匹配项";
        feedback([summary, result.limited && "只显示前 1000 项", result.skipped && `${result.skipped} 项无法读取`].filter(Boolean).join(" · "));
      } catch (error) {
        if (generation === current) feedback(String(error?.message ?? error), true);
      }
    };
    if (request.recursive) timer = setTimeout(run, 100);
    else run();
  }

  openButton.addEventListener("click", open);
  bar.querySelector(".search-close").addEventListener("click", () => close(true));
  input.addEventListener("input", event => { if (!event.isComposing) submit(); });
  input.addEventListener("compositionend", submit);
  mode.addEventListener("change", submit);
  recursive.addEventListener("change", submit);
  element.addEventListener("keydown", event => {
    if (!searching || event.isComposing || event.defaultPrevented) return;
    if (event.key === "Escape") {
      event.preventDefault();
      close(true);
    }
    if (event.target === input && event.key === "ArrowDown") {
      event.preventDefault();
      results.querySelector("button")?.focus();
    } else if (event.target === input && event.key === "Enter") {
      event.preventDefault();
      results.querySelector("button")?.click();
    } else if (event.target.matches(".search-result") && ["ArrowDown", "ArrowUp"].includes(event.key)) {
      event.preventDefault();
      const row = event.target.parentElement;
      (event.key === "ArrowDown" ? row.nextElementSibling : row.previousElementSibling)?.firstElementChild.focus();
    }
  });

  function updated(previous, next) {
    openButton.disabled = Boolean(next.missingPath);
    if (!searching) return;
    if (previous?.path !== next.path || previous?.tabId !== next.tabId || next.missingPath) close();
    else if (previous.revision !== next.revision) submit();
    else showResults(Boolean(input.value));
  }

  return { open, close, updated, active: () => searching };
}
