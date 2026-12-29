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
	V       int            `json:"v"` // version of this structure
	Version string         `json:"version"`
	UptimeS int64          `json:"uptime_s"` // seconds since the start
	Ready   bool           `json:"ready"`
	Failing []string       `json:"failing,omitempty"` // conditions that are not met; see `/readyz`
	Agents  AgentCounts    `json:"agents"`
	HEP     []HEPSource    `json:"hep_sources"`
	Calls   CallCounts     `json:"calls"`
	WriteQ  WriteQueue     `json:"write_queue"`
	Storage *StorageStatus `json:"storage"`       // null without a database
	API     *APIStatus     `json:"api,omitempty"` // absent while the API is turned off
	UI      *UIStatus      `json:"ui,omitempty"`  // absent while the API is turned off
	// Analysis is what calls are analyzed with.
	Analysis AnalysisStatus `json:"analysis"`
	// Correlation is how the legs of the same call are being joined.
	Correlation CorrelationStatus `json:"correlation"`
	// Alerts are the rules, the active alerts and where they are sent.
	Alerts AlertsStatus `json:"alerts"`
	// Metrics is who sees the names in them.
	Metrics MetricsStatus   `json:"metrics"`
	Events  []observe.Event `json:"events"` // the latest ones
}

// CorrelationStatus is the correlation part of the status view (007
// contracts/configuration.md). The counts of links are since the start.
type CorrelationStatus struct {
	Enabled     bool              `json:"enabled"`
	Legs        int               `json:"legs"`         // in memory: in progress, and those that ended a moment ago
	MemoryBytes int64             `json:"memory_bytes"` // in use
	MaxBytes    int64             `json:"max_bytes"`    // limit of that memory
	Queue       int               `json:"queue"`        // summaries that wait to be compared
	Links       map[string]uint64 `json:"links"`        // found, by method; a method without any is absent
	// Pending counts the probable links of the last 24 hours that nobody
	// reviewed. It is absent until it is counted, and without a database.
	Pending  *int64           `json:"pending,omitempty"`
	SetAside int              `json:"set_aside"` // header values that are not used, because calls that are not related have them
	Sources  []PlatformStatus `json:"sources"`   // platforms of the configuration, and those that sent pairs
}

// AlertsStatus is the part of the alerts (009 contracts/configuration.md).
type AlertsStatus struct {
	EvaluatedAt  *time.Time          `json:"evaluated_at"` // null before the first evaluation
	Rules        map[string]int      `json:"rules"`        // by state; a state without any is absent
	Active       int                 `json:"active"`       // that are not silenced
	Silenced     int                 `json:"silenced"`
	Destinations []DestinationStatus `json:"destinations"`
}

// DestinationStatus is where alerts are sent.
type DestinationStatus struct {
	Name    string     `json:"name"`
	Kind    string     `json:"kind"`            // `webhook`, `alertmanager` or `zabbix`
	State   string     `json:"state"`           // `answers`, `silent`, or `unknown` until it is tried
	Since   *time.Time `json:"since,omitempty"` // of that state
	Error   string     `json:"error,omitempty"` // the last one
	Queued  int        `json:"queued"`          // that wait
	Dropped uint64     `json:"dropped"`         // since the start
}

// MetricsStatus is about `/metrics`.
type MetricsStatus struct {
	// Names is who sees the names of trunks and tenants, besides those with
	// the token: `local`, `token` for nobody else, or `off` for nobody.
	Names      string `json:"names"`
	PlainToken bool   `json:"plain_token,omitempty"` // it arrived from another host without encryption
}

// PlatformStatus is a platform that says which channels belong together.
type PlatformStatus struct {
	Name       string     `json:"name"`
	Kind       string     `json:"kind"`                   // `asterisk`, or `pairs` of who sent pairs since the start
	State      string     `json:"state"`                  // `connected`, `connecting`, `refused` or `off`; `sends` of `pairs`
	Since      time.Time  `json:"since"`                  // of that state
	LastDataAt *time.Time `json:"last_data_at,omitempty"` // absent while it said nothing
	Linked     uint64     `json:"linked"`                 // links that it gave
	Unmatched  uint64     `json:"unmatched"`              // pairs with a call that is not in memory
	Error      string     `json:"error,omitempty"`        // why it is not connected
}

// AnalysisStatus is the analysis part of the status view.
type AnalysisStatus struct {
	Profile string `json:"profile"`
	Version int64  `json:"definitions_version"` // 0 while nobody changed the defaults
	// Unreadable is why the saved definitions cannot be read. The defaults
	// are in use then.
	Unreadable string `json:"definitions_unreadable,omitempty"`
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

// Notices is what whoever manages the installation has to know on every page
// (005 FR-016). It is read from memory: nothing is measured for it.
type Notices struct {
	Storage string // `ready`, `paused` or `unavailable`; empty without a database
	Pause   Pause  // of a paused one
	// CertificateNotAfter is set when the certificate of the API is about to
	// expire, or did.
	CertificateNotAfter *time.Time
	CertificateUnusable bool // the newer files are not in use
	// Drops counts the events of the last day that say that data was lost
	// or deleted before its time.
	Drops   int
	DropsAt time.Time // the latest of them
}

// Pause is the limit that paused the writes, and what was measured.
type Pause struct {
	Reason           string // storage.PauseFreeSpace and the others
	Value, Threshold float64
}

// DropsFor is how long an event stays in Notices.
const DropsFor = 24 * time.Hour

// Setup is what connecting a node needs of the configuration.
type Setup struct {
	TokenTTL     time.Duration // of an enrollment token
	AgentAddress string        // where agents connect; its host can be empty
	// The HEP listeners as host:port; empty for one that is turned off.
	HEPUDP, HEPTCP, HEPTLS string
	HEPInternalCA          bool // the TLS listener uses the certificate of the internal CA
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
