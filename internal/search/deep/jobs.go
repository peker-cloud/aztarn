// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package deep

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"regexp/syntax"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Dir is the directory of the jobs in the state directory. Backups leave it
// out: jobs are temporary (FR-033).
const Dir = "deep"

const (
	fileJob     = "job.json"
	fileMatches = "matches.jsonl"
)

// Bounds of the jobs that are kept (research R-14).
const (
	maxJobs    = 100
	maxBytes   = 256 << 20
	cleanEvery = time.Minute
)

// State is where a job is (data-model.md Deep search job).
type State string

// States. The last five are final.
const (
	Queued      State = "queued"
	Running     State = "running"
	Paused      State = "paused"
	Finished    State = "finished"
	Stopped     State = "stopped"
	Failed      State = "failed"
	Cancelled   State = "cancelled"
	Interrupted State = "interrupted"
)

// States lists them all.
var States = []State{Queued, Running, Paused, Finished, Stopped, Failed, Cancelled, Interrupted}

// Final tells whether nothing follows.
func (s State) Final() bool { return s != Queued && s != Running && s != Paused }

// Reasons of a state.
const (
	ReasonWriteQueue = "write_queue" // paused
	ReasonDrops      = "drops"

	ReasonDuration = "max_duration" // stopped
	ReasonResults  = "max_results"
	ReasonPause    = "max_pause"
	ReasonSpace    = "max_space"
	ReasonDisabled = "disabled"

	ReasonStorage = "storage" // failed
	ReasonDisk    = "disk"

	ReasonRequest      = "request" // cancelled
	ReasonTokenRevoked = reasonToken + string(access.TokenRevoked)
	ReasonTokenExpired = reasonToken + string(access.TokenExpired)
	ReasonTokenChanged = reasonToken + string(access.TokenChanged)
	ReasonOwnerStopped = reasonToken + string(access.TokenStopped)
	ReasonUserDisabled = reasonToken + string(access.UserDisabled) // of a person, or of the owner of a token
	ReasonUserDeleted  = reasonToken + string(access.UserDeleted)
	ReasonUserLimits   = reasonToken + string(access.UserLimits)
	ReasonWithdrawn    = reasonToken + string(access.UserWithdrawn)

	reasonToken = "token_" // with what happened to who started it: at first only tokens did
)

// Reasons why a call was not looked into, or not whole.
const (
	SkipExpired    = "detail_expired"
	SkipTooLarge   = "detail_too_large"
	SkipUnreadable = "detail_unreadable"
	SkipDropped    = "day_dropped"
)

// Owner is the identity that created a job.
type Owner struct {
	Kind access.Kind `json:"kind"`
	ID   string      `json:"id"`
	Name string      `json:"name"`
}

// Progress is how far a job is.
type Progress struct {
	Calls        int64     `json:"calls"`         // looked at, also those that were skipped
	CompleteFrom time.Time `json:"complete_from"` // every call from here to the end of the range was looked at
	Bytes        int64     `json:"bytes"`         // of compressed detail
}

// Job is a deep search (data-model.md).
type Job struct {
	ID            string           `json:"id"`
	Owner         Owner            `json:"owner"`
	Nodes         []string         `json:"nodes"`            // that limit who created it; null without that limit
	Limits        []access.Limits  `json:"limits,omitempty"` // instead of Nodes, when they are not only nodes; all have to allow a call
	Query         string           `json:"query"`
	From          time.Time        `json:"from"`
	To            time.Time        `json:"to"`
	Text          string           `json:"text"`
	Regex         bool             `json:"regex"`
	CaseSensitive bool             `json:"case_sensitive"`
	Header        string           `json:"header"`
	Method        string           `json:"method"`
	Code          int              `json:"code"`
	Slow          bool             `json:"slow"`
	NotMeasured   []string         `json:"not_measured"`
	State         State            `json:"state"`
	Reason        string           `json:"reason"`
	Progress      Progress         `json:"progress"`
	Matches       int              `json:"matches"`
	Skipped       map[string]int64 `json:"skipped"`
	DroppedDays   []storage.Date   `json:"dropped_days"` // before their calls were looked at
	CreatedAt     time.Time        `json:"created_at"`
	StartedAt     *time.Time       `json:"started_at"`
	EndedAt       *time.Time       `json:"ended_at"`
	ExpiresAt     *time.Time       `json:"expires_at"`

	Position int `json:"-"` // in the queue, from 1; 0 when it does not wait
}

