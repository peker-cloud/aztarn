// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package notify

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"
)

// Client returns one for a destination: without redirections, without the
// proxy of the environment, and with its own certification authorities, or
// those of the system.
func Client(roots *x509.CertPool) *http.Client {
	return &http.Client{
		Timeout: Timeout,
		Transport: &http.Transport{
			DialContext: (&net.Dialer{Timeout: Timeout}).DialContext, TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, TLSHandshakeTimeout: Timeout,
			MaxIdleConnsPerHost: 2, IdleConnTimeout: 90 * time.Second, ForceAttemptHTTP2: true, MaxResponseHeaderBytes: MaxAnswer,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// HTTPError is an answer that is not a success, to try again.
type HTTPError struct {
	Status int
	Text   string
}

func (e HTTPError) Error() string { return answerText(e.Status, e.Text) }

func answerText(status int, text string) string {
	out := fmt.Sprintf("%d %s", status, http.StatusText(status))
	if text != "" {
		out += ": " + text
	}
	return out
}

// Post sends JSON. Any 2xx is a success; 408, 429 and 5xx are for another
// attempt, and everything else is a Refusal. No error has the address, which
// can hold a secret.
func Post(ctx context.Context, c *http.Client, to string, header http.Header, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, to, bytes.NewReader(body))
	if err != nil {
		return Refusal{Text: "the address is not valid"}
	}
	req.Header = header.Clone()
	if req.Header == nil {
		req.Header = http.Header{}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Aztarn")
	resp, err := c.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err
		}
		if errors.Is(err, context.DeadlineExceeded) || isTimeout(err) {
			return errors.New("no answer in time")
		}
		return err
	}
	defer resp.Body.Close()
	// Of a success only the code is needed, but reading it lets the
	// connection be used again.
	b, _ := io.ReadAll(io.LimitReader(resp.Body, MaxAnswer))
	switch s := resp.StatusCode; {
	case s >= 200 && s < 300:
		return nil
	case s == http.StatusRequestTimeout || s == http.StatusTooManyRequests || s >= 500:
		return HTTPError{s, Printable(string(b))}
	case s >= 300 && s < 400:
		return Refusal{answerText(s, "redirections are not followed"), s}
	default:
		return Refusal{answerText(s, Printable(string(b))), s}
	}
}

func isTimeout(err error) bool {
	var n net.Error
	return errors.As(err, &n) && n.Timeout()
}
