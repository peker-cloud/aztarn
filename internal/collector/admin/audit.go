// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/chain"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/filelock"
)

// Audit actions and results (data-model.md Audit record).
const (
	ActionTokenCreate  = "token_create"
	ActionAgentRevoke  = "agent_revoke"
	ActionConfigReload = "config_reload"
	// These run in a command beside the collector (003 R-20).
	ActionStorageRehydrate = "storage_rehydrate"
	ActionStorageRestore   = "storage_restore"
	// API tokens (004 contracts/cli.md).
	ActionAPITokenCreate      = "api_token.create"
	ActionAPITokenRevoke      = "api_token.revoke"
	ActionAPITokenRenew       = "api_token.renew"       // 005 contracts/cli.md
	ActionAPITokenPermissions = "api_token.permissions" // 006 contracts/configuration.md

	// Definitions of trunks and rules (006 contracts/configuration.md).
	ActionDefinitionsChange  = "definitions.change"
	ActionDefinitionsConfirm = "definitions.confirm"
	ActionDefinitionsReset   = "definitions.reset"
	ActionSuppressionCreate  = "suppression.create"
	ActionSuppressionEnd     = "suppression.end"

	// Statistics of calls (006 contracts/configuration.md).
	ActionLinkReview = "link.review" // 007 contracts/configuration.md

	ActionStatisticsRecompute = "statistics.recompute"

	// Accounts (008 data-model.md).
	ActionUserCreate       = "user.create"
	ActionUserChange       = "user.change"
	ActionUserDisable      = "user.disable"
	ActionUserEnable       = "user.enable"
	ActionUserDelete       = "user.delete"
	ActionUserPassword     = "user.password"
	ActionUserSecondFactor = "user.second_factor"
	ActionUserUnlock       = "user.unlock"
	ActionUserSessionsEnd  = "user.sessions_end"
	ActionRoleCreate       = "role.create"
	ActionRoleChange       = "role.change"
	ActionRoleDelete       = "role.delete"
	ActionMappingCreate    = "mapping.create"
	ActionMappingChange    = "mapping.change"
	ActionMappingDelete    = "mapping.delete"
	ActionAPITokenOwner    = "api_token.owner"
	ActionSignInTokens     = "sign_in.tokens"
	ActionAuditExport      = "audit.export"
	ActionAuditExpired     = "audit.expired"

	// 009 contracts/rest-api.md. Rules are a part of the definitions.
	ActionSilenceCreate   = "alert_silence.create"
	ActionSilenceEnd      = "alert_silence.end"
	ActionDestinationTest = "alert_destination.test"

	ResultOK      = "ok"
	ResultRefused = "refused"
)

// Bounds of the audit files (research R-16).
const (
	AuditDir     = "audit"
	AuditFileMax = 16 << 20
	auditPrefix  = "audit-"
	auditSuffix  = ".jsonl"

	// AuditLock is the lock file of the directory, held for each append.
	AuditLock = "audit.lock"
	// auditWait is how long an append waits for one of another process.
	auditWait = 5 * time.Second
)

// Record is data-model.md Audit record. Target is a token ID or a node
// ID, never a token secret.
type Record struct {
	At     time.Time   `json:"at"`
	Actor  state.Actor `json:"actor"`
	Action string      `json:"action"`
	Target string      `json:"target"`
	Result string      `json:"result"`
	Code   string      `json:"code,omitempty"` // with ResultRefused
	// Changes are the settings that a reload changed and that decide which
	// data is kept, or the definitions that changed, as "key: old -> new".
	Changes []string `json:"changes,omitempty"`
	// APIToken is what an API token allows.
	APIToken *AuditedToken `json:"api_token,omitempty"`
	// Expired are the records that were deleted before this one, which is an
	// ActionAuditExpired.
	Expired *Expired `json:"expired,omitempty"`
	Prev    string   `json:"prev_sha256"` // hex SHA-256 of the previous line; zeros first
}

