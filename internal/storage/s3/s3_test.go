// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package s3

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	kit "github.com/peker-cloud/aztarn/internal/testkit/s3"
)

// The examples of "Authenticating Requests: Using the Authorization Header"
// in the Amazon S3 API reference.
//
// Requirements: 003/FR-019
func TestPublishedSignatures(t *testing.T) {
	c := Credentials{AccessKey: "AKIAIOSFODNN7EXAMPLE", SecretKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"}
	at := time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC)
	client, err := New(Config{Endpoint: "https://s3.amazonaws.com", Bucket: "examplebucket"})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		name, method, key string
		query             url.Values
		header            http.Header
		body, want        string
	}{
		{"GET object", "GET", "test.txt", nil, http.Header{"Range": {"bytes=0-9"}}, "", "f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"},
		{
			"PUT object", "PUT", "test$file.text", nil,
			http.Header{"Date": {"Fri, 24 May 2013 00:00:00 GMT"}, "X-Amz-Storage-Class": {"REDUCED_REDUNDANCY"}},
			"Welcome to Amazon S3.", "98ad721746da40c64f1a55b78f14c238d841ea1380cd77a1b5971af0ece108bd",
		},
		{"GET lifecycle", "GET", "", url.Values{"lifecycle": {""}}, nil, "", "fea454ca298b7da1c68078a5d1bdbfbbe0d65c699e0f91ac7a200a0136783543"},
		{"list", "GET", "", url.Values{"prefix": {"J"}, "max-keys": {"2"}}, nil, "", "34b48302e7b5fa45bde8084f4b7868a86f0a534bc59db6670ed5711ef69dc6f7"},
	} {
		r := &http.Request{Method: x.method, URL: client.url(x.key, x.query), Header: http.Header{}}
		for k, v := range x.header {
			r.Header[k] = v
		}
		sign(r, c, "us-east-1", hexSum([]byte(x.body)), at)
		if _, got, _ := strings.Cut(r.Header.Get("Authorization"), "Signature="); got != x.want {
			t.Errorf("%s: signature %s, want %s", x.name, got, x.want)
		}
	}
	if s := fmt.Sprintf("%v %+v %#v", c, Config{Credentials: c}, c); strings.Contains(s, "AKIA") || strings.Contains(s, "wJalr") {
		t.Errorf("printed credentials: %s", s)
	}
}

func newClient(t *testing.T, b *kit.Bucket, change func(*Config)) *Client {
	t.Helper()
	c := Config{Endpoint: b.Endpoint, Bucket: b.Name, Region: b.Region, PathStyle: true, Backoff: time.Millisecond, Credentials: Credentials{b.WriterKey, b.WriterSecret}}
	if change != nil {
		change(&c)
	}
	out, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func newReader(t *testing.T, b *kit.Bucket) *Client {
	return newClient(t, b, func(c *Config) { c.Credentials = Credentials{b.ReaderKey, b.ReaderSecret} })
}

func get(t *testing.T, c *Client, key string) ([]byte, error) {
	t.Helper()
	r, n, err := c.Get(t.Context(), key)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	b, err := io.ReadAll(r)
	if err == nil && n != int64(len(b)) {
		t.Errorf("%s: size %d, read %d", key, n, len(b))
	}
	return b, err
}

func pattern(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i * i >> 7)
	}
	return b
}

// Requirements: 003/FR-018, 003/FR-019
func TestObjectsComeBack(t *testing.T) {
	b := kit.NewBucket(t)
	c, r := newClient(t, b, func(c *Config) { c.Tags = map[string]string{"class": "archive data", "a": "1&2"} }), newReader(t, b)
	// The key has characters that the signature encodes.
	small, large := b.Prefix+"/v1/day=2026-12-20/a b+ñ.json", b.Prefix+"/large"
	if err := c.Put(t.Context(), small, []byte("{}"), "application/json"); err != nil {
		t.Fatal(err)
	}
	data := pattern(2*PartSize + 12345)
	u := c.Upload(t.Context(), large, "application/octet-stream")
	for rest := data; len(rest) > 0; {
		n := min(len(rest), 1<<20+17)
		if _, err := u.Write(rest[:n]); err != nil {
			t.Fatal(err)
		}
		rest = rest[n:]
	}
	if cap(u.buf) > PartSize || cap(u.spare) > PartSize {
		t.Errorf("buffers of %d and %d bytes", cap(u.buf), cap(u.spare))
	}
	if err := u.Close(); err != nil {
		t.Fatal(err)
	}
	if u.Size() != int64(len(data)) || u.Sum() != sha256.Sum256(data) {
		t.Error("size or checksum of the upload differs")
	}
	if got, err := get(t, r, small); err != nil || string(got) != "{}" {
		t.Errorf("%q, %v", got, err)
	}
	if got, err := get(t, r, large); err != nil || !bytes.Equal(got, data) {
		t.Errorf("%d bytes, %v", len(got), err)
	}
	if b.Server == nil {
		return
	}
	var ops []string
	for _, x := range b.Server.Requests() {
		ops = append(ops, x.Op)
		if (x.Op == "PutObject" || x.Op == "CreateMultipartUpload") && x.Tags != "a=1%262&class=archive%20data" {
			t.Errorf("%s with tags %q", x.Op, x.Tags)
		}
	}
	slices.Sort(ops)
	if got := strings.Join(ops, " "); got != "CompleteMultipartUpload CreateMultipartUpload GetObject GetObject PutObject UploadPart UploadPart UploadPart" {
		t.Error("requests:", got)
	}
}

