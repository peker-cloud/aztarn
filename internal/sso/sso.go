// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sso

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Bounds of data-model.md.
const (
	Timeout   = 10 * time.Second // of one request to a provider
	MaxAtOnce = 10               // requests to one provider
	MaxAnswer = 1 << 20          // bytes
	MaxGroups = 1000             // that are read of a person
	maxSaid   = 300              // characters of an error
	maxGroup  = 512              // characters: a longer one cannot have a mapping
)

// Person is who somebody is at a provider.
type Person struct {
	Subject string // their permanent identifier
	Name    string
	Display string
	Groups  []string
}

// Begun is what whoever began a sign-in at a provider wants to find when it
// returns.
type Begun struct {
	Next  string // page that it leads to
	Zone  string
	Trial string // of the administrator who only wants to see what somebody would get
}

// Back is somebody who returned from a provider.
type Back struct {
	Begun
	Person Person
	Refresh
}

// Refresh lets the groups be asked again without the person.
type Refresh struct {
	Token string        // empty when the provider gave none
	For   time.Duration // how long it works, 0 when the provider does not say
}

// Errors of a provider. Any other one means that it did not answer, or that
// its answer is not valid.
var (
	// ErrRefused: the provider answered that it does not let them in.
	ErrRefused = errors.New("the provider does not let them in")
	// ErrOver: this sign-in began somewhere else, too long ago, or was used
	// already.
	ErrOver = errors.New("the sign-in is over")
)

// Said is what an error says, on one line and short: a part of it can come from
// the provider.
func Said(err error) string {
	s := strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) || r == utf8.RuneError {
			return ' '
		}
		return r
	}, err.Error())
	if r := []rune(s); len(r) > maxSaid {
		s = string(r[:maxSaid]) + "…"
	}
	return s
}

// Known keeps the groups that can have a mapping, each once, up to MaxGroups.
// What is left out only ever gives less.
func Known(groups []string) []string {
	out := make([]string, 0, min(len(groups), MaxGroups))
	seen := map[string]bool{}
	for _, g := range groups {
		if g == "" || seen[g] || !utf8.ValidString(g) || utf8.RuneCountInString(g) > maxGroup {
			continue
		}
		if len(out) == MaxGroups {
			break
		}
		seen[g] = true
		out = append(out, g)
	}
	return slices.Clip(out)
}

// TLS is the configuration for the connections to a provider: caFile has the
// authority of its certificate, or is empty for those of the system.
func TLS(caFile, host string) (*tls.Config, error) {
	c := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host}
	if caFile == "" {
		return c, nil
	}
	b, err := os.ReadFile(caFile)
	if err != nil {
		return nil, err
	}
	c.RootCAs = x509.NewCertPool()
	if !c.RootCAs.AppendCertsFromPEM(b) {
		return nil, fmt.Errorf("%s has no certificate", caFile)
	}
	return c, nil
}

// ThisHost tells whether a name can only be that of the host itself.
func ThisHost(host string) bool {
	if a, err := netip.ParseAddr(host); err == nil {
		return a.IsLoopback()
	}
	return host == "localhost"
}

// Dialer connects to a provider.
func Dialer() *net.Dialer { return &net.Dialer{Timeout: Timeout} }

// Gate lets MaxAtOnce requests through at once.
type Gate chan struct{}

// NewGate returns an open one.
func NewGate() Gate { return make(Gate, MaxAtOnce) }
