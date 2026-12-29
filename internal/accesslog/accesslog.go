// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accesslog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/chain"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Bounds of the files (research R-21).
const (
	Dir          = "access"
	FileMax      = 16 << 20
	MaxAddresses = 10_000 // whose failures are counted apart

	filePrefix = "access-"
	fileSuffix = ".jsonl"
	dayFormat  = "2006-01-02"
	longest    = 1 << 20 // line that Verify reads

	syncEvery  = time.Second
	sumFor     = time.Minute // failures of an address in one record
	cleanEvery = time.Hour
)

// Action is what was done (data-model.md Access record).
type Action string

// Actions.
const (
	Search             Action = "search"
	DeepSearchCreate   Action = "deep_search.create"
	DeepSearchCancel   Action = "deep_search.cancel"
	DeepSearchMatches  Action = "deep_search.read_matches"
	CallReadRaw        Action = "call.read_raw"
	CallOpen           Action = "call.open" // without its captured text (008)
	LiveSearch         Action = "live.search"
	LiveSubscribe      Action = "live.subscribe"
	LiveEnd            Action = "live.end"
	TransactionsSearch Action = "transactions.search"
	AccessDenied       Action = "access.denied"
	SessionBegin       Action = "session.begin"
	SessionEnd         Action = "session.end"
	FindingAcknowledge Action = "finding.acknowledge"
	FindingUndo        Action = "finding.undo"
	CorrelationPairs   Action = "correlation.pairs"
	AuditSearch        Action = "audit.search" // 008
	SSOTest            Action = "sso.test"
	AlertView          Action = "alert.view" // 009
	RecordsExpired     Action = "records.expired"
)

// Result is how it ended.
type Result string

// Results.
const (
	OK      Result = "ok"
	Partial Result = "partial"
	Refused Result = "refused"
	Failed  Result = "error"
)

// Who is the identity: never a part of what was presented to prove it.
type Who struct {
	Kind access.Kind `json:"kind"`
	ID   string      `json:"id"`
	Name string      `json:"name"`
	// Token is the ID of the token through which a person acted (008).
	Token string `json:"token,omitempty"`
}

// WhoIs returns the Who of an identity, nil for nobody.
func WhoIs(i *access.Identity) *Who {
	if i == nil {
		return nil
	}
	if i.Owner != nil {
		return &Who{Kind: access.KindUser, ID: i.Owner.ID, Name: i.Owner.Name, Token: i.ID}
	}
	return &Who{Kind: i.Kind, ID: i.ID, Name: i.Name}
}

// Object is what was searched or read. Only what applies is present.
type Object struct {
	Query *string    `json:"query,omitempty"`
	Saved string     `json:"saved,omitempty"` // ID of the saved search that was run
	From  *time.Time `json:"from,omitempty"`
	To    *time.Time `json:"to,omitempty"`
	// Text and Header are what a deep search looks for.
	Text   string `json:"text,omitempty"`
	Header string `json:"header,omitempty"`
	Call   string `json:"call,omitempty"`
	Alert  string `json:"alert,omitempty"` // ID (009)
	// Rule of a finding, and what else the list of findings was asked for (006).
	Rule  string `json:"rule,omitempty"`
	State string `json:"state,omitempty"`
	// Method of the links that were listed (007), or of a sign-in (008).
	Method   string `json:"method,omitempty"`
	Severity string `json:"severity,omitempty"`
	Job      string `json:"job,omitempty"`
	// Transaction is the UUID of a request outside calls.
	Transaction string `json:"transaction,omitempty"`
	// Session is the kind of a session, and Reason why it ended (005).
	Session string `json:"session,omitempty"`
	// Pairs is how many pairs of Call-IDs were sent, never which (007).
	Pairs  int    `json:"pairs,omitempty"`
	Reason string `json:"reason,omitempty"`
	// Provider confirmed who signed in, with the Groups that it gave, MaxGroups
	// at most, and the Roles that came from them (008).
	Provider string   `json:"provider,omitempty"`
	Groups   []string `json:"groups,omitempty"`
	Roles    []string `json:"roles,omitempty"`
	// LastHash is that of the last record deleted, between From and To (008).
	LastHash string `json:"last_sha256,omitempty"`
}

