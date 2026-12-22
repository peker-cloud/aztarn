// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hepsrv

import (
	"net/netip"
	"reflect"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/hep"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// HEP SIP becomes the same item as agent SIP for the same message; only
// the source and node differ.
//
// Requirements: 002/FR-002, 002/FR-003, 002/FR-027
func TestNormalizeSIP(t *testing.T) {
	src := mustSources(t).Lookup(keyedAddr)
	p := sipPacket()
	got, reason := Normalize(p, src)
	if reason != "" {
		t.Fatal(reason)
	}
	want, err := ingest.FromAgentSIP("edge-a", &agentv1.SipMessage{
		TsNs: captured.UnixNano(), Raw: []byte(invite), Transport: agentv1.Transport_TRANSPORT_UDP,
		Src: endpoint(netip.AddrPortFrom(keyedAddr, 5060)), Dst: endpoint(netip.MustParseAddrPort("198.51.100.20:5060")),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Source != ingest.SourceHEP || got.Node != "edge-proxy/2001" || got.Kind != ingest.KindSIP {
		t.Errorf("identity %v %q %v", got.Source, got.Node, got.Kind)
	}
	if got.CaptureNS != want.CaptureNS || string(got.CallID) != string(want.CallID) || !reflect.DeepEqual(got.SIP, want.SIP) {
		t.Errorf("HEP item differs from the agent item:\n%+v\n%+v", got.SIP, want.SIP)
	}
	// The SDP body travels with the item: the shard learns the flows.
	if !strings.Contains(string(got.SIP.Body), "m=audio 40000") || !strings.Contains(string(got.SIP.ContentType), "application/sdp") {
		t.Errorf("SDP body %q", got.SIP.Body)
	}

	// TCP transport, and payloads that are not usable SIP.
	p.Proto = 6
	if it, _ := Normalize(p, src); it.SIP.Transport != agentv1.Transport_TRANSPORT_TCP {
		t.Errorf("transport %v", it.SIP.Transport)
	}
	for name, payload := range map[string]string{
		"not SIP":      "hello",
		"no Call-ID":   strings.Replace(invite, "Call-ID: hep-call-1@example.com\r\n", "", 1),
		"long Call-ID": strings.Replace(invite, "hep-call-1@example.com", strings.Repeat("c", ingest.MaxCallIDBytes+1), 1),
	} {
		q := sipPacket()
		q.Payload = []byte(payload)
		_, reason := Normalize(q, src)
		want := ReasonMalformed
		if name == "long Call-ID" {
			want = ReasonCallIDTooLong
		}
		if reason != want {
			t.Errorf("%s: %q, want %q", name, reason, want)
		}
	}
}

// RTCP reaches its call by the correlation ID when it holds a Call-ID,
// otherwise by flow key: the shard of the SDP endpoint, one port below.
//
// Requirements: 002/FR-002
func TestRTCPRouting(t *testing.T) {
	src := mustSources(t).Lookup(keyedAddr)
	r := ingest.NewRouter(ingest.LocalOwner{N: 8}, 8, 4, 16)
	sip, _ := Normalize(sipPacket(), src)
	callShard, err := r.Shard(&sip)
	if err != nil {
		t.Fatal(err)
	}
	rtcp := func(corr string) ingest.Item {
		p := sipPacket()
		p.Type, p.CorrelationID, p.SrcPort, p.DstPort = hep.TypeRTCP, corr, 40001, 50001
		p.Payload = []byte(`{"ssrc":1}`)
		it, reason := Normalize(p, src)
		if reason != "" {
			t.Fatal(reason)
		}
		return it
	}
	byID := rtcp("hep-call-1@example.com")
	if s, err := r.Shard(&byID); err != nil || s != callShard {
		t.Errorf("by correlation ID: shard %d %v, want %d", s, err, callShard)
	}
	byFlow := rtcp("")
	if _, err := r.Shard(&byFlow); err != ingest.ErrUnmatched {
		t.Errorf("before the SDP: %v", err)
	}
	r.Flows().Add(netip.MustParseAddrPort("192.0.2.10:40000"), callShard)
	if s, err := r.Shard(&byFlow); err != nil || s != callShard {
		t.Errorf("by flow key: shard %d %v, want %d", s, err, callShard)
	}
}
