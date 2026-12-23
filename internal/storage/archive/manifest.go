// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package archive

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Version is the version of the layout (contracts/archive-layout.md).
const Version = 1

const (
	maxManifest = 4 << 20
	maxFiles    = 10_000 // of a table: their numbers have four digits
	root        = "v1/"
	schemaKey   = root + "schema/call.v1.proto"
)

// Manifest tells what the archive holds of a day.
type Manifest struct {
	V         int       `json:"v"`
	Day       string    `json:"day"`
	CreatedAt time.Time `json:"created_at"`
	Aztarn    string    `json:"aztarn"`
	// Schema is the version of the detail columns, call.vN.
	Schema int `json:"schema"`
	// Types has an entry for each table.
	Types map[string]Entry `json:"types"`
}

// Entry is one table of a day.
type Entry struct {
	Rows    int64  `json:"rows"`
	Content string `json:"content_sha256"`
	Files   []File `json:"files"`
}

// File is one Parquet file. Key is relative to the prefix.
type File struct {
	Key    string `json:"key"`
	Bytes  int64  `json:"bytes"`
	Rows   int64  `json:"rows"`
	SHA256 string `json:"sha256"`
}

func fileKey(table string, d storage.Date, n int) string {
	return fmt.Sprintf("%s%s/day=%s/part-%04d.parquet", root, table, d, n)
}

func manifestKey(d storage.Date) string { return root + "manifest/day=" + d.String() + ".json" }

func isSum(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == sha256.Size && hex.EncodeToString(b) == s
}

func tableNamed(name string) *storage.DayTable {
	for i := range storage.DayTables {
		if storage.DayTables[i].Name == name {
			return &storage.DayTables[i]
		}
	}
	return nil
}

// parseManifest reads the manifest of a day. Keys must be exactly those of
// the layout: nothing else of the bucket is ever read.
func parseManifest(b []byte, d storage.Date) (*Manifest, error) {
	if len(b) > maxManifest {
		return nil, fmt.Errorf("a manifest of more than %d MiB", maxManifest>>20)
	}
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	switch {
	case m.V != Version:
		return nil, fmt.Errorf("layout version %d; this version reads %d", m.V, Version)
	case m.Schema != calldetail.Schema:
		return nil, fmt.Errorf("detail schema %d; this version reads %d", m.Schema, calldetail.Schema)
	case m.Day != d.String():
		return nil, errors.New("the manifest of another day")
	case m.CreatedAt.IsZero():
		return nil, errors.New("no creation time")
	}
	for name, e := range m.Types {
		if tableNamed(name) == nil {
			return nil, fmt.Errorf("unknown type %q", name)
		}
		if err := e.check(name, d); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	for t, tables := range typesOf(&m) {
		if len(tables) != len(storage.TablesOf(t)) {
			return nil, fmt.Errorf("a part of %s is missing", t)
		}
	}
	return &m, nil
}

func (e *Entry) check(name string, d storage.Date) error {
	if e.Rows < 0 || !isSum(e.Content) || len(e.Files) > maxFiles {
		return errors.New("not a valid entry")
	}
	var rows int64
	for i, f := range e.Files {
		if f.Key != fileKey(name, d, i) {
			return fmt.Errorf("unexpected key %q", f.Key)
		}
		if f.Bytes < 1 || f.Bytes > 2*maxFile || f.Rows < 1 || f.Rows > e.Rows-rows || !isSum(f.SHA256) {
			return fmt.Errorf("file %d is not valid", i)
		}
		rows += f.Rows
	}
	if rows != e.Rows {
		return fmt.Errorf("the files have %d rows, the entry %d", rows, e.Rows)
	}
	return nil
}

// typesOf groups the entries by data type.
func typesOf(m *Manifest) map[storage.DayType]map[string]Entry {
	out := map[storage.DayType]map[string]Entry{}
	for name, e := range m.Types {
		t := tableNamed(name).Type
		if out[t] == nil {
			out[t] = map[string]Entry{}
		}
		out[t][name] = e
	}
	return out
}

// typeChecksum is the content checksum of a data type: that of its table,
// or the SHA-256 of those of its tables in their order.
func typeChecksum(t storage.DayType, entries map[string]Entry) (sum [32]byte) {
	var all []byte
	for _, table := range storage.TablesOf(t) {
		b, _ := hex.DecodeString(entries[table.Name].Content) // checked, or our own
		all = append(all, b...)
	}
	if len(all) == len(sum) {
		return [32]byte(all)
	}
	return sha256.Sum256(all)
}
