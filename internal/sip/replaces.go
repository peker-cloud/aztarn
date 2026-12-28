// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sip

import (
	"bytes"
	"strings"
)

// Replaces names the dialog whose place an INVITE takes (RFC 3891).
type Replaces struct {
	CallID, FromTag, ToTag string
	EarlyOnly              bool
}

// ParseReplaces reads the value of a Replaces header. Its text can have the
// escapes of the URI from which a phone copied it. False when it does not
// name a dialog.
func ParseReplaces(v []byte) (r Replaces, ok bool) {
	id, params, _ := bytes.Cut(unescape(v), []byte(";"))
	r.CallID = string(trimSpace(id))
	for p := range bytes.SplitSeq(params, []byte(";")) {
		name, value, _ := bytes.Cut(p, []byte("="))
		value = trimSpace(value)
		switch strings.ToLower(string(trimSpace(name))) {
		case "from-tag":
			r.FromTag = string(value)
		case "to-tag":
			r.ToTag = string(value)
		case "early-only":
			r.EarlyOnly = true
		}
	}
	return r, r.CallID != "" && r.FromTag != "" && r.ToTag != "" && !strings.ContainsAny(r.CallID, " ,\r\n")
}

// unescape writes %HH as the character that it stands for.
func unescape(v []byte) []byte {
	if bytes.IndexByte(v, '%') < 0 {
		return v
	}
	out := make([]byte, 0, len(v))
	for i := 0; i < len(v); i++ {
		if v[i] == '%' && i+2 < len(v) {
			a, b := hexDigit(v[i+1]), hexDigit(v[i+2])
			if a >= 0 && b >= 0 {
				out = append(out, byte(a<<4|b))
				i += 2
				continue
			}
		}
		out = append(out, v[i])
	}
	return out
}

func hexDigit(c byte) int {
	switch c = lower(c); {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	}
	return -1
}
