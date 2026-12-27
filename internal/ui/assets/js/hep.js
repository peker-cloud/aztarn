// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// The key of a HEP source. It is made here and written in the commands of
// the page: no request has it, and it is in no address.

const places = document.querySelectorAll("[data-secret]");

if (places.length > 0) {
  const key = [...crypto.getRandomValues(new Uint8Array(24))].map((b) => b.toString(16).padStart(2, "0")).join("");
  for (const el of places) el.textContent = key;
  document.getElementById("key-made").hidden = false;
}
