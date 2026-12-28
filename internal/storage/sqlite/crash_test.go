// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sqlite

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/storage"
)

const crashEnv = "AZTARN_TEST_SQLITE_CRASH"

func TestMain(m *testing.M) {
	if v := os.Getenv(crashEnv); v != "" {
		os.Exit(crashChild(v))
	}
	os.Exit(m.Run())
}

const crashCalls = 20

// crashBatch has every kind of record, in two days.
func crashBatch(n byte, today storage.Date) []writeq.Record {
	enc, err := calldetail.NewEncoder()
	if err != nil {
		panic(err)
	}
	var out []writeq.Record
	for i := range byte(crashCalls) {
		at := today.Add(-int(i % 2)).Time().Add(time.Duration(i) * time.Second)
		r := callAt(n, at)
		r.UUID[1] = i
		b, err := enc.Detail(&callv1.CallDetail{Schema: callv1.Schema_SCHEMA_V1, CallUuid: r.UUID[:]})
		if err != nil {
			panic(err)
		}
		r.Detail, r.DetailDictID = b.Data, b.DictID
		out = append(out, r)
	}
	at := today.Time()
	return append(
		out,
		&writeq.LateAddition{UUID: writeq.UUID{n}, CallUUID: writeq.UUID{n, 0}, Day: today, Detail: []byte{1}},
		&writeq.AggregateRows{Rows: []writeq.AggregateRow{
			{RowID: fmt.Sprint("o", n), Minute: at, Kind: writeq.KindOutcome, Name: "answered", Count: 1},
			{RowID: fmt.Sprint("m", n), Minute: at, Kind: writeq.KindMethod, Name: "OPTIONS", Count: 1},
		}},
		&writeq.NonInviteTx{UUID: writeq.UUID{n}, Day: today, StartAt: at, Src: netip.MustParseAddrPort("192.0.2.10:5060"), Dst: netip.MustParseAddrPort("198.51.100.20:5060")},
	)
}

// crashChild stores batch 1, stops in the middle of batch 2 and waits to be
// killed.
func crashChild(arg string) int {
	f := strings.SplitN(arg, "|", 3)
	n, _ := strconv.Atoi(f[1])
	ctx, today := context.Background(), storage.DateOf(time.Now())
	s, err := Open(ctx, Options{Dir: f[2]}, StartOptions{Days: []storage.Date{today.Add(-1), today}})
	if err == nil {
		err = s.Write(ctx, crashBatch(1, today))
	}
	if err != nil {
		fmt.Println(err)
		return 1
	}
	s.fault = func(step string, i int) error {
		if step == f[0] && i == n {
			fmt.Println("stopped", today)
			_, _ = io.Copy(io.Discard, os.Stdin) // until it is killed
		}
		return nil
	}
	fmt.Println("not stopped:", s.Write(ctx, crashBatch(2, today)))
	return 1
}

// batches counts the rows of each batch in every table.
func batches(t *testing.T, s *Store, today storage.Date) map[string][2]int {
	t.Helper()
	out := map[string][2]int{}
	for typ, tables := range dayTables {
		for _, d := range []storage.Date{today.Add(-1), today} {
			f, err := s.files.acquire(t.Context(), storage.TypeDay{Type: typ, Day: d}, toRead)
			if err != nil {
				t.Fatal(err)
			}
			if f == nil {
				continue
			}
			defer s.files.release(f)
			var ok string
			if err := f.read.QueryRow("PRAGMA integrity_check").Scan(&ok); err != nil || ok != "ok" {
				t.Errorf("%s of %s: %s %v", typ, d, ok, err)
			}
			for _, table := range tables {
				if strings.HasPrefix(table, "quality_") {
					continue // the batch has none
				}
				c := out[table]
				for i := range c {
					var n int
					id := []byte{byte(i + 1)}
					query := "SELECT count(*) FROM " + table + " WHERE substr("
					switch table {
					case "call", "call_detail":
						query += "call_uuid, 1, 1) = ?"
					case "call_addition":
						query += "addition_uuid, 1, 1) = ?"
					case "non_invite_tx":
						query += "tx_uuid, 1, 1) = ?"
					default:
						continue
					}
					if err := f.read.QueryRow(query, id).Scan(&n); err != nil {
						t.Fatal(err)
					}
					c[i] += n
				}
				if strings.HasSuffix(table, "aggregate") {
					var n int
					if err := f.read.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
						t.Fatal(err)
					}
					c = [2]int{min(n, 1), max(n-1, 0)}
				}
				out[table] = c
			}
		}
	}
	return out
}

// A process that is killed while it stores a batch leaves files that open
// without repair, and the batch is stored whole or not at all.
//
// Requirements: 003/FR-016, 003/FR-027
func TestKilledWhileWriting(t *testing.T) {
	t.Parallel()
	// The batch touches 7 files: 2 of details, aggregates, non-INVITE counts
	// and transactions, and 2 of calls.
	const last = 6
	for _, c := range []struct {
		step   string
		n      int
		stored bool
	}{
		{stepRecord, 0, false},
		{stepJournal, 0, false},
		{stepFile, 0, true},
		{stepFile, 1, true},
		{stepFile, last, true},
		{stepClear, 0, true},
	} {
		t.Run(c.step+strconv.Itoa(c.n), func(t *testing.T) {
			t.Parallel()
			o := testOptions(t)
			cmd := exec.Command(os.Args[0])
			cmd.Env = append(os.Environ(), crashEnv+"="+c.step+"|"+strconv.Itoa(c.n)+"|"+o.Dir)
			stdin, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			defer stdin.Close()
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			line, _ := bufio.NewReader(out).ReadString('\n')
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			day, ok := strings.CutPrefix(strings.TrimSpace(line), "stopped ")
			if !ok {
				t.Fatalf("child: %s", line)
			}
			today, err := storage.ParseDate(day)
			if err != nil {
				t.Fatal(err)
			}

			s := openStore(t, o, today)
			want := map[string][2]int{"call": {crashCalls}, "call_detail": {crashCalls}, "call_addition": {1}, "minute_aggregate": {1}, "non_invite_aggregate": {1}, "non_invite_tx": {1}}
			if c.stored {
				for k, v := range want {
					want[k] = [2]int{v[0], v[0]}
				}
			}
			if got := batches(t, s, today); fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("stored %v\nwant %v", got, want)
			}
			// The queue of the next process may send it again.
			if err := s.Write(t.Context(), crashBatch(2, today)); err != nil {
				t.Fatal(err)
			}
			for k, v := range batches(t, s, today) {
				if v[0] != v[1] {
					t.Errorf("%s written again: %v", k, v)
				}
			}
		})
	}
}
