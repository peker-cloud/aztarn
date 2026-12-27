// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package webrig

import (
	"fmt"
	"time"
)

// LongCall plays a call in progress with that many messages, one per
// millisecond. The collector needs limits that let it in.
func (r *Rig) LongCall(messages int) (uuid string) {
	const id = "long@example.com"
	at := r.Clock.Now()
	list := []Message{{At: at, First: "INVITE sip:5550002@example.com SIP/2.0", CallID: id, CSeq: "1 INVITE"}}
	for i := 1; i < messages; i++ {
		list = append(list, Message{At: at.Add(time.Duration(i) * time.Millisecond), First: "INFO sip:5550002@example.com SIP/2.0", CallID: id, CSeq: fmt.Sprintf("%d INFO", i+1)})
	}
	r.Play(list...)
	return r.Live(id, messages)
}

// LadderPause is JavaScript that goes through the messages of an open call,
// with the wheel and then with the keyboard, and gives the longest time
// between two images in milliseconds (spec 005 SC-003).
const LadderPause = `new Promise((done) => {
  const place = document.querySelector(".ladder");
  let last = 0, longest = 0, n = 0;
  const step = (now) => {
    if (last) longest = Math.max(longest, now - last);
    last = now;
    if (++n > 240) return done(longest);
    if (n < 120) place.scrollTop += 700;
    else {
      if (n === 120) document.querySelector('.hop[tabindex="0"]').focus();
      document.activeElement.dispatchEvent(new KeyboardEvent("keydown", { key: n % 40 ? "PageDown" : "End", bubbles: true, cancelable: true }));
    }
    requestAnimationFrame(step);
  };
  requestAnimationFrame(step);
})`
