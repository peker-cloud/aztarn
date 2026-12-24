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
