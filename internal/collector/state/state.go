// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Limits of data-model.md.
const (
	MaxNodeID = 64 // Node.id, Enrollment token.node_name
)

// Names of the files of the store (research R-05).
const (
	FileCAKey      = "ca.key"
	FileCACert     = "ca.crt"
	FileServerKey  = "server.key"
	FileServerCert = "server.crt"
	FileCursorKey  = "cursor.key" // signs the cursors of searches (004 R-08)
	// API tokens, with the hashes of their secrets, and when each was last
	// used (004 R-18).
	FileAPITokens   = "api-tokens.json"
	FileAPITokenUse = "api-token-use.json"
	// FileSavedSearches has the saved searches (004 FR-009).
	FileSavedSearches = "saved-searches.json"
	// FileSessions has the sessions of the web interface, with the hashes of
	// their secrets (005 R-04). It is in no backup.
	FileSessions = "sessions.json"
	// FilePreferences has what each person chose for the web interface (005
	// FR-028).
	FilePreferences = "preferences.json"
	// FileDefinitions has the trunks and the rules that an administrator
	// defined, and FileSuppressions the rules that are suppressed for a time
	// (006 R-08).
	FileDefinitions  = "definitions.json"
	FileSuppressions = "suppressions.json"
	// FileAccounts has the people, their roles, and the hashes of their
	// passwords; FileAccountUse, when each signed in last (008 R-02).
	FileAccounts   = "accounts.json"
	FileAccountUse = "account-use.json"
	fileNodes      = "nodes.json"
	fileTokens     = "tokens.json"
	tempPrefix     = ".tmp-"
)

// ErrDirMode: the directory is missing or readable by others (AZ-1101).
var ErrDirMode = errors.New("state directory missing or with permissions wider than 0700")

