// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package archive

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"io"
	"slices"

	kzstd "github.com/klauspost/compress/zstd"
	"github.com/parquet-go/parquet-go"
	"github.com/parquet-go/parquet-go/compress"
	"github.com/parquet-go/parquet-go/encoding/thrift"
	"github.com/parquet-go/parquet-go/format"

	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// content is the checksum of the rows of a table (contracts/archive-layout.md).
// It depends neither on the storage engine nor on compression.
type content struct {
	h    hash.Hash
	rows int64
	buf  []byte
}

func newContent() *content { return &content{h: sha256.New()} }

// absent is the length of an absent value.
const absent = 1<<32 - 1

// add adds a row; rows come in the order of their key.
func (c *content) add(row []any) error {
	b := c.buf[:0]
	for _, v := range row {
		at := len(b)
		b = append(b, 0, 0, 0, 0)
		var err error
		if b, err = canonical(b, v); err != nil {
			return err
		}
		n := uint32(len(b) - at - 4)
		if v == nil {
			n = absent
		}
		binary.BigEndian.PutUint32(b[at:], n)
	}
	c.buf = b
	c.h.Write(b)
	c.rows++
	return nil
}

func canonical(b []byte, v any) ([]byte, error) {
	switch v := v.(type) {
	case nil:
	case [16]byte:
		b = append(b, v[:]...)
	case int64:
		b = binary.BigEndian.AppendUint64(b, uint64(v))
	case bool:
		n := byte(0)
		if v {
			n = 1
		}
		b = append(b, n)
	case string:
		b = append(b, v...)
	case []byte:
		b = append(b, v...)
	case []string:
		for _, s := range v {
			b = append(binary.BigEndian.AppendUint32(b, uint32(len(s))), s...)
		}
	default:
		return nil, fmt.Errorf("archive: unexpected value %T", v)
	}
	return b, nil
}

func (c *content) sum() [32]byte { return [32]byte(c.h.Sum(nil)) }

// Limits of a file.
const (
	maxGroup  = 64 << 20 // bytes of a row group before compression
	maxFile   = 1 << 30
	groupRows = 1 << 20
	// A page ends after pageSize, so only one row can make it larger.
	pageSize      = 256 << 10
	maxPage       = calldetail.MaxDecoded + 1<<20
	maxPageValues = 4 << 20
	maxHeader     = 16 << 10
	maxFooter     = 16 << 20
)

// leaf is a column of a file: Parquet orders them by name.
type leaf struct {
	storage.Column
	row int // index in a row
}

