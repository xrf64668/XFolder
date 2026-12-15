"use strict";

function previewElement(tag, content) {
  const node = document.createElement(tag);
  node.textContent = content;
  return node;
}
function previewButton(label, run) {
  const control = previewElement("button", label);
  control.type = "button";
  control.addEventListener("click", run);
  return control;
}
function renderHexPreview(artwork, first, api, current) {
  const controls = document.createElement("form");
  controls.className = "hex-controls";
  const bytes = document.createElement("pre");
  bytes.tabIndex = 0;
  bytes.setAttribute("aria-label", "十六进制与 ASCII");
  const status = previewElement("small", "");
  status.setAttribute("role", "status");
  const jump = document.createElement("input");
  jump.setAttribute("aria-label", "十六进制偏移");
  jump.autocomplete = "off";
  jump.spellcheck = false;
  jump.maxLength = 18;
  jump.placeholder = "0x1000";
  const go = previewElement("button", "跳转");
  go.type = "submit";
  let previous, next, loading = false;
  const back = previewButton("上一页", () => load(previous));
  const forward = previewButton("下一页", () => load(next));
  controls.append(back, forward, jump, go);
  controls.addEventListener("submit", event => {
    event.preventDefault();
    const value = jump.value.trim().replace(/^0x/i, "");
    if (!/^[0-9a-f]+$/i.test(value)) {
      status.textContent = "请输入十六进制偏移，例如 0x1000。";
      return;
    }
    load("0x" + value);
  });
  function show(page) {
    previous = page.previous;
    next = page.next;
    back.disabled = !previous;
    forward.disabled = !next;
    jump.value = page.offset;
    bytes.textContent = page.content;
    bytes.scrollTop = 0;
    status.textContent = page.end ? `${page.offset}–${page.end}` : "空文件";
  }
  async function load(offset) {
    if (!offset || loading || !current()) return;
    loading = true;
    status.textContent = "正在读取…";
    try {
      const page = await api(offset);
      if (current()) show(page);
    } catch (error) {
      if (current()) status.textContent = String(error?.message ?? error);
    } finally {
      loading = false;
    }
  }
  artwork.classList.add("hex-preview");
  artwork.replaceChildren(controls, status, bytes);
  show(first);
}

function filePreviewSelection(pane, snapshot, row) {
  const entry = snapshot?.entries[row];
  if (entry) return { pane, snapshot, row, entry, parts: [] };
}

async function renderFilePreview(artwork, { pane, snapshot, row, entry, parts }, current, { page, forceHex = false, onContent, openMembers } = {}) {
  const api = window.go.main.Browser;
  const preview = (offset = "") => api.PreviewFile(pane, snapshot.revision, row, offset, parts);
  artwork.classList.remove("hex-preview");
  delete artwork.dataset.previewKind;
  artwork.replaceChildren(previewElement("p", "正在加载…"));

  async function load(hex = false) {
    try {
      const data = await (page === undefined || hex ? preview(hex ? "0" : "") : api.PreviewFullFile(pane, snapshot.revision, row, page, parts));
      if (!current()) return;
      artwork.dataset.previewKind = data.kind;
      if (data.kind === "image" || data.kind === "native") {
        const img = document.createElement("img");
        img.alt = entry.name;
        img.addEventListener("error", () => { if (current()) load(true); }, { once: true });
        img.src = data.content;
        artwork.replaceChildren(img);
      } else if (data.kind === "audio" || data.kind === "video") {
        const media = document.createElement(data.kind);
        media.controls = true;
        media.preload = "metadata";
        media.setAttribute("aria-label", entry.name);
        media.addEventListener("error", () => { if (current()) load(true); }, { once: true });
        media.src = data.content;
        artwork.replaceChildren(media);
      } else if (data.kind === "text") {
        artwork.replaceChildren(previewElement("pre", data.content || "空文件"));
        if (data.truncated) artwork.append(previewElement("small", "仅显示文件开头"));
      } else if (data.kind === "html") {
        const page = document.createElement("iframe");
        page.className = "html-preview";
        page.title = entry.name;
        page.setAttribute("sandbox", "");
        page.referrerPolicy = "no-referrer";
        setPreviewDocument(page, data.content);
        artwork.replaceChildren(page);
        if (data.truncated) artwork.append(previewElement("small", "仅显示文件开头"));
      } else if (data.kind === "hex") {
        renderHexPreview(artwork, data, preview, current);
      } else if (!hex) {
        return load(true);
      } else {
        artwork.replaceChildren(previewElement("p", "无法读取此项目的内容"));
      }
      onContent?.(data.pages ?? 0);
    } catch (error) {
      if (!current()) return;
      if (!hex) return load(true);
        artwork.replaceChildren(previewElement("p", String(error?.message ?? error)));
        delete artwork.dataset.previewKind;
      onContent?.(0);
    }
  }

  if (!forceHex && isArchiveEntry(entry)) {
    await renderArchiveMembers(artwork, pane, snapshot, row, current, {
      limit: page === undefined ? 80 : 300,
      fallback: () => load(true),
      openMembers,
      parts,
    });
    if (current() && !artwork.dataset.previewKind) {
      artwork.dataset.previewKind = "archive";
      onContent?.(0);
    }
  } else {
    await load(forceHex);
  }
}

