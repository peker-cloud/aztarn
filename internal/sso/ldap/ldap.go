// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ldap

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	ber "github.com/go-asn1-ber/asn1-ber"
	upstream "github.com/go-ldap/ldap/v3"

	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/sso"
)

const (
	// maxConnection is what a connection reads at most: the check of many
	// people is one connection.
	maxConnection = 64 << 20
	maxDepth      = 32 // of a message
	maxID         = 255

	// inChain is the rule of Active Directory that also finds the groups that
	// have the group of somebody.
	inChain = "1.2.840.113556.1.4.1941"
)

// Nobody else reads these messages, and what a directory says is not trusted.
func init() { ber.MaxPacketLengthBytes, ber.MaxNestingDepth = sso.MaxAnswer, maxDepth }

// Options of a directory.
type Options struct {
	Config   config.LDAP // with its defaults
	Password func() (string, error)
}

// Directory is an LDAP directory, Active Directory included.
type Directory struct {
	o       Options
	address string
	tls     *tls.Config
	gate    sso.Gate
}

// New prepares a directory. It does not ask it anything yet.
func New(o Options) (*Directory, error) {
	u, err := url.Parse(o.Config.URL)
	if err != nil {
		return nil, err
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"ldap": "389", "ldaps": "636"}[u.Scheme]
	}
	c, err := sso.TLS(o.Config.CAFile, u.Hostname())
	if err != nil {
		return nil, err
	}
	return &Directory{o: o, address: net.JoinHostPort(u.Hostname(), port), tls: c, gate: sso.NewGate()}, nil
}

// bounded reads only so much of a connection.
type bounded struct {
	net.Conn
	left int
}

func (c *bounded) Read(b []byte) (int, error) {
	if c.left <= 0 {
		return 0, errors.New("the directory answers too much")
	}
	n, err := c.Conn.Read(b[:min(len(b), c.left)])
	c.left -= n
	return n, err
}

// conn is a connection of the account that only reads.
type conn struct {
	*upstream.Conn
	d        *Directory
	password string
	done     func()
}

func (c *conn) close() { c.done() }

