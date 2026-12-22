// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package status

import (
	"os"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/peker-cloud/aztarn/internal/agent/config"
)

// Diag is the diag bundle (`aztarn agent status --diag`): one JSON
// document an operator can attach to a report. It never carries the
// enrollment token, HEP passwords or key material.
type Diag struct {
	V            int            `json:"v"`
	Version      string         `json:"version"`
	Status       *Snapshot      `json:"status"`
	Config       map[string]any `json:"config"` // effective, secrets removed, YAML keys
	Kernel       string         `json:"kernel"`
	Capabilities Capabilities   `json:"capabilities"`
	Logs         []string       `json:"logs"` // last lines, oldest first
}

// Capabilities are the capability sets and user of the agent process
// (/proc/self/status), as hexadecimal masks.
type Capabilities struct {
	UID        *string `json:"uid"`
	GID        *string `json:"gid"`
	CapInh     *string `json:"cap_inh"`
	CapPrm     *string `json:"cap_prm"`
	CapEff     *string `json:"cap_eff"`
	CapBnd     *string `json:"cap_bnd"`
	CapAmb     *string `json:"cap_amb"`
	NoNewPrivs *string `json:"no_new_privs"`
}

// DiagSource is what the agent provides to build the bundle.
type DiagSource struct {
	Version string
	Kernel  string
	Config  func() *config.Config
	Status  func() *Snapshot
	Logs    func() []string
	// ProcStatus reads /proc/self/status; nil reads the real file.
	ProcStatus func() ([]byte, error)
}

// BuildDiag assembles the bundle.
func BuildDiag(s DiagSource) *Diag {
	d := &Diag{V: Version, Version: s.Version, Kernel: s.Kernel, Logs: []string{}}
	if s.Status != nil {
		d.Status = s.Status()
	}
	if s.Config != nil {
		if c := s.Config(); c != nil {
			d.Config = ConfigMap(config.Redacted(c))
		}
	}
	if s.Logs != nil {
		d.Logs = append(d.Logs, s.Logs()...)
	}
	read := s.ProcStatus
	if read == nil {
		read = func() ([]byte, error) { return os.ReadFile("/proc/self/status") }
	}
	if b, err := read(); err == nil {
		d.Capabilities = ParseCapabilities(b)
	}
	return d
}

// ConfigMap returns the configuration keyed as in the configuration file.
func ConfigMap(c *config.Config) map[string]any {
	b, err := yaml.Marshal(c)
	if err != nil {
		return nil
	}
	var m map[string]any
	if yaml.Unmarshal(b, &m) != nil {
		return nil
	}
	return m
}

// ParseCapabilities reads the capability and identity lines of a
// /proc/<pid>/status file. Missing lines stay null.
func ParseCapabilities(status []byte) Capabilities {
	var c Capabilities
	for _, l := range strings.Split(string(status), "\n") {
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		v = strings.Join(strings.Fields(v), " ")
		switch k {
		case "Uid":
			c.UID = Ptr(v)
		case "Gid":
			c.GID = Ptr(v)
		case "CapInh":
			c.CapInh = Ptr(v)
		case "CapPrm":
			c.CapPrm = Ptr(v)
		case "CapEff":
			c.CapEff = Ptr(v)
		case "CapBnd":
			c.CapBnd = Ptr(v)
		case "CapAmb":
			c.CapAmb = Ptr(v)
		case "NoNewPrivs":
			c.NoNewPrivs = Ptr(v)
		}
	}
	return c
}
