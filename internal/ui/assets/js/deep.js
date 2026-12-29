// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// The page of a deep search while it goes on: its progress, and what it
// finds until the page is full. The texts are those of the server.

import { say } from "./app.js";
import { absent } from "./format.js";
import { readable, t } from "./text.js";

const every = 2000; // ms between two requests
const longest = 30_000; // after errors

const byID = (id) => document.getElementById(id);
const page = byID("deep").dataset;
const rows = byID("matches");

let room = Number(page.room); // for more matches on this page
let cursor = page.follow && new URL(page.follow, location.href).searchParams.get("cursor");
let ended = "ended" in page;
let tries = 0;
let timer = 0;

/** wants tells whether something can still change. */
const wants = () => !ended || (cursor && room > 0);

function put(el, value) {
  const text = value ? readable(value) : absent;
  if (el.textContent !== text) el.textContent = text;
  if (value) el.removeAttribute("title");
  else el.title = t("ui.js.absent");
}

function cell(text, className) {
  const el = document.createElement("td");
  if (className) el.className = className;
  el.textContent = readable(text);
  return el;
}

function row(m) {
  const el = document.createElement("tr");
  el.dataset.row = m.row;
  el.tabIndex = rows.querySelector('[data-row][tabindex="0"]') ? -1 : 0;
  const link = document.createElement("a");
  link.href = m.address;
  link.textContent = m.at;
  const at = document.createElement("td");
  at.className = "time";
  at.append(link);
  const message = document.createElement("td");
  const name = document.createElement("span");
  name.textContent = readable(m.message);
  if (m.error) name.className = "error-code";
  message.append(name);
  if (m.late) {
    const late = document.createElement("span");
    late.className = "badge";
    late.textContent = t("ui.js.call.late");
    message.append(" ", late);
  }
  const context = document.createElement("td");
  context.className = "context";
  const code = document.createElement("code");
  code.textContent = readable(m.context);
  context.append(code);
  if (m.keys) {
    const keys = document.createElement("span");
    keys.className = "caption block";
    keys.textContent = t("ui.js.deep.keys");
    context.append(keys);
  }
  el.append(at, message, cell(m.node), context, cell(m.start, "time"));
  return el;
}

/** more shows the way to the matches that have no place here. */
function more() {
  const full = room <= 0;
  let next = byID("next");
  if (!cursor || !full) {
    if (next) next.hidden = true;
    return;
  }
  if (!next) {
    next = document.createElement("a");
    next.id = "next";
    next.className = "button";
    byID("more").append(next);
  }
  const address = new URL(page.page, location.href);
  address.searchParams.set("cursor", cursor);
  next.href = address;
  next.textContent = t("ui.js.deep.next");
  next.hidden = false;
  byID("more").hidden = false;
}

function show(now) {
  put(byID("deep-state"), now.state);
  put(byID("deep-why"), now.why);
  put(byID("covered"), now.covered);
  byID("progress").value = now.part;
  for (const el of document.querySelectorAll("[data-value]")) put(el, now.values[el.dataset.value]);
  const notices = byID("notices");
  if ([...notices.children].map((x) => x.textContent).join("\n") !== now.remarks.map((x) => readable(x.text)).join("\n")) {
    notices.replaceChildren(...now.remarks.map((x) => {
      const el = document.createElement("div");
      el.className = `notice ${x.class}`;
      el.textContent = readable(x.text);
      return el;
    }));
  }
  if (now.matches.length > 0) {
    for (const m of now.matches) rows.append(row(m));
    byID("found").hidden = false;
    byID("none").hidden = true;
    room -= now.matches.length;
  }
  if (now.ended && !ended) {
    say(`${now.state}. ${now.why}`);
    byID("cancel")?.remove();
    byID("none").firstElementChild.textContent = t("ui.js.deep.none");
  }
  ended = now.ended;
}

async function look() {
  timer = 0;
  const address = new URL(page.state, location.href);
  if (cursor && room > 0) address.searchParams.set("cursor", cursor);
  let after = every;
  try {
    const answer = await fetch(address);
    if (answer.status === 401) {
      location.reload(); // the server answers with the sign-in screen
      return;
    }
    if (!answer.ok) throw new Error((await answer.text()).trim());
    const now = await answer.json();
    if (address.searchParams.has("cursor")) cursor = now.next;
    show(now);
    if (now.matches.length > 0 && cursor) after = 250; // there may be more already
    tries = 0;
    byID("not-current").hidden = true;
  } catch (e) {
    const el = byID("not-current");
    el.querySelector("p").textContent = t("ui.js.deep.old", e.message);
    el.hidden = false;
    after = Math.min(every * 2 ** ++tries, longest);
  }
  more();
  later(after);
}

function later(after) {
  clearTimeout(timer);
  timer = 0;
  if (wants() && !document.hidden) timer = setTimeout(look, after);
}

document.addEventListener("visibilitychange", () => later(0));
more();
later(every / 4);
