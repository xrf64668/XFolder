"use strict";

function bindPreviewDivider(handle, inspector) {
  const container = handle.parentElement;
  const storageKey = "xfolder.desktop.previewWidth";
  const property = "--workspace-preview-width";
  let width;
  let dragging;

  function apply(next) {
    width = next;
    if (width === undefined) container.style.removeProperty(property);
    else container.style.setProperty(property, `${width}px`);
  }

  function save() {
    try {
      if (width === undefined) localStorage.removeItem(storageKey);
      else localStorage.setItem(storageKey, String(width));
    } catch {}
  }

  try {
    const saved = Number(localStorage.getItem(storageKey));
    if (Number.isFinite(saved) && saved > 0) apply(saved);
  } catch {}

  function actualWidth() { return Math.round(inspector.getBoundingClientRect().width); }

  function commit() {
    const measured = actualWidth();
    if (!measured) return;
    apply(measured);
    save();
  }

  function finish(cancel = false) {
    if (!dragging) return;
    const original = dragging.width;
    dragging = undefined;
    container.classList.remove("resizing-panes");
    if (cancel) apply(original);
    else if (width !== original) commit();
  }

  handle.addEventListener("pointerdown", event => {
    if (event.button !== 0 || dragging) return;
    event.preventDefault();
    handle.focus({ preventScroll: true });
    handle.setPointerCapture(event.pointerId);
    dragging = { pointer: event.pointerId, start: event.clientX, actual: actualWidth(), width };
    container.classList.add("resizing-panes");
  });
  handle.addEventListener("pointermove", event => {
    if (dragging?.pointer !== event.pointerId) return;
    apply(Math.max(1, dragging.actual + dragging.start - event.clientX));
  });
  handle.addEventListener("pointerup", event => {
    if (dragging?.pointer === event.pointerId) finish();
  });
  for (const type of ["pointercancel", "lostpointercapture"]) {
    handle.addEventListener(type, event => {
      if (dragging?.pointer === event.pointerId) finish(true);
    });
  }
  handle.addEventListener("dblclick", () => { apply(undefined); save(); });
  handle.addEventListener("keydown", event => {
    if (event.key === "Escape" && dragging) {
      event.preventDefault();
      finish(true);
    } else if (["ArrowLeft", "ArrowRight"].includes(event.key) && !dragging) {
      event.preventDefault();
      const delta = (event.key === "ArrowLeft" ? 1 : -1) * (event.shiftKey ? 48 : 16);
      apply(Math.max(1, actualWidth() + delta));
      commit();
    }
  });
  const observer = new ResizeObserver(() => {
    if (!handle.getClientRects().length) { finish(true); return; }
    const measured = actualWidth();
    handle.setAttribute("aria-valuenow", String(Math.round(100 * measured / Math.max(1, container.clientWidth))));
  });
  observer.observe(container);
  observer.observe(inspector);
}

