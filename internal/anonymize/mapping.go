// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package anonymize

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Kind is the kind of an identifier (data-model.md Anonymization
// mapping.kind).
type Kind string

// Identifier kinds.
const (
	KindIPv4   Kind = "ipv4"
	KindIPv6   Kind = "ipv6"
	KindDomain Kind = "domain"
	KindUser   Kind = "user"
	KindNumber Kind = "number"
	KindToken  Kind = "token" // tag, Call-ID, branch, nonce, digest response
)

// Kinds lists every kind in report order.
var Kinds = []Kind{KindIPv4, KindIPv6, KindDomain, KindUser, KindNumber, KindToken}

// MaxIPv4 is the number of host addresses in the three RFC 5737 ranges.
const MaxIPv4 = 3 * 254

var ipv4Pools = [3][3]byte{{192, 0, 2}, {198, 51, 100}, {203, 0, 113}}

// Domain styles: SIP domains (a URI with a user part), hosts, other names.
const (
	styleHost  = "com"
	styleSIP   = "org"
	styleOther = "net"
)

// Entry is one original → synthetic pair (data-model.md Anonymization
// mapping).
type Entry struct {
	Kind      Kind   `yaml:"kind"`
	Original  string `yaml:"original"`
	Synthetic string `yaml:"synthetic"`
	FirstSeen int    `yaml:"first_seen"` // packet index of the first capture it was seen in; -1 for --identifiers
}

// Mapping is the one-to-one table of one anonymization run, optionally
// continued from an earlier run.
type Mapping struct {
	Seed    string  `yaml:"seed"` // hex; tokens are derived from it
	Entries []Entry `yaml:"entries"`

	index   map[string]int  // key → entry
	used    map[string]bool // synthetic values (lowercase)
	pending []pendingEntry  // observed, not yet allocated
	pendIdx map[string]int  // key → pending
	counter map[string]int  // allocator counters
	forced  map[string]bool // keys from --identifiers: literal pass whatever their length
	seen    map[string]bool // keys observed in this run
	maxIPv4 int
}

type pendingEntry struct {
	kind  Kind
	text  string
	style string
	first int
}

// NewMapping returns an empty mapping with a random seed.
func NewMapping() *Mapping {
	var seed [16]byte
	_, _ = rand.Read(seed[:])
	m := &Mapping{Seed: hex.EncodeToString(seed[:])}
	m.init()
	return m
}

func (m *Mapping) init() {
	m.index = map[string]int{}
	m.used = map[string]bool{}
	m.pendIdx = map[string]int{}
	m.counter = map[string]int{}
	m.forced = map[string]bool{}
	m.seen = map[string]bool{}
	m.maxIPv4 = MaxIPv4
	for i, e := range m.Entries {
		m.index[key(e.Kind, e.Original)] = i
		m.used[strings.ToLower(e.Synthetic)] = true
	}
}

// LoadMapping reads a mapping written by an earlier run (--mapping-in).
func LoadMapping(path string) (*Mapping, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var m Mapping
	if err := yaml.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("mapping %s: %w", path, err)
	}
	if _, err := hex.DecodeString(m.Seed); err != nil || m.Seed == "" {
		return nil, fmt.Errorf("mapping %s: invalid seed", path)
	}
	m.init()
	return &m, nil
}

