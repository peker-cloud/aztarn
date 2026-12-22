// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ratelog

import (
	"bytes"
	"context"
	"log/slog"
	"sync"
)

// RingLines is the number of log lines kept for the diag bundle.
const RingLines = 100

// Ring keeps the last lines in memory, formatted as JSON, and passes
// every record on. Placed after the rate limiter, it holds what was
// actually logged. It never writes to disk.
type Ring struct {
	next  slog.Handler
	st    *ringState
	attrs []slog.Attr
	group string
}

type ringState struct {
	mu    sync.Mutex
	lines [RingLines]string
	n     int // lines written in total
	buf   bytes.Buffer
}

// NewRing wraps next.
func NewRing(next slog.Handler) *Ring { return &Ring{next: next, st: &ringState{}} }

// Enabled reports whether next handles the level.
func (r *Ring) Enabled(ctx context.Context, l slog.Level) bool { return r.next.Enabled(ctx, l) }

// Handle keeps the record's line and passes it on.
func (r *Ring) Handle(ctx context.Context, rec slog.Record) error {
	st := r.st
	st.mu.Lock()
	st.buf.Reset()
	var h slog.Handler = slog.NewJSONHandler(&st.buf, &slog.HandlerOptions{Level: slog.LevelDebug})
	if len(r.attrs) > 0 {
		h = h.WithAttrs(r.attrs)
	}
	if r.group != "" {
		h = h.WithGroup(r.group)
	}
	if h.Handle(ctx, rec) == nil {
		st.lines[st.n%RingLines] = string(bytes.TrimRight(st.buf.Bytes(), "\n"))
		st.n++
	}
	st.mu.Unlock()
	return r.next.Handle(ctx, rec)
}

// Lines returns the kept lines, oldest first.
func (r *Ring) Lines() []string {
	st := r.st
	st.mu.Lock()
	defer st.mu.Unlock()
	k := min(st.n, RingLines)
	out := make([]string, 0, k)
	for i := st.n - k; i < st.n; i++ {
		out = append(out, st.lines[i%RingLines])
	}
	return out
}

// WithAttrs returns a handler sharing the same ring.
func (r *Ring) WithAttrs(as []slog.Attr) slog.Handler {
	return &Ring{next: r.next.WithAttrs(as), st: r.st, attrs: append(append([]slog.Attr(nil), r.attrs...), as...), group: r.group}
}

// WithGroup returns a handler sharing the same ring.
func (r *Ring) WithGroup(name string) slog.Handler {
	return &Ring{next: r.next.WithGroup(name), st: r.st, attrs: r.attrs, group: name}
}
