// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package archive

import (
	"bytes"
	"context"
	"crypto/md5" //nolint:gosec // the ETag of S3
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"reflect"
	"runtime"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/testkit/s3"
)

// rowOf returns a row of t; every third value that may be absent is.
func rowOf(t *storage.DayTable, n, block int) []any {
	r := rand.New(rand.NewPCG(uint64(n), 1))
	row := make([]any, len(t.Columns))
	for i, c := range t.Columns {
		if c.Nullable && (n+i)%3 == 0 {
			continue
		}
		switch c.Kind {
		case storage.ColUUID:
			var u [16]byte
			binary.BigEndian.PutUint64(u[:], uint64(n))
			row[i] = u
		case storage.ColTime:
			row[i] = int64(1_766_000_000_000_000 + n)
		case storage.ColInt:
			row[i] = r.Int64()
		case storage.ColBool:
			row[i] = n%2 == 0
		case storage.ColList:
			row[i] = [][]string{{}, {""}, {"PCMA", "OPUS", "PCMA"}}[n%3]
		case storage.ColBlock:
			b := make([]byte, block)
			for j := 0; j+8 <= block; j += 8 {
				binary.LittleEndian.PutUint64(b[j:], r.Uint64())
			}
			row[i] = b
		default:
			row[i] = fmt.Sprintf("señal %d", n%50)
		}
	}
	return row
}

func fileOf(t testing.TB, table *storage.DayTable, rows, block int, compression string, group int) []byte {
	t.Helper()
	var b bytes.Buffer
	w := newWriter(&b, table, compression, group)
	for n := range rows {
		if err := w.write(rowOf(table, n, block)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// Requirements: 003/FR-017
func TestParquetRoundTrip(t *testing.T) {
	for i := range storage.DayTables {
		table := &storage.DayTables[i]
		for _, c := range []struct {
			compression string
			rows, block int
		}{{"zstd", 1000, 300}, {"none", 1000, 300}, {"zstd", 40, 300 << 10}, {"none", 5, calldetail.MaxDecoded}} {
			b := fileOf(t, table, c.rows, c.block, c.compression, 64<<10)
			n := 0
			err := readFile(bytes.NewReader(b), int64(len(b)), table, func(row []any) error {
				if want := rowOf(table, n, c.block); !reflect.DeepEqual(row, want) {
					return fmt.Errorf("row %d differs", n)
				}
				n++
				return nil
			})
			if err != nil || n != c.rows {
				t.Errorf("%s, %+v: %d rows, %v", table.Name, c, n, err)
			}
		}
	}
}

// generated is a frozen day that is only made while it is read.
type generated struct {
	storage.Maintainer
	rows, block int
	entry       []byte
}

func (g *generated) Days(context.Context) ([]storage.Day, error) {
	return []storage.Day{{Type: storage.TypeDetail, Day: 20000, State: storage.DayFrozen}}, nil
}

func (g *generated) ReadDay(_ context.Context, t *storage.DayTable, _ storage.Date, _ bool, fn func([]any) error) error {
	if t.Name != "details" {
		return nil
	}
	for n := range g.rows {
		if err := fn(rowOf(t, n, g.block)); err != nil {
			return err
		}
	}
	return nil
}

func (g *generated) MarkArchived(_ context.Context, _ storage.DayType, _ storage.Date, _ [32]byte, entry []byte) error {
	g.entry = entry
	return nil
}

func uploaderFor(t *testing.T, endpoint string) *Uploader {
	t.Helper()
	cfg := config.Defaults()
	a := &cfg.Storage.Archive
	a.Endpoint, a.Region, a.Bucket, a.PathStyle, a.Compression = endpoint, s3.Region, s3.BucketName, true, "none"
	a.AccessKeyEnv, a.SecretKeyEnv = "S3_W", "S3_WS"
	u, err := NewUploader(cfg, config.Env{Getenv: func(k string) string {
		return map[string]string{"S3_W": s3.WriterKey, "S3_WS": s3.WriterSecret}[k]
	}}, clock.Real())
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// Requirements: 003/FR-017
func TestFilesAreBounded(t *testing.T) {
	srv := s3.New(t)
	u := uploaderFor(t, srv.URL)
	u.maxFile, u.maxGroup = 4<<20, 1<<20
	if _, err := u.Day(t.Context(), &generated{rows: 900, block: 10 << 10}, 20000, []storage.DayType{storage.TypeDetail}); err != nil {
		t.Fatal(err)
	}
	m, err := parseManifest(srv.Object(manifestKey(20000)), 20000)
	if err != nil {
		t.Fatal(err)
	}
	files := m.Types["details"].Files
	if len(files) < 2 {
		t.Fatalf("files %+v", files)
	}
	for _, f := range files {
		if f.Bytes > u.maxFile || int64(len(srv.Object(f.Key))) != f.Bytes {
			t.Errorf("%+v", f)
		}
	}
}

// The upload of a day larger than its memory takes a fixed amount
// of memory, and the file is not much larger than its data.
//
// Requirements: 003/FR-018
func TestUploadMemory(t *testing.T) {
	// The server keeps nothing.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := md5.New() //nolint:gosec // see above
		_, _ = io.Copy(h, r.Body)
		w.Header().Set("ETag", `"`+hex.EncodeToString(h.Sum(nil))+`"`)
		switch {
		case r.URL.Query().Has("uploads"):
			fmt.Fprint(w, "<InitiateMultipartUploadResult><UploadId>1</UploadId></InitiateMultipartUploadResult>")
		case r.Method == http.MethodPost:
			fmt.Fprint(w, "<CompleteMultipartUploadResult><ETag>1</ETag></CompleteMultipartUploadResult>")
		}
	}))
	defer srv.Close()
	u := uploaderFor(t, srv.URL)

	defer debug.SetGCPercent(debug.SetGCPercent(10))
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	var peak atomic.Uint64
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				var m runtime.MemStats
				runtime.ReadMemStats(&m)
				peak.Store(max(peak.Load(), m.HeapAlloc))
			}
		}
	}()
	size, err := u.Day(t.Context(), &generated{rows: 6000, block: 64 << 10}, 20000, []storage.DayType{storage.TypeDetail})
	close(stop)
	<-done
	if err != nil {
		t.Fatal(err)
	}
	const limit = 130 << 20
	used := peak.Load() - before.HeapAlloc
	t.Logf("%d MiB uploaded with %d MiB of memory", size.Bytes>>20, used>>20)
	if want := int64(4000 * 64 << 10); size.Bytes < want || size.Bytes > want+want/50 || used > limit {
		t.Errorf("%d bytes of memory for %d stored", used, size.Bytes)
	}
}

