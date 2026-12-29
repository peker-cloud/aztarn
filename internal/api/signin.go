// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/session"
)

// Methods of a sign-in, for the records and the metrics.
const (
	methodPassword = "password"
	methodCode     = "code"
	methodToken    = "token"
)

// Entry is what a step of a sign-in leads to.
type Entry struct {
	// Cookie is the text of the new session; empty when the step goes on with
	// the one that there is.
	Cookie string
	// Step is what is left; empty when the person is signed in.
	Step accounts.Step
}

// Accounts tells what the sign-in page has to know: how many accounts there
// are, why their file cannot be read, and whether a token opens everything.
func (v *Visit) Accounts() (count int, unreadable error, tokens bool) {
	a := v.s.o.Accounts
	return a.Count(), a.Unreadable(), a.TokensOpenAll()
}

// refusedSignIn counts a sign-in that was not accepted. Whoever is behind it
// is recorded only when there is such an account: a name that nobody has can
// be a password, typed in the wrong field.
func (v *Visit) refusedSignIn(method string, x accounts.Signed, err error) error {
	v.attempt = &accesslog.Object{Method: method}
	if x.User != nil {
		v.Who = &access.Identity{Kind: access.KindUser, ID: x.User.ID, Name: x.User.Name}
	}
	result := string(x.Why)
	if result == "" {
		result = "error"
	}
	if errcode.Is(err, errcode.AccountRefused) {
		if rate := v.s.take(v.s.failures, host(v.From)); rate != nil {
			result, err = "rate", rate
		}
	}
	v.s.o.Metrics.Counter("collector_sign_ins_total", method, result).Inc()
	return err
}

func (v *Visit) took(method string) func() {
	at := time.Now()
	return func() { v.s.o.Metrics.Histogram("collector_sign_in_seconds", method).Observe(time.Since(at).Seconds()) }
}

// tooMany refuses who failed too often: a hash is expensive, and so is a
// request to a directory.
func (v *Visit) tooMany(method string) error {
	wait := v.s.failures.over(host(v.From))
	if wait <= 0 {
		return nil
	}
	v.attempt = &accesslog.Object{Method: method}
	v.s.o.Metrics.Counter("collector_sign_ins_total", method, "rate").Inc()
	return waitError{errcode.New(errcode.APIRateLimit), wait}
}

// EnterPassword signs a person in with their name and password. Whatever is
// wrong gives AZ-1701.
func (v *Visit) EnterPassword(c *Caller, name, password, zone string) (Entry, error) {
	defer v.took(methodPassword)()
	if err := v.tooMany(methodPassword); err != nil {
		return Entry{}, err
	}
	x, err := v.s.o.Accounts.SignIn(v.ctx, strings.TrimSpace(name), password)
	if err != nil {
		return Entry{}, v.refusedSignIn(methodPassword, x, err)
	}
	return v.enter(c, methodPassword, x, zone)
}

// enter opens the session that follows: the one of the setup while something
// is left, or the one of the person.
func (v *Visit) enter(c *Caller, method string, x accounts.Signed, zone string) (Entry, error) {
	return v.open(c, x, zone, &accesslog.Object{Method: method}, nil)
}

// open is enter with what the record says, and the proof of a provider.
func (v *Visit) open(c *Caller, x accounts.Signed, zone string, object *accesslog.Object, of *proof) (Entry, error) {
	a, method := v.s.o.Accounts, object.Method
	kind, who, ok := session.Normal, (*access.Identity)(nil), false
	if x.Step != "" {
		kind = session.Setup
		who, ok = a.Setup(x.User.ID)
	} else {
		who, ok = a.Identity(x.User.ID)
	}
	if !ok { // it changed meanwhile
		return Entry{}, v.refusedSignIn(method, x, errcode.New(errcode.AccountRefused))
	}
	was := c.who
	c.who = who
	object.Session = string(kind)
	text, err := v.begin(who, kind, zone, of, func(session.Session) error {
		return c.record(accesslog.Record{Action: accesslog.SessionBegin, Object: object})
	})
	if err != nil {
		c.who = was
		v.s.o.Metrics.Counter("collector_sign_ins_total", method, "limit").Inc()
		return Entry{}, err
	}
	if v.Session != nil {
		if v.Session.Kind == session.Setup {
			v.s.o.Sessions.EndFor(v.Session.ID, session.Finished)
		} else {
			v.end(c, v.Who)
		}
	}
	if kind == session.Normal {
		a.Entered(who.ID)
		v.s.o.Metrics.Counter("collector_sign_ins_total", method, "ok").Inc()
	}
	return Entry{Cookie: text, Step: x.Step}, nil
}

