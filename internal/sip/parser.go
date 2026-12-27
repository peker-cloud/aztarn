// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sip

import (
	"bytes"
	"errors"
)

// Limits of the parser (spec 001 R-05).
const (
	MaxHeaders     = 128
	MaxHeaderBytes = 8 << 10
	DefaultMaxSize = 65535
	MaxURIBytes    = 1024
)

// Error is a parse failure with a stable reason, used as the label of
// sip_parse_errors_total.
type Error struct{ Reason string }

func (e *Error) Error() string { return "sip: " + e.Reason }

// Parse failure reasons. They are preallocated so a failure does not
// allocate either.
var (
	ErrIncomplete    = &Error{"incomplete"} // a stream needs more bytes
	ErrTooLarge      = &Error{"message_too_large"}
	ErrStartLine     = &Error{"start_line"}
	ErrTooMany       = &Error{"too_many_headers"}
	ErrHeaderTooLong = &Error{"header_too_long"}
	ErrHeaderSyntax  = &Error{"header_syntax"}
	ErrContentLength = &Error{"content_length"}
	ErrTruncated     = &Error{"truncated_body"}
	ErrNoCallID      = &Error{"missing_call_id"}
	ErrCSeq          = &Error{"cseq"}
)

// Reason returns the label of err, or "other".
func Reason(err error) string {
	if e, ok := errors.AsType[*Error](err); ok {
		return e.Reason
	}
	return "other"
}

// Header is one header line. Name is as written (possibly compact);
// Value may span folded lines, whose CRLF and leading white space count as
// white space.
type Header struct {
	Name  []byte
	Value []byte
	Known Known
}

// Message is a parsed SIP message. Every slice points into Raw; nothing
// is copied. Reset by Parse, so one Message can be reused.
type Message struct {
	Raw       []byte
	IsRequest bool
	Method    []byte // requests
	URI       []byte // request URI
	Status    int    // responses
	Phrase    []byte // response reason phrase
	Body      []byte

	headers [MaxHeaders]Header
	n       int

	// Extracted fields (FR-007); nil when absent.
	CallID         []byte
	FromURI        []byte
	FromTag        []byte
	ToURI          []byte
	ToTag          []byte
	CSeq           uint32
	CSeqMethod     []byte
	ViaBranch      []byte
	Contact        []byte
	UserAgent      []byte
	Reason         []byte // Reason header
	SessionExpires uint32 // seconds; 0 when absent
	ContentType    []byte
	ContentLength  int // -1 when absent
}

// Headers returns the header lines in order.
func (m *Message) Headers() []Header { return m.headers[:m.n] }

// All returns the values of every header with the given name, by the rule of
// Get.
func (m *Message) All(name string) (values [][]byte) {
	k := lookupKnown([]byte(name))
	for i := range m.n {
		h := &m.headers[i]
		if (k != KnownNone && h.Known == k) || (k == KnownNone && equalFold(h.Name, name)) {
			values = append(values, trimSpace(h.Value))
		}
	}
	return values
}

// Get returns the value of the first header with the given name
// (case-insensitive; compact forms match their long names), or nil.
func (m *Message) Get(name string) []byte {
	k := lookupKnown([]byte(name))
	for i := range m.n {
		h := &m.headers[i]
		if (k != KnownNone && h.Known == k) || (k == KnownNone && equalFold(h.Name, name)) {
			return trimSpace(h.Value)
		}
	}
	return nil
}

// Limits configure Parse.
type Limits struct {
	MaxMessageBytes int // 0 means DefaultMaxSize
}

