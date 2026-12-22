// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ratelog

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
)

// Limits of the handler (spec 001 R-18).
const (
	PerWindow = 10          // records per message key per window
	Window    = time.Minute // window length
	MaxKeys   = 1024        // distinct keys tracked; more pass through unlimited
)

// SummaryMessage is the message of the line that reports suppressed records.
const SummaryMessage = "log records suppressed"

type entry struct {
	start      time.Time
	n          int
	suppressed int
	level      slog.Level
}

type state struct {
	mu   sync.Mutex
	clk  clock.Clock
	keys map[string]*entry
}

// Handler lets each message key through at most PerWindow times per
// Window and then logs one summary line with the suppressed count. The
// message text is the key: agent log calls use constant messages and put
// variable data in attributes.
type Handler struct {
	next slog.Handler
	st   *state
}

// New wraps next.
func New(next slog.Handler, clk clock.Clock) *Handler {
	return &Handler{next: next, st: &state{clk: clk, keys: map[string]*entry{}}}
}

// Enabled reports whether next handles the level.
func (h *Handler) Enabled(ctx context.Context, l slog.Level) bool { return h.next.Enabled(ctx, l) }

// Handle passes the record on or counts it as suppressed.
func (h *Handler) Handle(ctx context.Context, r slog.Record) error {
	now := h.st.clk.Now()
	h.st.mu.Lock()
	e, ok := h.st.keys[r.Message]
	if !ok {
		if len(h.st.keys) >= MaxKeys {
			h.st.mu.Unlock()
			return h.next.Handle(ctx, r)
		}
		e = &entry{start: now}
		h.st.keys[r.Message] = e
	}
	var summary *slog.Record
	if now.Sub(e.start) >= Window {
		if e.suppressed > 0 {
			s := summaryRecord(now, r.Message, e)
			summary = &s
		}
		*e = entry{start: now}
	}
	pass := e.n < PerWindow
	if pass {
		e.n++
	} else {
		e.suppressed++
		e.level = max(e.level, r.Level)
	}
	h.st.mu.Unlock()
	if summary != nil {
		if err := h.next.Handle(ctx, *summary); err != nil {
			return err
		}
	}
	if !pass {
		return nil
	}
	return h.next.Handle(ctx, r)
}

func summaryRecord(now time.Time, key string, e *entry) slog.Record {
	r := slog.NewRecord(now, max(e.level, slog.LevelWarn), SummaryMessage, 0)
	r.AddAttrs(slog.String("key", key), slog.Int("suppressed", e.suppressed), slog.Duration("window", Window))
	return r
}

// Flush logs the summaries of every finished window with suppressed
// records. The agent calls it once a minute so a burst that stops is
// still reported.
func (h *Handler) Flush(ctx context.Context) error {
	now := h.st.clk.Now()
	h.st.mu.Lock()
	var out []slog.Record
	for k, e := range h.st.keys {
		if now.Sub(e.start) >= Window {
			if e.suppressed > 0 {
				out = append(out, summaryRecord(now, k, e))
			}
			delete(h.st.keys, k)
		}
	}
	h.st.mu.Unlock()
	for _, r := range out {
		if err := h.next.Handle(ctx, r); err != nil {
			return err
		}
	}
	return nil
}

// WithAttrs shares the limits with the new handler.
func (h *Handler) WithAttrs(as []slog.Attr) slog.Handler {
	return &Handler{next: h.next.WithAttrs(as), st: h.st}
}

// WithGroup shares the limits with the new handler.
func (h *Handler) WithGroup(name string) slog.Handler {
	return &Handler{next: h.next.WithGroup(name), st: h.st}
}
