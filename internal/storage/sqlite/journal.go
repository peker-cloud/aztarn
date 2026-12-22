// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sqlite

import (
	"encoding/binary"
	"errors"
	"fmt"
	"slices"

	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/rows"
)

// The batch journal keeps a batch as rows whose day is already decided, so
// that applying it again does the same. One journal row holds rows of one
// table, and a batch has as many as it needs: a blob has a size limit.
const (
	journalFormat = 1
	journalChunk  = 16 << 20 // a chunk ends once it has this size
)

// Kinds of values in the journal.
const (
	kindNull = iota
	kindInt
	kindText
	kindBlob
)

var errJournal = errors.New("the batch journal cannot be read")

func appendText(b []byte, s string) []byte {
	return append(binary.AppendUvarint(b, uint64(len(s))), s...)
}

// encodeTable calls put with each chunk of a table.
func encodeTable(t *rows.Table, put func([]byte) error) error {
	head := appendText(nil, string(t.Type))
	head = binary.AppendVarint(head, int64(t.Day))
	head = appendText(head, t.Name)
	head = binary.AppendUvarint(head, uint64(len(t.Columns)))
	for _, c := range t.Columns {
		head = appendText(head, c)
	}
	b := slices.Clone(head)
	for i, row := range t.Rows {
		for _, v := range row {
			switch v := v.(type) {
			case nil:
				b = append(b, kindNull)
			case int64:
				b = binary.AppendVarint(append(b, kindInt), v)
			case string:
				b = appendText(append(b, kindText), v)
			case []byte:
				b = appendText(append(b, kindBlob), string(v))
			default:
				return fmt.Errorf("journal: a value of type %T", v)
			}
		}
		if i == len(t.Rows)-1 || len(b) >= journalChunk {
			if err := put(b); err != nil {
				return err
			}
			b = append(b[:0], head...)
		}
	}
	return nil
}

// decodeTable reads one chunk.
func decodeTable(b []byte) (*rows.Table, error) {
	failed := false
	uvarint := func() uint64 {
		v, n := binary.Uvarint(b)
		if n <= 0 {
			failed, b = true, nil
			return 0
		}
		b = b[n:]
		return v
	}
	varint := func() int64 {
		v, n := binary.Varint(b)
		if n <= 0 {
			failed, b = true, nil
			return 0
		}
		b = b[n:]
		return v
	}
	bytes := func() []byte {
		n := uvarint()
		if n > uint64(len(b)) {
			failed, b = true, nil
			return nil
		}
		v := b[:n:n]
		b = b[n:]
		return v
	}
	t := &rows.Table{Type: storage.DayType(bytes()), Day: storage.Date(varint()), Name: string(bytes())}
	for n := uvarint(); n > 0 && !failed; n-- {
		t.Columns = append(t.Columns, string(bytes()))
	}
	for len(b) > 0 && len(t.Columns) > 0 {
		row := make([]any, len(t.Columns))
		for i := range row {
			if len(b) == 0 {
				return nil, errJournal
			}
			kind := b[0]
			b = b[1:]
			switch kind {
			case kindNull:
			case kindInt:
				row[i] = varint()
			case kindText:
				row[i] = string(bytes())
			case kindBlob:
				row[i] = bytes()
			default:
				return nil, errJournal
			}
		}
		t.Rows = append(t.Rows, row)
	}
	if _, known := families[t.Type]; failed || !known || len(t.Rows) == 0 {
		return nil, errJournal
	}
	return t, nil
}
