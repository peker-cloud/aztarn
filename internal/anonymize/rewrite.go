// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package anonymize

import (
	"bytes"
	"encoding/binary"
	"net/netip"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/hep"
	"github.com/peker-cloud/aztarn/internal/netpkt"
)

// literal replaces originals anywhere in a payload (R-09, second step of the
// rewrite): case-insensitive, longest match first, and only at token
// boundaries so that 192.0.2.1 does not match inside 192.0.2.10.
type literal struct {
	buckets [256][]pattern
}

type pattern struct {
	text []byte // lower case
	repl []byte
	id   int // entry index, for verification
}

func lower(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

func (lp *literal) add(text, repl string, id int) {
	if text == "" {
		return
	}
	t := []byte(strings.ToLower(text))
	b := &lp.buckets[t[0]]
	for _, p := range *b {
		if bytes.Equal(p.text, t) {
			return
		}
	}
	*b = append(*b, pattern{text: t, repl: []byte(repl), id: id})
}

func (lp *literal) sort() {
	for i := range lp.buckets {
		sort.SliceStable(lp.buckets[i], func(a, b int) bool { return len(lp.buckets[i][a].text) > len(lp.buckets[i][b].text) })
	}
}

// boundaryBefore and boundaryAfter: the neighbors of a match are not
// letters or digits, except that a Via branch value follows its magic
// cookie z9hG4bK, and that a %-escape (alice%40host) also separates.
func boundaryBefore(b []byte, i int) bool {
	return i == 0 || !isAlnum(b[i-1]) ||
		i >= 7 && strings.EqualFold(string(b[i-7:i]), "z9hG4bK") ||
		i >= 3 && b[i-3] == '%' && isHex(b[i-2]) && isHex(b[i-1])
}

func isHex(c byte) bool { return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }

func boundaryAfter(b []byte, e int) bool { return e >= len(b) || !isAlnum(b[e]) }

// match returns the longest pattern at b[i:] that ends before limit.
func (lp *literal) match(b []byte, i, limit int) *pattern {
	if !boundaryBefore(b, i) {
		return nil
	}
	for k := range lp.buckets[lower(b[i])] {
		p := &lp.buckets[lower(b[i])][k]
		e := i + len(p.text)
		if e > limit || !boundaryAfter(b, e) {
			continue
		}
		ok := true
		for j := 0; j < len(p.text); j++ {
			if lower(b[i+j]) != p.text[j] {
				ok = false
				break
			}
		}
		if ok {
			return p
		}
	}
	return nil
}

// replace appends b[from:to] to out with every pattern replaced; boundaries
// are checked against the whole of b.
func (lp *literal) replace(out, b []byte, from, to int) []byte {
	start := from
	for i := from; i < to; {
		if p := lp.match(b, i, to); p != nil {
			out = append(out, b[start:i]...)
			out = append(out, p.repl...)
			i += len(p.text)
			start = i
			continue
		}
		i++
	}
	return append(out, b[start:to]...)
}

// stopwords are SIP and SDP words that a short original must not replace
// everywhere.
var stopwords = map[string]bool{
	"sip": true, "sips": true, "tel": true, "udp": true, "tcp": true, "tls": true, "sctp": true,
	"invite": true, "ack": true, "bye": true, "cancel": true, "register": true, "options": true,
	"prack": true, "subscribe": true, "notify": true, "publish": true, "info": true, "refer": true,
	"message": true, "update": true, "audio": true, "video": true, "rtpmap": true, "fmtp": true,
	"sendrecv": true, "sendonly": true, "recvonly": true, "inactive": true, "user": true,
	"phone": true, "transport": true, "digest": true, "realm": true, "nonce": true,
}

// literalEligible says whether an original is replaced (and verified)
// anywhere in the bytes, or only at the positions the tokenizer knows. Short
// values and short digit strings would hit status codes, CSeq numbers and
// SIP keywords.
func literalEligible(k Kind, text string, forced bool) bool {
	if forced {
		return true
	}
	if k == KindIPv4 || k == KindIPv6 {
		return true
	}
	if len(text) < 4 || stopwords[strings.ToLower(text)] {
		return false
	}
	digits, other := 0, 0
	for i := 0; i < len(text); i++ {
		switch c := text[i]; {
		case c >= '0' && c <= '9':
			digits++
		case c == '+' || c == '-' || c == '.' || c == '(' || c == ')' || c == ' ':
		default:
			other++
		}
	}
	return other > 0 || digits >= 6
}

// textForms returns the text forms of an original that the literal pass
// replaces and verification looks for (R-09: plain, %-escaped, and for
// addresses the expanded IPv6 form). verifyOnly adds forms that are only
// searched for: the decimal integer form of an IPv4 address.
func textForms(k Kind, text string, verifyOnly bool) []string {
	forms := []string{text}
	if esc := url.PathEscape(text); esc != text {
		forms = append(forms, esc)
	}
	if esc := url.QueryEscape(text); esc != text {
		forms = append(forms, esc)
	}
	if a, err := netip.ParseAddr(text); err == nil {
		forms = append(forms, a.String())
		if a.Is6() {
			forms = append(forms, a.StringExpanded())
		}
		if a.Is4() && verifyOnly {
			v := a.As4()
			forms = append(forms, strconv.FormatUint(uint64(binary.BigEndian.Uint32(v[:])), 10))
		}
	}
	slices.Sort(forms)
	return slices.Compact(forms)
}

// rewriter holds the state of the rewrite pass.
type rewriter struct {
	m      *Mapping
	opts   Options
	lit    *literal
	agents map[string]string
	media  map[netip.AddrPort]bool
	tcp    map[dirKey]*tcpDir
	shift  time.Duration
	rep    *Report
}

func newRewriter(m *Mapping, opts Options, media map[netip.AddrPort]bool, shift time.Duration, rep *Report) *rewriter {
	rw := &rewriter{m: m, opts: opts, lit: &literal{}, agents: map[string]string{}, media: media, tcp: map[dirKey]*tcpDir{}, shift: shift, rep: rep}
	for i, e := range m.Entries {
		if !literalEligible(e.Kind, e.Original, m.forced[key(e.Kind, e.Original)]) {
			continue
		}
		for _, f := range textForms(e.Kind, e.Original, false) {
			repl := e.Synthetic
			if f != e.Original && !strings.EqualFold(f, e.Original) && (strings.Contains(f, "%") || strings.Contains(f, "+")) {
				repl = url.QueryEscape(e.Synthetic)
			}
			rw.lit.add(f, repl, i)
		}
	}
	rw.lit.sort()
	return rw
}

// apply replaces the spans of b and runs the literal pass between them.
func (rw *rewriter) apply(b []byte, spans []span) []byte {
	sort.SliceStable(spans, func(i, j int) bool { return spans[i].start < spans[j].start })
	out := make([]byte, 0, len(b)+16)
	pos := 0
	for _, s := range spans {
		if s.start < pos || s.end > len(b) {
			continue
		}
		out = rw.lit.replace(out, b, pos, s.start)
		out = append(out, rw.spanValue(b, s)...)
		pos = s.end
	}
	return rw.lit.replace(out, b, pos, len(b))
}

func (rw *rewriter) spanValue(b []byte, s span) []byte {
	text := string(b[s.start:s.end])
	if s.agent {
		if !rw.opts.ScrubAgents {
			return rw.lit.replace(nil, b, s.start, s.end)
		}
		v, ok := rw.agents[text]
		if !ok {
			v = "aztarn-anon/" + strconv.Itoa(len(rw.agents)+1)
			rw.agents[text] = v
		}
		return []byte(v)
	}
	if syn, ok := rw.m.Lookup(s.kind, text); ok {
		return []byte(syn)
	}
	return b[s.start:s.end]
}

// whole maps a complete value (HEP node name, password): the mapping when
// it is an original, the literal pass otherwise.
func (rw *rewriter) whole(k Kind, v string) string {
	if v == "" {
		return v
	}
	if syn, ok := rw.m.Lookup(k, v); ok {
		return syn
	}
	return string(rw.lit.replace(nil, []byte(v), 0, len(v)))
}

func (rw *rewriter) ip(a netip.Addr) netip.Addr {
	if excludedIP(a) {
		return a
	}
	k := KindIPv4
	if a.Is6() && !a.Is4In6() {
		k = KindIPv6
	}
	if syn, ok := rw.m.Lookup(k, a.Unmap().String()); ok {
		if s, err := netip.ParseAddr(syn); err == nil {
			return s
		}
	}
	return a
}

// sip rewrites a payload of SIP messages, fixing each Content-Length.
func (rw *rewriter) sip(b []byte) []byte {
	msgs, rest := splitSIP(b)
	var out []byte
	for _, m := range msgs {
		out = append(out, rw.sipMessage(b[m[0]:m[1]])...)
	}
	return rw.lit.replace(out, b, rest[0], rest[1])
}

func (rw *rewriter) sipMessage(msg []byte) []byte {
	out := rw.apply(msg, sipSpans(msg, nil))
	he := bytes.Index(msg, []byte("\r\n\r\n"))
	if he < 0 {
		return out
	}
	cl, ok := contentLength(msg[:he+2])
	if !ok || cl != len(msg)-he-4 {
		return out // body split across segments: leave it alone
	}
	nh := bytes.Index(out, []byte("\r\n\r\n"))
	if nh < 0 {
		return out
	}
	return setContentLength(out, nh, len(out)-nh-4)
}

func setContentLength(msg []byte, hdrEnd, n int) []byte {
	vs, ve := -1, -1
	headerLines(msg[:hdrEnd+2], func(name string, s, e int) {
		if name == "content-length" && vs < 0 {
			vs, ve = s, e
		}
	})
	if vs < 0 {
		return msg
	}
	for ve > vs && (msg[ve-1] == ' ' || msg[ve-1] == '\t') {
		ve--
	}
	out := make([]byte, 0, len(msg)+4)
	out = append(out, msg[:vs]...)
	out = strconv.AppendInt(out, int64(n), 10)
	return append(out, msg[ve:]...)
}

// isRTCP checks the RTCP common header: version 2 and a packet type in
// 200–207.
func isRTCP(b []byte) bool { return len(b) >= 8 && b[0]>>6 == 2 && b[1] >= 200 && b[1] <= 207 }

func isRTP(b []byte) bool {
	return len(b) >= 12 && b[0]>>6 == 2 && !(b[1]&0x7f >= 72 && b[1]&0x7f <= 76)
}

// sdesChunk is one SDES chunk: an SSRC and its items.
type sdesChunk struct {
	ssrc  [4]byte
	items []sdesItem
}

type sdesItem struct {
	typ  byte
	text []byte
}

func parseSDES(pkt []byte) ([]sdesChunk, bool) {
	count := int(pkt[0] & 0x1f)
	pos := 4
	var out []sdesChunk
	for range count {
		if pos+4 > len(pkt) {
			return nil, false
		}
		var c sdesChunk
		copy(c.ssrc[:], pkt[pos:pos+4])
		pos += 4
		for {
			if pos >= len(pkt) {
				return nil, false
			}
			typ := pkt[pos]
			if typ == sdesEnd {
				pos = (pos + 4) &^ 3
				break
			}
			if pos+2 > len(pkt) || pos+2+int(pkt[pos+1]) > len(pkt) {
				return nil, false
			}
			l := int(pkt[pos+1])
			c.items = append(c.items, sdesItem{typ: typ, text: pkt[pos+2 : pos+2+l]})
			pos += 2 + l
		}
		out = append(out, c)
	}
	return out, true
}

func buildSDES(chunks []sdesChunk) []byte {
	out := []byte{0x80 | byte(len(chunks)), 202, 0, 0}
	for _, c := range chunks {
		out = append(out, c.ssrc[:]...)
		for _, it := range c.items {
			t := it.text
			if len(t) > 255 {
				t = t[:255]
			}
			out = append(out, it.typ, byte(len(t)))
			out = append(out, t...)
		}
		out = append(out, 0)
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
	}
	binary.BigEndian.PutUint16(out[2:], uint16(len(out)/4-1))
	return out
}

// rtcpPackets calls fn for each packet of a compound RTCP payload and
// returns the trailing bytes that are not a whole packet.
func rtcpPackets(b []byte, fn func(pkt []byte)) []byte {
	pos := 0
	for pos+4 <= len(b) {
		plen := (int(binary.BigEndian.Uint16(b[pos+2:])) + 1) * 4
		if pos+plen > len(b) {
			break
		}
		fn(b[pos : pos+plen])
		pos += plen
	}
	return b[pos:]
}

// rtcp rewrites the SDES items of a compound RTCP payload, fixing item,
// chunk and packet lengths.
func (rw *rewriter) rtcp(b []byte) []byte {
	var out []byte
	rest := rtcpPackets(b, func(pkt []byte) {
		if pkt[1] != 202 || pkt[0]&0x20 != 0 {
			out = append(out, pkt...)
			return
		}
		chunks, ok := parseSDES(pkt)
		if !ok {
			out = append(out, pkt...)
			return
		}
		for ci := range chunks {
			for ii := range chunks[ci].items {
				it := &chunks[ci].items[ii]
				it.text = rw.apply(it.text, sdesSpans(it.typ, it.text))
			}
		}
		out = append(out, buildSDES(chunks)...)
	})
	return append(out, rest...)
}

// rtp applies --rtp-payload to an RTP packet.
func (rw *rewriter) rtp(b []byte) []byte {
	cc := int(b[0] & 0x0f)
	hl := 12 + 4*cc
	if b[0]&0x10 != 0 {
		if hl+4 > len(b) {
			return b
		}
		hl += 4 + 4*int(binary.BigEndian.Uint16(b[hl+2:]))
	}
	if hl > len(b) {
		return b
	}
	rw.rep.RTPPackets++
	switch rw.opts.RTPPayload {
	case "keep":
		return b
	case "drop":
		out := slices.Clone(b[:hl])
		out[0] &^= 0x20 // no padding left
		return out
	default: // zero
		out := slices.Clone(b)
		end := len(out)
		if out[0]&0x20 != 0 && int(out[end-1]) <= end-hl {
			end -= int(out[end-1])
		}
		clear(out[hl:end])
		return out
	}
}

// hep rewrites one HEP packet: addresses, payload, password, node name,
// correlation ID and time.
func (rw *rewriter) hep(b []byte) ([]byte, bool) {
	h, err := hep.Decode(b)
	if err != nil {
		return nil, false
	}
	h.Src, h.Dst = rw.ip(h.Src), rw.ip(h.Dst)
	switch {
	case isSIPStart(h.Payload):
		h.Payload = rw.sip(h.Payload)
	case h.Type == hep.TypeRTCP || isRTCP(h.Payload):
		h.Payload = rw.rtcp(h.Payload)
	case h.Type == hep.TypeRTP && isRTP(h.Payload):
		h.Payload = rw.rtp(h.Payload)
	default:
		h.Payload = rw.lit.replace(nil, h.Payload, 0, len(h.Payload))
	}
	h.AuthKey = rw.whole(KindToken, h.AuthKey)
	h.NodeName = rw.whole(KindToken, h.NodeName)
	h.CorrelationID = string(rw.apply([]byte(h.CorrelationID), callIDSpans([]byte(h.CorrelationID))))
	for i := range h.Extra {
		h.Extra[i].Data = rw.lit.replace(nil, h.Extra[i].Data, 0, len(h.Extra[i].Data))
	}
	if !h.Time.IsZero() {
		h.Time = h.Time.Add(rw.shift)
	}
	var out []byte
	if h.Version == 2 {
		out, err = hep.EncodeV2(h)
	} else {
		out, err = hep.Encode(h)
	}
	return out, err == nil
}

func callIDSpans(b []byte) []span {
	l := &spanList{}
	callID(l, b, 0, len(b))
	return l.spans
}

// hepStream rewrites back-to-back HEP3 packets (HEP over TCP); the rest of
// the segment goes through the literal pass.
func (rw *rewriter) hepStream(b []byte) []byte {
	var out []byte
	pos := 0
	for pos+6 <= len(b) && bytes.HasPrefix(b[pos:], []byte("HEP3")) {
		l := int(binary.BigEndian.Uint16(b[pos+4:]))
		if l < 6 || pos+l > len(b) {
			break
		}
		enc, ok := rw.hep(b[pos : pos+l])
		if !ok {
			enc = rw.lit.replace(nil, b, pos, pos+l)
		}
		out = append(out, enc...)
		pos += l
	}
	return rw.lit.replace(out, b, pos, len(b))
}

// isHEP recognizes a HEP3 packet, or a HEP2 packet that carries SIP.
func isHEP(b []byte) bool {
	if bytes.HasPrefix(b, []byte("HEP3")) {
		return true
	}
	if len(b) > 16 && b[0] == 2 {
		h, err := hep.Decode(b)
		return err == nil && h.Version == 2 && isSIPStart(h.Payload)
	}
	return false
}

// tcpDir tracks the length changes of one direction of a TCP connection.
type tcpDir struct {
	base  uint32
	ends  []segDelta
	seen  map[uint32]bool
	moved bool
}

type segDelta struct {
	end   uint32 // relative to base: end of the original segment
	delta int
}

type dirKey struct{ src, dst netip.AddrPort }

func (rw *rewriter) dir(k dirKey, seq uint32) *tcpDir {
	d, ok := rw.tcp[k]
	if !ok {
		d = &tcpDir{base: seq, seen: map[uint32]bool{}}
		rw.tcp[k] = d
	}
	return d
}

// deltaBefore sums the length changes of the segments that end at or
// before seq.
func (d *tcpDir) deltaBefore(seq uint32) int {
	rel := seq - d.base
	total := 0
	for _, s := range d.ends {
		if int32(rel-s.end) >= 0 {
			total += s.delta
		}
	}
	return total
}

// packet rewrites one complete (non-fragment) packet in place and reports
// whether it should be kept.
func (rw *rewriter) packet(p *netpkt.Packet) {
	var src, dst netip.AddrPort
	switch {
	case p.UDP != nil:
		src, dst = netip.AddrPortFrom(p.IP.Src, p.UDP.SrcPort), netip.AddrPortFrom(p.IP.Dst, p.UDP.DstPort)
	case p.TCP != nil:
		src, dst = netip.AddrPortFrom(p.IP.Src, p.TCP.SrcPort), netip.AddrPortFrom(p.IP.Dst, p.TCP.DstPort)
	}
	p.IP.Src, p.IP.Dst = rw.ip(p.IP.Src), rw.ip(p.IP.Dst)
	switch {
	case p.UDP != nil:
		pl := p.Payload
		switch {
		case isHEP(pl):
			if out, ok := rw.hep(pl); ok {
				p.Payload = out
			} else {
				p.Payload = rw.lit.replace(nil, pl, 0, len(pl))
			}
		case isSIPStart(pl):
			p.Payload = rw.sip(pl)
		case isRTCP(pl):
			p.Payload = rw.rtcp(pl)
		case isRTP(pl) && (rw.media[src] || rw.media[dst] || !isText(pl)):
			p.Payload = rw.rtp(pl)
		default:
			p.Payload = rw.lit.replace(nil, pl, 0, len(pl))
		}
	case p.TCP != nil:
		pl := p.Payload
		var out []byte
		switch {
		case len(pl) == 0:
			out = pl
		case bytes.HasPrefix(pl, []byte("HEP3")):
			out = rw.hepStream(pl)
		case isSIPStart(pl):
			out = rw.sip(pl)
		default:
			out = rw.lit.replace(nil, pl, 0, len(pl))
		}
		d := rw.dir(dirKey{src, dst}, p.TCP.Seq)
		seq := p.TCP.Seq
		before := d.deltaBefore(seq)
		if len(pl) > 0 && !d.seen[seq] {
			d.seen[seq] = true
			if delta := len(out) - len(pl); delta != 0 {
				d.ends = append(d.ends, segDelta{end: seq - d.base + uint32(len(pl)), delta: delta})
				if !d.moved {
					d.moved = true
					rw.rep.TCPStreamsAdjusted++
				}
			}
		}
		p.TCP.Seq = seq + uint32(before)
		if p.TCP.Flags&netpkt.TCPAck != 0 {
			if r, ok := rw.tcp[dirKey{dst, src}]; ok {
				p.TCP.Ack += uint32(r.deltaBefore(p.TCP.Ack))
			}
		}
		p.Payload = out
	default:
		p.Payload = rw.lit.replace(nil, p.Payload, 0, len(p.Payload))
	}
}

// isText reports a payload that looks like text, which is never taken for
// RTP by the heuristic.
func isText(b []byte) bool {
	n := min(len(b), 64)
	for _, c := range b[:n] {
		if c < 0x09 || c > 0x7e || (c > 0x0d && c < 0x20) {
			return false
		}
	}
	return true
}
