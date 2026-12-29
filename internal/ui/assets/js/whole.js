// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// A whole call: the ladder of several legs in the place of the list, the
// captured text on request, and the legs that are in progress while they go
// on.

import { copy, tell } from "./app.js";
import { ask } from "./ask.js";
import { Format, absent } from "./format.js";
import { Ladder, identify, placeOf } from "./ladder.js";
import { Reader } from "./raw.js";
import { Stream } from "./stream.js";
import { t } from "./text.js";

const messagesEvery = 2000; // ms between two requests of the messages

const byID = (id) => document.getElementById(id);
const page = byID("whole").dataset;
const format = new Format(document.documentElement.lang, t("ui.js.months"), page.zone);
const list = byID("list"); // nothing without messages
const first = Number(page.first); // messages before this part

// The legs, with their number, from the table that has them.
const legs = new Map([...document.querySelectorAll("[data-leg]")].map((el, i) => [el.dataset.leg, { number: i + 1, ...el.dataset }]));
const shown = [...legs.values()].filter((x) => x.shown);

const address = `/api/v1/calls/${page.uuid}/group/flow?${new URLSearchParams([...shown.map((x) => ["legs", x.leg]), ["cursor", page.cursor]])}`;

async function flow(passive) {
  const out = await ask(address, passive);
  out.messages.forEach((m, i) => {
    m.place = first + i + 1;
    m.number = legs.get(m.leg).number;
  });
  return out;
}

// The captured text of a leg comes with the first of its messages that is
// selected. The server counts all of it as one reading of this visit.

const texts = new Map();
const loading = new Map();

async function read(row) {
  const { leg } = row.m;
  if (!texts.has(row.id)) {
    if (!loading.has(leg)) {
      loading.set(leg, ask(legs.get(leg).raw).then((call) => {
        for (const m of call.messages) m.leg = leg;
        identify(call);
        for (const m of call.messages) for (const o of m.observations) texts.set(o.id, { ...o, keys: m.keys_hidden });
      }).finally(() => loading.delete(leg)));
    }
    await loading.get(leg);
  }
  return texts.get(row.id);
}

let ladder = null;
const rawButton = byID("raw-button");
const reader = byID("raw") ? new Reader(byID("raw"), format, read, close) : null;

function close() {
  reader.hide();
  ladder.clear();
  rawButton.setAttribute("aria-expanded", "false");
  mark(null);
  byID("flow").querySelector('.hop[tabindex="0"]')?.focus();
}

/** mark writes the message that is selected in the address. */
function mark(place) {
  const here = new URL(location.href);
  if (place === null) here.searchParams.delete("m");
  else {
    here.searchParams.set("m", place);
    here.searchParams.delete("page");
  }
  history.replaceState(history.state, "", here);
}

function choose(row) {
  mark(placeOf(row.m));
  if (!reader) return;
  rawButton.setAttribute("aria-expanded", "true");
  reader.show(row);
}

const live = byID("live");

function say(...inside) {
  live.hidden = false;
  live.replaceChildren(...inside);
}

/** changed is for legs that came or went: the server decides which are
 *  shown. Somebody who reads a message is asked first. */
function changed() {
  if (!reader?.open) {
    location.reload();
    return;
  }
  const show = document.createElement("a");
  show.href = location.href;
  show.textContent = t("ui.js.whole.reload");
  say(`${t("ui.js.whole.changed")} `, show);
}

function follow() {
  const going = new Map([...legs.values()].filter((x) => x.live !== undefined).map((x) => [x.leg, x.live]));
  if (going.size === 0) return;
  const here = new Set();
  let timer = 0;
  let last = 0;
  let over = false;
  const refresh = async () => {
    timer = 0;
    last = Date.now();
    try {
      ladder?.show(await flow(true));
    } catch {
      later(); // the stream says when nothing is current
    }
  };
  const later = () => (timer ||= setTimeout(refresh, Math.max(last + messagesEvery - Date.now(), 0)));
  const ended = (uuid) => {
    if (!going.delete(uuid)) return;
    later();
    if (going.size > 0) return;
    over = true;
    stream.close();
    say(t("ui.js.call.ended"));
  };
  const query = [...going.values()].map((id) => `callid:"${id.replace(/["\\]/g, "\\$&")}"`).join(" OR ");
  const stream = new Stream(`/api/v1/live/events?q=${encodeURIComponent(query)}`, {
    call: ({ call }) => {
      if (!going.has(call.call_uuid)) return;
      here.add(call.call_uuid);
      later();
    },
    // Those that ended before the stream began.
    ready: () => [...going.keys()].filter((x) => !here.has(x)).forEach(ended),
    call_closed: ({ call }) => ended(call.call_uuid),
    call_linked: ({ call_uuid: id, other, state }) => {
      const joins = state === "automatic" || state === "confirmed";
      if (going.has(id) && joins !== legs.has(other)) changed();
    },
    gap: () => {
      here.clear();
      later();
    },
  }, (state, when, code) => {
    if (over) return;
    if (state === "current") say(t("ui.js.call.live"));
    else if (state === "old") say(t("ui.js.call.old", when ? format.exact(when) : absent));
    else say(t("ui.js.call.refused", code ?? absent));
  });
}

// Escape closes the captured text first, and then leaves the page.
document.addEventListener("keydown", (e) => {
  if (e.key !== "Escape" || !reader?.open || document.querySelector("dialog[open]")) return;
  e.preventDefault();
  close();
}, { capture: true });

const link = byID("copy-link");
link.hidden = false;
link.addEventListener("click", async () => {
  tell(await copy(location.href) ? t("ui.js.copied") : t("ui.js.not_copied_link"));
});

try {
  if (list) {
    const all = await flow(false);
    if (all.messages.length > 0) {
      const place = document.createElement("div");
      ladder = new Ladder(place, format, choose);
      list.replaceChildren(place);
      ladder.show(all);
      performance.mark("ladder"); // the first messages can be read (007 SC-007)
      if (Number(page.m) > 0) ladder.find(Number(page.m));
      if (reader) {
        rawButton.hidden = false;
        rawButton.addEventListener("click", () => (reader.open ? close() : ladder.select(ladder.current)));
      }
    }
  }
  follow();
} catch (e) {
  say(`${t("ui.js.call.not_loaded")} ${e.message}`);
}
