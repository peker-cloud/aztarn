// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package chain links the lines of append-only files: each record holds the
// SHA-256 of the line before it, so that one that was removed or edited
// shows. The audit of administrative actions (spec 002 R-16) and the access
// record (spec 004 R-21) use it.
package chain

import (
	"bufio"
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/peker-cloud/aztarn/internal/filelock"
)

// Link is the SHA-256 of a line without its end. The first record of all
// holds the zero value.
type Link [sha256.Size]byte

// Of returns the link to a line.
func Of(line []byte) Link { return sha256.Sum256(line) }

// String is the form that a record holds.
func (l Link) String() string { return hex.EncodeToString(l[:]) }

// Last returns the link to the last line of a file; ok is false when it has
// none.
func Last(b []byte) (l Link, ok bool) {
	b = bytes.TrimRight(b, "\n")
	if len(b) == 0 {
		return l, false
	}
	return Of(b[bytes.LastIndexByte(b, '\n')+1:]), true
}

// Whole returns the lines of b that are complete. A power failure can cut the
// last one, which is then not a record.
func Whole(b []byte) []byte { return b[:bytes.LastIndexByte(b, '\n')+1] }

// EndFile is the file of a directory with the link to its newest record,
// which no other record holds yet (spec 008 R-10).
const EndFile = "end"

// End returns what the end file of a directory says; ok is false without one.
func End(dir string) (l Link, ok bool) {
	b, err := os.ReadFile(filepath.Join(dir, EndFile))
	if err != nil {
		return l, false
	}
	n, err := hex.Decode(l[:], bytes.TrimSpace(b[:min(len(b), 2*len(l)+2)]))
	return l, err == nil && n == len(l)
}

// SetEnd writes the end file, in place, once the record is on the disk. An
// earlier end is valid too, so a failure loses nothing but the check of the
// newest records.
func SetEnd(dir string, l Link) error {
	path := filepath.Join(dir, EndFile)
	_, missing := os.Lstat(path)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	if missing != nil {
		err = filelock.MatchOwner(path)
	}
	_, werr := f.WriteString(l.String() + "\n")
	return errors.Join(err, werr, f.Close())
}

// Continue returns the link for the next record of a directory: that of the
// last line, unless no line of the files, the oldest first, is the one of the
// end file. Then it is that of the end file, so that what was changed shows
// in every verification from then on.
func Continue(dir string, files []string, last Link) (Link, error) {
	end, ok := End(dir)
	if !ok || end == last {
		return last, nil
	}
	for i := len(files) - 1; i >= 0; i-- {
		b, err := os.ReadFile(filepath.Join(dir, files[i]))
		if err != nil {
			return last, err
		}
		for line := range bytes.Lines(Whole(b)) {
			if Of(bytes.TrimSuffix(line, []byte("\n"))) == end {
				return last, nil
			}
		}
	}
	return end, nil
}

// Walk is how far a verification got.
type Walk struct {
	Prev    Link // to the last line
	Records int

	dir     string
	end     Link
	pending bool // the end was not found yet
	at      string
}

// Begin starts the verification of a directory. It has to come before its
// files are listed: they only grow, so they have the end that is read here.
func Begin(dir string) *Walk {
	w := &Walk{dir: dir}
	w.end, w.pending = End(dir)
	return w
}

// Missing says that the newest record is not there, after all the files;
// empty when it is. gone are the ends of what was deleted by its age. changed
// tells that the end is another one meanwhile: the verification is repeated.
func (w *Walk) Missing(gone map[string]bool) (where string, changed bool) {
	if !w.pending || gone[w.end.String()] {
		return "", false
	}
	if now, ok := End(w.dir); !ok || now != w.end {
		return "", true
	}
	return cmp.Or(w.at, EndFile) + ": the newest records were removed or edited", false
}

// Verify checks that every line of a file, named name, decodes and holds the
// link to the one before it, and moves w on. decode returns the link that a
// line holds. The result says where the first break is; empty when there is
// none.
func Verify(r io.Reader, name string, longest int, decode func(line []byte) (prev string, err error), w *Walk) string {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), longest)
	for n := 1; sc.Scan(); n++ {
		held, err := decode(sc.Bytes())
		if err != nil {
			return fmt.Sprintf("%s:%d: record does not decode", name, n)
		}
		if held != w.Prev.String() {
			return fmt.Sprintf("%s:%d: chain broken (a record was removed or edited)", name, n)
		}
		w.Prev = Of(sc.Bytes())
		w.Records++
		w.at = fmt.Sprintf("%s:%d", name, n)
		w.pending = w.pending && w.Prev != w.end
	}
	if err := sc.Err(); err != nil {
		return fmt.Sprintf("%s: %v", name, err)
	}
	return ""
}
