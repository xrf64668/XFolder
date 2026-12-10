"use strict";

function createDirectoryTree(pane, { read, open, clearSelection }) {
  const expanded = new Set();
  let nextID = 0;

  function attach(item, parts, revision, current) {
    const key = JSON.stringify(parts);
    const name = parts.at(-1);
    const button = document.createElement("button");
    const branch = document.createElement("ul");
    let request = 0;
    branch.id = `directory-branch-${pane}-${++nextID}`;
    button.type = "button";
    button.className = "archive-disclosure directory-disclosure";
    button.textContent = "›";
    button.setAttribute("aria-controls", branch.id);
    branch.className = "directory-branch";
    branch.setAttribute("aria-label", `${name} 的内容`);
    item.classList.add("archive-row");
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
            childButton.title = entry.name;
            childIcon.className = `entry-icon ${fileKind(entry.name, entry.directory)}`;
            childIcon.classList.toggle("link", entry.symlink);
            childIcon.setAttribute("aria-hidden", "true");
            childName.textContent = entry.name;
            childButton.append(childIcon, childName);
            childButton.addEventListener("click", event => {
              clearSelection();
              if (event.detail === 0 && current()) open(revision, childParts);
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
      } else {
        expanded.add(key);
      }
      present();
      if (!branch.hidden) load();
    });
    present();
    if (!branch.hidden) load();
  }
  return { attach, clear: () => expanded.clear() };
}
