// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package anonymize

import (
	"bytes"
	"encoding/binary"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/hep"
	"github.com/peker-cloud/aztarn/internal/netpkt"
	"github.com/peker-cloud/aztarn/internal/pcapio"
)

// fixture writes the identifiers fixture and its list to a temp dir.
func fixture(t *testing.T) (capture, ids string) {
	t.Helper()
	dir := t.TempDir()
	capture, ids = filepath.Join(dir, "in.pcapng"), filepath.Join(dir, "ids.txt")
	if err := os.WriteFile(capture, buildIdentifiersFixture(t), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ids, []byte(fixtureIdentifiersText()), 0o644); err != nil {
		t.Fatal(err)
	}
	return capture, ids
}

func run(t *testing.T, in string, mod func(*Options)) (*Report, string, error) {
	t.Helper()
	o := Defaults()
	o.Input = in
	o.Output = filepath.Join(t.TempDir(), "out.pcapng")
	if mod != nil {
		mod(&o)
	}
	rep, err := Run(o)
	return rep, o.Output, err
}

type outPacket struct {
	time time.Time
	data []byte
	dec  *netpkt.Packet
}

func readPackets(t *testing.T, path string) ([]outPacket, *pcapio.Reader) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r, err := pcapio.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var out []outPacket
	for {
		p, err := r.Next()
		if err != nil {
			break
		}
		data := bytes.Clone(p.Data) // the reader reuses its buffer
		dec, err := netpkt.Decode(r.Interfaces()[p.Interface].LinkType, data)
		if err != nil {
			t.Fatalf("output packet %d does not decode: %v", len(out), err)
		}
		out = append(out, outPacket{time: p.Time, data: data, dec: dec})
	}
	return out, r
}

// payloads returns the complete transport payloads of a capture, with
// IPv4 fragments reassembled.
func payloads(t *testing.T, pkts []outPacket) []*netpkt.Packet {
	t.Helper()
	reasm := netpkt.NewReassembler(16)
	var out []*netpkt.Packet
	for _, p := range pkts {
		if p.dec.IP.Fragment {
			whole, err := reasm.Add(p.dec)
			if err != nil {
				t.Fatal(err)
			}
			if whole != nil {
				out = append(out, whole)
			}
			continue
		}
		out = append(out, p.dec)
	}
	return out
}

// Requirements: 012/FR-003
func TestZeroSurvivorsOnFixture(t *testing.T) {
	in, ids := fixture(t)
	rep, out, err := run(t, in, func(o *Options) { o.IdentifiersFile = ids })
	if err != nil {
		t.Fatalf("%v (report %+v)", err, rep)
	}
	if !rep.Verified {
		t.Fatal("not verified")
	}
	b, _ := os.ReadFile(out)
	// Independent of Verify: no listed identifier in any text form, no
	// listed address in binary form, and not %-escaped (SC-005).
	for _, id := range fixtureIdentifiers {
		if containsAnyForm(b, id) {
			t.Errorf("%q survives", id)
		}
	}
	for _, enc := range []string{"alice%40", "alice@", "Alice+Liddell", "Alice%20Liddell"} {
		if bytes.Contains(bytes.ToLower(b), bytes.ToLower([]byte(enc))) {
			t.Errorf("encoded form %q survives", enc)
		}
	}
	for _, k := range []string{"ipv4", "ipv6", "domain", "user", "number", "token"} {
		if rep.Identifiers[k] == 0 {
			t.Errorf("report counts no %s identifiers: %v", k, rep.Identifiers)
		}
	}
	if rep.TCPStreamsAdjusted == 0 || rep.FragmentsRebuilt != 1 || rep.RTPPackets != 10 {
		t.Errorf("report %+v", rep)
	}
}

