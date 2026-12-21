// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package anonymize

import (
	"bytes"
	"net/netip"
	"strconv"
	"strings"
)

// span is one identifier found at a known position of a message (R-09
// discovery). The rewrite pass replaces spans first; the literal pass
// covers the text between them.
type span struct {
	start, end int
	kind       Kind
	style      string // domain style (styleHost, styleSIP, styleOther)
	agent      bool   // User-Agent or Server value (--scrub-agents)
}

// spanList collects spans relative to a base offset.
type spanList struct {
	base  int
	spans []span
}

func (l *spanList) add(start, end int, k Kind, style string) {
	if end <= start {
		return
	}
	l.spans = append(l.spans, span{start: l.base + start, end: l.base + end, kind: k, style: style})
}

// host adds a host (IP literal, bracketed IPv6 or domain name).
func (l *spanList) host(b []byte, start, end int, style string) {
	if start < end && b[start] == '[' {
		if i := bytes.IndexByte(b[start:end], ']'); i > 0 {
			end = start + i
		}
		start++
	}
	h := string(b[start:end])
	if h == "" {
		return
	}
	if a, err := netip.ParseAddr(h); err == nil {
		if a.Is4() {
			l.add(start, end, KindIPv4, "")
		} else {
			l.add(start, end, KindIPv6, "")
		}
		return
	}
	if !isHostname(h) {
		return
	}
	l.add(start, end, KindDomain, style)
}

// user adds a user part, display name or SDES name: a phone number when it
// is mostly digits with at least 5 of them, otherwise a user.
func (l *spanList) user(b []byte, start, end int) {
	for start < end && b[start] == ' ' {
		start++
	}
	for end > start && b[end-1] == ' ' {
		end--
	}
	if start >= end {
		return
	}
	l.add(start, end, userKind(string(b[start:end])), "")
}

func userKind(s string) Kind {
	digits := 0
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			digits++
		case r == '+' || r == '-' || r == '.' || r == '(' || r == ')' || r == ' ':
		default:
			return KindUser
		}
	}
	if digits >= 5 {
		return KindNumber
	}
	return KindUser
}

func isHostname(h string) bool {
	if len(h) > 253 {
		return false
	}
	letter := false
	for i := 0; i < len(h); i++ {
		c := h[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
			letter = true
		case c >= '0' && c <= '9', c == '-', c == '.', c == '_':
		default:
			return false
		}
	}
	return letter
}

// compact header names (RFC 3261 section 7.3.3).
var compactNames = map[string]string{
	"f": "from", "t": "to", "m": "contact", "i": "call-id", "v": "via",
	"r": "refer-to", "b": "referred-by", "l": "content-length", "c": "content-type",
}

var nameAddrHeaders = map[string]bool{
	"from": true, "to": true, "contact": true, "p-asserted-identity": true,
	"p-preferred-identity": true, "remote-party-id": true, "diversion": true,
	"history-info": true, "referred-by": true, "refer-to": true, "route": true,
	"record-route": true, "reply-to": true, "p-called-party-id": true,
}

var authHeaders = map[string]bool{
	"authorization": true, "proxy-authorization": true,
	"www-authenticate": true, "proxy-authenticate": true,
}

var sipMethods = []string{
	"INVITE", "ACK", "BYE", "CANCEL", "REGISTER", "OPTIONS", "PRACK", "SUBSCRIBE",
	"NOTIFY", "PUBLISH", "INFO", "REFER", "MESSAGE", "UPDATE",
}

// isSIPStart reports whether b starts with a SIP request or status line.
func isSIPStart(b []byte) bool {
	if bytes.HasPrefix(b, []byte("SIP/2.0 ")) {
		return true
	}
	line := b
	if i := bytes.Index(b, []byte("\r\n")); i >= 0 {
		line = b[:i]
	} else if len(b) > 256 {
		return false
	}
	sp := bytes.IndexByte(line, ' ')
	if sp <= 0 || !bytes.HasSuffix(line, []byte(" SIP/2.0")) {
		return false
	}
	m := string(line[:sp])
	for _, x := range sipMethods {
		if m == x {
			return true
		}
	}
	return isToken(m) && strings.ToUpper(m) == m
}

func isToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.IndexByte("-.!%*_+`'~", c) >= 0) {
			return false
		}
	}
	return true
}

// splitSIP splits a payload into SIP messages using Content-Length. It
// returns the [start, end) of each message; trailing bytes that do not
// start a message are returned as one more range (raw).
func splitSIP(b []byte) (msgs [][2]int, rest [2]int) {
	pos := 0
	for pos < len(b) && isSIPStart(b[pos:]) {
		h := bytes.Index(b[pos:], []byte("\r\n\r\n"))
		if h < 0 {
			msgs = append(msgs, [2]int{pos, len(b)})
			return msgs, [2]int{len(b), len(b)}
		}
		bodyStart := pos + h + 4
		cl, ok := contentLength(b[pos : pos+h+2])
		end := len(b)
		if ok && bodyStart+cl <= len(b) {
			end = bodyStart + cl
		}
		msgs = append(msgs, [2]int{pos, end})
		pos = end
	}
	return msgs, [2]int{pos, len(b)}
}

// headerLines calls fn for each header line of a SIP header block (without
// the start line) with the lower-case full name and the value range.
func headerLines(b []byte, fn func(name string, vstart, vend int)) {
	pos := bytes.Index(b, []byte("\r\n"))
	if pos < 0 {
		return
	}
	pos += 2
	for pos < len(b) {
		e := bytes.Index(b[pos:], []byte("\r\n"))
		if e < 0 {
			e = len(b) - pos
		}
		line := b[pos : pos+e]
		if len(line) == 0 {
			return
		}
		if c := bytes.IndexByte(line, ':'); c > 0 {
			name := strings.ToLower(strings.TrimSpace(string(line[:c])))
			if full, ok := compactNames[name]; ok {
				name = full
			}
			vs := pos + c + 1
			for vs < pos+e && (b[vs] == ' ' || b[vs] == '\t') {
				vs++
			}
			fn(name, vs, pos+e)
		}
		pos += e + 2
	}
}

// contentLength returns the Content-Length of a header block.
func contentLength(hdr []byte) (int, bool) {
	n, found := 0, false
	headerLines(hdr, func(name string, vs, ve int) {
		if name == "content-length" {
			if v, err := strconv.Atoi(strings.TrimSpace(string(hdr[vs:ve]))); err == nil && v >= 0 {
				n, found = v, true
			}
		}
	})
	return n, found
}

// sipSpans finds the identifiers of one SIP message (headers and SDP
// body). media receives the media endpoints announced in SDP.
func sipSpans(msg []byte, media func(netip.AddrPort)) []span {
	l := &spanList{}
	hdrEnd := bytes.Index(msg, []byte("\r\n\r\n"))
	headers := msg
	if hdrEnd >= 0 {
		headers = msg[:hdrEnd+2]
	}
	// Request-URI.
	if first := bytes.Index(headers, []byte("\r\n")); first > 0 && !bytes.HasPrefix(headers, []byte("SIP/2.0")) {
		uris(l, headers, 0, first)
	}
	isSDP := false
	headerLines(headers, func(name string, vs, ve int) {
		switch {
		case nameAddrHeaders[name]:
			nameAddrs(l, headers, vs, ve)
		case name == "via":
			vias(l, headers, vs, ve)
		case name == "call-id":
			callID(l, headers, vs, ve)
		case authHeaders[name]:
			authParams(l, headers, vs, ve)
		case name == "user-agent" || name == "server":
			l.spans = append(l.spans, span{start: vs, end: ve, agent: true})
		case name == "content-type":
			isSDP = bytes.Contains(bytes.ToLower(headers[vs:ve]), []byte("application/sdp"))
		default:
			uris(l, headers, vs, ve)
		}
	})
	if hdrEnd >= 0 {
		body := msg[hdrEnd+4:]
		if isSDP || bytes.HasPrefix(body, []byte("v=0")) {
			sdp := &spanList{base: hdrEnd + 4}
			sdpSpans(sdp, body, media)
			l.spans = append(l.spans, sdp.spans...)
		}
	}
	return l.spans
}

