"use strict";

function createFilePreview(container) {
  let generation = 0;
  let last;
  function text(tag, content) {
    const node = document.createElement(tag);
    node.textContent = content;
    return node;
  }
  return {
    update(show, pane, snapshot, row) {
      const key = show ? `${pane}:${snapshot?.revision}:${row}` : "";
      if (key === last) return;
      last = key;
      const ticket = ++generation;
      container.hidden = !show;
      container.replaceChildren();
      if (!show) return;
      const entry = snapshot?.entries[row];
      if (!entry) {
        container.append(text("p", "选择项目以预览"));
        return;
      }
      const artwork = document.createElement("div");
      artwork.className = "inspector-content";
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
      artwork.append(text("p", "正在加载…"));
      (async () => {
        try {
          const api = window.go.main.Browser;
          const image = await api.PreviewImage(pane, snapshot.revision, row);
          if (ticket !== generation) return;
          if (image) {
            const img = document.createElement("img");
            img.src = image;
            img.alt = entry.name;
            artwork.replaceChildren(img);
            return;
          }
          const preview = await api.PreviewText(pane, snapshot.revision, row);
          if (ticket !== generation) return;
          if (preview.supported) {
            artwork.replaceChildren(text("pre", preview.text || "空文件"));
            if (preview.truncated) artwork.append(text("small", "仅显示文件开头"));
          } else {
            artwork.replaceChildren(text("p", "此文件类型暂无内联预览"));
          }
        } catch (error) {
          if (ticket === generation) artwork.replaceChildren(text("p", String(error?.message ?? error)));
        }
      })();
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
