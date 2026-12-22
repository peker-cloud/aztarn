// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package dialog

import (
	"bytes"
	"errors"
	"time"

	"github.com/peker-cloud/aztarn/internal/sip"
)

// Bounds (data-model.md, Dialog; research.md R-09).
const (
	MaxCallID      = 256
	MaxTag         = 128
	chunk          = 1024
	TerminateGrace = 32 * time.Second // BYE or CANCEL without a final response
	IdleForEvict   = 30 * time.Second
)

// State is the dialog state.
type State uint8

// States.
const (
	Early State = iota
	Confirmed
	Terminating
	Closed
)

var stateNames = [...]string{"early", "confirmed", "terminating", "closed"}

func (s State) String() string { return stateNames[s] }

// CloseReason is why a dialog closed.
type CloseReason uint8

// Close reasons.
const (
	ReasonNone CloseReason = iota
	ReasonBye
	ReasonCancel
	ReasonRejected
	ReasonTimeoutNoMedia
	ReasonTimeoutSessionTimer
	ReasonTimeoutMaxDuration
	ReasonTimeoutUnanswered
	ReasonEvicted
	ReasonShutdown
)

var reasonNames = [...]string{
	"", "bye", "cancel", "rejected", "timeout_no_media", "timeout_session_timer",
	"timeout_max_duration", "timeout_unanswered", "evicted", "shutdown",
}

func (r CloseReason) String() string { return reasonNames[r] }

// Timeouts of the state machine.
type Timeouts struct {
	NoMedia           time.Duration
	SessionTimerGrace time.Duration
	MaxDuration       time.Duration
	Unanswered        time.Duration
}

// DefaultTimeouts are the defaults of the clarification session.
var DefaultTimeouts = Timeouts{
	NoMedia: 5 * time.Minute, SessionTimerGrace: 32 * time.Second,
	MaxDuration: 24 * time.Hour, Unanswered: 3 * time.Minute,
}

// Ref identifies a dialog slot and its generation, so a reference held
// by a flow does not follow the slot to the next dialog.
type Ref struct {
	Index uint32
	Gen   uint32
}

// Dialog is one SIP dialog created by an INVITE (FR-009, FR-010).
type Dialog struct {
	Ref Ref

	callID          []byte
	CallIDTruncated bool
	fromTag, toTag  []byte
	OtherToTags     uint32 // responses from other forks

	State          State
	CreatedAt      int64 // ns, kernel timestamps
	AnsweredAt     int64
	LastMessageAt  int64
	LastMediaAt    int64
	SessionExpires time.Duration
	refreshedAt    int64
	terminatingAt  int64
	pendingReason  CloseReason
	CloseReason    CloseReason
	ClosedAt       int64

	Media   []ExpectedMedia
	offerer party
	sdpSeen bool
	pending party // the party whose offer waits for an answer, or none

	hash      uint64
	nextHash  uint32 // index+1 of the next dialog with the same hash
	wheelAt   int64  // second of the wheel slot it is in
	wheelPrev uint32 // index+1 links in the slot
	wheelNext uint32
	inWheel   bool
	inUse     bool
}

// CallID returns the Call-ID (at most 256 bytes).
func (d *Dialog) CallID() []byte { return d.callID }

// FromTag returns the From tag of the INVITE.
func (d *Dialog) FromTag() []byte { return d.fromTag }

// ToTag returns the first To tag seen on a response.
func (d *Dialog) ToTag() []byte { return d.toTag }

// ErrFull is returned by Create when the table is full and no dialog has
// been idle for 30 s.
var ErrFull = errors.New("dialog: table full")

// Table holds the dialogs. It is owned by the pipeline goroutine.
type Table struct {
	Max      int
	Timeouts Timeouts

	chunks [][]Dialog
	n      int // slots ever used
	free   []uint32
	byHash map[uint64]uint32 // hash → index+1 of the first dialog
	active int

	wheel     [wheelSlots]uint32 // index+1 of the first dialog per slot
	wheelBase int64              // second processed last

	Evicted uint64
	Refused uint64
}

const wheelSlots = 64

// NewTable returns a table for up to max dialogs.
func NewTable(max int, to Timeouts) *Table {
	return &Table{Max: max, Timeouts: to, byHash: map[uint64]uint32{}}
}

