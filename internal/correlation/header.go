// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package correlation

import (
	"bytes"
	"encoding/hex"
	"slices"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/sip"
)

// Limits of the values of a leg (data-model.md Leg).
const (
	MaxValue  = 256 // characters; a longer one identifies nothing
	maxValues = 16
)

// headerValue is a value as it is compared.
type headerValue struct {
	name, text string
	seq        uint32 // of the message
}

// readHeaders returns the values of the configured headers of an INVITE.
func readHeaders(m *sip.Message, headers []Header, trunk string, seq uint32) (out []headerValue) {
	for i := range headers {
		h := &headers[i]
		if trunk != "" && slices.Contains(h.IgnoreTrunks, trunk) {
			continue
		}
		for _, v := range m.All(h.Name) {
			if h.Compare == CompareSessionID {
				for _, id := range SessionIDs(v) {
					out = append(out, headerValue{h.Name, id, seq})
				}
				continue
			}
			if v = bytes.TrimSpace(v); len(v) > 0 && len(v) <= MaxValue {
				out = append(out, headerValue{h.Name, strings.ToValidUTF8(string(v), "\uFFFD"), seq})
			}
		}
	}
	return out
}

// sessionIDLength is that of an identifier of RFC 7989.
const sessionIDLength = 32

// SessionIDs reads the identifiers of a Session-ID header: that of who sent
// the message and that of the other end. A nil one says nothing.
func SessionIDs(v []byte) (out []string) {
	for i, part := range bytes.Split(v, []byte(";")) {
		part = bytes.TrimSpace(part)
		if i > 0 {
			name, value, ok := bytes.Cut(part, []byte("="))
			if !ok || !strings.EqualFold(string(bytes.TrimSpace(name)), "remote") {
				continue
			}
			part = bytes.TrimSpace(value)
		}
		if len(part) != sessionIDLength {
			continue
		}
		id := strings.ToLower(string(part))
		if _, err := hex.DecodeString(id); err != nil || strings.Trim(id, "0") == "" || slices.Contains(out, id) {
			continue
		}
		out = append(out, id)
	}
	return out
}

// read takes the identifiers of the INVITEs that were not read yet.
func (e *Engine) read(x *member, l *Leg, now time.Time) {
	for _, i := range l.Invites {
		if i.Seq <= x.read {
			continue
		}
		if x.read == 0 && e.on(ByHeader) {
			e.named(x, i.Seq, now)
		}
		x.read = i.Seq
		var m sip.Message
		if _, err := sip.Parse(i.Raw, &m, sip.Limits{}, false); err != nil {
			continue
		}
		if e.on(ByHeader) {
			for _, v := range readHeaders(&m, e.o.Settings.Headers, l.Trunk, i.Seq) {
				e.value(x, v, now)
			}
		}
		if e.on(ByReplaces) {
			e.replaces(x, &m, i.Seq)
		}
	}
}

// named links a leg with those that came before it and have its Call-ID in a
// header: a server can tell so which call it goes on with (R-02).
func (e *Engine) named(x *member, seq uint32, now time.Time) {
	for i := range e.o.Settings.Headers {
		h := &e.o.Settings.Headers[i]
		if h.Compare == CompareText && e.values.has(h.Name, x.CallID) {
			e.value(x, headerValue{h.Name, x.CallID, seq}, now)
		}
	}
}

// names makes a leg the first one with a value that is its Call-ID.
func (e *Engine) names(x *member, h headerValue, now time.Time) {
	if h.text == x.CallID {
		return
	}
	if list := e.byCallID[h.text]; len(list) > 0 {
		y := list[len(list)-1]
		e.value(y, headerValue{h.name, h.text, y.read}, now)
	}
}

// value links a leg with the first one that has its value (R-02).
func (e *Engine) value(x *member, h headerValue, now time.Time) {
	if len(x.values) >= maxValues || slices.ContainsFunc(x.values, func(o *value) bool { return strings.EqualFold(o.name, h.name) && o.text == h.text }) {
		return
	}
	v := e.values.get(h.name, h.text, now)
	x.values = append(x.values, v)
	if v.legs == 0 && v.reason == "" {
		e.names(x, h, now)
	}
	if v.reason == "" {
		switch {
		case v.legs >= MaxGroup:
			e.setAside(v, x, TooMany, now)
		case v.legs > 0 && v.open == 0 && x.Start > v.lastEnd+int64(returnAfter):
			e.setAside(v, x, Returned, now)
		}
	}
	v.legs++
	if x.ended {
		v.lastEnd = max(v.lastEnd, x.End)
	} else {
		v.open++
	}
	if v.reason != "" {
		x.reasons[ByHeader] = SharedValue
		return
	}
	if v.first.ID == (ID{}) {
		v.first, v.message = x.ref(), h.seq
		return
	}
	first := v.first
	if y := e.legs[first.ID]; y != nil {
		first = y.ref()
	}
	messages := []uint32{v.message, h.seq}
	if x.ref().Before(first) {
		slices.Reverse(messages)
	}
	ev := Evidence{Method: ByHeader, Name: h.name, Value: h.text, Messages: messages}
	if h.text == first.CallID || h.text == x.CallID {
		ev.CallID = h.text
	}
	e.join(x, first, ev, 0, false, now)
}

// ends tells the values of a leg whether it ended. A leg that was refused can
// begin again, with its answer to a challenge.
func (e *Engine) ends(x *member, closed bool) {
	ended := x.End != 0 || closed
	for _, v := range x.values {
		switch {
		case ended && !x.ended:
			v.open--
			v.lastEnd = max(v.lastEnd, x.End)
		case !ended && x.ended:
			v.open++
		}
	}
	x.ended = ended
}