// Requirements: 012/FR-003
func TestDiscoveryFieldsOfR09(t *testing.T) {
	msg := sipMsg("INVITE sip:bob@biloxi.example.org;user=phone SIP/2.0", []string{
		"Via: SIP/2.0/UDP pc33.atlanta.example.com:5060;branch=z9hG4bK776asdhds;received=192.0.2.10;rport=5060, SIP/2.0/TCP [2001:db8::7];branch=z9hG4bKxyz123",
		`From: "Alice Liddell" <sip:alice@atlanta.example.com>;tag=1928301774`,
		"To: Bob <sip:bob@biloxi.example.org>",
		"f: <sip:carol@chicago.example.com>;tag=88aa",
		"Contact: <sip:alice:s3cret@192.0.2.10:5060;transport=udp>",
		"P-Asserted-Identity: <tel:+1-555-0123;phone-context=example.net>",
		"P-Preferred-Identity: <sip:+15550124@atlanta.example.com>",
		"Remote-Party-ID: <sip:15550125@atlanta.example.com>;party=calling",
		"Diversion: <sip:15550199@pbx.example.net>;reason=unconditional",
		"History-Info: <sip:dave@biloxi.example.org?Reason=SIP%3Bcause%3D302>;index=1",
		"Referred-By: <sip:erin@atlanta.example.com>",
		"Refer-To: <sip:frank@biloxi.example.org?Replaces=abc>",
		"Route: <sip:proxy1.example.org;lr>",
		"Record-Route: <sip:198.51.100.40;lr>",
		"Call-ID: a84b4c76e66710@pc33.atlanta.example.com",
		`Authorization: Digest username="alice", realm="atlanta.example.com", nonce="84a4cc6f", uri="sip:atlanta.example.com", response="7587245234b3", cnonce="0a4f113b", opaque="5ccc069c"`,
		"User-Agent: Softphone 1.2",
		"Content-Type: application/sdp",
	}, "v=0\r\no=alice 1 1 IN IP4 192.0.2.11\r\ns=-\r\nc=IN IP4 192.0.2.12/127\r\nt=0 0\r\nm=audio 49170 RTP/AVP 0\r\na=rtcp:49171 IN IP4 192.0.2.13\r\n")
	var media []netip.AddrPort
	got := map[string]Kind{}
	for _, s := range sipSpans(msg, func(a netip.AddrPort) { media = append(media, a) }) {
		if s.agent {
			got["agent:"+string(msg[s.start:s.end])] = ""
			continue
		}
		got[string(msg[s.start:s.end])] = s.kind
	}
	want := map[string]Kind{
		"bob": KindUser, "biloxi.example.org": KindDomain, "pc33.atlanta.example.com": KindDomain,
		"776asdhds": KindToken, "192.0.2.10": KindIPv4, "2001:db8::7": KindIPv6, "xyz123": KindToken,
		"Alice Liddell": KindUser, "alice": KindUser, "atlanta.example.com": KindDomain, "1928301774": KindToken,
		"Bob": KindUser, "carol": KindUser, "chicago.example.com": KindDomain, "88aa": KindToken,
		"s3cret": KindToken, "+1-555-0123": KindNumber, "example.net": KindDomain, "+15550124": KindNumber,
		"15550125": KindNumber, "15550199": KindNumber, "pbx.example.net": KindDomain, "dave": KindUser,
		"erin": KindUser, "frank": KindUser, "proxy1.example.org": KindDomain, "198.51.100.40": KindIPv4,
		"a84b4c76e66710": KindToken, "84a4cc6f": KindToken, "7587245234b3": KindToken,
		"0a4f113b": KindToken, "5ccc069c": KindToken, "192.0.2.11": KindIPv4, "192.0.2.12": KindIPv4,
		"192.0.2.13": KindIPv4, "agent:Softphone 1.2": "",
	}
	for text, k := range want {
		if gk, ok := got[text]; !ok || gk != k {
			t.Errorf("%q: got kind %q (found %v), want %q", text, gk, ok, k)
		}
	}
	if !slices.Contains(media, netip.MustParseAddrPort("192.0.2.12:49170")) || !slices.Contains(media, netip.MustParseAddrPort("192.0.2.12:49171")) {
		t.Errorf("media endpoints %v", media)
	}

	sdes := map[string]Kind{}
	for _, it := range []sdesItem{{sdesCNAME, []byte("alice@pc33.atlanta.example.com")}, {sdesName, []byte("Alice Liddell")}, {sdesEmail, []byte("bob@biloxi.example.org")}, {sdesPhone, []byte("+15550100")}} {
		for _, s := range sdesSpans(it.typ, it.text) {
			sdes[string(it.text[s.start:s.end])] = s.kind
		}
	}
	for text, k := range map[string]Kind{"alice": KindUser, "pc33.atlanta.example.com": KindDomain, "Alice Liddell": KindUser, "bob": KindUser, "biloxi.example.org": KindDomain, "+15550100": KindNumber} {
		if sdes[text] != k {
			t.Errorf("SDES %q: %q", text, sdes[text])
		}
	}
}

