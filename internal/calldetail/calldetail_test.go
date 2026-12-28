// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package calldetail

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/golden"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/sip"
)

// dictHashes fixes the content of every dictionary ever released: stored
// blocks need it unchanged. Add a line for a new one; never edit one.
var dictHashes = map[uint32]string{
	1: "f6466bcd814fa09285f0843bca7afd7c6bc89e1d3a1ecd0f792fa973a4e2c319",
}

const invite = "INVITE sip:5550002@example.org SIP/2.0\r\nVia: SIP/2.0/UDP 192.0.2.10;branch=z9hG4bK1\r\nCall-ID: a@example.com\r\nCSeq: 1 INVITE\r\nX-Raw: \xff\x00\xfe\r\nContent-Length: 0\r\n\r\n"

func detail() *callv1.CallDetail {
	return &callv1.CallDetail{
		Schema: callv1.Schema_SCHEMA_V1, CallUuid: bytes.Repeat([]byte{7}, 16), Partial: true,
		Hops: []*callv1.Hop{{Seq: 1, Observations: []*callv1.Observation{{NodeId: "edge-a", CaptureNs: 1, Raw: []byte(invite)}}}},
	}
}

func late() *callv1.LateAddition {
	return &callv1.LateAddition{Schema: callv1.Schema_SCHEMA_V1, Uuid: bytes.Repeat([]byte{1}, 16), CallUuid: bytes.Repeat([]byte{7}, 16)}
}

