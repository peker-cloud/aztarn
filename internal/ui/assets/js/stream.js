// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// A live stream that connects again by itself, rests while nobody sees the
// page, and says when its values are not current.

const hiddenFor = 10_000; // ms without being seen before it closes
const staleAfter = 5_000; // ms without connection, or without a beat, before its values are old
const answerIn = 10_000; // ms for a try to connect
const longest = 30_000; // ms between two tries

// The end of these is the end of the session, or of the permission for it. The
// page is asked for again, and the server answers with the sign-in screen or
// says what is missing.
const signedOut = new Set(["expired", "revoked", "renewed", "permissions_changed", "sign_out", "idle", "max", "limit"]);

export class Stream {
  #url;
  #events;
  #state;
  #source = null;
  #tries = 0;
  #last = null; // when the last event came
  #retry = 0;
  #stale = 0;
  #silent = 0;
  #rest = 0;
  #over = false;

  /** events are functions by the name of the event. state is called with
   *  "current", "old" or "refused", when the last event came, and the AZ code
   *  of a refusal. */
  constructor(url, events, state) {
    this.#url = url;
    this.#events = events;
    this.#state = state;
    document.addEventListener("visibilitychange", () => this.#seen());
    this.#seen();
  }

  /** close is for a stream that is not needed any more. */
  close() {
    this.#over = true;
    clearTimeout(this.#rest);
    this.#close();
    clearTimeout(this.#stale);
  }

  #seen() {
    clearTimeout(this.#rest);
    if (this.#over) return;
    if (document.hidden) {
      this.#rest = setTimeout(() => this.#close(), hiddenFor);
    } else if (!this.#source && !this.#retry) {
      this.#open();
    }
  }

  #close() {
    clearTimeout(this.#silent);
    clearTimeout(this.#retry);
    this.#retry = 0;
    this.#source?.close();
    this.#source = null;
    this.#lost();
  }

  #lost(after = staleAfter) {
    this.#stale ||= setTimeout(() => this.#state("old", this.#last), after);
  }

  // A network that disappears closes nothing: only the silence tells.
  #heard() {
    clearTimeout(this.#silent);
    this.#silent = setTimeout(() => {
      this.#lost(0);
      this.#again();
    }, staleAfter);
  }

  #open() {
    const source = (this.#source = new EventSource(this.#url));
    const on = (name, f) =>
      source.addEventListener(name, (e) => {
        if (source !== this.#source) return;
        this.#last = new Date();
        this.#heard();
        f(JSON.parse(e.data));
      });
    for (const [name, f] of Object.entries(this.#events)) on(name, f);
    on("beat", () => {});
    clearTimeout(this.#silent);
    this.#silent = setTimeout(() => this.#again(), answerIn);
    on("end", ({ reason }) => {
      if (signedOut.has(reason)) {
        this.#close();
        // When this page signs out it is leaving already: a reload would
        // cancel that.
        setTimeout(() => location.reload(), 500);
      } else {
        this.#again(1000);
      }
    });
    source.onopen = () => {
      if (source !== this.#source) return;
      clearTimeout(this.#stale);
      this.#stale = 0;
      this.#tries = 0;
      this.#heard();
      this.#state("current", this.#last);
    };
    source.onerror = () => {
      if (source !== this.#source) return;
      // Closed means that the server answered with something else.
      if (source.readyState === EventSource.CLOSED) this.#ask();
      else this.#again();
    };
  }

  #again(after = Math.min(1000 * 2 ** this.#tries++, longest)) {
    clearTimeout(this.#silent);
    this.#source?.close();
    this.#source = null;
    this.#lost();
    clearTimeout(this.#retry);
    // Not all at once after a restart of the server.
    this.#retry = setTimeout(() => {
      this.#retry = 0;
      if (!document.hidden) this.#open();
    }, after * (0.75 + Math.random() / 2));
  }

  // A stream does not say why it was refused.
  async #ask() {
    clearTimeout(this.#silent);
    const gone = new AbortController();
    const late = setTimeout(() => gone.abort(), answerIn);
    try {
      const answer = await fetch(this.#url, { signal: gone.signal, headers: { "Aztarn-Passive": "1" } });
      if (answer.status === 401) {
        location.reload();
        return;
      }
      if (!answer.ok) {
        const said = await answer.text().catch(() => "");
        this.#state("refused", this.#last, /AZ-\d{4}/.exec(said)?.[0]);
        this.#again(longest);
        return;
      }
    } catch {
      // Not reachable: as any other loss.
    } finally {
      clearTimeout(late);
      gone.abort();
    }
    this.#again();
  }
}
