// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// A captured message as text, with the same rules as the pages of the
// server, or byte by byte.

import { copy, tell } from "./app.js";
import { what } from "./ladder.js";
import { readable, t } from "./text.js";

const mostText = 16_384; // characters before "show more"
const mostLines = 256; // of 16 bytes

const hex = (n, width) => n.toString(16).padStart(width, "0");

/** character reads one from UTF-8: its number and length, or null. */
function character(b, i) {
  const c = b[i];
  if (c < 0x80) return [c, 1];
  const n = c >= 0xc2 && c <= 0xdf ? 2 : c >= 0xe0 && c <= 0xef ? 3 : c >= 0xf0 && c <= 0xf4 ? 4 : 0;
  if (n === 0 || i + n > b.length) return null;
  const low = c === 0xe0 ? 0xa0 : c === 0xf0 ? 0x90 : 0x80;
  const high = c === 0xed ? 0x9f : c === 0xf4 ? 0x8f : 0xbf;
  if (b[i + 1] < low || b[i + 1] > high) return null;
  let v = c & (0x7f >> n);
  for (let k = 1; k < n; k++) {
    if (b[i + k] >> 6 !== 2) return null;
    v = (v << 6) | (b[i + k] & 0x3f);
  }
  return [v, n];
}

/** textOf reads captured bytes: each one that is not text is \xNN. */
export function textOf(raw, encoding) {
  if (encoding !== "base64") return readable(raw);
  const b = bytesOf(raw, encoding);
  let out = "";
  let part = "";
  for (let i = 0; i < b.length; ) {
    const c = character(b, i);
    if (c) {
      part += String.fromCodePoint(c[0]);
      i += c[1];
    } else {
      out += `${readable(part)}\\x${hex(b[i], 2)}`;
      part = "";
      i++;
    }
  }
  return out + readable(part);
}

export function bytesOf(raw, encoding) {
  return encoding === "base64" ? Uint8Array.from(atob(raw), (c) => c.charCodeAt(0)) : new TextEncoder().encode(raw);
}

/** dump writes bytes in lines of 16. */
export function dump(b, lines) {
  const out = [];
  for (let i = 0; i < b.length && out.length < lines; i += 16) {
    const part = [...b.subarray(i, i + 16)];
    out.push(`${hex(i, 8)}  ${part.map((x) => hex(x, 2)).join(" ").padEnd(47)}  ${part.map((x) => (x >= 0x20 && x < 0x7f ? String.fromCharCode(x) : ".")).join("")}`);
  }
  return out.join("\n");
}

function button(text, does) {
  const el = document.createElement("button");
  el.type = "button";
  el.textContent = text;
  el.addEventListener("click", does);
  return el;
}

const paragraph = (text, className) => {
  const el = document.createElement("p");
  el.className = className;
  el.textContent = text;
  return el;
};

/** Reader is the pane of the captured text. */
export class Reader {
  #place;
  #format;
  #read;
  #close;
  #row = null;
  #bytes = false;
  #turn = 0;

  /** read returns a promise of { raw, raw_encoding, keys } for a row; keys
   *  tells that a media key is hidden. */
  constructor(place, format, read, close) {
    this.#place = place;
    this.#format = format;
    this.#read = read;
    this.#close = close;
  }

  get open() {
    return !this.#place.hidden;
  }

  hide() {
    this.#turn++;
    this.#row = null;
    this.#place.hidden = true;
  }

  async show(row) {
    if (this.#row?.id === row.id && this.open) return;
    this.#row = row;
    const turn = ++this.#turn;
    this.#place.hidden = false;
    // What is quick is not announced.
    const slow = setTimeout(() => this.#draw(paragraph(t("ui.js.raw.loading"), "secondary")), 150);
    let found = null;
    let why = "";
    try {
      found = await this.#read(row);
    } catch (e) {
      why = e.message;
    }
    clearTimeout(slow);
    if (turn !== this.#turn) return; // another one was selected
    if (found?.raw) {
      this.#message(found);
      return;
    }
    this.#draw(
      paragraph(t("ui.js.raw.failed"), "secondary"), paragraph(why, "caption"),
      button(t("ui.js.raw.retry"), () => {
        this.#row = null;
        this.show(row);
      }),
    );
  }

  #draw(...parts) {
    const { m, o } = this.#row;
    const head = document.createElement("header");
    const title = document.createElement("h3");
    title.textContent = what(m);
    const close = button(t("ui.js.raw.close"), () => this.#close());
    head.append(title, close);
    this.#place.replaceChildren(head, paragraph(`${readable(o.node)} · ${this.#format.exact(o.corrected_at)} · ${o.src ?? "–"} → ${o.dst ?? "–"}${o.transport ? ` · ${o.transport.toUpperCase()}` : ""}`, "caption"), ...parts);
  }

  #message({ raw, raw_encoding: encoding, keys }) {
    const text = textOf(raw, encoding);
    const bytes = bytesOf(raw, encoding);
    const lines = Math.ceil(bytes.length / 16);
    let most = this.#bytes ? mostLines : mostText;
    const pre = document.createElement("pre");
    pre.className = this.#bytes ? "raw bytes" : "raw";
    pre.tabIndex = 0; // it scrolls
    const more = button("", () => {
      most = Infinity;
      write();
      pre.focus();
    });
    const write = () => {
      const all = this.#bytes ? lines : text.length;
      pre.textContent = this.#bytes ? dump(bytes, most) : text.slice(0, most);
      more.hidden = all <= most;
      more.textContent = t("ui.js.raw.more", this.#format.bytes(this.#bytes ? bytes.length - most * 16 : all - most));
    };
    write();
    const other = button(this.#bytes ? t("ui.js.raw.text") : t("ui.js.raw.bytes"), () => {
      this.#bytes = !this.#bytes;
      this.#message({ raw, raw_encoding: encoding, keys });
      this.#place.querySelector(".switch").focus();
    });
    other.className = "switch";
    const actions = document.createElement("div");
    actions.className = "actions";
    actions.append(
      button(t("ui.js.raw.copy"), async () => {
        // The clipboard holds text: bytes that are not go as they are shown.
        const whole = this.#bytes ? dump(bytes, Infinity) : encoding === "base64" ? text : raw;
        tell(await copy(whole) ? t("ui.js.copied") : t("ui.js.not_copied"));
      }),
      other,
    );
    this.#draw(actions, ...(keys ? [paragraph(t("ui.js.raw.keys_hidden"), "caption keys-hidden")] : []), ...(encoding === "base64" && !this.#bytes ? [paragraph(t("ui.js.raw.not_text"), "caption")] : []), pre, more);
  }
}
