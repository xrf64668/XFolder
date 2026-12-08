"use strict";

function bindReleaseUpdates(dialog) {
  const current = dialog.querySelector("[data-update-current]");
  const latest = dialog.querySelector("[data-update-latest]");
  const status = dialog.querySelector("[role=status]");
  const notes = dialog.querySelector("[data-update-notes]");
  const release = dialog.querySelector("[data-update-release]");
  const download = dialog.querySelector("[data-update-download]");
  const check = dialog.querySelector("[data-update-check]");
  let generation = 0;

  function link(button, url) {
    button.hidden = !url;
    button.onclick = url ? () => window.runtime.BrowserOpenURL(url) : null;
  }

  async function load() {
    const request = ++generation;
    const active = () => request === generation && dialog.open;
    check.disabled = true;
    status.classList.remove("error");
    status.textContent = "正在检查 GitHub Releases…";
    latest.textContent = "—";
    notes.parentElement.hidden = true;
    notes.textContent = "";
    link(download, "");
    link(release, "https://github.com/xrf64668/XFolder/releases");
    try {
      const api = window.go.main.Browser;
      const installed = await api.ApplicationVersion();
      if (!active()) return;
      current.textContent = installed;
      const update = await api.CheckForUpdates();
      if (!active()) return;
      latest.textContent = update.latestVersion || "—";
      status.textContent = update.updateAvailable ? "发现新版本。"
        : !update.latestVersion ? "GitHub 暂无正式发布。"
          : installed === update.latestVersion ? "当前已是最新版本。" : "当前安装版本高于 GitHub 正式版。";
      if (update.latestVersion) {
        notes.textContent = update.notes || "这个版本未填写更新说明。";
        notes.parentElement.hidden = false;
      }
      link(release, update.releaseURL);
      link(download, update.downloadURL);
    } catch (error) {
      if (!active()) return;
      status.textContent = String(error?.message ?? error);
      status.classList.add("error");
    } finally {
      if (active()) check.disabled = false;
    }
  }

  check.addEventListener("click", load);
  dialog.querySelector("[data-update-close]").addEventListener("click", () => dialog.close());
  return () => {
    if (document.querySelector("dialog[open]")) return;
    dialog.showModal();
    load();
  };
}

const openReleaseUpdates = bindReleaseUpdates(document.querySelector("#release-updates"));
