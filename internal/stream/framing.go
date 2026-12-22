// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package stream

import (
	"bytes"
	"errors"
)

var (
	errNeedMore = errors.New("stream: need more bytes")
	errNoLength = errors.New("stream: no Content-Length")
	errBadLine  = errors.New("stream: not a SIP start line")
)

var (
	crlfcrlf   = []byte("\r\n\r\n")
	sipVersion = []byte("SIP/2.0")
)

// frameLen returns the length of the SIP message at the start of b,
// using Content-Length, which a stream requires (RFC 3261 18.3).
func frameLen(b []byte) (int, error) {
	if !isStartLine(b) {
		if bytes.IndexByte(b, '\n') < 0 && len(b) < 1024 {
			return 0, errNeedMore
		}
		return 0, errBadLine
	}
	end := bytes.Index(b, crlfcrlf)
	if end < 0 {
		return 0, errNeedMore
	}
	cl := -1
	for line := range bytes.SplitSeq(b[:end], []byte("\r\n")) {
		name, val, ok := bytes.Cut(line, []byte(":"))
		if !ok {
			continue
		}
		name = bytes.TrimSpace(name)
		if bytes.EqualFold(name, []byte("Content-Length")) || bytes.EqualFold(name, []byte("l")) {
			n := 0
			val = bytes.TrimSpace(val)
			if len(val) == 0 || len(val) > 8 {
				return 0, errNoLength
			}
			for _, c := range val {
				if c < '0' || c > '9' {
					return 0, errNoLength
				}
				n = n*10 + int(c-'0')
			}
			cl = n
			break
		}
	}
	if cl < 0 {
		return 0, errNoLength
	}
	n := end + 4 + cl
	if n > len(b) {
		return 0, errNeedMore
	}
	return n, nil
}

// isStartLine reports whether b starts with a SIP request or status
// line. A partial first line that could still become one counts as one.
func isStartLine(b []byte) bool {
	line := b
	if i := bytes.IndexByte(b, '\n'); i >= 0 {
		line = bytes.TrimSuffix(b[:i], []byte("\r"))
	} else {
		// Incomplete line: accept a prefix of "SIP/2.0 " or a method token.
		if bytes.HasPrefix(sipVersion, line) || bytes.HasPrefix(line, sipVersion) {
			return true
		}
		for _, c := range line {
			if c == ' ' {
				break
			}
			if c < 'A' || c > 'Z' {
				return false
			}
		}
		return len(line) > 0
	}
	if bytes.HasPrefix(line, []byte("SIP/2.0 ")) {
		return len(line) >= 11
	}
	sp := bytes.IndexByte(line, ' ')
	if sp <= 0 || !bytes.HasSuffix(line, []byte(" SIP/2.0")) {
		return false
	}
	for _, c := range line[:sp] {
		if c < 'A' || c > 'Z' {
			return false
		}
	}
	return true
}

// findStart returns the offset of the first complete start line in b at
// the beginning of b or after a line break, or -1.
func findStart(b []byte) int {
	for off := 0; off < len(b); {
		rest := b[off:]
		i := bytes.IndexByte(rest, '\n')
		if i < 0 {
			return -1
		}
		if isStartLine(rest) {
			return off
		}
		off += i + 1
	}
	return -1
}
