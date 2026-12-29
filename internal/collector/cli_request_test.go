// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/peker-cloud/aztarn/internal/cli"
)

// Every field of a command reaches the socket.
//
// Requirements: 008/FR-016, 006/FR-012
func TestAdminRequestIsWhole(t *testing.T) {
	var in cli.AdminRequest
	v := reflect.ValueOf(&in).Elem()
	for i := range v.NumField() {
		switch f := v.Field(i); f.Interface().(type) {
		case string:
			f.SetString("x")
		case bool:
			f.SetBool(true)
		case int:
			f.SetInt(7)
		case []string:
			f.Set(reflect.ValueOf([]string{"y"}))
		case *int64:
			f.Set(reflect.ValueOf(new(int64(3))))
		case json.RawMessage:
			f.Set(reflect.ValueOf(json.RawMessage(`{"a":1}`)))
		default:
			t.Fatalf("the test does not know the type of %s", v.Type().Field(i).Name)
		}
	}
	out, err := adminRequest(&in)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(in)
	b, _ := json.Marshal(out)
	var x, y map[string]any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil || !reflect.DeepEqual(x, y) {
		t.Errorf("sent %s, arrives %s", a, b)
	}
}