// Len returns the number of active dialogs.
func (t *Table) Len() int { return t.active }

// At returns the dialog of a slot index.
func (t *Table) At(i uint32) *Dialog { return &t.chunks[i/chunk][i%chunk] }

// Get returns the dialog of a reference, or nil when the slot moved on.
func (t *Table) Get(r Ref) *Dialog {
	if int(r.Index) >= t.n {
		return nil
	}
	d := t.At(r.Index)
	if !d.inUse || d.Ref.Gen != r.Gen {
		return nil
	}
	return d
}

func hashCallID(b []byte) uint64 {
	h := uint64(14695981039346656037)
	for _, c := range b {
		h ^= uint64(c)
		h *= 1099511628211
	}
	return h
}

func clip(b []byte, n int) ([]byte, bool) {
	if len(b) > n {
		return b[:n], true
	}
	return b, false
}

// Lookup finds the dialog of a Call-ID without allocating.
func (t *Table) Lookup(callID []byte) *Dialog {
	callID, _ = clip(callID, MaxCallID)
	h := hashCallID(callID)
	for i := t.byHash[h]; i != 0; {
		d := t.At(i - 1)
		if bytes.Equal(d.callID, callID) {
			return d
		}
		i = d.nextHash
	}
	return nil
}

// Create adds a dialog for an INVITE outside any known dialog. When the
// table is full, the dialog idle the longest (30 s or more) is closed
// with reason evicted and passed to onClose; when none is idle, ErrFull
// is returned.
func (t *Table) Create(now int64, m *sip.Message, onClose func(*Dialog)) (*Dialog, error) {
	if t.active >= t.Max {
		if !t.evict(now, onClose) {
			t.Refused++
			return nil, ErrFull
		}
	}
	var idx uint32
	if n := len(t.free); n > 0 {
		idx, t.free = t.free[n-1], t.free[:n-1]
	} else {
		if t.n%chunk == 0 {
			t.chunks = append(t.chunks, make([]Dialog, chunk))
		}
		idx = uint32(t.n)
		t.n++
	}
	d := t.At(idx)
	gen := d.Ref.Gen + 1
	media := d.Media[:0]
	cid, fromTag := d.callID[:0], d.fromTag[:0]
	*d = Dialog{Ref: Ref{idx, gen}, inUse: true, Media: media, pending: partyNone}
	var trunc bool
	var c []byte
	c, trunc = clip(m.CallID, MaxCallID)
	d.callID = append(cid, c...)
	d.CallIDTruncated = trunc
	ft, _ := clip(m.FromTag, MaxTag)
	d.fromTag = append(fromTag, ft...)
	d.toTag = d.toTag[:0]
	d.State = Early
	d.CreatedAt, d.LastMessageAt = now, now
	d.hash = hashCallID(d.callID)
	d.nextHash = t.byHash[d.hash]
	t.byHash[d.hash] = idx + 1
	t.active++
	t.schedule(d, now)
	return d, nil
}

func (t *Table) evict(now int64, onClose func(*Dialog)) bool {
	var victim *Dialog
	var victimAt int64
	for i := range t.n {
		d := t.At(uint32(i))
		if !d.inUse {
			continue
		}
		last := max(d.LastMessageAt, d.LastMediaAt)
		if time.Duration(now-last) < IdleForEvict {
			continue
		}
		if victim == nil || last < victimAt {
			victim, victimAt = d, last
		}
	}
	if victim == nil {
		return false
	}
	t.Evicted++
	t.Close(victim, now, ReasonEvicted, onClose)
	return true
}

// Close closes a dialog with a reason, calls onClose and frees the slot.
// The slot is reused afterwards: onClose must copy what it keeps.
func (t *Table) Close(d *Dialog, now int64, r CloseReason, onClose func(*Dialog)) {
	if !d.inUse {
		return
	}
	d.State, d.CloseReason, d.ClosedAt = Closed, r, now
	if onClose != nil {
		onClose(d)
	}
	t.unschedule(d)
	// Unlink from the hash chain.
	idx := d.Ref.Index + 1
	if t.byHash[d.hash] == idx {
		if d.nextHash == 0 {
			delete(t.byHash, d.hash)
		} else {
			t.byHash[d.hash] = d.nextHash
		}
	} else {
		for i := t.byHash[d.hash]; i != 0; {
			p := t.At(i - 1)
			if p.nextHash == idx {
				p.nextHash = d.nextHash
				break
			}
			i = p.nextHash
		}
	}
	d.inUse = false
	t.active--
	t.free = append(t.free, d.Ref.Index)
}

