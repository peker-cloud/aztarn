// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package quality

import (
	"cmp"
	"encoding/binary"
	"errors"
	"slices"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
)

// Counts of Values. Their numbers are stored: a new one goes last.
const (
	Calls    = iota // all, also those whose start was not observed
	Attempts        // with their initial INVITE, whose result is known
	Answered
	Effective   // answered, or not answered because of the person called
	Redirected  // ended with 3xx
	UserDecided // answered, or refused by the person called: SEER
	Ineffective // 408, 500, 503 and 504
	DurationMS  // of the answered ones
	MediaKnown  // answered, and both directions could be observed
	MediaOneWay
	MediaNone
	PacketsExpected // of the calls with known loss
	PacketsLost
	FindingCalls // with a finding that was not suppressed
	numCounts
)

// Code is how many attempts without an answer ended with a status.
type Code struct {
	Status int // 0: none
	N      int64
}

// Found is how many calls have a finding of a rule.
type Found struct {
	Rule       string
	Severity   writeq.Severity
	Suppressed bool
	N          int64
}

// Concurrency has the calls in progress during a time.
type Concurrency struct {
	Max        int64
	Sum        int64 // calls × milliseconds
	Observed   int64 // milliseconds
	FindingMax int64 // of the calls with a finding so far
	FindingSum int64
}

// Values are what a row counts: of a minute or a quarter of an hour, for one
// combination of node, trunk and destination. The value of a time is the sum
// of its rows.
type Values struct {
	Counts   [numCounts]int64
	Setup    Distribution // of the answered calls
	Failed   Distribution // setup time of the others
	Jitter   Distribution
	Loss     Distribution
	MOS      Distribution
	Codes    []Code
	Findings []Found
	Concurrency
}

func compareCodes(a, b Code) int { return a.Status - b.Status }

func compareFound(a, b Found) int {
	return cmp.Or(cmp.Compare(a.Rule, b.Rule), cmp.Compare(a.Severity, b.Severity), cmp.Compare(flag(a.Suppressed), flag(b.Suppressed)))
}

func flag(b bool) int {
	if b {
		return 1
	}
	return 0
}

// count adds x to an ordered list without empty elements.
func count[T any](list *[]T, x T, compare func(a, b T) int, n func(*T) *int64) {
	i, ok := slices.BinarySearchFunc(*list, x, compare)
	switch {
	case !ok && *n(&x) != 0:
		*list = slices.Insert(*list, i, x)
	case ok:
		if *n(&(*list)[i]) += *n(&x); *n(&(*list)[i]) == 0 {
			*list = slices.Delete(*list, i, i+1)
		}
	}
}

func (v *Values) code(c Code) { count(&v.Codes, c, compareCodes, func(c *Code) *int64 { return &c.N }) }

func (v *Values) found(f Found) {
	count(&v.Findings, f, compareFound, func(f *Found) *int64 { return &f.N })
}

func (v *Values) distributions() [5]*Distribution {
	return [...]*Distribution{&v.Setup, &v.Failed, &v.Jitter, &v.Loss, &v.MOS}
}

var scales = [...]*Scale{SetupScale, SetupScale, JitterScale, LossScale, MOSScale}

// Add adds other values of the same combination: of another time, or a
// difference. Of the most calls at once it keeps the largest.
func (v *Values) Add(o *Values) {
	v.calls(o, 1)
	c := &v.Concurrency
	c.Max, c.FindingMax = max(c.Max, o.Max), max(c.FindingMax, o.FindingMax)
	c.Sum += o.Sum
	c.Observed += o.Observed
	c.FindingSum += o.FindingSum
}

// Without takes the calls of o away, and leaves the concurrency as it is.
func (v *Values) Without(o *Values) { v.calls(o, -1) }

func (v *Values) calls(o *Values, times int64) {
	for i, n := range o.Counts {
		v.Counts[i] += times * n
	}
	mine, other := v.distributions(), o.distributions()
	for i := range mine {
		mine[i].Add(*other[i], times)
	}
	for _, c := range o.Codes {
		c.N *= times
		v.code(c)
	}
	for _, f := range o.Findings {
		f.N *= times
		v.found(f)
	}
}

// HasCalls tells whether anything but the concurrency is not zero.
func (v *Values) HasCalls() bool {
	if v.Counts != [numCounts]int64{} || len(v.Codes) > 0 || len(v.Findings) > 0 {
		return true
	}
	for _, d := range v.distributions() {
		if len(*d) > 0 {
			return true
		}
	}
	return false
}

// Empty tells whether there is nothing to store.
func (v *Values) Empty() bool { return !v.HasCalls() && v.Concurrency == Concurrency{} }

// blockVersion is the first byte of an encoded block.
const blockVersion = 1

// Parts of a block, in this order. Each one is there only when it has
// something.
const (
	partCounts = iota + 1
	partDistributions
	partCodes         = partDistributions + 5
	partFindings      = partCodes + 1
	partConcurrency   = partFindings + 1
	maxRuleName       = 64
	maxListedFindings = 1 << 12
)

// ErrBlock: a block that this version cannot read.
var ErrBlock = errors.New("quality: block not valid, or of a newer version")

