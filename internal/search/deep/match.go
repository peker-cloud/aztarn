// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package deep

import (
	"bytes"
	"regexp"
	"regexp/syntax"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// MaxText is the longest text or expression, in bytes.
const MaxText = 500

// Look is what to look for in a message. Every condition must hold in the
// same one.
type Look struct {
	Text          string
	Regex         bool // Text is an expression in the syntax of Go
	CaseSensitive bool
	// Header limits the message to those with this header, and the text to
	// its content.
	Header string
	Method string // of a request, or of the CSeq of an answer
	Code   int    // of an answer; 0 for any message
	// Headers are the header: conditions of the query.
	Headers []HeaderText
}

// HeaderText is a header that a message must have, with a text inside it
// unless Text is empty.
type HeaderText struct{ Name, Text string }

// matcher finds messages. Its quick test looks into a block before it is
// decoded, for bytes that every match has (research R-13).
type matcher struct {
	look    Look
	text    *finder // nil without a text
	headers []headerFinder
	quick   []literals // a block must have one of each
	slow    bool
}

type headerFinder struct {
	name string // canonical
	text *finder
}

// newMatcher returns a *syntax.Error for an expression that is not valid.
func newMatcher(l Look) (*matcher, error) {
	m := &matcher{look: l}
	inHeader := l.Header != ""
	if l.Text != "" {
		f, lits, err := newFinder(l.Text, l.Regex, l.CaseSensitive, inHeader)
		if err != nil {
			return nil, err
		}
		m.text = f
		m.need(lits)
	}
	if inHeader {
		m.needName(l.Header)
	}
	for _, h := range l.Headers {
		x := headerFinder{name: canonical([]byte(h.Name))}
		if h.Text != "" {
			f, lits, err := newFinder(h.Text, false, false, true)
			if err != nil {
				return nil, err
			}
			x.text = f
			m.need(lits)
		}
		m.headers = append(m.headers, x)
		m.needName(h.Name)
	}
	m.slow = !slices.ContainsFunc(m.quick, func(l literals) bool { return l.shortest() >= quickBytes })
	if l.Code != 0 {
		m.need(literals{newLiteral("SIP/2.0 "+strconv.Itoa(l.Code), false)})
	}
	// The longest is the least frequent, as a rule.
	slices.SortStableFunc(m.quick, func(a, b literals) int { return b.shortest() - a.shortest() })
	return m, nil
}

// quickBytes is how long a text must be so that few blocks have it.
const quickBytes = 3

func (m *matcher) need(l literals) {
	if len(l) > 0 {
		m.quick = append(m.quick, l)
	}
}

// needName adds the name of a header without a compact form.
func (m *matcher) needName(name string) {
	c := canonical([]byte(name))
	if _, compact := compactOf[c]; !compact {
		m.need(literals{newLiteral(name, true)})
	}
}

// possible is the quick test: false when no message of the block matches.
func (m *matcher) possible(block []byte) bool {
	for _, l := range m.quick {
		if !l.in(block) {
			return false
		}
	}
	return true
}

// message tells whether a message matches, and where: at the text, or at the
// header when there is none.
func (m *matcher) message(method string, code int, raw []byte) (at, length int, ok bool) {
	if m.look.Method != "" && !strings.EqualFold(m.look.Method, method) || m.look.Code != 0 && m.look.Code != code {
		return 0, 0, false
	}
	for i := range m.headers {
		a, n, found := findHeader(raw, m.headers[i].name, m.headers[i].text)
		if !found {
			return 0, 0, false
		}
		if i == 0 {
			at, length = a, n
		}
	}
	switch {
	case m.look.Header != "":
		return findHeader(raw, canonical([]byte(m.look.Header)), m.text)
	case m.text != nil:
		if at, length = m.text.find(raw); at < 0 {
			return 0, 0, false
		}
	}
	return at, length, true
}

// finder finds a text or an expression.
type finder struct {
	plain *literal // nil: only re finds it
	quick literals
	re    *regexp.Regexp
}

// newFinder also returns the bytes of which every message with a match has
// one, whole. unfolded: it is looked for in the content of a header, whose
// line breaks become spaces, so a literal ends at white space.
func newFinder(text string, regex, caseSensitive, unfolded bool) (*finder, literals, error) {
	f := &finder{}
	if regex {
		flags := syntax.Perl
		if !caseSensitive {
			flags |= syntax.FoldCase
		}
		tree, err := syntax.Parse(text, flags)
		if err != nil {
			return nil, nil, err
		}
		prefix := ""
		if !caseSensitive {
			prefix = "(?i)"
		}
		if f.re, err = regexp.Compile(prefix + text); err != nil {
			return nil, nil, err
		}
		f.quick = required(tree, false)
		if unfolded {
			return f, required(tree, true), nil
		}
		return f, f.quick, nil
	}
	quoted := regexp.QuoteMeta(text)
	if !caseSensitive {
		quoted = "(?i)" + quoted
	}
	var err error
	if f.re, err = regexp.Compile(quoted); err != nil {
		return nil, nil, err
	}
	runes := []rune(text)
	if l := longest(runes, !caseSensitive, false); l != nil {
		f.quick = literals{l}
		if len(l.text) == len(text) {
			f.plain = l
		}
	}
	if unfolded {
		if l := longest(runes, !caseSensitive, true); l != nil {
			return f, literals{l}, nil
		}
		return f, nil, nil
	}
	return f, f.quick, nil
}

// find returns the first match, or -1.
func (f *finder) find(b []byte) (at, length int) {
	switch {
	case f.plain != nil && (!f.plain.folds || !special(b)):
		return f.plain.index(b), len(f.plain.text)
	case len(f.quick) > 0 && !f.quick.in(b):
		return -1, 0
	}
	if x := f.re.FindIndex(b); x != nil {
		return x[0], x[1] - x[0]
	}
	return -1, 0
}

// literal is a text that is found without an expression.
type literal struct {
	text []byte // in lower case when fold is set, and then only ASCII
	fold bool
	// folds: a letter outside ASCII is the same as one of its own when the
	// case is ignored.
	folds bool
	rare  int // position of its least frequent byte
}

func newLiteral(s string, fold bool) *literal {
	l := &literal{text: []byte(s), fold: fold}
	if fold {
		for i, c := range l.text {
			l.text[i] = lower(c)
		}
		l.folds = bytes.ContainsAny(l.text, "ks")
	}
	best := -1
	for i, c := range l.text {
		// Bytes that are not listed are the least frequent.
		n := strings.IndexByte(frequent, c)
		if n < 0 {
			n = len(frequent)
		}
		if n > best {
			best, l.rare = n, i
		}
	}
	return l
}

// frequent are the bytes of SIP messages, about the most frequent first.
const frequent = "10 23456789.:\r\n;=-/@<>\"etaisnroplcmdhuvbgfwykxqzj,"

func lower(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

// index returns where the text begins, or -1.
func (l *literal) index(b []byte) int {
	if !l.fold {
		return bytes.Index(b, l.text)
	}
	c := l.text[l.rare]
	upper := c
	if c >= 'a' && c <= 'z' {
		upper = c - 'a' + 'A'
	}
	next := func(from int, c byte) int {
		if from < len(b) {
			if i := bytes.IndexByte(b[from:], c); i >= 0 {
				return from + i
			}
		}
		return len(b)
	}
	last := len(b) - (len(l.text) - l.rare) // where the rare byte can be at most
	low, up := next(l.rare, c), len(b)
	if upper != c {
		up = next(l.rare, upper)
	}
	for {
		at := min(low, up)
		if at > last {
			return -1
		}
		if start := at - l.rare; l.equal(b[start : start+len(l.text)]) {
			return start
		}
		if at == low {
			low = next(at+1, c)
		} else {
			up = next(at+1, upper)
		}
	}
}

func (l *literal) equal(b []byte) bool {
	for i, c := range l.text {
		if lower(b[i]) != c {
			return false
		}
	}
	return true
}

// literals are texts of which one must be there.
type literals []*literal

func (l literals) shortest() int {
	n := 0
	for i, x := range l {
		if i == 0 || len(x.text) < n {
			n = len(x.text)
		}
	}
	return n
}

func (l literals) in(b []byte) bool {
	for _, x := range l {
		if x.index(b) >= 0 {
			return true
		}
	}
	return slices.ContainsFunc(l, func(x *literal) bool { return x.folds }) && special(b)
}

// special tells whether b has one of the two letters outside ASCII that are
// the same as k and s when the case is ignored.
func special(b []byte) bool {
	return bytes.Contains(b, []byte("\u212a")) || bytes.Contains(b, []byte("\u017f"))
}

// maxBranches bounds the literals of an expression with alternatives.
const maxBranches = 16

// required returns texts of which every match of an expression has one; none
// when there is no such text.
func required(re *syntax.Regexp, unfolded bool) literals {
	switch re.Op {
	case syntax.OpLiteral:
		if l := longest(re.Rune, re.Flags&syntax.FoldCase != 0, unfolded); l != nil {
			return literals{l}
		}
	case syntax.OpCapture, syntax.OpPlus:
		return required(re.Sub[0], unfolded)
	case syntax.OpRepeat:
		if re.Min > 0 {
			return required(re.Sub[0], unfolded)
		}
	case syntax.OpConcat:
		var best literals
		for _, s := range re.Sub {
			if l := required(s, unfolded); l.shortest() > best.shortest() {
				best = l
			}
		}
		return best
	case syntax.OpAlternate:
		var all literals
		for _, s := range re.Sub {
			l := required(s, unfolded)
			if len(l) == 0 || len(all)+len(l) > maxBranches {
				return nil
			}
			all = append(all, l...)
		}
		return all
	}
	return nil
}

// longest returns the longest part of a text that is in every match as these
// bytes. Letters outside ASCII have several forms when the case is ignored,
// and U+FFFD also stands for a byte that is not UTF-8.
func longest(text []rune, fold, unfolded bool) *literal {
	var best, now []byte
	for _, r := range text {
		if r == utf8.RuneError || fold && r >= utf8.RuneSelf || unfolded && (r == ' ' || r == '\t' || r == '\r' || r == '\n') {
			now = nil
			continue
		}
		if now = utf8.AppendRune(now, r); len(now) > len(best) {
			best = now
		}
	}
	if len(best) == 0 {
		return nil
	}
	return newLiteral(string(best), fold)
}

// compactOf has the headers with a compact form (IANA, SIP parameters).
var compactOf = map[string]byte{
	"accept-contact": 'a', "allow-events": 'u', "call-id": 'i', "contact": 'm', "content-encoding": 'e', "content-length": 'l', "content-type": 'c',
	"event": 'o', "from": 'f', "identity": 'y', "refer-to": 'r', "referred-by": 'b', "reject-contact": 'j', "request-disposition": 'd',
	"session-expires": 'x', "subject": 's', "supported": 'k', "to": 't', "via": 'v',
}

var longOf = func() (out [256]string) {
	for name, c := range compactOf {
		out[c] = name
	}
	return out
}()

// canonical is the long name of a header in lower case.
func canonical(name []byte) string {
	if len(name) == 1 {
		if long := longOf[lower(name[0])]; long != "" {
			return long
		}
	}
	return strings.ToLower(string(name))
}

// named tells whether a header has this canonical name.
func named(name []byte, want string) bool {
	if len(name) == 1 && longOf[lower(name[0])] != "" {
		return longOf[lower(name[0])] == want
	}
	return len(name) == len(want) && bytes.EqualFold(name, []byte(want))
}

// findHeader looks into every header of a name for a text; without one the
// header is enough.
func findHeader(raw []byte, name string, text *finder) (at, length int, ok bool) {
	eachHeader(raw, func(h header) bool {
		if !named(bytes.TrimRight(raw[h.start:h.colon], " \t"), name) {
			return true
		}
		if text == nil {
			at, length, ok = h.start, h.end-h.start, true
			return false
		}
		content := raw[h.colon+1 : h.end]
		if bytes.IndexByte(content, '\n') < 0 {
			if a, n := text.find(content); a >= 0 {
				at, length, ok = h.colon+1+a, n, true
			}
			return !ok
		}
		one, where := unfold(content)
		if a, n := text.find(one); a >= 0 {
			from, to := where[a], where[a+n]
			at, length, ok = h.colon+1+from, to-from, true
		}
		return !ok
	})
	return at, length, ok
}

// header is one header of a message: where it begins, its colon, and the end
// of its last line.
type header struct{ start, colon, end int }

// eachHeader calls fn for the headers of a message until it returns false. A
// line without a colon is not a header. The names have no white space at
// their end.
//
//aztarn:parser
func eachHeader(raw []byte, fn func(header) bool) {
	line := func(from int) (end, next int) {
		i := bytes.IndexByte(raw[from:], '\n')
		if i < 0 {
			return len(raw), len(raw)
		}
		end, next = from+i, from+i+1
		if end > from && raw[end-1] == '\r' {
			end--
		}
		return end, next
	}
	at := 0
	for at < len(raw) && (raw[at] == '\r' || raw[at] == '\n') {
		at++
	}
	_, at = line(at) // of the request or the status
	for at < len(raw) {
		end, next := line(at)
		if end == at {
			return // the body follows
		}
		for next < len(raw) && (raw[next] == ' ' || raw[next] == '\t') {
			end, next = line(next)
		}
		if i := bytes.IndexByte(raw[at:end], ':'); i > 0 {
			colon := at + i
			name := bytes.TrimRight(raw[at:colon], " \t")
			if len(name) > 0 && !fn(header{at, colon, end}) {
				return
			}
		}
		at = next
	}
}

// unfold joins the lines of a header: a line break with the white space
// around it is one space. where has the position of each byte, and one more
// for the end.
func unfold(b []byte) (one []byte, where []int) {
	one, where = make([]byte, 0, len(b)), make([]int, 0, len(b)+1)
	for i := 0; i < len(b); {
		if b[i] == '\n' || b[i] == '\r' && i+1 < len(b) && b[i+1] == '\n' {
			for len(one) > 0 && (one[len(one)-1] == ' ' || one[len(one)-1] == '\t') {
				one, where = one[:len(one)-1], where[:len(where)-1]
			}
			one, where = append(one, ' '), append(where, i)
			for i < len(b) && (b[i] == '\r' || b[i] == '\n' || b[i] == ' ' || b[i] == '\t') {
				i++
			}
			continue
		}
		one, where = append(one, b[i]), append(where, i)
		i++
	}
	return one, append(where, len(b))
}

// Excerpt is how much raw SIP a match keeps, in bytes.
const Excerpt = 256

// excerpt returns the text around a match. A character that does not fit
// whole is left out.
func excerpt(raw []byte, at, length int) []byte {
	from := max(at-max(Excerpt-length, 0)/2, 0)
	to := min(from+Excerpt, len(raw))
	from = max(to-Excerpt, 0)
	for i := 0; i < utf8.UTFMax-1 && from > 0 && from < at && !utf8.RuneStart(raw[from]); i++ {
		from++
	}
	for i := to - 1; to < len(raw) && i >= from && i >= to-utf8.UTFMax; i-- {
		if utf8.RuneStart(raw[i]) {
			if !utf8.FullRune(raw[i:to]) {
				to = i
			}
			break
		}
	}
	return raw[from:to]
}