// Match is a message that matches: one line of the file of matches.
type Match struct {
	CallUUID   writeq.UUID `json:"call_uuid"`
	Nodes      []string    `json:"nodes"`            // that observed the call
	Trunks     *[2]string  `json:"trunks,omitempty"` // of the call, empty for none
	Tenants    *[2]string  `json:"tenants,omitempty"`
	FirstAt    time.Time   `json:"first_at"`
	Hop        int         `json:"hop"` // position in the call, from 1
	Late       bool        `json:"late"`
	Node       string      `json:"node"`
	Message    string      `json:"message"` // method of a request or status of an answer
	CapturedAt time.Time   `json:"captured_at"`
	Offset     int         `json:"offset"`
	Context    string      `json:"context"`
	Encoding   string      `json:"encoding"` // utf8 or base64
	KeysHidden bool        `json:"keys_hidden,omitempty"`
}

// places are where the call was, for the limits of who asks.
func (x *Match) places() access.Places {
	p := access.Places{Nodes: x.Nodes}
	if x.Trunks != nil {
		p.Trunks = *x.Trunks
	}
	if x.Tenants != nil {
		p.Tenants = *x.Tenants
	}
	return p
}

// setPlaces keeps them; what a call has not is not written.
func (x *Match) setPlaces(p access.Places) {
	x.Nodes = p.Nodes
	if p.Trunks != [2]string{} {
		x.Trunks = &p.Trunks
	}
	if p.Tenants != [2]string{} {
		x.Tenants = &p.Tenants
	}
}

// Request is a deep search as it was asked for.
type Request struct {
	Query         string
	Range         query.RangeText
	Text          string
	Regex         bool
	CaseSensitive bool
	Header        string
	Method        string
	Code          int
}

// Pressure is what makes jobs yield to the calls that arrive.
type Pressure struct {
	Fill    float64 // of the write queue, from 0 to 1
	Dropped uint64  // messages and calls dropped because of load, since the start
}

// Options configure a Manager.
type Options struct {
	StateDir     string
	Storage      storage.Background
	Config       func() config.DeepSearch
	DefaultRange func() time.Duration // search.default_range
	Key          search.Key
	Pressure     func() Pressure
	Clock        clock.Clock
	Metrics      *metrics.Registry
	Log          *slog.Logger
	Forms        query.Forms // of the numbers; nil without other ones
	// Legs resolves `group:` (search.Options).
	Legs func(ctx context.Context, call string, s access.Scope) ([]string, error)
}

// Manager keeps the jobs and runs them.
type Manager struct {
	o   Options
	dir string

	mu   sync.Mutex
	jobs []*job // in the order of their creation
	wake chan struct{}
	turn uint64
	load Load
	stop bool
}

// job is a Job with what its search needs. The mutex of the manager guards
// it, except what only the worker that has it uses.
type job struct {
	Job
	size int64 // of the file of matches that readers may see

	query   *query.Query
	legs    bool // its `group:` were resolved, by the worker
	scope   access.Scope
	match   *matcher
	ctx     context.Context // ends with the job
	cancel  context.CancelFunc
	busy    bool   // a worker has it
	turn    uint64 // when a worker had it last
	looked  time.Time
	ran     time.Duration
	paused  time.Duration
	saved   time.Time
	retryAt time.Time
	failed  int // reads in a row

	walk walk // of the worker that has it
}

