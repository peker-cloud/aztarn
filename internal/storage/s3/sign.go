// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package s3

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Credentials are the key pair of a request. They print as "redacted".
type Credentials struct{ AccessKey, SecretKey string }

func (Credentials) String() string       { return "redacted" }
func (Credentials) GoString() string     { return "redacted" }
func (Credentials) LogValue() slog.Value { return slog.StringValue("redacted") }

const (
	algorithm   = "AWS4-HMAC-SHA256"
	amzDate     = "20060102T150405Z"
	hashHeader  = "X-Amz-Content-Sha256"
	unreserved  = "-._~"
	upperDigits = "0123456789ABCDEF"
)

func hexSum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func mac(key []byte, s string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(s))
	return h.Sum(nil)
}

// escape is the URI encoding of Signature Version 4.
func escape(s string, slash bool) string {
	var b strings.Builder
	for i := range len(s) {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', strings.IndexByte(unreserved, c) >= 0, c == '/' && !slash:
			b.WriteByte(c)
		default:
			b.WriteByte('%')
			b.WriteByte(upperDigits[c>>4])
			b.WriteByte(upperDigits[c&15])
		}
	}
	return b.String()
}

// query is the canonical query, which is also the one that is sent.
func query(v url.Values) string {
	keys := make([]string, 0, len(v))
	for k := range v {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var parts []string
	for _, k := range keys {
		for _, x := range v[k] {
			parts = append(parts, escape(k, true)+"="+escape(x, true))
		}
	}
	return strings.Join(parts, "&")
}

// sign adds the date, the hash of the body and the signature (Signature
// Version 4). Every header that is set by then is signed.
func sign(r *http.Request, c Credentials, region, hash string, now time.Time) {
	now = now.UTC()
	r.Header.Set("X-Amz-Date", now.Format(amzDate))
	r.Header.Set(hashHeader, hash)

	headers := map[string]string{"host": r.URL.Host}
	names := []string{"host"}
	for k, v := range r.Header {
		n := strings.ToLower(k)
		names = append(names, n)
		headers[n] = strings.Join(strings.Fields(strings.Join(v, ",")), " ")
	}
	slices.Sort(names)
	var b strings.Builder
	b.WriteString(r.Method + "\n" + r.URL.EscapedPath() + "\n" + r.URL.RawQuery + "\n")
	for _, n := range names {
		b.WriteString(n + ":" + headers[n] + "\n")
	}
	signed := strings.Join(names, ";")
	b.WriteString("\n" + signed + "\n" + hash)

	scope := now.Format("20060102") + "/" + region + "/s3/aws4_request"
	key := []byte("AWS4" + c.SecretKey)
	for part := range strings.SplitSeq(scope, "/") {
		key = mac(key, part)
	}
	signature := hex.EncodeToString(mac(key, algorithm+"\n"+now.Format(amzDate)+"\n"+scope+"\n"+hexSum([]byte(b.String()))))
	r.Header.Set("Authorization", algorithm+" Credential="+c.AccessKey+"/"+scope+",SignedHeaders="+signed+",Signature="+signature)
}
