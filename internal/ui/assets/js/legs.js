// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// The legs of a call in progress: the same section that the server writes,
// from the same values.

import { absent } from "./format.js";
import { readable, t } from "./text.js";

const make = (name, className, ...inside) => {
  const el = document.createElement(name);
  if (className) el.className = className;
  el.append(...inside);
  return el;
};

/** value writes a value, or that it is not known. */
function value(text) {
  if (text) return readable(text);
  const none = make("span", "", absent);
  none.title = t("ui.js.absent");
  return none;
}

const link = (text, address) => {
  const a = make("a", "", text);
  a.href = address;
  return a;
};

function table(rows, columns) {
  const head = make("tr", "", ...columns.map((text) => {
    const th = make("th", "", text);
    th.scope = "col";
    return th;
  }));
  const body = rows.map(({ href, open, cells }) => {
    const tr = make("tr", "", ...cells.map(({ value: text, notes }, i) => {
      const td = make("td", /^[4-6]\d\d$/.test(text ?? "") ? "error-code" : "");
      if (i === 0) {
        const a = link(text, href);
        a.setAttribute("aria-label", t("ui.js.legs.open", text));
        td.append(a);
      } else {
        td.append(value(text));
      }
      td.append(...(notes ?? []).map((x) => make("span", "note", readable(x))));
      return td;
    }));
    if (open) tr.setAttribute("aria-current", "true");
    return tr;
  });
  const all = make("table", "legs", make("thead", "", head), make("tbody", "", ...body));
  all.setAttribute("aria-labelledby", "legs-title");
  const place = make("div", "scroll", all);
  place.tabIndex = 0;
  place.setAttribute("role", "region");
  place.setAttribute("aria-labelledby", "legs-title");
  return place;
}

/** folded is what opens with a click, and stays as it was. */
function folded(id, title, open, ...inside) {
  const el = make("details", "body", make("summary", "", title), ...inside);
  el.id = id;
  el.open = open;
  return el;
}

/** showLegs draws the section when it says something else than before. */
export function showLegs(place, legs) {
  const text = JSON.stringify(legs);
  if (!place || place.dataset.shown === text) return;
  const first = place.dataset.shown === undefined;
  place.dataset.shown = text;
  if (first && legs.rows.length === place.querySelectorAll("tbody tr").length && legs.rows.length === 0) return;
  const open = new Set([...place.querySelectorAll("details[open]")].map((x) => x.id));
  const list = make("dl", "pairs", ...legs.methods.flatMap(({ term, value: said }) => [make("dt", "", readable(term)), make("dd", "", readable(said))]));
  if (legs.rows.length === 0) {
    place.replaceChildren(folded("methods", t("ui.js.legs.none"), open.has("methods"), list));
    return;
  }
  const title = make("h2", "", t("ui.js.legs.title"));
  title.id = "legs-title";
  const whole = link(t("ui.js.legs.whole"), legs.whole);
  whole.className = "button";
  whole.id = "whole";
  const inside = [make("header", "", title, whole), table(legs.rows, t("ui.js.legs.columns").split("|")), ...legs.notes.map((x) => make("p", "body secondary", readable(x)))];
  if (legs.links.length > 0) {
    inside.push(folded("evidence", t("ui.js.legs.evidence", legs.links.length), open.has("evidence"), make("ul", "links", ...legs.links.map((k) => make("li", "", make("h3", "", readable(k.title)),
      ...k.lines.map((l) => make("p", "", readable(l.text), ...(l.messages ?? []).flatMap((m) => [" ", link(readable(m.text), m.href)]))))))));
  }
  if (legs.methods.length > 0) inside.push(folded("methods", t("ui.js.legs.methods"), open.has("methods"), list));
  place.replaceChildren(...inside);
}
