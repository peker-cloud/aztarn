// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package webrig

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/collector/state"
)

// Password is that of every person of a test.
const Password = "a sentence for the tests"

// Code is what a phone with the key of a second factor shows.
func Code(key string, at time.Time) string {
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.NewReplacer(" ", "", "-", "").Replace(key))
	if err != nil {
		panic(err)
	}
	h := hmac.New(sha1.New, secret)
	_ = binary.Write(h, binary.BigEndian, at.Unix()/30)
	sum := h.Sum(nil)
	return fmt.Sprintf("%06d", binary.BigEndian.Uint32(sum[sum[19]&15:])&0x7fffffff%1_000_000)
}

// Person is somebody with an account that is ready.
type Person struct {
	ID, Name string
	Key      string // of the second factor; empty without one
}

// Person creates an account with roles. It has a second factor when one of
// them requires it.
func (r *Rig) Person(name string, limits accounts.Limits, roles ...string) Person {
	r.t.Helper()
	nothing := func(accounts.Changed) error { return nil }
	u, _, err := r.Accounts.CreateUser(r.t.Context(), accounts.By{Actor: state.Actor{User: "root"}}, accounts.UserValues{Name: name, Roles: roles, Limits: limits}, nothing)
	if err != nil {
		r.t.Fatal(err)
	}
	if err := r.Accounts.ChoosePassword(r.t.Context(), u.ID, Password, nil); err != nil {
		r.t.Fatal(err)
	}
	p := Person{ID: u.ID, Name: name}
	if r.Accounts.Next(u.ID) == accounts.StepEnroll {
		r.Enrol(&p)
	}
	return p
}

// Limit gives somebody other limits.
func (r *Rig) Limit(id string, l accounts.Limits) {
	r.t.Helper()
	u, err := r.Accounts.User(id)
	if err == nil {
		_, _, err = r.Accounts.ChangeUser(accounts.By{Actor: state.Actor{User: "root"}}, id, 0, accounts.UserValues{Name: u.Name, Roles: u.Roles, Limits: l}, u.State, func(accounts.Changed) error { return nil })
	}
	if err != nil {
		r.t.Fatal(err)
	}
}

// Enrol gives somebody a second factor.
func (r *Rig) Enrol(p *Person) {
	r.t.Helper()
	x, err := r.Accounts.Enrolment("test "+p.ID, p.ID)
	if err != nil {
		r.t.Fatal(err)
	}
	p.Key = x.Key
	if _, err := r.Accounts.Enrol("test "+p.ID, p.ID, r.Next(p.Key), nil); err != nil {
		r.t.Fatal(err)
	}
}

// Next is a code that was not used before: the clock moves to its period.
func (r *Rig) Next(key string) string {
	r.Clock.Forward(30 * time.Second)
	return Code(key, r.Clock.Now())
}