func TestUploadOfExactParts(t *testing.T) {
	b := kit.NewBucket(t)
	if b.Server == nil {
		t.Skip("small parts need the test server")
	}
	b.Server.SmallParts = true
	c := newClient(t, b, nil)
	for _, n := range []int{0, 1, 99, 100, 101, 200, 250} {
		u := c.upload(t.Context(), "x", "text/plain", 100)
		data := pattern(n)
		if _, err := u.Write(data); err != nil {
			t.Fatal(err)
		}
		if err := u.Close(); err != nil {
			t.Fatalf("%d bytes: %v", n, err)
		}
		if got := b.Server.Object("x"); !bytes.Equal(got, data) {
			t.Errorf("%d bytes stored as %d", n, len(got))
		}
		if _, err := u.Write([]byte("x")); err == nil {
			t.Error("write after Close")
		}
	}
}

// Requirements: 003/FR-019
func TestRetries(t *testing.T) {
	b := kit.NewBucket(t)
	if b.Server == nil {
		t.Skip("faults need the test server")
	}
	s := b.Server
	s.SmallParts = true
	c := newClient(t, b, nil)
	for _, x := range []struct {
		name  string
		op    string
		fault kit.Fault
		again bool // the request is sent again
	}{
		{"connection closed", "PutObject", kit.Fault{Drop: true}, true},
		{"unavailable", "PutObject", kit.Fault{Status: 503, Code: "SlowDown"}, true},
		{"too many", "UploadPart", kit.Fault{Status: 429}, true},
		{"part changed on the way", "UploadPart", kit.Fault{Changed: true}, true},
		{"object changed on the way", "PutObject", kit.Fault{Changed: true}, true},
		{"other checksum confirmed", "UploadPart", kit.Fault{Checksum: true}, true},
		{"other checksum confirmed for an object", "PutObject", kit.Fault{Checksum: true}, true},
		{"create", "CreateMultipartUpload", kit.Fault{Status: 500, Code: "InternalError"}, true},
		{"complete", "CompleteMultipartUpload", kit.Fault{Status: 500}, true},
		{"refused", "UploadPart", kit.Fault{Status: 403, Code: "AccessDenied"}, false},
		{"redirect", "PutObject", kit.Fault{Status: 301, Code: "PermanentRedirect"}, false},
		{"no overwriting", "PutObject", kit.Fault{Status: 409, Code: "InvalidBucketState"}, false},
	} {
		for _, times := range []int{Tries - 1, Tries} {
			t.Run(fmt.Sprintf("%s %d times", x.name, times), func(t *testing.T) {
				s.Set("x", nil)
				n := 0
				s.Fail(func(r kit.Request) *kit.Fault {
					if r.Op != x.op {
						return nil
					}
					if n++; n > times {
						return nil
					}
					return new(x.fault)
				})
				size := 100
				if x.op != "PutObject" {
					size = 150
				}
				data := pattern(size)
				u := c.upload(t.Context(), "x", "text/plain", 100)
				_, err := u.Write(data)
				if err == nil {
					err = u.Close()
				} else {
					u.Abort()
				}
				if x.again && times < Tries {
					if err != nil || !bytes.Equal(s.Object("x"), data) {
						t.Errorf("not stored after %d tries: %v", n, err)
					}
					return
				}
				e, ok := errors.AsType[*Error](err)
				if !ok || e.Op != x.op || e.Refused() == x.again {
					t.Fatalf("error %v (refused %v)", err, ok && e.Refused())
				}
				if want := map[bool]int{true: Tries, false: 1}[x.again]; n < want || n > want+1 { // the second part may have begun
					t.Errorf("%d tries, want %d", n, want)
				}
				if s.Open() != 0 {
					t.Error("the upload was not given up")
				}
			})
		}
	}
}