// MaxGroups is how many groups of a person a record has.
const MaxGroups = 50

// Record is data-model.md Access record.
type Record struct {
	At     time.Time  `json:"at"`
	ID     string     `json:"id,omitempty"` // of the request
	Who    *Who       `json:"who,omitempty"`
	From   string     `json:"from,omitempty"`   // client address
	Client string     `json:"client,omitempty"` // User-Agent, 256 characters at most
	Action Action     `json:"action"`
	Object *Object    `json:"object,omitempty"`
	Result Result     `json:"result"`
	Code   string     `json:"code,omitempty"`
	Calls  *int       `json:"calls,omitempty"` // returned
	Count  int        `json:"count,omitempty"` // of summarized failures
	Until  *time.Time `json:"until,omitempty"` // the last of them
	Prev   string     `json:"prev_sha256"`
}

// Options configure a Log.
type Options struct {
	StateDir  string
	Retention func() time.Duration // access_log.retention
	MaxBytes  func() int64         // access_log.max_bytes
	Clock     clock.Clock
	Metrics   *metrics.Registry
	Event     func(observe.Event)
	// Written, when it is set, gets each record.
	Written func(Record)
}

// Log is the access record: files of one UTC day and at most FileMax each,
// which are only appended to, and deleted whole.
type Log struct {
	o   Options
	dir string

	mu     sync.Mutex
	files  []file // the oldest first; the last one is written when f is open
	f      output // nil: the next record begins a file
	total  int64
	prev   chain.Link
	dirty  bool
	failed map[string]*failures
	retry  time.Time // before it, files that could not be deleted are not tried again
	owed   *Record   // of records that were deleted and that could not be written

	create func(path string) (output, error) // replaced in tests
}

// output is an open file.
type output interface {
	io.WriteCloser
	Sync() error
	Truncate(size int64) error
}

type file struct {
	name string
	day  time.Time
	n    int
	size int64
}

// failures are those of one address in one minute.
type failures struct {
	first time.Time // of the minute
	since time.Time // the first one that is only counted
	until time.Time
	count int
	last  Record
}

// Open continues the access record of a state directory. A new file is begun
// for the first record, so that a line which a power failure cut stays as it
// is.
func Open(o Options) (*Log, error) {
	l := &Log{o: o, dir: filepath.Join(o.StateDir, Dir), failed: map[string]*failures{}, create: func(path string) (output, error) {
		return os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE|os.O_EXCL, 0o600)
	}}
	if err := os.MkdirAll(l.dir, 0o700); err != nil {
		return nil, err
	}
	var err error
	if l.files, err = list(l.dir); err != nil {
		return nil, err
	}
	for _, f := range l.files {
		l.total += f.size
	}
	for i := len(l.files) - 1; i >= 0; i-- {
		b, err := os.ReadFile(filepath.Join(l.dir, l.files[i].name))
		if err != nil {
			return nil, err
		}
		if link, ok := chain.Last(chain.Whole(b)); ok {
			l.prev = link
			break
		}
	}
	names := make([]string, len(l.files))
	for i := range l.files {
		names[i] = l.files[i].name
	}
	if l.prev, err = chain.Continue(l.dir, names, l.prev); err != nil {
		return nil, err
	}
	if _, ok := chain.End(l.dir); !ok && len(l.files) > 0 {
		_ = chain.SetEnd(l.dir, l.prev) // a version before 008 left none
	}
	l.measure()
	return l, l.adopt()
}

