// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// The quality views. Everything is in the page already: this moves through
// the map with the arrows, and reads the charts
// under the pointer.

import { read } from "./charts.js";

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
if (charts) read(charts, document.querySelectorAll("#trend tbody tr"), (row, i) => row.children[i + 2].textContent.trim() || row.children[1].textContent.trim());
