// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assets

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"maps"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/peker-cloud/aztarn/internal/i18n"
)

//go:embed css/*.css js/*.js img/*.svg
var embedded embed.FS

var types = map[string]string{
	".css": "text/css; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".svg": "image/svg+xml",
}

// set are the files by their name, without a directory: a script imports
// another one by its relative name.
type set struct {
	hash  string
	files map[string]*file
}

type file struct {
	kind string
	body []byte
	gzip func() []byte // compressed once, when it is first asked for
}

var served = sync.OnceValue(func() *set {
	files := map[string][]byte{}
	err := fs.WalkDir(embedded, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := embedded.ReadFile(name)
		files[path.Base(name)] = b
		return err
	})
	if err != nil {
		panic(err) // embedded
	}
	for _, lang := range i18n.Languages {
		files["text-"+lang+".js"] = texts(lang)
	}
	return newSet(files)
})

// texts is the script file with the texts of a language: only those that
// scripts use.
func texts(lang string) []byte {
	m := map[string]string{}
	for _, key := range i18n.Keys(lang) {
		if strings.HasPrefix(key, "ui.js.") {
			m[key], _ = i18n.Lookup(lang, key)
		}
	}
	b, err := json.Marshal(m)
	if err != nil {
		panic(err) // texts
	}
	return append(append([]byte("export default "), b...), ";\n"...)
}

func newSet(files map[string][]byte) *set {
	s := &set{files: map[string]*file{}}
	h := sha256.New()
	for _, name := range slices.Sorted(maps.Keys(files)) {
		b := files[name]
		var length [8]byte
		binary.BigEndian.PutUint64(length[:], uint64(len(b)))
		h.Write([]byte(name + "\x00"))
		h.Write(length[:])
		h.Write(b)
		s.files[name] = &file{kind: types[path.Ext(name)], body: b, gzip: sync.OnceValue(func() []byte {
			var out bytes.Buffer
			w, _ := gzip.NewWriterLevel(&out, gzip.BestCompression)
			_, _ = w.Write(b) // to memory
			_ = w.Close()
			return out.Bytes()
		})}
	}
	s.hash = hex.EncodeToString(h.Sum(nil))[:16]
	return s
}

// Hash is the fingerprint of all files. It is a part of their address, so a
// browser never mixes files of two versions.
func Hash() string { return served().hash }

// Serve answers with a file. compressed tells whether the requester accepts
// gzip.
func Serve(w http.ResponseWriter, hash, name string, compressed bool) {
	served().serve(w, hash, name, compressed)
}

func (s *set) serve(w http.ResponseWriter, hash, name string, compressed bool) {
	f, ok := s.files[name]
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	if !ok || hash != s.hash {
		// A page of an earlier version asks for files that are gone.
		h.Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNotFound)
		return
	}
	h.Set("Cache-Control", "public, max-age=31536000, immutable")
	h.Set("Content-Type", f.kind)
	h.Set("Vary", "Accept-Encoding")
	b := f.body
	if compressed {
		h.Set("Content-Encoding", "gzip")
		b = f.gzip()
	}
	h.Set("Content-Length", strconv.Itoa(len(b)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b) // the requester can leave
}
