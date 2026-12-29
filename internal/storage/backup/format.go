// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package backup writes and restores backups (spec 003 R-19): one file with
// the configuration, the state directory, the operational data and, when
// asked, the call data. contracts/backup-format.md describes it.
package backup

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"
	"time"

	"filippo.io/age"
	"github.com/klauspost/compress/zstd"

	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Version is the version of the format.
const Version = 1

// Names of the entries.
const (
	headerName    = "header.json"
	manifestName  = "manifest.json"
	configName    = "config/collector.yaml"
	secretsPrefix = "secrets/" // and the configuration key that names the file
	statePrefix   = "state/"
	opsPrefix     = "ops/"
	callsPrefix   = "calls/"
)

// Limits of what a restore reads into memory or writes as one file. The
// files of SQLite have none: the free space is checked for them.
const (
	maxHeader   = 1 << 20
	maxManifest = 64 << 20
	maxConfig   = 4 << 20
	maxSecret   = 1 << 20
	maxSecrets  = 1000
	maxState    = 64 << 20
	maxCopy     = 64 << 20
	maxEntries  = 1_000_000
	// maxWindow is the memory of the decompression.
	maxWindow = 32 << 20
)

// Header is the first entry.
type Header struct {
	Format    int       `json:"format"`
	Aztarn    string    `json:"aztarn"` // version that made the backup
	Engine    string    `json:"engine"` // storage.backend
	Schema    int       `json:"schema"` // 0 without a database
	CreatedAt time.Time `json:"created_at"`
	Options   struct {
		Calls   bool `json:"calls"`
		Secrets bool `json:"secrets"`
		// Standalone tells that the configuration has the defaults of
		// standalone mode.
		Standalone bool `json:"standalone"`
	} `json:"options"`
}

// Entry is one line of the manifest.
type Entry struct {
	storage.Part
	SHA256 hash `json:"sha256"`
}

// hash is written as hexadecimal text.
type hash [sha256.Size]byte

func (h hash) MarshalText() ([]byte, error) { return hex.AppendEncode(nil, h[:]), nil }

func (h *hash) UnmarshalText(b []byte) error {
	if len(b) != 2*len(h) {
		return errors.New("not a SHA-256")
	}
	_, err := hex.Decode(h[:], b)
	return err
}

type manifest struct {
	Entries []Entry `json:"entries"`
}

// writer writes the entries of a backup.
type writer struct {
	tar     *tar.Writer
	closers []io.Closer
	list    manifest
	at      time.Time
}

func newWriter(w io.Writer, to age.Recipient, at time.Time) (*writer, error) {
	out := &writer{at: at}
	if to != nil {
		e, err := age.Encrypt(w, to)
		if err != nil {
			return nil, err
		}
		out.closers = append(out.closers, e)
		w = e
	}
	z, err := zstd.NewWriter(w, zstd.WithEncoderConcurrency(1))
	if err != nil {
		return nil, err
	}
	out.closers = append(out.closers, z)
	out.tar = tar.NewWriter(z)
	out.closers = append(out.closers, out.tar)
	return out, nil
}

func (w *writer) entry(p storage.Part, r io.Reader) error {
	if err := w.tar.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: p.Name, Size: p.Size, Mode: 0o600, ModTime: w.at.Truncate(time.Second)}); err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(w.tar, h), r)
	if err == nil && n != p.Size {
		err = io.ErrUnexpectedEOF
	}
	if err != nil {
		return fmt.Errorf("%s: %w", p.Name, err)
	}
	w.list.Entries = append(w.list.Entries, Entry{Part: p, SHA256: hash(h.Sum(nil))})
	return nil
}

func (w *writer) bytes(name string, b []byte) error {
	return w.entry(storage.Part{Name: name, Size: int64(len(b))}, bytes.NewReader(b))
}

func (w *writer) json(name string, v any) error {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	return w.bytes(name, append(b, '\n'))
}

// close writes the manifest and ends the file.
func (w *writer) close() error {
	if err := w.json(manifestName, w.list); err != nil {
		return err
	}
	for i := len(w.closers) - 1; i >= 0; i-- {
		if err := w.closers[i].Close(); err != nil {
			return err
		}
	}
	return nil
}

// ErrDamaged is the cause of AZ-1242.
var ErrDamaged = errors.New("not a complete backup")

func damaged(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrDamaged}, args...)...)
}

// ErrKey tells that the key does not open the backup.
var ErrKey = errors.New("the key does not open this backup")

const ageMagic = "age-encryption.org/"

// Encrypted reports whether a backup starts as an encrypted one.
func Encrypted(r io.ReadSeeker) (bool, error) {
	b := make([]byte, len(ageMagic))
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return false, err
	}
	n, err := io.ReadFull(r, b)
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		err = nil
	}
	return string(b[:n]) == ageMagic, err
}

