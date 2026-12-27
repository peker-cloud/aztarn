// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// The detail of a call: the ladder in the place of the list, the captured
// text on request, and a call in progress while it goes on.

import { copy, tell } from "./app.js";
import { evidence } from "./diagnostics.js";
import { Format, absent } from "./format.js";
import { Ladder, identify } from "./ladder.js";
import { Reader } from "./raw.js";
import { Series } from "./series.js";
import { Stream } from "./stream.js";
import { readable, t } from "./text.js";

const messagesEvery = 2000; // ms between two requests of the messages
const valuesEvery = 5000; // and of the other values alone

const byID = (id) => document.getElementById(id);
const page = byID("call").dataset;
const format = new Format(document.documentElement.lang, t("ui.js.months"), page.zone);
const list = byID("list"); // nothing when only the summary is stored

async function ask(address, passive) {
  const answer = await fetch(address, { headers: passive ? { "Aztarn-Passive": "1" } : {} });
  if (answer.status === 401) {
    location.reload(); // the server answers with the sign-in screen
    await new Promise(() => {});
  }
  if (!answer.ok) {
    const text = await answer.text();
    let said = text;
    try {
      const { error } = JSON.parse(text);
      said = `${error.code}: ${error.message}`;
    } catch {
      // A line of text.
    }
    throw new Error(said);
  }
  return answer.json();
}

const messages = (passive) => ask(`/api/v1/calls/${page.uuid}?raw=false`, passive);

// The captured text of the whole call comes with the first message that is
// selected, and again for one that came later. The server counts all of it
// as one reading of this visit.

const texts = new Map();
let loading = null;

async function read(row) {
  if (!texts.has(row.id)) {
    loading ??= ask(page.raw).then((call) => {
      identify(call);
      for (const m of call.messages) for (const o of m.observations) texts.set(o.id, o);
    }).finally(() => (loading = null));
    await loading;
  }
  return texts.get(row.id);
}

let ladder = null;
const chart = byID("series") ? new Series(byID("series"), format, reach) : null;

/** reach brings a message into sight, without reading its text. */
function reach(seq) {
  if (!ladder) return false;
  ladder.find(seq);
  mark(seq);
  byID("flow").scrollIntoView({ block: "nearest" });
  return true;
}

evidence(reach, (from, to) => {
  if (!chart || chart.empty) return false;
  chart.mark(from, to);
  return true;
});

/** draw shows the streams over time. Without an answer the page has its
 *  table. */
async function draw(call, passive) {
  if (!chart) return;
  let analysis;
  try {
    analysis = await ask(`/api/v1/calls/${page.uuid}/analysis`, passive);
  } catch {
    return;
  }
  chart.show(call, analysis);
  const none = byID("no-series");
  if (none) none.hidden = !chart.empty;
}

const rawButton = byID("raw-button");
const reader = page.raw && byID("raw") ? new Reader(byID("raw"), format, read, close) : null;

function close() {
  reader.hide();
  ladder.clear();
  rawButton.setAttribute("aria-expanded", "false");
  mark(null);
  byID("flow").querySelector('.hop[tabindex="0"]')?.focus();
}

/** mark writes the message that is selected in the address, so that a link
 *  leads to it. */
function mark(seq) {
  const here = new URL(location.href);
  if (seq === null) here.searchParams.delete("m");
  else here.searchParams.set("m", seq);
  here.searchParams.delete("page");
  history.replaceState(history.state, "", here);
}

function choose(row) {
  mark(row.m.seq);
  if (!reader) return;
  rawButton.setAttribute("aria-expanded", "true");
  reader.show(row);
}

const live = byID("live");

function say(text) {
  if (!live) return;
  live.hidden = false;
  live.textContent = text;
}

async function begin() {
  const call = await messages(false);
  if (call.messages.length > 0) {
    const place = document.createElement("div");
    ladder = new Ladder(place, format, choose);
    list.replaceChildren(place);
    ladder.show(call);
    performance.mark("ladder"); // the first messages can be read (SC-003)
    if (Number(page.m) > 0) ladder.find(Number(page.m));
    if (reader) {
      rawButton.hidden = false;
      rawButton.addEventListener("click", () => (reader.open ? close() : ladder.select(ladder.current)));
    }
  }
  draw(call, true);
  return call;
}

// A call in progress.

function follow(first) {
  const { call_id: id } = first.call;
  let shown = first;
  let known = first.messages.length;
  let wantMessages = false;
  let timer = 0;
  let due = 0;
  let last = 0;
  let over = false;

  const refresh = async () => {
    timer = 0;
    last = Date.now();
    const both = wantMessages;
    wantMessages = false;
    try {
      const [call, values] = await Promise.all([both ? messages(true) : null, ask(page.refresh, true)]);
      if (call) {
        known = Math.max(known, call.messages.length);
        ladder?.show(call);
        shown = call;
      }
      show(values);
      draw(shown, true);
    } catch {
      if (both) later(true, messagesEvery); // the stream says when nothing is current
    }
  };

  const later = (withMessages, after) => {
    wantMessages ||= withMessages;
    const at = Math.max(last + after, Date.now());
    if (timer && due <= at) return;
    clearTimeout(timer);
    due = at;
    timer = setTimeout(refresh, at - Date.now());
  };

  let here = false;
  const end = () => {
    if (over) return;
    over = true;
    stream.close();
    say(t("ui.js.call.ended"));
    later(true, 0);
  };
  const changed = (call) => {
    if (call.call_uuid !== page.uuid) return false;
    here = true;
    later(call.messages > known, call.messages > known ? messagesEvery : valuesEvery);
    return true;
  };
  const query = `callid:"${id.replace(/["\\]/g, "\\$&")}"`;
  const stream = new Stream(`/api/v1/live/events?q=${encodeURIComponent(query)}`, {
    call: ({ call }) => changed(call),
    ready: () => here || end(), // it ended before the stream began
    call_closed: ({ call }) => call.call_uuid === page.uuid && end(),
    gap: () => {
      here = false; // the current calls follow, or a change
      later(true, messagesEvery);
    },
  }, (state, when, code) => {
    if (over) return;
    if (state === "current") say(t("ui.js.call.live"));
    else if (state === "old") say(t("ui.js.call.old", when ? format.exact(when) : absent));
    else say(t("ui.js.call.refused", code ?? absent));
  });
}