// Save writes the mapping to path, refusing a path inside a git working
// tree (AZ-2122): the file links synthetic values to real ones.
func (m *Mapping) Save(path string) error {
	if repo := GitWorkingTree(path); repo != "" {
		return errcode.New(errcode.AnonMappingInRepo, repo)
	}
	b, err := yaml.Marshal(m)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

// GitWorkingTree returns the root of the git working tree that contains
// path (which need not exist yet), or "".
func GitWorkingTree(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	for dir := filepath.Dir(abs); ; dir = filepath.Dir(dir) {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		if filepath.Dir(dir) == dir {
			return ""
		}
	}
}

// key normalizes an original for lookups: addresses in canonical form,
// everything else in lower case (SIP hosts and tokens compare
// case-insensitively).
func key(k Kind, s string) string {
	if k == KindIPv4 || k == KindIPv6 {
		if a, err := netip.ParseAddr(s); err == nil {
			return a.Unmap().String()
		}
	}
	return strings.ToLower(s)
}

// excludedIP reports addresses that identify nobody and carry meaning
// (0.0.0.0 in SDP is hold): unspecified and loopback.
func excludedIP(a netip.Addr) bool {
	return !a.IsValid() || a.IsUnspecified() || a.IsLoopback()
}

// observe records an original seen at packet index first. Allocation
// happens in Allocate, once every original is known, so that no synthetic
// value equals an original.
func (m *Mapping) observe(k Kind, text, style string, first int) {
	if text == "" {
		return
	}
	if k == KindIPv4 || k == KindIPv6 {
		a, err := netip.ParseAddr(text)
		if err != nil || excludedIP(a) {
			return
		}
	}
	kk := key(k, text)
	m.seen[kk] = true
	if _, ok := m.index[kk]; ok {
		return
	}
	if _, ok := m.pendIdx[kk]; ok {
		return
	}
	m.pendIdx[kk] = len(m.pending)
	m.pending = append(m.pending, pendingEntry{kind: k, text: text, style: style, first: first})
}

// Lookup returns the synthetic value of an original, if mapped.
func (m *Mapping) Lookup(k Kind, text string) (string, bool) {
	i, ok := m.index[key(k, text)]
	if !ok {
		return "", false
	}
	return m.Entries[i].Synthetic, true
}

// Allocate assigns synthetic values to the observed originals in order of
// first appearance.
func (m *Mapping) Allocate() error {
	originals := map[string]bool{}
	for k := range m.index {
		originals[k] = true
	}
	for k := range m.pendIdx {
		originals[k] = true
	}
	ipv4 := 0
	for _, e := range m.Entries {
		if e.Kind == KindIPv4 && m.seen[key(e.Kind, e.Original)] {
			ipv4++
		}
	}
	for _, p := range m.pending {
		if p.kind == KindIPv4 {
			ipv4++
		}
	}
	if ipv4 > m.maxIPv4 {
		return errcode.New(errcode.AnonIPv4PoolExhausted, m.maxIPv4)
	}
	for _, p := range m.pending {
		syn, err := m.next(p, originals)
		if err != nil {
			return err
		}
		m.used[strings.ToLower(syn)] = true
		m.index[key(p.kind, p.text)] = len(m.Entries)
		m.Entries = append(m.Entries, Entry{Kind: p.kind, Original: p.text, Synthetic: syn, FirstSeen: p.first})
	}
	m.pending, m.pendIdx = nil, map[string]int{}
	return nil
}

// next returns the next free synthetic value for p.
func (m *Mapping) next(p pendingEntry, originals map[string]bool) (string, error) {
	free := func(s string) bool { return !m.used[strings.ToLower(s)] && !originals[strings.ToLower(s)] }
	for range 1 << 20 {
		var s string
		switch p.kind {
		case KindIPv4:
			i := m.counter["ipv4"]
			if i >= MaxIPv4 {
				return "", errcode.New(errcode.AnonIPv4PoolExhausted, m.maxIPv4)
			}
			m.counter["ipv4"]++
			pool := ipv4Pools[i/254]
			s = netip.AddrFrom4([4]byte{pool[0], pool[1], pool[2], byte(i%254 + 1)}).String()
		case KindIPv6:
			m.counter["ipv6"]++
			var b [16]byte
			b[0], b[1], b[2], b[3] = 0x20, 0x01, 0x0d, 0xb8
			binary.BigEndian.PutUint64(b[8:], uint64(m.counter["ipv6"]))
			s = netip.AddrFrom16(b).String()
		case KindDomain:
			m.counter["domain"]++
			style := p.style
			if style == "" {
				style = styleHost
			}
			s = fmt.Sprintf("h%d.example.%s", m.counter["domain"], style)
		case KindUser:
			m.counter["user"]++
			s = "user" + strconv.Itoa(m.counter["user"])
		case KindNumber:
			m.counter["number"]++
			s = fictitiousNumber(p.text, m.counter["number"])
		case KindToken:
			m.counter["token"]++
			s = m.token(len(p.text), m.counter["token"])
		default:
			return "", fmt.Errorf("anonymize: unknown kind %q", p.kind)
		}
		if free(s) {
			return s, nil
		}
	}
	return "", fmt.Errorf("anonymize: no free synthetic value for kind %s", p.kind)
}

// fictitiousNumber keeps a leading + and the digit count: 555 followed by
// a zero-padded counter.
func fictitiousNumber(orig string, n int) string {
	digits := 0
	for _, r := range orig {
		if r >= '0' && r <= '9' {
			digits++
		}
	}
	plus := ""
	if strings.HasPrefix(strings.TrimSpace(orig), "+") {
		plus = "+"
	}
	width := max(digits-3, 1)
	c := strconv.Itoa(n)
	if len(c) < width {
		c = strings.Repeat("0", width-len(c)) + c
	}
	return plus + "555" + c
}

// token derives the n-th token of the given length from the seed: hex of
// SHA-256(seed || n), extended block by block.
func (m *Mapping) token(length, n int) string {
	seed, _ := hex.DecodeString(m.Seed)
	var out strings.Builder
	for block := 0; out.Len() < length; block++ {
		h := sha256.New()
		h.Write(seed)
		fmt.Fprintf(h, "token/%d/%d", n, block)
		out.WriteString(hex.EncodeToString(h.Sum(nil)))
	}
	return out.String()[:length]
}

// CountsSeen returns, per kind, the number of mapped originals seen in
// this run.
func (m *Mapping) CountsSeen() map[Kind]int {
	out := map[Kind]int{}
	for _, e := range m.Entries {
		if m.seen[key(e.Kind, e.Original)] {
			out[e.Kind]++
		}
	}
	return out
}
