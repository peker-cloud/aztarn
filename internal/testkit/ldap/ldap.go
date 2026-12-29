// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package ldap is a directory for tests, which can also answer wrongly (spec
// 008 R-17). It knows what Aztarn asks, and no more.
package ldap

import (
	"bytes"
	"crypto/tls"
	"encoding/pem"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	ber "github.com/go-asn1-ber/asn1-ber"
	upstream "github.com/go-ldap/ldap/v3"

	"github.com/peker-cloud/aztarn/internal/testkit/pki"
)

// Where its people are, and the account that only reads.
const (
	Base         = "ou=people,dc=example,dc=com"
	GroupBase    = "ou=groups,dc=example,dc=com"
	Reader       = "cn=aztarn,dc=example,dc=com"
	ReaderSecret = "the secret of the reader"
	Password     = "the password of the directory"

	inChain = "1.2.840.113556.1.4.1941"
)

// Entry is a person or a group.
type Entry struct {
	DN         string
	Password   string // empty: any password that is not empty is wrong
	Attributes map[string][]string
}

// Faults are the ways in which it can answer wrongly.
type Faults struct {
	Slow  time.Duration // before each answer
	Extra int           // bytes of an attribute that every person has
	Cut   bool          // closes in the middle of an answer
	Raw   []byte        // instead of any answer
}

// Directory is one that is running.
type Directory struct {
	URL      string // ldaps://
	StartTLS string // ldap://
	CAFile   string

	t    testing.TB
	cert *tls.Config
	ls   []net.Listener

	mu      sync.Mutex
	entries []Entry
	faults  Faults
	binds   []string // DN of every attempt
	filters []string
	conns   map[net.Conn]bool
}

// Start runs a directory until the test ends.
func Start(t testing.TB) *Directory {
	t.Helper()
	ca := pki.New(t)
	d := &Directory{t: t, cert: &tls.Config{Certificates: []tls.Certificate{ca.Server(t, "localhost")}, MinVersion: tls.VersionTLS12}, conns: map[net.Conn]bool{}, CAFile: filepath.Join(t.TempDir(), "ca.pem")}
	if err := os.WriteFile(d.CAFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Cert.Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		to        *string
		scheme    string
		encrypted bool
	}{{&d.URL, "ldaps", true}, {&d.StartTLS, "ldap", false}} {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		_, port, _ := net.SplitHostPort(l.Addr().String())
		*x.to = x.scheme + "://localhost:" + port
		d.ls = append(d.ls, l)
		go d.accept(l, x.encrypted)
	}
	t.Cleanup(d.Stop)
	return d
}

// Stop makes it not answer any more.
func (d *Directory) Stop() {
	for _, l := range d.ls {
		_ = l.Close()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for c := range d.conns {
		_ = c.Close()
	}
}

// Set changes how it answers.
func (d *Directory) Set(f Faults) { d.mu.Lock(); d.faults = f; d.mu.Unlock() }

// Put adds an entry, or replaces the one with its DN.
func (d *Directory) Put(e Entry) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.entries = append(slices.DeleteFunc(d.entries, func(o Entry) bool { return o.DN == e.DN }), e)
}

// Remove deletes an entry.
func (d *Directory) Remove(dn string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.entries = slices.DeleteFunc(d.entries, func(o Entry) bool { return o.DN == dn })
}

// Person adds somebody with Password, who is in some groups.
func (d *Directory) Person(name string, groups ...string) Entry {
	e := Entry{DN: "uid=" + name + "," + Base, Password: Password, Attributes: map[string][]string{"uid": {name}, "cn": {"Name of " + name}, "entryUUID": {"uuid-of-" + name}}}
	for _, g := range groups {
		e.Attributes["memberOf"] = append(e.Attributes["memberOf"], Group(g))
	}
	d.Put(e)
	return e
}

// Group is the DN of a group.
func Group(name string) string { return "cn=" + name + "," + GroupBase }

// Asked returns the DN of every attempt to bind, and the filters, until now.
func (d *Directory) Asked() (binds, filters []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.binds), slices.Clone(d.filters)
}

func (d *Directory) accept(l net.Listener, encrypted bool) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		d.mu.Lock()
		d.conns[c] = true
		d.mu.Unlock()
		go func() {
			defer func() { _ = c.Close() }()
			if encrypted {
				d.serve(tls.Server(c, d.cert), true)
			} else {
				d.serve(c, false)
			}
		}()
	}
}

func (d *Directory) serve(c net.Conn, encrypted bool) {
	who := ""
	for {
		m, err := ber.ReadPacket(c)
		if err != nil || len(m.Children) < 2 {
			return
		}
		d.mu.Lock()
		f := d.faults
		d.mu.Unlock()
		time.Sleep(f.Slow) //aztarn:allow-sleep a directory that answers late
		if f.Raw != nil {
			_, _ = c.Write(f.Raw)
			return
		}
		id, op := m.Children[0], m.Children[1]
		answer := func(tag ber.Tag, code uint16, more ...*ber.Packet) {
			p := ber.Encode(ber.ClassApplication, ber.TypeConstructed, tag, nil, "")
			p.AppendChild(ber.NewInteger(ber.ClassUniversal, ber.TypePrimitive, ber.TagEnumerated, int(code), ""))
			p.AppendChild(text(""))
			p.AppendChild(text("about " + ReaderSecret))
			for _, x := range more {
				p.AppendChild(x)
			}
			d.send(c, id, p, f)
		}
		if !encrypted && op.Tag != upstream.ApplicationExtendedRequest {
			answer(op.Tag+1, upstream.LDAPResultConfidentialityRequired)
			continue
		}
		switch op.Tag {
		case upstream.ApplicationExtendedRequest:
			answer(upstream.ApplicationExtendedResponse, 0)
			t := tls.Server(c, d.cert)
			if t.Handshake() != nil {
				return
			}
			c, encrypted = t, true
		case upstream.ApplicationBindRequest:
			who = str(op.Children[1])
			answer(upstream.ApplicationBindResponse, d.bind(who, op.Children[2].Data.String()))
		case upstream.ApplicationSearchRequest:
			if who != Reader {
				answer(upstream.ApplicationSearchResultDone, upstream.LDAPResultInsufficientAccessRights)
				continue
			}
			found, code := d.search(op)
			for _, e := range found {
				d.send(c, id, encode(e, f.Extra), f)
			}
			answer(upstream.ApplicationSearchResultDone, code)
		default:
			return
		}
	}
}

