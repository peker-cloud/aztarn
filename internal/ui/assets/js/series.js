// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// The streams of a call over time: packets, loss and jitter over the same
// axis as the messages. The table of the page has the same values.

import { absent } from "./format.js";
import { shape } from "./svg.js";
import { readable, t } from "./text.js";

const left = 8;
const band = 22; // of the messages
const plot = 62;
const label = 20;

const element = (name, className, text) => {
  const el = document.createElement(name);
  if (className) el.className = className;
  if (text !== undefined) el.textContent = text;
  return el;
};

const loss = (s, i) => {
  const lost = Math.max(s.lost[i], 0);
  return s.packets[i] + lost > 0 ? (100 * lost) / (s.packets[i] + lost) : null;
};

// The width inside the padding.
const inner = (el) => {
  const { paddingLeft, paddingRight } = getComputedStyle(el);
  return el.clientWidth - parseFloat(paddingLeft) - parseFloat(paddingRight);
};

export class Series {
  #place;
  #format;
  #choose;
  #svg = null;
  #said;
  #list = [];
  #messages = [];
  #limits = {};
  #from = 0;
  #to = 1;
  #at = 0; // the moment that is chosen
  #marked = null;
  #wide = 0;

  /** choose is called with the position of the message nearest to the moment
   *  that somebody selects. */
  constructor(place, format, choose) {
    this.#place = place;
    this.#format = format;
    this.#choose = choose;
    this.#said = element("p", "caption reading");
    new ResizeObserver(() => {
      if (this.#list.length > 0 && Math.abs(inner(place) - this.#wide) > 1) this.#draw();
    }).observe(place);
  }

  get empty() {
    return this.#list.length === 0;
  }

  show(call, analysis) {
    const streams = new Map(analysis.streams.map((x) => [x.flow, x]));
    const list = analysis.series.filter((s) => streams.has(s.flow));
    const nodes = [...new Set(list.map((s) => streams.get(s.flow).node))];
    this.#list = list.map((s) => {
      const x = streams.get(s.flow);
      return { ...s, x, start: Date.parse(s.start_at), way: `${x.direction === "from_callee" ? "back" : "there"} n${nodes.indexOf(x.node) % 4}` };
    });
    this.#messages = call.messages.filter((m) => m.observations.length > 0).map((m) => ({ seq: m.seq, at: Date.parse(m.observations[0].corrected_at), error: m.status >= 400 })).sort((a, b) => a.at - b.at);
    this.#place.hidden = this.empty;
    if (this.empty) return;
    const ends = [...this.#list.map((s) => s.start + s.step_ms * s.packets.length), ...this.#messages.map((m) => m.at)];
    this.#from = Math.min(...this.#list.map((s) => s.start), ...this.#messages.map((m) => m.at));
    this.#to = Math.max(...ends, this.#from + 1000);
    // The same line for all only when all have the same one.
    for (const metric of ["loss", "jitter"]) {
      const all = new Set(this.#list.flatMap((s) => s.x.thresholds.filter((l) => l.metric === metric && l.active).map((l) => l.value)));
      this.#limits[metric] = this.#place.dataset.thresholds && all.size === 1 ? [...all][0] : null;
    }
    if (this.#at < this.#from || this.#at > this.#to) this.#at = this.#list[0].start;
    this.#draw();
  }

  /** mark shows the time that a finding is about. */
  mark(from, to) {
    this.#marked = [Date.parse(from), Date.parse(to)];
    this.#at = this.#marked[0];
    if (this.empty) return;
    this.#draw();
    this.#svg.focus({ preventScroll: true });
    this.#place.scrollIntoView({ block: "center" });
  }

  #x(at) {
    return left + ((at - this.#from) / (this.#to - this.#from)) * (this.#wide - 2 * left);
  }

  #draw() {
    const focused = document.activeElement === this.#svg && this.#svg !== null;
    this.#wide = inner(this.#place);
    const rows = [
      ["packets", t("ui.js.series.packets"), (s, i) => s.packets[i] / (s.step_ms / 1000), (v) => this.#format.decimal(v, Number.isInteger(v) ? 0 : 1), 1],
      ["loss", t("ui.js.series.loss"), loss, (v) => this.#format.percent(v), 1],
      ["jitter", t("ui.js.series.jitter"), (s, i) => s.jitter_ms[i], (v) => `${this.#format.decimal(v, 1)} ms`, 10],
    ];
    const height = band + rows.length * (label + plot) + 22;
    const svg = shape("svg", { width: this.#wide, height, role: "slider", tabindex: "0", "aria-label": t("ui.js.series"), "aria-valuemin": "0", "aria-valuemax": String(Math.round((this.#to - this.#from) / 1000)) });
    if (this.#marked) {
      const [a, b] = this.#marked.map((v) => this.#x(Math.min(Math.max(v, this.#from), this.#to)));
      svg.append(shape("rect", { class: "marked", x: a, y: 0, width: Math.max(b - a, 2), height: height - 22 }));
    }
    for (const m of this.#messages) svg.append(shape("line", { class: m.error ? "message error" : "message", x1: this.#x(m.at), x2: this.#x(m.at), y1: 4, y2: band - 4 }));
    rows.forEach(([name, title, read, write, least], n) => {
      const top = band + n * (label + plot) + label;
      let most = least;
      for (const s of this.#list) for (let i = 0; i < s.packets.length; i++) most = Math.max(most, read(s, i) ?? 0);
      const limit = this.#limits[name] ?? null;
      if (limit !== null && limit <= 2 * most) most = Math.max(most, limit);
      const y = (v) => top + plot - (v / most) * (plot - 4);
      svg.append(
        shape("text", { x: left, y: top - 6 }, title),
        shape("text", { x: this.#wide - left, y: top - 6, "text-anchor": "end" }, t("ui.js.series.most", write(most))),
        shape("line", { class: "base", x1: left, x2: this.#wide - left, y1: top + plot, y2: top + plot }),
      );
      if (limit !== null && limit <= most) svg.append(shape("line", { class: "limit", x1: left, x2: this.#wide - left, y1: y(limit), y2: y(limit) }));
      for (const s of this.#list) {
        let d = "";
        let on = false;
        for (let i = 0; i < s.packets.length; i++) {
          const v = read(s, i);
          if (v === null || s.gaps.includes(i)) {
            on = false;
            if (v === null) continue;
          }
          const [a, b] = [this.#x(s.start + i * s.step_ms), this.#x(s.start + (i + 1) * s.step_ms)];
          d += `${on ? "L" : "M"}${a.toFixed(1)} ${y(v).toFixed(1)}H${b.toFixed(1)}`;
          on = true;
        }
        if (d) svg.append(shape("path", { class: `trace ${s.way}`, d }));
      }
    });
    svg.append(shape("text", { x: left, y: height - 6 }, this.#format.exact(this.#from)), shape("text", { x: this.#wide - left, y: height - 6, "text-anchor": "end" }, this.#format.exact(this.#to)));
    svg.append(shape("line", { class: "moment", y1: 0, y2: height - 22 }));
    const time = (e) => {
      const box = svg.getBoundingClientRect();
      const part = (e.clientX - box.left - left) / (box.width - 2 * left);
      return this.#from + Math.min(Math.max(part, 0), 1) * (this.#to - this.#from);
    };
    svg.addEventListener("pointermove", (e) => this.#read(time(e)));
    svg.addEventListener("click", (e) => {
      this.#read(time(e));
      this.#select();
    });
    svg.addEventListener("keydown", (e) => this.#key(e));
    const key = element("ul", "key");
    for (const s of this.#list) {
      const line = shape("svg", { width: 22, height: 8, "aria-hidden": "true" });
      line.append(shape("path", { class: `trace ${s.way}`, d: "M0 4H22" }));
      const li = element("li");
      li.append(line, this.#name(s));
      key.append(li);
    }
    this.#svg = svg;
    this.#place.replaceChildren(key, svg, this.#said);
    this.#read(this.#at);
    if (focused) svg.focus({ preventScroll: true });
  }

  #name(s) {
    const side = s.x.direction === "from_caller" ? t("ui.js.series.from_caller") : s.x.direction === "from_callee" ? t("ui.js.series.from_callee") : absent;
    return `${side}, ${readable(s.x.node)}`;
  }

  /** read writes the values of a moment. */
  #read(at) {
    this.#at = at;
    const x = this.#x(at);
    const line = this.#svg.querySelector(".moment");
    line.setAttribute("x1", x);
    line.setAttribute("x2", x);
    const f = this.#format;
    const parts = [f.exact(at)];
    for (const s of this.#list) {
      const i = Math.floor((at - s.start) / s.step_ms);
      if (i < 0 || i >= s.packets.length) continue;
      parts.push(t("ui.js.series.values", this.#name(s), f.decimal(s.packets[i] / (s.step_ms / 1000), 1), loss(s, i) === null ? absent : f.percent(loss(s, i)), s.jitter_ms[i] === null ? absent : `${f.decimal(s.jitter_ms[i], 1)} ms`));
    }
    const text = parts.join(" · ");
    this.#said.textContent = text;
    this.#svg.setAttribute("aria-valuenow", String(Math.round((at - this.#from) / 1000)));
    this.#svg.setAttribute("aria-valuetext", text);
  }

  #select() {
    let best = null;
    for (const m of this.#messages) if (best === null || Math.abs(m.at - this.#at) < Math.abs(best.at - this.#at)) best = m;
    if (best) this.#choose(best.seq);
  }

  #key(e) {
    const step = this.#list[0].step_ms;
    const steps = { ArrowRight: step, ArrowUp: step, ArrowLeft: -step, ArrowDown: -step, PageUp: 10 * step, PageDown: -10 * step, Home: -Infinity, End: Infinity };
    if (e.ctrlKey || e.altKey || e.metaKey) return;
    if (e.key in steps) this.#read(Math.min(Math.max(this.#at + steps[e.key], this.#from), this.#to));
    else if (e.key === "Enter") this.#select();
    else return;
    e.preventDefault();
  }
}