func manifestText(edit ...string) []byte {
	sum := strings.Repeat("ab", 32)
	s := `{"v":1,"day":"2026-12-20","created_at":"2026-12-22T03:31:40Z","aztarn":"dev","schema":1,"types":{"calls":{"rows":3,"content_sha256":"` + sum + `","files":[` +
		`{"key":"v1/calls/day=2026-12-20/part-0000.parquet","bytes":10,"rows":2,"sha256":"` + sum + `"},{"key":"v1/calls/day=2026-12-20/part-0001.parquet","bytes":10,"rows":1,"sha256":"` + sum + `"}]}}}`
	return []byte(strings.NewReplacer(edit...).Replace(s))
}

var manifestDay = storage.DateOf(time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC))

// Requirements: 003/FR-020
func TestManifestRefused(t *testing.T) {
	if _, err := parseManifest(manifestText(), manifestDay); err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string][]byte{
		"version":       manifestText(`"v":1`, `"v":2`),
		"schema":        manifestText(`"schema":1`, `"schema":2`),
		"day":           manifestText(`"day":"2026-12-20"`, `"day":"2026-12-21"`),
		"key outside":   manifestText("v1/calls/", "v1/../calls/"),
		"absolute key":  manifestText("v1/calls/", "/v1/calls/"),
		"other version": manifestText("v1/calls/", "v2/calls/"),
		"missing part":  manifestText("part-0001", "part-0002"),
		"unknown type":  manifestText(`"calls":`, `"other":`),
		"half a type":   manifestText(`"calls":`, `"details":`, "v1/calls/", "v1/details/"),
		"rows":          manifestText(`{"rows":3`, `{"rows":4`),
		"no rows":       manifestText(`"rows":1`, `"rows":0`),
		"bytes":         manifestText(`"bytes":10`, `"bytes":-1`),
		"checksum":      manifestText("abab", "zzzz"),
		"no time":       manifestText(`"created_at":"2026-12-22T03:31:40Z",`, ""),
		"cut":           manifestText()[:100],
		"size":          append(manifestText(), bytes.Repeat([]byte(" "), maxManifest)...),
	} {
		if _, err := parseManifest(b, manifestDay); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