var nodeIDRe = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[a-z0-9-]{1,64}$`) })

// ValidNodeID reports whether id is a valid agent node ID.
func ValidNodeID(id string) bool { return nodeIDRe().MatchString(id) }

// Revocation of a node.
type Revocation struct {
	At    time.Time `json:"at"`
	Actor string    `json:"actor"`
}

// Cert is the current certificate of an agent node.
type Cert struct {
	Serial   string    `json:"serial"` // hex
	NotAfter time.Time `json:"not_after"`
}

// NodeRecord is the persisted part of data-model.md Node.
type NodeRecord struct {
	ID             string      `json:"id"`
	Kind           string      `json:"kind"` // agent
	FirstEnrolled  time.Time   `json:"first_enrolled"`
	Cert           Cert        `json:"cert"`
	Revoked        *Revocation `json:"revoked,omitempty"`
	BootID         string      `json:"boot_id,omitempty"`
	LastAppliedSeq uint64      `json:"last_applied_seq,omitempty"`
}

// Kinds of Actor.
const (
	ActorProcess = "process" // of the server: a command through the socket
	ActorToken   = "token"
	ActorUser    = "user"
)

// Actor is who performed an administrative action.
type Actor struct {
	Kind string
	// ID of the token or account. UID is that of a process.
	ID  string
	UID uint32
	// User is the name: of the account of the system that ran the process, of
	// the token, or of the person.
	User string
	// From and Client say where a request came from.
	From, Client string
	// Token is the ID of the token through which a person acted.
	Token string
}

type actorJSON struct {
	Kind     string  `json:"kind,omitempty"`
	ID       string  `json:"id,omitempty"`
	UID      *uint32 `json:"uid,omitempty"`
	User     string  `json:"user"`
	APIToken string  `json:"api_token,omitempty"` // as before 008
	From     string  `json:"from,omitempty"`
	Client   string  `json:"client,omitempty"`
	Token    string  `json:"token,omitempty"`
}

// MarshalJSON leaves the UID out where there is none: 0 would name root.
func (a Actor) MarshalJSON() ([]byte, error) {
	out := actorJSON{Kind: a.Kind, ID: a.ID, User: a.User, From: a.From, Client: a.Client, Token: a.Token}
	switch a.Kind {
	case ActorUser:
	case ActorToken:
		out.APIToken = a.ID
	default:
		out.Kind, out.UID = ActorProcess, &a.UID
	}
	return json.Marshal(out)
}

// UnmarshalJSON reads also what the versions before 008 wrote.
func (a *Actor) UnmarshalJSON(b []byte) error {
	var in actorJSON
	if err := json.Unmarshal(b, &in); err != nil {
		return err
	}
	*a = Actor{Kind: in.Kind, ID: in.ID, User: in.User, From: in.From, Client: in.Client, Token: in.Token}
	if in.UID != nil {
		a.UID = *in.UID
	}
	if a.Kind == "" {
		a.Kind = ActorProcess
		if in.APIToken != "" {
			a.Kind, a.ID = ActorToken, in.APIToken
		}
	}
	return nil
}

// Bare is an actor as it is kept beside what they made: without where they
// were.
func (a Actor) Bare() Actor {
	a.From, a.Client = "", ""
	return a
}

// String names the actor in one word or two.
func (a Actor) String() string {
	if a.Kind == ActorToken {
		return "API token " + a.ID
	}
	return a.User
}

// TokenRecord is data-model.md Enrollment token. The secret itself is
// never stored.
type TokenRecord struct {
	ID           []byte     `json:"id"` // 16 bytes
	SecretSHA256 []byte     `json:"secret_sha256"`
	CreatedAt    time.Time  `json:"created_at"`
	ExpiresAt    time.Time  `json:"expires_at"`
	NodeName     string     `json:"node_name,omitempty"`
	CreatedBy    Actor      `json:"created_by"`
	UsedAt       *time.Time `json:"used_at,omitempty"`
	NodeID       string     `json:"node_id,omitempty"`
}

// State is the collector's persistent state (research R-05). 003 may
// provide a database implementation when several collectors share it.
type State interface {
	Nodes() ([]NodeRecord, error)
	SaveNodes([]NodeRecord) error
	Tokens() ([]TokenRecord, error)
	SaveTokens([]TokenRecord) error
	// ReadSecret and WriteSecret hold the CA and server keys and
	// certificates; keys are written with mode 0600.
	ReadSecret(name string) ([]byte, error)
	WriteSecret(name string, data []byte) error
}

// Files is the file implementation of State.
type Files struct {
	dir string
	mu  sync.Mutex
}

var _ State = (*Files)(nil)

// checkModes is false where file modes do not carry permissions.
var checkModes = runtime.GOOS != "windows"

// Open checks dir (it must exist, be a directory and have no group or
// other permissions) and removes temp files left by an interrupted write.
func Open(dir string) (*Files, error) {
	fi, err := os.Stat(dir)
	if err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("%w: %s", ErrDirMode, dir)
	}
	if checkModes && fi.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%w: %s has mode %04o", ErrDirMode, dir, fi.Mode().Perm())
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), tempPrefix) {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
	return &Files{dir: dir}, nil
}

// Dir returns the directory of the store.
func (f *Files) Dir() string { return f.dir }

// Nodes reads nodes.json; a missing file is an empty list.
func (f *Files) Nodes() ([]NodeRecord, error) {
	var out []NodeRecord
	if err := f.readJSON(fileNodes, &out); err != nil {
		return nil, err
	}
	for _, n := range out {
		if len(n.ID) > MaxNodeID || n.ID == "" {
			return nil, fmt.Errorf("%s: node ID %q longer than %d characters or empty", fileNodes, n.ID, MaxNodeID)
		}
	}
	return out, nil
}

// SaveNodes writes nodes.json atomically.
func (f *Files) SaveNodes(nodes []NodeRecord) error {
	for _, n := range nodes {
		if len(n.ID) > MaxNodeID || n.ID == "" {
			return fmt.Errorf("node ID %q longer than %d characters or empty", n.ID, MaxNodeID)
		}
	}
	return f.writeJSON(fileNodes, nodes)
}

// Tokens reads tokens.json; a missing file is an empty list.
func (f *Files) Tokens() ([]TokenRecord, error) {
	var out []TokenRecord
	if err := f.readJSON(fileTokens, &out); err != nil {
		return nil, err
	}
	for _, t := range out {
		if err := checkToken(t); err != nil {
			return nil, fmt.Errorf("%s: %w", fileTokens, err)
		}
	}
	return out, nil
}

// SaveTokens writes tokens.json atomically.
func (f *Files) SaveTokens(tokens []TokenRecord) error {
	for _, t := range tokens {
		if err := checkToken(t); err != nil {
			return err
		}
	}
	return f.writeJSON(fileTokens, tokens)
}

func checkToken(t TokenRecord) error {
	switch {
	case len(t.ID) != 16:
		return errors.New("token ID is not 16 bytes")
	case len(t.SecretSHA256) != 32:
		return errors.New("token hash is not 32 bytes")
	case len(t.NodeName) > MaxNodeID:
		return fmt.Errorf("token node name longer than %d characters", MaxNodeID)
	}
	return nil
}

// ReadSecret reads a file of the store.
func (f *Files) ReadSecret(name string) ([]byte, error) {
	return os.ReadFile(filepath.Join(f.dir, filepath.Base(name)))
}

// WriteSecret writes a file of the store atomically with mode 0600.
func (f *Files) WriteSecret(name string, data []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return writeAtomic(f.dir, filepath.Base(name), data)
}

func (f *Files) readJSON(name string, v any) error {
	b, err := os.ReadFile(filepath.Join(f.dir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

func (f *Files) writeJSON(name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return writeAtomic(f.dir, name, append(b, '\n'))
}

// writeAtomic writes to a temp file, syncs it and renames it over name,
// so a reader sees either the old or the new content.
func writeAtomic(dir, name string, data []byte) error {
	tmp, err := os.CreateTemp(dir, tempPrefix+name+"-")
	if err != nil {
		return err
	}
	done := false
	defer func() {
		if !done {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	if err := tmp.Chmod(0o600); err != nil && checkModes {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), filepath.Join(dir, name)); err != nil {
		return err
	}
	done = true
	syncDir(dir)
	return nil
}

// WriteAtomic replaces a file of a directory below the state directory: a
// reader sees the old or the new content, whole.
func WriteAtomic(dir, name string, data []byte) error { return writeAtomic(dir, name, data) }

func syncDir(dir string) {
	if !checkModes {
		return
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}
