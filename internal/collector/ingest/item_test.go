// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ingest

import (
	"errors"
	"strings"
	"testing"

	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"google.golang.org/protobuf/proto"
)

// invite builds a SIP INVITE with the given Call-ID and an SDP body.
func invite(callID string) []byte {
	body := "v=0\r\no=- 1 1 IN IP4 192.0.2.10\r\ns=-\r\nc=IN IP4 192.0.2.10\r\nt=0 0\r\nm=audio 10000 RTP/AVP 0\r\n"
	return []byte("INVITE sip:bob@example.com SIP/2.0\r\n" +
		"Via: SIP/2.0/UDP 192.0.2.10:5060;branch=z9hG4bK-1\r\n" +
		"From: <sip:alice@example.com>;tag=f1\r\n" +
		"To: <sip:bob@example.com>\r\n" +
		"Call-ID: " + callID + "\r\n" +
		"CSeq: 1 INVITE\r\n" +
		"Session-Expires: 1800\r\n" +
		"Content-Type: application/sdp\r\n" +
		"Content-Length: " + itoa(len(body)) + "\r\n\r\n" + body)
}

func itoa(n int) string {
	s := ""
	for {
		s = string(rune('0'+n%10)) + s
		n /= 10
		if n == 0 {
			return s
		}
	}
}

func ep(ip []byte, port uint32) *agentv1.Endpoint { return &agentv1.Endpoint{Ip: ip, Port: port} }

// Requirements: 002/FR-028
func TestTruncatedFieldsReExtracted(t *testing.T) {
	long := "c-" + strings.Repeat("x", 500) + "@example.com"
	msg := &agentv1.SipMessage{
		Raw: invite(long), TsNs: 1_000, Src: ep([]byte{192, 0, 2, 10}, 5060), Dst: ep([]byte{192, 0, 2, 20}, 5060),
		Transport: agentv1.Transport_TRANSPORT_UDP,
		CallId:    []byte(long[:256]), FromUri: []byte("sip:al"), Method: proto.String("INVITE"),
		TruncatedFields: []string{"call_id", "from_uri"},
	}
	it, err := FromAgentSIP("pbx-1", msg)
	if err != nil {
		t.Fatal(err)
	}
	if string(it.CallID) != long || string(it.SIP.FromURI) != "sip:alice@example.com" {
		t.Errorf("not re-extracted: call-id %d bytes, from %q", len(it.CallID), it.SIP.FromURI)
	}
	if it.SIP.Method != "INVITE" || it.SIP.CSeq != 1 || it.SIP.SessionExpires != 1800 || len(it.SIP.Body) == 0 || !it.SIP.Parsed {
		t.Errorf("fields: %+v", it.SIP)
	}
	if it.SIP.Src.String() != "192.0.2.10:5060" || it.Kind != KindSIP || it.Source != SourceAgent || it.Node != "pbx-1" {
		t.Errorf("item: %+v", it)
	}
}

// Requirements: 002/FR-028, 002/FR-027
func TestItemRefusals(t *testing.T) {
	tooLong := strings.Repeat("y", MaxCallIDBytes+1)
	_, err := FromAgentSIP("n", &agentv1.SipMessage{Raw: invite(tooLong), TsNs: 1})
	if r, ok := errors.AsType[*Refused](err); !ok || r.Reason != ReasonCallIDTooLong {
		t.Errorf("long Call-ID: %v", err)
	}
	exact := strings.Repeat("y", MaxCallIDBytes)
	if it, err := FromAgentSIP("n", &agentv1.SipMessage{Raw: invite(exact), TsNs: 1}); err != nil || len(it.CallID) != MaxCallIDBytes {
		t.Errorf("1,024-byte Call-ID: %v", err)
	}
	_, err = FromAgentSIP("n", &agentv1.SipMessage{Raw: invite("c1"), TsNs: 0})
	if r, ok := errors.AsType[*Refused](err); !ok || r.Reason != ReasonMissingTimestamp {
		t.Errorf("no timestamp: %v", err)
	}
	_, err = FromRTCP(SourceHEP, "s/1", RTCPBinary, &agentv1.RtcpReport{})
	if r, ok := errors.AsType[*Refused](err); !ok || r.Reason != ReasonMissingTimestamp {
		t.Errorf("RTCP without timestamp: %v", err)
	}
	_, err = FromFlowSnapshot("n", &agentv1.FlowSnapshot{CallId: []byte(tooLong)})
	if r, ok := errors.AsType[*Refused](err); !ok || r.Reason != ReasonCallIDTooLong {
		t.Errorf("flow with long Call-ID: %v", err)
	}
	if _, err := FromDialogClose("n", &agentv1.DialogClose{CallId: []byte("c")}); err == nil {
		t.Error("dialog close without time accepted")
	}
}

// Requirements: 002/FR-028
func TestUnparseableRawFallsBackToAgentFields(t *testing.T) {
	msg := &agentv1.SipMessage{Raw: []byte("garbage"), TsNs: 5, CallId: []byte("c9"), Method: proto.String("BYE"), CseqNum: proto.Uint32(3), CseqMethod: proto.String("BYE")}
	it, err := FromAgentSIP("n", msg)
	if err != nil || string(it.CallID) != "c9" || it.SIP.Method != "BYE" || it.SIP.Parsed || !it.SIP.IsRequest {
		t.Fatalf("fallback: %v %+v", err, it.SIP)
	}
	msg.TruncatedFields = []string{"from_uri"}
	if _, err := FromAgentSIP("n", msg); err == nil {
		t.Error("truncated fields without a parseable raw message accepted")
	}
}

// Requirements: 002/FR-006
func TestFlowKeyAndKinds(t *testing.T) {
	r := &agentv1.RtcpReport{TsNs: 9, Src: ep([]byte{192, 0, 2, 10}, 10001), Dst: ep([]byte{192, 0, 2, 20}, 20001)}
	it, err := FromRTCP(SourceAgent, "n", RTCPBinary, r)
	if err != nil || it.Flow.Src.Port() != 10001 || it.Flow.Reverse().Src.Port() != 20001 {
		t.Fatalf("rtcp: %v %+v", err, it.Flow)
	}
	for k, want := range map[Kind]string{KindSIP: "sip", KindFlow: "flow", KindRTCP: "rtcp", KindDialogClose: "dialog_close", KindFingerprint: "fingerprint", KindNonInvite: "non_invite", 99: "unknown"} {
		if k.String() != want {
			t.Errorf("%d: %s", k, k)
		}
	}
	if Endpoint(&agentv1.Endpoint{Ip: []byte{1, 2, 3}}).IsValid() {
		t.Error("3-byte address accepted")
	}
}