// AuditedToken is an API token without anything of its secret.
type AuditedToken struct {
	Name        string              `json:"name"`
	Permissions []access.Permission `json:"permissions"`
	Before      []access.Permission `json:"permissions_before,omitempty"` // of a change
	Tenants     []string            `json:"tenants,omitempty"`
	Trunks      []string            `json:"trunks,omitempty"`
	Nodes       []string            `json:"nodes"` // empty: every node
	ExpiresAt   time.Time           `json:"expires_at"`
	Owner       string              `json:"owner,omitempty"` // ID of an account
}

// Expired is a period whose records were deleted. The first record that is
// left has the hash of the last one of them.
type Expired struct {
	From    time.Time `json:"from"`
	To      time.Time `json:"to"`
	Records int       `json:"records"`
	Reason  string    `json:"reason"` // ExpiredByAge or ExpiredBySize
	Last    string    `json:"last_sha256"`
}

// Reasons of Expired.
const (
	ExpiredByAge  = "age"
	ExpiredBySize = "size"
)

// AuditSink receives every token and revocation action. 008 takes over
// through the same interface.
type AuditSink interface {
	Write(r Record) error
}

// FileSink is the append-only, hash-chained audit file of R-16: one JSON
// record per line, O_APPEND, mode 0600, fsync after each record, never
// rewritten. A file ends with its month, or at AuditFileMax, and is deleted
// whole once Limits say so; the record that is written before says which
// period is gone (008 R-10).
//
// Several processes may append to one directory: each append holds a file
// lock and continues after the last record of any of them (003 R-20).
type FileSink struct {
	// MaxFileBytes defaults to AuditFileMax; tests lower it.
	MaxFileBytes int64
	// Limits say how many bytes and for how long. Without them nothing is
	// deleted: only the collector does.
	Limits func() (bytes int64, keep time.Duration)
	// Deleted, when it is set, is called after records were deleted.
	Deleted func(Expired)
	// Written, when it is set, gets each line of this process.
	Written func(Record)

	mu    sync.Mutex
	dir   string
	idx   int
	size  int64
	cut   bool // its last line is not complete
	month string
	prev  chain.Link

	oldest  auditFile // whose time is known
	ends    time.Time // of its last record
	waiting time.Time // before it, deleting is not tried again
}

// OpenAudit opens the audit directory under the state directory, creating
// it with mode 0700, and continues the chain of the last file.
func OpenAudit(stateDir string) (*FileSink, error) {
	dir := filepath.Join(stateDir, AuditDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &FileSink{dir: dir, idx: 1, MaxFileBytes: AuditFileMax}
	files, err := auditFiles(dir)
	if err == nil {
		err = s.sync(files)
	}
	if _, ok := chain.End(dir); err == nil && !ok && len(files) > 0 {
		_ = chain.SetEnd(dir, s.prev) // a version before 008 left none
	}
	return s, err
}

// sync finds the end of the chain. The files are read only when they are not
// as this process left them.
func (s *FileSink) sync(files []auditFile) error {
	if len(files) == 0 {
		var err error
		s.idx, s.size, s.cut, s.month = 1, 0, false, ""
		s.prev, err = chain.Continue(s.dir, nil, chain.Link{})
		return err
	}
	last := files[len(files)-1]
	if last.n == s.idx && last.size == s.size {
		return nil
	}
	s.month, s.prev = "", chain.Link{}
	for i := len(files) - 1; i >= 0; i-- {
		b, err := os.ReadFile(filepath.Join(s.dir, files[i].name))
		if err != nil {
			return err
		}
		lines := chain.Whole(b)
		if i == len(files)-1 {
			s.idx, s.size, s.cut = last.n, int64(len(b)), len(lines) < len(b)
		}
		if line := lastLine(lines); line != nil {
			var r Record
			if json.Unmarshal(line, &r) == nil {
				s.month = month(r.At)
			}
			s.prev = chain.Of(line)
			break
		}
	}
	names := make([]string, len(files))
	for i := range files {
		names[i] = files[i].name
	}
	var err error
	s.prev, err = chain.Continue(s.dir, names, s.prev)
	return err
}

func month(t time.Time) string { return t.UTC().Format("2006-01") }

// lastLine returns the last of some complete lines, nil when there is none.
func lastLine(b []byte) []byte {
	b = bytes.TrimRight(b, "\n")
	if len(b) == 0 {
		return nil
	}
	return b[bytes.LastIndexByte(b, '\n')+1:]
}

type auditFile struct {
	name string
	n    int
	size int64
}

func auditFiles(dir string) ([]auditFile, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []auditFile
	for _, e := range ents {
		name := e.Name()
		if !strings.HasPrefix(name, auditPrefix) || !strings.HasSuffix(name, auditSuffix) {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, auditPrefix), auditSuffix))
		if err != nil || n < 1 {
			continue
		}
		st, err := e.Info()
		if errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, err
		}
		out = append(out, auditFile{name, n, st.Size()})
	}
	slices.SortFunc(out, func(a, b auditFile) int { return a.n - b.n })
	return out, nil
}

