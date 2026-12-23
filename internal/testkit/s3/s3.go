// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package s3 is an in-process S3 server for tests (spec 003 R-17). It
// checks the signature and the hash of every request with code of its own,
// gives each key pair only its rights, and answers errors on request.
//
// With AZTARN_TEST_S3_ENDPOINT, _BUCKET, _ACCESS_KEY and _SECRET_KEY, Bucket
// names a real server instead.
package s3

import (
	"crypto/hmac"
	"crypto/md5" //nolint:gosec // an ETag is an MD5
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The bucket and the key pairs of a Server. Writer can only store, Reader
// only read; nobody can list or delete.
const (
	BucketName   = "archive"
	Region       = "us-east-1"
	WriterKey    = "test-writer"
	WriterSecret = "test-writer-secret-value"
	ReaderKey    = "test-reader"
	ReaderSecret = "test-reader-secret-value"
)

// Fault is an answer that replaces the normal one.
type Fault struct {
	Status  int
	Code    string
	Message string
	// Drop closes the connection instead.
	Drop bool
	// Checksum answers success with the checksum of other data.
	Checksum bool
	// Changed alters the body before the server checks it.
	Changed bool
}

// Request is one request as the server saw it.
type Request struct {
	Op, Key, AccessKey string
	Tags               string
	Size               int
}

type upload struct {
	key   string
	parts map[int][]byte
}

// Server is a bucket in memory.
type Server struct {
	URL string

	mu       sync.Mutex
	objects  map[string][]byte
	uploads  map[string]*upload
	requests []Request
	next     int
	fault    func(Request) *Fault

	// SmallParts accepts parts of any size, for fast tests.
	SmallParts bool
}

// New starts a server that ends with the test.
func New(t testing.TB) *Server {
	s := &Server{objects: map[string][]byte{}, uploads: map[string]*upload{}}
	h := httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(h.Close)
	s.URL = h.URL
	return s
}

// Fail sets the function that chooses the faults; nil ends them. It is
// called for every signed request.
func (s *Server) Fail(f func(Request) *Fault) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fault = f
}

// Requests returns the requests so far.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.requests)
}

// Keys returns the stored keys in order.
func (s *Server) Keys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Sorted(maps.Keys(s.objects))
}

// Object returns an object; nil when it is not stored.
func (s *Server) Object(key string) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.objects[key])
}

// Set stores an object, or deletes it with nil.
func (s *Server) Set(key string, b []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if b == nil {
		delete(s.objects, key)
		return
	}
	s.objects[key] = slices.Clone(b)
}

// Open returns the number of uploads that were neither completed nor given
// up.
func (s *Server) Open() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.uploads)
}

