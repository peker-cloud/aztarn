// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"fmt"
	"time"

	"github.com/peker-cloud/aztarn/internal/storage"
)

// config is the storage section of a collector that uses d, and the variables
// with its credentials.
func (d *benchDB) config() (yaml string, vars []string) {
	return fmt.Sprintf("{disk: {max_bytes: 1024GiB}, postgres: {writer: {dsn_env: BENCH_WRITER}, reader: {dsn_env: BENCH_READER}, maintenance: {dsn_env: BENCH_MAINTENANCE}, roles: {writer: %s, reader: %s}}}", d.WriterRole, d.ReaderRole),
		[]string{"BENCH_WRITER=" + d.Writer, "BENCH_READER=" + d.Reader, "BENCH_MAINTENANCE=" + d.Maintenance}
}

// preload stores AZTARN_BENCH_STORAGE_CALLS calls in the current day, as if
// the run was late in it: writes grow with the size of the indexes.
func (d *benchDB) preload(ctx context.Context) (int, error) {
	n, err := callsPerDay(0)
	if err != nil || n == 0 {
		return 0, err
	}
	templates, err := typicalCalls()
	if err != nil {
		return 0, err
	}
	s, err := d.open(ctx)
	if err != nil {
		return 0, err
	}
	defer s.Close()
	_, err = fill(ctx, s, templates, storage.DateOf(time.Now()), n, n)
	return n, err
}