// Parse parses one SIP message at the start of b into m and returns its
// length. On a stream (TCP, WebSocket), Content-Length is required, and
// ErrIncomplete asks for more bytes; on a datagram the body is the rest
// of b when Content-Length is absent.
func Parse(b []byte, m *Message, lim Limits, stream bool) (int, error) {
	maxSize := lim.MaxMessageBytes
	if maxSize <= 0 {
		maxSize = DefaultMaxSize
	}
	*m = Message{ContentLength: -1}

	// Headers end at the first empty line.
	end := indexHeaderEnd(b)
	if end < 0 {
		if len(b) > maxSize {
			return 0, ErrTooLarge
		}
		if stream {
			return 0, ErrIncomplete
		}
		// A datagram without the empty line: headers run to the end.
		end = len(b)
	}
	if end > maxSize {
		return 0, ErrTooLarge
	}

	line, rest := cutLine(b[:end])
	if err := m.startLine(line); err != nil {
		return 0, err
	}
	for len(rest) > 0 {
		var h []byte
		h, rest = cutHeader(rest)
		if len(h) == 0 {
			continue
		}
		if len(h) > MaxHeaderBytes {
			return 0, ErrHeaderTooLong
		}
		if m.n == MaxHeaders {
			return 0, ErrTooMany
		}
		colon := bytes.IndexByte(h, ':')
		if colon <= 0 {
			return 0, ErrHeaderSyntax
		}
		name := trimRight(h[:colon])
		if len(name) == 0 || !isToken(name) {
			return 0, ErrHeaderSyntax
		}
		hd := &m.headers[m.n]
		hd.Name, hd.Value, hd.Known = name, h[colon+1:], lookupKnown(name)
		m.n++
	}

	bodyStart := min(end+4, len(b))
	if end == len(b) {
		bodyStart = len(b)
	}
	if err := m.extract(); err != nil {
		return 0, err
	}
	n := len(b)
	switch {
	case m.ContentLength >= 0:
		n = bodyStart + m.ContentLength
		if n > maxSize {
			return 0, ErrTooLarge
		}
		if n > len(b) {
			if stream {
				return 0, ErrIncomplete
			}
			return 0, ErrTruncated
		}
	case stream:
		return 0, ErrContentLength
	}
	if n > maxSize {
		return 0, ErrTooLarge
	}
	m.Raw, m.Body = b[:n], b[bodyStart:n]
	return n, nil
}

var sipVersion = []byte("SIP/2.0")

func (m *Message) startLine(line []byte) error {
	if bytes.HasPrefix(line, sipVersion) {
		// SIP/2.0 SP code SP phrase
		// "SIP/2.0 200" with an optional " phrase".
		if len(line) < 11 || line[7] != ' ' || (len(line) > 11 && line[11] != ' ') {
			return ErrStartLine
		}
		code := 0
		for _, c := range line[8:11] {
			if c < '0' || c > '9' {
				return ErrStartLine
			}
			code = code*10 + int(c-'0')
		}
		if code < 100 || code > 699 {
			return ErrStartLine
		}
		m.Status = code
		if len(line) > 12 {
			m.Phrase = line[12:]
		}
		return nil
	}
	// Method SP Request-URI SP SIP/2.0
	sp1 := bytes.IndexByte(line, ' ')
	if sp1 <= 0 || !isToken(line[:sp1]) {
		return ErrStartLine
	}
	rest := line[sp1+1:]
	sp2 := bytes.IndexByte(rest, ' ')
	if sp2 <= 0 || !bytes.Equal(rest[sp2+1:], sipVersion) {
		return ErrStartLine
	}
	m.IsRequest, m.Method, m.URI = true, line[:sp1], rest[:sp2]
	return nil
}

// indexHeaderEnd returns the offset of the CRLFCRLF (or LFLF) that ends
// the headers, or -1.
func indexHeaderEnd(b []byte) int {
	if i := bytes.Index(b, crlfcrlf); i >= 0 {
		return i
	}
	return -1
}

var crlfcrlf = []byte("\r\n\r\n")

// cutLine returns the first line without its CRLF.
func cutLine(b []byte) (line, rest []byte) {
	i := bytes.IndexByte(b, '\n')
	if i < 0 {
		return trimCR(b), nil
	}
	return trimCR(b[:i]), b[i+1:]
}

// cutHeader returns one header with its folded continuation lines.
func cutHeader(b []byte) (h, rest []byte) {
	i := 0
	for {
		j := bytes.IndexByte(b[i:], '\n')
		if j < 0 {
			return trimCR(b), nil
		}
		i += j + 1
		if i >= len(b) || (b[i] != ' ' && b[i] != '\t') {
			return trimCR(b[:i-1]), b[i:]
		}
	}
}

func trimCR(b []byte) []byte {
	if len(b) > 0 && b[len(b)-1] == '\r' {
		return b[:len(b)-1]
	}
	return b
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }

func trimSpace(b []byte) []byte {
	for len(b) > 0 && isSpace(b[0]) {
		b = b[1:]
	}
	return trimRight(b)
}

func trimRight(b []byte) []byte {
	for len(b) > 0 && isSpace(b[len(b)-1]) {
		b = b[:len(b)-1]
	}
	return b
}

// isToken reports whether b is an RFC 3261 token.
func isToken(b []byte) bool {
	for _, c := range b {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '-', c == '.', c == '!', c == '%', c == '*', c == '_', c == '+', c == '`', c == '\'', c == '~':
		default:
			return false
		}
	}
	return len(b) > 0
}

func lower(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

// equalFold compares ASCII case-insensitively without allocating.
func equalFold(b []byte, s string) bool {
	if len(b) != len(s) {
		return false
	}
	for i := range b {
		if lower(b[i]) != lower(s[i]) {
			return false
		}
	}
	return true
}
