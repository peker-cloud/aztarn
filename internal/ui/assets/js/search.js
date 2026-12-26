// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// The search screen: conditions as tokens, suggestions from the catalog that
// the page has, links to copy, and the row of the list after going back.
// Nothing here asks the server for anything.

import { copy, tell } from "./app.js";
import { closed, parts, tokens } from "./parts.js";
import { t } from "./text.js";

const byID = (id) => document.getElementById(id);
const input = byID("q");
const box = input.closest("[data-tokens]");
const form = input.form;

// The fields of the assisted filter are the catalog.
const fields = [...byID("field").options].filter((o) => o.value).map((o) => ({
  name: o.value, names: o.dataset.names.split(" "), ops: o.dataset.ops.split(" "), values: o.dataset.values.split(" ").filter(Boolean), about: o.textContent,
}));
const field = (name) => fields.find((f) => f.names.includes(name.toLowerCase()));

// Tokens. The input is one more element among them, where the person writes;
// a hidden field has the whole text.

const operator = (token) => ["OR", "(", ")", "-("].includes(token);

/** condition tells whether a token is one, with a field and a value. */
function condition(token) {
  const word = token.replace(/^-/, "");
  const colon = word.indexOf(":");
  return colon > 0 && colon < word.length - 1 && field(word.slice(0, colon)) !== undefined && closed(word);
}

const whole = (text) => tokens(text).every((x) => operator(x) || condition(x));

function chip(token) {
  const el = document.createElement("span");
  el.className = operator(token) ? "chip op" : "chip";
  el.dataset.token = token;
  const edit = document.createElement("button");
  edit.type = "button";
  edit.textContent = token;
  edit.setAttribute("aria-label", t("ui.js.search.token", token));
  const remove = document.createElement("button");
  remove.type = "button";
  remove.className = "remove";
  remove.tabIndex = -1; // Delete does the same
  remove.textContent = "×";
  remove.setAttribute("aria-label", t("ui.js.search.remove", token));
  el.append(edit, remove);
  return el;
}

/** commit turns what was written into tokens, if it is complete. */
function commit() {
  if (input.value.trim() === "" || !whole(input.value)) return false;
  for (const x of tokens(input.value)) input.before(chip(x));
  input.value = "";
  return true;
}

let moving = false; // the input loses the focus while it changes its place

function place(where) {
  moving = true;
  where();
  moving = false;
}

const toEnd = () => {
  if (box.querySelector(".chip:last-of-type")?.compareDocumentPosition(input) & Node.DOCUMENT_POSITION_PRECEDING) place(() => list.before(input));
};

function edit(el) {
  if (input.value.trim() !== "" && !commit()) return; // first what is half written
  const text = el.dataset.token;
  place(() => el.replaceWith(input));
  input.value = text;
  input.focus();
  input.setSelectionRange(text.length, text.length);
  suggest();
}

function removeChip(el) {
  const next = el.nextElementSibling;
  el.remove();
  (next?.matches(".chip") ? next.firstElementChild : input).focus();
}

/** query is the whole text. */
const query = () => [...box.querySelectorAll(".chip, #q")].map((el) => (el === input ? input.value.trim() : el.dataset.token)).filter(Boolean).join(" ");

const list = document.createElement("ul"); // of the suggestions
const inTokens = !input.hasAttribute("aria-invalid"); // a mistake stays as it was typed