func encoder(t testing.TB, n uint32) *Encoder {
	t.Helper()
	e, err := NewEncoderDict(n)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// Requirements: 003/FR-001, 003/FR-003
func TestRoundTrip(t *testing.T) {
	for _, n := range append(dictIDs(), 0) {
		e := encoder(t, n)
		b, err := e.Detail(detail())
		if err != nil || b.Schema != Schema || b.DictID != n {
			t.Fatalf("dictionary %d: %+v %v", n, b, err)
		}
		d, err := DecodeDetail(b)
		if err != nil || !proto.Equal(d, detail()) || string(d.Hops[0].Observations[0].Raw) != invite {
			t.Errorf("dictionary %d: %v %v", n, d, err)
		}
		if b, err = e.Late(late()); err != nil {
			t.Fatal(err)
		}
		if l, err := DecodeLate(b); err != nil || !proto.Equal(l, late()) {
			t.Errorf("dictionary %d: late addition %v %v", n, l, err)
		}
	}
	e, err := NewEncoder()
	if err != nil || e.dict == 0 {
		t.Errorf("the dictionary is always used: %v %v", e, err)
	}
	if _, err := NewEncoderDict(9999); err == nil {
		t.Error("unknown dictionary accepted")
	}
}

// analyzed is a call with everything that spec 006 adds.
func analyzed() *callv1.CallDetail {
	d := detail()
	d.Flows = []*callv1.Flow{{
		NodeId: "edge-a", AtAnswer: &agentv1.RtpStats{Packets: 50, LastAtNs: 9},
		Series: &callv1.StreamSeries{StartNs: 5, StepMs: 5000, Packets: []uint32{250, 0, 249}, Bytes: []uint32{43000, 0, 42828}, Lost: []int32{1, 0, -1}, JitterUs: []int32{3000, -1, 2500}, Gap: []uint32{2}},
	}}
	d.Coverage = []*callv1.Coverage{{NodeId: "edge-a", Address: []byte{192, 0, 2, 1}, Peer: []byte{198, 51, 100, 7}, Basis: callv1.CoverageBasis_COVERAGE_BASIS_RTP}}
	d.NodeDrops = []*callv1.NodeDrop{{NodeId: "edge-a", FromNs: 1, ToNs: 7, Reason: "batches_lost"}}
	d.Outcomes = []*callv1.RuleOutcome{{Rule: "media.none", Version: 1, Result: callv1.RuleResult_RULE_RESULT_NOT_EVALUATED, Reasons: []string{"short"}}}
	d.CoverageCut, d.FlowsCut = true, true
	return d
}

// The fields of spec 006 are kept; a block written before has none of them,
// and the reader of before does not mind them.
//
// Requirements: 006/FR-004, 006/FR-041
func TestAnalysisFields(t *testing.T) {
	e := encoder(t, current())
	b, err := e.Detail(analyzed())
	if err != nil || b.Schema != 1 {
		t.Fatalf("schema %d, %v", b.Schema, err)
	}
	if d, err := DecodeDetail(b); err != nil || !proto.Equal(d, analyzed()) {
		t.Errorf("%v %v", d, err)
	}

	b, _ = e.Detail(detail())
	d, err := DecodeDetail(b)
	if err != nil || d.Coverage != nil || d.NodeDrops != nil || d.Outcomes != nil || d.CoverageCut || d.FlowsCut {
		t.Errorf("a block of before: %v %v", d, err)
	}

	// Without the new fields the message is the one of before: their numbers
	// are not used by any older field.
	raw, _ := proto.Marshal(analyzed())
	old := map[protowire.Number]bool{}
	for len(raw) > 0 {
		n, _, size := protowire.ConsumeField(raw)
		if size < 0 {
			t.Fatal(protowire.ParseError(size))
		}
		old[n], raw = true, raw[size:]
	}
	for n := range old {
		if n > 15 {
			t.Errorf("field %d is not in the data model", n)
		}
	}
	reused := analyzed()
	reused.ProtoReflect().Range(func(f protoreflect.FieldDescriptor, _ protoreflect.Value) bool {
		if f.Number() > 10 {
			reused.ProtoReflect().Clear(f)
		}
		return true
	})
	reused.Flows[0].AtAnswer, reused.Flows[0].Series = nil, nil
	want := detail()
	want.Flows = []*callv1.Flow{{NodeId: "edge-a"}}
	if !proto.Equal(reused, want) {
		t.Errorf("what 005 wrote changed: %v", reused)
	}
}

// What the methods of spec 007 did is kept; a block of 006 has none of it and
// reads as before.
//
// Requirements: 007/FR-016
func TestCorrelationField(t *testing.T) {
	e := encoder(t, current())
	b, _ := e.Detail(analyzed())
	if d, err := DecodeDetail(b); err != nil || d.Correlation != nil || !proto.Equal(d, analyzed()) {
		t.Errorf("a block of 006: %v %v", d, err)
	}
	want := analyzed()
	want.Correlation = []*callv1.CorrelationOutcome{
		{Method: "header", Result: callv1.CorrelationResult_CORRELATION_RESULT_LINKED},
		{Method: "similarity", Result: callv1.CorrelationResult_CORRELATION_RESULT_NOT_EVALUATED, Reason: "disabled"},
	}
	b, err := e.Detail(want)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeDetail(b)
	if err != nil || !proto.Equal(got, want) {
		t.Errorf("%v %v", got, err)
	}
	// The reader of 006 keeps everything else: 16 is a new number.
	got.ProtoReflect().Clear(got.ProtoReflect().Descriptor().Fields().ByNumber(16))
	if !proto.Equal(got, analyzed()) {
		t.Errorf("what 006 wrote changed: %v", got)
	}
}

// Requirements: 003/FR-001, 003/FR-003
func TestUnreadable(t *testing.T) {
	e := encoder(t, current())
	block, _ := e.Detail(detail())
	newer := detail()
	newer.Schema = 2
	inner, _ := e.Detail(newer)
	inner.Schema = 0 // only the block itself tells

	flipped := bytes.Clone(block.Data)
	flipped[len(flipped)/2] ^= 0x40
	plain := encoder(t, 0)
	zeros := plain.enc.EncodeAll(make([]byte, MaxDecoded+1), nil)
	half := plain.enc.EncodeAll(make([]byte, MaxDecoded/2+1), nil)

	for name, c := range map[string]struct {
		b      Block
		schema int
		cause  error
	}{
		"newer schema":           {Block{Schema: 2, DictID: block.DictID, Data: block.Data}, 2, errSchema},
		"newer schema inside":    {inner, 2, errSchema},
		"unknown dictionary":     {Block{Schema: 1, DictID: 9999, Data: block.Data}, 1, errDict},
		"dictionary not named":   {Block{Schema: 1, Data: block.Data}, 1, nil},
		"damaged":                {Block{Schema: 1, DictID: block.DictID, Data: flipped}, 1, nil},
		"cut":                    {Block{Schema: 1, DictID: block.DictID, Data: block.Data[:len(block.Data)-3]}, 1, nil},
		"not zstd":               {Block{Schema: 1, Data: []byte("not zstd")}, 1, nil},
		"not a message":          {Block{Schema: 1, Data: plain.enc.EncodeAll([]byte{0xff, 0xff}, nil)}, 1, nil},
		"empty":                  {Block{Schema: 1}, 0, nil},
		"decodes over the limit": {Block{Schema: 1, Data: zeros}, 1, nil},
		"two frames over it":     {Block{Schema: 1, Data: append(bytes.Clone(half), half...)}, 1, nil},
		"block over the limit":   {Block{Schema: 1, Data: make([]byte, MaxBlock+1)}, 1, errSize},
	} {
		t.Run(name, func(t *testing.T) {
			d, err := DecodeDetail(c.b)
			var u *Unreadable
			if d != nil || !errors.As(err, &u) || !errcode.Is(err, errcode.StorageDetailUnreadable) {
				t.Fatalf("%v %v", d, err)
			}
			if u.Schema != c.schema || u.DictID != c.b.DictID || c.cause != nil && !errors.Is(err, c.cause) {
				t.Errorf("%+v", u)
			}
			if !strings.HasPrefix(err.Error(), "AZ-1220") || !strings.HasPrefix(u.Version(), "schema ") {
				t.Errorf("%q %q", err, u.Version())
			}
			if l, err := DecodeLate(c.b); l != nil || err == nil {
				t.Errorf("late addition: %v %v", l, err)
			}
		})
	}
}

// Requirements: 003/FR-003
func TestDictionariesNeverChange(t *testing.T) {
	if len(dicts()) == 0 || len(dicts()) != len(dictHashes) {
		t.Fatalf("%d dictionaries, %d hashes", len(dicts()), len(dictHashes))
	}
	for n, want := range dictHashes {
		sum := sha256.Sum256(dicts()[n])
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("dictionary %d has hash %s, want %s", n, got, want)
		}
		if len(dicts()[n]) > 64<<10 {
			t.Errorf("dictionary %d has %d bytes", n, len(dicts()[n]))
		}
		if id := inspect(t, dicts()[n]); id != ZstdID(n) {
			t.Errorf("dictionary %d has zstd ID %d", n, id)
		}
	}
}