// adopt says once where the record begins when a version before 008 deleted
// files: it left no record of it.
func (l *Log) adopt() error {
	first := ""
	for i := len(l.files) - 1; i >= 0; i-- {
		b, err := os.ReadFile(filepath.Join(l.dir, l.files[i].name))
		if err != nil {
			return err
		}
		if bytes.Contains(b, []byte(`"action":"`+string(RecordsExpired)+`"`)) {
			return nil
		}
		var r Record
		if line, _, ok := bytes.Cut(b, []byte("\n")); ok && json.Unmarshal(line, &r) == nil {
			first = r.Prev
		}
	}
	if first == "" || first == (chain.Link{}).String() {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	_ = l.write(Record{Action: RecordsExpired, Object: &Object{To: &l.files[0].day, Reason: "earlier_version", LastHash: first}, Result: OK}, "written") // tried again at the next start
	return nil
}

func list(dir string) ([]file, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []file
	for _, e := range entries {
		name, ok := strings.CutPrefix(strings.TrimSuffix(e.Name(), fileSuffix), filePrefix)
		if !ok || !strings.HasSuffix(e.Name(), fileSuffix) || len(name) < len(dayFormat)+2 {
			continue
		}
		day, err := time.Parse(dayFormat, name[:len(dayFormat)])
		n, err2 := strconv.Atoi(name[len(dayFormat)+1:])
		if err != nil || err2 != nil || n < 1 {
			continue
		}
		st, err := e.Info()
		if err != nil {
			return nil, err
		}
		out = append(out, file{e.Name(), day, n, st.Size()})
	}
	slices.SortFunc(out, func(a, b file) int {
		if c := a.day.Compare(b.day); c != 0 {
			return c
		}
		return a.n - b.n
	})
	return out, nil
}

// Write adds a record. It reaches the operating system before Write returns
// and the disk within a second. When it cannot be written the request must
// be refused with the error, AZ-1341.
func (l *Log) Write(r Record) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.write(r, "written")
}

func (l *Log) write(r Record, result string) error {
	err := l.append(r)
	if err != nil {
		l.o.Metrics.Counter("collector_access_log_records_total", "failed").Inc()
		return errcode.Wrap(errcode.AccessLogUnwritable, err)
	}
	l.o.Metrics.Counter("collector_access_log_records_total", result).Inc()
	return nil
}

func (l *Log) append(r Record) error {
	now := l.o.Clock.Now().UTC()
	if r.At.IsZero() {
		r.At = now
	}
	r.At, r.Prev = r.At.UTC(), l.prev.String()
	line, err := json.Marshal(r)
	if err != nil {
		return err
	}
	size := int64(len(line)) + 1
	// The clock can go back: the files stay in the order of the chain.
	day := now.Truncate(24 * time.Hour)
	if n := len(l.files); n > 0 && l.files[n-1].day.After(day) {
		day = l.files[n-1].day
	}
	if l.f != nil {
		if last := l.files[len(l.files)-1]; !last.day.Equal(day) || last.size+size > FileMax {
			if err := l.close(); err != nil {
				return err
			}
		}
	}
	if r.Action != RecordsExpired {
		l.shrink(size)
		if x := l.owed; x != nil {
			if l.owed = nil; l.append(*x) != nil {
				l.owed = x
			}
		}
		r.Prev = l.prev.String()
		if line, err = json.Marshal(r); err != nil {
			return err
		}
	}
	if l.f == nil {
		next := file{day: day, n: 1}
		if n := len(l.files); n > 0 && l.files[n-1].day.Equal(day) {
			next.n = l.files[n-1].n + 1
		}
		next.name = fmt.Sprintf("%s%s-%04d%s", filePrefix, day.Format(dayFormat), next.n, fileSuffix)
		if l.f, err = l.create(filepath.Join(l.dir, next.name)); err != nil {
			l.f = nil
			return err
		}
		l.files = append(l.files, next)
	}
	last := &l.files[len(l.files)-1]
	if n, err := l.f.Write(append(line, '\n')); err != nil {
		// What was written of the line is taken back. A file that cannot be
		// repaired is left: its cut line does not count.
		if l.f.Truncate(last.size) != nil {
			last.size += int64(n)
			l.total += int64(n)
			_ = l.f.Close()
			l.f = nil
		}
		return err
	}
	last.size += size
	l.total += size
	l.prev, l.dirty = chain.Of(line), true
	l.measure()
	if l.o.Written != nil {
		l.o.Written(r)
	}
	return nil
}

// close ends the current file.
func (l *Log) close() error {
	if l.f == nil {
		return nil
	}
	err := errors.Join(l.f.Sync(), l.f.Close())
	if err == nil {
		_ = chain.SetEnd(l.dir, l.prev)
	}
	l.f, l.dirty = nil, false
	return err
}

func (l *Log) measure() { l.o.Metrics.Gauge("collector_access_log_bytes").Set(float64(l.total)) }

