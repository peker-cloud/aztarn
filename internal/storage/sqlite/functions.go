// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sqlite

import (
	"database/sql/driver"
	"net/netip"

	"modernc.org/sqlite"

	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/query/sqlgen"
)

// The functions that the statements of searches use. The driver adds them to
// every connection that is opened later.
func init() {
	sqlite.MustRegisterDeterministicScalarFunction(sqlgen.FuncInBlock, 3, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		addr, ok := args[0].(string)
		first, ok2 := args[1].(string)
		bits, ok3 := args[2].(int64)
		if !ok || !ok2 || !ok3 {
			return nil, nil
		}
		a, err := netip.ParseAddr(addr)
		if err != nil {
			return nil, nil
		}
		f, err := netip.ParseAddr(first)
		if err != nil {
			return nil, err
		}
		if netip.PrefixFrom(f, int(bits)).Contains(a) {
			return int64(1), nil
		}
		return int64(0), nil
	})
	text := func(name string, fn func(string) string) {
		sqlite.MustRegisterDeterministicScalarFunction(name, 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			if s, ok := args[0].(string); ok {
				if s = fn(s); s != "" {
					return s, nil
				}
			}
			return nil, nil
		})
	}
	text(sqlgen.FuncUser, query.UserPart)
	text(sqlgen.FuncDigits, func(s string) string { d, _ := query.Digits(s); return d })
}