func secretOf(key string) string {
	return map[string]string{WriterKey: WriterSecret, ReaderKey: ReaderSecret}[key]
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return
	}
	refuse := func(status int, code, message string) {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(status)
		// A real service repeats what was signed.
		fmt.Fprintf(w, "<?xml version=\"1.0\"?>\n<Error><Code>%s</Code><Message>%s</Message><AWSAccessKeyId>%s</AWSAccessKeyId><StringToSign>x</StringToSign></Error>", code, message, accessKey(r))
	}
	bucket, key, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	q := r.URL.Query()
	req := Request{Op: operation(r.Method, key, q), Key: key, AccessKey: accessKey(r), Tags: r.Header.Get("X-Amz-Tagging"), Size: len(body)}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, req)
	if msg := checkSignature(r); msg != "" {
		refuse(http.StatusForbidden, "SignatureDoesNotMatch", msg)
		return
	}
	var f Fault
	if s.fault != nil {
		if x := s.fault(req); x != nil {
			f = *x
		}
	}
	switch {
	case f.Drop:
		if c, _, err := http.NewResponseController(w).Hijack(); err == nil {
			_ = c.Close()
		}
		return
	case f.Status != 0:
		refuse(f.Status, f.Code, f.Message)
		return
	case f.Changed && len(body) > 0:
		body[len(body)/2] ^= 1
	}
	sum := sha256.Sum256(body)
	if hex.EncodeToString(sum[:]) != r.Header.Get("X-Amz-Content-Sha256") {
		refuse(http.StatusBadRequest, "XAmzContentSHA256Mismatch", "The provided header does not match what was computed.")
		return
	}
	right := map[string]string{
		"PutObject": WriterKey, "CreateMultipartUpload": WriterKey, "UploadPart": WriterKey, "CompleteMultipartUpload": WriterKey, "AbortMultipartUpload": WriterKey,
		"GetObject": ReaderKey,
	}[req.Op]
	if right != req.AccessKey || bucket != BucketName {
		refuse(http.StatusForbidden, "AccessDenied", "Access Denied")
		return
	}
	if f.Checksum {
		sum[0] ^= 1
	}
	stored := func() {
		m := md5.Sum(body) //nolint:gosec // as S3 does
		w.Header().Set("ETag", `"`+hex.EncodeToString(m[:])+`"`)
		w.Header().Set("X-Amz-Checksum-Sha256", base64.StdEncoding.EncodeToString(sum[:]))
	}
	up := s.uploads[q.Get("uploadId")]
	if q.Has("uploadId") && (up == nil || up.key != key) {
		refuse(http.StatusNotFound, "NoSuchUpload", "The specified multipart upload does not exist.")
		return
	}
	switch req.Op {
	case "PutObject":
		s.objects[key] = body
		stored()
	case "GetObject":
		b, ok := s.objects[key]
		if !ok { // without the right to list, S3 does not tell that it is missing
			refuse(http.StatusForbidden, "AccessDenied", "Access Denied")
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(b)))
		_, _ = w.Write(b)
	case "CreateMultipartUpload":
		s.next++
		id := "upload/" + strconv.Itoa(s.next) + "+="
		s.uploads[id] = &upload{key: key, parts: map[int][]byte{}}
		fmt.Fprintf(w, `<?xml version="1.0"?><InitiateMultipartUploadResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><UploadId>%s</UploadId></InitiateMultipartUploadResult>`, id)
	case "UploadPart":
		n, err := strconv.Atoi(q.Get("partNumber"))
		if err != nil || n < 1 || n > 10_000 {
			refuse(http.StatusBadRequest, "InvalidArgument", "partNumber")
			return
		}
		up.parts[n] = body
		stored()
	case "CompleteMultipartUpload":
		s.complete(w, up, q.Get("uploadId"), body, refuse)
	case "AbortMultipartUpload":
		delete(s.uploads, q.Get("uploadId"))
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) complete(w http.ResponseWriter, up *upload, id string, body []byte, refuse func(int, string, string)) {
	var x struct {
		Part []struct {
			PartNumber int
			ETag       string
		}
	}
	if err := xml.Unmarshal(body, &x); err != nil || len(x.Part) != len(up.parts) {
		refuse(http.StatusBadRequest, "MalformedXML", "parts")
		return
	}
	var all []byte
	for i, p := range x.Part {
		b := up.parts[p.PartNumber]
		m := md5.Sum(b) //nolint:gosec // as S3 does
		switch {
		case p.PartNumber != i+1 || strings.Trim(p.ETag, `"`) != hex.EncodeToString(m[:]):
			refuse(http.StatusBadRequest, "InvalidPart", "part "+strconv.Itoa(p.PartNumber))
			return
		case i < len(x.Part)-1 && len(b) < 5<<20 && !s.SmallParts:
			refuse(http.StatusBadRequest, "EntityTooSmall", "part "+strconv.Itoa(p.PartNumber))
			return
		}
		all = append(all, b...)
	}
	s.objects[up.key] = all
	delete(s.uploads, id)
	fmt.Fprint(w, `<?xml version="1.0"?><CompleteMultipartUploadResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><ETag>"x-1"</ETag></CompleteMultipartUploadResult>`)
}

// operation names a request; one that the archive must never send is named
// after its method.
func operation(method, key string, q url.Values) string {
	id, part, uploads := q.Has("uploadId"), q.Has("partNumber"), q.Has("uploads")
	switch {
	case key == "":
	case method == http.MethodPut && id && part && len(q) == 2:
		return "UploadPart"
	case method == http.MethodPut && len(q) == 0:
		return "PutObject"
	case method == http.MethodGet && len(q) == 0:
		return "GetObject"
	case method == http.MethodPost && uploads && len(q) == 1:
		return "CreateMultipartUpload"
	case method == http.MethodPost && id && len(q) == 1:
		return "CompleteMultipartUpload"
	case method == http.MethodDelete && id && len(q) == 1:
		return "AbortMultipartUpload"
	}
	return method + " " + key + "?" + q.Encode()
}