// CloseAll closes every dialog, at shutdown.
func (t *Table) CloseAll(now int64, r CloseReason, onClose func(*Dialog)) {
	for i := range t.n {
		if d := t.At(uint32(i)); d.inUse {
			t.Close(d, now, r, onClose)
		}
	}
}

// Media records RTP or RTCP of one of the dialog's flows.
func (d *Dialog) MediaSeen(now int64) {
	if now > d.LastMediaAt {
		d.LastMediaAt = now
	}
}

// party is the caller (UAC of the initial INVITE) or the callee.
type party uint8

const (
	partyNone party = iota
	partyCaller
	partyCallee
)

// sender returns which party sent m: requests carry the caller's From
// tag when the caller sends them; a response comes from the party that
// did not send the request.
func (d *Dialog) sender(m *sip.Message) party {
	fromCaller := bytes.Equal(m.FromTag, d.fromTag)
	if m.IsRequest == fromCaller {
		return partyCaller
	}
	return partyCallee
}

var (
	methodInvite = []byte("INVITE")
	methodBye    = []byte("BYE")
	methodCancel = []byte("CANCEL")
	methodUpdate = []byte("UPDATE")
)

// OnMessage applies a SIP message of the dialog to the state machine and
// reports whether the dialog closed. The SDP body is applied separately
// with ApplySDP.
func (t *Table) OnMessage(d *Dialog, now int64, m *sip.Message, onClose func(*Dialog)) bool {
	if now > d.LastMessageAt {
		d.LastMessageAt = now
	}
	if m.IsRequest {
		switch {
		case bytes.Equal(m.Method, methodBye):
			if d.State != Terminating {
				d.State, d.terminatingAt, d.pendingReason = Terminating, now, ReasonBye
			}
		case bytes.Equal(m.Method, methodCancel):
			if d.State == Early {
				d.State, d.terminatingAt, d.pendingReason = Terminating, now, ReasonCancel
			}
		}
		t.schedule(d, now)
		return false
	}
	final := m.Status >= 200
	switch {
	case bytes.Equal(m.CSeqMethod, methodInvite):
		if len(m.ToTag) > 0 {
			switch {
			case len(d.toTag) == 0:
				tt, _ := clip(m.ToTag, MaxTag)
				d.toTag = append(d.toTag[:0], tt...)
			case !bytes.Equal(d.toTag, m.ToTag) && m.Status < 300:
				d.OtherToTags++
			}
		}
		switch {
		case m.Status >= 200 && m.Status < 300:
			switch {
			case d.State == Early:
				d.State, d.AnsweredAt = Confirmed, now
			case d.State == Terminating && d.pendingReason == ReasonCancel:
				// The 2xx crossed the CANCEL: the call is answered and the
				// CANCEL has no effect (RFC 3261 section 9.1).
				d.State, d.AnsweredAt, d.terminatingAt, d.pendingReason = Confirmed, now, 0, ReasonNone
			}
			t.sessionTimer(d, now, m)
		case final && d.State == Early:
			t.Close(d, now, ReasonRejected, onClose)
			return true
		case final && d.State == Terminating && d.pendingReason == ReasonCancel:
			// 487 Request Terminated after CANCEL.
			t.Close(d, now, ReasonCancel, onClose)
			return true
		}
	case bytes.Equal(m.CSeqMethod, methodUpdate):
		if m.Status >= 200 && m.Status < 300 {
			t.sessionTimer(d, now, m)
		}
	case final && d.State == Terminating && bytes.Equal(m.CSeqMethod, methodBye):
		t.Close(d, now, ReasonBye, onClose)
		return true
	case final && d.State == Terminating && bytes.Equal(m.CSeqMethod, methodCancel) && d.AnsweredAt == 0:
		// The CANCEL transaction completed; the 487 may follow, but the
		// call is over.
		t.Close(d, now, ReasonCancel, onClose)
		return true
	}
	t.schedule(d, now)
	return false
}

