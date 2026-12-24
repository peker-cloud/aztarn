// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package contracttest

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// blocks reads the details of calls of a day, in the form "call late size".
func (s *suite) blocks(day storage.Date, calls ...writeq.UUID) ([]string, error) {
	var out []string
	err := s.Background.Details(s.t.Context(), day, calls, func(b *storage.DetailBlock) error {
		state := "ok"
		if b.Block.Data == nil {
			state = "too large"
		} else if b.Late {
			if _, err := calldetail.DecodeLate(b.Block); err != nil {
				state = "unreadable"
			}
		} else if _, err := calldetail.DecodeDetail(b.Block); err != nil {
			state = "unreadable"
		}
		out = append(out, fmt.Sprintf("%s late=%t %s", b.Call, b.Late, state))
		return nil
	})
	slices.Sort(out)
	return out, err
}

func (s *suite) hasBlocks(what string, day storage.Date, calls []writeq.UUID, want ...string) {
	s.t.Helper()
	got, err := s.blocks(day, calls...)
	s.ok(err)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		s.t.Errorf("%s: %q, want %q", what, got, want)
	}
}

func details(t *testing.T, s *suite) {
	whole, damaged, large, other := s.call(1, day1, day1.Time()), s.call(2, day1, day1.Time()), s.call(3, day1, day1.Time()), s.call(4, day2, day2.Time())
	damaged.Detail = append([]byte{1}, damaged.Detail...)
	large.Detail = noise(calldetail.MaxBlock + 1)
	same, _ := s.addition(1, day1, whole.UUID)
	next, _ := s.addition(2, day2, whole.UUID) // another day than its call
	orphan, _ := s.addition(3, day1, other.UUID)
	big, _ := s.addition(4, day1, damaged.UUID)
	big.Detail = noise(calldetail.MaxBlock + 1)
	s.write(whole, damaged, large, other, same, next, orphan, big)

	line := func(r *writeq.CallRecord, late bool, state string) string {
		return fmt.Sprintf("%s late=%t %s", r.UUID, late, state)
	}
	all := []writeq.UUID{whole.UUID, damaged.UUID, large.UUID, other.UUID, id("call", 99)}
	s.hasBlocks("first day", day1, all,
		line(whole, false, "ok"), line(whole, true, "ok"), line(whole, true, "ok"),
		line(damaged, false, "unreadable"), line(damaged, true, "too large"), line(large, false, "too large"), line(other, true, "ok"))
	s.hasBlocks("only what was asked for", day1, []writeq.UUID{large.UUID}, line(large, false, "too large"))
	s.hasBlocks("second day", day2, []writeq.UUID{other.UUID}, line(other, false, "ok"), line(other, true, "ok"))
	s.hasBlocks("a day that is not stored", day1.Add(-50), all)

	// The bytes are those that were written.
	s.ok(s.Background.Details(t.Context(), day2, []writeq.UUID{other.UUID}, func(b *storage.DetailBlock) error {
		if !b.Late && (!bytes.Equal(b.Block.Data, other.Detail) || b.Block.DictID != other.DetailDictID) {
			t.Error("another block than the one that was written")
		}
		return nil
	}))
	// An error of the reader ends it and is returned as it is.
	stop, n := errors.New("enough"), 0
	if err := s.Background.Details(t.Context(), day1, all, func(*storage.DetailBlock) error { n++; return stop }); err != stop || n != 1 { //nolint:errorlint // the same error
		t.Errorf("%v after %d blocks", err, n)
	}
	for _, calls := range [][]writeq.UUID{nil, make([]writeq.UUID, storage.MaxDetails+1)} {
		if err := s.Background.Details(t.Context(), day1, calls, nil); !errors.Is(err, storage.ErrInvalid) {
			t.Errorf("%d calls: %v", len(calls), err)
		}
	}
	// It searches as the other reader does.
	r, err := s.Background.Search(t.Context(), s.step("callid:call-4@example.com"))
	s.ok(err)
	if len(r.Rows) != 1 || r.Rows[0].UUID != other.UUID || r.Rows[0].Day != other.Day || !r.Rows[0].FirstAt.Equal(other.FirstAt) || !slices.Equal(r.Rows[0].Nodes, other.Nodes) {
		t.Errorf("%+v", r.Rows)
	}
}

func detailsDropped(t *testing.T, s *suite) {
	a, b := s.call(1, day1, day1.Time()), s.call(2, day2, day2.Time())
	late, _ := s.addition(1, day2, a.UUID)
	s.write(a, b, late)
	s.AfterDetailDays(func() { s.drop(storage.TypeDetail, day1, storage.DropRetention) })
	if got, err := s.blocks(day1, a.UUID); !errors.Is(err, storage.ErrDayDropped) {
		t.Errorf("%q, %v", got, err)
	}
	// Afterwards the block is absent, and the addition of the other day is not.
	s.hasBlocks("dropped before", day1, []writeq.UUID{a.UUID}, fmt.Sprintf("%s late=true ok", a.UUID))
}

// Jobs that hold every connection of theirs take none of the searches.
func detailsConnections(t *testing.T, s *suite) {
	c := s.call(1, day1, day1.Time())
	s.write(c)
	var held, done sync.WaitGroup
	held.Add(storage.MaxBackground)
	release := make(chan struct{})
	for range storage.MaxBackground {
		done.Go(func() {
			once := sync.OnceFunc(held.Done)
			defer once()
			if err := s.Background.Details(t.Context(), day1, []writeq.UUID{c.UUID}, func(*storage.DetailBlock) error {
				once()
				<-release
				return nil
			}); err != nil {
				t.Error(err)
			}
		})
	}
	held.Wait()
	var searches sync.WaitGroup
	for range 8 { // more than any backend has connections for searches
		searches.Go(func() {
			q := s.step("")
			q.Timeout = 10 * time.Second
			if r, err := s.Reader.Search(t.Context(), q); err != nil || len(r.Rows) != 1 {
				t.Errorf("a search beside the jobs: %v", err)
			}
		})
	}
	searches.Wait()
	close(release)
	done.Wait()
}
