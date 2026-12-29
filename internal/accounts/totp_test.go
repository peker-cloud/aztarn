// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package accounts

import (
	"crypto/sha1" //nolint:gosec // RFC 6238
	"encoding/binary"
	"image"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"rsc.io/qr"

	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Requirements: 008/FR-002
func TestCodesOfRFC6238(t *testing.T) {
	secret := []byte("12345678901234567890")
	for at, want := range map[int64]string{59: "94287082", 1111111109: "07081804", 1111111111: "14050471", 1234567890: "89005924", 2000000000: "69279037", 20000000000: "65353130"} {
		if got := codeOf(secret, at/period); got != want[2:] { // the last 6 of 8 digits
			t.Errorf("at %d: %s, want %s", at, got, want[2:])
		}
	}
	if sha1.Size != factorBytes {
		t.Error("the secret has another length than the hash")
	}
}

// Requirements: 008/FR-002
func TestSecondFactor(t *testing.T) {
	r := newRig(t)
	u := r.person("ann", RoleAdmin)
	if x, err := r.SignIn(t.Context(), "ann", "the password of ann"); err != nil || x.Step != StepEnroll {
		t.Fatalf("%+v %v", x, err)
	}
	a, err := r.Enrolment("s", u.ID)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := r.Enrolment("s", u.ID)
	c, _ := r.Enrolment("other", u.ID)
	if a.Key != b.Key || a.Key == c.Key {
		t.Error("the key is not that of the session")
	}
	_, err = r.Enrol("s", u.ID, "000000", nil)
	is(t, "a wrong code", err, errcode.FactorCodeWrong)
	secret, codes := r.enrol(u.ID)
	at := func(shift int64) string { return codeOf(secret, r.clk.Now().Unix()/period+shift) }
	enter := func(name, code string, want bool) {
		t.Helper()
		if x, err := r.SignIn(t.Context(), "ann", "the password of ann"); err != nil || x.Step != StepCode {
			t.Fatalf("%s: %+v %v", name, x, err)
		}
		x, err := r.Code(u.ID, code)
		if (err == nil) != want || want && x.Step != "" {
			t.Errorf("%s: %+v %v", name, x, err)
		}
		if !want {
			is(t, name, err, errcode.AccountRefused)
		}
		r.waits.clear(u.ID, r.clk.Now())
	}
	enter("the code of the enrolment", at(0), false)
	r.clk.Advance(5 * time.Minute)
	enter("two periods before", at(-2), false)
	enter("two periods after", at(2), false)
	enter("the previous period", at(-1), true)
	enter("again", at(-1), false)
	enter("the next period, typed with a space", at(1)[:3]+" "+at(1)[3:], true)
	enter("the current one, after the next", at(0), false)
	if len(codes) != 10 {
		t.Fatal(codes)
	}
	enter("a recovery code", strings.ToUpper(codes[3]), true)
	enter("a recovery code again", codes[3], false)
	enter("another, without hyphens", strings.ReplaceAll(codes[4], "-", ""), true)
	if n := len(r.read(u.ID).Recovery); n != 8 {
		t.Errorf("%d codes are left", n)
	}
	r.open() // a code never works twice, also after a start
	enter("after a start", at(1), false)
	fresh, err := r.NewRecovery(u.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	enter("one that was replaced", codes[5], false)
	enter("a new one", fresh[5], true)
	r.clk.Advance(enrolFor)
	if _, err := r.Enrol("other", u.ID, codeOf(r.Store.enrol["other"].secret, r.clk.Now().Unix()/period), nil); !errcode.Is(err, errcode.FactorCodeWrong) {
		t.Errorf("an enrolment of 15 minutes ago: %v", err)
	}
}

// Requirements: 008/FR-002
func TestQRReadsAsTheKey(t *testing.T) {
	r := newRig(t)
	u := r.person("ann.o@example.com")
	e, err := r.Enrolment("s", u.ID)
	if err != nil {
		t.Fatal(err)
	}
	x, err := url.Parse(e.URL)
	if err != nil || x.Scheme != "otpauth" || x.Host != "totp" || x.Path != "/Aztarn:ann.o@example.com" || x.Query().Get("issuer") != "Aztarn" || x.Query().Get("secret") != strings.ToUpper(strings.ReplaceAll(e.Key, "-", "")) {
		t.Errorf("%s %v", e.URL, err)
	}
	path, side, err := e.QR()
	if err != nil {
		t.Fatal(err)
	}
	// The path is drawn, and compared with the code module by module.
	img := image.NewGray(image.Rect(0, 0, side, side))
	for _, m := range strings.SplitAfter(path, "z") {
		if m == "" {
			continue
		}
		f := strings.FieldsFunc(m, func(r rune) bool { return !strings.ContainsRune("0123456789-", r) })
		x, _ := strconv.Atoi(f[0])
		y, _ := strconv.Atoi(f[1])
		n, _ := strconv.Atoi(f[2])
		for i := range n {
			img.Pix[img.PixOffset(x+i, y)] = 1
		}
	}
	c, err := qr.Encode(e.URL, qr.M)
	if err != nil || side != c.Size+8 {
		t.Fatal(err, side)
	}
	for y := range side {
		for x := range side {
			if (img.Pix[img.PixOffset(x, y)] == 1) != c.Black(x-4, y-4) {
				t.Fatalf("module %d,%d is not as in the code", x, y)
			}
		}
	}
}

// Requirements: 008/FR-026
func TestEnrolmentsAreBounded(t *testing.T) {
	r := newRig(t)
	u := r.person("ann")
	for i := range maxEnrols + 5 {
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], uint64(i))
		if _, err := r.Enrolment(string(b[:]), u.ID); err != nil {
			t.Fatal(err)
		}
		r.clk.Advance(time.Millisecond)
	}
	if n := len(r.Store.enrol); n != maxEnrols {
		t.Errorf("%d enrolments are kept", n)
	}
	r.clk.Advance(enrolFor)
	r.forgetEnrolments()
	if n := len(r.Store.enrol); n != 0 {
		t.Errorf("%d are left", n)
	}
}