var synthetic = map[Kind]*regexp.Regexp{
	KindIPv4:   regexp.MustCompile(`^(192\.0\.2|198\.51\.100|203\.0\.113)\.([1-9]|[1-9]\d|1\d\d|2[0-4]\d|25[0-4])$`),
	KindIPv6:   regexp.MustCompile(`^2001:db8::`),
	KindDomain: regexp.MustCompile(`^h\d+\.example\.(com|org|net)$`),
	KindUser:   regexp.MustCompile(`^user\d+$`),
	KindNumber: regexp.MustCompile(`^\+?555\d+$`),
	KindToken:  regexp.MustCompile(`^[0-9a-f]+$`),
}

// Requirements: 012/FR-003
func TestMappingOrderRangesAndOneToOne(t *testing.T) {
	in, _ := fixture(t)
	mp := filepath.Join(t.TempDir(), "mapping.yaml")
	if _, _, err := run(t, in, func(o *Options) { o.MappingOut = mp }); err != nil {
		t.Fatal(err)
	}
	m, err := LoadMapping(mp)
	if err != nil {
		t.Fatal(err)
	}
	if m.Entries[0].Original != "192.0.2.10" || m.Entries[0].Synthetic != "192.0.2.1" || m.Entries[1].Original != "198.51.100.30" {
		t.Errorf("first entries %+v %+v: allocation must follow first appearance", m.Entries[0], m.Entries[1])
	}
	seen := map[Kind]map[string]bool{}
	last := -2
	for _, e := range m.Entries {
		if e.FirstSeen < last {
			t.Errorf("%s allocated out of order", e.Kind)
		}
		last = e.FirstSeen
		if !synthetic[e.Kind].MatchString(e.Synthetic) {
			t.Errorf("%s synthetic %q outside its range", e.Kind, e.Synthetic)
		}
		if e.Kind == KindNumber && countDigits(e.Synthetic) != countDigits(e.Original) {
			t.Errorf("number %q → %q changes the digit count", e.Original, e.Synthetic)
		}
		if e.Kind == KindToken && len(e.Synthetic) != len(e.Original) {
			t.Errorf("token length %d → %d", len(e.Original), len(e.Synthetic))
		}
		if seen[e.Kind] == nil {
			seen[e.Kind] = map[string]bool{}
		}
		if seen[e.Kind][e.Synthetic] {
			t.Errorf("%s %q assigned twice", e.Kind, e.Synthetic)
		}
		seen[e.Kind][e.Synthetic] = true
	}
}

func countDigits(s string) int {
	n := 0
	for _, r := range s {
		if r >= '0' && r <= '9' {
			n++
		}
	}
	return n
}