// open connects, always encrypted, and binds with the account that only
// reads.
func (d *Directory) open(ctx context.Context) (*conn, error) {
	password, err := d.o.Password()
	if err != nil {
		return nil, err
	}
	select {
	case d.gate <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	free := func() { <-d.gate }
	raw, err := sso.Dialer().DialContext(ctx, "tcp", d.address)
	if err != nil {
		free()
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	limited := &bounded{raw, maxConnection}
	var l *upstream.Conn
	fail := func(err error) (*conn, error) {
		stop()
		if l != nil {
			_ = l.Close()
		} else {
			_ = raw.Close()
		}
		free()
		return nil, err
	}
	if !d.o.Config.StartTLS {
		t := tls.Client(limited, d.tls)
		shake, cancel := context.WithTimeout(ctx, sso.Timeout)
		defer cancel()
		if err := t.HandshakeContext(shake); err != nil {
			return fail(err)
		}
		l = upstream.NewConn(t, true)
	} else {
		l = upstream.NewConn(limited, false)
	}
	l.SetTimeout(sso.Timeout)
	l.Start()
	if d.o.Config.StartTLS {
		_ = raw.SetDeadline(time.Now().Add(sso.Timeout)) // the library waits without an end
		if err := l.StartTLS(d.tls); err != nil {
			return fail(err)
		}
		_ = raw.SetDeadline(time.Time{})
	}
	c := &conn{Conn: l, d: d, password: password, done: func() { stop(); _ = l.Close(); free() }}
	if err := c.reader(); err != nil {
		return fail(err)
	}
	return c, nil
}

// reader binds with the account that only reads.
func (c *conn) reader() error {
	if err := c.Bind(c.d.o.Config.BindDN, c.password); err != nil {
		return fmt.Errorf("the directory does not accept bind_dn: %w", plain(err))
	}
	return nil
}

// plain is an error without the text of the directory.
func plain(err error) error {
	var e *upstream.Error
	if !errors.As(err, &e) {
		return err
	}
	if e.ResultCode >= upstream.ErrorNetwork { // of the library
		if e.Err != nil {
			return e.Err
		}
		return errors.New("the directory did not answer")
	}
	return fmt.Errorf("the directory answered %d %s", e.ResultCode, upstream.LDAPResultCodeMap[e.ResultCode])
}

// Marks of an account that its directory disabled.
const (
	control = "userAccountControl"   // Active Directory
	lockNS  = "nsAccountLock"        // 389 Directory Server
	lockND  = "loginDisabled"        // eDirectory
	lockOL  = "pwdAccountLockedTime" // OpenLDAP
)

const (
	disabledBit = 0x2             // of userAccountControl
	forever     = "000001010000Z" // of pwdAccountLockedTime: until somebody unlocks it
)

func disabled(e *upstream.Entry) bool {
	n, _ := strconv.ParseInt(e.GetEqualFoldAttributeValue(control), 10, 64)
	yes := func(name string) bool { return strings.EqualFold(e.GetEqualFoldAttributeValue(name), "true") }
	return n&disabledBit != 0 || yes(lockNS) || yes(lockND) || e.GetEqualFoldAttributeValue(lockOL) == forever
}

func (c *conn) search(base, filter string, most int, attributes ...string) ([]*upstream.Entry, error) {
	r, err := c.Search(upstream.NewSearchRequest(base, upstream.ScopeWholeSubtree, upstream.NeverDerefAliases, most, int(sso.Timeout.Seconds()), false, filter, attributes, nil))
	if err != nil && !(upstream.IsErrorWithCode(err, upstream.LDAPResultSizeLimitExceeded) && r != nil) {
		return nil, plain(err)
	}
	return r.Entries, nil
}

func (c *conn) find(filter string) (*upstream.Entry, error) {
	cfg := &c.d.o.Config
	found, err := c.search(cfg.UserBase, filter, 2, cfg.IDAttribute, cfg.NameAttribute, "displayName", "cn", "memberOf", control, lockNS, lockND, lockOL)
	if err != nil {
		return nil, err
	}
	switch len(found) {
	case 0:
		return nil, sso.ErrRefused
	case 1:
		return found[0], nil
	}
	return nil, errTwice
}

// ofOne is an error about one person, not about the directory.
type ofOne struct{ error }

func (e ofOne) Unwrap() error { return e.error }

var errTwice = ofOne{errors.New("the filter finds more than one person")}

func (c *conn) named(name string) (*upstream.Entry, error) {
	return c.find(strings.ReplaceAll(c.d.o.Config.UserFilter, "{name}", upstream.EscapeFilter(name)))
}

// person reads who an entry is, with their groups.
func (c *conn) person(e *upstream.Entry) (sso.Person, error) {
	cfg := &c.d.o.Config
	id, err := Subject(cfg.IDAttribute, e.GetEqualFoldRawAttributeValue(cfg.IDAttribute))
	if err != nil {
		return sso.Person{}, ofOne{err}
	}
	p := sso.Person{Subject: id, Name: e.GetEqualFoldAttributeValue(cfg.NameAttribute), Display: e.GetEqualFoldAttributeValue("displayName")}
	if p.Display == "" {
		p.Display = e.GetEqualFoldAttributeValue("cn")
	}
	if cfg.Groups == config.GroupsMemberOf && !cfg.Nested {
		p.Groups = sso.Known(e.GetEqualFoldAttributeValues("memberOf"))
		return p, nil
	}
	base, filter := cfg.GroupBase, cfg.GroupFilter
	if base == "" {
		base = cfg.UserBase
	}
	if cfg.Nested && (cfg.Groups == config.GroupsMemberOf || filter == "(member={dn})") {
		filter = "(member:" + inChain + ":={dn})"
	}
	found, err := c.search(base, strings.ReplaceAll(filter, "{dn}", upstream.EscapeFilter(e.DN)), sso.MaxGroups, "1.1")
	if err != nil {
		return sso.Person{}, err
	}
	groups := make([]string, 0, len(found))
	for _, g := range found {
		groups = append(groups, g.DN)
	}
	slices.Sort(groups)
	p.Groups = sso.Known(groups)
	return p, nil
}

// Subject writes the permanent identifier of somebody as text: that of Active
// Directory (objectGUID, objectSid) is not one.
func Subject(attribute string, raw []byte) (string, error) {
	switch {
	case len(raw) == 0:
		return "", fmt.Errorf("the person has no %s", attribute)
	case len(raw) > maxID:
		return "", fmt.Errorf("the %s of the person has more than %d bytes", attribute, maxID)
	case binary(attribute):
		return hex.EncodeToString(raw), nil
	}
	s := string(raw)
	if !utf8.ValidString(s) || strings.TrimSpace(s) != s || strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return "", fmt.Errorf("the %s of the person is not a text", attribute)
	}
	return s, nil
}

func binary(attribute string) bool {
	return strings.EqualFold(attribute, "objectGUID") || strings.EqualFold(attribute, "objectSid")
}

// SignIn checks a name and a password, and returns who it is. Whatever is
// wrong with either is ErrRefused.
func (d *Directory) SignIn(ctx context.Context, name, password string) (sso.Person, error) {
	// Many directories take an empty password as somebody without a name, and
	// answer that it is right.
	if password == "" || name == "" || strings.ContainsRune(name, 0) {
		return sso.Person{}, sso.ErrRefused
	}
	c, err := d.open(ctx)
	if err != nil {
		return sso.Person{}, err
	}
	defer c.close()
	e, err := c.named(name)
	dn := ""
	switch {
	case err == nil:
		dn = e.DN
	case errors.Is(err, sso.ErrRefused):
		var b [16]byte
		_, _ = rand.Read(b[:])
		dn = "cn=" + hex.EncodeToString(b[:]) + "," + d.o.Config.UserBase
	default:
		return sso.Person{}, err
	}
	if err := c.Bind(dn, password); err != nil {
		for _, code := range []uint16{
			upstream.LDAPResultInvalidCredentials, upstream.LDAPResultInappropriateAuthentication, upstream.LDAPResultInsufficientAccessRights, upstream.LDAPResultUnwillingToPerform,
			upstream.LDAPResultConstraintViolation, upstream.LDAPResultNoSuchObject, upstream.LDAPResultInvalidDNSyntax,
		} {
			if upstream.IsErrorWithCode(err, code) {
				return sso.Person{}, sso.ErrRefused
			}
		}
		return sso.Person{}, plain(err)
	}
	if e == nil || disabled(e) {
		return sso.Person{}, sso.ErrRefused
	}
	if err := c.reader(); err != nil {
		return sso.Person{}, err
	}
	return c.person(e)
}

// Look finds somebody by their name, as a sign-in would, without a password.
// ErrRefused tells that there is nobody, or that the account is disabled.
func (d *Directory) Look(ctx context.Context, name string) (sso.Person, error) {
	c, err := d.open(ctx)
	if err != nil {
		return sso.Person{}, err
	}
	defer c.close()
	e, err := c.named(name)
	if err != nil {
		return sso.Person{}, err
	}
	if disabled(e) {
		return sso.Person{}, sso.ErrRefused
	}
	return c.person(e)
}

// Read finds the groups that people have now, with one connection. each is
// told of every one: nil groups are of somebody whom the directory does not
// let in any more. Whoever cannot be read is left out, and it stops when the
// directory does not answer.
func (d *Directory) Read(ctx context.Context, subjects []string, each func(subject string, groups []string)) error {
	c, err := d.open(ctx)
	if err != nil {
		return err
	}
	defer c.close()
	cfg := &d.o.Config
	anyone := strings.ReplaceAll(cfg.UserFilter, "{name}", "*")
	for _, s := range subjects {
		id := upstream.EscapeFilter(s)
		if binary(cfg.IDAttribute) {
			raw, err := hex.DecodeString(s)
			if err != nil {
				continue // the attribute was another one when they signed in
			}
			id = ""
			for _, b := range raw {
				id += fmt.Sprintf(`\%02x`, b)
			}
		}
		e, err := c.find("(&(" + cfg.IDAttribute + "=" + id + ")" + anyone + ")")
		if errors.Is(err, sso.ErrRefused) || err == nil && disabled(e) {
			each(s, nil)
			continue
		}
		var p sso.Person
		if err == nil {
			p, err = c.person(e)
		}
		if _, one := errors.AsType[ofOne](err); one || err == nil && p.Subject != s {
			continue
		}
		if err != nil {
			return err
		}
		each(s, p.Groups)
	}
	return nil
}

// Test connects, checks the certificate and binds, and looks for the place of
// the people.
func (d *Directory) Test(ctx context.Context) error {
	c, err := d.open(ctx)
	if err != nil {
		return err
	}
	defer c.close()
	_, err = c.Search(upstream.NewSearchRequest(d.o.Config.UserBase, upstream.ScopeBaseObject, upstream.NeverDerefAliases, 1, int(sso.Timeout.Seconds()), false, "(objectClass=*)", []string{"1.1"}, nil))
	if err != nil {
		return fmt.Errorf("user_base: %w", plain(err))
	}
	return nil
}
