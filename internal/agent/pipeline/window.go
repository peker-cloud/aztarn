// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package pipeline

import (
	"net/netip"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/batch"
	"github.com/peker-cloud/aztarn/internal/agent/flow"
	"github.com/peker-cloud/aztarn/internal/capture/filter"
)

// inWindow tells the entries of the window from those of the fingerprint of
// the same flow.
const inWindow = 1 << 63

// openWindow connects the window of streams in progress (007 R-05).
func (p *Pipeline) openWindow() {
	w := flow.NewWindow(p.flows)
	p.window = w
	p.limitWindow()
	w.Look = func(k flow.Key, r flow.Ref, until int64) bool {
		return p.full.Add(filter.Entry{
			Endpoint: filter.Endpoint{Addr: k.Dst.Addr(), Port: k.Dst.Port()}, Purpose: filter.PurposeFingerprint, Owner: windowOwner(r),
			ExpiresAt: time.Unix(0, until),
		}) == nil
	}
	w.Stop = func(k flow.Key, r flow.Ref) {
		p.full.Remove(filter.Endpoint{Addr: k.Dst.Addr(), Port: k.Dst.Port()}, filter.PurposeFingerprint, windowOwner(r))
	}
	w.Send = func(f *flow.Flow, hashes []uint64, first int64) {
		p.builder.AddFingerprint(batch.InProgressOf(f, hashes, first))
	}
}

func windowOwner(r flow.Ref) uint64 { return uint64(r.Index)<<32 | uint64(r.Gen) | inWindow }

// limitWindow applies the configuration: a quarter of the places stays for
// new streams.
func (p *Pipeline) limitWindow() {
	p.window.Max = min(p.cfg.InProgress, p.cfg.FullLengthFP*3/4)
}

// addresses gives the window the addresses of this node when they change.
func (p *Pipeline) addresses() {
	l := p.Addresses.Load()
	if l == p.own {
		return
	}
	p.own = l
	p.window.Own = make(map[netip.Addr]struct{}, len(*l))
	for _, a := range *l {
		p.window.Own[a] = struct{}{}
	}
}
