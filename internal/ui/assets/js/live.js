// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// The live panel. The server sends the rows of this page that changed; here
// they are written in place. While somebody uses the list its rows keep their
// place, and what is new waits until it is asked for.

import { say } from "./app.js";
import { Format, absent } from "./format.js";
import { rows as reach } from "./list.js";
import { Stream } from "./stream.js";
import { shape } from "./svg.js";
import { readable, t } from "./text.js";

const byID = (id) => document.getElementById(id);
const page = byID("live").dataset;
const format = new Format(document.documentElement.lang, t("ui.js.months"), page.zone);
const body = byID("rows");
const list = reach(body);

let skew = 0; // from the clock of the browser to that of the server
const now = () => Date.now() + skew;

const write = (el, text) => {
  if (el.textContent !== text) el.textContent = text;
};

// The rows. order is what the page would show; shown is what it shows.

const states = {
  trying: t("ui.js.state.trying"), early: t("ui.js.state.early"), confirmed: t("ui.js.state.confirmed"),
  terminating: t("ui.js.state.terminating"), failed: t("ui.js.state.failed"), closed: t("ui.js.state.closed"),
};

let order = [];
let total = Number.NaN; // not known until the first event
const data = new Map(); // rows by ID
const shown = new Map(); // elements by ID, with their row and whether it is over
let column = null;

const cellOf = (tr, i) => tr.cells[i];

function make(id) {
  const tr = document.createElement("tr");
  tr.dataset.row = id;
  for (let i = 0; i < 9; i++) tr.append(document.createElement("td"));
  const link = document.createElement("a");
  link.href = page.call.replace(/-$/, id);
  link.append(document.createElement("time"));
  link.firstChild.className = "time";
  cellOf(tr, 0).append(link);
  for (const i of [4, 7]) cellOf(tr, i).className = "number";
  for (const i of [5, 6]) {
    const bars = document.createElement("div");
    bars.className = "bars";
    const svg = shape("svg", { viewBox: "0 0 120 6", preserveAspectRatio: "none", "aria-hidden": "true" });
    svg.append(shape("rect", { width: 120, height: 6 }), shape("rect", { width: 0, height: 6 }));
    bars.append(svg, document.createElement("span"));
    cellOf(tr, i).append(bars);
  }
  return tr;
}

function party(td, text) {
  write(td, text === "" ? absent : readable(text));
  if (text === "") td.title = t("ui.js.absent");
  else td.removeAttribute("title");
}

/** packets draws a direction against the larger one of the call. */
function packets(td, totals, most) {
  const [svg, text] = td.firstChild.children;
  svg.lastChild.setAttribute("width", totals ? (120 * totals.packets) / most : 0);
  write(text, totals ? t("ui.js.live.packets", format.number(totals.packets), format.number(totals.lost)) : absent);
  if (totals) text.removeAttribute("title");
  else text.title = t("ui.js.absent");
}

function fill(x, row) {
  x.row = row;
  const { tr } = x;
  tr.querySelector("time").dateTime = row.first_at;
  party(cellOf(tr, 1), row.caller);
  party(cellOf(tr, 2), row.callee);
  const { from_caller: there = null, from_callee: back = null } = row.media ?? {};
  const most = Math.max(there?.packets ?? 0, back?.packets ?? 0, 1);
  packets(cellOf(tr, 5), there, most);
  packets(cellOf(tr, 6), back, most);
  write(cellOf(tr, 7), format.number(row.messages));
  write(cellOf(tr, 8), row.nodes.map(readable).join(", "));
  mark(x, x.over ?? states[row.state]);
  elapsed(x);
}

/** mark writes the state, and what is to know about the row. */
function mark(x, state) {
  const td = cellOf(x.tr, 3);
  const text = x.row.partial ? `${state} ${t("ui.js.live.partial")}` : state;
  if (td.textContent === text) return;
  td.replaceChildren(state);
  if (!x.row.partial) return;
  const badge = document.createElement("span");
  badge.className = "badge";
  badge.textContent = t("ui.js.live.partial");
  td.append(" ", badge);
}

function elapsed(x) {
  if (!x.over) write(cellOf(x.tr, 4), format.duration(now() - Date.parse(x.row.first_at)));
}

/** finish keeps a row in its place that is not followed any more. */
function finish(x, why) {
  if (x.over) return;
  x.over = why;
  x.tr.classList.add("over");
  mark(x, why);
}

function starts() {
  let first = now();
  for (const x of shown.values()) first = Math.min(first, Date.parse(x.row.first_at));
  column = format.over(first, now());
  write(byID("start"), t("ui.js.live.start", column.heading()));
  for (const x of shown.values()) write(x.tr.querySelector("time"), column.cell(x.row.first_at));
}

// In use is the focus inside, or a pointer that moved there a moment ago: one
// that somebody left over the list of a screen on the wall holds nothing.