// shrink deletes the oldest files so that size more bytes fit, and says
// which period was lost.
func (l *Log) shrink(size int64) {
	limit := l.o.MaxBytes()
	const said = 512 // bytes of the record of it
	l.delete("size", func(file) bool { return l.total+size+said > limit })
}

// clean deletes the files whose retention is over.
func (l *Log) clean() {
	before := l.o.Clock.Now().Add(-l.o.Retention())
	l.delete("retention", func(f file) bool { return !f.day.Add(24 * time.Hour).After(before) })
}

// delete removes files from the oldest on while over tells to, but never the
// one that is being written. A record says which period is gone, with the
// hash of its end: it goes first, unless it cannot be written.
func (l *Log) delete(reason string, over func(file) bool) {
	before, now := l.total, l.o.Clock.Now()
	if now.Before(l.retry) {
		return
	}
	n := 0
	for n < len(l.files) && (l.f == nil || n < len(l.files)-1) && over(l.files[n]) {
		l.total -= l.files[n].size // for over
		n++
	}
	l.total = before
	if n == 0 {
		return
	}
	gone := slices.Clone(l.files[:n])
	from, to := gone[0].day, gone[n-1].day.Add(24*time.Hour)
	last := l.prev
	for i := n - 1; i >= 0; i-- {
		b, err := os.ReadFile(filepath.Join(l.dir, gone[i].name))
		if link, ok := chain.Last(chain.Whole(b)); err == nil && ok {
			last = link
			break
		}
	}
	why := Record{Action: RecordsExpired, Object: &Object{From: &from, To: &to, Reason: reason, LastHash: last.String()}, Result: OK}
	if l.append(why) != nil {
		why.At, l.owed = now.UTC(), &why
	}
	for _, f := range gone {
		if err := os.Remove(filepath.Join(l.dir, f.name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			l.retry = now.Add(cleanEvery / 2)
			break
		}
		l.files = l.files[1:]
		l.total -= f.size
		l.o.Metrics.Counter("collector_access_log_deleted_total", reason).Inc()
	}
	if len(l.files) == 0 { // its record could not be written: the end is gone with them
		_ = os.Remove(filepath.Join(l.dir, chain.EndFile))
	}
	l.measure()
	if reason == "size" {
		l.o.Event(observe.Event{
			Type: observe.EventAccessLogDeleted, Subject: from.Format(dayFormat) + "/" + to.Format(dayFormat),
			Value: float64(before), Threshold: float64(l.o.MaxBytes()), Unit: "bytes",
		})
	}
}

// Tail is the file that is written, and how long it is; empty without one.
func (l *Log) Tail() (name string, size int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.files) == 0 {
		return "", 0
	}
	last := l.files[len(l.files)-1]
	return last.name, last.size
}

// Failure records a refused access. The first one of an address in a minute
// is written; the others are counted, and written as one record when the
// minute ends, so that they cannot displace the other records. The error is
// that of the first one.
func (l *Log) Failure(from netip.Addr, r Record) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.o.Clock.Now().UTC()
	key := source(from)
	f := l.failed[key]
	if f == nil && len(l.failed) >= MaxAddresses {
		key, from = "", netip.Addr{} // the rest under one entry
		f = l.failed[key]
	}
	if f != nil && now.Sub(f.first) >= sumFor {
		l.summarize(key, f)
		f = nil
	}
	r.At, r.Action, r.From = now, AccessDenied, ""
	if from.IsValid() {
		r.From = from.Unmap().String()
	}
	if r.Result == "" {
		r.Result = Refused
	}
	if f == nil {
		l.failed[key] = &failures{first: now}
		return l.write(r, "written")
	}
	if f.count == 0 {
		f.since = now
	}
	f.count++
	f.until, f.last = now, r
	return nil
}

// source is what is counted together: an IPv4 address, or a block of 64 bits
// of IPv6, all of which one host can use.
func source(a netip.Addr) string {
	a = a.Unmap()
	if a.Is6() {
		if p, err := a.WithZone("").Prefix(64); err == nil {
			return p.String()
		}
	}
	return a.String()
}

