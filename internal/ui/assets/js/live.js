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

// The findings so far, for those who chose to see findings.
const withFindings = page.findings !== undefined;
const trunks = page.trunks && new Map(Object.entries(JSON.parse(page.trunks)));
const columns = 9 + (trunks ? 1 : 0) + (withFindings ? 1 : 0);
const severities = ["info", "notice", "warning", "critical"];
const severity = { info: t("ui.js.severity.info"), notice: t("ui.js.severity.notice"), warning: t("ui.js.severity.warning"), critical: t("ui.js.severity.critical") };
const rules = { "media.one-way": t("ui.js.rule.one_way"), "media.none": t("ui.js.rule.none") };

function make(id) {
  const tr = document.createElement("tr");
  tr.dataset.row = id;
  for (let i = 0; i < columns; i++) tr.append(document.createElement("td"));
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

/** way writes both trunks of a call; empty without any. */
function way({ trunk_in: from, trunk_out: to, trunk_hidden: hidden }) {
  const other = hidden ? t("ui.js.live.other_trunk") : absent;
  if (hidden && !from && !to) return other;
  const side = (name) => (name ? (trunks.get(name) ?? name) : other);
  return from || to ? `${side(from)} → ${side(to)}` : "";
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
  if (trunks) party(cellOf(tr, 9), way(row));
  if (withFindings) finding(cellOf(tr, columns - 1), row.findings ?? []);
  mark(x, x.over ?? states[row.state]);
  elapsed(x);
}

/** finding writes the one with the highest severity, by its name; of two
 *  alike, the one that still lasts. */
function finding(td, all) {
  const rank = (f) => 2 * severities.indexOf(f.severity) + (f.until ? 0 : 1);
  const [f] = all.toSorted((a, b) => rank(b) - rank(a));
  if (!f) {
    if (td.firstChild) td.replaceChildren();
    return;
  }
  const short = (when) => format.over(Date.parse(when), now()).cell(Date.parse(when));
  const badge = document.createElement("span");
  badge.className = `crossed ${f.threshold.set ? f.severity : "default"}`;
  badge.textContent = `▲ ${severity[f.severity]}`;
  const when = document.createElement("span");
  when.className = "caption";
  when.textContent = f.until ? t("ui.js.live.finding.until", short(f.until)) : t("ui.js.live.finding.since", short(f.since));
  const text = `${badge.textContent} ${rules[f.rule] ?? f.rule} ${when.textContent}`;
  if (td.textContent !== text) td.replaceChildren(badge, ` ${rules[f.rule] ?? f.rule} `, when);
}

/** mark writes the state, and what is to know about the row. */
function mark(x, state) {
  const td = cellOf(x.tr, 3);
  const { partial, legs } = x.row;
  const linked = legs ? t("ui.js.live.legs", `${format.number(legs)}${x.row.legs_more ? "+" : ""}`) : "";
  if (td.textContent === [state, partial ? t("ui.js.live.partial") : "", linked].filter(Boolean).join(" ")) return;
  // Somebody can be on the link: it stays the same one.
  const link = td.querySelector("a") ?? document.createElement("a");
  if (td.firstChild?.nodeType === Node.TEXT_NODE) write(td.firstChild, state);
  else td.prepend(state);
  const badge = td.querySelector("span") ?? document.createElement("span");
  if (partial && !badge.parentNode) {
    badge.className = "badge";
    badge.textContent = t("ui.js.live.partial");
    td.firstChild.after(" ", badge);
  }
  if (!linked) {
    link.previousSibling?.remove();
    link.remove();
    return;
  }
  write(link, linked);
  if (link.parentNode) return;
  link.className = "badge legs";
  link.href = `${page.call.replace(/-$/, x.row.id)}/whole`;
  link.title = t("ui.js.live.legs.about");
  td.append(" ", link);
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

function searched(text, at, to = at + 60_000) {
  const time = (ms) => new Date(ms).toISOString().replace(".000Z", "Z");
  return `${page.search}?${new URLSearchParams({ q: text, from: time(at), to: time(to) })}`;
}

function numbers({ today, today_from: from, minutes, last_week: week, incomplete, reason }) {
  const kpi = byID("today");
  write(kpi, format.number(today ?? Number.NaN));
  if (today === null) kpi.title = t("ui.js.absent");
  else kpi.removeAttribute("title");
  write(byID("today-from"), t("ui.js.live.today.from", format.time(from)));
  byID("no-counts").hidden = reason === null;
  byID("incomplete").hidden = !incomplete;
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

// The quality of the last hours, by trunk or by node.

const figures = ["ner", "asr", "one_way"];
const names = { none: byID("quality").dataset.by === "trunk" ? t("ui.js.live.without") : t("ui.js.live.without.node"), other: t("ui.js.live.others") };
let going = {}; // the calls in progress by trunk

const span = (text) => {
  const el = document.createElement("span");
  el.className = "caption";
  el.textContent = text;
  return el;
};

/** figure is a value with its sign when it crosses a threshold. */
function figure({ value, of, crossed }) {
  const text = of > 0 ? format.percent(value) : absent;
  if (!crossed || of === 0) return document.createTextNode(text);
  const el = document.createElement("span");
  el.className = `crossed ${crossed}`;
  el.textContent = `▲ ${text}`;
  return el;
}

function linked(href, child) {
  const a = document.createElement("a");
  a.href = href;
  a.append(child);
  return a;
}

// The newest hour is seen first where not all of them fit.
byID("strip").closest(".strip").scrollLeft = 1e6;

function strip({ by, bounds, all, rows, twice, reason }) {
  byID("no-quality").hidden = reason === null;
  write(byID("quality-reason"), reason ?? "");
  figures.forEach((name, i) => {
    const x = all?.[i];
    byID(`hour-${name}`).replaceChildren(x ? figure(x) : absent);
    write(byID(`hour-${name}-of`), x ? t(x.few ? "ui.js.live.of.few" : "ui.js.live.of", format.number(x.of)) : "");
  });
  if (reason !== null) return; // what is there stays
  byID("no-strip").hidden = rows.length > 0;
  byID("twice").hidden = !twice;
  byID("strip").closest(".strip").hidden = rows.length === 0;
  if (by !== byID("quality").dataset.by) location.reload(); // the first trunk was defined
  const times = bounds.map((x) => Date.parse(x));
  const head = byID("strip-head");
  while (head.children.length > 1 + figures.length) head.lastChild.remove();
  for (const at of times.slice(0, -1)) {
    const th = document.createElement("th");
    th.scope = "col";
    th.className = "number";
    th.title = format.time(at);
    th.textContent = format.clock(at);
    head.append(th);
  }
  const place = byID("strip");
  const focus = place.contains(document.activeElement) ? document.activeElement.href : "";
  place.replaceChildren(...rows.map((row) => {
    const tr = document.createElement("tr");
    tr.dataset.strip = row.name;
    const th = document.createElement("th");
    th.scope = "row";
    th.className = "fixed";
    const special = row.name === "none" || (row.name === "other" && by === "trunk");
    th.append(linked(`${page.trend}?${new URLSearchParams({ [by]: row.name })}`, special ? names[row.name] : readable(row.label || row.name)));
    const now = span(`${t("ui.js.live.now")} `);
    now.append(document.createElement("span"));
    now.lastChild.dataset.active = row.name;
    th.append(now);
    tr.append(th);
    const cell = (...parts) => {
      const td = document.createElement("td");
      td.className = "number";
      td.append(...parts);
      tr.append(td);
    };
    for (const x of row.hour) cell(figure(x), span(format.number(x.of)));
    row.cells.forEach((c, i) => {
      if (c.observed === "none") return cell(span(t("ui.js.live.no_data")));
      if (c.calls === 0) return cell(span(t("ui.js.live.no_calls")));
      const value = figure(c);
      const of = c.few ? `${format.number(c.of)} · ${t("ui.js.live.few")}` : format.number(c.of);
      cell(row.calls === null || c.expired ? value : linked(searched(row.calls, times[i], times[i + 1]), value), span(of));
    });
    return tr;
  }));
  progress(going);
  if (focus) [...place.querySelectorAll("a")].find((a) => a.href === focus)?.focus({ preventScroll: true });
}

/** progress writes the calls in progress of each row. */
function progress(counts) {
  going = counts;
  for (const td of byID("strip").querySelectorAll("[data-active]")) write(td, format.number(going[td.dataset.active] ?? 0));
}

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
  if (byID("quality").dataset.by === "node") progress(Object.fromEntries(all.map((n) => [n.id, n.active])));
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
  quality: strip,
  trunks: (counts) => {
    if (byID("quality").dataset.by === "trunk") progress(counts);
  },
  nodes,
  pace: ({ every_ms: ms }) => (byID("slow").hidden = ms < 1000),
}, follow);

setInterval(() => {
  if (!current || document.hidden) return;
  for (const x of shown.values()) elapsed(x);
  if (!byID("show").hidden) settle(); // the pointer may rest since a while
}, 1000);