// uris finds every sip:, sips: and tel: URI in b[start:end].
func uris(l *spanList, b []byte, start, end int) {
	lower := bytes.ToLower(b[start:end])
	for i := 0; i < len(lower); {
		j := -1
		var scheme string
		for _, s := range []string{"sip:", "sips:", "tel:"} {
			if k := bytes.Index(lower[i:], []byte(s)); k >= 0 && (j < 0 || k < j) {
				j, scheme = k, s
			}
		}
		if j < 0 {
			return
		}
		us := start + i + j + len(scheme)
		// A scheme glued to a preceding letter is not a URI ("xsip:").
		if p := start + i + j; p > 0 && isAlnum(b[p-1]) {
			i += j + len(scheme)
			continue
		}
		ue := us
		for ue < end && !bytes.ContainsRune([]byte(">,\" \t\r\n"), rune(b[ue])) {
			ue++
		}
		uri(l, b, us, ue, scheme == "tel:")
		i = ue - start
	}
}

// uri splits user@host:port;params?headers.
func uri(l *spanList, b []byte, start, end int, tel bool) {
	if tel {
		e := start
		for e < end && b[e] != ';' {
			e++
		}
		l.add(start, e, userKindBytes(b[start:e]), "")
		params(l, b, e, end)
		return
	}
	hostStart, style := start, styleHost
	if at := bytes.IndexByte(b[start:end], '@'); at >= 0 {
		ue := start + at
		for k := start; k < ue; k++ {
			if b[k] == ':' || b[k] == ';' {
				if b[k] == ':' { // user:password@host
					l.add(k+1, start+at, KindToken, "")
				}
				ue = k
				break
			}
		}
		l.user(b, start, ue)
		hostStart, style = start+at+1, styleSIP
	}
	he := hostStart
	if he < end && b[he] == '[' {
		for he < end && b[he] != ']' {
			he++
		}
		if he < end {
			he++
		}
	} else {
		for he < end && b[he] != ':' && b[he] != ';' && b[he] != '?' {
			he++
		}
	}
	l.host(b, hostStart, he, style)
	params(l, b, he, end)
}

func userKindBytes(b []byte) Kind { return userKind(string(b)) }

// params handles ;name=value parameters that carry identifiers.
func params(l *spanList, b []byte, start, end int) {
	for i := start; i < end; i++ {
		if b[i] != ';' {
			continue
		}
		ns := i + 1
		eq := ns
		for eq < end && b[eq] != '=' && b[eq] != ';' {
			eq++
		}
		if eq >= end || b[eq] != '=' {
			continue
		}
		vs := eq + 1
		ve := vs
		for ve < end && !bytes.ContainsRune([]byte(";>, \t?&"), rune(b[ve])) {
			ve++
		}
		switch strings.ToLower(string(b[ns:eq])) {
		case "tag", "ftag", "totag", "fromtag":
			l.add(vs, ve, KindToken, "")
		case "branch":
			if ve-vs > 7 && strings.EqualFold(string(b[vs:vs+7]), "z9hG4bK") {
				vs += 7
			}
			l.add(vs, ve, KindToken, "")
		case "received", "maddr":
			l.host(b, vs, ve, styleHost)
		case "phone-context":
			if userKindBytes(b[vs:ve]) == KindNumber {
				l.add(vs, ve, KindNumber, "")
			} else {
				l.host(b, vs, ve, styleOther)
			}
		case "call-id":
			callID(l, b, vs, ve)
		}
		i = ve - 1
	}
}