// Encode returns the block of the column "values".
func (v *Values) Encode() []byte {
	b := append(make([]byte, 0, 64), blockVersion)
	pairs := func(part byte, n int, each func(i int) (key uint64, n int64)) {
		if n == 0 {
			return
		}
		b = append(b, part)
		b = binary.AppendUvarint(b, uint64(n))
		for i := range n {
			k, x := each(i)
			b = binary.AppendVarint(binary.AppendUvarint(b, k), x)
		}
	}
	numbers := func(part byte, list []int64) {
		var at []int
		for i, n := range list {
			if n != 0 {
				at = append(at, i)
			}
		}
		pairs(part, len(at), func(i int) (uint64, int64) { return uint64(at[i]), list[at[i]] })
	}
	numbers(partCounts, v.Counts[:])
	for i, d := range v.distributions() {
		pairs(partDistributions+byte(i), len(*d), func(i int) (uint64, int64) { return uint64((*d)[i].At), (*d)[i].N })
	}
	pairs(partCodes, len(v.Codes), func(i int) (uint64, int64) { return uint64(v.Codes[i].Status), v.Codes[i].N })
	if len(v.Findings) > 0 {
		b = binary.AppendUvarint(append(b, partFindings), uint64(len(v.Findings)))
		for _, f := range v.Findings {
			b = append(binary.AppendUvarint(b, uint64(len(f.Rule))), f.Rule...)
			b = binary.AppendUvarint(b, uint64(f.Severity)<<1|uint64(flag(f.Suppressed)))
			b = binary.AppendVarint(b, f.N)
		}
	}
	c := &v.Concurrency
	numbers(partConcurrency, []int64{c.Max, c.Sum, c.Observed, c.FindingMax, c.FindingSum})
	return b
}

// reader takes a block apart. After an error everything it returns is zero.
type reader struct {
	b      []byte
	failed bool
}

func (r *reader) fail() { r.b, r.failed = nil, true }

func (r *reader) uvarint(limit uint64) uint64 {
	x, n := binary.Uvarint(r.b)
	if n <= 0 || x >= limit {
		r.fail()
		return 0
	}
	r.b = r.b[n:]
	return x
}

func (r *reader) varint() int64 {
	x, n := binary.Varint(r.b)
	if n <= 0 {
		r.fail()
		return 0
	}
	r.b = r.b[n:]
	return x
}

func (r *reader) text(limit uint64) string {
	n := r.uvarint(limit)
	if n > uint64(len(r.b)) {
		r.fail()
		return ""
	}
	s := string(r.b[:n])
	r.b = r.b[n:]
	return s
}

// pairs reads a list whose keys grow and are under limit.
func (r *reader) pairs(limit uint64, each func(key int, n int64)) {
	r.list(limit, r.uvarint(limit+1), each)
}

func (r *reader) bins(limit uint64) Distribution {
	n := r.uvarint(limit + 1)
	if n == 0 || r.failed {
		return nil
	}
	d := make(Distribution, 0, min(n, uint64(len(r.b)/2))) // a pair has at least two bytes
	r.list(limit, n, func(k int, n int64) { d = append(d, Bin{k, n}) })
	return d
}

func (r *reader) list(limit, n uint64, each func(key int, n int64)) {
	last := -1
	for range n {
		k, n := int(r.uvarint(limit)), r.varint()
		if k <= last || n == 0 {
			r.fail()
		}
		if r.failed {
			return
		}
		last = k
		each(k, n)
	}
}

// Decode reads a block.
func Decode(b []byte) (*Values, error) {
	if len(b) == 0 || b[0] != blockVersion {
		return nil, ErrBlock
	}
	v, r := &Values{}, &reader{b: b[1:]}
	for last := byte(0); len(r.b) > 0; {
		part := r.b[0]
		if r.b = r.b[1:]; part <= last {
			return nil, ErrBlock
		}
		last = part
		switch {
		case part == partCounts:
			r.pairs(numCounts, func(k int, n int64) { v.Counts[k] = n })
		case part < partCodes:
			i := part - partDistributions
			*v.distributions()[i] = r.bins(uint64(scales[i].Len()))
		case part == partCodes:
			r.pairs(700, func(k int, n int64) { v.Codes = append(v.Codes, Code{k, n}) })
		case part == partFindings:
			for range r.uvarint(maxListedFindings) {
				f := Found{Rule: r.text(maxRuleName + 1)}
				x := r.uvarint(1 << 8)
				f.Severity, f.Suppressed, f.N = writeq.Severity(x>>1), x&1 == 1, r.varint()
				if n := len(v.Findings); f.N == 0 || n > 0 && compareFound(v.Findings[n-1], f) >= 0 {
					r.fail()
				}
				if r.failed {
					break
				}
				v.Findings = append(v.Findings, f)
			}
		case part == partConcurrency:
			c := &v.Concurrency
			fields := [...]*int64{&c.Max, &c.Sum, &c.Observed, &c.FindingMax, &c.FindingSum}
			r.pairs(uint64(len(fields)), func(k int, n int64) { *fields[k] = n })
		default:
			return nil, ErrBlock
		}
		if r.failed {
			return nil, ErrBlock
		}
	}
	return v, nil
}