if (inTokens) {
  box.querySelector(".chips")?.remove();
  const sent = document.createElement("input");
  sent.type = "hidden";
  sent.name = "q";
  input.removeAttribute("name");
  form.append(sent);
  commit();
  form.addEventListener("submit", () => (sent.value = query()));
  // What the browser kept of the page is as it was sent.
  addEventListener("pageshow", (e) => e.persisted && commit());

  box.addEventListener("click", (e) => {
    const el = e.target.closest(".chip");
    if (!el) {
      if (!e.target.closest("ul")) input.focus();
    } else if (e.target.closest(".remove")) removeChip(el);
    else if (e.target.closest("button")) edit(el);
  });
  box.addEventListener("focusout", (e) => {
    if (moving || box.contains(e.relatedTarget)) return;
    commit();
    toEnd();
  });
  box.addEventListener("keydown", (e) => {
    if (e.ctrlKey || e.altKey || e.metaKey || e.isComposing) return;
    const el = e.target.closest(".chip");
    const step = (from, side) => {
      const to = side === "ArrowLeft" ? from.previousElementSibling : from.nextElementSibling;
      const target = to?.matches(".chip") ? to.firstElementChild : to === input ? input : null;
      if (!target) return;
      e.preventDefault();
      target.focus();
    };
    if (el) {
      if (e.key === "ArrowLeft" || e.key === "ArrowRight") step(el, e.key);
      else if (e.key === "Delete" || e.key === "Backspace") {
        e.preventDefault();
        removeChip(el);
      }
      return;
    }
    if (e.target !== input || e.defaultPrevented) return;
    const { selectionStart: from, selectionEnd: to, value } = input;
    if (from !== to) return;
    const before = input.previousElementSibling?.matches(".chip") ? input.previousElementSibling : null;
    if (e.key === "Backspace" && value === "" && before) {
      e.preventDefault();
      edit(before);
    } else if (e.key === "ArrowLeft" && from === 0) step(input, e.key);
    else if (e.key === "ArrowRight" && to === value.length) step(input, e.key);
    else if (e.key === " " && to === value.length && commit()) {
      e.preventDefault();
      suggest();
    }
  });
} else {
  // The text before the mark, in the units of the browser.
  const mark = byID("mistake");
  input.focus();
  if (mark?.previousSibling) {
    const at = mark.previousSibling.textContent.length;
    input.setSelectionRange(at, mark.textContent === "…" ? at : at + mark.textContent.length);
  } else input.select();
}

// Suggestions of fields, and of values where they are few.

list.id = "suggestions";
list.className = "suggestions";
list.hidden = true;
list.setAttribute("role", "listbox");
list.setAttribute("aria-label", t("ui.js.search.suggestions"));
box.append(list);
for (const [name, value] of [["role", "combobox"], ["aria-autocomplete", "list"], ["aria-expanded", "false"], ["aria-controls", list.id]]) input.setAttribute(name, value);
let active = -1;

/** word is the part that ends where the person writes. */
function word() {
  const end = input.selectionStart;
  const last = parts(input.value.slice(0, end)).at(-1);
  if (!last || last[1] !== end || "()-".includes(input.value.slice(last[0], end))) return null;
  return { from: last[0], end, text: input.value.slice(last[0], end) };
}

