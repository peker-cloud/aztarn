// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package dialog

import (
	"bytes"
	"net/netip"

	"github.com/peker-cloud/aztarn/internal/sdp"
	"github.com/peker-cloud/aztarn/internal/sip"
)

// Bounds (data-model.md, Expected media).
const (
	MaxMedia        = sdp.MaxMedia
	MaxPayloadTypes = 32
	MaxDirHistory   = 16
)

// Origin is the SDP exchange that set an endpoint.
type Origin uint8

// Origins.
const (
	OriginOffer Origin = iota
	OriginAnswer
	OriginReinvite
	OriginUpdate
	OriginCandidatePromoted
)

var originNames = [...]string{"offer", "answer", "reinvite", "update", "candidate_promoted"}

func (o Origin) String() string { return originNames[o] }

// Secure is the media protection announced in SDP.
type Secure uint8

// Protections.
const (
	SecureNone Secure = iota
	SecureSRTP
	SecureDTLSSRTP
)

var secureNames = [...]string{"none", "srtp", "dtls_srtp"}

func (s Secure) String() string { return secureNames[s] }

// PayloadType is a payload type announced in SDP.
type PayloadType struct {
	PT        uint8
	Encoding  string
	ClockRate uint32 // 0 when unknown
}

// DirChange is one entry of the direction history.
type DirChange struct {
	At          int64
	FromOfferer bool
	Dir         sdp.Direction
}

// ExpectedMedia is one SDP media section of a dialog. "Offer" is the side
// that sent the first offer of the dialog, "Answer" the other side; later
// re-INVITEs and UPDATEs from either side update the side that sent them.
type ExpectedMedia struct {
	Index        int
	Offer        netip.AddrPort // endpoint announced by the offerer side
	Answer       netip.AddrPort // endpoint announced by the answerer side
	OfferRTCP    netip.AddrPort
	AnswerRTCP   netip.AddrPort
	offerMux     bool
	answerMux    bool
	offerDirSet  bool
	answerDirSet bool
	PayloadTypes []PayloadType
	OfferDir     sdp.Direction
	AnswerDir    sdp.Direction
	DirHistory   []DirChange
	Secure       Secure
	Closed       bool   // port 0
	Origin       Origin // of the last change
	Version      uint32 // increases on every change of endpoints
}

// RTCPMux reports whether both sides announced a=rtcp-mux.
func (e *ExpectedMedia) RTCPMux() bool { return e.offerMux && e.answerMux }

// ClockRate returns the clock rate of a payload type, or 0.
func (e *ExpectedMedia) ClockRate(pt uint8) uint32 {
	for _, p := range e.PayloadTypes {
		if p.PT == pt {
			return p.ClockRate
		}
	}
	if r, ok := sdp.StaticClockRate(pt); ok {
		return r
	}
	return 0
}

// ApplySDP applies an SDP body carried by m. It returns true when the
// expected endpoints changed, so the flow table must be updated.
func (d *Dialog) ApplySDP(now int64, m *sip.Message, s *sdp.Session) bool {
	from := d.sender(m)
	if !d.sdpSeen {
		d.sdpSeen, d.offerer = true, from
	}
	var origin Origin
	switch {
	case d.pending == partyNone:
		d.pending = from
		origin = OriginOffer
		if d.State != Early {
			origin = OriginReinvite
			if bytes.Equal(m.CSeqMethod, methodUpdate) {
				origin = OriginUpdate
			}
		}
	case d.pending != from:
		d.pending = partyNone
		origin = OriginAnswer
	default:
		// The same side again (183 then 200, or a retransmission).
		origin = OriginAnswer
		if from == d.offerer && d.State == Early {
			origin = OriginOffer
		}
	}
	fromOfferer := from == d.offerer
	changed := false
	for i := range s.Media() {
		sm := &s.Media()[i]
		for len(d.Media) <= i {
			d.Media = append(d.Media, ExpectedMedia{Index: len(d.Media)})
		}
		em := &d.Media[i]
		var ep, rtcp netip.AddrPort
		if sm.Addr.IsValid() && sm.Port != 0 {
			ep = netip.AddrPortFrom(sm.Addr.Unmap(), sm.Port)
			rport := sm.RTCPPort
			if rport == 0 {
				rport = sm.Port + 1
			}
			raddr := sm.Addr
			if sm.RTCPAddr.IsValid() {
				raddr = sm.RTCPAddr
			}
			rtcp = netip.AddrPortFrom(raddr.Unmap(), rport)
		}
		dir := sm.Dir
		if fromOfferer {
			if em.Offer != ep || em.OfferRTCP != rtcp {
				em.Offer, em.OfferRTCP, changed = ep, rtcp, true
				em.Version++
			}
			em.offerMux = sm.RTCPMux
			if dir != em.OfferDir || !em.offerDirSet {
				em.addDir(now, true, dir)
			}
			em.OfferDir, em.offerDirSet = dir, true
		} else {
			if em.Answer != ep || em.AnswerRTCP != rtcp {
				em.Answer, em.AnswerRTCP, changed = ep, rtcp, true
				em.Version++
			}
			em.answerMux = sm.RTCPMux
			if dir != em.AnswerDir || !em.answerDirSet {
				em.addDir(now, false, dir)
			}
			em.AnswerDir, em.answerDirSet = dir, true
		}
		em.Closed = sm.Port == 0
		switch {
		case sm.Fingerprint:
			em.Secure = SecureDTLSSRTP
		case sm.Secure():
			em.Secure = SecureSRTP
		}
		em.Origin = origin
		em.setPayloadTypes(sm)
	}
	return changed
}

func (e *ExpectedMedia) addDir(now int64, fromOfferer bool, dir sdp.Direction) {
	if len(e.DirHistory) == MaxDirHistory {
		copy(e.DirHistory, e.DirHistory[1:])
		e.DirHistory = e.DirHistory[:MaxDirHistory-1]
	}
	e.DirHistory = append(e.DirHistory, DirChange{At: now, FromOfferer: fromOfferer, Dir: dir})
}

func (e *ExpectedMedia) setPayloadTypes(sm *sdp.Media) {
	for _, pt := range sm.Formats() {
		if len(e.PayloadTypes) == MaxPayloadTypes {
			return
		}
		found := false
		for _, have := range e.PayloadTypes {
			if have.PT == pt {
				found = true
				break
			}
		}
		if found {
			continue
		}
		p := PayloadType{PT: pt}
		for _, r := range sm.RTPMaps() {
			if r.PT == pt {
				p.Encoding, p.ClockRate = string(r.Encoding), r.ClockRate
			}
		}
		if p.ClockRate == 0 {
			p.ClockRate, _ = sdp.StaticClockRate(pt)
		}
		e.PayloadTypes = append(e.PayloadTypes, p)
	}
}
