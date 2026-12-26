// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// The time zones that the browser knows are suggested while one is typed.

document.getElementById("zones").append(...Intl.supportedValuesOf("timeZone").map((name) => {
  const option = document.createElement("option");
  option.value = name;
  return option;
}));