// Step is what a person who is still signing in has to do now.
func (v *Visit) Step() accounts.Step {
	if v.Session == nil || v.Session.Kind != session.Setup {
		return ""
	}
	if !v.Session.CodeRight {
		if u, err := v.s.o.Accounts.User(v.Who.ID); err == nil && u.TOTP != nil {
			return accounts.StepCode
		}
	}
	return v.s.o.Accounts.Next(v.Who.ID)
}

// at refuses a step that is not the one of this session.
func (v *Visit) at(s accounts.Step) error {
	if v.Step() != s {
		return errcode.New(errcode.APINotFound)
	}
	return nil
}

// next goes on after a step: with another one, or with the session of the
// person.
func (v *Visit) next(c *Caller, method string) (Entry, error) {
	if s := v.s.o.Accounts.Next(v.Who.ID); s != "" {
		return Entry{Step: s}, nil
	}
	return v.enter(c, method, accounts.Signed{User: &accounts.User{ID: v.Who.ID, Name: v.Who.Name}}, v.Session.Zone)
}

// EnterCode checks the code of the second factor, or a recovery code.
func (v *Visit) EnterCode(c *Caller, code string) (Entry, error) {
	if err := v.at(accounts.StepCode); err != nil {
		return Entry{}, err
	}
	defer v.took(methodCode)()
	x, err := v.s.o.Accounts.Code(v.Who.ID, code)
	if err != nil {
		return Entry{}, v.refusedSignIn(methodCode, x, err)
	}
	v.s.o.Sessions.CodeWasRight(v.Session.ID)
	return v.next(c, methodCode)
}

// EnterNewPassword chooses the password that replaces the one-time one.
func (v *Visit) EnterNewPassword(c *Caller, password string) (Entry, error) {
	if err := v.at(accounts.StepPassword); err != nil {
		return Entry{}, err
	}
	if err := c.choosePassword(password); err != nil {
		return Entry{}, err
	}
	return v.next(c, methodPassword)
}

// choosePassword changes the own password. The session that asks goes on, and
// the others end.
func (c *Caller) choosePassword(password string) error {
	was := c.who.Generation
	c.s.o.Sessions.Follow(c.session, was+1)
	err := c.s.o.Accounts.ChoosePassword(c.ctx, c.who.ID, password, func() error {
		return c.s.o.Admin.Record(c.actor(), admin.ActionUserPassword, c.who.ID, "password: chosen")
	})
	if err != nil {
		c.s.o.Sessions.Follow(c.session, was)
	}
	return err
}

// Enrolment is the second factor that this session began to set up.
func (v *Visit) Enrolment() (*accounts.Enrolment, error) {
	return v.s.o.Accounts.Enrolment(v.Session.ID, v.Who.ID)
}

// EnterEnrolment adds the second factor, and returns the recovery codes: they
// are shown this once.
func (v *Visit) EnterEnrolment(c *Caller, code string) (Entry, []string, error) {
	if err := v.at(accounts.StepEnroll); err != nil {
		return Entry{}, nil, err
	}
	codes, err := c.enrol(code)
	if err != nil {
		return Entry{}, nil, err
	}
	e, err := v.next(c, methodCode)
	return e, codes, err
}

func (c *Caller) enrol(code string) ([]string, error) {
	return c.s.o.Accounts.Enrol(c.session, c.who.ID, code, func() error {
		return c.s.o.Admin.Record(c.actor(), admin.ActionUserSecondFactor, c.who.ID, "second_factor: on")
	})
}

// Renewed returns the text of the cookie of a session whose person has more
// permissions than when it began, or nothing.
func (v *Visit) Renewed() string {
	if v.Session == nil {
		return ""
	}
	return v.s.o.Sessions.Grown(v.Session.ID, v.Who)
}

// tokenEnters refuses what tokens do not open any more (008 FR-016).
func (v *Visit) tokenEnters(kind session.Kind) error {
	if kind == session.Normal && !v.s.o.Accounts.TokensOpenAll() {
		return errcode.New(errcode.TokensOnlyMonitor)
	}
	return nil
}
