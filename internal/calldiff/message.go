// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package calldiff

import (
	"regexp"
	"strings"
	"sync"
)

// text is a message in its parts. It is read without the SIP parser, which
// refuses what is not valid: that is what somebody could be looking for.
type text struct {
	line    string
	names   []string // of its headers, each one once, in their order
	headers map[string][]string
	body    []string
}

// long are the names of the compact headers.
var long = map[string]string{
	"i": "Call-ID", "f": "From", "t": "To", "v": "Via", "m": "Contact", "l": "Content-Length", "c": "Content-Type", "e": "Content-Encoding", "s": "Subject",
	"k": "Supported", "o": "Event", "r": "Refer-To", "b": "Referred-By", "u": "Allow-Events", "x": "Session-Expires", "a": "Accept-Contact", "j": "Reject-Contact", "d": "Request-Disposition", "y": "Identity",
}

func read(raw string) text {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	head, body, _ := strings.Cut(raw, "\n\n")
	out := text{headers: map[string][]string{}}
	written := map[string]string{} // the name as it was written first
	last := ""
	for i, l := range strings.Split(head, "\n") {
		if i == 0 {
			out.line = l
			continue
		}
		if l != "" && (l[0] == ' ' || l[0] == '\t') && last != "" { // it goes on
			list := out.headers[last]
			list[len(list)-1] = strings.TrimSpace(list[len(list)-1] + " " + strings.TrimSpace(l))
			continue
		}
		name, value, _ := strings.Cut(l, ":")
		if name = strings.TrimSpace(name); long[strings.ToLower(name)] != "" {
			name = long[strings.ToLower(name)]
		}
		id := strings.ToLower(name)
		if written[id] == "" {
			written[id] = canonical(name)
			out.names = append(out.names, written[id])
		}
		last = written[id]
		out.headers[last] = append(out.headers[last], strings.TrimSpace(value))
	}
	if body = strings.TrimSuffix(body, "\n"); body != "" {
		out.body = strings.Split(body, "\n")
	}
	return out
}

// canonical writes a name in one way: neither the case nor the compact form
// of a header is a difference.
func canonical(name string) string {
	switch id := strings.ToLower(name); id {
	case "call-id":
		return "Call-ID"
	case "cseq":
		return "CSeq"
	case "rseq":
		return "RSeq"
	case "rack":
		return "RAck"
	case "www-authenticate":
		return "WWW-Authenticate"
	default:
		words := strings.Split(id, "-")
		for i, w := range words {
			if w != "" {
				words[i] = strings.ToUpper(w[:1]) + w[1:]
			}
		}
		return strings.Join(words, "-")
	}
}

// expression is compiled when it is first used: the package is in the agent
// too, which never compares calls.
func expression(text string) func() *regexp.Regexp {
	return sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(text) })
}

// What each call has of its own (R-11). It is not a difference between two
// calls unless somebody asks.
var (
	tag    = expression(`(?i);\s*tag=[^;,>\s]*`)
	branch = expression(`(?i);\s*branch=[^;,\s]*`)
	number = expression(`^\s*\d+`)
	acked  = expression(`^\s*\d+\s+\d+`)
	digest = expression(`(?i)\b(nonce|cnonce|response|opaque|nc)=("[^"]*"|[^",\s]*)`)

	origin = expression(`^o=(\S*) \S+ \S+`)
	port   = expression(`^(m=\S+ )(?:[1-9]\d*)`) // port 0 refuses the media, and is a difference
	rtcp   = expression(`^a=rtcp:\d+`)
	secret = expression(`inline:\S+`)
)

// shared is the value of a header without what is of its call.
func shared(name, value string) string {
	switch name {
	case "Call-ID", "Date", "Timestamp", "Session-Id", "RSeq", "Content-Length": // the last one follows from the body
		return ""
	case "From", "To":
		return tag().ReplaceAllString(value, "")
	case "Via":
		return branch().ReplaceAllString(value, "")
	case "CSeq":
		return number().ReplaceAllString(value, "")
	case "RAck":
		return acked().ReplaceAllString(value, "")
	case "Authorization", "Proxy-Authorization", "WWW-Authenticate", "Proxy-Authenticate":
		return digest().ReplaceAllString(value, "$1")
	}
	return value
}

// sharedSDP is a line of SDP without what is of its call.
func sharedSDP(l string) string {
	switch kindSDP(l) {
	case "o":
		return origin().ReplaceAllString(l, "o=$1")
	case "m":
		return port().ReplaceAllString(l, "$1")
	case "a=rtcp":
		return rtcp().ReplaceAllString(l, "a=rtcp:")
	case "a=crypto":
		return secret().ReplaceAllString(l, "")
	case "a=ice-ufrag", "a=ice-pwd", "a=ssrc", "a=candidate":
		return ""
	}
	return l
}

func isSDP(body []string) bool { return len(body) > 0 && strings.HasPrefix(body[0], "v=") }

// kindSDP is what a line is about: only lines about the same thing are put
// beside each other.
func kindSDP(l string) string {
	if !strings.HasPrefix(l, "a=") {
		k, _, _ := strings.Cut(l, "=")
		return k
	}
	k, _, _ := strings.Cut(l, ":")
	switch k {
	case "a=rtpmap", "a=fmtp", "a=rtcp-fb": // of a payload type
		k, _, _ = strings.Cut(l, " ")
	}
	return k
}