func (d *Directory) send(c net.Conn, id, p *ber.Packet, f Faults) {
	m := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSequence, nil, "")
	m.AppendChild(ber.NewInteger(ber.ClassUniversal, ber.TypePrimitive, ber.TagInteger, id.Value, ""))
	m.AppendChild(p)
	b := m.Bytes()
	if f.Cut {
		_, _ = c.Write(b[:len(b)/2])
		_ = c.Close()
		return
	}
	_, _ = c.Write(b)
}

func text(s string) *ber.Packet {
	return ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, s, "")
}

func str(p *ber.Packet) string {
	if s, ok := p.Value.(string); ok {
		return s
	}
	return p.Data.String()
}

func encode(e Entry, extra int) *ber.Packet {
	p := ber.Encode(ber.ClassApplication, ber.TypeConstructed, upstream.ApplicationSearchResultEntry, nil, "")
	p.AppendChild(text(e.DN))
	list := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSequence, nil, "")
	add := func(name string, values []string) {
		a := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSequence, nil, "")
		a.AppendChild(text(name))
		set := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSet, nil, "")
		for _, v := range values {
			set.AppendChild(text(v))
		}
		a.AppendChild(set)
		list.AppendChild(a)
	}
	for name, values := range e.Attributes {
		add(name, values)
	}
	if extra > 0 {
		add("description", []string{strings.Repeat("x", extra)})
	}
	p.AppendChild(list)
	return p
}

func (d *Directory) bind(dn, password string) uint16 {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.binds = append(d.binds, dn)
	if password == "" || dn == Reader && password == ReaderSecret {
		return 0 // without a password, as many do
	}
	for _, e := range d.entries {
		if e.DN == dn && e.Password != "" && e.Password == password {
			return 0
		}
	}
	return upstream.LDAPResultInvalidCredentials
}

func (d *Directory) search(op *ber.Packet) (found []Entry, code uint16) {
	base, scope := strings.ToLower(str(op.Children[0])), op.Children[1].Value.(int64)
	most, _ := op.Children[3].Value.(int64)
	d.mu.Lock()
	defer d.mu.Unlock()
	if s, err := upstream.DecompileFilter(op.Children[6]); err == nil {
		d.filters = append(d.filters, s)
	}
	if !strings.HasSuffix(base, "dc=example,dc=com") {
		return nil, upstream.LDAPResultNoSuchObject
	}
	if scope == upstream.ScopeBaseObject {
		return []Entry{{DN: base}}, 0
	}
	for _, e := range d.entries {
		if strings.HasSuffix(strings.ToLower(e.DN), base) && d.match(op.Children[6], e) {
			if most > 0 && int64(len(found)) == most {
				return found, upstream.LDAPResultSizeLimitExceeded
			}
			found = append(found, e)
		}
	}
	return found, 0
}

func (e Entry) values(name string) []string {
	for k, v := range e.Attributes {
		if strings.EqualFold(k, name) {
			return v
		}
	}
	return nil
}

func (d *Directory) match(f *ber.Packet, e Entry) bool {
	has := func(name, value string) bool {
		return slices.ContainsFunc(e.values(name), func(v string) bool { return strings.EqualFold(v, value) })
	}
	switch f.Tag {
	case upstream.FilterAnd:
		return !slices.ContainsFunc(f.Children, func(c *ber.Packet) bool { return !d.match(c, e) })
	case upstream.FilterOr:
		return slices.ContainsFunc(f.Children, func(c *ber.Packet) bool { return d.match(c, e) })
	case upstream.FilterNot:
		return !d.match(f.Children[0], e)
	case upstream.FilterPresent:
		return len(e.values(f.Data.String())) > 0
	case upstream.FilterEqualityMatch:
		return has(str(f.Children[0]), str(f.Children[1]))
	case upstream.FilterExtensibleMatch: // the groups of a group, as Active Directory
		rule, attribute, value := "", "", ""
		for _, c := range f.Children {
			switch c.Tag {
			case 1:
				rule = c.Data.String()
			case 2:
				attribute = c.Data.String()
			case 3:
				value = c.Data.String()
			}
		}
		if rule != inChain {
			return false
		}
		for _, v := range e.values(attribute) {
			if strings.EqualFold(v, value) || slices.ContainsFunc(d.entries, func(o Entry) bool {
				return strings.EqualFold(o.DN, v) && slices.ContainsFunc(o.values(attribute), func(m string) bool { return strings.EqualFold(m, value) })
			}) {
				return true
			}
		}
	}
	return false
}

// GUID is a binary identifier with bytes that a filter has to escape.
var GUID = string(bytes.Join([][]byte{{0x28, 0x29, 0x2a, 0x5c, 0, 0xff}, []byte("0123456789")}, nil))
