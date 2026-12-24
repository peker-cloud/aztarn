# Contract: Storage Reading for Search

It extends the `Reader` of [003](../../003-storage-retention-archive/contracts/storage-interface.md). The methods are added to the interface by the stories that need them; `Search` is the first. Both backends run the same contract tests. Names of the final code may differ; the rules may not.

```go
type Reader interface {
	// … of 003 …

	// Search runs one step: the calls of [From, To) that match, newest
	// first. More tells that the limit was reached inside the step.
	Search(ctx context.Context, q SearchStep) (*SearchResult, error)
	// SumAggregates adds counts by time step and dimension.
	SumAggregates(ctx context.Context, q SumStep) ([]Sum, error)
	// LargestGroups returns the keys with the highest counts between the
	// first and the last bound of q, the largest first.
	LargestGroups(ctx context.Context, q SumStep, limit int) ([][]string, error)
	// Transactions is Search over the traffic outside calls. Their times are
	// not kept by day, so every stored day is asked.
	Transactions(ctx context.Context, q SearchStep) (*TransactionResult, error)
	ReadTransaction(ctx context.Context, uuid writeq.UUID, s access.Scope) (*StoredTransaction, error)
}

// Background reads for deep searches, with connections of its own. The
// Background method of each store returns it.
type Background interface {
	Searcher // Search; its rows have only UUID, day, start and nodes
	Days(ctx context.Context) ([]Day, error)
	// Details gives the blocks of up to 500 calls of one day, with their
	// late additions, in no order.
	Details(ctx context.Context, day Date, calls []writeq.UUID, fn func(*DetailBlock) error) error
	// Release ends the connections until the next read.
	Release()
}

type SumStep struct {
	Type    DayType // TypeMinute (calls) or TypeNonInvite (traffic outside calls)
	Scope   access.Scope
	Bounds  []time.Time // whole minutes: step i is [Bounds[i], Bounds[i+1])
	By      []Dimension // node, source, name (outcome or method); at most two
	Groups  [][]string  // keys counted apart; the rest is OtherGroups (-1)
	Nodes, Sources, Names []string // any of them; all when empty
	Timeout time.Duration
}

type SearchStep struct {
	Query   *query.Query
	Scope   access.Scope // required; the zero value allows nothing
	From    time.Time
	To      time.Time
	Before  *Cursor     // newest first: strictly before it
	Limit   int
	Timeout time.Duration // of this step; storage.read_timeout when 0
}
```

## Rules every backend passes

1. The same data and query give the same calls in the same order in both backends, equal to the reference of the tests.
2. A call is found by its start time, whatever day it is stored under.
3. A step that reaches its time limit returns `ErrTimeout`, has no effect on the next one, and leaves the connection usable. Cancelling the context ends the statement in the database.
4. No statement contains a character that came from a query or a scope.
5. A scope limits every method; a call outside it is not distinguishable from an unknown one.
6. A day dropped during a step gives `ErrDayDropped`, never a shorter answer without a sign. A day whose first records are being written is not a dropped one: it has no matches yet.
7. Absent values follow [research R-02](../research.md#r-02-absent-values-fr-016).
8. `Background` and `Reader` never wait for each other's connections. Its statements use no parallel workers.
9. `Details` gives no block for a call without one, and a block without data for one that was over the limit and not stored. Late additions are looked for in the day of the call and in the two next to it, because they carry the day of their call (003 FR-025). `ErrDayDropped` means that the details of the day were dropped meanwhile.
10. The credentials used cannot write (the reader role; `query_only` in SQLite).

`ReadCall` of 003 also takes a `Scope` for the API. `aztarn storage call` runs as root and passes the one that allows everything.