// sessionTimer records a negotiated session timer and its refreshes.
func (t *Table) sessionTimer(d *Dialog, now int64, m *sip.Message) {
	if m.SessionExpires > 0 {
		d.SessionExpires = time.Duration(m.SessionExpires) * time.Second
	}
	d.refreshedAt = now
}

// deadline returns when the dialog must next be checked, and the reason
// it would close then.
func (t *Table) deadline(d *Dialog) (int64, CloseReason) {
	at := d.CreatedAt + int64(t.Timeouts.MaxDuration)
	r := ReasonTimeoutMaxDuration
	consider := func(x int64, why CloseReason) {
		if x < at {
			at, r = x, why
		}
	}
	switch d.State {
	case Early:
		consider(d.LastMessageAt+int64(t.Timeouts.Unanswered), ReasonTimeoutUnanswered)
	case Confirmed:
		consider(max(d.LastMediaAt, d.AnsweredAt)+int64(t.Timeouts.NoMedia), ReasonTimeoutNoMedia)
		if d.SessionExpires > 0 {
			consider(d.refreshedAt+int64(d.SessionExpires+t.Timeouts.SessionTimerGrace), ReasonTimeoutSessionTimer)
		}
	case Terminating:
		consider(d.terminatingAt+int64(TerminateGrace), d.pendingReason)
	}
	return at, r
}

// Tick closes the dialogs whose deadline passed. Call it once per second.
func (t *Table) Tick(now int64, onClose func(*Dialog)) {
	sec := now / int64(time.Second)
	if t.wheelBase == 0 {
		t.wheelBase = sec - 1
	}
	for s := t.wheelBase + 1; s <= sec; s++ {
		slot := &t.wheel[s%wheelSlots]
		// Detach the slot list, then recheck each entry.
		i := *slot
		*slot = 0
		for i != 0 {
			d := t.At(i - 1)
			i = d.wheelNext
			d.inWheel, d.wheelPrev, d.wheelNext = false, 0, 0
			at, r := t.deadline(d)
			if at <= now {
				t.Close(d, now, r, onClose)
				continue
			}
			t.insert(d, at)
		}
		if sec-s >= wheelSlots {
			s = sec - wheelSlots // a long pause: every slot was visited
		}
	}
	t.wheelBase = sec
}

// schedule puts the dialog in the slot of its deadline. Entries are
// rechecked lazily: activity later than the deadline only moves it when
// the slot fires.
func (t *Table) schedule(d *Dialog, now int64) {
	at, _ := t.deadline(d)
	if d.inWheel {
		if d.wheelAt <= at/int64(time.Second) {
			return // fires earlier and is rechecked then
		}
		t.unschedule(d)
	}
	t.insert(d, at)
}

func (t *Table) insert(d *Dialog, at int64) {
	sec := at / int64(time.Second)
	// Deadlines beyond the wheel wait in the last slot and are rechecked.
	if sec > t.wheelBase+wheelSlots-1 && t.wheelBase != 0 {
		sec = t.wheelBase + wheelSlots - 1
	}
	if t.wheelBase != 0 && sec <= t.wheelBase {
		sec = t.wheelBase + 1
	}
	slot := &t.wheel[sec%wheelSlots]
	d.wheelAt, d.inWheel, d.wheelPrev = sec, true, 0
	d.wheelNext = *slot
	if *slot != 0 {
		t.At(*slot - 1).wheelPrev = d.Ref.Index + 1
	}
	*slot = d.Ref.Index + 1
}

func (t *Table) unschedule(d *Dialog) {
	if !d.inWheel {
		return
	}
	if d.wheelPrev != 0 {
		t.At(d.wheelPrev - 1).wheelNext = d.wheelNext
	} else {
		t.wheel[d.wheelAt%wheelSlots] = d.wheelNext
	}
	if d.wheelNext != 0 {
		t.At(d.wheelNext - 1).wheelPrev = d.wheelPrev
	}
	d.inWheel, d.wheelPrev, d.wheelNext = false, 0, 0
}
