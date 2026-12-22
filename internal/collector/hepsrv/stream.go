// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hepsrv

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// ErrStream is a TCP or TLS stream that is not a sequence of HEP v3
// packets; the connection is closed (hep_stream_malformed).
var ErrStream = errors.New("hepsrv: malformed HEP stream")

// headerLen is the HEP v3 magic and its 16-bit total length.
const headerLen = 6

// StreamReader splits a TCP or TLS stream into HEP v3 packets: each one
// starts with "HEP3" and its total length, big-endian, at most 64 KiB.
type StreamReader struct{ r *bufio.Reader }

// NewStreamReader reads packets from r.
func NewStreamReader(r io.Reader) *StreamReader {
	return &StreamReader{r: bufio.NewReaderSize(r, 32<<10)}
}

// Next returns the next packet in a new slice. It returns io.EOF when the
// stream ends between packets and an error wrapping ErrStream when the
// framing is wrong or the stream ends inside a packet.
func (s *StreamReader) Next() ([]byte, error) {
	var h [headerLen]byte
	if _, err := io.ReadFull(s.r, h[:]); err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, fmt.Errorf("%w: stream ends inside a header", ErrStream)
		}
		return nil, err
	}
	if string(h[:4]) != "HEP3" {
		return nil, fmt.Errorf("%w: no HEP3 magic", ErrStream)
	}
	n := int(binary.BigEndian.Uint16(h[4:]))
	if n < headerLen {
		return nil, fmt.Errorf("%w: length %d", ErrStream, n)
	}
	b := make([]byte, n)
	copy(b, h[:])
	if _, err := io.ReadFull(s.r, b[headerLen:]); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, fmt.Errorf("%w: stream ends inside a packet", ErrStream)
		}
		return nil, err
	}
	return b, nil
}
