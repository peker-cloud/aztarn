// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Numbers, durations and times, with the same rules as internal/ui/format.
// One table of examples tests both.

export const absent = "–";

const pad = (n, width = 2) => String(n).padStart(width, "0");

/** Format writes values in a language and time zone. What is null or not a
 *  number is absent, never 0. */
export class Format {
  #group = ",";
  #point = ".";
  #space = "";
  #months;
  #parts;

  constructor(lang, months, zone = "UTC") {
    if (lang === "es") {
      this.#group = ".";
      this.#point = ",";
      this.#space = " ";
    }
    this.#months = months.split(" ");
    // Only the time zone comes from the browser: what it writes for a
    // language is not the same in all of them.
    this.#parts = new Intl.DateTimeFormat("en-US", {
      timeZone: zone, hourCycle: "h23", year: "numeric", month: "numeric", day: "numeric", hour: "numeric", minute: "numeric", second: "numeric",
    });
  }

  #grouped(digits) {
    return digits.replace(/\B(?=(\d{3})+$)/g, this.#group);
  }

  number(n) {
    if (!Number.isFinite(n)) return absent;
    return (n < 0 ? "-" : "") + this.#grouped(String(Math.abs(Math.trunc(n))));
  }

  decimal(v, digits) {
    if (!Number.isFinite(v)) return absent;
    const n = Math.floor(Math.abs(v) * 10 ** digits + 0.5);
    const s = pad(n, digits + 1);
    const whole = this.#grouped(s.slice(0, s.length - digits));
    return (v < 0 && n > 0 ? "-" : "") + whole + (digits > 0 ? this.#point + s.slice(-digits) : "");
  }

  percent(v) {
    const unit = this.#space + "%";
    if (!Number.isFinite(v)) return absent;
    if (Number.isInteger(v)) return this.number(v) + unit;
    if (v > 0 && v < 0.05) return "<" + this.decimal(0.1, 1) + unit;
    if (v >= 99.95 && v < 100) return ">" + this.decimal(99.9, 1) + unit;
    return this.decimal(v, 1) + unit;
  }

  bytes(n) {
    if (!Number.isFinite(n)) return absent;
    if (n < 1024) return this.number(n) + " B";
    const units = ["KiB", "MiB", "GiB", "TiB"];
    let i = -1;
    for (; n >= 1023.95 && i < units.length - 1; i++) n /= 1024;
    return this.decimal(n, n < 9.95 ? 1 : 0) + " " + units[i];
  }

  /** duration writes milliseconds as the length of a call. */
  duration(ms) {
    if (!Number.isFinite(ms)) return absent;
    const s = Math.floor(Math.max(ms, 0) / 1000);
    const end = pad(s % 60);
    return s < 3600 ? `${Math.floor(s / 60)}:${end}` : `${Math.floor(s / 3600)}:${pad(Math.floor(s / 60) % 60)}:${end}`;
  }

  millis(ms) {
    return Number.isFinite(ms) ? this.number(ms) + " ms" : absent;
  }

  /** at returns the parts of a moment in the time zone. */
  #at(when) {
    if (when === null || when === undefined) return null;
    const t = new Date(when);
    if (Number.isNaN(t.getTime())) return null;
    const p = {};
    for (const { type, value } of this.#parts.formatToParts(t)) p[type] = Number(value);
    const minutes = Math.round((Date.UTC(p.year, p.month - 1, p.day, p.hour, p.minute, p.second) - Math.floor(t.getTime() / 1000) * 1000) / 60000);
    const far = Math.abs(minutes);
    return {
      year: p.year,
      day: `${p.day} ${this.#months[p.month - 1]}`,
      clock: `${pad(p.hour)}:${pad(p.minute)}:${pad(p.second)}`,
      ms: pad(t.getUTCMilliseconds(), 3),
      offset: `${minutes < 0 ? "-" : "+"}${pad(Math.floor(far / 60))}:${pad(far % 60)}`,
    };
  }

  date(when) {
    const p = this.#at(when);
    return p ? `${p.day} ${p.year}` : absent;
  }

  time(when) {
    const p = this.#at(when);
    return p ? `${p.day} ${p.year}, ${p.clock} ${this.zone(when)}` : absent;
  }

  exact(when) {
    const p = this.#at(when);
    return p ? `${p.clock}.${p.ms}` : absent;
  }

  /** clock writes 15:04, for a list whose heading has the zone. */
  clock(when) {
    const p = this.#at(when);
    return p ? p.clock.slice(0, 5) : absent;
  }

  zone(when) {
    const p = this.#at(when);
    if (!p) return absent;
    return p.offset === "+00:00" ? "UTC" : "UTC" + p.offset;
  }

  /** over returns the column of a list with times from one moment to
   *  another: its heading has the zone, and its cells what is not the same
   *  in the whole list. */
  over(from, to) {
    const a = this.#at(from);
    const b = this.#at(to);
    return {
      heading: () => (a.offset === b.offset ? this.zone(from) : `${this.zone(from)}, ${this.zone(to)}`),
      cell: (when) => {
        const p = this.#at(when);
        if (!p) return absent;
        let s = p.clock;
        if (a.year !== b.year) s = `${p.day} ${p.year} ${s}`;
        else if (a.day !== b.day) s = `${p.day} ${s}`;
        return a.offset === b.offset ? s : `${s} ${p.offset}`;
      },
    };
  }
}
