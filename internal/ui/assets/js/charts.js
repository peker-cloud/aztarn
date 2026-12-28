// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Charts over time read the table that has the same values: a line follows the
// pointer in all of them, with what the table says of that step.

import { shape } from "./svg.js";

// read takes the rows of the table, one for each step, and what to say of a
// row in the chart i.
export function read(charts, rows, text) {
  if (!rows.length) return;
  const list = [...charts.querySelectorAll(".chart")].map((el) => {
    const svg = el.querySelector("svg");
    const line = shape("line", { class: "now", y1: 0, y2: 100, visibility: "hidden" });
    svg.append(line);
    const said = el.querySelector(".trend .caption:last-child");
    return { svg, line, said, low: said.textContent };
  });
  const show = (at) => {
    const row = rows[at];
    list.forEach((c, i) => {
      c.line.setAttribute("visibility", row ? "visible" : "hidden");
      c.said.textContent = c.low;
      if (!row) return;
      c.line.setAttribute("x1", at + 0.5);
      c.line.setAttribute("x2", at + 0.5);
      c.said.textContent = `${row.children[0].textContent} · ${text(row, i)}`;
    });
  };
  const step = (e) => {
    const { left, width } = e.currentTarget.getBoundingClientRect();
    return Math.min(Math.max(Math.floor(((e.clientX - left) / width) * rows.length), 0), rows.length - 1);
  };
  for (const { svg } of list) {
    svg.addEventListener("pointermove", (e) => show(step(e)));
    svg.addEventListener("pointerleave", () => show(-1));
    svg.addEventListener("click", (e) => rows[step(e)].querySelector("a")?.click());
  }
}
