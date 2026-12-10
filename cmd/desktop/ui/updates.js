"use strict";

function bindReleaseUpdates(dialog) {
  const current = dialog.querySelector("[data-update-current]");
  const latest = dialog.querySelector("[data-update-latest]");
  const status = dialog.querySelector("[role=status]");
  const progress = dialog.querySelector("progress");
  const progressSize = dialog.querySelector(".update-download-size");
  const notes = dialog.querySelector("[data-update-notes]");
  const release = dialog.querySelector("[data-update-release]");
  const download = dialog.querySelector("[data-update-download]");
  const install = dialog.querySelector("[data-update-install]");
  const check = dialog.querySelector("[data-update-check]");
  const close = dialog.querySelector("[data-update-close]");
  let generation = 0;
  let installVersion = "";
  let installing = false;

  const phaseLabels = {
    connecting: "正在连接下载服务…",
    downloading: "正在下载安装包…",
    retrying: "连接中断，正在重试…",
    verifying: "正在校验安装包…",
    preparing: "正在准备安装并核对应用签名…",
    restarting: "正在重启 XFolder…",
  };
  window.runtime.EventsOn("xfolder:update-progress", ({ phase, received, total }) => {
    if (!installing || !dialog.open) return;
    const label = phaseLabels[phase];
    if (label && status.textContent !== label) status.textContent = label;
    if (phase !== "downloading" || total <= 0) return;
    progress.max = total;
    progress.value = received;
    progress.parentElement.hidden = false;
    const percent = Math.floor(100 * received / total);
    progressSize.textContent = `${formatSize(received)} / ${formatSize(total)} · ${percent}%`;
  });

  function link(button, url) {
    button.hidden = !url;
    button.onclick = url ? () => window.runtime.BrowserOpenURL(url) : null;
  }

  async function load() {
    const request = ++generation;
    const active = () => request === generation && dialog.open;
    installVersion = "";
    install.hidden = true;
    progress.parentElement.hidden = true;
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
      if (update.installAvailable) {
        installVersion = update.latestVersion;
        install.hidden = false;
      }
    } catch (error) {
      if (!active()) return;
      status.textContent = String(error?.message ?? error);
      status.classList.add("error");
    } finally {
      if (active()) check.disabled = false;
    }
  }

  install.addEventListener("click", async () => {
    if (!installVersion || install.disabled) return;
    installing = true;
    progress.parentElement.hidden = true;
    check.disabled = close.disabled = release.disabled = download.disabled = install.disabled = true;
    status.classList.remove("error");
    status.textContent = "正在确认更新…";
    try {
      await window.go.main.Browser.InstallUpdate(installVersion);
    } catch (error) {
      installing = false;
      progress.parentElement.hidden = true;
      status.textContent = String(error?.message ?? error);
      status.classList.add("error");
      check.disabled = close.disabled = release.disabled = download.disabled = install.disabled = false;
      if (!download.hidden) download.focus();
    }
  });
  check.addEventListener("click", load);
  close.addEventListener("click", () => dialog.close());
  dialog.addEventListener("cancel", event => { if (close.disabled) event.preventDefault(); });
  return () => {
    if (document.querySelector("dialog[open]")) return;
    dialog.showModal();
    load();
  };
}

const openReleaseUpdates = bindReleaseUpdates(document.querySelector("#release-updates"));
