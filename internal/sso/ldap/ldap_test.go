// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ldap

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	ber "github.com/go-asn1-ber/asn1-ber"
	upstream "github.com/go-ldap/ldap/v3"

	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/sso"
	testkit "github.com/peker-cloud/aztarn/internal/testkit/ldap"
)

func open(t *testing.T, d *testkit.Directory, change ...func(*config.LDAP)) *Directory {
	t.Helper()
	c := config.LDAP{Name: "corp", URL: d.URL, CAFile: d.CAFile, BindDN: testkit.Reader, UserBase: testkit.Base}
	for _, f := range change {
		f(&c)
	}
	x, err := New(Options{Config: c.WithDefaults(), Password: func() (string, error) { return testkit.ReaderSecret, nil }})
	if err != nil {
		t.Fatal(err)
	}
	return x
}

// Requirements: 008/FR-003, 008/FR-017
func TestSignIn(t *testing.T) {
	d := testkit.Start(t)
	d.Person("maria", "ops", "night")
	d.Person("pedro")
	for name, change := range map[string]func(*config.LDAP){"ldaps": func(*config.LDAP) {}, "starttls": func(c *config.LDAP) { c.URL, c.StartTLS = d.StartTLS, true }} {
		x := open(t, d, change)
		p, err := x.SignIn(t.Context(), "Maria", testkit.Password)
		if err != nil || p.Subject != "uuid-of-maria" || p.Name != "maria" || p.Display != "Name of maria" || !slices.Equal(p.Groups, []string{testkit.Group("ops"), testkit.Group("night")}) {
			t.Fatalf("%s: %+v %v", name, p, err)
		}
		if p, err := x.Look(t.Context(), "pedro"); err != nil || p.Subject != "uuid-of-pedro" || len(p.Groups) != 0 {
			t.Errorf("%s: %+v %v", name, p, err)
		}
		if err := x.Test(t.Context()); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	x := open(t, d)
	binds, filters := d.Asked()
	for _, c := range [][2]string{{"maria", ""}, {"", testkit.Password}, {"a\x00b", testkit.Password}} {
		if _, err := x.SignIn(t.Context(), c[0], c[1]); !errors.Is(err, sso.ErrRefused) {
			t.Errorf("%q: %v", c, err)
		}
	}
	if b, f := d.Asked(); len(b) != len(binds) || len(f) != len(filters) {
		t.Error("an empty password was sent")
	}
	for _, c := range [][2]string{{"maria", "another"}, {"nobody", testkit.Password}, {"*", testkit.Password}, {"maria)(uid=*", testkit.Password}, {"pedro)(cn=*))(|(uid=*", testkit.Password}, {`mar\69a`, testkit.Password}} {
		was, _ := d.Asked()
		if _, err := x.SignIn(t.Context(), c[0], c[1]); !errors.Is(err, sso.ErrRefused) {
			t.Errorf("%q: %v", c, err)
		}
		// The same work for who exists and who does not.
		if b, _ := d.Asked(); len(b) != len(was)+2 {
			t.Errorf("%q: %d attempts", c, len(b)-len(was))
		}
	}
	if _, f := d.Asked(); !slices.Contains(f, `(uid=maria\29\28uid=\2a)`) {
		t.Errorf("not escaped: %q", f)
	}
	two := d.Person("other")
	two.Attributes["uid"] = []string{"maria"}
	d.Put(two)
	if _, err := x.SignIn(t.Context(), "maria", testkit.Password); err == nil || errors.Is(err, sso.ErrRefused) {
		t.Errorf("two people: %v", err)
	}
}

// Requirements: 008/FR-003
func TestGroups(t *testing.T) {
	d := testkit.Start(t)
	e := d.Person("maria", "direct")
	e.Attributes["objectGUID"], e.Attributes["sAMAccountName"] = []string{testkit.GUID}, []string{"maria"}
	d.Put(e)
	d.Put(testkit.Entry{DN: testkit.Group("ops"), Attributes: map[string][]string{"member": {e.DN}}})
	d.Put(testkit.Entry{DN: testkit.Group("all"), Attributes: map[string][]string{"member": {testkit.Group("ops")}}})
	for name, c := range map[string]struct {
		change func(*config.LDAP)
		want   []string
	}{
		"member_of": {func(*config.LDAP) {}, []string{"direct"}},
		"search":    {func(c *config.LDAP) { c.Groups, c.GroupBase = config.GroupsSearch, testkit.GroupBase }, []string{"ops"}},
		"nested":    {func(c *config.LDAP) { c.Groups, c.GroupBase, c.Nested = config.GroupsSearch, testkit.GroupBase, true }, []string{"all", "ops"}},
		"active directory": {func(c *config.LDAP) {
			c.IDAttribute, c.NameAttribute, c.UserFilter, c.UserBase, c.Nested = "objectGUID", "sAMAccountName", "(sAMAccountName={name})", "dc=example,dc=com", true
		}, []string{"all", "ops"}},
	} {
		x := open(t, d, c.change)
		p, err := x.SignIn(t.Context(), "maria", testkit.Password)
		var want []string
		for _, g := range c.want {
			want = append(want, testkit.Group(g))
		}
		if err != nil || !slices.Equal(p.Groups, want) {
			t.Errorf("%s: %q %v", name, p.Groups, err)
			continue
		}
		if name == "active directory" && p.Subject != hex.EncodeToString([]byte(testkit.GUID)) {
			t.Errorf("%s: %q", name, p.Subject)
		}
		var read []string
		if err := x.Read(t.Context(), []string{p.Subject}, func(_ string, groups []string) { read = groups }); err != nil || !slices.Equal(read, want) {
			t.Errorf("%s, again: %q %v", name, read, err)
		}
	}
	for i := range sso.MaxGroups + 20 {
		d.Put(testkit.Entry{DN: testkit.Group(fmt.Sprint("many-", i)), Attributes: map[string][]string{"member": {e.DN}}})
	}
	x := open(t, d, func(c *config.LDAP) { c.Groups, c.GroupBase = config.GroupsSearch, testkit.GroupBase })
	if p, err := x.Look(t.Context(), "maria"); err != nil || len(p.Groups) != sso.MaxGroups {
		t.Errorf("%d groups, %v", len(p.Groups), err)
	}
}

// Requirements: 008/FR-017
func TestWhoLeft(t *testing.T) {
	d := testkit.Start(t)
	x := open(t, d)
	var subjects []string
	add := func(name, attribute, value string) {
		e := d.Person(name, "ops")
		if attribute != "" {
			e.Attributes[attribute] = []string{value}
		}
		d.Put(e)
		subjects = append(subjects, "uuid-of-"+name)
	}
	add("here", "", "")
	add("normal", control, "512")
	add("disabled", control, "514")
	add("locked", lockNS, "TRUE")
	add("login", lockND, "true")
	add("forever", lockOL, forever)
	add("minutes", lockOL, "20261228120000Z")
	add("gone", "", "")
	add("without a name", "", "")
	d.Remove("uid=gone," + testkit.Base)
	nameless := d.Person("without a name", "ops")
	delete(nameless.Attributes, "uid")
	d.Put(nameless)
	in := map[string]bool{}
	if err := x.Read(t.Context(), subjects, func(s string, groups []string) { in[strings.TrimPrefix(s, "uuid-of-")] = groups != nil }); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{"here": true, "normal": true, "minutes": true, "disabled": false, "locked": false, "login": false, "forever": false, "gone": false, "without a name": false} {
		if got, ok := in[name]; !ok || got != want {
			t.Errorf("%s: %t, looked at: %t", name, got, ok)
		}
	}
	if _, err := x.SignIn(t.Context(), "locked", testkit.Password); !errors.Is(err, sso.ErrRefused) {
		t.Errorf("a disabled account signs in: %v", err)
	}
	// Two people with one identifier: nothing is known of that one, and the
	// others are read.
	twin := d.Person("twin", "ops")
	twin.Attributes["entryUUID"] = []string{"uuid-of-here"}
	d.Put(twin)
	clear(in)
	if err := x.Read(t.Context(), []string{"uuid-of-here", "uuid-of-normal"}, func(s string, _ []string) { in[s] = true }); err != nil || len(in) != 1 || !in["uuid-of-normal"] {
		t.Errorf("%v %v", in, err)
	}
	// While the directory does not answer nobody has left.
	d.Stop()
	if err := x.Read(t.Context(), subjects, func(s string, _ []string) { t.Error(s) }); err == nil {
		t.Error("no error")
	}
}

// Requirements: 008/FR-003, 008/FR-018
func TestWrongAnswers(t *testing.T) {
	d := testkit.Start(t)
	d.Person("maria", "ops")
	fails := func(what string, x *Directory, ctx context.Context) {
		t.Helper()
		began := time.Now()
		_, err := x.SignIn(ctx, "maria", testkit.Password)
		if err == nil || errors.Is(err, sso.ErrRefused) || strings.Contains(err.Error(), testkit.ReaderSecret) || strings.Contains(err.Error(), testkit.Password) {
			t.Errorf("%s: %v", what, err)
		}
		if time.Since(began) > 5*time.Second {
			t.Errorf("%s: %s", what, time.Since(began))
		}
	}
	other := testkit.Start(t)
	fails("an unknown certificate", open(t, d, func(c *config.LDAP) { c.CAFile = other.CAFile }), t.Context())
	fails("without an authority", open(t, d, func(c *config.LDAP) { c.CAFile = "" }), t.Context())
	fails("starttls, an unknown certificate", open(t, d, func(c *config.LDAP) { c.URL, c.StartTLS, c.CAFile = d.StartTLS, true, other.CAFile }), t.Context())
	fails("another reader", open(t, d, func(c *config.LDAP) { c.BindDN = "cn=other,dc=example,dc=com" }), t.Context())
	fails("without an identifier", open(t, d, func(c *config.LDAP) { c.IDAttribute = "objectGUID" }), t.Context())
	fails("a base that is not there", open(t, d, func(c *config.LDAP) { c.UserBase = "dc=example,dc=org" }), t.Context())
	x := open(t, d)
	slow, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	d.Set(testkit.Faults{Slow: time.Second})
	fails("slow", x, slow)
	for name, f := range map[string]testkit.Faults{
		"huge": {Extra: sso.MaxAnswer}, "cut": {Cut: true}, "no message": {Raw: []byte("HTTP/1.1 400 Bad Request\r\n\r\n")}, "a length of 2 GiB": {Raw: []byte{0x30, 0x84, 0x7f, 0xff, 0xff, 0xff}},
		"deep": {Raw: bytes.Repeat([]byte{0x30, 0x80}, 5000)},
	} {
		d.Set(f)
		fails(name, x, t.Context())
	}
	if len(x.gate) != 0 {
		t.Errorf("%d connections did not give their place back", len(x.gate))
	}
	d.Set(testkit.Faults{})
	if _, err := x.SignIn(t.Context(), "maria", testkit.Password); err != nil {
		t.Error(err)
	}
}

// What a directory says of an entry never breaks how it is read.
func FuzzEntry(f *testing.F) {
	f.Add("entryUUID", []byte("5c1f"), "512", "cn=ops,dc=example,dc=com")
	f.Add("objectGUID", []byte{0, 1, 2, 0xff}, "-1", "")
	f.Add("uid", []byte("\xff\xfe"), "99999999999999999999", strings.Repeat("g", 600))
	f.Fuzz(func(t *testing.T, attribute string, id []byte, flags, group string) {
		s, err := Subject(attribute, id)
		if (err == nil) == (s == "") || len(s) > 2*maxID {
			t.Errorf("%q %v", s, err)
		}
		e := upstream.NewEntry("uid=x", map[string][]string{control: {flags}, "memberOf": {group, group}})
		_ = disabled(e)
		if l := sso.Known(e.GetEqualFoldAttributeValues("memberOf")); len(l) > 1 {
			t.Errorf("%q", l)
		}
		_, _ = ber.DecodePacketErr(id)
	})
}