/** put writes a value, or that it is not known. */
function put(el, value) {
  if (value) {
    const text = readable(value);
    if (el.textContent !== text) el.textContent = text;
    return;
  }
  const none = document.createElement("span");
  none.textContent = absent;
  none.title = t("ui.js.absent");
  el.replaceChildren(none);
}

function cell({ value, notes, crossed }, className) {
  const el = document.createElement("td");
  el.className = className;
  if (crossed && value) {
    const span = document.createElement("span");
    span.className = `crossed ${crossed}`;
    span.title = t("ui.js.crossed");
    span.textContent = `▲ ${readable(value)}`;
    el.append(span);
  } else {
    put(el, value);
  }
  for (const text of notes ?? []) {
    const note = document.createElement("span");
    note.className = "note";
    note.textContent = readable(text);
    el.append(note);
  }
  return el;
}

/** findings writes those so far, and those of the close when the call ended. */
function findings(list, analyzed) {
  const place = byID("findings");
  if (!place || !byID("live-rules")) return;
  place.hidden = list.length === 0;
  byID("none-so-far").hidden = list.length > 0;
  if (analyzed) {
    const again = document.createElement("a");
    again.href = location.href;
    again.textContent = t("ui.js.diagnostics.all");
    byID("live-rules").replaceChildren(`${t("ui.js.diagnostics.closed")} `, again);
    byID("none-so-far").textContent = t("ui.js.diagnostics.none");
  }
  const text = JSON.stringify(list);
  if (place.dataset.shown === text) return;
  place.dataset.shown = text;
  const make = (name, className, ...inside) => {
    const el = document.createElement(name);
    el.className = className;
    el.append(...inside);
    return el;
  };
  place.replaceChildren(...list.map((f) => {
    const li = make("li", `finding ${f.class}`);
    li.dataset.rule = f.rule;
    const sign = f.class === "default" ? "▲ " : make("span", `dot ${f.class}`);
    const facts = f.facts.map(({ term, value }) => make("div", "", make("dt", "", term), make("dd", "", readable(value))));
    li.append(make("h3", "", make("span", "severity", sign, f.severity), ` ${f.name}`), make("p", "secondary", f.what), make("dl", "pairs facts", ...facts));
    return li;
  }));
}

function show({ values, remarks, media, path, analyzed, findings: found }) {
  findings(found, analyzed);
  for (const el of document.querySelectorAll("[data-value]")) put(el, values[el.dataset.value]);
  for (const el of document.querySelectorAll("[data-value=outcome], [data-value=release_status]")) el.classList.toggle("error-code", /^[4-6]\d\d$/.test(el.textContent));
  const notices = byID("notices");
  if ([...notices.children].map((x) => x.textContent).join("\n") !== remarks.map((x) => x.text).join("\n")) {
    notices.replaceChildren(...remarks.map((x) => {
      const el = document.createElement("div");
      el.className = `notice ${x.class}`;
      el.textContent = x.text;
      return el;
    }));
  }
  const streams = byID("streams");
  if (!streams) return;
  const numbers = [...streams.closest("table").querySelectorAll("th")].map((x) => x.className);
  streams.replaceChildren(...media.map(({ flow, cells }) => {
    const row = document.createElement("tr");
    if (flow >= 0) row.id = `stream-${flow}`;
    row.append(...cells.map((x, i) => cell(x, numbers[i])));
    return row;
  }));
  byID("path").replaceChildren(...path.map((text) => {
    const el = document.createElement("li");
    el.textContent = text;
    return el;
  }));
  byID("no-media").hidden = media.length > 0;
  streams.closest(".scroll").hidden = media.length === 0;
}

// Escape closes the captured text first, and then leaves the call.
document.addEventListener("keydown", (e) => {
  if (e.key !== "Escape" || !reader?.open || document.querySelector("dialog[open]")) return;
  e.preventDefault();
  close();
}, { capture: true });

// The way back to the list keeps the place in it.
byID("back").addEventListener("click", (e) => {
  const from = document.referrer && new URL(document.referrer);
  if (from && from.origin === location.origin && (from.pathname === "/search" || from.pathname === "/compare" || from.pathname.startsWith("/deep-searches/")) && history.length > 1) {
    e.preventDefault();
    history.back();
  }
});

const link = byID("copy-link");
link.hidden = false;
link.addEventListener("click", async () => {
  tell(await copy(location.href) ? t("ui.js.copied") : t("ui.js.not_copied_link"));
});

if (list) {
  try {
    const call = await begin();
    if (page.state === "live") follow(call);
  } catch (e) {
    say(`${t("ui.js.call.not_loaded")} ${e.message}`);
  }
}
