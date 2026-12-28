// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// The messages of a call between the addresses that sent and received them.
// Every row has the same height, and only those that can be seen exist as
// elements: a call can have thousands. The space of the others is that of an
// empty drawing, whose size is an attribute and not a style.

import { shape } from "./svg.js";
import { readable, t } from "./text.js";

const height = 34; // of a row; the style sheet has it too
const lane = 200; // width of a lane; also there
const around = 12; // rows beyond those that can be seen

/** identify names each observation by what does not change when another
 *  message arrives late, as its position does. A node can capture several at
 *  the same moment, even equal ones: those are counted. */
export function identify(call) {
  const times = new Map();
  for (const m of call.messages) {
    for (const o of m.observations) {
      const name = (m.leg ?? "") + JSON.stringify([o.node, o.captured_at, o.src, o.dst, m.method, m.status, m.cseq, m.cseq_method]);
      const n = times.get(name) ?? 0;
      times.set(name, n + 1);
      o.id = `${n} ${name}`;
    }
  }
}

/** place is where a message is in what is shown: in a whole call that is not
 *  its position in its leg. */
export const placeOf = (m) => m.place ?? m.seq;

/** what names a message: the method, or the status and what it answers. */
export const what = (m) => readable(m.method ?? (m.status === null ? m.cseq_method : `${m.status} (${m.cseq_method})`));

const element = (name, className, text) => {
  const el = document.createElement(name);
  if (className) el.className = className;
  if (text !== undefined) el.textContent = text;
  return el;
};

const cell = (name, className, role = "gridcell") => {
  const el = element(name, className);
  el.setAttribute("role", role);
  return el;
};

const space = (rows) => shape("svg", { class: "space", width: 1, height: rows * height, "aria-hidden": "true" });

/** nanoseconds between two times of the API, which have more digits than a
 *  Date keeps. */
function between(from, to) {
  const ns = (s) => {
    const [, whole, digits = ""] = /^(.*?)(?:\.(\d+))?Z$/.exec(s);
    return BigInt(Date.parse(`${whole}Z`)) * 1_000_000n + BigInt(digits.padEnd(9, "0"));
  };
  return Number(ns(to) - ns(from));
}

export class Ladder {
  #place;
  #body;
  #format;
  #choose;
  #messages = [];
  #rows = []; // { m, o, more, id }: a message, or one more observation of it
  #lanes = new Map(); // address to its position
  #sources = new Map(); // node to its clock correction
  #open = new Set(); // messages that are unfolded, by their ID
  #at = 0; // the row that Tab reaches
  #chosen = "";
  #shown = new Map(); // position to element

