"use strict";

const defaultAppFontScale = "100";
const supportedAppFontScales = new Set(["80", "90", defaultAppFontScale, "110", "120", "130", "140"]);
const previewDocuments = new WeakMap();
let appFontScale = defaultAppFontScale;

function normalizedAppFontScale(value) {
  return supportedAppFontScales.has(value) ? value : defaultAppFontScale;
}

function setPreviewDocument(frame, content) {
  previewDocuments.set(frame, content);
  // Zoom inside the sandboxed document so fixed-size text scales on older WebKit too.
  frame.srcdoc = appFontScale === defaultAppFontScale ? content
    : `${content}<style>:root { zoom: ${appFontScale}% !important; }</style>`;
}

function applyAppFontScale(value) {
  const next = normalizedAppFontScale(value);
  if (next === appFontScale) return;
  appFontScale = next;
  document.documentElement.style.setProperty("--app-font-size", `${appFontScale}%`);
  for (const frame of document.querySelectorAll("iframe.html-preview")) {
    const content = previewDocuments.get(frame);
    if (content !== undefined) setPreviewDocument(frame, content);
  }
}
