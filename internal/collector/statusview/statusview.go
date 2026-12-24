// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package statusview has the status of the collector as its command and the API
// show it.
package statusview

import (
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Status is the status view of `aztarn collector status`. JSON field
// names are stable and never translated.
type Status struct {
	V       int             `json:"v"` // version of this structure
	Version string          `json:"version"`
	UptimeS int64           `json:"uptime_s"` // seconds since the start
	Ready   bool            `json:"ready"`
	Failing []string        `json:"failing,omitempty"` // conditions that are not met; see `/readyz`
	Agents  AgentCounts     `json:"agents"`
	HEP     []HEPSource     `json:"hep_sources"`
	Calls   CallCounts      `json:"calls"`
	WriteQ  WriteQueue      `json:"write_queue"`
	Storage *StorageStatus  `json:"storage"`       // null without a database
	API     *APIStatus      `json:"api,omitempty"` // absent while the API is turned off
	UI      *UIStatus       `json:"ui,omitempty"`  // absent while the API is turned off
	Events  []observe.Event `json:"events"`        // the latest ones
}

// AgentCounts counts enrolled agents by state.
type AgentCounts struct {
	Connected int `json:"connected"` // with a session now
	Enrolled  int `json:"enrolled"`
	Revoked   int `json:"revoked"`
}

// HEPSource is one HEP node in the status view.
type HEPSource struct {
	Name  string           `json:"name"`
	Auth  nodes.Auth       `json:"auth"`
	State nodes.Connection `json:"state"`
}

// CallCounts are the active calls and their cap.
type CallCounts struct {
	Active int `json:"active"`
	Cap    int `json:"cap"` // limit of active calls
}

// WriteQueue is the queue in front of storage.
type WriteQueue struct {
	Bytes     int64 `json:"bytes"`
	MaxBytes  int64 `json:"max_bytes"`  // limit of the queue
	SinkReady bool  `json:"sink_ready"` // whether the storage accepts writes
}

// StorageStatus is the storage part of the status view (003
// contracts/cli.md). What was not measured is absent.
type StorageStatus struct {
	Backend string `json:"backend"`
	State   string `json:"state"`            // `ready`, `paused` or `unavailable`
	Schema  int    `json:"schema,omitempty"` // version of the tables
	// FreePct is the free space of storage.disk.path, next to its limit.
	FreePct    *float64 `json:"free_pct,omitempty"`
	MinFreePct int      `json:"min_free_pct,omitempty"` // below it, writes are paused
	Bytes      *int64   `json:"bytes,omitempty"`        // stored, with indexes
	// MaxBytes is storage.disk.max_bytes, the limit of Bytes.
	MaxBytes int64 `json:"max_bytes,omitempty"`
	// Days is the number of days with stored data that can be read, by
	// type.
	Days          map[storage.DayType]int `json:"days,omitempty"`
	PreparedUntil string                  `json:"prepared_until,omitempty"` // the last day with its tables or files prepared
	// WaitingArchive counts the expired days kept until their upload is
	// confirmed.
	WaitingArchive  int              `json:"waiting_archive"`
	LastMaintenance *MaintenanceDone `json:"last_maintenance,omitempty"`
}

// MaintenanceDone is the last maintenance: failed when a step of the last
// day did not succeed in its newest try.
type MaintenanceDone struct {
	At     time.Time `json:"at"`
	Result string    `json:"result"` // `ok` or `failed`
}

// UIStatus is the web interface in the status view (005 contracts/cli.md).
type UIStatus struct {
	Enabled bool `json:"enabled"`
	// Sessions counts the open ones by kind, `normal` and `monitoring`.
	Sessions map[string]int `json:"sessions"`
}

// APIStatus is the API part of the status view (004 contracts/cli.md).
type APIStatus struct {
	Listen    string `json:"listen"`    // address and port
	Encrypted bool   `json:"encrypted"` // by the collector itself
	// CertificateNotAfter is the end of validity of its certificate.
	CertificateNotAfter *time.Time `json:"certificate_not_after,omitempty"`
	// CertificateError says why the newer files are not in use.
	CertificateError string `json:"certificate_error,omitempty"`
	Tokens           int    `json:"tokens"`      // valid ones
	Connections      int    `json:"connections"` // open now
	Streams          int    `json:"streams"`     // of live calls, open now
	// DeepSearches counts them by state; a state without any is absent.
	DeepSearches map[string]int `json:"deep_searches"`
}
