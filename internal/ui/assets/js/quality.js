// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// The quality views. Everything is in the page already: this moves through
// the map with the arrows, and reads the charts under the pointer.

import { shape } from "./svg.js";

const map = document.getElementById("map");
if (map) {
  const place = map.closest(".map");
  place.scrollLeft = place.scrollWidth; // the newest
  map.addEventListener("keydown", (e) => {
    const [down, right] = { ArrowUp: [-1, 0], ArrowDown: [1, 0], ArrowLeft: [0, -1], ArrowRight: [0, 1] }[e.key] ?? [0, 0];
    let cell = e.target.closest("td, th");
    if (!cell || (!down && !right) || e.ctrlKey || e.metaKey || e.altKey) return;
    e.preventDefault();
    // The next one that leads somewhere.
    for (;;) {
      const row = down ? cell.parentElement[down > 0 ? "nextElementSibling" : "previousElementSibling"] : cell.parentElement;
      cell = row?.children[cell.cellIndex + right];
      const link = cell?.querySelector("a");
      if (!cell || link) {
        link?.focus();
        return;
      }
    }
  });
}

const charts = document.getElementById("charts");
if (charts) {
  const rows = document.querySelectorAll("#trend tbody tr");
  const list = [...charts.querySelectorAll(".chart")].map((el, i) => {
    const svg = el.querySelector("svg");
    const line = shape("line", { class: "now", y1: 0, y2: 100, visibility: "hidden" });
    svg.append(line);
    const said = el.querySelector(".trend .caption:last-child");
    return { svg, line, said, low: said.textContent, column: i + 2 };
  });
  const show = (at) => {
    const row = rows[at];
    for (const c of list) {
      c.line.setAttribute("visibility", row ? "visible" : "hidden");
      c.said.textContent = c.low;
      if (!row) continue;
      c.line.setAttribute("x1", at + 0.5);
      c.line.setAttribute("x2", at + 0.5);
      const value = row.children[c.column].textContent.trim() || row.children[1].textContent.trim();
      c.said.textContent = `${row.children[0].textContent} · ${value}`;
    }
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
