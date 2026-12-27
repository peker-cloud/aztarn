// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// The texts of the scripts, in the language of the page. The server makes a
// file for each language from the message catalogs.

const file = await import(`./text-${document.documentElement.lang}.js`);

/** t returns a text of the catalog. {0}, {1} and so on are its arguments. */
export function t(key, ...args) {
  const text = file.default[key] ?? key;
  return text.replace(/\{(\d)\}/g, (all, i) => args[i] ?? all);
}

const hidden = /[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/gu;

/** readable writes what cannot be seen, and could change how the rest is
 *  read, with the same rules as the pages of the server. Captured text goes
 *  through it before it is shown. */
export function readable(text) {
  return text.replaceAll("\r\n", "\n").replace(hidden, (c) => {
    const n = c.codePointAt(0);
    if (c === "\n" || c === "\t" || n === 0x200c || n === 0x200d) return c;
    if (n < 0x20) return String.fromCodePoint(0x2400 + n);
    return n === 0x7f ? "␡" : `\\u{${n.toString(16).toUpperCase()}}`;
  });
}
