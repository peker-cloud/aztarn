// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package observe

import (
	"crypto/sha256"
	"crypto/subtle"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/peker-cloud/aztarn/internal/collector/metrics"
)

// Values of observe.names: who sees the names of trunks, tenants and
// destinations in /metrics.
const (
	NamesLocal = "local" // the server itself, and whoever has the token
	NamesToken = "token"
	NamesOff   = "off"
)

// Names is who sees the names. An empty token is none.
type Names struct{ Who, Token string }

// has tells whether a request presents the token.
func (n Names) has(r *http.Request) bool {
	h := r.Header.Values("Authorization")
	if n.Token == "" || len(h) != 1 {
		return false
	}
	scheme, token, _ := strings.Cut(h[0], " ")
	a, b := sha256.Sum256([]byte(strings.TrimSpace(token))), sha256.Sum256([]byte(n.Token))
	return strings.EqualFold(scheme, "Bearer") && subtle.ConstantTimeCompare(a[:], b[:]) == 1
}

// proxied are headers that a proxy adds.
var proxied = []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-Ip", "Via"}

// here tells whether a request comes from this server. A proxy on it that adds
// none of its headers cannot be told apart.
func here(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	a, err := netip.ParseAddr(host)
	if err != nil || !a.Unmap().IsLoopback() {
		return false
	}
	for _, h := range proxied {
		if len(r.Header.Values(h)) > 0 {
			return false
		}
	}
	return true
}

// SetNames changes who sees the names.
func (s *Server) SetNames(n Names) { s.names.Store(&n) }

// SetPage gives everything that /metrics has.
func (s *Server) SetPage(p *metrics.Page) { s.page = p }

// PlainToken tells whether the token came from another host without
// encryption since the start.
func (s *Server) PlainToken() bool { return s.plain.Load() }

func (s *Server) metrics(w http.ResponseWriter, r *http.Request) {
	n := *s.names.Load()
	token := n.has(r)
	if token && !here(r) && !s.plain.Swap(true) && s.Log != nil {
		s.Log.Warn("the token of the metrics came without encryption from another host; /metrics of the API is encrypted", "from", r.RemoteAddr)
	}
	s.write(w, n.Who != NamesOff && (token || n.Who == NamesLocal && here(r)))
}

func (s *Server) write(w http.ResponseWriter, names bool) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = s.page.Write(w, names)
}

// ServeEncrypted is /metrics on the listener of the API: it always asks for
// the token, and false is that it was not right. Without a token there is
// nothing there.
func (s *Server) ServeEncrypted(w http.ResponseWriter, r *http.Request) (exists, ok bool) {
	n := *s.names.Load()
	if n.Token == "" {
		return false, false
	}
	if !n.has(r) {
		return true, false
	}
	s.write(w, n.Who != NamesOff)
	return true, true
}
