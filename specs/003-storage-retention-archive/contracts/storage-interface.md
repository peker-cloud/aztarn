# Contract: Storage Interface

For 002 (writes), 004 to 007, 010 and 013 (read). It replaces the durability sentence of 002's [call-sink.md](../../002-collector-ingest/contracts/call-sink.md).

```go
// Package storage
type Writer interface {
	// Write stores a batch completely or not at all, and returns once it
	// is committed (R-05). A record already stored is skipped without
	// error. ErrPaused: the free-space limit was reached; try again later.
	Write(ctx context.Context, batch []writeq.Record) error
	Ready(ctx context.Context) error
}

type Reader interface {
	// ReadCall reads one row, its detail block and its late additions.
	// Day may be zero when it is not known.
	// A call outside the scope (004) is answered as one that is not stored.
	ReadCall(ctx context.Context, ref CallRef, s access.Scope) (*StoredCall, error)
	ListCalls(ctx context.Context, q CallRange) (*CallPage, error)
	ReadAggregates(ctx context.Context, q AggregateRange) (*AggregatePage, error)
	Days(ctx context.Context) ([]Day, error)
}

type CallRef struct { UUID writeq.UUID; Day Date }
type CallRange struct { From, To time.Time; After *Cursor; Limit int } // Limit 1–1,000
type Cursor struct { Start time.Time; UUID writeq.UUID }

type StoredCall struct {
	State      State // found, detail_expired, detail_unreadable, detail_too_large, not_found
	Row        CallRow
	Detail     *callv1.CallDetail // nil unless found
	Additions  []*callv1.LateAddition
	Rehydrated bool
	Archived   bool   // the archive holds this day
	Version    string // schema and dictionary of an unreadable block
}
```

Since 004, `Reader` also has the reads of [storage-reading.md](../../004-search-api/contracts/storage-reading.md) for search, counts, transactions and deep search.

`Maintainer` is internal to `internal/storage` and the `aztarn storage` commands.

## Rules every backend passes (contract tests)

1. A batch written twice, or written again with other records added, stores each record once.
2. If a write fails at any point, none of its records is visible.
3. What is read equals what was written: absent stays absent, raw SIP is equal byte for byte, times keep microseconds.
4. A list has no duplicates and no gaps while new calls are being written with later start times.
5. A row whose detail day was dropped reads as `detail_expired`, never as `not_found`.
6. Dropping a day removes exactly that type and day.
7. A read that exceeds its time limit ends with an error and leaves the connection usable.
8. A call whose block is over the limit is stored with its row, and reads as `detail_too_large`.
9. `ErrPaused` is returned while the limit is reached, and nothing is stored.

## Errors

`ErrPaused`, `ErrUnavailable` (try again), `ErrTimeout`, `ErrInvalid`. Everything else is a programming error and is logged with its AZ code.
