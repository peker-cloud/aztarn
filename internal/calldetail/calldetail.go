// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package calldetail

import (
	"embed"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/klauspost/compress/zstd"
	"google.golang.org/protobuf/proto"

	"github.com/peker-cloud/aztarn/internal/errcode"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
)

// Limits of a block (spec 003 data-model.md, Bounds).
const (
	// MaxBlock is the largest block that is stored. The detail row of a
	// call over it is stored without its block.
	MaxBlock = 16 << 20
	// MaxDecoded is the most a block may decompress to.
	MaxDecoded = 64 << 20
)

// Schema is the detail schema this version writes.
const Schema = int(callv1.Schema_SCHEMA_V1)

// ZstdID is the dictionary ID inside the zstd frames of dictionary n.
// Private dictionaries use numbers from 32768.
func ZstdID(n uint32) uint32 { return 1<<15 + n }

// Block is an encoded message with what is stored beside it.
type Block struct {
	Schema int    // schema of the message
	DictID uint32 // dictionary number; 0 is none
	Data   []byte // zstd
}

//go:embed dict
var dictFS embed.FS

var (
	// The agent, in the same binary, never pays for these.
	dicts   = sync.OnceValue(loadDicts)
	readers = sync.OnceValue(newReaders)
)

func loadDicts() map[uint32][]byte {
	out := map[uint32][]byte{}
	ents, err := dictFS.ReadDir("dict")
	if err != nil {
		panic("calldetail: " + err.Error())
	}
	for _, e := range ents {
		name, ok := strings.CutSuffix(e.Name(), ".zdict")
		if !ok {
			continue
		}
		n, err := strconv.ParseUint(name, 10, 15)
		if err != nil || n == 0 {
			panic("calldetail: dictionary file " + e.Name() + " has no number")
		}
		b, err := dictFS.ReadFile("dict/" + e.Name())
		if err != nil {
			panic("calldetail: " + err.Error())
		}
		out[uint32(n)] = b
	}
	return out
}

// current is the newest dictionary, or 0 without any.
func current() uint32 { return slices.Max(append(dictIDs(), 0)) }

func dictIDs() []uint32 {
	var ids []uint32
	for n := range dicts() {
		ids = append(ids, n)
	}
	slices.Sort(ids)
	return ids
}

func newReaders() map[uint32]*zstd.Decoder {
	out := map[uint32]*zstd.Decoder{}
	for _, n := range append(dictIDs(), 0) {
		opts := []zstd.DOption{
			zstd.WithDecoderConcurrency(0), zstd.WithDecoderLowmem(true),
			zstd.WithDecoderMaxMemory(MaxDecoded), zstd.WithDecoderMaxWindow(MaxDecoded),
		}
		if n != 0 {
			opts = append(opts, zstd.WithDecoderDicts(dicts()[n]))
		}
		d, err := zstd.NewReader(nil, opts...)
		if err != nil {
			panic(fmt.Sprintf("calldetail: dictionary %d: %v", n, err))
		}
		out[n] = d
	}
	return out
}

// Encoder writes blocks. It is safe for concurrent use.
type Encoder struct {
	enc  *zstd.Encoder
	dict uint32
}

// NewEncoder returns an encoder with the newest dictionary.
func NewEncoder() (*Encoder, error) { return NewEncoderDict(current()) }

// NewEncoderDict returns an encoder with dictionary n; 0 is none.
func NewEncoderDict(n uint32) (*Encoder, error) {
	// Two encoders at most: shards close calls far slower than an
	// encoder compresses, and each encoder keeps its buffers.
	opts := []zstd.EOption{
		zstd.WithEncoderLevel(zstd.SpeedDefault), zstd.WithLowerEncoderMem(true),
		zstd.WithEncoderConcurrency(2), zstd.WithWindowSize(1 << 20),
	}
	if n != 0 {
		d, ok := dicts()[n]
		if !ok {
			return nil, fmt.Errorf("calldetail: dictionary %d is not known", n)
		}
		opts = append(opts, zstd.WithEncoderDict(d))
	}
	enc, err := zstd.NewWriter(nil, opts...)
	if err != nil {
		return nil, fmt.Errorf("calldetail: %w", err)
	}
	return &Encoder{enc: enc, dict: n}, nil
}

// Detail encodes the detail of a call.
func (e *Encoder) Detail(d *callv1.CallDetail) (Block, error) { return e.encode(d, int(d.GetSchema())) }

// Late encodes a late addition.
func (e *Encoder) Late(d *callv1.LateAddition) (Block, error) { return e.encode(d, int(d.GetSchema())) }

