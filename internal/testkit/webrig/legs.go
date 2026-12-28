// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package webrig

import (
	"fmt"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Leg is a call of a whole call that a test plays, with an address of the
// PBX on one side.
type Leg struct {
	CallID, Node         string
	Src, Dst             string
	From, To             string        // numbers
	After                time.Duration // when it starts, from that of the first one
	More                 []string      // headers of its INVITE
	Status               string        // its answer, such as 200 OK
	Media                bool
	Last                 bool // with a BYE
	fromHeader, toHeader string
}

// PBX has the address of the host through which the legs pass.
const PBX = "192.0.2.50:5060"

// Transferred are the legs of a call through a PBX: a caller, an agent, and
// the carrier to which the call went on because the agent was busy.
func Transferred(name string) []Leg {
	id := func(n int) string { return fmt.Sprintf("%s-%d@example.com", name, n) }
	cid := []string{"X-CID: " + name}
	return []Leg{
		{CallID: id(1), Node: "edge-a", Src: Alice, Dst: PBX, From: "5550101", To: "5550100", More: cid, Status: "200 OK", Media: true, Last: true},
		{CallID: id(2), Node: "edge-a", Src: PBX, Dst: "192.0.2.61:5060", From: "5550101", To: "5550161", After: 400 * time.Millisecond, More: cid, Status: "486 Busy Here"},
		{CallID: id(3), Node: "edge-b", Src: PBX, Dst: Bob, From: "5550101", To: "5550202", After: 1200 * time.Millisecond, More: cid, Status: "200 OK", Media: true, Last: true},
	}
}

// PlayLegs plays the legs from their INVITE to their answer, and with end to
// their BYE. It returns their UUIDs once all are in progress.
func (r *Rig) PlayLegs(at time.Time, legs []Leg) (uuids []string) {
	r.t.Helper()
	for i := range legs {
		l := &legs[i]
		l.fromHeader, l.toHeader = fmt.Sprintf("<sip:%s@example.com>;tag=a%d", l.From, i), fmt.Sprintf("<sip:%s@example.net>", l.To)
		r.Play(l.message(at.Add(l.After), false, "INVITE sip:"+l.To+"@example.net SIP/2.0", "1 INVITE", l.More...))
		uuids = append(uuids, r.Live(l.CallID, 1))
	}
	for i := range legs {
		l := &legs[i]
		start := at.Add(l.After)
		ring, answer := start.Add(150*time.Millisecond), start.Add(700*time.Millisecond)
		if l.Last {
			answer = at.Add(3*time.Second - time.Duration(i)*60*time.Millisecond)
		}
		l.toHeader += fmt.Sprintf(";tag=b%d", i)
		if l.Last {
			r.Play(l.message(ring, true, "SIP/2.0 180 Ringing", "1 INVITE"))
		}
		r.Play(l.message(answer, true, "SIP/2.0 "+l.Status, "1 INVITE"), l.message(answer.Add(20*time.Millisecond), false, "ACK sip:"+l.To+"@example.net SIP/2.0", "1 ACK"))
		if l.Media {
			a, b := fmt.Sprintf("192.0.2.50:%d", 20000+4*i), fmt.Sprintf("192.0.2.%d:%d", 60+i, 30000+4*i)
			r.PlayMedia(Media{Node: l.Node, CallID: l.CallID, Src: b, Dst: a, At: answer, For: 20 * time.Second, SSRC: uint32(0x100 + 2*i), Packets: 1000})
			r.PlayMedia(Media{Node: l.Node, CallID: l.CallID, Src: a, Dst: b, At: answer, For: 20 * time.Second, SSRC: uint32(0x101 + 2*i), Packets: 998, Back: true})
		}
	}
	return uuids
}

// Recorder is a leg that has no identifier: only what it looks like joins it
// to the others.
func Recorder(name string) Leg {
	return Leg{CallID: name + "-recorder@example.com", Node: "edge-b", Src: PBX, Dst: "192.0.2.80:5060", From: "5550101", To: "5550180", After: 1500 * time.Millisecond, Status: "200 OK", Last: true}
}

// Resembling are the two sides of a call through a PBX that keeps no
// identifier, and more legs that leave it, each as good as the second side.
func Resembling(name string, sides int) []Leg {
	legs := []Leg{{CallID: name + "-in@example.com", Node: "edge-a", Src: Alice, Dst: PBX, From: "5550101", To: "5550100", Status: "200 OK", Last: true}}
	for i := range sides - 1 {
		legs = append(legs, Leg{
			CallID: fmt.Sprintf("%s-out-%d@example.com", name, i), Node: "edge-a", Src: PBX, Dst: fmt.Sprintf("192.0.2.%d:5060", 61+i), From: "5550101", To: "5550100",
			After: time.Duration(200+20*i) * time.Millisecond, Status: "200 OK", Last: true,
		})
	}
	return legs
}

// Resembles stores a probable link between two legs. The first one started
// before.
func (r *Rig) Resembles(at time.Time, a, b string, confidence int) {
	r.t.Helper()
	var ends [2]writeq.CallRef
	for i, s := range []string{a, b} {
		id, err := writeq.ParseUUID(s)
		if err != nil {
			r.t.Fatal(err)
		}
		ends[i] = writeq.CallRef{UUID: id, Day: storage.DateOf(at)}
	}
	link := correlation.Link{Evidence: []correlation.Evidence{{Method: correlation.BySimilarity, Host: "pbx", Score: confidence, NextBest: new(41), Version: 1, Signals: []correlation.Signal{
		{Name: "numbers", Value: new(0.5)}, {Name: "start", Value: new(0.96)}, {Name: "ringing"}, {Name: "answer", Value: new(1.0)}, {Name: "end", Value: new(1.0)}, {Name: "ports", Value: new(0.8)}, {Name: "silences"},
	}}}}
	var ids storage.Sequence
	for i := range ends {
		r.Queue.Push(&writeq.Link{
			ID: ids.Next(at), Call: ends[i], Other: ends[1-i], First: i == 0, Method: string(correlation.BySimilarity), Kind: correlation.Probable, Confidence: confidence,
			State: string(correlation.Automatic), Evidence: link.EvidenceJSON(), FoundAt: at, At: at,
		})
	}
	r.Until("the link to be stored", func() bool { return r.Queue.Len() == 0 })
}

// Reviewed stores links of calls that are not stored any more: people
// confirmed some and rejected others. The numbers of those that they
// confirmed are different, as with a server that writes its own.
func (r *Rig) Reviewed(at time.Time, confirmed, rejected int) {
	r.t.Helper()
	var ids, calls storage.Sequence
	for i := range confirmed + rejected {
		state, numbers, end := correlation.Confirmed, 0.0, 1.0
		if i >= confirmed {
			state, numbers, end = correlation.Rejected, 1, 0.55
		}
		link := correlation.Link{Evidence: []correlation.Evidence{{Method: correlation.BySimilarity, Score: 80, Signals: []correlation.Signal{
			{Name: "numbers", Value: &numbers}, {Name: "start", Value: &end}, {Name: "ringing", Value: new(0.9)}, {Name: "answer", Value: new(0.9)}, {Name: "end", Value: &end}, {Name: "ports"}, {Name: "silences"},
		}}}}
		ends := [2]writeq.CallRef{{UUID: writeq.UUID(calls.Next(at)), Day: storage.DateOf(at)}, {UUID: writeq.UUID(calls.Next(at)), Day: storage.DateOf(at)}}
		for i := range ends {
			r.Queue.Push(&writeq.Link{
				ID: ids.Next(at), Call: ends[i], Other: ends[1-i], First: i == 0, Method: string(correlation.BySimilarity), Kind: correlation.Probable, Confidence: 80,
				State: string(state), Evidence: link.EvidenceJSON(), FoundAt: at, At: at, ByID: "ana", ByName: "ana",
			})
		}
	}
	r.Until("the links to be stored", func() bool { return r.Queue.Len() == 0 })
}

// EndLegs ends the legs that go on, and waits until all are stored.
func (r *Rig) EndLegs(at time.Time, legs []Leg) {
	r.t.Helper()
	for i := range legs {
		if l := &legs[i]; l.Last {
			end := at.Add(24*time.Second + time.Duration(i)*30*time.Millisecond)
			r.Play(l.message(end, false, "BYE sip:"+l.To+"@example.net SIP/2.0", "2 BYE"), l.message(end.Add(10*time.Millisecond), true, "SIP/2.0 200 OK", "2 BYE"))
		}
	}
	ids := map[string]bool{}
	for i := range legs {
		ids[legs[i].CallID] = true
	}
	r.Until("the legs to be stored", func() bool {
		r.Clock.Forward(5 * time.Second)
		rows, _ := r.Hub.Query(nil, access.Everything(), 1000)
		for _, x := range rows {
			if ids[x.CallID] {
				return false
			}
		}
		return r.Queue.Len() == 0
	})
}

func (l *Leg) message(at time.Time, back bool, first, cseq string, more ...string) Message {
	m := Message{Node: l.Node, At: at, Src: l.Src, Dst: l.Dst, First: first, CallID: l.CallID, CSeq: cseq, From: l.fromHeader, To: l.toHeader, More: more}
	if back {
		m.Src, m.Dst = m.Dst, m.Src
	}
	return m
}
