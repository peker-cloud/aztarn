// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package admin

import (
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

	ResultOK      = "ok"
	ResultRefused = "refused"
)

// Bounds of the audit files (research R-16).
const (
	AuditDir      = "audit"
	AuditFileMax  = 16 << 20
	AuditMaxFiles = 16
	auditPrefix   = "audit-"
	auditSuffix   = ".jsonl"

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
	Prev     string        `json:"prev_sha256"` // hex SHA-256 of the previous line; zeros first
}

// AuditedToken is an API token without anything of its secret.
type AuditedToken struct {
	Name        string              `json:"name"`
	Permissions []access.Permission `json:"permissions"`
	Before      []access.Permission `json:"permissions_before,omitempty"` // of a change
	Nodes       []string            `json:"nodes"`                        // empty: every node
	ExpiresAt   time.Time           `json:"expires_at"`
}

// AuditSink receives every token and revocation action. 008 takes over
// through the same interface.
type AuditSink interface {
	Write(r Record) error
}

// ErrAuditFull: the audit files reached AuditMaxFiles.
var ErrAuditFull = errors.New("audit storage full")

// FileSink is the append-only, hash-chained audit file of R-16: one JSON
// record per line, O_APPEND, mode 0600, fsync after each record, never
// rewritten; files rotate at AuditFileMax and at most AuditMaxFiles are
// kept, after which every write is refused.
//
// Several processes may append to one directory: each append holds a file
// lock and continues after the last record of any of them (003 R-20).
type FileSink struct {
	// MaxFileBytes and MaxFiles default to AuditFileMax and AuditMaxFiles;
	// tests lower them.
	MaxFileBytes int64
	MaxFiles     int

	mu   sync.Mutex
	dir  string
	idx  int
	size int64
	prev chain.Link
}

// OpenAudit opens the audit directory under the state directory, creating
// it with mode 0700, and continues the chain of the last file.
func OpenAudit(stateDir string) (*FileSink, error) {
	dir := filepath.Join(stateDir, AuditDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &FileSink{dir: dir, idx: 1, MaxFileBytes: AuditFileMax, MaxFiles: AuditMaxFiles}
	return s, s.sync()
}

// sync finds the end of the chain. The files are read only when they are not
// as this process left them.
func (s *FileSink) sync() error {
	files, err := auditFiles(s.dir)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		s.idx, s.size, s.prev = 1, 0, chain.Link{}
		return nil
	}
	last := files[len(files)-1]
	st, err := os.Stat(filepath.Join(s.dir, last.name))
	if err != nil || last.n == s.idx && st.Size() == s.size {
		return err
	}
	b, err := os.ReadFile(filepath.Join(s.dir, last.name))
	if err != nil {
		return err
	}
	s.idx, s.size = last.n, int64(len(b))
	link, ok := chain.Last(b)
	if !ok && len(files) > 1 {
		if b, err = os.ReadFile(filepath.Join(s.dir, files[len(files)-2].name)); err != nil {
			return err
		}
		link, _ = chain.Last(b)
	}
	s.prev = link
	return nil
}

type auditFile struct {
	name string
	n    int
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
		out = append(out, auditFile{name: name, n: n})
	}
	slices.SortFunc(out, func(a, b auditFile) int { return a.n - b.n })
	return out, nil
}

func fileName(n int) string { return fmt.Sprintf("%s%04d%s", auditPrefix, n, auditSuffix) }

// Write appends one record, chained to the previous line. Any failure is
// AZ-1152: the caller refuses the action.
func (s *FileSink) Write(r Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	lock, err := filelock.Wait(context.Background(), filepath.Join(s.dir, AuditLock), auditWait)
	if err != nil {
		return errcode.Wrap(errcode.CollectorAuditUnwritable, err, err.Error())
	}
	defer lock.Close()
	if err := s.sync(); err != nil {
		return errcode.Wrap(errcode.CollectorAuditUnwritable, err, err.Error())
	}
	r.Prev = s.prev.String()
	line, err := json.Marshal(r)
	if err != nil {
		return errcode.Wrap(errcode.CollectorAuditUnwritable, err, err.Error())
	}
	idx := s.idx
	if s.size > 0 && s.size+int64(len(line))+1 > s.MaxFileBytes {
		idx++
	}
	if idx > s.MaxFiles {
		return errcode.Wrap(errcode.CollectorAuditUnwritable, ErrAuditFull, ErrAuditFull.Error())
	}
	path := filepath.Join(s.dir, fileName(idx))
	_, isNew := os.Lstat(path)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return errcode.Wrap(errcode.CollectorAuditUnwritable, err, err.Error())
	}
	if isNew != nil {
		err = filelock.MatchOwner(path)
	}
	_, werr := f.Write(append(line, '\n'))
	werr = errors.Join(err, werr)
	serr := f.Sync()
	cerr := f.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		return errcode.Wrap(errcode.CollectorAuditUnwritable, err, err.Error())
	}
	if idx != s.idx {
		s.idx, s.size = idx, 0
	}
	s.size += int64(len(line)) + 1
	s.prev = chain.Of(line)
	return nil
}

// Verification is the result of checking the audit chain (status --diag).
type Verification struct {
	Files    int    `json:"files"`
	Records  int    `json:"records"`
	Verified bool   `json:"verified"`
	Error    string `json:"error,omitempty"` // file and line of the first break
}

// VerifyAudit checks every record of the audit directory: each line must
// decode and carry the SHA-256 of the line before it.
func VerifyAudit(stateDir string) Verification {
	dir := filepath.Join(stateDir, AuditDir)
	files, err := auditFiles(dir)
	if errors.Is(err, os.ErrNotExist) {
		return Verification{Verified: true}
	}
	if err != nil {
		return Verification{Error: err.Error()}
	}
	v := Verification{Files: len(files)}
	var prev chain.Link
	for i, af := range files {
		if af.n != i+1 {
			v.Error = fmt.Sprintf("%s: file %s missing", af.name, fileName(i+1))
			return v
		}
		f, err := os.Open(filepath.Join(dir, af.name))
		if err != nil {
			v.Error = err.Error()
			return v
		}
		msg := chain.Verify(f, af.name, AuditFileMax, prevOf, &prev, &v.Records)
		f.Close()
		if msg != "" {
			v.Error = msg
			return v
		}
	}
	v.Verified = true
	return v
}

func prevOf(line []byte) (string, error) {
	var r Record
	err := json.Unmarshal(line, &r)
	return r.Prev, err
}
