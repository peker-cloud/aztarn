// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// The concurrent calls over time. Everything is in the page already: this
// reads the charts under the pointer.

import { read } from "./charts.js";

const charts = document.getElementById("charts");
const table = document.getElementById("concurrent");
if (charts && table) {
  const heads = [...table.querySelectorAll("thead th")].map((x) => x.textContent);
  // With one chart its row has everything; with several, a column for each.
  const alone = charts.querySelector(".single") !== null;
  read(charts, table.querySelectorAll("tbody tr"), (row, i) => {
    if (!alone) return row.children[i + 1].textContent.trim();
    return [...row.children].slice(1).map((x, n) => (x.textContent.trim() ? `${heads[n + 1]}: ${x.textContent.trim()}` : "")).filter(Boolean).join(" · ");
  });
}
