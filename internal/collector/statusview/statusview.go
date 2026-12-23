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
	V       int             `json:"v"`
	Version string          `json:"version"`
	UptimeS int64           `json:"uptime_s"`
	Ready   bool            `json:"ready"`
	Failing []string        `json:"failing,omitempty"`
	Agents  AgentCounts     `json:"agents"`
	HEP     []HEPSource     `json:"hep_sources"`
	Calls   CallCounts      `json:"calls"`
	WriteQ  WriteQueue      `json:"write_queue"`
	Storage *StorageStatus  `json:"storage"`
	API     *APIStatus      `json:"api,omitempty"` // absent while the API is turned off
	Events  []observe.Event `json:"events"`
}

// AgentCounts counts enrolled agents by state.
type AgentCounts struct {
	Connected int `json:"connected"`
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
	Cap    int `json:"cap"`
}

// WriteQueue is the queue in front of storage.
type WriteQueue struct {
	Bytes     int64 `json:"bytes"`
	MaxBytes  int64 `json:"max_bytes"`
	SinkReady bool  `json:"sink_ready"`
}

// StorageStatus is the storage part of the status view (003
// contracts/cli.md). What was not measured is absent.
type StorageStatus struct {
	Backend string `json:"backend"`
	State   string `json:"state"` // ready, paused or unavailable
	Schema  int    `json:"schema,omitempty"`
	// FreePct is the free space of storage.disk.path, next to its limit.
	FreePct    *float64 `json:"free_pct,omitempty"`
	MinFreePct int      `json:"min_free_pct,omitempty"`
	Bytes      *int64   `json:"bytes,omitempty"`
	// MaxBytes is storage.disk.max_bytes, the limit of Bytes.
	MaxBytes int64 `json:"max_bytes,omitempty"`
	// Days is the number of days with stored data that can be read, by
	// type.
	Days          map[storage.DayType]int `json:"days,omitempty"`
	PreparedUntil string                  `json:"prepared_until,omitempty"`
	// WaitingArchive counts the expired days kept until their upload is
	// confirmed.
	WaitingArchive  int              `json:"waiting_archive"`
	LastMaintenance *MaintenanceDone `json:"last_maintenance,omitempty"`
}

// MaintenanceDone is the last maintenance: failed when a step of the last
// day did not succeed in its newest try.
type MaintenanceDone struct {
	At     time.Time `json:"at"`
	Result string    `json:"result"` // ok or failed
}

// APIStatus is the API part of the status view (004 contracts/cli.md).
type APIStatus struct {
	Listen    string `json:"listen"`
	Encrypted bool   `json:"encrypted"` // by the collector itself
	// CertificateNotAfter is the end of validity of its certificate.
	CertificateNotAfter *time.Time `json:"certificate_not_after,omitempty"`
	// CertificateError says why the newer files are not in use.
	CertificateError string `json:"certificate_error,omitempty"`
	Tokens           int    `json:"tokens"` // valid ones
	Connections      int    `json:"connections"`
}
