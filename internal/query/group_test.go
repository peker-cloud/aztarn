// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package query

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/errcode"
)

const legA, legB, legC = "018f3c2e-7d10-7a4b-9c55-1f2e3d4c5b6a", "018f3c2e-7d10-7a4b-9c55-1f2e3d4c5b6b", "018f3c2e-7d10-7a4b-9c55-1f2e3d4c5b6c"

// Requirements: 007/FR-025
func TestGroupIsACallIdentifier(t *testing.T) {
	for _, p := range []Place{Calls, Live, DeepSearch} {
		q, err := Parse("group:"+strings.ToUpper(legA)+" code:200", p)
		if p == Live {
			q, err = Parse("group:"+strings.ToUpper(legA), p)
		}
		if err != nil || !strings.HasPrefix(q.String(), `group:"`+legA) && !strings.HasPrefix(q.String(), "group:"+legA) || len(q.NotMeasured()) != 0 || !q.Indexed() {
			t.Errorf("%s: %v %v", p, q, err)
		}
	}
	for text, why := range map[string]string{
		"group:none": "every call of the range", "group:x": "identifier of a call", "group:" + legA[:30] + "*": "identifier of a call", "group:*": "identifier of a call",
		"group:" + strings.ReplaceAll(legA, "-", ""): "identifier of a call", "group:" + legA[:35] + "g": "identifier of a call", `group:"none"`: "identifier of a call",
	} {
		_, err := Parse(text, Calls)
		e, ok := errors.AsType[*Error](err)
		if !ok || e.Code != errcode.QueryInvalid || !strings.Contains(e.Error(), why) || e.Position != 6 {
			t.Errorf("%s: %v", text, err)
		}
	}
	if _, err := Parse("group:"+legA, Transactions); err == nil {
		t.Error("accepted for traffic outside calls")
	}
}

// Requirements: 007/FR-025
func TestLegsOfAQuery(t *testing.T) {
	q, err := Parse("-group:"+legA+" (group:"+legB+" OR group:"+legA+") partial:no", Live)
	if err != nil {
		t.Fatal(err)
	}
	yes := func(q *Query, call string) bool { return q.Match(&Values{Call: call, Partial: new(false)}) }
	if yes(q, legA) || yes(q, legB) {
		t.Error("it finds calls before it is resolved")
	}
	var asked []string
	found, err := q.WithLegs(func(call string) ([]string, error) {
		asked = append(asked, call)
		return map[string][]string{legA: {legA, legC}, legB: {legB, legC}}[call], nil
	})
	if err != nil || len(asked) != 2 || found.String() != q.String() {
		t.Fatalf("%v, asked %v", err, asked)
	}
	if yes(found, legA) || !yes(found, legB) || yes(found, legC) {
		t.Errorf("%t %t %t", yes(found, legA), yes(found, legB), yes(found, legC))
	}
	if yes(q, legB) || len(q.Legs()) != 0 {
		t.Error("the first query changed")
	}
	l := found.Legs()
	if len(l) != 2 || l[0].Of != legA || !slices.Equal(l[1].All(), []string{legB, legC}) {
		t.Fatalf("%+v", l)
	}
	l[0].Set([]string{legA}) // the link was taken back
	if !yes(found, legC) {
		t.Error("the change was not seen")
	}
	if same, err := (&Query{}).WithLegs(nil); err != nil || same.Root != nil {
		t.Error("an empty query")
	}
	fails := errors.New("x")
	if _, err := q.WithLegs(func(string) ([]string, error) { return nil, fails }); !errors.Is(err, fails) {
		t.Error(err)
	}
}