// Requirements: 012/FR-003
func TestMappingInReuseGivesByteIdenticalOutput(t *testing.T) {
	in, _ := fixture(t)
	mp := filepath.Join(t.TempDir(), "mapping.yaml")
	_, out1, err := run(t, in, func(o *Options) { o.MappingOut = mp })
	if err != nil {
		t.Fatal(err)
	}
	_, out2, err := run(t, in, func(o *Options) { o.MappingIn = mp })
	if err != nil {
		t.Fatal(err)
	}
	_, out3, err := run(t, in, func(o *Options) { o.MappingIn = mp })
	if err != nil {
		t.Fatal(err)
	}
	b1, _ := os.ReadFile(out1)
	b2, _ := os.ReadFile(out2)
	b3, _ := os.ReadFile(out3)
	if !bytes.Equal(b2, b3) || !bytes.Equal(b1, b2) {
		t.Error("runs with the same mapping differ")
	}
	// A second capture of the same incident maps alice the same way.
	m, _ := LoadMapping(mp)
	aliceIP, _ := m.Lookup(KindIPv4, "192.0.2.10")
	aliceUser, _ := m.Lookup(KindUser, "alice")
	b := &capBuilder{t: t}
	b.udp(0, "192.0.2.10:5060", "198.51.100.99:5060", sipMsg("OPTIONS sip:alice@198.51.100.99 SIP/2.0", []string{"Call-ID: 5f5f5f5f5f5f"}, ""))
	second := filepath.Join(t.TempDir(), "second.pcapng")
	writeFrames(t, second, b)
	_, out, err := run(t, second, func(o *Options) { o.MappingIn = mp })
	if err != nil {
		t.Fatal(err)
	}
	pkts, _ := readPackets(t, out)
	if pkts[0].dec.IP.Src.String() != aliceIP || !bytes.Contains(pkts[0].dec.Payload, []byte("sip:"+aliceUser+"@")) {
		t.Errorf("second capture mapped differently: %s %q", pkts[0].dec.IP.Src, pkts[0].dec.Payload)
	}
	if pkts[0].dec.IP.Dst.String() == aliceIP {
		t.Error("a new address reused an existing synthetic value")
	}
}