function createFilePreview(container) {
  let generation = 0;
  let last;
  return {
    update(show, selection, keepEmpty = false) {
      const entry = selection?.entry;
      show = show && (keepEmpty || Boolean(entry));
      const key = show ? selection ? JSON.stringify([selection.pane, selection.snapshot.revision, selection.row, selection.parts]) : "empty" : "";
      if (key === last) return;
      last = key;
      const ticket = ++generation;
      container.hidden = !show;
      container.replaceChildren();
      if (!show) return;
      if (!entry) {
        const placeholder = previewElement("p", "选择项目以预览");
        placeholder.className = "inspector-empty";
        container.append(placeholder);
        return;
      }
      const artwork = document.createElement("div");
      artwork.className = "inspector-content";
      artwork.setAttribute("aria-label", "预览内容");
      const meta = document.createElement("div");
      meta.className = "inspector-meta";
      const name = previewElement("strong", entry.name);
      name.title = entry.name;
      meta.append(name, previewElement("small", entry.directory ? "文件夹" : entry.hasInfo ? formatSize(entry.size) : "文件"));
      if (entry.hasInfo) {
        meta.append(previewElement("small", dateFormat.format(new Date(entry.modified))));
        if (entry.mode) meta.append(previewElement("small", entry.mode));
      }
      container.append(artwork, meta);
      if (entry.directory || entry.symlink) {
        artwork.append(previewElement("p", entry.symlink ? "符号链接" : "文件夹"));
        return;
      }

      const actions = document.createElement("div");
      actions.className = "inspector-actions";
      actions.append(previewButton("完整预览", () => openFullFilePreview(selection)));
      container.append(actions);
      renderFilePreview(artwork, selection, () => ticket === generation);
    },
  };
}