func fileName(n int) string { return fmt.Sprintf("%s%04d%s", auditPrefix, n, auditSuffix) }

// Write appends one record, chained to the previous line. Any failure is
// AZ-1152: the caller refuses the action.
func (s *FileSink) Write(r Record) error {
	err := s.locked(func(files []auditFile) error {
		s.expire(files, r.At)
		return s.append(r)
	})
	if err == nil && s.Written != nil {
		s.Written(r)
	}
	return err
}

// Clean deletes the files that Limits do not allow, when nobody writes.
func (s *FileSink) Clean(now time.Time) error {
	return s.locked(func(files []auditFile) error { s.expire(files, now); return nil })
}

func (s *FileSink) locked(fn func([]auditFile) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	lock, err := filelock.Wait(context.Background(), filepath.Join(s.dir, AuditLock), auditWait)
	if err == nil {
		defer lock.Close()
		var files []auditFile
		if files, err = auditFiles(s.dir); err == nil {
			if err = s.sync(files); err == nil {
				err = fn(files)
			}
		}
	}
	if err != nil {
		return errcode.Wrap(errcode.CollectorAuditUnwritable, err, err.Error())
	}
	return nil
}

func (s *FileSink) append(r Record) error {
	r.Prev = s.prev.String()
	line, err := json.Marshal(r)
	if err != nil {
		return err
	}
	idx := s.idx
	if s.size > 0 && (s.cut || s.size+int64(len(line))+1 > s.MaxFileBytes || s.month != month(r.At)) {
		idx++
	}
	path := filepath.Join(s.dir, fileName(idx))
	_, isNew := os.Lstat(path)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	if isNew != nil {
		err = filelock.MatchOwner(path)
	}
	_, werr := f.Write(append(line, '\n'))
	werr = errors.Join(err, werr)
	serr := f.Sync()
	cerr := f.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		return err
	}
	if idx != s.idx {
		s.idx, s.size = idx, 0
	}
	s.cut, s.month = false, month(r.At)
	s.size += int64(len(line)) + 1
	s.prev = chain.Of(line)
	_ = chain.SetEnd(s.dir, s.prev) // the record is written: the action goes on
	return nil
}

// expire deletes the oldest files, but never the one that is written. The
// record of it goes first: when it cannot be written, nothing is deleted.
func (s *FileSink) expire(files []auditFile, now time.Time) {
	if s.Limits == nil || now.Before(s.waiting) {
		return
	}
	limit, keep := s.Limits()
	total := int64(0)
	for _, f := range files {
		total += f.size
	}
	for _, x := range []struct {
		reason string
		over   func(auditFile) bool
	}{
		{ExpiredByAge, func(f auditFile) bool {
			if f.n != s.oldest.n || s.ends.IsZero() {
				s.oldest, s.ends = f, time.Time{}
				if d, ok := s.read(f); ok {
					s.ends = d.To
				}
			}
			return !s.ends.IsZero() && now.Sub(s.ends) > keep
		}},
		{ExpiredBySize, func(auditFile) bool { return total > limit-s.MaxFileBytes/16 }}, // with room for the next ones
	} {
		var gone Expired
		n := 0
		for n < len(files)-1 && x.over(files[n]) {
			d, _ := s.read(files[n])
			if gone.From.IsZero() {
				gone.From = d.From
			}
			if gone.Records += d.Records; !d.To.IsZero() {
				gone.To, gone.Last = d.To, d.Last
			}
			total -= files[n].size
			n++
		}
		if n == 0 {
			continue
		}
		gone.Reason = x.reason
		const day = "2006-01-02"
		err := s.append(Record{
			At: now, Actor: state.Actor{User: "aztarn", UID: uint32(max(os.Getuid(), 0))}, Action: ActionAuditExpired, Target: gone.From.Format(day) + "/" + gone.To.Format(day),
			Result: ResultOK, Expired: &gone,
		})
		for _, f := range files[:n] {
			if err == nil {
				err = os.Remove(filepath.Join(s.dir, f.name))
			}
		}
		if err != nil { // the record that follows says if none can be written
			s.waiting = now.Add(time.Hour)
			return
		}
		files = files[n:]
		if s.Deleted != nil {
			s.Deleted(gone)
		}
	}
}

