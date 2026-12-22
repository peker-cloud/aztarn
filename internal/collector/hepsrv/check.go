// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hepsrv

import (
	"net/netip"

	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/hep"
)

// Refusal reasons, the labels of collector_hep_refused_total
// (contracts/hep-input.md).
const (
	ReasonTooLarge         = "hep_too_large"
	ReasonMalformed        = "hep_malformed"
	ReasonUnknownSource    = "hep_unknown_source"
	ReasonV2NeedsNoKey     = "hep_v2_needs_no_key"
	ReasonWrongKey         = "hep_wrong_key"
	ReasonUnknownNodeID    = "hep_unknown_node_id"
	ReasonMissingTimestamp = ingest.ReasonMissingTimestamp
	ReasonUnsupportedType  = "hep_unsupported_type"
	ReasonQueueFull        = "hep_queue_full"
	ReasonStreamMalformed  = "hep_stream_malformed"
	ReasonRTCPMalformed    = "hep_rtcp_malformed"
	ReasonConnectionLimit  = "hep_connection_limit"
	ReasonCallIDTooLong    = ingest.ReasonCallIDTooLong
)

// MaxPacket is the largest HEP packet accepted.
const MaxPacket = hep.MaxSize

// Check applies packet checks 1 to 7 of contracts/hep-input.md, in order,
// to a packet received from addr. It returns the decoded packet and its
// source, or the reason of the first check that fails; the source is
// returned with every reason after the source check. Check 8 (the UDP
// queue) belongs to the listener.
func Check(b []byte, from netip.Addr, srcs *Sources) (*hep.Packet, *Source, string) {
	if len(b) > MaxPacket {
		return nil, nil, ReasonTooLarge
	}
	p, err := hep.Decode(b)
	if err != nil {
		return nil, nil, ReasonMalformed
	}
	src := srcs.Lookup(from)
	switch {
	case src == nil:
		return p, nil, ReasonUnknownSource
	case p.Version != 3 && !src.NoKey:
		return p, src, ReasonV2NeedsNoKey
	case !src.NoKey && !src.KeyMatches(p.AuthKey):
		return p, src, ReasonWrongKey
	case !src.NodeAllowed(p.NodeID):
		return p, src, ReasonUnknownNodeID
	case p.Time.IsZero() || p.Time.UnixNano() <= 0:
		return p, src, ReasonMissingTimestamp
	case p.Type != hep.TypeSIP && p.Type != hep.TypeRTCP:
		return p, src, ReasonUnsupportedType
	}
	return p, src, ""
}

// authenticated reports whether a refusal happens after the packet was
// shown to come from its source: only then is it recorded on the node,
// so packets without the key cannot create node entries.
func authenticated(reason string) bool {
	switch reason {
	case ReasonUnknownSource, ReasonV2NeedsNoKey, ReasonWrongKey, ReasonUnknownNodeID, ReasonTooLarge, ReasonMalformed, ReasonStreamMalformed, ReasonConnectionLimit:
		return false
	}
	return true
}