// Requirements: 003/FR-019
func TestRightsAndRequests(t *testing.T) {
	b := kit.NewBucket(t)
	if b.Server == nil {
		t.Skip("rights need the test server")
	}
	c, r := newClient(t, b, nil), newReader(t, b)
	if err := c.Put(t.Context(), "x", []byte("1"), "text/plain"); err != nil {
		t.Fatal(err)
	}
	refused := func(err error, code string) {
		t.Helper()
		if e, ok := errors.AsType[*Error](err); !ok || !e.Refused() || e.Code != code {
			t.Errorf("error %v, want %s", err, code)
		}
	}
	_, err := get(t, c, "x")
	refused(err, "AccessDenied")
	refused(r.Put(t.Context(), "x", []byte("2"), "text/plain"), "AccessDenied")
	_, err = get(t, r, "missing")
	refused(err, "AccessDenied")
	refused(newClient(t, b, func(c *Config) { c.SecretKey = "another" }).Put(t.Context(), "x", nil, ""), "SignatureDoesNotMatch")
	for _, x := range b.Server.Requests() {
		if strings.Contains(x.Op, " ") {
			t.Errorf("unexpected request %s", x.Op)
		}
	}
}

// Requirements: 003/FR-019
func TestErrorsNeverHoldCredentials(t *testing.T) {
	b := kit.NewBucket(t)
	if b.Server == nil {
		t.Skip("faults need the test server")
	}
	c := newClient(t, b, nil)
	b.Server.Fail(func(kit.Request) *kit.Fault {
		return &kit.Fault{Status: 403, Code: "InvalidAccessKeyId", Message: "The key " + kit.WriterKey + " or " + kit.WriterSecret + "\n\x1b is not known" + strings.Repeat("x", 9999)}
	})
	refused := c.Put(t.Context(), "x", nil, "")
	b.Server.Fail(func(kit.Request) *kit.Fault { return &kit.Fault{Drop: true} })
	dropped := c.Put(t.Context(), "x", nil, "")
	for _, err := range []error{refused, dropped} {
		if err == nil {
			t.Fatal("no error")
		}
		if s := fmt.Sprintf("%v %+v", err, err); strings.Contains(s, kit.WriterKey) || strings.Contains(s, kit.WriterSecret) || strings.ContainsAny(s, "\n\x1b") || len(s) > 2000 {
			t.Errorf("error %q", s)
		}
	}
	if _, err := New(Config{Endpoint: "://user:secret@s3.example.com"}); err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("error %v", err)
	}
}

func TestStoppedUpload(t *testing.T) {
	b := kit.NewBucket(t)
	if b.Server == nil {
		t.Skip("faults need the test server")
	}
	b.Server.SmallParts = true
	ctx, cancel := context.WithCancel(t.Context())
	c := newClient(t, b, func(c *Config) { c.Backoff = time.Hour })
	b.Server.Fail(func(r kit.Request) *kit.Fault {
		if r.Op != "UploadPart" {
			return nil
		}
		cancel()
		return &kit.Fault{Status: 503}
	})
	u := c.upload(ctx, "x", "text/plain", 10)
	_, _ = u.Write(pattern(25))
	if err := u.Close(); err == nil {
		t.Error("stored after its context ended")
	}
	if b.Server.Object("x") != nil || b.Server.Open() != 0 {
		t.Error("something was left")
	}
}

func TestHostOfTheBucket(t *testing.T) {
	var got []string
	c, err := New(Config{Endpoint: "https://s3.example.com:9000", Bucket: "b-1", Backoff: 1, Transport: trip(func(r *http.Request) {
		got = append(got, r.URL.String(), r.Host)
	})})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Put(t.Context(), "v1/day=1", nil, ""); err == nil || len(got) != 2*Tries {
		t.Fatalf("%v after %d requests", err, len(got)/2)
	}
	if got[0] != "https://b-1.s3.example.com:9000/v1/day%3D1" || got[1] != "" && got[1] != "b-1.s3.example.com:9000" {
		t.Errorf("sent to %v", got[:2])
	}
}

type trip func(*http.Request)

func (f trip) RoundTrip(r *http.Request) (*http.Response, error) {
	f(r)
	return nil, errors.New("no network")
}

func TestUploadMemory(t *testing.T) {
	b := kit.NewBucket(t)
	if b.Server == nil {
		t.Skip("the test server drops the data")
	}
	// A transport that reads and forgets: only the client's memory counts.
	c := newClient(t, b, func(c *Config) { c.Transport = sink{} })
	u := c.Upload(t.Context(), "x", "")
	chunk := pattern(1 << 20)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range 256 {
		if _, err := u.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	runtime.ReadMemStats(&after)
	if n := after.TotalAlloc - before.TotalAlloc; n > 80<<20 { // two parts, and the steps to their size
		t.Errorf("256 MiB allocated %d MiB", n>>20)
	}
	if err := u.Close(); err != nil {
		t.Fatal(err)
	}
}

type sink struct{}

func (sink) RoundTrip(r *http.Request) (*http.Response, error) {
	_, err := io.Copy(io.Discard, r.Body)
	body := "<InitiateMultipartUploadResult><UploadId>1</UploadId></InitiateMultipartUploadResult>"
	if r.URL.Query().Has("uploadId") {
		body = "<CompleteMultipartUploadResult/>"
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Etag": {`"1"`}}, Body: io.NopCloser(strings.NewReader(body))}, err
}
