"use strict";

function createDirectoryTree(pane, { read, open, click, preview, collapse }) {
  const expanded = new Set();
  const rowsByButton = new WeakMap();
  let nextID = 0;

  function attach(item, parts, revision, current) {
    const key = JSON.stringify(parts);
    const name = parts.at(-1);
    const button = document.createElement("button");
    const branch = document.createElement("ul");
    let request = 0;
    branch.id = `directory-branch-${pane}-${++nextID}`;
    button.type = "button";
    button.className = "entry-disclosure directory-disclosure";
    button.setAttribute("aria-controls", branch.id);
    branch.className = "directory-branch";
    branch.setAttribute("aria-label", `${name} 的内容`);
    item.classList.add("entry-with-disclosure");
    item.prepend(button);
    item.append(branch);

    function present() {
      const visible = expanded.has(key);
      branch.hidden = !visible;
      button.setAttribute("aria-expanded", String(visible));
      button.setAttribute("aria-label", `${visible ? "折叠" : "展开"} ${name}`);
      button.title = button.getAttribute("aria-label");
    }

    function message(text) {
      const line = document.createElement("li");
      line.className = "directory-branch-message";
      line.textContent = text;
      branch.replaceChildren(line);
    }

    async function load() {
      const ticket = ++request;
      message("正在读取…");
      try {
        const entries = await read(revision, parts);
        if (request !== ticket || !current() || branch.hidden) return;
        if (!entries?.length) {
          message("空文件夹");
          return;
        }
        branch.replaceChildren();
        let rendered = 0;
        function appendBatch() {
          const rows = document.createDocumentFragment();
          const end = Math.min(entries.length, rendered + 180);
          for (; rendered < end; rendered++) {
            const entry = entries[rendered];
            const child = document.createElement("li");
            const childButton = document.createElement("button");
            const childIcon = document.createElement("span");
            const childName = document.createElement("span");
            const childParts = [...parts, entry.name];
            childButton.className = "directory-tree-entry entry-name";
            childButton.type = "button";
            childButton.draggable = entry.hasInfo;
            childButton.title = entry.name;
            childButton.setAttribute("aria-pressed", "false");
            rowsByButton.set(childButton, { entry, parts: childParts });
            childIcon.className = `entry-icon ${fileKind(entry.name, entry.directory)}`;
            childIcon.classList.toggle("link", entry.symlink);
            childIcon.setAttribute("aria-hidden", "true");
            childName.className = "file-name-label";
            childName.textContent = entry.name;
            childButton.append(childIcon, childName);
            childButton.addEventListener("click", event => {
              if (!current()) return;
              click(event, entry, childParts, childButton);
              if (event.detail === 0) open(revision, childParts);
            });
            childButton.addEventListener("keydown", event => {
              if (event.code !== "Space" || event.metaKey || event.ctrlKey || event.altKey || entry.directory || entry.symlink) return;
              event.preventDefault();
              if (!event.repeat && current()) preview(entry, childParts, childButton);
            });
            childButton.addEventListener("dblclick", () => { if (current()) open(revision, childParts); });
            child.append(childButton);
            if (entry.directory && !entry.symlink && childParts.length < 64) attach(child, childParts, revision, current);
            rows.append(child);
          }
          branch.append(rows);
          if (rendered < entries.length) {
            const line = document.createElement("li");
            const more = document.createElement("button");
            more.type = "button";
            more.className = "directory-branch-more";
            more.textContent = `显示更多（剩余 ${entries.length - rendered} 项）`;
            more.addEventListener("click", () => {
              line.remove();
              appendBatch();
            });
            line.append(more);
            branch.append(line);
          }
        }
        appendBatch();
      } catch (error) {
        if (request === ticket && current() && !branch.hidden) message(String(error?.message ?? error));
      }
    }

    button.addEventListener("click", () => {
      if (expanded.has(key)) {
        expanded.delete(key);
        request++;
        collapse(branch);
      } else {
        expanded.add(key);
      }
      present();
      if (!branch.hidden) load();
    });
    present();
    if (!branch.hidden) load();
  }
  return { attach, getRow: button => rowsByButton.get(button), clear: () => expanded.clear() };
}