// read says what a file has.
func (s *FileSink) read(f auditFile) (d Expired, ok bool) {
	b, err := os.ReadFile(filepath.Join(s.dir, f.name))
	if err != nil {
		return d, false
	}
	lines := chain.Whole(b)
	last := lastLine(lines)
	if last == nil {
		return d, false
	}
	var from, to Record
	first, _, _ := bytes.Cut(lines, []byte("\n"))
	if json.Unmarshal(last, &to) != nil {
		return d, false
	}
	if json.Unmarshal(first, &from) != nil {
		from = to
	}
	return Expired{From: from.At, To: to.At, Records: bytes.Count(lines, []byte("\n")), Last: chain.Of(last).String()}, true
}

// Tail is the file that is written, and how long it is: what another process
// adds makes it longer.
func (s *FileSink) Tail() (name string, size int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.size == 0 {
		return "", 0
	}
	return fileName(s.idx), s.size
}

// Verification is the result of checking the audit chain (status --diag).
type Verification struct {
	Files    int    `json:"files"`
	Records  int    `json:"records"`
	Verified bool   `json:"verified"`
	Error    string `json:"error,omitempty"` // file and line of the first break
}

// VerifyAudit checks every record of the audit directory: each line must
// decode and carry the SHA-256 of the line before it. The oldest files can be
// gone when a later record says so, with the hash of their last one.
func VerifyAudit(stateDir string) Verification {
	for range 3 {
		if v, changed := verifyAudit(filepath.Join(stateDir, AuditDir)); !changed {
			return v
		}
	}
	return Verification{Error: "the files change all the time"}
}

func verifyAudit(dir string) (v Verification, changed bool) {
	w := chain.Begin(dir)
	defer func() { v.Records = w.Records }()
	files, err := auditFiles(dir)
	if errors.Is(err, os.ErrNotExist) {
		return Verification{Verified: true}, false
	}
	if err != nil {
		return Verification{Error: err.Error()}, false
	}
	v.Files = len(files)
	first := w.Prev.String()
	gone := map[string]bool{first: true}
	for i, af := range files {
		if af.n != files[0].n+i {
			v.Error = fmt.Sprintf("%s: file %s missing", af.name, fileName(files[0].n+i))
			return v, false
		}
		b, err := os.ReadFile(filepath.Join(dir, af.name))
		if errors.Is(err, os.ErrNotExist) { // deleted meanwhile
			return v, true
		}
		if err != nil {
			v.Error = err.Error()
			return v, false
		}
		if v.Error = chain.Verify(bytes.NewReader(chain.Whole(b)), af.name, AuditFileMax, func(line []byte) (string, error) {
			var r Record
			err := json.Unmarshal(line, &r)
			if r.Expired != nil && r.Action == ActionAuditExpired {
				gone[r.Expired.Last] = true
			}
			if w.Records == 0 && err == nil {
				first = r.Prev
				return w.Prev.String(), nil
			}
			return r.Prev, err
		}, w); v.Error != "" {
			return v, false
		}
	}
	if !gone[first] {
		v.Error = files[0].name + ":1: the records before it were removed"
		return v, false
	}
	if v.Error, changed = w.Missing(gone); changed || v.Error != "" {
		return v, changed
	}
	v.Verified = true
	return v, false
}