const rests = 60_000; // ms
let pointed = 0;
let leaving = 0;
const inUse = () => body.contains(document.activeElement) || Date.now() - pointed < rests;
const free = () => {
  clearTimeout(leaving);
  leaving = setTimeout(settle, 500);
};
body.addEventListener("pointermove", () => (pointed = Date.now()));
body.addEventListener("pointerover", () => (pointed = Date.now()));
body.addEventListener("pointerleave", () => {
  pointed = 0;
  free();
});
body.addEventListener("focusout", free);

/** settle shows the order that the server has, or says what waits for it. */
function settle() {
  const fresh = order.filter((id) => !shown.has(id)).length;
  const same = order.length === shown.size && [...body.children].every((tr, i) => tr.dataset.row === order[i]);
  if (!same && (!inUse() || shown.size === 0)) arrange();
  const button = byID("show");
  button.hidden = same || !inUse();
  write(button, fresh > 0 ? t("ui.js.live.new", format.number(fresh)) : t("ui.js.live.order"));
  if (fresh > 0 && !button.hidden) announce(fresh);
  write(byID("shown"), t("ui.js.live.shown", format.number([...shown.values()].filter((x) => !x.over).length), format.number(total)));
  byID("none").hidden = shown.size > 0;
  byID("calls").hidden = shown.size === 0;
}

function arrange() {
  const chosen = document.activeElement?.closest("#rows [data-row]")?.dataset.row;
  const keep = new Set(order);
  for (const [id, x] of shown) {
    if (keep.has(id) && !x.over) continue;
    x.tr.remove();
    shown.delete(id);
  }
  let at = body.firstChild;
  for (const id of order) {
    let x = shown.get(id);
    if (!x) {
      x = { tr: make(id), row: null, over: null };
      shown.set(id, x);
      fill(x, data.get(id));
    }
    if (x.tr === at) at = at.nextSibling;
    else body.insertBefore(x.tr, at);
  }
  while (at) {
    const next = at.nextSibling;
    at.remove(); // those that came with the page
    at = next;
  }
  starts();
  list.refresh();
  if (chosen && shown.has(chosen) && !body.contains(document.activeElement)) shown.get(chosen).tr.focus({ preventScroll: true });
}

byID("show").addEventListener("click", (e) => {
  pointed = 0;
  arrange();
  settle();
  if (e.detail === 0) body.querySelector('[tabindex="0"]')?.focus(); // with the keyboard
});

const every = 10_000; // ms between two announcements
let said = 0;

function announce(n) {
  if (Date.now() - said < every) return;
  said = Date.now();
  say(t("ui.js.live.said", format.number(n)));
}

function change({ rows, order: ids, gone = [], total: n, active }) {
  for (const row of rows) {
    data.set(row.id, row);
    const x = shown.get(row.id);
    if (x && x.over) { // it is in the list again
      x.over = null;
      x.tr.classList.remove("over");
    }
    if (x) fill(x, row);
  }
  if (ids) order = ids;
  const keep = new Set(order);
  for (const id of gone) if (shown.has(id)) finish(shown.get(id), states.closed);
  for (const id of data.keys()) if (!keep.has(id)) data.delete(id);
  for (const [id, x] of shown) if (!keep.has(id)) finish(x, t("ui.js.live.rest"));
  total = n;
  write(byID("active"), format.number(active));
  settle();
}

// The chart, in the units of the server.

const high = 100;
const step = 10;
const bar = 8;
const series = [
  ["answered", "answered", "code:200", t("ui.js.live.answered")],
  ["failed", "failed", "code:>=300 -code:487", t("ui.js.live.failed")],
  ["cancelled", "cancelled", "code:487", t("ui.js.live.cancelled")],
  ["other", "other", "", t("ui.js.live.other")],
  ["in_progress", "going", "", t("ui.js.live.going")],
]; // the name of the values, the class, the search and the title

function searched(text, at) {
  const time = (ms) => new Date(ms).toISOString().replace(".000Z", "Z");
  return `${page.search}?${new URLSearchParams({ q: text, from: time(at), to: time(at + 60_000) })}`;
}

