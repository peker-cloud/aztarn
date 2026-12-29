// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// What every page has: shortcuts, dialogs, copying, and lists.

import { shortcuts } from "./keys.js";
import { rows } from "./list.js";
import { t } from "./text.js";

shortcuts();
for (const list of document.querySelectorAll("[data-list]")) rows(list);

// The sign-in form says the time zone of the browser.
for (const field of document.querySelectorAll("input[data-zone]")) field.value = Intl.DateTimeFormat().resolvedOptions().timeZone;
for (const a of document.querySelectorAll("a[data-zone]")) {
  const to = new URL(a.href);
  to.searchParams.set("zone", Intl.DateTimeFormat().resolvedOptions().timeZone);
  a.href = to.href;
}

document.addEventListener("click", async (e) => {
  const el = e.target.closest?.("[data-dialog], [data-close], [data-copy]");
  if (!el) return;
  if (el.dataset.dialog) {
    const dialog = document.getElementById(el.dataset.dialog);
    if (!dialog) return; // the link leads to a page with the same
    e.preventDefault();
    dialog.showModal();
  } else if ("close" in el.dataset) {
    e.preventDefault();
    el.closest("dialog")?.close();
  } else {
    const from = document.getElementById(el.dataset.copy);
    if (from) tell(await copy(from.value ?? from.textContent) ? t("ui.js.copied") : t("ui.js.not_copied"));
  }
});

/** copy puts a text in the clipboard. Without encryption browsers have no
 *  clipboard, except for this computer. */
export async function copy(text) {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    return false;
  }
}

/** say announces something, also to who does not see it. */
export function say(text) {
  const place = document.getElementById("said");
  if (place) place.textContent = text;
}

// What is shown once is not kept by the browser for the way back.
addEventListener("pagehide", () => {
  for (const el of document.querySelectorAll("[data-once]")) el.textContent = t("ui.js.once");
});

let gone = 0;

/** tell announces something and shows it for a moment. */
export function tell(text) {
  say(text);
  const place = document.getElementById("said");
  if (!place) return;
  place.className = "said";
  clearTimeout(gone);
  gone = setTimeout(() => (place.className = "unseen"), 4000);
}
