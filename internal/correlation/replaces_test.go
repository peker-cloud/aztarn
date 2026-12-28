// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package correlation

import (
	"testing"
	"time"
)

// Requirements: 007/FR-002
func TestReplaces(t *testing.T) {
	dialog := []Tags{{From: "x", To: "y"}, {From: "x", To: "z"}}
	for _, c := range []struct {
		name, header string
		want         []string
	}{
		{"tags of the caller", "Replaces: call-1;to-tag=z;from-tag=x", []string{"1-2 replaces transfer"}},
		{"tags of the called one", "Replaces: call-1 ; from-tag=y ; to-tag=x", []string{"1-2 replaces transfer"}},
		{"escaped", "Replaces: call%2D1%3Bto-tag%3Dy%3Bfrom-tag%3Dx", []string{"1-2 replaces transfer"}},
		{"another dialog", "Replaces: call-1;to-tag=q;from-tag=x", nil},
		{"another call", "Replaces: call-9;to-tag=y;from-tag=x", nil},
		{"its own call", "Replaces: call-2;to-tag=y;from-tag=x", nil},
		{"not a dialog", "Replaces: call-1", nil},
	} {
		r := newRig(t)
		a := call(1, 0)
		a.Dialogs = dialog
		r.tell(a)
		b := call(2, 5, c.header)
		b.Dialogs = dialog
		r.tell(b)
		r.want(c.name, r.joined(1, 2), c.want...)
	}
}

// Requirements: 007/FR-002, 007/FR-009, 007/FR-030
func TestReplacesInAnyOrder(t *testing.T) {
	r := newRig(t)
	b := call(2, 5, "Replaces: call-1;to-tag=y;from-tag=x")
	r.tell(b)
	a := call(1, 0)
	r.tell(a)
	r.want("without its tags", r.joined(1))
	a.Dialogs = []Tags{{From: "x", To: "y"}}
	r.tell(a)
	r.want("the dialog arrived later", r.joined(1), "1-2 replaces transfer")
	links, _ := r.Links([]Ref{{ID: a.ID}})
	if e := links[0].Evidence[0]; e.CallID != "call-1" || e.Message != 1 {
		t.Errorf("%+v", e)
	}
	if len(r.waiting) != 0 {
		t.Error("it still waits")
	}

	// Closed, within the window and after it.
	for _, c := range []struct {
		wait time.Duration
		want []string
	}{{4 * time.Minute, []string{"1-2 replaces transfer"}}, {6 * time.Minute, nil}} {
		r := newRig(t)
		a := call(1, 0)
		a.Dialogs = []Tags{{From: "x", To: "y"}}
		r.tell(a)
		r.finish(a, 1)
		r.clk.Advance(c.wait)
		r.Tick(r.clk.Now())
		b := call(2, r.clk.Now().Sub(t0).Seconds(), "Replaces: call-1;to-tag=y;from-tag=x")
		r.tell(b)
		r.want(c.wait.String(), r.joined(2), c.want...)
		r.finish(b, 500)
		r.clk.Advance(time.Hour)
		r.Tick(r.clk.Now())
		if len(r.waiting) != 0 || len(r.byCallID) != 0 {
			t.Error("legs that left still wait")
		}
	}
}

// A blind transfer has no Replaces: what joins the legs is another method,
// and the REFER marks it.
//
// Requirements: 007/FR-002
func TestTransferByRefer(t *testing.T) {
	r := newRig(t)
	a, b := call(1, 0, "X-CID: one"), call(2, 1, "X-CID: one")
	r.tell(a)
	r.tell(b)
	a.Refer = sec(10)
	r.tell(a)
	r.want("the legs before it", r.joined(1), "1-2 header")
	r.tell(call(3, 11, "X-CID: one"))
	r.want("the leg after it", r.joined(1), "1-2 header", "1-3 header transfer")

	// The REFER is told after the new leg.
	r = newRig(t)
	a = call(1, 0, "X-CID: one")
	r.tell(a)
	r.tell(call(3, 11, "X-CID: one"))
	a.Refer = sec(10)
	r.tell(a)
	r.want("told late", r.joined(3), "1-3 header transfer")
}

// B transfers A to C: the REFER is in the leg of B, and the new leg is linked
// with that of A.
//
// Requirements: 007/FR-002
func TestReferOfTheOtherSide(t *testing.T) {
	for after, want := range map[float64]bool{1: true, 40: false} {
		r := newRig(t)
		b := call(2, 0.1, "X-CID: one")
		r.tell(call(1, 0, "X-CID: one"))
		r.tell(b)
		b.Refer = sec(10)
		r.tell(b)
		r.tell(call(3, 10+after, "X-CID: one"))
		k := r.legs[leg(1)].link(leg(3))
		if k == nil || k.Transfer != want {
			t.Errorf("%v s after the REFER: %+v", after, k)
		}
		if r.legs[leg(1)].link(leg(2)).Transfer {
			t.Error("the first link is not a transfer")
		}
	}
}

// The mark does not depend on the order in which the links, or the REFER,
// are known.
//
// Requirements: 007/FR-002
func TestReferInAnyOrder(t *testing.T) {
	media := Evidence{Method: ByFingerprint}
	for name, last := range map[string]string{"the other link": "link", "the REFER": "refer"} {
		r := newRig(t)
		a, b, c := call(1, 0), call(2, 0.1), call(3, 11)
		if last == "link" {
			b.Refer = sec(10)
		}
		for _, l := range []*Leg{a, b, c} {
			r.tell(l)
		}
		link := func(n int) { r.join(r.legs[leg(n)], r.legs[leg(1)].ref(), media, 99, false, r.clk.Now()) }
		link(3)
		if r.legs[leg(1)].link(leg(3)).Transfer {
			t.Errorf("%s: a transfer that nobody knows yet", name)
		}
		link(2)
		if last == "refer" {
			b.Refer = sec(10)
			r.tell(b)
		}
		r.want(name+" last", r.joined(1), "1-2 media_fingerprint 99%", "1-3 media_fingerprint 99% transfer")
	}
}