func accessKey(r *http.Request) string {
	_, rest, _ := strings.Cut(r.Header.Get("Authorization"), "Credential=")
	key, _, _ := strings.Cut(rest, "/")
	return key
}

// checkSignature returns what is wrong with the signature of a request.
func checkSignature(r *http.Request) string {
	scheme, rest, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	fields := map[string]string{}
	for f := range strings.SplitSeq(rest, ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(f), "=")
		fields[k] = v
	}
	scope := strings.Split(fields["Credential"], "/")
	at, err := time.Parse("20060102T150405Z", r.Header.Get("X-Amz-Date"))
	switch {
	case scheme != "AWS4-HMAC-SHA256" || len(scope) != 5 || err != nil:
		return "malformed"
	case secretOf(scope[0]) == "":
		return "unknown key"
	case scope[1] != at.Format("20060102") || scope[2] != Region || scope[3] != "s3" || scope[4] != "aws4_request":
		return "scope"
	}
	signed := strings.Split(fields["SignedHeaders"], ";")
	for k := range r.Header {
		if k = strings.ToLower(k); strings.HasPrefix(k, "x-amz-") && !slices.Contains(signed, k) {
			return k + " is not signed"
		}
	}
	if !slices.Contains(signed, "host") || !slices.IsSorted(signed) {
		return "signed headers"
	}
	// The path is encoded again from what was decoded, as a service does.
	var path strings.Builder
	for i := range len(r.URL.Path) {
		if c := r.URL.Path[i]; strings.IndexByte("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~/", c) >= 0 {
			path.WriteByte(c)
		} else {
			fmt.Fprintf(&path, "%%%02X", c)
		}
	}
	q := strings.ReplaceAll(r.URL.Query().Encode(), "+", "%20") // sorted by key
	canonical := []string{r.Method, path.String(), q}
	for _, h := range signed {
		v := r.Header.Get(h)
		if h == "host" {
			v = r.Host
		}
		canonical = append(canonical, h+":"+v)
	}
	canonical = append(canonical, "", fields["SignedHeaders"], r.Header.Get("X-Amz-Content-Sha256"))
	sum := sha256.Sum256([]byte(strings.Join(canonical, "\n")))
	text := strings.Join([]string{"AWS4-HMAC-SHA256", r.Header.Get("X-Amz-Date"), strings.Join(scope[1:], "/"), hex.EncodeToString(sum[:])}, "\n")
	key := []byte("AWS4" + secretOf(scope[0]))
	for _, p := range append(scope[1:], text) {
		h := hmac.New(sha256.New, key)
		h.Write([]byte(p))
		key = h.Sum(nil)
	}
	if hex.EncodeToString(key) != fields["Signature"] {
		return "signature"
	}
	return ""
}

// Bucket is where a test stores its objects.
type Bucket struct {
	Endpoint, Name, Region                           string
	WriterKey, WriterSecret, ReaderKey, ReaderSecret string
	Prefix                                           string
	// Server is nil for a real one, where nothing can be injected.
	Server *Server
}

// NewBucket returns the bucket of the environment, or that of a new Server.
func NewBucket(t testing.TB) *Bucket {
	t.Helper()
	if e := os.Getenv("AZTARN_TEST_S3_ENDPOINT"); e != "" {
		key, secret := os.Getenv("AZTARN_TEST_S3_ACCESS_KEY"), os.Getenv("AZTARN_TEST_S3_SECRET_KEY")
		region := os.Getenv("AZTARN_TEST_S3_REGION")
		if region == "" {
			region = Region
		}
		// Nothing is deleted: each test has its own prefix.
		return &Bucket{
			Endpoint: e, Name: os.Getenv("AZTARN_TEST_S3_BUCKET"), Region: region, WriterKey: key, WriterSecret: secret, ReaderKey: key, ReaderSecret: secret,
			Prefix: "aztarn-test/" + strconv.FormatInt(time.Now().UnixNano(), 36),
		}
	}
	s := New(t)
	return &Bucket{
		Endpoint: s.URL, Name: BucketName, Region: Region, WriterKey: WriterKey, WriterSecret: WriterSecret, ReaderKey: ReaderKey, ReaderSecret: ReaderSecret,
		Prefix: "site-1", Server: s,
	}
}
