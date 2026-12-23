// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package s3

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"fmt"
	"hash"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

const (
	// PartSize is the size of a part. An upload keeps two in memory: one is
	// sent while the other one fills.
	PartSize = 16 << 20
	maxParts = 10_000
	// abortTimeout bounds the end of an upload that failed.
	abortTimeout = 30 * time.Second
)

// Upload writes one object of unknown size. Without Close, or after an
// error, no object exists.
type Upload struct {
	c           *Client
	ctx         context.Context
	key         string
	contentType string
	size        int

	buf, spare []byte
	id         string
	etags      []string
	sending    chan error // of the part that is being sent; nil without one
	err        error
	n          int64
	sum        hash.Hash
}

// Upload starts an object. Nothing is sent before the first part is full.
func (c *Client) Upload(ctx context.Context, key, contentType string) *Upload {
	return c.upload(ctx, key, contentType, PartSize)
}

func (c *Client) upload(ctx context.Context, key, contentType string, size int) *Upload {
	return &Upload{c: c, ctx: ctx, key: key, contentType: contentType, size: size, sum: sha256.New()}
}

// Size returns the bytes written.
func (u *Upload) Size() int64 { return u.n }

// Sum returns the SHA-256 of the bytes written.
func (u *Upload) Sum() (s [32]byte) { return [32]byte(u.sum.Sum(nil)) }

// Write implements io.Writer.
func (u *Upload) Write(b []byte) (int, error) {
	if u.err != nil {
		return 0, u.err
	}
	u.n += int64(len(b))
	u.sum.Write(b)
	for rest := b; len(rest) > 0; {
		if len(u.buf) == u.size {
			if u.err = u.part(); u.err != nil {
				return 0, u.err
			}
		}
		n := min(len(rest), u.size-len(u.buf))
		if need := len(u.buf) + n; need > cap(u.buf) { // append could take more than a part
			u.buf = append(make([]byte, 0, min(u.size, max(need, 2*cap(u.buf), 64<<10))), u.buf...)
		}
		u.buf, rest = append(u.buf, rest[:n]...), rest[n:]
	}
	return len(b), nil
}

// wait ends the part that is being sent.
func (u *Upload) wait() error {
	if u.sending == nil {
		return nil
	}
	err := <-u.sending
	u.sending = nil
	return err
}

// part sends the buffer while the next one fills.
func (u *Upload) part() error {
	if err := u.wait(); err != nil {
		return err
	}
	if u.id == "" {
		if err := u.create(); err != nil {
			return err
		}
	}
	if len(u.etags) == maxParts {
		return fmt.Errorf("s3: %s: more than %d parts", u.key, maxParts)
	}
	u.etags = append(u.etags, "")
	i, body := len(u.etags), u.buf
	u.buf, u.spare = u.spare[:0], body
	done := make(chan error, 1)
	u.sending = done
	go func() {
		q := url.Values{"partNumber": {strconv.Itoa(i)}, "uploadId": {u.id}}
		h, _, err := u.c.call(u.ctx, request{op: "UploadPart", method: http.MethodPut, key: u.key, query: q, body: body})
		if err == nil {
			if u.etags[i-1] = h.Get("Etag"); u.etags[i-1] == "" {
				err = &Error{Op: "UploadPart", Key: u.key, Err: errors.New("the answer has no ETag")}
			}
		}
		done <- err
	}()
	return nil
}

func (u *Upload) create() error {
	_, b, err := u.c.call(u.ctx, request{op: "CreateMultipartUpload", method: http.MethodPost, key: u.key, query: url.Values{"uploads": {""}}, header: u.c.object(u.contentType)})
	if err != nil {
		return err
	}
	var x struct {
		XMLName  xml.Name `xml:"InitiateMultipartUploadResult"`
		UploadID string   `xml:"UploadId"`
	}
	if err := xml.Unmarshal(b, &x); err != nil || x.UploadID == "" {
		return &Error{Op: "CreateMultipartUpload", Key: u.key, Err: errors.New("the answer names no upload")}
	}
	u.id = x.UploadID
	return nil
}

// Close stores the object: with one request when it fits in one part.
func (u *Upload) Close() error {
	if u.err != nil {
		u.Abort()
		return u.err
	}
	if u.id == "" && u.sending == nil {
		u.err = u.c.Put(u.ctx, u.key, u.buf, u.contentType)
	} else if u.err = u.part(); u.err == nil {
		if u.err = u.wait(); u.err == nil {
			u.err = u.complete()
		}
	}
	if u.err != nil {
		u.Abort()
		return u.err
	}
	u.buf, u.spare = nil, nil
	u.err = errors.New("s3: the upload is closed")
	return nil
}

func (u *Upload) complete() error {
	type part struct {
		PartNumber int
		ETag       string
	}
	x := struct {
		XMLName xml.Name `xml:"CompleteMultipartUpload"`
		Part    []part
	}{}
	for i, e := range u.etags {
		x.Part = append(x.Part, part{i + 1, e})
	}
	body, err := xml.Marshal(x)
	if err != nil {
		return err
	}
	r := request{op: "CompleteMultipartUpload", method: http.MethodPost, key: u.key, query: url.Values{"uploadId": {u.id}}, header: http.Header{"Content-Type": {"application/xml"}}, body: body}
	_, b, err := u.c.call(u.ctx, r)
	if err != nil {
		return err
	}
	// The service can find an error after it sent the status 200.
	if !bytes.Contains(b, []byte("CompleteMultipartUploadResult")) {
		return u.c.answered(r, http.StatusOK, b)
	}
	u.id = ""
	return nil
}

// Abort gives the upload up. The service removes its parts, when the
// credentials allow that; otherwise a rule of the bucket does.
func (u *Upload) Abort() {
	_ = u.wait() // the upload has already failed
	if u.err == nil {
		u.err = errors.New("s3: the upload was given up")
	}
	if u.id != "" {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(u.ctx), abortTimeout)
		defer cancel()
		resp, done, err := u.c.send(ctx, request{op: "AbortMultipartUpload", method: http.MethodDelete, key: u.key, query: url.Values{"uploadId": {u.id}}})
		if err == nil {
			_ = resp.Body.Close()
			done()
		}
		u.id = ""
	}
	u.buf, u.spare = nil, nil
}
