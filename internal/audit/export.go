// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package audit

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Formats of an export.
const (
	CSV  = "csv"
	JSON = "json"
)

// JSONEntry is an Entry as the API and the export write it.
type JSONEntry struct {
	At      time.Time      `json:"at"`
	Record  string         `json:"record"` // `administrative` or `access`
	Who     *JSONWho       `json:"who"`    // null when nobody was known
	From    *string        `json:"from"`   // address of the client
	Client  *string        `json:"client"`
	Action  string         `json:"action"`
	Object  map[string]any `json:"object"`  // what it was about; only what applies
	Changes []string       `json:"changes"` // `name: before -> after`
	Result  string         `json:"result"`  // `ok`, `partial`, `refused` or `error`
	Code    *string        `json:"code"`
	Calls   *int           `json:"calls"` // that it returned
	Count   int            `json:"count"` // more than 1 when a record summarizes refused requests of a minute
	Until   *time.Time     `json:"until"` // the last of them
}

// JSONWho is who did something.
type JSONWho struct {
	Kind  string  `json:"kind"` // `user`, `token` or `process`
	ID    *string `json:"id"`
	Name  string  `json:"name"`
	Token *string `json:"token"` // ID of the token through which a person acted
}

// AsJSON returns the form of an entry in the API.
func (e *Entry) AsJSON() JSONEntry {
	text := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	out := JSONEntry{
		At: e.At, Record: e.Record, From: text(e.From), Client: text(e.Client), Action: e.Action, Object: e.Object, Changes: e.Changes,
		Result: e.Result, Code: text(e.Code), Calls: e.Calls, Count: max(e.Count, 1), Until: e.Until,
	}
	if out.Changes == nil {
		out.Changes = []string{}
	}
	if w := e.Who; w != nil {
		out.Who = &JSONWho{w.Kind, text(w.ID), w.Name, text(w.Token)}
	}
	return out
}

var columns = []string{"at", "record", "who_kind", "who_id", "who_name", "token", "from", "client", "action", "object", "changes", "result", "code", "calls", "count", "until"}

// Incomplete is the result of the last row of an export that ended before
// all the records were written.
const Incomplete = "incomplete"

// Export writes the records that pass the filter, MaxExport at most, the
// newest first. started is called before the first byte, and can still refuse
// it. An export that does not have everything says so at its end.
func (r *Reader) Export(ctx context.Context, who string, f *Filter, format string, out io.Writer, started func() error) error {
	if !f.valid() || format != CSV && format != JSON {
		return errcode.New(errcode.APIRequestInvalid, "the range, the filters or the format")
	}
	end, err := r.begin(who)
	if err != nil {
		return err
	}
	defer end()
	m, err := r.merge(f, nil)
	if err != nil {
		return err
	}
	defer m.close()
	if err := started(); err != nil {
		return err
	}
	var x writer = &rows{w: csv.NewWriter(out)}
	if format == JSON {
		x = &array{w: out}
	}
	if err := x.begin(); err != nil {
		return err
	}
	deadline := r.clk.Now().Add(exportFor)
	last := f.To
	for n := 0; ; n++ {
		e, err := m.next(ctx, func() bool { return r.clk.Now().After(deadline) })
		switch {
		case err != nil && !errors.Is(err, errSlow):
			return err
		case err == nil && e == nil:
			return x.end(nil)
		case err != nil || n == MaxExport:
			if e != nil {
				last = e.At
			}
			return x.end(&last)
		}
		if last = e.At; x.write(e) != nil {
			return context.Canceled // nobody reads it
		}
	}
}

type writer interface {
	begin() error
	write(e *Entry) error
	end(incomplete *time.Time) error // from where on nothing older was written
}

// rows is a table for a spreadsheet.
type rows struct{ w *csv.Writer }

func (x *rows) begin() error { return x.w.Write(columns) }

func (x *rows) write(e *Entry) error {
	who := e.Who
	if who == nil {
		who = &Who{}
	}
	object := ""
	if len(e.Object) > 0 {
		b, _ := json.Marshal(e.Object) // it came from JSON
		object = string(b)
	}
	calls, until := "", ""
	if e.Calls != nil {
		calls = strconv.Itoa(*e.Calls)
	}
	if e.Until != nil {
		until = e.Until.UTC().Format(time.RFC3339Nano)
	}
	row := []string{
		e.At.UTC().Format(time.RFC3339Nano), e.Record, who.Kind, who.ID, who.Name, who.Token, e.From, e.Client, e.Action, object, strings.Join(e.Changes, "\n"),
		e.Result, e.Code, calls, strconv.Itoa(max(e.Count, 1)), until,
	}
	for i := range row {
		row[i] = inert(row[i])
	}
	return x.w.Write(row)
}

func (x *rows) end(incomplete *time.Time) error {
	if incomplete != nil {
		row := make([]string, len(columns))
		row[0], row[11] = incomplete.UTC().Format(time.RFC3339Nano), Incomplete
		if err := x.w.Write(row); err != nil {
			return err
		}
	}
	x.w.Flush()
	return x.w.Error()
}

// inert keeps a spreadsheet from running a text as a formula.
func inert(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// array is an object with the records.
type array struct {
	w io.Writer
	n int
}

func (x *array) begin() error {
	_, err := io.WriteString(x.w, `{"records":[`)
	return err
}

func (x *array) write(e *Entry) error {
	b, err := json.Marshal(e.AsJSON())
	if err != nil {
		return err
	}
	sep := "\n"
	if x.n++; x.n > 1 {
		sep = ",\n"
	}
	_, err = x.w.Write(append([]byte(sep), b...))
	return err
}

func (x *array) end(incomplete *time.Time) error {
	b, err := json.Marshal(incomplete)
	if err == nil {
		_, err = io.WriteString(x.w, "\n],\"complete\":"+strconv.FormatBool(incomplete == nil)+",\"complete_from\":"+string(b)+"}\n")
	}
	return err
}
