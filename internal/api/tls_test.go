// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/testkit/pki"
)

// pair writes a certificate and its key as an operator does.
type pair struct {
	t         *testing.T
	cert, key string
	changes   int
}

func newPair(t *testing.T) *pair {
	dir := t.TempDir()
	return &pair{t: t, cert: filepath.Join(dir, "cert.pem"), key: filepath.Join(dir, "key.pem")}
}

func (p *pair) put(path, kind string, der []byte) {
	p.t.Helper()
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}), 0o600); err != nil {
		p.t.Fatal(err)
	}
	p.changes++
	at := time.Now().Add(time.Duration(p.changes) * time.Second) // file times can be coarse
	if err := os.Chtimes(path, at, at); err != nil {
		p.t.Fatal(err)
	}
}

func (p *pair) putCert(c tls.Certificate) {
	p.t.Helper()
	p.put(p.cert, "CERTIFICATE", c.Certificate[0])
}

func (p *pair) putKey(c tls.Certificate) {
	p.t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(c.PrivateKey)
	if err != nil {
		p.t.Fatal(err)
	}
	p.put(p.key, "PRIVATE KEY", der)
}

func (p *pair) use(r *rig) {
	r.set(func(c *config.API) { c.TLS.CertFile, c.TLS.KeyFile = p.cert, p.key })
}