func writeFrames(t *testing.T, path string, b *capBuilder) {
	t.Helper()
	var buf bytes.Buffer
	w, _ := pcapio.NewWriter(&buf, pcapio.WriterOptions{})
	ifc, _ := w.AddInterface(pcapio.Interface{LinkType: netpkt.LinkEthernet, SnapLen: 65535})
	for i := range b.frames {
		b.frames[i].Interface = ifc
		if err := w.WritePacket(&b.frames[i]); err != nil {
			t.Fatal(err)
		}
	}
	_ = w.Flush()
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Requirements: 012/FR-003
func TestAnonymizeChecksums(t *testing.T) {
	in, _ := fixture(t)
	_, out, err := run(t, in, nil)
	if err != nil {
		t.Fatal(err)
	}
	pkts, _ := readPackets(t, out)
	for i, p := range pkts {
		ipStart := len(p.dec.Link)
		if p.dec.IP.Version == 4 {
			hl := int(p.data[ipStart]&0x0f) * 4
			if netpkt.Checksum(p.data[ipStart:ipStart+hl]) != 0 {
				t.Errorf("packet %d: bad IPv4 header checksum", i)
			}
			if int(binary.BigEndian.Uint16(p.data[ipStart+2:])) != len(p.data)-ipStart {
				t.Errorf("packet %d: IPv4 total length", i)
			}
			if !p.dec.IP.Fragment {
				if !netpkt.VerifyTransport(p.dec.IP.Src, p.dec.IP.Dst, p.dec.IP.Proto, p.data[ipStart+hl:]) {
					t.Errorf("packet %d: bad transport checksum", i)
				}
			}
		} else if !netpkt.VerifyTransport(p.dec.IP.Src, p.dec.IP.Dst, p.dec.IP.Proto, p.data[ipStart+40:]) {
			t.Errorf("packet %d: bad IPv6 transport checksum", i)
		}
	}
	// Content-Length matches every body, including inside HEP and after
	// fragment reassembly.
	for _, p := range payloads(t, pkts) {
		pl := p.Payload
		if h, err := hep.Decode(pl); err == nil && bytes.HasPrefix(pl, []byte("HEP3")) {
			pl = h.Payload
		}
		msgs, _ := splitSIP(pl)
		for _, m := range msgs {
			checkContentLength(t, pl[m[0]:m[1]])
		}
	}
}

func checkContentLength(t *testing.T, msg []byte) {
	t.Helper()
	he := bytes.Index(msg, []byte("\r\n\r\n"))
	cl, ok := contentLength(msg[:he+2])
	if !ok || cl != len(msg)-he-4 {
		t.Errorf("Content-Length %d for a body of %d bytes", cl, len(msg)-he-4)
	}
}

// Requirements: 012/FR-003
func TestTCPSeqAndAckStayConsistent(t *testing.T) {
	in, _ := fixture(t)
	rep, out, err := run(t, in, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rep.TCPStreamsAdjusted == 0 {
		t.Fatal("no TCP stream changed length; the test would prove nothing")
	}
	pkts, _ := readPackets(t, out)
	next := map[string]uint32{} // direction → next expected seq
	for _, p := range pkts {
		tc := p.dec.TCP
		if tc == nil {
			continue
		}
		dir := netip.AddrPortFrom(p.dec.IP.Src, tc.SrcPort).String() + ">" + netip.AddrPortFrom(p.dec.IP.Dst, tc.DstPort).String()
		rev := netip.AddrPortFrom(p.dec.IP.Dst, tc.DstPort).String() + ">" + netip.AddrPortFrom(p.dec.IP.Src, tc.SrcPort).String()
		if n, ok := next[dir]; ok && tc.Seq != n {
			t.Errorf("%s: seq %d, want %d", dir, tc.Seq, n)
		}
		if n, ok := next[rev]; ok && tc.Flags&netpkt.TCPAck != 0 && tc.Ack != n {
			t.Errorf("%s: ack %d, want %d", dir, tc.Ack, n)
		}
		adv := uint32(len(p.dec.Payload))
		if tc.Flags&(netpkt.TCPSyn|netpkt.TCPFin) != 0 {
			adv++
		}
		next[dir] = tc.Seq + adv
	}
}

// Requirements: 012/FR-003
func TestFragmentsAreRebuilt(t *testing.T) {
	in, _ := fixture(t)
	_, out, err := run(t, in, nil)
	if err != nil {
		t.Fatal(err)
	}
	pkts, _ := readPackets(t, out)
	var sizes []int
	for _, p := range pkts {
		if p.dec.IP.Fragment {
			sizes = append(sizes, len(p.dec.Payload))
		}
	}
	if len(sizes) < 2 {
		t.Fatalf("fragments in output: %v", sizes)
	}
	for _, s := range sizes[:len(sizes)-1] {
		if s != 1480 {
			t.Errorf("fragment sizes %v: all but the last keep the original 1480", sizes)
		}
	}
	found := false
	for _, p := range payloads(t, pkts) {
		if bytes.Contains(p.Payload, []byte("X-Trace-39")) {
			found = true
			checkContentLength(t, p.Payload)
		}
	}
	if !found {
		t.Error("the fragmented INVITE does not reassemble")
	}
}

// Requirements: 012/FR-003
func TestRTPPayloadModes(t *testing.T) {
	in, _ := fixture(t)
	for _, mode := range []string{"zero", "drop", "keep"} {
		_, out, err := run(t, in, func(o *Options) { o.RTPPayload = mode })
		if err != nil {
			t.Fatal(mode, err)
		}
		pkts, _ := readPackets(t, out)
		n := 0
		for _, p := range pkts {
			if p.dec.UDP == nil || (p.dec.UDP.SrcPort != 49170 && p.dec.UDP.SrcPort != 3456) {
				continue
			}
			n++
			pl := p.dec.Payload
			switch mode {
			case "zero":
				if len(pl) != 172 || !bytes.Equal(pl[12:], make([]byte, 160)) {
					t.Errorf("zero: %d bytes, payload not zeroed", len(pl))
				}
			case "drop":
				if len(pl) != 12 {
					t.Errorf("drop: %d bytes", len(pl))
				}
			case "keep":
				if pl[12] != 0xd5 {
					t.Error("keep changed the payload")
				}
			}
		}
		if n != 10 {
			t.Errorf("%s: %d RTP packets", mode, n)
		}
	}
}

// Requirements: 012/FR-003
func TestTimeShiftKeepsRelativeTiming(t *testing.T) {
	in, _ := fixture(t)
	orig, _ := readPackets(t, in)
	_, out, err := run(t, in, nil)
	if err != nil {
		t.Fatal(err)
	}
	pkts, _ := readPackets(t, out)
	if !pkts[0].time.Equal(Epoch) {
		t.Errorf("first packet at %s", pkts[0].time)
	}
	shift := Epoch.Sub(orig[0].time)
	for i := range pkts {
		if !pkts[i].time.Equal(orig[i].time.Add(shift)) {
			t.Errorf("packet %d moved relative to the others", i)
		}
		if h, err := hep.Decode(pkts[i].dec.Payload); err == nil && pkts[i].dec.UDP != nil && pkts[i].dec.UDP.DstPort == 9060 {
			if !h.Time.Equal(Epoch.Add(500 * time.Millisecond)) {
				t.Errorf("HEP time %s not shifted with the capture", h.Time)
			}
		}
	}
	_, out, err = run(t, in, func(o *Options) { o.TimeShift = "none" })
	if err != nil {
		t.Fatal(err)
	}
	pkts, _ = readPackets(t, out)
	if !pkts[0].time.Equal(orig[0].time) {
		t.Error("time-shift none moved the capture")
	}
}

// Requirements: 012/FR-003
func TestScrubAgents(t *testing.T) {
	in, _ := fixture(t)
	for _, scrub := range []bool{false, true} {
		_, out, err := run(t, in, func(o *Options) { o.ScrubAgents = scrub })
		if err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(out)
		kept := bytes.Contains(b, []byte("User-Agent: Softphone 1.2")) && bytes.Contains(b, []byte("Server: PBX 9.0"))
		scrubbed := bytes.Contains(b, []byte("User-Agent: aztarn-anon/1")) && bytes.Contains(b, []byte("Server: aztarn-anon/2"))
		if scrub != scrubbed || scrub == kept {
			t.Errorf("scrub=%v: kept=%v scrubbed=%v", scrub, kept, scrubbed)
		}
		comment := "scrub_agents=" + strconv.FormatBool(scrub)
		if !bytes.Contains(b, []byte("anonymized by aztarn dev; options=rtp_payload=zero,time_shift=epoch,"+comment)) {
			t.Error("section comment missing")
		}
	}
}

// Requirements: 012/FR-003
func TestLiteralPassRespectsBoundaries(t *testing.T) {
	lp := &literal{}
	lp.add("192.0.2.1", "198.51.100.7", 0)
	lp.add("776asdhds", "0123456789"[:9], 1)
	lp.add("atlanta.example.com", "h1.example.com", 2)
	lp.add("pc33.atlanta.example.com", "h2.example.com", 3)
	lp.sort()
	in := []byte("a=192.0.2.1 b=192.0.2.10 branch=z9hG4bK776asdhds x776asdhds pc33.atlanta.example.com ATLANTA.example.COM u%40atlanta.example.com")
	got := string(lp.replace(nil, in, 0, len(in)))
	want := "a=198.51.100.7 b=192.0.2.10 branch=z9hG4bK012345678 x776asdhds h2.example.com h1.example.com u%40h1.example.com"
	if got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
	if !strings.Contains(strings.Join(textForms(KindIPv4, "192.0.2.10", true), " "), "3221225994") {
		t.Error("decimal IPv4 form not searched by verification")
	}
}