// nameAddrs handles a comma-separated list of name-addr or addr-spec
// values: display names, URIs and header parameters.
func nameAddrs(l *spanList, b []byte, start, end int) {
	for start < end {
		e, quoted, angle := start, false, false
		for e < end {
			c := b[e]
			if c == '"' && (e == start || b[e-1] != '\\') {
				quoted = !quoted
			} else if !quoted && c == '<' {
				angle = true
			} else if !quoted && c == '>' {
				angle = false
			} else if !quoted && !angle && c == ',' {
				break
			}
			e++
		}
		nameAddr(l, b, start, e)
		start = e + 1
		for start < end && (b[start] == ' ' || b[start] == '\t') {
			start++
		}
	}
}

func nameAddr(l *spanList, b []byte, start, end int) {
	lt := bytes.IndexByte(b[start:end], '<')
	if lt < 0 {
		uris(l, b, start, end)
		params(l, b, start, end)
		return
	}
	lt += start
	// Display name, quoted or not.
	ds, de := start, lt
	for ds < de && b[ds] == ' ' {
		ds++
	}
	for de > ds && b[de-1] == ' ' {
		de--
	}
	if de-ds >= 2 && b[ds] == '"' && b[de-1] == '"' {
		ds++
		de--
	}
	if de > ds {
		l.user(b, ds, de)
	}
	gt := bytes.IndexByte(b[lt:end], '>')
	if gt < 0 {
		uris(l, b, lt, end)
		return
	}
	gt += lt
	uris(l, b, lt+1, gt)
	params(l, b, gt+1, end)
}

// vias handles SIP/2.0/UDP host:port;params, possibly comma-separated.
func vias(l *spanList, b []byte, start, end int) {
	for _, part := range splitComma(b, start, end) {
		s := part[0]
		for s < part[1] && b[s] != ' ' && b[s] != '\t' {
			s++
		}
		for s < part[1] && (b[s] == ' ' || b[s] == '\t') {
			s++
		}
		he := s
		if he < part[1] && b[he] == '[' {
			for he < part[1] && b[he] != ']' {
				he++
			}
			he++
		} else {
			for he < part[1] && b[he] != ':' && b[he] != ';' && b[he] != ' ' {
				he++
			}
		}
		l.host(b, s, min(he, part[1]), styleHost)
		params(l, b, he, part[1])
	}
}

func splitComma(b []byte, start, end int) [][2]int {
	var out [][2]int
	s := start
	for i := start; i <= end; i++ {
		if i == end || b[i] == ',' {
			ps := s
			for ps < i && (b[ps] == ' ' || b[ps] == '\t') {
				ps++
			}
			out = append(out, [2]int{ps, i})
			s = i + 1
		}
	}
	return out
}

// callID handles id[@host].
func callID(l *spanList, b []byte, start, end int) {
	for end > start && (b[end-1] == ' ' || b[end-1] == '\t') {
		end--
	}
	if at := bytes.IndexByte(b[start:end], '@'); at >= 0 {
		l.add(start, start+at, KindToken, "")
		l.host(b, start+at+1, end, styleHost)
		return
	}
	l.add(start, end, KindToken, "")
}

// authParams handles Digest username, realm, nonce, cnonce, opaque,
// response and uri.
func authParams(l *spanList, b []byte, start, end int) {
	i := start
	for i < end && b[i] != ' ' { // scheme
		i++
	}
	for i < end {
		for i < end && (b[i] == ' ' || b[i] == ',' || b[i] == '\t') {
			i++
		}
		ns := i
		for i < end && b[i] != '=' && b[i] != ',' {
			i++
		}
		if i >= end || b[i] != '=' {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(string(b[ns:i])))
		i++
		vs, ve := i, i
		if i < end && b[i] == '"' {
			vs = i + 1
			ve = vs
			for ve < end && b[ve] != '"' {
				ve++
			}
			i = ve + 1
		} else {
			for ve < end && b[ve] != ',' {
				ve++
			}
			i = ve
		}
		switch name {
		case "username":
			l.user(b, vs, ve)
		case "realm":
			if bytes.IndexByte(b[vs:ve], '.') >= 0 {
				l.host(b, vs, ve, styleOther)
			} else {
				l.add(vs, ve, KindToken, "")
			}
		case "nonce", "cnonce", "opaque", "response":
			l.add(vs, ve, KindToken, "")
		case "uri":
			uris(l, b, vs, ve)
		}
	}
}