// summarize writes the failures that were only counted.
func (l *Log) summarize(key string, f *failures) {
	delete(l.failed, key)
	if f.count == 0 {
		return
	}
	r := Record{At: f.since, From: f.last.From, Action: AccessDenied, Result: f.last.Result, Code: f.last.Code, Count: f.count, Until: &f.until}
	_ = l.write(r, "summarized") // counted as failed; there is no request to refuse
}

func (l *Log) summarizeDue(all bool) {
	now := l.o.Clock.Now()
	var due []string
	for key, f := range l.failed {
		if all || now.Sub(f.first) >= sumFor {
			due = append(due, key)
		}
	}
	slices.Sort(due)
	for _, key := range due {
		l.summarize(key, l.failed[key])
	}
}

// Run forces the records to the disk every second, summarizes failures and
// applies the retention, until ctx ends. The log is then closed.
func (l *Log) Run(ctx context.Context) {
	tick, clean := l.o.Clock.NewTicker(syncEvery), l.o.Clock.NewTicker(cleanEvery)
	defer tick.Stop()
	defer clean.Stop()
	l.locked(l.clean)
	for {
		select {
		case <-ctx.Done():
			l.locked(func() {
				l.summarizeDue(true)
				_ = l.close()
			})
			return
		case <-tick.C():
			l.locked(func() { l.summarizeDue(false) })
			l.sync()
		case <-clean.C():
			l.locked(l.clean)
		}
	}
}

func (l *Log) locked(fn func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	fn()
}

// sync waits for the disk without holding up the records of others.
func (l *Log) sync() {
	l.mu.Lock()
	f, dirty, end := l.f, l.dirty, l.prev
	l.dirty = false
	l.mu.Unlock()
	if f == nil || !dirty {
		return
	}
	err := f.Sync()
	if err == nil {
		_ = chain.SetEnd(l.dir, end)
	}
	if err == nil || errors.Is(err, os.ErrClosed) {
		return // closing a file forces it to the disk first
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.o.Metrics.Counter("collector_access_log_records_total", "failed").Inc()
	if l.f == f { // the next record begins a file, or is refused
		_ = l.f.Close()
		l.f = nil
	}
}

// Verification is the result of checking the chain.
type Verification struct {
	Files    int    `json:"files"`
	Records  int    `json:"records"`
	Verified bool   `json:"verified"`
	Error    string `json:"error,omitempty"`
}

// Verify checks the access record of a state directory. Older files are
// deleted, so the chain begins where the first file that is left says, and a
// record of what was deleted has to agree. A
// line that a power failure cut is not a record.
func Verify(stateDir string) Verification {
	for range 3 {
		if v, changed := verify(filepath.Join(stateDir, Dir)); !changed {
			return v
		}
	}
	return Verification{Error: "the files change all the time"}
}

func verify(dir string) (v Verification, changed bool) {
	w := chain.Begin(dir)
	defer func() { v.Records = w.Records }()
	files, err := list(dir)
	if errors.Is(err, os.ErrNotExist) {
		return Verification{Verified: true}, false
	}
	if err != nil {
		return Verification{Error: err.Error()}, false
	}
	v.Files = len(files)
	begun := false
	first, gone := "", map[string]bool{w.Prev.String(): true}
	decode := func(line []byte) (string, error) {
		var r Record
		err := json.Unmarshal(line, &r)
		if r.Action == RecordsExpired && r.Object != nil {
			gone[r.Object.LastHash] = true
		}
		if !begun && err == nil {
			begun, first = true, r.Prev
			return w.Prev.String(), nil
		}
		return r.Prev, err
	}
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(dir, f.name))
		if !begun && errors.Is(err, os.ErrNotExist) { // deleted by the retention meanwhile
			v.Files--
			continue
		}
		if err != nil {
			v.Error = err.Error()
			return v, false
		}
		if v.Error = chain.Verify(bytes.NewReader(chain.Whole(b)), f.name, longest, decode, w); v.Error != "" {
			return v, false
		}
	}
	if begun && !gone[first] {
		v.Error = files[0].name + ":1: the records before it were removed"
		return v, false
	}
	if v.Error, changed = w.Missing(gone); changed || v.Error != "" {
		return v, changed
	}
	v.Verified = true
	return v, false
}