function bindPaneDividers(grid, { save, blocked }) {
  const axes = ["rows", "columns"];
  const handles = new Map();
  let tracks = {};
  let dragging;
  let pending = Promise.resolve();

  function matrix() {
    return [...getComputedStyle(grid).gridTemplateAreas.matchAll(/"([^"]+)"/g)]
      .map(match => match[1].trim().split(/\s+/));
  }

  function applyTracks(areas) {
    for (const axis of axes) {
      const count = axis === "rows" ? areas.length : areas[0]?.length;
      const custom = tracks[axis];
      const property = `--custom-pane-${axis}`;
      const value = count > 1 && custom?.length === count
        ? custom.map(weight => `minmax(var(--pane-${axis}-minimum), ${weight}fr)`).join(" ")
        : "";
      if (grid.style.getPropertyValue(property) !== value) grid.style.setProperty(property, value);
    }
  }

  function metrics() {
    const computed = getComputedStyle(grid);
    return {
      rows: computed.gridTemplateRows.split(/\s+/).map(parseFloat),
      columns: computed.gridTemplateColumns.split(/\s+/).map(parseFloat),
    };
  }

  function sync() {
    const areas = matrix();
    if (!areas.length) return;
    applyTracks(areas);
    const sizes = metrics();
    const next = new Set();
    for (const axis of axes) {
      const horizontal = axis === "rows";
      const parallel = horizontal ? sizes.columns : sizes.rows;
      const lengths = sizes[axis];
      if (lengths.some(length => !Number.isFinite(length))) continue;
      const total = lengths.reduce((sum, size) => sum + size, 0);
      let line = 0;
      for (let boundary = 0; boundary < lengths.length - 1; boundary++) {
        line += lengths[boundary];
        let start = 0;
        let offset = 0;
        let span = 0;
        for (let cell = 0; cell <= parallel.length; cell++) {
          const first = horizontal ? areas[boundary]?.[cell] : areas[cell]?.[boundary];
          const second = horizontal ? areas[boundary + 1]?.[cell] : areas[cell]?.[boundary + 1];
          if (first && second && first !== second) {
            if (!span) start = offset;
            span += parallel[cell];
          } else if (span) {
            const key = `${axis}:${boundary}:${cell}`;
            next.add(key);
            const handle = handles.get(key) ?? createHandle(key, axis, boundary);
            handle.style.top = `${horizontal ? line : start}px`;
            handle.style.left = `${horizontal ? start : line}px`;
            handle.style[horizontal ? "width" : "height"] = `${span}px`;
            handle.setAttribute("aria-valuenow", String(Math.round(100 * line / Math.max(1, total))));
            span = 0;
          }
          offset += parallel[cell] ?? 0;
        }
      }
    }
    for (const [key, handle] of handles) {
      if (!next.has(key)) {
        handle.remove();
        handles.delete(key);
      }
    }
  }

  function resize(axis, boundary, lengths, delta) {
    const rootSize = parseFloat(getComputedStyle(document.documentElement).fontSize);
    const configured = parseFloat(getComputedStyle(grid).getPropertyValue(`--pane-${axis}-minimum`));
    const minimum = Math.max(axis === "rows" ? 7 : 9, configured || 0) * rootSize;
    const pair = lengths[boundary] + lengths[boundary + 1];
    if (pair <= minimum * 2) return;
    const before = Math.max(minimum, Math.min(pair - minimum, lengths[boundary] + delta));
    const sizes = [...lengths];
    sizes[boundary] = before;
    sizes[boundary + 1] = pair - before;
    const total = sizes.reduce((sum, size) => sum + size, 0);
    tracks = { ...tracks, [axis]: sizes.map(size => size / total) };
    sync();
  }

  function persist() {
    const layout = grid.dataset.layout;
    const sizes = tracks;
    pending = pending.then(() => save(layout, sizes));
  }

  function finish(cancel = false) {
    if (!dragging) return;
    const initial = dragging.tracks;
    dragging = undefined;
    grid.classList.remove("resizing-panes");
    if (cancel) {
      tracks = initial;
      sync();
    } else if (tracks !== initial) {
      persist();
    }
  }

  function createHandle(key, axis, boundary) {
    const handle = document.createElement("div");
    const horizontal = axis === "rows";
    const coordinate = horizontal ? "clientY" : "clientX";
    handle.className = "pane-divider";
    handle.tabIndex = 0;
    handle.setAttribute("role", "separator");
    handle.setAttribute("aria-orientation", horizontal ? "horizontal" : "vertical");
    handle.setAttribute("aria-label", horizontal ? "调整窗格高度" : "调整窗格宽度");
    handle.setAttribute("aria-valuemin", "0");
    handle.setAttribute("aria-valuemax", "100");
    handle.title = horizontal ? "拖动调整高度，双击恢复等高" : "拖动调整宽度，双击恢复等宽";
    handle.addEventListener("pointerdown", event => {
      if (event.button !== 0 || blocked() || dragging) return;
      event.preventDefault();
      handle.focus({ preventScroll: true });
      handle.setPointerCapture(event.pointerId);
      dragging = { pointer: event.pointerId, start: event[coordinate], lengths: metrics()[axis], tracks };
      grid.classList.add("resizing-panes");
    });
    handle.addEventListener("pointermove", event => {
      if (dragging?.pointer === event.pointerId) resize(axis, boundary, dragging.lengths, event[coordinate] - dragging.start);
    });
    handle.addEventListener("pointerup", event => {
      if (dragging?.pointer === event.pointerId) finish();
    });
    handle.addEventListener("lostpointercapture", event => {
      if (dragging?.pointer === event.pointerId) finish(true);
    });
    handle.addEventListener("dblclick", () => {
      if (blocked()) return;
      tracks = { ...tracks, [axis]: [] };
      sync();
      persist();
    });
    handle.addEventListener("keydown", event => {
      if (event.key === "Escape" && dragging) {
        event.preventDefault();
        finish(true);
        return;
      }
      const backward = horizontal ? "ArrowUp" : "ArrowLeft";
      const forward = horizontal ? "ArrowDown" : "ArrowRight";
      if (![backward, forward].includes(event.key) || blocked() || dragging) return;
      event.preventDefault();
      const before = tracks;
      resize(axis, boundary, metrics()[axis], (event.key === backward ? -1 : 1) * (event.shiftKey ? 48 : 16));
      if (tracks !== before) persist();
    });
    handles.set(key, handle);
    grid.append(handle);
    return handle;
  }

  new ResizeObserver(sync).observe(grid);
  return {
    update(value) {
      finish(true);
      tracks = value ?? {};
      sync();
    },
    settled: () => pending,
  };
}