// sdpSpans handles o=, c= and a=rtcp: lines and reports media endpoints.
func sdpSpans(l *spanList, body []byte, media func(netip.AddrPort)) {
	var sessionAddr netip.Addr
	var mediaAddr netip.Addr
	var ports []uint16
	flush := func() {
		a := mediaAddr
		if !a.IsValid() {
			a = sessionAddr
		}
		if a.IsValid() && media != nil {
			for _, p := range ports {
				media(netip.AddrPortFrom(a, p))
				media(netip.AddrPortFrom(a, p+1))
			}
		}
		ports, mediaAddr = nil, netip.Addr{}
	}
	pos := 0
	for pos < len(body) {
		e := bytes.IndexByte(body[pos:], '\n')
		if e < 0 {
			e = len(body) - pos
		}
		le := pos + e
		if le > pos && body[le-1] == '\r' {
			le--
		}
		line := body[pos:le]
		switch {
		case bytes.HasPrefix(line, []byte("o=")):
			f := fields(body, pos+2, le)
			if len(f) >= 6 {
				if string(body[f[0][0]:f[0][1]]) != "-" {
					l.user(body, f[0][0], f[0][1])
				}
				l.host(body, f[5][0], f[5][1], styleHost)
			}
		case bytes.HasPrefix(line, []byte("c=")):
			f := fields(body, pos+2, le)
			if len(f) >= 3 {
				ae := f[2][1]
				if s := bytes.IndexByte(body[f[2][0]:ae], '/'); s >= 0 {
					ae = f[2][0] + s
				}
				l.host(body, f[2][0], ae, styleHost)
				if a, err := netip.ParseAddr(string(body[f[2][0]:ae])); err == nil {
					if len(ports) == 0 && !mediaAddr.IsValid() {
						sessionAddr = a
					}
					mediaAddr = a
				}
			}
		case bytes.HasPrefix(line, []byte("m=")):
			flush()
			f := fields(body, pos+2, le)
			if len(f) >= 2 {
				ps := string(body[f[1][0]:f[1][1]])
				if s := strings.IndexByte(ps, '/'); s >= 0 {
					ps = ps[:s]
				}
				if p, err := strconv.Atoi(ps); err == nil && p > 0 && p < 65535 {
					ports = append(ports, uint16(p))
				}
			}
		case bytes.HasPrefix(line, []byte("a=rtcp:")):
			f := fields(body, pos+7, le)
			if len(f) >= 4 {
				l.host(body, f[3][0], f[3][1], styleHost)
			}
		}
		pos += e + 1
	}
	flush()
}

func fields(b []byte, start, end int) [][2]int {
	var out [][2]int
	for i := start; i < end; {
		for i < end && b[i] == ' ' {
			i++
		}
		s := i
		for i < end && b[i] != ' ' {
			i++
		}
		if i > s {
			out = append(out, [2]int{s, i})
		}
	}
	return out
}

// SDES item types (RFC 3550 section 6.5).
const (
	sdesEnd   = 0
	sdesCNAME = 1
	sdesName  = 2
	sdesEmail = 3
	sdesPhone = 4
)

// sdesSpans finds the identifiers of one SDES item text.
func sdesSpans(typ byte, text []byte) []span {
	l := &spanList{}
	switch typ {
	case sdesCNAME, sdesEmail:
		if at := bytes.LastIndexByte(text, '@'); at >= 0 {
			l.user(text, 0, at)
			l.host(text, at+1, len(text), styleOther)
		} else if typ == sdesCNAME {
			l.host(text, 0, len(text), styleOther)
		} else {
			l.user(text, 0, len(text))
		}
	case sdesName, sdesPhone:
		l.user(text, 0, len(text))
	}
	return l.spans
}

func isAlnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}