// served returns the certificate that the API shows.
func served(t *testing.T, addr string, ca *pki.CA) *x509.Certificate {
	t.Helper()
	c, err := tls.Dial("tcp", addr, &tls.Config{RootCAs: ca.Pool, ServerName: "localhost"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	return c.ConnectionState().PeerCertificates[0]
}

// Requirements: 004/FR-027
func TestCertificateRenewal(t *testing.T) {
	ca, p, r := pki.New(t), newPair(t), newRig(t)
	first, second := ca.Server(t), ca.Server(t)
	r.clk.AdvanceTo(time.Now())
	p.use(r)
	if err := r.s.Listen(); !errcode.Is(err, errcode.APICertificateUnusable) {
		t.Fatalf("without files: %v", err)
	}
	p.putCert(first)
	p.putKey(first)
	addr := r.listen()
	if got := served(t, addr, ca); !got.Equal(first.Leaf) {
		t.Error("another certificate")
	}
	r.taken()

	// Half of a renewal: the previous pair stays, and the event waits.
	p.putCert(second)
	r.s.cert.look(false)
	if e := r.taken(); len(e) != 0 || !served(t, addr, ca).Equal(first.Leaf) {
		t.Errorf("in the middle of a renewal: %+v", e)
	}
	r.s.cert.look(false)
	r.s.cert.look(false)
	if e := r.taken(); len(e) != 1 || e[0].Type != observe.EventCertificateUnusable || e[0].Type.Code() != errcode.APICertificateUnusable || !served(t, addr, ca).Equal(first.Leaf) {
		t.Errorf("a pair that does not match: %+v", e)
	}
	p.putKey(second)
	r.s.cert.look(false)
	if !served(t, addr, ca).Equal(second.Leaf) {
		t.Error("the new certificate is not used")
	}
	r.taken()
	if err := os.Remove(p.key); err != nil {
		t.Fatal(err)
	}
	r.s.Reload()
	if e := r.taken(); len(e) != 1 || !served(t, addr, ca).Equal(second.Leaf) {
		t.Errorf("without its key, on a reload: %+v", e)
	}
	if _, unusable := r.s.CertificateNotice(); !unusable {
		t.Error("the notice does not say that the files are not in use")
	}
	p.putKey(second)
	r.set(func(c *config.API) { c.TLS.CertFile, c.TLS.KeyFile = "", "" })
	r.s.Reload()
	if e := r.taken(); len(e) != 0 || !served(t, addr, ca).Equal(second.Leaf) {
		t.Errorf("the settings are gone: %+v", e)
	}
	if runtime.GOOS != "windows" {
		p.use(r)
		p.putKey(second)
		if err := os.Chmod(p.key, 0o604); err != nil {
			t.Fatal(err)
		}
		r.s.Reload()
		if e := r.taken(); len(e) != 1 {
			t.Errorf("a key that others can read: %+v", e)
		}
	}
}

// Requirements: 004/FR-027
func TestCertificateExpiry(t *testing.T) {
	ca, p, r := pki.New(t), newPair(t), newRig(t)
	pair := ca.Server(t)
	p.putCert(pair)
	p.putKey(pair)
	p.use(r)
	end := pair.Leaf.NotAfter
	r.clk = clock.NewFake(end.Add(-15 * 24 * time.Hour))
	r.s.o.Clock = r.clk
	r.listen()
	if e := r.taken(); len(e) != 0 {
		t.Errorf("15 days before: %+v", e)
	}
	if at, unusable := r.s.CertificateNotice(); at != nil || unusable {
		t.Errorf("15 days before, the notice has %v %v", at, unusable)
	}
	if v := r.reg.Gauge("collector_api_certificate_expiry_timestamp_seconds").Value(); v != float64(end.Unix()) {
		t.Errorf("the metric has %v", v)
	}
	for _, step := range []struct {
		at     time.Duration
		reason string
	}{{-14 * 24 * time.Hour, "expiring"}, {-13 * 24 * time.Hour, ""}, {time.Second, "expired"}, {time.Hour, ""}} {
		r.clk.AdvanceTo(end.Add(step.at))
		r.s.cert.look(false)
		e := r.taken()
		if step.reason == "" && len(e) != 0 || step.reason != "" && (len(e) != 1 || e[0].Reason != step.reason || e[0].Type.Code() != errcode.APICertificateExpiring) {
			t.Errorf("%s: %+v", step.at, e)
		}
		if at, unusable := r.s.CertificateNotice(); at == nil || !at.Equal(end) || unusable {
			t.Errorf("%s: the notice has %v %v", step.at, at, unusable)
		}
	}
}

// Requirements: 004/FR-027
func TestOldTLSRefused(t *testing.T) {
	ca, p, r := pki.New(t), newPair(t), newRig(t)
	pair := ca.Server(t)
	p.putCert(pair)
	p.putKey(pair)
	p.use(r)
	addr := r.listen()
	if c, err := tls.Dial("tcp", addr, &tls.Config{RootCAs: ca.Pool, ServerName: "localhost", MinVersion: tls.VersionTLS10, MaxVersion: tls.VersionTLS11}); err == nil {
		_ = c.Close()
		t.Error("TLS 1.1 was accepted")
	}
	client := &http.Client{Transport: &http.Transport{ForceAttemptHTTP2: true, TLSClientConfig: &tls.Config{RootCAs: ca.Pool, ServerName: "localhost", MaxVersion: tls.VersionTLS12}}}
	defer client.CloseIdleConnections()
	resp, err := client.Get("https://" + addr + Base + "/version")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || resp.ProtoMajor != 2 {
		t.Errorf("%d by %s", resp.StatusCode, resp.Proto)
	}
}

// Requirements: 004/FR-027
func TestProxies(t *testing.T) {
	r := newRig(t)
	r.set(func(c *config.API) { c.TrustedProxies = []string{"192.0.2.0/28", "2001:db8::1"} })
	for _, tc := range []struct {
		from, forwarded, proto string
		want                   string
		status                 int
	}{
		{"192.0.2.1:1", "198.51.100.7", "https", "198.51.100.7", 401},
		{"192.0.2.1:1", "203.0.113.9, 198.51.100.7:4444, 192.0.2.2", "http, https", "198.51.100.7", 401}, // the first was written by the client
		{"[2001:db8::1]:1", "2001:db8:1::5", "HTTPS", "2001:db8:1::5", 401},
		{"192.0.2.1:1", "", "https", "192.0.2.1", 401},
		{"192.0.2.1:1", "198.51.100.7, unknown", "https", "192.0.2.1", 401},
		{"198.51.100.8:1", "203.0.113.9", "https", "198.51.100.8", 401}, // not a proxy
		{"192.0.2.1:1", "198.51.100.7", "http", "", 400},
		{"192.0.2.1:1", "198.51.100.7", "", "", 400},
		{"192.0.2.1:1", "198.51.100.7", "https, http", "", 400},
	} {
		r.denied, r.from = nil, nil
		r.s.failures = unlimited()
		w := r.do(asked{path: "/unknown", from: tc.from, header: map[string]string{"X-Forwarded-For": tc.forwarded, "X-Forwarded-Proto": tc.proto}})
		if tc.status == 400 {
			r.failed(w, 400, errcode.APINotEncrypted)
			continue
		}
		r.failed(w, tc.status, errcode.APIUnauthenticated)
		if len(r.from) != 1 || r.from[0].String() != tc.want {
			t.Errorf("%s for %q: %v, want %s", tc.from, tc.forwarded, r.from, tc.want)
		}
	}
	for _, tc := range []struct {
		from      string
		encrypted bool
		proxies   []string
		want      bool
	}{
		{"192.0.2.1:1", false, []string{"192.0.2.1"}, true},
		{"192.0.2.2:1", false, []string{"192.0.2.1"}, false},
		{"127.0.0.1:1", false, []string{"192.0.2.1"}, false},
		{"192.0.2.2:1", true, []string{"192.0.2.1"}, true},
		{"192.0.2.2:1", true, nil, true},
		{"127.0.0.1:1", false, nil, true},
		{"[::1]:1", false, nil, true},
		{"192.0.2.2:1", false, nil, false},
	} {
		if got := (&listener{encrypted: tc.encrypted}).accepts(remote(tc.from), tc.proxies); got != tc.want {
			t.Errorf("%+v: %t", tc, got)
		}
	}
	r.set(func(c *config.API) { c.TrustedProxies = []string{"192.0.2.1"} })
	if resp, err := http.Get("http://" + r.listen() + Base + "/version"); err == nil {
		_ = resp.Body.Close()
		t.Error("a connection that is not from the proxy was answered")
	}
}