function bindFullFilePreview(dialog) {
  const title = dialog.querySelector("h2");
  const viewport = dialog.querySelector(".full-preview-viewport");
  const artwork = viewport.querySelector(".inspector-content");
  const zoomOut = dialog.querySelector("[data-preview-zoom-out]");
  const zoomIn = dialog.querySelector("[data-preview-zoom-in]");
  const fit = dialog.querySelector("[data-preview-zoom-fit]");
  const scaleLabel = dialog.querySelector("[data-preview-scale]");
  const hex = dialog.querySelector("[data-preview-hex]");
  const system = dialog.querySelector("[data-preview-system]");
  const extract = dialog.querySelector("[data-preview-extract]");
  const copy = dialog.querySelector("[data-preview-copy]");
  const textPanel = dialog.querySelector(".full-preview-text");
  const textArea = dialog.querySelector("[data-preview-text]");
  const source = dialog.querySelector("[data-preview-text-source]");
  const status = dialog.querySelector("[role=status]");
  const pages = dialog.querySelector(".full-preview-pages");
  const pageLabel = dialog.querySelector("[data-preview-page]");
  const previous = dialog.querySelector("[data-preview-previous]");
  const next = dialog.querySelector("[data-preview-next]");
  const zoomLevels = [.25, .5, .75, 1, 1.25, 1.5, 2, 3, 4, 6];
  const fitLevel = zoomLevels.indexOf(1);
  const api = () => window.go.main.Browser;
  let session;
  let request = 0;
  let totalPages = 0;
  let page = 0;
  let zoom = fitLevel;
  let forceHex = false;

  function report(message, error = false) {
    status.textContent = message;
    status.hidden = !message;
    status.classList.toggle("error", error);
  }
  function applyZoom() {
    if (!dialog.open) return;
    const factor = zoomLevels[zoom];
    const styles = getComputedStyle(viewport.firstElementChild);
    const horizontalPadding = parseFloat(styles.paddingLeft) + parseFloat(styles.paddingRight);
    const availableWidth = Math.max(1, viewport.offsetWidth - horizontalPadding);
    const availableHeight = Math.max(1, viewport.offsetHeight - parseFloat(styles.paddingTop) - parseFloat(styles.paddingBottom));
    artwork.style.setProperty("--preview-scale", String(factor));
    artwork.style.setProperty("--preview-space", `${Math.max(1, viewport.clientWidth - horizontalPadding)}px`);
    artwork.style.setProperty("--preview-height", `${availableHeight}px`);
    const media = artwork.querySelector("img,video,audio");
    if (media) {
      const width = media.naturalWidth || media.videoWidth;
      const height = media.naturalHeight || media.videoHeight;
      const fitWidth = width && height ? Math.min(availableWidth, availableHeight * width / height)
        : Math.min(availableWidth, 400);
      media.style.width = `${Math.max(1, Math.floor(fitWidth * factor))}px`;
    }
    scaleLabel.value = `${factor * 100}%`;
    zoomOut.disabled = zoom === 0;
    zoomIn.disabled = zoom === zoomLevels.length - 1;
    fit.disabled = zoom === fitLevel;
  }
  function setZoom(level) {
    const midX = viewport.scrollLeft + viewport.clientWidth / 2;
    const midY = viewport.scrollTop + viewport.clientHeight / 2;
    const oldWidth = viewport.scrollWidth;
    const oldHeight = viewport.scrollHeight;
    zoom = Math.max(0, Math.min(zoomLevels.length - 1, level));
    applyZoom();
    if (level === fitLevel) {
      viewport.scrollTo(0, 0);
    } else {
      viewport.scrollLeft = midX * (viewport.scrollWidth / Math.max(1, oldWidth)) - viewport.clientWidth / 2;
      viewport.scrollTop = midY * (viewport.scrollHeight / Math.max(1, oldHeight)) - viewport.clientHeight / 2;
    }
  }
  new ResizeObserver(applyZoom).observe(viewport);
  zoomOut.addEventListener("click", () => setZoom(zoom - 1));
  zoomIn.addEventListener("click", () => setZoom(zoom + 1));
  fit.addEventListener("click", () => setZoom(fitLevel));
  dialog.addEventListener("keydown", event => {
    if (event.defaultPrevented || event.target.matches("input, textarea, select, video, audio") || event.metaKey || event.ctrlKey || event.altKey) return;
    if (event.code === "Space" && !event.target.closest("button")) {
      event.preventDefault();
      if (!event.repeat) dialog.close();
      return;
    }
    if (!["+", "=", "-", "0"].includes(event.key)) return;
    event.preventDefault();
    setZoom(event.key === "0" ? fitLevel : event.key === "-" ? zoom - 1 : zoom + 1);
  });
  function loadPage(index) {
    page = index;
    const ticket = ++request;
    const current = () => dialog.open && ticket === request;
    previous.disabled = next.disabled = true;
    extract.disabled = false;
    renderFilePreview(artwork, session, current, {
      page,
      forceHex,
      onContent(count) {
        totalPages = count;
        pages.hidden = count < 2;
        pageLabel.value = `${page + 1} / ${count}`;
        previous.disabled = page <= 0;
        next.disabled = page + 1 >= totalPages;
        const media = artwork.querySelector("img,video");
        media?.addEventListener(media.tagName === "IMG" ? "load" : "loadedmetadata", applyZoom, { once: true });
        applyZoom();
      },
      openMembers() {
        const { pane, snapshot, row } = session;
        dialog.close();
        openArchive(pane, snapshot, [row], true);
      },
    });
    viewport.scrollTo(0, 0);
  }
  previous.addEventListener("click", () => loadPage(page - 1));
  next.addEventListener("click", () => loadPage(page + 1));
  hex.addEventListener("click", () => {
    forceHex = !forceHex;
    hex.setAttribute("aria-pressed", String(forceHex));
    textPanel.hidden = true;
    report("");
    loadPage(page);
  });
  system.addEventListener("click", () => {
    const { pane, snapshot, row, parts } = session;
    api().QuickLook(pane, snapshot.revision, row, parts).catch(error => report(String(error?.message ?? error), true));
  });
  dialog.querySelector("[data-preview-hide-text]").addEventListener("click", () => {
    textPanel.hidden = true;
    extract.focus();
  });
  extract.addEventListener("click", async () => {
    const ticket = request;
    const current = () => dialog.open && ticket === request;
    const { pane, snapshot, row, parts } = session;
    report("正在提取文字…");
    extract.disabled = true;
    try {
      let result;
      const kind = artwork.dataset.previewKind;
      if (kind === "hex") {
        result = { text: artwork.querySelector("pre")?.textContent, source: "当前十六进制页" };
      } else if (kind === "archive") {
        const items = await api().PreviewArchive(pane, snapshot.revision, row, parts, 10000);
        const names = (items ?? []).slice(0, 10000).map(item => item.name + (item.directory ? "/" : ""));
        result = { text: names.join("\n"), source: "归档目录", truncated: Boolean(items?.at(-1)?.truncated) || items?.length > names.length };
      } else {
        const position = artwork.querySelector("video")?.currentTime ?? -1;
        result = await api().ExtractPreviewText(pane, snapshot.revision, row, position, parts);
      }
      if (!current()) return;
      if (!result.text?.trim()) {
        report("没有找到可提取的文字。");
        return;
      }
      textArea.value = result.text;
      source.textContent = result.source + (result.truncated ? " · 部分内容" : "");
      textPanel.hidden = false;
      textArea.scrollTop = 0;
      report("");
      textArea.focus();
    } catch (error) {
      if (current()) report(String(error?.message ?? error), true);
    } finally {
      if (current()) extract.disabled = false;
    }
  });
  copy.addEventListener("click", async () => {
    const active = session;
    try {
      const copied = await window.runtime.ClipboardSetText(textArea.value);
      if (session === active && dialog.open) report(copied === false ? "未能复制文字。" : "已复制文字。", copied === false);
    } catch (error) {
      if (session === active && dialog.open) report(String(error?.message ?? error), true);
    }
  });
  dialog.querySelector("[data-preview-close]").addEventListener("click", () => dialog.close());
  dialog.addEventListener("close", () => {
    if (dialog.open) return;
    request++;
    session = undefined;
    artwork.replaceChildren();
  });
  return selection => {
    if (document.querySelector("dialog[open]:not(#servers[data-docked='true'])")) return;
    session = selection;
    const { name } = selection.entry;
    title.textContent = title.title = name;
    system.hidden = document.documentElement.dataset.platform !== "darwin";
    textPanel.hidden = pages.hidden = true;
    textArea.value = "";
    extract.disabled = false;
    zoom = fitLevel;
    forceHex = false;
    hex.setAttribute("aria-pressed", "false");
    report("");
    dialog.showModal();
    loadPage(0);
    applyZoom();
  };
}

