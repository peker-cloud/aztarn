// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// What a finding is based on, shown in the page itself: its message in the
// ladder, its stream in the table, its time in the chart. Without this the
// same links open the page at that place.

/** evidence follows the links of the page. message and range return false
 *  when they cannot show it. */
export function evidence(message, range) {
  document.addEventListener("click", (e) => {
    const link = e.target.closest?.("a[data-message], a[data-stream], a[data-from]");
    if (!link || e.ctrlKey || e.metaKey || e.shiftKey || e.button !== 0) return;
    const { message: seq, stream, from, to } = link.dataset;
    let shown = false;
    if (seq) shown = message(Number(seq));
    else if (stream) shown = row(stream);
    else shown = range(from, to);
    if (shown) e.preventDefault();
  });
}

function row(flow) {
  const el = document.getElementById(`stream-${flow}`);
  if (!el) return false;
  for (const other of el.parentNode.querySelectorAll("[aria-current]")) other.removeAttribute("aria-current");
  el.setAttribute("aria-current", "true");
  el.scrollIntoView({ block: "center" });
  el.closest(".scroll").focus({ preventScroll: true });
  return true;
}
