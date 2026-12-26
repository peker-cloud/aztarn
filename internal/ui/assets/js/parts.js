// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// The parts of a query, by the same rules as Parts of internal/query. One
// table of examples tests both.

const space = (c) => " \t\r\n".includes(c);

/** parts returns where each part begins and ends: a condition, a
 *  parenthesis, the minus sign before what is negated, or OR. */
export function parts(text) {
  const out = [];
  for (let i = 0; i < text.length; ) {
    if (space(text[i])) {
      i++;
      continue;
    }
    const from = i;
    if ("()-".includes(text[i])) i++;
    else i = wordEnd(text, i).end;
    out.push([from, i]);
  }
  return out;
}

function wordEnd(text, i) {
  let quoted = false;
  for (; i < text.length; i++) {
    const c = text[i];
    if (quoted && c === "\\" && i + 1 < text.length) i++;
    else if (c === '"') quoted = !quoted;
    else if (!quoted && (space(c) || c === "(" || c === ")")) break;
  }
  return { end: i, quoted };
}

/** tokens returns the parts as they are shown: a minus sign belongs to what
 *  it negates. */
export function tokens(text) {
  const out = [];
  let last = -1;
  for (const [from, to] of parts(text)) {
    if (last === from && out[out.length - 1] === "-") out[out.length - 1] += text.slice(from, to);
    else out.push(text.slice(from, to));
    last = to;
  }
  return out;
}

/** closed tells whether a word has all its quotes. */
export const closed = (word) => !wordEnd(word, 0).quoted;
