// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// The way back to the list keeps the place in it, also after the sides were
// swapped or the values of each call shown. A browser without this history
// opens the search.
document.getElementById("back").addEventListener("click", (e) => {
  const { navigation } = window;
  const list = navigation?.entries().slice(0, navigation.currentEntry.index).findLast((x) => new URL(x.url).pathname === "/search");
  if (list) {
    e.preventDefault();
    navigation.traverseTo(list.key);
  }
});