// open returns the tar stream of a backup from its start.
func open(r io.ReadSeeker, ids []age.Identity) (*zstd.Decoder, error) {
	enc, err := Encrypted(r)
	if err != nil {
		return nil, err
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	var in io.Reader = r
	switch {
	case enc && len(ids) == 0:
		return nil, fmt.Errorf("%w: it is encrypted", ErrKey)
	case !enc && len(ids) > 0:
		// Whoever could replace the file must not get it restored.
		return nil, damaged("it is not encrypted, and a key was given")
	case enc:
		if in, err = age.Decrypt(r, ids...); err != nil {
			if _, no := errors.AsType[*age.NoIdentityMatchError](err); no {
				return nil, ErrKey
			}
			return nil, damaged("%v", err)
		}
	}
	z, err := zstd.NewReader(in, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxWindow(maxWindow))
	if err != nil {
		return nil, damaged("%v", err)
	}
	return z, nil
}

var secretKey = regexp.MustCompile(`^[a-zA-Z0-9_-]+(\.[a-zA-Z0-9_-]+)*$`)

// limitOf checks the name of an entry and returns its size limit; 0 without
// one.
func limitOf(name string) (int64, error) {
	switch {
	case name == headerName:
		return maxHeader, nil
	case name == manifestName:
		return maxManifest, nil
	case name == configName:
		return maxConfig, nil
	}
	if path.Clean(name) != name || path.IsAbs(name) || strings.ContainsAny(name, "\\:\x00") {
		return 0, damaged("entry with the path %q", name)
	}
	for _, e := range strings.Split(name, "/") {
		if e == ".." || e == "." {
			return 0, damaged("entry with the path %q", name)
		}
	}
	switch prefix, rest, _ := strings.Cut(name, "/"); {
	case rest == "":
	case prefix+"/" == secretsPrefix && secretKey.MatchString(rest):
		return maxSecret, nil
	case prefix+"/" == statePrefix && alerts.IsHistory(rest):
		return 0, nil // its limit is of the configuration, and a day can have most of it
	case prefix+"/" == statePrefix:
		return maxState, nil
	case (prefix+"/" == opsPrefix || prefix+"/" == callsPrefix) && strings.HasSuffix(rest, ".db"):
		return 0, nil
	case prefix+"/" == opsPrefix || prefix+"/" == callsPrefix:
		return maxCopy, nil
	}
	return 0, damaged("unknown entry %q", name)
}

// entries reads the entries of a tar stream in their order. Only regular
// files with known names are accepted. io.EOF follows the manifest.
type entries struct {
	r    io.Reader
	tar  *tar.Reader
	seen map[string]bool
	// The current entry.
	name string
	size int64
	sum  interface {
		io.Writer
		Sum([]byte) []byte
	}
	left int64
}

func newEntries(r io.Reader) *entries {
	return &entries{r: r, tar: tar.NewReader(r), seen: map[string]bool{}}
}

func (e *entries) next() error {
	if e.left > 0 {
		return damaged("%s was not read", e.name)
	}
	if e.name == manifestName {
		return e.end()
	}
	h, err := e.tar.Next()
	if errors.Is(err, io.EOF) {
		return damaged("it has no manifest")
	}
	if err != nil {
		return damaged("%v", err)
	}
	if h.Typeflag != tar.TypeReg {
		return damaged("%q is not a regular file", h.Name)
	}
	for k := range h.PAXRecords {
		if strings.HasPrefix(k, "GNU.sparse.") { // any size without data
			return damaged("%q is a sparse file", h.Name)
		}
	}
	limit, err := limitOf(h.Name)
	switch {
	case err != nil:
		return err
	case limit > 0 && h.Size > limit:
		return damaged("%s has %d bytes, more than %d", h.Name, h.Size, limit)
	case e.seen[h.Name]:
		return damaged("%s is there twice", h.Name)
	case len(e.seen) == 0 && h.Name != headerName:
		return damaged("it does not start with its header")
	case len(e.seen) >= maxEntries:
		return damaged("more than %d entries", maxEntries)
	}
	e.seen[h.Name] = true
	e.name, e.size, e.left, e.sum = h.Name, h.Size, h.Size, sha256.New()
	return nil
}

// end reads to the end of the stream: its checksums are verified there.
func (e *entries) end() error {
	if _, err := e.tar.Next(); !errors.Is(err, io.EOF) {
		return damaged("something follows the manifest (%v)", err)
	}
	if n, err := io.Copy(io.Discard, io.LimitReader(e.r, 1)); err != nil || n > 0 {
		return damaged("something follows the manifest (%v)", err)
	}
	return io.EOF
}

// Read reads the current entry.
func (e *entries) Read(b []byte) (int, error) {
	if e.left == 0 {
		return 0, io.EOF
	}
	n, err := e.tar.Read(b)
	e.left -= int64(n)
	_, _ = e.sum.Write(b[:n]) // a hash returns no error
	if err != nil && (e.left > 0 || !errors.Is(err, io.EOF)) {
		return n, damaged("%s: %v", e.name, err)
	}
	return n, nil
}

func (e *entries) hash() hash { return hash(e.sum.Sum(nil)) }