func leaves(t *storage.DayTable) []leaf {
	out := make([]leaf, len(t.Columns))
	for i, c := range t.Columns {
		out[i] = leaf{c, i}
	}
	slices.SortFunc(out, func(a, b leaf) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

func schemaOf(t *storage.DayTable) *parquet.Schema {
	g := parquet.Group{}
	for _, c := range t.Columns {
		var n parquet.Node
		switch c.Kind {
		case storage.ColUUID:
			n = parquet.Encoded(parquet.UUID(), &parquet.Plain)
		case storage.ColTime:
			n = parquet.Encoded(parquet.Timestamp(parquet.Microsecond), &parquet.Plain)
		case storage.ColInt:
			n = parquet.Encoded(parquet.Leaf(parquet.Int64Type), &parquet.Plain)
		case storage.ColBool:
			n = parquet.Encoded(parquet.Leaf(parquet.BooleanType), &parquet.Plain)
		case storage.ColList:
			n = parquet.List(parquet.Encoded(parquet.String(), &parquet.RLEDictionary))
		case storage.ColJSON:
			n = parquet.Encoded(parquet.JSON(), &parquet.Plain)
		case storage.ColBlock:
			n = parquet.Encoded(parquet.Leaf(parquet.ByteArrayType), &parquet.Plain)
		default:
			n = parquet.Encoded(parquet.String(), &parquet.RLEDictionary)
		}
		if c.Nullable {
			n = parquet.Optional(n)
		}
		g[c.Name] = n
	}
	return parquet.NewSchema(t.Name, g)
}

// codec bounds what a page decompresses to: the files come from outside.
type codec struct{ d *kzstd.Decoder }

func (codec) String() string                            { return "ZSTD" }
func (codec) CompressionCodec() format.CompressionCodec { return format.Zstd }
func (codec) Encode([]byte, []byte) ([]byte, error)     { return nil, errors.ErrUnsupported }
func (c codec) Decode(dst, src []byte) ([]byte, error)  { return c.d.DecodeAll(src, dst[:0]) }

// writer writes one file.
type writer struct {
	w     *parquet.GenericWriter[any]
	to    *counter
	t     *storage.DayTable
	cols  []leaf
	rows  int64
	group struct{ bytes, rows int }
	max   int // bytes of a row group
	row   parquet.Row
}

type counter struct {
	io.Writer
	n int64
}

func (c *counter) Write(b []byte) (int, error) {
	n, err := c.Writer.Write(b)
	c.n += int64(n)
	return n, err
}

func newWriter(to io.Writer, t *storage.DayTable, compression string, group int) *writer {
	var c compress.Codec = &parquet.Zstd
	if compression == "none" {
		c = &parquet.Uncompressed
	}
	w := &writer{to: &counter{Writer: to}, t: t, cols: leaves(t), max: group}
	options := []parquet.WriterOption{
		schemaOf(t), parquet.Compression(c), parquet.PageBufferSize(pageSize),
		parquet.DataPageVersion(1), parquet.MaxRowsPerRowGroup(groupRows), parquet.CreatedBy("aztarn", storage.BinaryVersion(), ""),
	}
	// The smallest and largest text of a page would be written again in its
	// header, twice and in full: for the messages of calls that doubles the
	// file, and the header becomes larger than readFile accepts.
	options = append(options, parquet.DataPageStatistics(false))
	for _, x := range w.cols {
		switch x.Kind {
		case storage.ColText, storage.ColJSON, storage.ColBlock:
			options = append(options, parquet.SkipPageBounds(x.Name))
		case storage.ColList:
			options = append(options, parquet.SkipPageBounds(x.Name, "list", "element"))
		}
	}
	w.w = parquet.NewGenericWriter[any](w.to, options...)
	return w
}

// sizeOf is the size of a value before compression, roughly.
func sizeOf(v any) int {
	switch v := v.(type) {
	case string:
		return len(v) + 4
	case []byte:
		return len(v) + 4
	case []string:
		n := 1
		for _, s := range v {
			n += len(s) + 4
		}
		return n
	case [16]byte:
		return 16
	case nil, bool:
		return 1
	}
	return 8
}

// write adds a row. The writer keeps nothing of it.
func (w *writer) write(row []any) error {
	size := 0
	for _, v := range row {
		size += sizeOf(v)
	}
	if w.group.rows > 0 && (w.group.bytes+size > w.max || w.group.rows == groupRows) {
		if err := w.w.Flush(); err != nil {
			return err
		}
		w.group.bytes, w.group.rows = 0, 0
	}
	w.row = w.row[:0]
	for i, c := range w.cols {
		def := 0
		if c.Nullable {
			def = 1
		}
		add := func(v parquet.Value, rep, def int) { w.row = append(w.row, v.Level(rep, def, i)) }
		switch v := row[c.row].(type) {
		case nil:
			if !c.Nullable {
				return fmt.Errorf("%s.%s: a value is missing", w.t.Name, c.Name)
			}
			add(parquet.NullValue(), 0, 0)
		case [16]byte:
			add(parquet.FixedLenByteArrayValue(slices.Clone(v[:])), 0, def)
		case int64:
			add(parquet.Int64Value(v), 0, def)
		case bool:
			add(parquet.BooleanValue(v), 0, def)
		case string:
			add(parquet.ByteArrayValue([]byte(v)), 0, def)
		case []byte:
			add(parquet.ByteArrayValue(v), 0, def)
		case []string:
			if len(v) == 0 {
				add(parquet.NullValue(), 0, def)
			}
			for j, s := range v {
				add(parquet.ByteArrayValue([]byte(s)), min(j, 1), def+1)
			}
		default:
			return fmt.Errorf("%s.%s: unexpected value %T", w.t.Name, c.Name, v)
		}
	}
	if _, err := w.w.WriteRows([]parquet.Row{w.row}); err != nil {
		return err
	}
	w.rows++
	w.group.rows++
	w.group.bytes += size
	return nil
}

// room tells whether the file stays under limit with one more row group.
func (w *writer) room(limit int64) bool {
	return w.to.n+int64(w.group.bytes)+int64(w.max)+1<<20 <= limit
}

func (w *writer) close() error { return w.w.Close() }

// readFile calls fn for every row of a file. The file comes from outside:
// what it claims is checked before memory is taken for it, and only the
// columns and encodings of this format are accepted. fn may keep a row until
// the next one.
func readFile(r io.ReaderAt, size int64, t *storage.DayTable, fn func(row []any) error) error {
	next, done, err := openRows(r, size, t)
	if err != nil {
		return err
	}
	defer done()
	for {
		row, err := next()
		if err != nil || row == nil {
			return err
		}
		if err := fn(row); err != nil {
			return err
		}
	}
}

// guard turns a panic of the library over a damaged file into an error.
func guard(err *error) {
	if p := recover(); p != nil {
		*err = fmt.Errorf("damaged Parquet file: %v", p)
	}
}

// openRows returns a function that returns the rows of a file, and nil after
// the last one.
func openRows(r io.ReaderAt, size int64, t *storage.DayTable) (next func() ([]any, error), done func(), err error) {
	defer guard(&err)
	var tail [8]byte
	if size < 12 {
		return nil, nil, errors.New("not a Parquet file")
	}
	if _, err := r.ReadAt(tail[:], size-8); err != nil {
		return nil, nil, err
	}
	if n := binary.LittleEndian.Uint32(tail[:]); n > maxFooter {
		return nil, nil, fmt.Errorf("a footer of %d bytes", n)
	}
	d, err := kzstd.NewReader(nil, kzstd.WithDecoderConcurrency(1), kzstd.WithDecoderMaxMemory(maxPage))
	if err != nil {
		return nil, nil, err
	}
	fail := func(err error) (func() ([]any, error), func(), error) {
		d.Close()
		return nil, nil, err
	}
	f, err := parquet.OpenFile(r, size, parquet.SkipPageIndex(true), parquet.SkipBloomFilters(true), parquet.FileCompressionCodecs(codec{d}))
	if err != nil {
		return fail(err)
	}
	cols := leaves(t)
	older := t.Older()
	if i := slices.IndexFunc(older, func(o *storage.DayTable) bool { return parquet.EqualNodes(f.Schema(), schemaOf(o)) }); i >= 0 {
		cols = leaves(older[i]) // the others are absent
	} else if !parquet.EqualNodes(f.Schema(), schemaOf(t)) {
		return fail(fmt.Errorf("the columns are not those of %s", t.Name))
	}
	if err := checkPages(r, size, f.Metadata()); err != nil {
		return fail(err)
	}
	groups := f.RowGroups()
	var rows parquet.Rows
	batch := make([]parquet.Row, 16)
	var have, at int
	row := make([]any, len(t.Columns))
	next = func() (_ []any, err error) {
		defer guard(&err)
		for at == have {
			if rows == nil {
				if len(groups) == 0 {
					return nil, nil
				}
				rows, groups = groups[0].Rows(), groups[1:]
			}
			n, err := rows.ReadRows(batch)
			if err != nil && !errors.Is(err, io.EOF) {
				return nil, err
			}
			have, at = n, 0
			if n == 0 {
				if err == nil {
					return nil, io.ErrNoProgress
				}
				if err := rows.Close(); err != nil {
					return nil, err
				}
				rows = nil
			}
		}
		at++
		return row, fromParquet(row, batch[at-1], cols)
	}
	return next, func() {
		if rows != nil {
			_ = rows.Close()
		}
		d.Close()
	}, nil
}

func fromParquet(row []any, values parquet.Row, cols []leaf) error {
	n := 0
	for i, c := range cols {
		def := 0
		if c.Nullable {
			def = 1
		}
		var out any
		first := n
		for ; n < len(values) && values[n].Column() == i; n++ {
			v := values[n]
			if n > first && c.Kind != storage.ColList {
				return fmt.Errorf("%s: several values", c.Name)
			}
			if v.DefinitionLevel() < def {
				continue
			}
			switch c.Kind {
			case storage.ColUUID:
				b := v.ByteArray()
				if len(b) != 16 {
					return fmt.Errorf("%s: a UUID of %d bytes", c.Name, len(b))
				}
				out = [16]byte(b)
			case storage.ColInt, storage.ColTime:
				out = v.Int64()
			case storage.ColBool:
				out = v.Boolean()
			case storage.ColList:
				l, _ := out.([]string)
				if l == nil {
					l = []string{}
				}
				if v.DefinitionLevel() > def {
					l = append(l, string(v.ByteArray()))
				}
				out = l
			case storage.ColBlock:
				b := v.ByteArray()
				if len(b) > calldetail.MaxDecoded {
					return fmt.Errorf("%s: %d bytes", c.Name, len(b))
				}
				out = append([]byte{}, b...)
			default:
				out = string(v.ByteArray())
			}
		}
		if n == first || out == nil && !c.Nullable {
			return fmt.Errorf("%s: a value is missing", c.Name)
		}
		row[c.row] = out
	}
	return nil
}

// checkPages reads the header of every page. The library takes the memory
// that a header claims before it reads the page.
func checkPages(r io.ReaderAt, size int64, m *format.FileMetaData) error {
	buf := make([]byte, maxHeader)
	for i := range m.RowGroups {
		g := &m.RowGroups[i]
		if g.NumRows < 0 || g.NumRows > groupRows {
			return fmt.Errorf("a row group of %d rows", g.NumRows)
		}
		for j := range g.Columns {
			c := &g.Columns[j].MetaData
			at := c.DataPageOffset
			if o := c.DictionaryPageOffset; o > 0 && o < at {
				at = o
			}
			end := at + c.TotalCompressedSize
			if c.Codec != format.Zstd && c.Codec != format.Uncompressed || at < 4 || c.TotalCompressedSize < 0 || end > size || end < at {
				return errors.New("a column that this version does not write")
			}
			for at < end {
				n, err := r.ReadAt(buf[:min(int64(len(buf)), end-at)], at)
				if n == 0 {
					return err
				}
				var h format.PageHeader
				pr := new(thrift.CompactProtocol).NewReaderFromBytes(buf[:n])
				if err := thrift.NewDecoder(pr).Decode(&h); err != nil {
					return fmt.Errorf("page header: %w", err)
				}
				if err := checkPage(&h); err != nil {
					return err
				}
				at += int64(pr.BytesRead()) + int64(h.CompressedPageSize)
			}
			if at != end {
				return errors.New("a page beyond its column")
			}
		}
	}
	return nil
}

func checkPage(h *format.PageHeader) error {
	if h.UncompressedPageSize < 0 || h.UncompressedPageSize > maxPage || h.CompressedPageSize < 0 || h.CompressedPageSize > maxPage {
		return fmt.Errorf("a page of %d bytes", max(h.UncompressedPageSize, h.CompressedPageSize))
	}
	var values int32
	var enc format.Encoding
	switch {
	case h.Type == format.DataPage && h.DataPageHeader.Valid:
		values, enc = h.DataPageHeader.V.NumValues, h.DataPageHeader.V.Encoding
	case h.Type == format.DictionaryPage && h.DictionaryPageHeader.Valid:
		values, enc = h.DictionaryPageHeader.V.NumValues, h.DictionaryPageHeader.V.Encoding
	default:
		return errors.New("a page that this version does not write")
	}
	if values < 0 || values > maxPageValues || enc != format.Plain && enc != format.RLEDictionary {
		return fmt.Errorf("a page of %d values, encoding %v", values, enc)
	}
	return nil
}