// Open reads the jobs of a state directory. One that had not ended is
// interrupted: it does not go on by itself.
func Open(o Options) (*Manager, error) {
	m := &Manager{o: o, dir: filepath.Join(o.StateDir, Dir), wake: make(chan struct{})}
	if err := os.MkdirAll(m.dir, 0o700); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(m.dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if _, err := writeq.ParseUUID(e.Name()); err != nil || !e.IsDir() {
			continue // not of this program
		}
		j, err := m.read(e.Name())
		if err != nil {
			o.Log.Warn("a deep search cannot be read and is deleted", "job", e.Name(), "error", err)
			if err := os.RemoveAll(filepath.Join(m.dir, e.Name())); err != nil {
				return nil, err
			}
			continue
		}
		m.jobs = append(m.jobs, j)
	}
	slices.SortStableFunc(m.jobs, func(a, b *job) int { return a.CreatedAt.Compare(b.CreatedAt) })
	for _, j := range m.jobs {
		if !j.State.Final() {
			m.end(j, Interrupted, "")
		}
	}
	m.clean()
	m.count()
	return m, nil
}

func (m *Manager) read(id string) (*job, error) {
	b, err := os.ReadFile(filepath.Join(m.dir, id, fileJob))
	if err != nil {
		return nil, err
	}
	j := &job{}
	if err := json.Unmarshal(b, &j.Job); err != nil {
		return nil, err
	}
	if j.ID != id || !slices.Contains(States, j.State) || j.State.Final() && j.ExpiresAt == nil {
		return nil, errors.New("its file is not one of a deep search")
	}
	// The state is written less often than the matches. A line that was cut
	// does not count.
	f, err := os.Open(filepath.Join(m.dir, id, fileMatches))
	if errors.Is(err, os.ErrNotExist) {
		j.Matches = 0
		return j, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	j.Matches = 0
	for r := bufio.NewReaderSize(f, 64<<10); ; {
		line, err := r.ReadBytes('\n')
		if err == io.EOF {
			return j, nil
		}
		if err != nil {
			return nil, err
		}
		j.Matches++
		j.size += int64(len(line))
	}
}

// signal wakes the workers that wait; m.mu is held.
func (m *Manager) signal() {
	close(m.wake)
	m.wake = make(chan struct{})
}

// count sets the gauges; m.mu is held.
func (m *Manager) count() {
	n := map[State]int{}
	for _, j := range m.jobs {
		n[j.State]++
	}
	for _, s := range []State{Queued, Running, Paused} {
		m.o.Metrics.Gauge("collector_deep_search_jobs", string(s)).Set(float64(n[s]))
	}
}

// Counts returns how many jobs are in each state.
func (m *Manager) Counts() map[State]int {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[State]int{}
	for _, j := range m.jobs {
		out[j.State]++
	}
	return out
}

func refuse(key string, args ...any) error {
	return errcode.New(errcode.APIRequestInvalid, errcode.Say(key, args...))
}

// prepare checks a request and makes its job.
func (m *Manager) prepare(who *access.Identity, r *Request, now time.Time) (*job, error) {
	q, err := query.Parse(r.Query, query.DeepSearch)
	if err != nil {
		return nil, err
	}
	q = q.WithForms(m.o.Forms)
	rng, err := r.Range.Parse(now, m.o.DefaultRange())
	if err != nil {
		return nil, err
	}
	if err := rng.Check(q, m.o.Config().MaxRange.D()); err != nil {
		return nil, err
	}
	look := Look{Text: r.Text, Regex: r.Regex, CaseSensitive: r.CaseSensitive, Header: r.Header, Method: r.Method, Code: r.Code}
	q.Conditions(func(c *query.Condition) {
		if c.Field.Name == "header" {
			look.Headers = append(look.Headers, HeaderText{c.Header, c.Text})
		}
	})
	switch {
	case len(r.Text) > MaxText:
		return nil, refuse(i18n.Key("deep_search.error.long"), MaxText)
	case r.Text == "" && r.Header == "" && len(look.Headers) == 0:
		return nil, refuse(i18n.Key("deep_search.error.nothing"))
	case r.Text == "" && (r.Regex || r.CaseSensitive):
		return nil, refuse(i18n.Key("deep_search.error.options"))
	case r.Header != "" && !query.HeaderName(r.Header):
		return nil, refuse(i18n.Key("deep_search.error.header"))
	case r.Method != "" && !query.HeaderName(r.Method): // a token too
		return nil, refuse(i18n.Key("deep_search.error.method"))
	case r.Code != 0 && (r.Code < 100 || r.Code > 699):
		return nil, refuse(i18n.Key("deep_search.error.code"))
	}
	match, err := newMatcher(look)
	if err != nil {
		pos, length := 0, len(r.Text)
		if e, ok := errors.AsType[*syntax.Error](err); ok && e.Expr != "" {
			if i := strings.Index(r.Text, e.Expr); i >= 0 {
				pos, length = i, len(e.Expr)
			}
			return nil, query.At(errcode.DeepSearchExpression, pos, length, e.Code.String())
		}
		return nil, query.At(errcode.DeepSearchExpression, pos, length, err.Error())
	}
	var id writeq.UUID
	_, _ = rand.Read(id[:])
	id[6], id[8] = id[6]&0x0f|0x40, id[8]&0x3f|0x80
	j := &job{
		Job: Job{
			ID: id.String(), Owner: Owner{who.Kind, who.ID, who.Name}, Query: r.Query, From: rng.From, To: rng.To, Text: r.Text, Regex: r.Regex,
			CaseSensitive: r.CaseSensitive, Header: r.Header, Method: r.Method, Code: r.Code, Slow: match.slow, NotMeasured: q.NotMeasured(),
			State: Queued, Progress: Progress{CompleteFrom: rng.To}, Skipped: map[string]int64{}, CreatedAt: now.UTC(),
		},
		query: q, scope: who.Scope, match: match, walk: newWalk(rng),
	}
	if nodes, ok := who.Scope.OnlyNodes(); ok {
		j.Nodes = nodes
	} else {
		j.Limits = who.Scope.Limits()
	}
	return j, nil
}

// Create queues a deep search. record runs before it does: when it fails
// there is no job. A mistake of the request is a *query.Error or an
// *errcode.Error.
func (m *Manager) Create(who *access.Identity, r Request, record func(Job) error) (Job, error) {
	if !m.o.Config().Enabled {
		return Job{}, errcode.New(errcode.DeepSearchDisabled)
	}
	now := m.o.Clock.Now()
	j, err := m.prepare(who, &r, now)
	if err != nil {
		return Job{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stop {
		return Job{}, storage.ErrUnavailable
	}
	waiting := 0
	for _, x := range m.jobs {
		if x.State == Queued {
			waiting++
		}
	}
	if waiting >= m.o.Config().MaxQueued && !m.free(j) {
		return Job{}, errcode.New(errcode.DeepSearchQueueFull)
	}
	dir := filepath.Join(m.dir, j.ID)
	if err = os.Mkdir(dir, 0o700); err == nil {
		err = m.save(j)
	}
	if err != nil {
		err = fmt.Errorf("%w: %w", storage.ErrUnavailable, err)
	} else if record != nil {
		err = record(j.Job)
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return Job{}, err
	}
	j.ctx, j.cancel = context.WithCancel(context.Background())
	m.jobs = append(m.jobs, j)
	m.promote(now)
	m.clean()
	m.count()
	m.signal()
	return m.view(j), nil
}

// Limits are what a request can ask for now.
type Limits struct {
	Enabled      bool
	Without, Max time.Duration // the range of one that has none, and the longest
}

// Limits returns those of the configuration.
func (m *Manager) Limits() Limits {
	c := m.o.Config()
	return Limits{Enabled: c.Enabled, Without: m.o.DefaultRange(), Max: c.MaxRange.D()}
}

// free tells whether a job can run at once; m.mu is held.
func (m *Manager) free(j *job) bool {
	c := m.o.Config()
	running, mine := 0, 0
	for _, x := range m.jobs {
		if x.State == Running || x.State == Paused {
			running++
			if x.Owner.Kind == j.Owner.Kind && x.Owner.ID == j.Owner.ID {
				mine++
			}
		}
	}
	return running < c.MaxRunning && mine < c.MaxPerIdentity
}

// promote starts the jobs whose turn it is; m.mu is held.
func (m *Manager) promote(now time.Time) {
	for _, j := range m.jobs {
		if j.State == Queued && m.free(j) {
			j.State, j.StartedAt, j.looked = Running, new(now.UTC()), now
			if m.load.reason != "" {
				j.State, j.Reason = Paused, m.load.reason
			}
			m.persist(j)
		}
	}
}

// view is a copy of a job; m.mu is held.
func (m *Manager) view(j *job) Job {
	out := j.Job
	out.Nodes, out.Limits, out.DroppedDays, out.Skipped = slices.Clone(j.Nodes), slices.Clone(j.Limits), slices.Clone(j.DroppedDays), maps.Clone(j.Skipped)
	if j.State == Queued {
		out.Position = 1
		for _, x := range m.jobs {
			if x == j {
				break
			}
			if x.State == Queued {
				out.Position++
			}
		}
	}
	return out
}

// visible tells whether somebody sees a job: its owner, and who manages the
// settings of the whole installation. Both need the permission for deep
// searches, which the caller has checked.
func visible(who *access.Identity, j *job) bool {
	return j.Owner.Kind == who.Kind && j.Owner.ID == who.ID || who.Can(access.ManageSettings) && who.Scope.All()
}

func (m *Manager) find(who *access.Identity, id string) (*job, error) {
	for _, j := range m.jobs {
		if j.ID == id && visible(who, j) {
			return j, nil
		}
	}
	return nil, errcode.New(errcode.APINotFound)
}

// List returns the jobs that who sees, the newest first.
func (m *Manager) List(who *access.Identity) []Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Job{}
	for _, j := range slices.Backward(m.jobs) {
		if visible(who, j) {
			out = append(out, m.view(j))
		}
	}
	return out
}

// Get returns a job, or AZ-1323 also for one that who does not see.
func (m *Manager) Get(who *access.Identity, id string) (Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, err := m.find(who, id)
	if err != nil {
		return Job{}, err
	}
	return m.view(j), nil
}

// Cancel ends a job now. One that has ended stays as it is.
func (m *Manager) Cancel(who *access.Identity, id string) (Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, err := m.find(who, id)
	if err != nil {
		return Job{}, err
	}
	if !j.State.Final() {
		m.end(j, Cancelled, ReasonRequest)
	}
	return m.view(j), nil
}

// EndOf cancels the jobs of an identity that ended or lost what they need,
// and returns how many there were. Those of a renewed token go on.
func (m *Manager) EndOf(who access.Ref, why access.TokenState) int {
	switch why {
	case access.TokenRenewed, access.TokenForgotten, access.UserSecret:
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, j := range m.jobs {
		if !j.State.Final() && j.Owner.Kind == who.Kind && j.Owner.ID == who.ID {
			m.end(j, Cancelled, reasonToken+string(why))
			n++
		}
	}
	return n
}

// end gives a job its final state, and its place to the next; m.mu is held.
func (m *Manager) end(j *job, s State, reason string) {
	now := m.o.Clock.Now().UTC()
	j.State, j.Reason, j.EndedAt, j.ExpiresAt = s, reason, &now, new(now.Add(m.o.Config().Expire.D()))
	if j.cancel != nil {
		j.cancel()
	}
	j.walk.release(j.busy)
	m.o.Metrics.Counter("collector_deep_search_ended_total", string(s)).Inc()
	m.persist(j)
	if !m.stop {
		m.promote(now)
	}
	m.count()
	m.signal()
}

func (m *Manager) save(j *job) error {
	b, err := json.Marshal(&j.Job)
	if err != nil {
		return err
	}
	j.saved = m.o.Clock.Now()
	return state.WriteAtomic(filepath.Join(m.dir, j.ID), fileJob, append(b, '\n'))
}

// persist saves a job that goes on without its file: after a restart it is
// then interrupted.
func (m *Manager) persist(j *job) {
	if err := m.save(j); err != nil {
		m.o.Log.Warn("the state of a deep search cannot be written", "job", j.ID, "error", err)
	}
}

// add writes matches and shows them to the readers; m.mu is held.
func (m *Manager) add(j *job, found []Match) error {
	if len(found) == 0 {
		return nil
	}
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	for i := range found {
		if err := e.Encode(&found[i]); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(filepath.Join(m.dir, j.ID, fileMatches), os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteAt(b.Bytes(), j.size)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	j.size += int64(b.Len())
	j.Matches += len(found)
	return nil
}

// clean deletes the jobs that expired, and the oldest that ended when there
// are too many; m.mu is held. It returns false when they still take too much
// space.
func (m *Manager) clean() bool {
	now := m.o.Clock.Now()
	total := int64(0)
	remove := func(j *job) bool {
		if j.busy { // a worker still has it; the next time
			return false
		}
		if err := os.RemoveAll(filepath.Join(m.dir, j.ID)); err != nil {
			m.o.Log.Warn("a deep search cannot be deleted", "job", j.ID, "error", err)
			return false
		}
		return true
	}
	m.jobs = slices.DeleteFunc(m.jobs, func(j *job) bool {
		return j.State.Final() && !now.Before(*j.ExpiresAt) && remove(j)
	})
	for _, j := range m.jobs {
		total += j.size
	}
	ended := slices.DeleteFunc(slices.Clone(m.jobs), func(j *job) bool { return !j.State.Final() })
	slices.SortStableFunc(ended, func(a, b *job) int { return cmp.Or(a.EndedAt.Compare(*b.EndedAt), a.CreatedAt.Compare(b.CreatedAt)) })
	for _, j := range ended {
		if len(m.jobs) <= maxJobs && total <= maxBytes {
			break
		}
		if remove(j) {
			total -= j.size
			m.jobs = slices.DeleteFunc(m.jobs, func(x *job) bool { return x == j })
		}
	}
	return total <= maxBytes
}

// Page is one page of matches.
type Page struct {
	Job     Job
	Matches []Match
	Next    string // cursor; empty when the job ended and nothing is left
}

// maxLines bounds the lines of a page, those that are left out included.
const maxLines = 5000

// Matches returns matches in the order in which they were found, also while
// the job runs. Those of calls that who may not see are left out.
func (m *Manager) Matches(ctx context.Context, who *access.Identity, id, cursor string, limit int) (*Page, error) {
	m.mu.Lock()
	j, err := m.find(who, id)
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	p, size := &Page{Job: m.view(j), Matches: []Match{}}, j.size
	m.mu.Unlock()
	parts := []string{"deep-search", string(who.Kind) + ":" + who.ID, id}
	at := int64(0)
	if cursor != "" {
		if at, err = m.o.Key.OpenOffset(cursor, parts...); err != nil {
			return nil, err
		}
	}
	if at < size {
		f, err := os.Open(filepath.Join(m.dir, id, fileMatches))
		if errors.Is(err, os.ErrNotExist) {
			return nil, errcode.New(errcode.APINotFound) // it expired meanwhile
		}
		if err != nil {
			return nil, err
		}
		defer f.Close()
		r := bufio.NewReaderSize(io.NewSectionReader(f, at, size-at), 64<<10)
		for lines := 0; at < size && len(p.Matches) < limit && lines < maxLines; lines++ {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			line, err := r.ReadBytes('\n')
			if err != nil {
				return nil, fmt.Errorf("matches of a deep search: %w", err)
			}
			var x Match
			if err := json.Unmarshal(line, &x); err != nil {
				return nil, fmt.Errorf("matches of a deep search: %w", err)
			}
			at += int64(len(line))
			if who.Scope.Allows(x.places()) {
				p.Matches = append(p.Matches, x)
			}
		}
	}
	if at < size || !p.Job.State.Final() {
		p.Next = m.o.Key.SignOffset(at, parts...)
	}
	return p, nil
}
