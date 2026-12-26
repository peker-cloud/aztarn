// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// A list of rows that the keyboard goes through: one of them is reached with
// Tab, and the arrows, j and k move from there. Enter opens it.

/** rows takes the elements with data-row inside a container, also those that
 *  come later. */
export function rows(container) {
  const all = () => [...container.querySelectorAll("[data-row]")];
  const current = () => container.querySelector('[data-row][tabindex="0"]');

  const choose = (row, focus) => {
    for (const other of container.querySelectorAll('[data-row][tabindex="0"]')) if (other !== row) other.tabIndex = -1;
    row.tabIndex = 0;
    if (focus) {
      row.focus();
      row.scrollIntoView({ block: "nearest" });
    }
  };

  /** refresh is called after rows were added or taken away. */
  const refresh = () => {
    const list = all();
    for (const row of list) if (!row.hasAttribute("tabindex")) row.tabIndex = -1;
    if (list.length > 0 && !current()) choose(list[0], false);
  };

  const move = (by) => {
    const list = all();
    if (list.length === 0) return;
    const here = list.indexOf(document.activeElement?.closest("[data-row]"));
    // From outside, the first step goes to the row that was chosen last.
    const to = here < 0 ? Math.max(list.indexOf(current()), 0) : here + by;
    choose(list[Math.min(Math.max(to, 0), list.length - 1)], true);
  };

  const steps = { j: 1, ArrowDown: 1, k: -1, ArrowUp: -1, Home: -Infinity, End: Infinity };

  document.addEventListener("keydown", (e) => {
    if (e.defaultPrevented || e.ctrlKey || e.altKey || e.metaKey || document.querySelector("dialog[open]")) return;
    const inside = container.contains(e.target);
    // Outside the list only j and k, so that the arrows still scroll.
    const letter = e.key === "j" || e.key === "k";
    if (letter && document.documentElement.dataset.shortcuts === "off") return;
    if (!inside && (!letter || e.target !== document.body)) return;
    if (inside && e.target.matches("input:not([type=checkbox]), select, textarea")) return;
    if (e.key in steps) {
      e.preventDefault();
      move(steps[e.key]);
    } else if (e.key === "Enter" && e.target.matches("[data-row]")) {
      e.preventDefault();
      open(e.target);
    }
  });

  container.addEventListener("focusin", (e) => {
    const row = e.target.closest("[data-row]");
    if (row) choose(row, false);
  });

  container.addEventListener("click", (e) => {
    const row = e.target.closest("[data-row]");
    // A selection of text, or a control of the row, is not a visit.
    if (!row || e.target.closest("a, button, input, label") || String(getSelection()) !== "") return;
    choose(row, false);
    open(row);
  });

  refresh();
  return { refresh, inUse: () => container.matches(":hover") || container.contains(document.activeElement) };
}

function open(row) {
  row.querySelector("a[href]")?.click();
}