const openFullFilePreview = bindFullFilePreview(document.querySelector("#full-file-preview"));

async function previewSelectedItem(selection) {
  if (!selection) return;
  const { entry, pane, snapshot, row, parts } = selection;
  if (entry.directory || entry.symlink) {
    await window.go.main.Browser.QuickLook(pane, snapshot.revision, row, parts);
    return;
  }
  openFullFilePreview(selection);
}

function bindFileHashes(dialog) {
  const status = dialog.querySelector("[role=status]");
  const body = dialog.querySelector(".hash-results");
  const compare = dialog.querySelector("[data-hash-compare]");
  let selection;
  let generation = 0;
  async function run(path = "") {
    const ticket = ++generation;
    status.textContent = "正在计算…";
    status.classList.remove("error");
    body.replaceChildren();
    compare.disabled = true;
    try {
      const { pane, revision, rows } = selection;
      const result = await window.go.main.Browser.HashFiles(pane, revision, rows, path);
      if (ticket !== generation) return;
      status.textContent = result.length === 2
        ? result[0].digests.every((digest, i) => digest.value === result[1].digests[i].value) ? "两个文件内容一致" : "两个文件内容不同"
        : result[0].path;
      for (const file of result) {
        const label = document.createElement("strong");
        label.textContent = folderName(file.path);
        label.title = file.path;
        const list = document.createElement("dl");
        for (const digest of file.digests) {
          const algorithm = document.createElement("dt");
          const value = document.createElement("dd");
          algorithm.textContent = digest.algorithm;
          value.textContent = digest.value;
          list.append(algorithm, value);
        }
        body.append(label, list);
      }
    } catch (error) {
      if (ticket !== generation) return;
      status.textContent = String(error?.message ?? error);
      status.classList.add("error");
    } finally {
      if (ticket === generation) compare.disabled = false;
    }
  }
  dialog.querySelector("[data-hash-close]").addEventListener("click", () => dialog.close());
  dialog.addEventListener("close", () => { if (!dialog.open) generation++; });
  compare.addEventListener("click", async () => {
    compare.disabled = true;
    try {
      const path = await window.go.main.Browser.ChooseLocalFile();
      if (path && dialog.open) await run(path);
    } catch (error) {
      status.textContent = String(error?.message ?? error);
      status.classList.add("error");
    } finally {
      compare.disabled = false;
    }
  });
  return (pane, revision, rows) => {
    selection = { pane, revision, rows };
    compare.hidden = rows.length !== 1;
    dialog.showModal();
    run();
  };
}