function numbers({ today, today_from: from, minutes, last_week: week, reason }) {
  const kpi = byID("today");
  write(kpi, format.number(today ?? Number.NaN));
  if (today === null) kpi.title = t("ui.js.absent");
  else kpi.removeAttribute("title");
  write(byID("today-from"), t("ui.js.live.today.from", format.time(from)));
  byID("no-counts").hidden = reason === null;
  write(byID("reason"), reason ?? "");
  byID("no-week").hidden = reason !== null || week !== null;

  const n = minutes.in_progress.length;
  const start = Date.parse(minutes.from);
  const at = (i) => start + i * 60_000;
  const sums = Array.from({ length: n }, (_, i) => series.reduce((sum, [name]) => sum + (minutes[name]?.[i] ?? 0), 0));
  const most = Math.max(...sums, ...(week ?? []));
  const height = (v) => (high * v) / Math.max(most, 1);
  const times = format.over(start, at(n - 1));
  write(byID("most"), format.number(most));
  write(byID("first"), format.time(start));
  write(byID("last"), format.time(at(n - 1)));

  const drawn = [];
  const table = [];
  for (let i = 0; i < n; i++) {
    let top = high;
    const tr = document.createElement("tr");
    const cell = (text, query) => {
      const td = document.createElement("td");
      td.className = "number";
      if (query === undefined) td.textContent = text;
      else {
        const a = document.createElement("a");
        a.href = searched(query, at(i));
        a.textContent = text;
        td.append(a);
      }
      tr.append(td);
      return td;
    };
    cell(times.cell(at(i)), "").className = "time";
    for (const [name, className, query, title] of series) {
      const v = minutes[name]?.[i];
      if (v === undefined) {
        cell(absent).title = t("ui.js.absent");
        continue;
      }
      cell(format.number(v), v > 0 && query !== "" ? query : undefined);
      if (v === 0) continue;
      top -= height(v);
      const rect = shape("rect", { class: className, x: i * step + 1, y: top, width: bar, height: height(v) });
      if (name !== "in_progress") rect.dataset.href = searched(query, at(i));
      rect.append(shape("title", {}, t("ui.js.live.chart.tip", times.cell(at(i)), title, format.number(v))));
      drawn.push(rect);
    }
    if (week) cell(format.number(week[i]));
    else cell(absent).title = t("ui.js.absent");
    table.push(tr);
  }
  if (week) {
    const points = week.flatMap((v, i) => [`${i * step},${high - height(v)}`, `${(i + 1) * step},${high - height(v)}`]);
    drawn.push(shape("polyline", { class: "week", points: points.join(" ") }));
  }
  byID("chart").replaceChildren(...drawn);
  // Somebody can be reading the table: a link keeps the focus.
  const place = byID("minutes");
  const focus = place.contains(document.activeElement) ? document.activeElement.href : "";
  place.replaceChildren(...table);
  if (focus) [...place.querySelectorAll("a")].find((a) => a.href === focus)?.focus({ preventScroll: true });
}

byID("chart").addEventListener("click", (e) => {
  const { href } = e.target.closest("[data-href]")?.dataset ?? {};
  if (href) location.assign(href);
});

// The nodes, in the sidebar.

const connections = {
  connected: t("ui.js.node.connected"), receiving: t("ui.js.node.receiving"), idle: t("ui.js.node.idle"),
  disconnected: t("ui.js.node.disconnected"), revoked: t("ui.js.node.revoked"),
};

function offset(ns) {
  if (ns === null) return t("ui.js.node.no_offset");
  const size = Math.abs(ns / 1e6);
  if (size < 0.05) return t("ui.js.node.offset", "0 ms");
  const digits = size < 9.95 && format.decimal(size, 1).slice(-1) !== "0" ? 1 : 0;
  return t("ui.js.node.offset", `${ns < 0 ? "-" : "+"}${format.decimal(size, digits)} ms`);
}

function nodes(all) {
  byID("no-nodes").hidden = all.length > 0;
  byID("nodes").replaceChildren(...all.map((n) => {
    const li = document.createElement("li");
    const part = (name, text, className) => {
      const el = document.createElement(name);
      el.className = className;
      el.textContent = text;
      li.append(el);
    };
    part("span", "", ["connected", "receiving"].includes(n.connection) ? "dot" : "dot off");
    part("b", readable(n.id), "");
    part("span", connections[n.connection], "caption");
    part("span", t("ui.js.node.calls", format.number(n.active)), "caption");
    part("span", offset(n.offset_ns), "caption");
    return li;
  }));
}

// The stream.

let current = false;
let refusal = ""; // the last one, until it connects

function follow(state, when, code) {
  current = state === "current";
  if (current) refusal = "";
  else refusal ||= code ?? "";
  const place = byID("current");
  place.hidden = current;
  byID("moving").classList.toggle("live", current);
  if (current) return;
  const text = refusal && !when ? t("ui.js.live.refused", refusal) : t("ui.js.live.old", when ? format.exact(when.getTime() + skew) : absent);
  write(place.lastElementChild, text);
}

new Stream(page.panel, {
  hello: ({ version, now: at }) => {
    if (version !== page.version) location.reload(); // another collector, with other rows
    skew = Date.parse(at) - Date.now();
  },
  view: (all) => {
    change({ ...all, order: all.rows.map((r) => r.id) });
    performance.mark("live"); // the first data can be read (SC-001)
  },
  update: change,
  counts: numbers,
  nodes,
  pace: ({ every_ms: ms }) => (byID("slow").hidden = ms < 1000),
}, follow);

setInterval(() => {
  if (!current || document.hidden) return;
  for (const x of shown.values()) elapsed(x);
  if (!byID("show").hidden) settle(); // the pointer may rest since a while
}, 1000);