  /** choose is called with the row that somebody selects. */
  constructor(place, format, choose) {
    this.#place = place;
    this.#format = format;
    this.#choose = choose;
    place.className = "ladder";
    place.setAttribute("role", "grid");
    place.setAttribute("aria-label", t("ui.js.call.messages"));
    this.#body = element("div", "hops");
    this.#body.setAttribute("role", "rowgroup");
    let waits = false;
    place.addEventListener("scroll", () => {
      if (waits) return;
      waits = true;
      requestAnimationFrame(() => {
        waits = false;
        this.#draw();
      });
    }, { passive: true });
    new ResizeObserver(() => this.#draw()).observe(place);
    place.addEventListener("click", (e) => this.#click(e));
    place.addEventListener("focusin", (e) => {
      const i = this.#indexOf(e.target);
      if (i >= 0) this.#reach(i);
    });
    document.addEventListener("keydown", (e) => this.#key(e));
  }

  /** show draws a call, and keeps what was selected, open and in sight. */
  show(call) {
    identify(call);
    this.#messages = call.messages.filter((m) => m.observations.length > 0);
    this.#sources = new Map(call.corrections.map((c) => [(c.leg ?? "") + c.node, c]));
    // An address belongs to the first node that saw it.
    const nodes = new Map();
    const seen = new Set();
    for (const m of this.#messages) {
      for (const o of m.observations) {
        if (!nodes.has(o.node)) nodes.set(o.node, []);
        for (const a of [o.src, o.dst]) {
          if (seen.has(a)) continue;
          seen.add(a);
          nodes.get(o.node).push(a);
        }
      }
    }
    this.#lanes = new Map([...nodes.values()].flat().map((a, i) => [a, i]));
    const first = call.messages[0]?.observations[0]?.corrected_at;
    const head = cell("div", "lanes", "row");
    head.setAttribute("aria-rowindex", "1");
    const when = cell("div", "when", "columnheader");
    when.textContent = t("ui.js.call.time", this.#format.date(first), this.#format.zone(first));
    const names = cell("div", "names", "columnheader");
    for (const [node, addresses] of nodes) {
      addresses.forEach((a, i) => {
        const name = element("div", i === 0 ? "lane first" : "lane");
        name.append(element("b", "", i === 0 ? readable(node) : ""), element("span", "", a ?? t("ui.js.call.unknown")));
        name.title = `${readable(node)}: ${a ?? t("ui.js.call.unknown")}`;
        names.append(name);
      });
    }
    head.append(when, names);
    if (this.#body.parentNode) this.#place.firstElementChild.replaceWith(head);
    else this.#place.append(head, this.#body);
    this.#layout();
  }

  #layout() {
    const reached = this.#rows[this.#at]?.id;
    const focused = this.#body.contains(document.activeElement);
    this.#rows = this.#messages.flatMap((m) => {
      const { id } = m.observations[0];
      const row = { m, o: m.observations[0], more: false, id };
      if (!this.#open.has(id)) return [row];
      return [row, ...m.observations.slice(1).map((o) => ({ m, o, more: true, id: o.id }))];
    });
    this.#at = Math.max(this.#rows.findIndex((r) => r.id === reached), 0);
    this.#place.setAttribute("aria-rowcount", String(this.#rows.length + 1));
    this.#shown.clear();
    this.#body.replaceChildren();
    this.#draw();
    if (focused) this.#shown.get(this.#at)?.focus({ preventScroll: true });
  }

  /** draw makes the rows that can be seen, and the one of the keyboard. */
  #draw() {
    const from = Math.max(Math.floor(this.#place.scrollTop / height) - around, 0);
    const to = Math.min(Math.ceil((this.#place.scrollTop + this.#place.clientHeight) / height) + around, this.#rows.length);
    const want = [];
    if (this.#at < from) want.push(this.#at);
    for (let i = from; i < to; i++) want.push(i);
    if (this.#at >= to && this.#at < this.#rows.length) want.push(this.#at);
    const keep = new Set(want);
    for (const [i] of this.#shown) if (!keep.has(i)) this.#shown.delete(i);
    const nodes = [];
    let next = 0;
    for (const i of want) {
      if (i > next) nodes.push(space(i - next));
      if (!this.#shown.has(i)) this.#shown.set(i, this.#row(i));
      nodes.push(this.#shown.get(i));
      next = i + 1;
    }
    if (next < this.#rows.length) nodes.push(space(this.#rows.length - next));
    // What stays is not moved, so that it keeps the focus.
    const all = new Set(nodes);
    for (const el of [...this.#body.childNodes]) if (!all.has(el)) el.remove();
    let here = this.#body.firstChild;
    for (const el of nodes) {
      if (el === here) here = here.nextSibling;
      else this.#body.insertBefore(el, here);
    }
  }

  #row(i) {
    const { m, o, more, id } = this.#rows[i];
    const row = cell("div", more ? "hop more" : m.status >= 400 ? "hop error" : "hop", "row");
    row.setAttribute("aria-rowindex", String(i + 2));
    row.setAttribute("aria-selected", String(id === this.#chosen));
    row.tabIndex = i === this.#at ? 0 : -1;
    row.dataset.at = i;
    const when = cell("div", "when");
    const leg = m.leg ? t("ui.js.legs.leg", m.number) : "";
    if (leg) {
      const number = element("span", "leg", String(m.number));
      number.title = leg;
      number.setAttribute("aria-hidden", "true");
      when.append(number);
    }
    when.append(element("span", "time", this.#format.exact(o.corrected_at)));
    if (!more && m.observations.length > 1) {
      const fold = element("button", "fold", `×${m.observations.length}`);
      fold.type = "button";
      fold.tabIndex = -1; // the arrows right and left do the same
      fold.setAttribute("aria-expanded", String(this.#open.has(id)));
      fold.setAttribute("aria-label", t("ui.js.call.unfold", m.observations.length));
      when.append(fold);
    }
    const marks = [this.#correction(o, m.leg)];
    if (m.retransmission) marks.push([t("ui.js.call.retransmission")]);
    if (m.late) marks.push([t("ui.js.call.late")]);
    const said = marks.filter(Boolean);
    const node = readable(o.node);
    const name = more ? node : what(m);
    const way = cell("div", "way");
    way.append(
      this.#arrow(o, m.retransmission, name, said.map(([text]) => text)),
      element("span", "unseen", [...(leg ? [leg] : []), name, t("ui.js.call.from_to", o.src ?? t("ui.js.call.unknown"), o.dst ?? t("ui.js.call.unknown")), node, ...said.map(([text, why]) => why ? `${text}: ${why}` : text)].join(", ")),
    );
    way.title = [node, ...said.map(([text, why]) => why ? `${text}: ${why}` : text)].join("\n");
    row.append(when, way);
    return row;
  }

  #arrow(o, again, name, marks) {
    const x = (a) => lane * this.#lanes.get(a) + lane / 2;
    const from = x(o.src);
    const to = x(o.dst);
    const wide = lane * this.#lanes.size;
    const svg = shape("svg", { width: wide, height, "aria-hidden": "true" });
    for (const a of this.#lanes.values()) svg.append(shape("line", { class: "line", x1: lane * a + lane / 2, x2: lane * a + lane / 2, y1: 0, y2: height }));
    const y = height - 10;
    const side = to < from ? -1 : 1;
    const path = from === to ? `M${from} ${y - 6}h24v9h-18` : `M${from} ${y}H${to - side * 2}`;
    const end = from === to ? [to + 1, y + 3, -1] : [to - side, y, side];
    svg.append(
      shape("path", { class: again ? "arrow again" : "arrow", d: path }),
      shape("path", { class: "head", d: `M${end[0]} ${end[1]}l${-7 * end[2]} -4v8z` }),
    );
    const label = shape("text", { x: from === to ? from + 30 : (from + to) / 2, y: 15, "text-anchor": from === to ? "start" : "middle" });
    label.append(shape("tspan", { class: "name" }, name));
    for (const mark of marks) label.append(shape("tspan", { class: "mark", dx: 8 }, mark));
    svg.append(label);
    return svg;
  }

  /** correction returns how the time was corrected, and why. */
  #correction(o, leg = "") {
    const ms = between(o.captured_at, o.corrected_at) / 1e6;
    const size = Math.abs(ms);
    if (size < 0.05) return null;
    const digits = size < 9.95 && this.#format.decimal(size, 1).slice(-1) !== "0" ? 1 : 0;
    const by = `${ms < 0 ? "-" : "+"}${this.#format.decimal(size, digits)} ms`;
    const c = this.#sources.get((leg ?? "") + o.node);
    if (c?.source !== "estimated") return [by, t("ui.js.call.offset", readable(o.node))];
    const sure = this.#format.percent(Math.round(100 * c.confidence));
    return [t("ui.js.call.estimated", by, sure), t("ui.js.call.estimated_of", readable(o.node), sure)];
  }

  /** current is the row that somebody selected or, without one, that of the
   *  keyboard. */
  get current() {
    return this.#rows.find((r) => r.id === this.#chosen) ?? this.#rows[this.#at];
  }

  /** find brings a message into sight by its position, without selecting
   *  it. */
  find(seq) {
    const i = this.#rows.findIndex((r) => placeOf(r.m) === seq);
    if (i >= 0) this.#go(i);
  }

  select(row) {
    this.#chosen = row.id;
    for (const [i, el] of this.#shown) el.setAttribute("aria-selected", String(this.#rows[i].id === row.id));
    this.#choose(row);
  }

  /** clear leaves nothing selected. */
  clear() {
    this.#chosen = "";
    for (const el of this.#shown.values()) el.setAttribute("aria-selected", "false");
  }

  #indexOf(el) {
    const row = el.closest?.(".hop");
    return row && this.#body.contains(row) ? Number(row.dataset.at) : -1;
  }

  #reach(i) {
    if (i === this.#at) return;
    const was = this.#shown.get(this.#at);
    if (was) was.tabIndex = -1;
    this.#at = i;
    this.#shown.get(i).tabIndex = 0;
  }

  #go(i) {
    const was = this.#shown.get(this.#at);
    if (was) was.tabIndex = -1;
    this.#at = i;
    const top = i * height;
    const room = this.#place.clientHeight - this.#place.firstElementChild.offsetHeight;
    if (top < this.#place.scrollTop) this.#place.scrollTop = top;
    else if (top + height > this.#place.scrollTop + room) this.#place.scrollTop = top + height - room;
    // The arrow has to be in sight too, beside the column of the times.
    const { o } = this.#rows[i];
    const ends = [this.#lanes.get(o.src), this.#lanes.get(o.dst)];
    const width = this.#place.clientWidth - this.#place.querySelector(".when").offsetWidth;
    const [left, right] = [Math.min(...ends) * lane, (Math.max(...ends) + 1) * lane];
    if (left < this.#place.scrollLeft || right - left > width) this.#place.scrollLeft = left;
    else if (right > this.#place.scrollLeft + width) this.#place.scrollLeft = right - width;
    this.#draw();
    const row = this.#shown.get(i);
    row.tabIndex = 0;
    row.focus({ preventScroll: true });
    // Once one is selected, the selection goes with the keyboard.
    if (this.#chosen) this.select(this.#rows[i]);
  }

  #fold(i, open) {
    const row = this.#rows[i];
    if (row.more || row.m.observations.length < 2 || this.#open.has(row.id) === open) return;
    if (open) this.#open.add(row.id);
    else this.#open.delete(row.id);
    this.#layout();
  }

  #click(e) {
    const i = this.#indexOf(e.target);
    if (i < 0) return;
    if (e.target.closest(".fold")) {
      this.#shown.get(i).focus({ preventScroll: true });
      this.#fold(i, !this.#open.has(this.#rows[i].id));
    } else if (String(getSelection()) === "") {
      this.select(this.#rows[i]);
    }
  }

  #key(e) {
    if (e.defaultPrevented || e.ctrlKey || e.altKey || e.metaKey || this.#rows.length === 0 || document.querySelector("dialog[open]")) return;
    const letter = e.key === "j" || e.key === "k";
    if (letter && document.documentElement.dataset.shortcuts === "off") return;
    const inside = this.#body.contains(e.target);
    if (!inside && (!letter || e.target !== document.body)) return;
    const page = Math.max(Math.floor(this.#place.clientHeight / height) - 2, 1);
    const steps = { j: 1, ArrowDown: 1, k: -1, ArrowUp: -1, PageDown: page, PageUp: -page, Home: -Infinity, End: Infinity };
    if (e.key in steps) this.#go(Math.min(Math.max(this.#at + (inside ? steps[e.key] : 0), 0), this.#rows.length - 1));
    else if (e.key === "Enter") this.select(this.#rows[this.#at]);
    else if (e.key === "ArrowRight") this.#fold(this.#at, true);
    else if (e.key === "ArrowLeft") this.#fold(this.#at, false);
    else return;
    e.preventDefault();
  }
}
