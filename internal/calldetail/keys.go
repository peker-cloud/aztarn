// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package calldetail

import "bytes"

// Hidden stands in the place of a media key.
const Hidden = "[hidden]"

// HideKeys returns a captured message without the media keys of its SDP
// (008 FR-010), and tells whether it had any. The input is not changed; it is
// returned as it is when there is nothing to hide.
//
// Keys are in a=crypto (RFC 4568), a=key-mgmt (RFC 4567) and k= (RFC 4566).
// The message comes from the network: a line can be folded, damaged or in a
// part of a multipart body, so no structure of it is relied on.
func HideKeys(raw []byte) ([]byte, bool) {
	var out []byte
	kept := 0 // of raw, what is in out already
	hide := func(from, to int) {
		if from < to {
			out = append(append(out, raw[kept:from]...), Hidden...)
			kept = to
		}
	}
	for at := 0; at < len(raw); {
		end := lineEnd(raw, at)
		line := raw[at:end]
		switch name, value := attribute(line); name {
		case 'k':
			// k=<method>:<key>, or k=prompt.
			from := at + value
			if i := bytes.IndexByte(raw[from:end], ':'); i >= 0 {
				from += i + 1
			} else if bytes.EqualFold(bytes.TrimSpace(raw[from:end]), []byte("prompt")) {
				break
			}
			hide(trimmed(raw, from, end))
		case 'm': // a=key-mgmt:<protocol> <data>
			from, _ := trimmed(raw, at+value, end)
			if i := bytes.IndexAny(raw[from:end], " \t"); i >= 0 {
				from += i
			}
			hide(trimmed(raw, from, end))
		default:
			crypto := name == 'c'
			for i := at; i < end; i++ {
				if raw[i] != ':' {
					continue
				}
				if !(crypto && i > at+value && method(raw[at+value:i])) && !inline(raw[at:i]) {
					continue
				}
				// inline:<key||salt>|<lifetime>|<MKI>
				from := i + 1
				for from < end && space(raw[from]) {
					from++
				}
				to := from
				for to < end && !space(raw[to]) && raw[to] != '|' && raw[to] != ';' {
					to++
				}
				hide(from, to)
				i = to - 1
			}
		}
		at = end
	}
	if out == nil {
		return raw, false
	}
	return append(out, raw[kept:]...), true
}

func space(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }

// trimmed is a range without the spaces around it.
func trimmed(raw []byte, from, to int) (start, end int) {
	for from < to && space(raw[from]) {
		from++
	}
	for to > from && space(raw[to-1]) {
		to--
	}
	return from, to
}

// lineEnd is where the line that begins at i ends, with the lines that
// continue it.
func lineEnd(raw []byte, i int) int {
	for i < len(raw) {
		j := bytes.IndexAny(raw[i:], "\r\n")
		if j < 0 {
			return len(raw)
		}
		i += j + 1
		if raw[i-1] == '\r' && i < len(raw) && raw[i] == '\n' {
			i++
		}
		if i == len(raw) || raw[i] != ' ' && raw[i] != '\t' {
			return i
		}
	}
	return i
}

// attribute tells which line this is and where its value begins: 'k', 'c'
// for a=crypto, 'm' for a=key-mgmt, or 0.
func attribute(line []byte) (name byte, value int) {
	i := 0
	for i < len(line) && space(line[i]) {
		i++
	}
	if len(line) < i+2 || line[i+1] != '=' {
		return 0, 0
	}
	switch line[i] | 0x20 {
	case 'k':
		return 'k', i + 2
	case 'a':
		for _, a := range []struct {
			name string
			is   byte
		}{{"crypto:", 'c'}, {"key-mgmt:", 'm'}} {
			if n := i + 2 + len(a.name); len(line) >= n && bytes.EqualFold(line[i+2:n], []byte(a.name)) {
				return a.is, n
			}
		}
	}
	return 0, 0
}

// method tells whether a text of a=crypto ends in what can be the method of a
// key: a word after the first one, without another colon, as the MKI has.
func method(b []byte) bool {
	i := bytes.LastIndexAny(b, " \t\r\n;")
	return i >= 0 && bytes.IndexByte(b[i:], ':') < 0
}

// inline tells whether a text ends in the method of a key.
func inline(b []byte) bool {
	const method = "inline"
	return len(b) >= len(method) && bytes.EqualFold(b[len(b)-len(method):], []byte(method))
}
