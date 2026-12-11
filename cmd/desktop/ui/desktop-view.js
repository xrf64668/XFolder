"use strict";

function createDesktopView(element, index, navigate, reveal, onError, changeView) {
  const selector = element.querySelector(".view-mode");
  const icon = element.querySelector(".pane-view-icon");
  const listing = element.querySelector(".listing");
  const parent = element.querySelector(".column-parent");
  const children = element.querySelector(".column-children");
  const gallery = element.querySelector(".gallery-preview");
  const galleryPreview = createFilePreview(gallery);
  let sequence = 0;
  let currentMode = "list";

  const bridge = () => window.go.main.Browser;

  selector.addEventListener("change", () => changeView(selector.value));

  function setColumn(container, title, items, action) {
    const label = text("p", title);
    const list = document.createElement("ul");
    list.replaceChildren(...items.map(item => {
      const row = document.createElement("li");
      const button = text("button", item.name);
      button.type = "button";
      button.title = item.name;
      if (item.current) button.setAttribute("aria-current", "true");
      if (item.directory) button.classList.add("column-folder");
      button.addEventListener("click", () => action(item));
      row.append(button);
      return row;
    }));
    container.replaceChildren(label, list);
  }

  function update(view, row, searching) {
    if (!view) return;
    const mode = view.viewMode || "list";
    const previous = currentMode;
    const next = searching || view.missingPath ? "list" : mode;
    currentMode = next;
    selector.value = mode;
    selector.disabled = searching || Boolean(view.missingPath);
    if (icon.dataset.mode !== mode) {
      icon.replaceChildren();
      addDesktopIcon(icon, mode);
      icon.dataset.mode = mode;
    }
    const ticket = ++sequence;
    listing.dataset.view = next;
    parent.hidden = children.hidden = next !== "columns";
    galleryPreview.update(next === "gallery", filePreviewSelection(index, view, row), true);
    if (next === "columns") {
      if (previous !== "columns") setColumn(parent, "上级目录", [], () => {});
      setColumn(children, "子目录", [], () => {});
      bridge().Columns(index, view.revision, row).then(result => {
        if (ticket !== sequence) return;
        setColumn(parent, result.parentDir ? folderName(result.parentDir) : "上级目录", result.parent, item => {
          if (!item.current && ticket === sequence) navigate("go", item.path, true);
        });
        const entry = view.entries[row];
        if (isArchiveEntry(entry)) {
          const members = document.createElement("div");
          members.className = "column-archive";
          children.replaceChildren(text("p", entry.name), members);
          renderArchiveMembers(members, index, view, row, () => members.isConnected && ticket === sequence);
          return;
        }
        setColumn(children, result.childDir ? folderName(result.childDir) : "子目录", result.children, item => {
          if (ticket !== sequence) return;
          bridge().RevealSearch(index, view.revision, item.path).then(found => {
            if (ticket === sequence) reveal(found);
          }).catch(error => { if (ticket === sequence) onError(error); });
        });
      }).catch(error => { if (ticket === sequence) onError(error); });
    }
  }

  return { update, mode: () => currentMode };
}
