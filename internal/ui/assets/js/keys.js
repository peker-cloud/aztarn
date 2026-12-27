// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Shortcuts. An element names its own in data-key, such as "g l", so that
// every one has a visible control too. They are off with data-shortcuts="off"
// on the page, and never work while somebody writes.

const wait = 1200; // ms between the two keys of a pair

const writes = (el) => el instanceof HTMLElement && (el.isContentEditable || el.matches("textarea, select, input:not([type=checkbox], [type=radio], [type=button], [type=submit])"));

export function shortcuts(root = document) {
  if (document.documentElement.dataset.shortcuts === "off") return;
  let first = "";
  let timer = 0;
  root.addEventListener("keydown", (e) => {
    if (e.defaultPrevented || e.ctrlKey || e.altKey || e.metaKey || e.isComposing || writes(e.target) || document.querySelector("dialog[open]")) return;
    const pair = first ? `${first} ${e.key}` : "";
    clearTimeout(timer);
    first = "";
    const el = find(pair) ?? find(e.key);
    if (el) {
      e.preventDefault();
      if (writes(el)) {
        el.focus();
        el.select?.();
      } else {
        el.click();
      }
      return;
    }
    if (e.key.length === 1 && document.querySelector(`[data-key^="${CSS.escape(e.key)} "]`)) {
      first = e.key;
      timer = setTimeout(() => (first = ""), wait);
    }
  });
}

function find(keys) {
  if (!keys) return null;
  for (const el of document.querySelectorAll(`[data-key="${CSS.escape(keys)}"]`)) {
    if (!el.disabled && el.checkVisibility()) return el;
  }
  return null;
}
