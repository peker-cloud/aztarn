// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// A part of a page that the server sends as data: a text, or a list with the
// name of an element, its attributes and what it has inside. Only what is
// known here is made, so nothing that arrives can load or run anything.

const elements = new Set(["a", "b", "div", "h2", "header", "p", "span", "table", "tbody", "td", "th", "thead", "tr"]);
const plain = /^(class|id|role|scope|tabindex|title|(aria|data)-[a-z-]+)$/;

export function made(tree) {
  if (typeof tree === "string") return document.createTextNode(tree);
  const [name, attributes, ...inside] = tree;
  if (!elements.has(name)) throw new Error(`no element ${name}`);
  const el = document.createElement(name);
  for (const [k, v] of Object.entries(attributes)) {
    if (k === "href" && /^\/(?![/\\])/.test(v)) el.href = v; // a page of here
    else if (plain.test(k)) el.setAttribute(k, v);
    else throw new Error(`no attribute ${k}`);
  }
  el.append(...inside.map(made));
  return el;
}
