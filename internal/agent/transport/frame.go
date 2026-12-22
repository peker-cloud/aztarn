// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package transport

import (
	"bufio"
	"encoding/binary"
	"io"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	"github.com/peker-cloud/aztarn/internal/errcode"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// MaxFrame is the largest frame either side accepts (contracts/agent-protocol.md).
const MaxFrame = 4 << 20

// frameBatchField is Frame.batch's field number.
const frameBatchField = 5

// AppendFrame appends a length-prefixed frame to buf.
func AppendFrame(buf []byte, f *agentv1.Frame) ([]byte, error) {
	start := len(buf)
	buf = append(buf, 0, 0, 0, 0)
	buf, err := proto.MarshalOptions{}.MarshalAppend(buf, f)
	if err != nil {
		return buf[:start], err
	}
	return putLen(buf, start)
}

// AppendBatchFrame appends a frame carrying an already marshaled
// BatchEnvelope without decoding it again.
func AppendBatchFrame(buf, envelope []byte) ([]byte, error) {
	start := len(buf)
	buf = append(buf, 0, 0, 0, 0)
	buf = protowire.AppendTag(buf, frameBatchField, protowire.BytesType)
	buf = protowire.AppendBytes(buf, envelope)
	return putLen(buf, start)
}

func putLen(buf []byte, start int) ([]byte, error) {
	n := len(buf) - start - 4
	if n > MaxFrame {
		return buf[:start], errcode.New(errcode.AgentBadFrame, n)
	}
	binary.BigEndian.PutUint32(buf[start:], uint32(n))
	return buf, nil
}

// Reader reads frames, reusing one buffer.
type Reader struct {
	r   *bufio.Reader
	buf []byte
	// Unknown counts frames with a oneof case this version does not know.
	Unknown uint64
}

// NewReader returns a frame reader.
func NewReader(r io.Reader) *Reader { return &Reader{r: bufio.NewReaderSize(r, 64<<10)} }

// Read reads one frame into f. A declared length above MaxFrame or a frame
// that does not decode is AZ-1022; the connection must then be closed.
func (r *Reader) Read(f *agentv1.Frame) error {
	var hdr [4]byte
	if _, err := io.ReadFull(r.r, hdr[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n > MaxFrame {
		return errcode.New(errcode.AgentBadFrame, n)
	}
	if cap(r.buf) < int(n) {
		r.buf = make([]byte, n)
	}
	b := r.buf[:n]
	if _, err := io.ReadFull(r.r, b); err != nil {
		return err
	}
	if err := (proto.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(b, f); err != nil {
		return errcode.Wrap(errcode.AgentBadFrame, err, n)
	}
	if f.Msg == nil && n > 0 {
		r.Unknown++
	}
	return nil
}
