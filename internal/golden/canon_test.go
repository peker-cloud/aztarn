// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package golden

import (
	"net/netip"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

func sample() Node {
	hop := NewMap().
		Set("t_us", Micros(1500*time.Microsecond)).
		Set("src", Addr(netip.MustParseAddrPort("192.0.2.10:5060"))).
		Set("dst", Addr(netip.MustParseAddrPort("[2001:db8::1]:5061"))).
		Set("method", Str("INVITE"))
	return NewMap().
		Set("case", Str("basic-call")).
		Set("zeta_before_alpha", Bool(true)).
		Set("alpha", Int(-3)).
		Set("loss", Decimal3(0.5)).
		Set("jitter_us", Micros(2*time.Millisecond+300*time.Microsecond)).
		Set("hops", List{hop, NewMap().Set("t_us", Int(9)).Set("status", Int(200))}).
		Set("empty_list", List{}).
		Set("empty_map", NewMap()).
		Set("nothing", Null()).
		Set("tricky", List{Str("true"), Str("123"), Str(""), Str("a: b"), Str("x #y"), Str("line\nbreak"), Str("señal"), Str("@tag"), Str("- dash"), Str("plain text")})
}

const sampleWant = `case: basic-call
zeta_before_alpha: true
alpha: -3
loss: 0.500
jitter_us: 2300
hops:
  - t_us: 1500
    src: 192.0.2.10:5060
    dst: "[2001:db8::1]:5061"
    method: INVITE
  - t_us: 9
    status: 200
empty_list: []
empty_map: {}
nothing: null
tricky:
  - "true"
  - "123"
  - ""
  - "a: b"
  - "x #y"
  - "line\nbreak"
  - señal
  - "@tag"
  - "- dash"
  - plain text
`

// Requirements: 012/FR-002
func TestCanonicalYAMLIsStableAndOrdered(t *testing.T) {
	got := string(Marshal(sample()))
	if got != sampleWant {
		t.Fatalf("canonical output differs:\ngot:\n%s\nwant:\n%s", got, sampleWant)
	}
	again, err := Canonicalize([]byte(got))
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != got {
		t.Fatalf("regenerating changed the output:\nfirst:\n%s\nsecond:\n%s", got, again)
	}
}

// Requirements: 012/FR-002
func TestCanonicalYAMLParsesBackToTheSameValues(t *testing.T) {
	var v map[string]any
	if err := yaml.Unmarshal(Marshal(sample()), &v); err != nil {
		t.Fatal(err)
	}
	tricky := v["tricky"].([]any)
	want := []string{"true", "123", "", "a: b", "x #y", "line\nbreak", "señal", "@tag", "- dash", "plain text"}
	for i, w := range want {
		if s, ok := tricky[i].(string); !ok || s != w {
			t.Errorf("tricky[%d] = %#v, want %q", i, tricky[i], w)
		}
	}
	if v["jitter_us"] != 2300 || v["loss"] != 0.5 || v["nothing"] != nil {
		t.Errorf("scalars parsed as %v %v %v", v["jitter_us"], v["loss"], v["nothing"])
	}
}

// Requirements: 012/FR-002
func TestCanonicalizeNormalizesFormatting(t *testing.T) {
	in := "b:   {y: 2, x: 1}\na: [1, 2.5, 'q']\nc: 0.12345\n"
	want := "b:\n  y: 2\n  x: 1\na:\n  - 1\n  - 2.500\n  - q\nc: 0.123\n"
	got, err := Canonicalize([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if IsCanonical([]byte(in)) {
		t.Error("non-canonical input reported as canonical")
	}
	if !IsCanonical([]byte(want)) {
		t.Error("canonical input reported as non-canonical")
	}
}

func TestMapRejectsDuplicateKeys(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("duplicate key accepted")
		}
	}()
	NewMap().Set("a", Int(1)).Set("a", Int(2))
}

func TestCanonicalizeRejectsDuplicateKeysAndAnchors(t *testing.T) {
	for _, in := range []string{"a: 1\na: 2\n", "a: &x 1\nb: *x\n"} {
		if _, err := Canonicalize([]byte(in)); err == nil {
			t.Errorf("accepted %q", in)
		}
	}
}
