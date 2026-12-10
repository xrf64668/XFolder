"use strict";

function createFilePreview(container, gallery = false) {
  let generation = 0;
  let last;
  function text(tag, content) {
    const node = document.createElement(tag);
    node.textContent = content;
    return node;
  }
  function button(label, run) {
    const control = text("button", label);
    control.type = "button";
    control.addEventListener("click", run);
    return control;
  }
  function hexView(artwork, first, api, current) {
    const controls = document.createElement("form");
    controls.className = "hex-controls";
    const bytes = document.createElement("pre");
    bytes.tabIndex = 0;
    bytes.setAttribute("aria-label", "十六进制与 ASCII");
    const status = text("small", "");
    status.setAttribute("role", "status");
    const jump = document.createElement("input");
    jump.setAttribute("aria-label", "十六进制偏移");
    jump.autocomplete = "off";
    jump.spellcheck = false;
    jump.maxLength = 18;
    jump.placeholder = "0x1000";
    const go = text("button", "跳转");
    go.type = "submit";
    let previous, next, loading = false;
    const back = button("上一页", () => load(previous));
    const forward = button("下一页", () => load(next));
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
  return {
    update(show, pane, snapshot, row, keepEmpty = false) {
      const entry = snapshot?.entries[row];
      show = show && (gallery || keepEmpty || Boolean(entry));
      const key = show ? entry ? `${pane}:${snapshot?.revision}:${row}` : "empty" : "";
      if (key === last) return;
      last = key;
      const ticket = ++generation;
      container.hidden = !show;
      container.replaceChildren();
      if (!show) return;
      if (!entry) {
        const placeholder = text("p", "选择项目以预览");
        placeholder.className = "inspector-empty";
        container.append(placeholder);
        return;
      }
      const artwork = document.createElement("div");
      artwork.className = "inspector-content";
      artwork.setAttribute("aria-label", "预览内容");
      const meta = document.createElement("div");
      meta.className = "inspector-meta";
      const name = text("strong", entry.name);
      name.title = entry.name;
      meta.append(name, text("small", entry.directory ? "文件夹" : entry.hasInfo ? formatSize(entry.size) : "文件"));
      if (entry.hasInfo) {
        meta.append(text("small", dateFormat.format(new Date(entry.modified))));
        if (entry.mode) meta.append(text("small", entry.mode));
      }
      container.append(artwork, meta);
      if (entry.directory || entry.symlink) {
        artwork.append(text("p", entry.symlink ? "符号链接" : "文件夹"));
        return;
      }
      const api = window.go.main.Browser;
      const current = () => ticket === generation;
      const preview = (offset = "") => api.PreviewFile(pane, snapshot.revision, row, offset);
      if (document.documentElement.dataset.platform === "darwin") {
        meta.append(button("完整预览", () => api.QuickLook(pane, snapshot.revision, row)
          .catch(error => { if (current()) artwork.append(text("p", String(error?.message ?? error))); })));
      }
      artwork.append(text("p", "正在加载…"));
      async function load(offset = "") {
        try {
          const data = await preview(offset);
          if (!current()) return;
          if (data.kind === "image" || data.kind === "native") {
            const img = document.createElement("img");
            img.alt = entry.name;
            img.addEventListener("error", () => { if (current()) load("0"); }, { once: true });
            img.src = data.content;
            artwork.replaceChildren(img);
          } else if (data.kind === "audio" || data.kind === "video") {
            const media = document.createElement(data.kind);
            media.controls = true;
            media.preload = "metadata";
            media.setAttribute("aria-label", entry.name);
            media.addEventListener("error", () => { if (current()) load("0"); }, { once: true });
            media.src = data.content;
            artwork.replaceChildren(media);
          } else if (data.kind === "text") {
            artwork.replaceChildren(text("pre", data.content || "空文件"));
            if (data.truncated) artwork.append(text("small", "仅显示文件开头"));
          } else if (data.kind === "hex") {
            hexView(artwork, data, preview, current);
          } else {
            artwork.replaceChildren(text("p", "无法读取此项目的内容"));
          }
        } catch (error) {
          if (current()) artwork.replaceChildren(text("p", String(error?.message ?? error)));
        }
      }
      if (isArchiveEntry(entry)) {
        renderArchiveMembers(artwork, pane, snapshot, row, current, { limit: 80, fallback: () => load("0") });
      } else {
        load();
      }
    },
  };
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