func (e *Encoder) encode(m proto.Message, schema int) (Block, error) {
	b, err := proto.MarshalOptions{Deterministic: true}.Marshal(m)
	if err != nil {
		return Block{}, fmt.Errorf("calldetail: %w", err)
	}
	return Block{Schema: schema, DictID: e.dict, Data: e.enc.EncodeAll(b, nil)}, nil
}

// Unreadable is the error of a block that this version cannot read. It
// unwraps to AZ-1220.
type Unreadable struct {
	Schema int // of the block; 0 when it is not known
	DictID uint32
	Cause  error
}

func (e *Unreadable) Error() string { return e.Unwrap().Error() }

// Unwrap returns the coded error.
func (e *Unreadable) Unwrap() error {
	return errcode.Wrap(errcode.StorageDetailUnreadable, e.Cause, e.Schema, e.DictID)
}

// Version names the schema and dictionary, for display.
func (e *Unreadable) Version() string {
	return fmt.Sprintf("schema %d, dictionary %d", e.Schema, e.DictID)
}

var (
	errSchema = errors.New("schema not known to this version")
	errDict   = errors.New("dictionary not known to this version")
	errSize   = errors.New("block over the size limit")
)

// DecodeDetail decodes the detail of a call. Every error is *Unreadable,
// and no partial result is returned. A Schema of 0 in b means that it was
// not stored; the schema inside the block is always checked.
func DecodeDetail(b Block) (*callv1.CallDetail, error) {
	d := &callv1.CallDetail{}
	if err := decode(b, d, func() int { return int(d.GetSchema()) }); err != nil {
		return nil, err
	}
	return d, nil
}

// DecodeLate decodes a late addition, with the rules of DecodeDetail.
func DecodeLate(b Block) (*callv1.LateAddition, error) {
	d := &callv1.LateAddition{}
	if err := decode(b, d, func() int { return int(d.GetSchema()) }); err != nil {
		return nil, err
	}
	return d, nil
}

func decode(b Block, m proto.Message, schema func() int) error {
	if b.Schema != 0 && b.Schema != Schema {
		return &Unreadable{Schema: b.Schema, DictID: b.DictID, Cause: errSchema}
	}
	raw, err := Decompress(b)
	if err != nil {
		return err
	}
	return parse(b, raw, m, schema)
}

// ParseDetail is DecodeDetail for a block that is already decompressed. The
// result does not share raw.
func ParseDetail(b Block, raw []byte) (*callv1.CallDetail, error) {
	d := &callv1.CallDetail{}
	if err := parse(b, raw, d, func() int { return int(d.GetSchema()) }); err != nil {
		return nil, err
	}
	return d, nil
}

// ParseLate is ParseDetail for a late addition.
func ParseLate(b Block, raw []byte) (*callv1.LateAddition, error) {
	d := &callv1.LateAddition{}
	if err := parse(b, raw, d, func() int { return int(d.GetSchema()) }); err != nil {
		return nil, err
	}
	return d, nil
}

func parse(b Block, raw []byte, m proto.Message, schema func() int) error {
	fail := func(schema int, cause error) error {
		return &Unreadable{Schema: schema, DictID: b.DictID, Cause: cause}
	}
	if err := proto.Unmarshal(raw, m); err != nil {
		return fail(b.Schema, err)
	}
	if s := schema(); s != Schema {
		return fail(s, errSchema)
	}
	return nil
}

// Current tells whether a decompressed block says that it has the schema of
// this program, which is its first field.
func Current(raw []byte) bool { return len(raw) > 1 && raw[0] == 0x08 && int(raw[1]) == Schema }

// Decompress returns the Protobuf message of a block, without looking into
// it. Every error is *Unreadable.
func Decompress(b Block) ([]byte, error) { return AppendRaw(nil, b) }

// AppendRaw appends what Decompress returns to buf, whose room is used
// again.
func AppendRaw(buf []byte, b Block) ([]byte, error) {
	r, ok := readers()[b.DictID]
	switch {
	case !ok:
		return nil, &Unreadable{Schema: b.Schema, DictID: b.DictID, Cause: errDict}
	case len(b.Data) > MaxBlock:
		return nil, &Unreadable{Schema: b.Schema, DictID: b.DictID, Cause: errSize}
	}
	raw, err := r.DecodeAll(b.Data, buf)
	if err == nil && len(raw)-len(buf) > MaxDecoded {
		err = errSize
	}
	if err != nil {
		return nil, &Unreadable{Schema: b.Schema, DictID: b.DictID, Cause: err}
	}
	return raw, nil
}

// Compress makes the block of a message that Decompress returned.
func (e *Encoder) Compress(schema int, raw []byte) Block {
	return Block{Schema: schema, DictID: e.dict, Data: e.enc.EncodeAll(raw, nil)}
}
