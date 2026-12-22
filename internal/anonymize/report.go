// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package anonymize

import (
	"os"

	"go.yaml.in/yaml/v3"
)

// Report is the summary of one run (--report). It holds counts only, never
// an original value.
type Report struct {
	Packets            int            `yaml:"packets"`
	PacketsRewritten   int            `yaml:"packets_rewritten"`
	FramesDropped      int            `yaml:"frames_dropped"` // not decodable as IP: dropped rather than copied
	TCPStreamsAdjusted int            `yaml:"tcp_streams_adjusted"`
	FragmentsRebuilt   int            `yaml:"fragments_rebuilt"` // IPv4 datagrams split again
	RTPPackets         int            `yaml:"rtp_packets"`
	RTPPayload         string         `yaml:"rtp_payload"`
	TimeShift          string         `yaml:"time_shift"`
	Identifiers        map[string]int `yaml:"identifiers"` // per kind
	Verified           bool           `yaml:"verified"`
	Survivors          Survivors      `yaml:"survivors,omitempty"`
}

// Write stores the report as YAML.
func (r *Report) Write(path string) error {
	b, err := yaml.Marshal(r)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}