/** offers are the texts that could be meant, with what they are. */
function offers(text) {
  const colon = text.indexOf(":");
  if (colon < 0) {
    if (/^\+?[\d*]{3,}$/.test(text)) return ["number", "from", "to"].map((n) => ({ insert: `${n}:${text}`, about: field(n).about }));
    if (/^[^"]+@/.test(text)) return [{ insert: `callid:${text}`, about: field("callid").about }];
    return fields.filter((f) => f.names.some((n) => n.startsWith(text.toLowerCase()))).map((f) => ({ insert: `${f.name}:`, about: f.about }));
  }
  const f = field(text.slice(0, colon));
  const typed = text.slice(colon + 1).toLowerCase();
  return (f?.values ?? []).filter((v) => v.toLowerCase().startsWith(typed) && v.toLowerCase() !== typed).map((v) => ({ insert: `${f.name}:${v}`, about: `${f.name}:${v}` }));
}

function close() {
  active = -1;
  list.hidden = true;
  list.replaceChildren();
  input.setAttribute("aria-expanded", "false");
  input.removeAttribute("aria-activedescendant");
}

function suggest() {
  close();
  const now = word();
  const found = now ? offers(now.text).slice(0, 8) : [];
  if (found.length === 0) return;
  list.append(...found.map((x, i) => {
    const el = document.createElement("li");
    el.id = `suggestion-${i}`;
    el.dataset.insert = x.insert;
    el.textContent = x.about;
    el.setAttribute("role", "option");
    el.setAttribute("aria-selected", "false");
    return el;
  }));
  list.hidden = false;
  input.setAttribute("aria-expanded", "true");
}

function choose(i) {
  const n = list.children.length;
  active = (i + n) % n;
  [...list.children].forEach((el, k) => el.setAttribute("aria-selected", String(k === active)));
  input.setAttribute("aria-activedescendant", list.children[active].id);
  list.children[active].scrollIntoView({ block: "nearest" });
}

function pick(el) {
  const now = word();
  input.setRangeText(el.dataset.insert, now.from, now.end, "end");
  close();
  if (!el.dataset.insert.endsWith(":") && inTokens) commit();
  else suggest();
}

input.addEventListener("input", suggest);
input.addEventListener("blur", close);
input.addEventListener("keydown", (e) => {
  if (list.hidden || e.isComposing) return;
  if (e.key === "ArrowDown") choose(active + 1);
  else if (e.key === "ArrowUp") choose(active < 0 ? -1 : active - 1);
  else if (e.key === "Enter" && active >= 0) pick(list.children[active]);
  else if (e.key === "Escape") close();
  else return;
  e.preventDefault();
});
list.addEventListener("mousedown", (e) => {
  e.preventDefault(); // the focus stays in the field
  const el = e.target.closest("[role=option]");
  if (el) pick(el);
});

// The assisted filter: only the conditions that the field accepts.

const what = byID("field");
const how = byID("op");
const value = byID("value");
const values = document.createElement("datalist");
values.id = "values";
value.after(values);
value.setAttribute("list", values.id);

function narrow() {
  const f = field(what.value);
  for (const o of how.options) o.hidden = o.disabled = f !== undefined && !f.ops.includes(o.value);
  if (how.selectedOptions[0]?.disabled) how.value = [...how.options].find((o) => !o.disabled).value;
  value.disabled = how.value === "none";
  values.replaceChildren(...(f?.values ?? []).map((v) => new Option(v, v)));
}
what.addEventListener("change", narrow);
how.addEventListener("change", narrow);
narrow();

// A time that is changed is meant.
for (const id of ["from", "to"]) byID(id).addEventListener("input", () => (byID("last").value = ""));

for (const button of document.querySelectorAll("[data-link]")) {
  button.hidden = false;
  button.addEventListener("click", async () => {
    const link = new URL(button.dataset.link === "again" ? byID("again").href : location.href);
    link.searchParams.delete("cursor"); // it works only for who got it
    link.searchParams.delete("saved"); // the query and the period are here
    tell(await copy(link.href) ? t("ui.js.copied") : t("ui.js.not_copied_link"));
  });
}

// The row is kept with this place in the history of the tab: only the
// internal ID of the call.

const calls = document.querySelector("[data-list]");
if (calls) {
  calls.addEventListener("focusin", (e) => {
    const row = e.target.closest("[data-row]")?.dataset.row;
    if (row && history.state?.row !== row) history.replaceState({ ...history.state, row }, "");
  });

  // Two calls are chosen to compare them.
  const compare = byID("compare-button");
  const choices = [...calls.querySelectorAll(".choice")];
  const count = () => {
    const n = choices.filter((x) => x.checked).length;
    compare.disabled = n !== 2;
    for (const x of choices) x.disabled = n >= 2 && !x.checked;
  };
  if (compare) {
    calls.addEventListener("change", count);
    count();
  }

  const was = history.state?.row;
  const row = was && calls.querySelector(`[data-row="${CSS.escape(was)}"]`);
  if (row) {
    row.focus({ preventScroll: true });
    row.scrollIntoView({ block: "nearest" });
  }
}
