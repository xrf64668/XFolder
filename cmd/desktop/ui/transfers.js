"use strict";

function bindServerTransfers(panel, api, completed, reconnect) {
  const list = panel.querySelector("ul");
  const toggle = panel.querySelector("[aria-expanded]");
  const clear = panel.querySelector("[data-clear-transfers]");
  const summary = panel.querySelector(".transfer-summary");
  const template = panel.querySelector("template");
  const rows = new Map();
  const labels = { waiting: "等待续传", queued: "等待中", running: "传输中", paused: "已暂停", cancelling: "取消中", cancelled: "已取消", done: "已完成", failed: "失败" };
  const finished = job => ["done", "failed", "cancelled"].includes(job.state);
  let jobs = [];
  let timer, generation = 0;

  function expand(open) {
    toggle.setAttribute("aria-expanded", String(open));
    list.hidden = !open;
    clear.hidden = !open || !jobs.some(finished);
  }
  toggle.onclick = () => expand(list.hidden);
  clear.onclick = () => control("", "clear");

  async function control(id, action) {
    try {
      await api().ControlServerTransfer(id, action);
    } catch (error) {
      if (action === "resume" && String(error).includes("请重新连接原服务器")) {
        reconnect(jobs.find(job => job.id === id));
      } else {
        summary.textContent = String(error);
        return;
      }
    }
    await poll();
  }

  function addRow(job) {
    const row = template.content.firstElementChild.cloneNode(true);
    const direction = job.upload ? "上传" : "下载";
    row.querySelector(".transfer-direction").textContent = direction;
    const label = job.relative || job.name;
    const name = row.querySelector("strong");
    const location = row.querySelector("small");
    const prefix = label.slice(0, -job.name.length);
    if (prefix) {
      const path = document.createElement("span");
      path.className = "transfer-prefix";
      path.textContent = prefix;
      name.append(path);
      const parent = document.createElement("span");
      parent.className = "transfer-parent";
      parent.textContent = prefix + " · ";
      location.append(parent);
    }
    name.append(job.name + (job.folder ? "/" : ""));
    location.append(job.server + " · " + job.directory);
    row.querySelector(".transfer-file").title = label;
    row.querySelector("progress").setAttribute("aria-label", direction + " " + label);
    for (const button of row.querySelectorAll("button")) {
      button.onclick = () => control(job.id, button.dataset.action);
    }
    rows.set(job.id, row);
    list.append(row);
    return row;
  }

  function updateRow(job) {
    const row = rows.get(job.id) || addRow(job);
    const meter = row.querySelector("progress");
    const controls = row.querySelector(".transfer-controls");
    const pause = controls.firstElementChild;
    const paused = job.state === "paused" || job.state === "waiting";
    const known = job.total > 0;
    const full = known && job.bytes >= job.total;
    const percent = known ? Math.min(100, Math.floor(job.bytes / job.total * 100)) + "%" : "";
    const running = job.state === "running";
    row.dataset.state = job.state;
    row.title = job.upload ? job.local + " → " + (job.destination || job.directory) :
      job.directory + " → " + (job.destination || job.local);
    controls.hidden = finished(job) || job.state === "cancelling";
    pause.dataset.action = paused ? "resume" : "pause";
    pause.textContent = job.state === "waiting" && job.restart ? "重传" : paused ? "继续" : "暂停";
    pause.setAttribute("aria-label", pause.textContent + " " + (job.relative || job.name));
    controls.lastElementChild.setAttribute("aria-label", "取消 " + (job.relative || job.name));
    meter.max = known ? job.total : 1;
    if (running && !known) meter.removeAttribute("value");
    else meter.value = job.state === "done" ? meter.max : job.bytes;
    row.querySelector(".transfer-state").textContent = job.folder ?
      (running ? "正在展开…" : job.state === "done" ? "目录已展开" : labels[job.state]) : running ?
      (full ? "正在确认…" : [percent, formatSize(job.speed) + "/s"].filter(Boolean).join(" · ")) :
      [labels[job.state], paused && percent].filter(Boolean).join(" · ");
    meter.hidden = !!job.folder;
    row.querySelector(".transfer-bytes").textContent = job.folder ?
      (job.skipped ? "跳过 " + job.skipped + " 项" : "文件夹") : formatSize(job.bytes) + (known ? " / " + formatSize(job.total) : "");
    const detail = row.querySelector(".transfer-detail");
    detail.title = job.error || "";
    detail.textContent = job.state === "waiting" ?
      [job.error || "连接原服务器后继续", job.restart ? "该任务需要从头传输" : ""].filter(Boolean).join(" · ") :
      job.state === "failed" ? job.error :
      job.recovery ? "原件保留在 " + job.recovery : job.state === "done" && !job.folder ? job.destination : "";
  }

  async function poll(open = false) {
    clearTimeout(timer);
    const request = ++generation;
    let next;
    try {
      next = await api().ServerTransfers();
    } catch (error) {
      if (request !== generation) return;
      summary.textContent = String(error);
      timer = setTimeout(poll, 1500);
      return;
    }
    if (request !== generation) return;
    const previous = new Map(jobs.map(job => [job.id, job.state]));
    jobs = next || [];
    const ids = new Set(jobs.map(job => job.id));
    for (const [id, row] of rows) {
      if (ids.has(id)) continue;
      row.remove();
      rows.delete(id);
    }
    panel.hidden = !jobs.length;
    const active = jobs.filter(job => !finished(job));
    const failed = jobs.filter(job => job.state === "failed").length;
    const paused = jobs.filter(job => job.state === "paused").length;
    const waiting = active.filter(job => job.state === "waiting").length;
    const speed = active.reduce((sum, job) => sum + job.speed, 0);
    summary.textContent = [active.length ? active.length + " 项未完成" : jobs.length + " 项已结束",
      waiting ? waiting + " 项待续传" : "", paused ? paused + " 项暂停" : "", failed ? failed + " 项失败" : "", speed ? formatSize(speed) + "/s" : ""].filter(Boolean).join(" · ");
    const changes = jobs.filter(job => previous.get(job.id) !== job.state);
    for (const job of jobs) {
      if (job.state === "running" || job.state === "paused" || previous.get(job.id) !== job.state) updateRow(job);
    }
    if (changes.length) {
      // Move completed rows to the end without replacing focused controls.
      for (const job of changes.filter(finished)) list.append(rows.get(job.id));
      const firstFinished = list.querySelector('[data-state="done"], [data-state="failed"], [data-state="cancelled"]');
      if (firstFinished) for (const job of changes.filter(j => !finished(j) && !previous.has(j.id))) {
        list.insertBefore(rows.get(job.id), firstFinished);
      }
    }
    expand(open || !list.hidden);
    if (open) list.scrollTop = 0;
    if (active.some(job => job.state !== "waiting" && job.state !== "paused")) timer = setTimeout(poll, 400);
    const done = changes.filter(job => job.state === "done");
    if (done.length) await completed(done);
  }

  return {
    sync: () => poll(),
    async start(request) {
      await api().StartServerTransfers(request);
      await poll(true);
    },
    busy: id => jobs.some(job => job.connection === id && !finished(job)),
    attach(container) {
      expand(false);
      container.prepend(panel);
    },
  };
}
