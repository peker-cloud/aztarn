// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hep

import (
	"encoding/binary"
	"errors"
	"fmt"
)

func addrChunks(p *Packet) (src, dst uint16, sb, db []byte, err error) {
	if !p.Src.IsValid() || !p.Dst.IsValid() || p.Src.Is4() != p.Dst.Is4() {
		return 0, 0, nil, nil, errors.New("hep: missing or mixed addresses")
	}
	if p.Src.Is4() {
		s, d := p.Src.As4(), p.Dst.As4()
		return chunkSrc4, chunkDst4, s[:], d[:], nil
	}
	s, d := p.Src.As16(), p.Dst.As16()
	return chunkSrc6, chunkDst6, s[:], d[:], nil
}

// Encode writes p as HEP v3. Family is derived from the addresses when 0.
func Encode(p *Packet) ([]byte, error) {
	srcT, dstT, sb, db, err := addrChunks(p)
	if err != nil {
		return nil, err
	}
	family := p.Family
	if family == 0 {
		family = FamilyIPv4
		if srcT == chunkSrc6 {
			family = FamilyIPv6
		}
	}
	b := append(make([]byte, 0, 128+len(p.Payload)), "HEP3\x00\x00"...)
	chunk := func(vendor, typ uint16, v []byte) {
		b = binary.BigEndian.AppendUint16(b, vendor)
		b = binary.BigEndian.AppendUint16(b, typ)
		b = binary.BigEndian.AppendUint16(b, uint16(6+len(v)))
		b = append(b, v...)
	}
	be16 := func(v uint16) []byte { return binary.BigEndian.AppendUint16(nil, v) }
	be32 := func(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }
	chunk(0, chunkFamily, []byte{family})
	chunk(0, chunkProto, []byte{p.Proto})
	chunk(0, srcT, sb)
	chunk(0, dstT, db)
	chunk(0, chunkSrcPort, be16(p.SrcPort))
	chunk(0, chunkDstPort, be16(p.DstPort))
	us := p.Time.UnixMicro()
	if us < 0 || us/1_000_000 > 0xffffffff {
		return nil, fmt.Errorf("hep: time %v cannot be encoded", p.Time)
	}
	chunk(0, chunkTimeSec, be32(uint32(us/1_000_000)))
	chunk(0, chunkTimeUsec, be32(uint32(us%1_000_000)))
	chunk(0, chunkType, []byte{p.Type})
	chunk(0, chunkNodeID, be32(p.NodeID))
	if p.KeepAlive != 0 {
		chunk(0, chunkKeepAlive, be16(p.KeepAlive))
	}
	if p.AuthKey != "" {
		chunk(0, chunkAuthKey, []byte(p.AuthKey))
	}
	if p.CorrelationID != "" {
		chunk(0, chunkCorrelation, []byte(p.CorrelationID))
	}
	if p.HasVLAN {
		chunk(0, chunkVLAN, be16(p.VLAN))
	}
	if p.NodeName != "" {
		chunk(0, chunkNodeName, []byte(p.NodeName))
	}
	for _, c := range p.Extra {
		if len(c.Data) > MaxSize-6 {
			return nil, errors.New("hep: chunk too large")
		}
		chunk(c.Vendor, c.Type, c.Data)
	}
	if len(p.Payload) > MaxSize-6 {
		return nil, errors.New("hep: payload too large")
	}
	if p.Compressed {
		chunk(0, chunkCompressed, p.Payload)
	} else {
		chunk(0, chunkPayload, p.Payload)
	}
	if len(b) > MaxSize {
		return nil, fmt.Errorf("hep: packet of %d bytes exceeds the limit", len(b))
	}
	binary.BigEndian.PutUint16(b[4:], uint16(len(b)))
	return b, nil
}

// EncodeV2 writes p as HEP v2 (no payload type, 16-bit capture ID).
func EncodeV2(p *Packet) ([]byte, error) {
	_, _, sb, db, err := addrChunks(p)
	if err != nil {
		return nil, err
	}
	family := FamilyIPv4
	if len(sb) == 16 {
		family = FamilyIPv6
	}
	hl := 8 + len(sb) + len(db) + v2TimeHeader
	if hl+len(p.Payload) > MaxSize {
		return nil, errors.New("hep: payload too large")
	}
	b := make([]byte, 0, hl+len(p.Payload))
	b = append(b, 2, byte(hl), family, p.Proto)
	b = binary.BigEndian.AppendUint16(b, p.SrcPort)
	b = binary.BigEndian.AppendUint16(b, p.DstPort)
	b = append(b, sb...)
	b = append(b, db...)
	us := p.Time.UnixMicro()
	b = binary.LittleEndian.AppendUint32(b, uint32(us/1_000_000))
	b = binary.LittleEndian.AppendUint32(b, uint32(us%1_000_000))
	b = binary.LittleEndian.AppendUint16(b, uint16(p.NodeID))
	b = append(b, 0, 0)
	return append(b, p.Payload...), nil
}