func inspect(t *testing.T, b []byte) uint32 {
	t.Helper()
	d, err := zstd.InspectDictionary(b)
	if err != nil {
		t.Fatal(err)
	}
	return d.ID()
}

// Dictionaries are built from synthetic traffic: nothing that identifies
// a call of the golden corpus is in them.
//
// Requirements: 003/FR-003
func TestDictionaryHasNoGoldenText(t *testing.T) {
	cases, errs := golden.LoadCorpus("../../testdata/golden")
	if len(cases) == 0 {
		t.Fatal(errs)
	}
	checked := 0
	for _, c := range cases {
		seeds, err := golden.ExtractSeeds(c.CapturePath())
		if err != nil {
			t.Fatal(err)
		}
		for _, raw := range seeds["sip"] {
			var m sip.Message
			if _, err := sip.Parse(raw, &m, sip.Limits{}, false); err != nil {
				continue
			}
			for _, v := range [][]byte{m.CallID, m.FromTag, m.ToTag, m.ViaBranch, m.UserAgent} {
				if len(v) < 6 {
					continue
				}
				checked++
				for n, d := range dicts() {
					if bytes.Contains(d, v) {
						t.Errorf("dictionary %d holds %q of case %s", n, v, c.ID)
					}
				}
			}
		}
	}
	if checked < 100 {
		t.Errorf("only %d values checked", checked)
	}
}

func FuzzDecode(f *testing.F) {
	for _, n := range append(dictIDs(), 0) {
		e := encoder(f, n)
		b, _ := e.Detail(detail())
		f.Add(n, b.Data)
		b, _ = e.Late(late())
		f.Add(n, b.Data)
	}
	f.Add(uint32(2), []byte{})
	f.Fuzz(func(t *testing.T, dict uint32, data []byte) {
		b := Block{DictID: dict, Data: data}
		if d, err := DecodeDetail(b); (d == nil) != (err != nil) || err != nil && !errcode.Is(err, errcode.StorageDetailUnreadable) {
			t.Fatalf("%v %v", d, err)
		}
		if d, err := DecodeLate(b); (d == nil) != (err != nil) {
			t.Fatalf("%v %v", d, err)
		}
	})
}
