// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// The alerts that fire. The server sends the list again when something in it
// changed, as the page has it; here it takes the place of the one before.

import { say } from "./app.js";
import { Format, absent } from "./format.js";
import { rows } from "./list.js";
import { Stream } from "./stream.js";
import { t } from "./text.js";
import { made } from "./tree.js";

const place = document.getElementById("alerts");
const format = new Format(document.documentElement.lang, t("ui.js.months"), place.dataset.zone);
const list = rows(place);

// What has the focus keeps it: the same alert, or the same button of it.
const pathOf = (el) => {
  const row = el?.closest("[data-row]");
  if (!row || !place.contains(row)) return null;
  return { row: row.dataset.row, at: el === row ? -1 : [...row.querySelectorAll("a")].indexOf(el) };
};

let shown = "";

function put({ list: tree, active, said, version }) {
  if (version !== place.dataset.version) location.reload(); // another collector, with other pages
  const now = JSON.stringify(tree);
  if (now !== shown) {
    const before = pathOf(document.activeElement);
    const aside = [...place.querySelectorAll(".scroll")].map((x) => x.scrollLeft);
    place.replaceChildren(...tree.map(made));
    [...place.querySelectorAll(".scroll")].forEach((x, i) => (x.scrollLeft = aside[i] ?? 0));
    list.refresh();
    if (before) {
      const row = place.querySelector(`[data-row="${CSS.escape(before.row)}"]`);
      (before.at < 0 ? row : row?.querySelectorAll("a")[before.at])?.focus({ preventScroll: true });
    }
    shown = now;
  }
  const count = document.getElementById("alert-count");
  if (count) {
    count.hidden = active === "";
    count.lastElementChild.textContent = active;
  }
  if (said) say(said);
}

let refusal = "";

new Stream(place.dataset.stream, { alerts: put }, (state, when, code) => {
  const old = document.getElementById("current");
  old.hidden = state === "current";
  if (state === "current") {
    refusal = "";
    return;
  }
  refusal ||= code ?? "";
  old.lastElementChild.textContent = refusal && !when ? t("ui.js.live.refused", refusal) : t("ui.js.live.old", when ? format.exact(when.getTime()) : absent);
});
