// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sip

import "bytes"

// Known identifies the headers the parser extracts. Compact forms map to
// the same value as their long names.
type Known uint8

// Known headers.
const (
	KnownNone Known = iota
	KnownCallID
	KnownFrom
	KnownTo
	KnownCSeq
	KnownVia
	KnownContact
	KnownUserAgent
	KnownServer
	KnownReason
	KnownSessionExpires
	KnownContentLength
	KnownContentType
)

// lookupKnown maps a header name to its Known value without allocating.
func lookupKnown(name []byte) Known {
	if len(name) == 1 {
		switch lower(name[0]) {
		case 'i':
			return KnownCallID
		case 'f':
			return KnownFrom
		case 't':
			return KnownTo
		case 'v':
			return KnownVia
		case 'm':
			return KnownContact
		case 'x':
			return KnownSessionExpires
		case 'l':
			return KnownContentLength
		case 'c':
			return KnownContentType
		}
		return KnownNone
	}
	switch {
	case equalFold(name, "Call-ID"):
		return KnownCallID
	case equalFold(name, "From"):
		return KnownFrom
	case equalFold(name, "To"):
		return KnownTo
	case equalFold(name, "CSeq"):
		return KnownCSeq
	case equalFold(name, "Via"):
		return KnownVia
	case equalFold(name, "Contact"):
		return KnownContact
	case equalFold(name, "User-Agent"):
		return KnownUserAgent
	case equalFold(name, "Server"):
		return KnownServer
	case equalFold(name, "Reason"):
		return KnownReason
	case equalFold(name, "Session-Expires"):
		return KnownSessionExpires
	case equalFold(name, "Content-Length"):
		return KnownContentLength
	case equalFold(name, "Content-Type"):
		return KnownContentType
	}
	return KnownNone
}

// extract fills the FR-007 fields from the first header of each kind.
func (m *Message) extract() error {
	var haveCSeq, haveVia bool
	for i := range m.n {
		h := &m.headers[i]
		v := trimSpace(h.Value)
		switch h.Known {
		case KnownCallID:
			if m.CallID == nil {
				m.CallID = v
			}
		case KnownFrom:
			if m.FromURI == nil {
				m.FromURI, m.FromTag = nameAddr(v)
			}
		case KnownTo:
			if m.ToURI == nil {
				m.ToURI, m.ToTag = nameAddr(v)
			}
		case KnownCSeq:
			if !haveCSeq {
				n, method, ok := cseq(v)
				if !ok {
					return ErrCSeq
				}
				m.CSeq, m.CSeqMethod, haveCSeq = n, method, true
			}
		case KnownVia:
			if !haveVia {
				first, _ := cutValue(v)
				m.ViaBranch, haveVia = param(first, "branch"), true
			}
		case KnownContact:
			if m.Contact == nil {
				m.Contact = v
			}
		case KnownUserAgent:
			if m.UserAgent == nil {
				m.UserAgent = v
			}
		case KnownReason:
			if m.Reason == nil {
				m.Reason = v
			}
		case KnownSessionExpires:
			if m.SessionExpires == 0 {
				num, _, _ := bytes.Cut(v, []byte(";"))
				if n, ok := atoi(trimSpace(num)); ok {
					m.SessionExpires = n
				}
			}
		case KnownContentLength:
			if m.ContentLength < 0 {
				n, ok := atoi(v)
				if !ok || n > 1<<24 {
					return ErrContentLength
				}
				m.ContentLength = int(n)
			}
		case KnownContentType:
			if m.ContentType == nil {
				m.ContentType = v
			}
		}
	}
	if len(m.CallID) == 0 {
		return ErrNoCallID
	}
	if !haveCSeq {
		return ErrCSeq
	}
	return nil
}

// atoi parses a decimal uint32 without allocating.
func atoi(b []byte) (uint32, bool) {
	if len(b) == 0 || len(b) > 10 {
		return 0, false
	}
	var n uint64
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + uint64(c-'0')
	}
	if n > 1<<32-1 {
		return 0, false
	}
	return uint32(n), true
}

// cseq parses "4711 INVITE".
func cseq(v []byte) (uint32, []byte, bool) {
	i := bytes.IndexFunc(v, func(r rune) bool { return r < 0x80 && isSpace(byte(r)) })
	if i <= 0 {
		return 0, nil, false
	}
	n, ok := atoi(v[:i])
	method := trimSpace(v[i:])
	if !ok || !isToken(method) {
		return 0, nil, false
	}
	return n, method, true
}

// cutValue returns the first comma-separated value, ignoring commas in
// quotes and angle brackets.
func cutValue(v []byte) (first, rest []byte) {
	inQuote, inAngle := false, false
	for i := 0; i < len(v); i++ {
		switch c := v[i]; {
		case c == '\\' && inQuote:
			i++
		case c == '"':
			inQuote = !inQuote
		case c == '<' && !inQuote:
			inAngle = true
		case c == '>' && !inQuote:
			inAngle = false
		case c == ',' && !inQuote && !inAngle:
			return trimSpace(v[:i]), trimSpace(v[i+1:])
		}
	}
	return v, nil
}

// nameAddr parses a From or To value: `"Name" <sip:a@b>;tag=x` or
// `sip:a@b;tag=x`, and returns the URI and the tag.
func nameAddr(v []byte) (uri, tag []byte) {
	// Skip a quoted display name, which may contain '<'.
	i := 0
	if len(v) > 0 && v[0] == '"' {
		for i = 1; i < len(v); i++ {
			if v[i] == '\\' {
				i++
				continue
			}
			if v[i] == '"' {
				i++
				break
			}
		}
	}
	if lt := bytes.IndexByte(v[min(i, len(v)):], '<'); lt >= 0 {
		lt += i
		gt := bytes.IndexByte(v[lt:], '>')
		if gt < 0 {
			return trimSpace(v[lt+1:]), nil
		}
		gt += lt
		return v[lt+1 : gt], param(v[gt+1:], "tag")
	}
	// addr-spec: parameters after ';' are header parameters.
	semi := bytes.IndexByte(v, ';')
	if semi < 0 {
		return trimSpace(v), nil
	}
	return trimSpace(v[:semi]), param(v[semi:], "tag")
}

// param returns the value of a ;name=value parameter in v, or nil.
func param(v []byte, name string) []byte {
	for len(v) > 0 {
		semi := bytes.IndexByte(v, ';')
		if semi < 0 {
			return nil
		}
		v = v[semi+1:]
		end := bytes.IndexAny(v, ";,")
		p := v
		if end >= 0 {
			p = v[:end]
		}
		k, val, _ := bytes.Cut(p, []byte("="))
		if equalFold(trimSpace(k), name) {
			return trimSpace(val)
		}
		if end < 0 {
			return nil
		}
		if v[end] == ',' {
			return nil
		}
	}
	return nil
}

var callIDLong, callIDShort = []byte("call-id"), []byte("i")

// FindCallID scans b leniently for a Call-ID header, for messages that
// fail to parse: when the Call-ID is tracked, the raw message is still
// forwarded (R-05).
func FindCallID(b []byte) []byte {
	for len(b) > 0 {
		var line []byte
		line, b = cutLine(b)
		if len(line) == 0 {
			return nil
		}
		colon := bytes.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		name := trimRight(line[:colon])
		if equalFold(name, string(callIDLong)) || equalFold(name, string(callIDShort)) {
			if v := trimSpace(line[colon+1:]); len(v) > 0 {
				return v
			}
		}
	}
	return nil
}
