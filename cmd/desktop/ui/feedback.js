"use strict";

function bindFeedback(dialog) {
  const issues = "https://github.com/xrf64668/XFolder/issues";
  const form = dialog.querySelector("form");
  const fields = form.elements;
  const status = dialog.querySelector("[role=status]");
  const submit = dialog.querySelector("[type=submit]");
  const close = dialog.querySelector("[data-feedback-close]");
  const result = dialog.querySelector("[data-feedback-result]");
  const link = result.querySelector("button");
  let sending = false;

  function updateFields() {
    fields.body.placeholder = fields.category.value === "problem"
      ? "请描述操作步骤、实际结果和预期结果" : "你希望改进什么？在什么场景下会用到？";
  }

  function open(url) {
    try {
      window.runtime.BrowserOpenURL(url);
    } catch {
      status.textContent = "无法打开浏览器，请访问 " + url;
    }
  }

  form.onchange = updateFields;
  dialog.querySelector("[data-feedback-list]").onclick = () => open(issues);
  close.onclick = () => dialog.close();
  dialog.oncancel = event => { if (sending) event.preventDefault(); };
  dialog.onclose = () => {
    form.reset();
    result.hidden = true;
    fields.editor.hidden = false;
    close.textContent = "取消";
    submit.hidden = false;
    status.textContent = "";
  };

  form.onsubmit = async event => {
    event.preventDefault();
    if (sending || !result.hidden || submit.disabled) return;
    sending = true;
    fields.editor.disabled = submit.disabled = close.disabled = true;
    submit.textContent = "提交中…";
    status.textContent = "";
    try {
      const number = await window.go.main.Browser.SubmitFeedback({
        category: fields.category.value, title: fields.subject.value, body: fields.body.value,
        includeEnvironment: fields.include.checked,
      });
      fields.editor.hidden = true;
      result.hidden = false;
      link.textContent = "查看 Issue #" + number + " ↗";
      link.onclick = () => open(issues + "/" + number);
      submit.hidden = true;
      close.textContent = "完成";
      link.focus();
    } catch (error) {
      status.textContent = String(error?.message ?? error);
    } finally {
      sending = false;
      fields.editor.disabled = submit.disabled = close.disabled = false;
      submit.textContent = "提交反馈";
    }
  };

  return async () => {
    if (document.querySelector("dialog[open]:not(#servers[data-docked='true'])")) return;
    submit.disabled = true;
    dialog.showModal();
    try {
      dialog.querySelector("[data-feedback-environment]").textContent = await window.go.main.Browser.FeedbackEnvironment();
      updateFields();
      submit.disabled = false;
    } catch {
      status.textContent = "无法加载反馈设置，请关闭后重试。";
    }
  };
}

const openFeedback = bindFeedback(document.querySelector("#feedback"));
