// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package pcapio

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"slices"
	"testing"
	"time"
)

// bo is a byte order that can also append.
type bo interface {
	binary.ByteOrder
	binary.AppendByteOrder
}

var t0 = time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

func pcapFile(order bo, nano bool, linkType uint32, pkts ...[]byte) []byte {
	var b bytes.Buffer
	magic := uint32(0xa1b2c3d4)
	if nano {
		magic = 0xa1b23c4d
	}
	h := make([]byte, 24)
	order.PutUint32(h[0:], magic)
	order.PutUint16(h[4:], 2)
	order.PutUint16(h[6:], 4)
	order.PutUint32(h[16:], 65535)
	order.PutUint32(h[20:], linkType)
	b.Write(h)
	for i, p := range pkts {
		ts := t0.Add(time.Duration(i)*time.Second + 1234567*time.Nanosecond)
		r := make([]byte, 16)
		order.PutUint32(r[0:], uint32(ts.Unix()))
		frac := uint32(ts.Nanosecond() / 1000)
		if nano {
			frac = uint32(ts.Nanosecond())
		}
		order.PutUint32(r[4:], frac)
		order.PutUint32(r[8:], uint32(len(p)))
		order.PutUint32(r[12:], uint32(len(p)+4)) // original was longer
		b.Write(r)
		b.Write(p)
	}
	return b.Bytes()
}

func readAll(t *testing.T, data []byte) (*Reader, []Packet) {
	t.Helper()
	r, err := NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	var out []Packet
	for {
		p, err := r.Next()
		if errors.Is(err, io.EOF) {
			return r, out
		}
		if err != nil {
			t.Fatal(err)
		}
		c := *p
		c.Data = slices.Clone(p.Data)
		out = append(out, c)
	}
}

// Requirements: 012/FR-002, 012/FR-003
func TestReadPcapMicroAndNanoBothByteOrders(t *testing.T) {
	for _, order := range []bo{binary.LittleEndian, binary.BigEndian} {
		for _, nano := range []bool{false, true} {
			r, pkts := readAll(t, pcapFile(order, nano, 1, []byte{1, 2, 3}, []byte{4}))
			if r.Format() != FormatPcap || len(pkts) != 2 {
				t.Fatalf("format %v, %d packets", r.Format(), len(pkts))
			}
			if lt := r.Interfaces()[0].LinkType; lt != 1 {
				t.Errorf("link type %d", lt)
			}
			want := t0.Add(1234567 * time.Nanosecond)
			if !nano {
				want = t0.Add(1234 * time.Microsecond)
			}
			if !pkts[0].Time.Equal(want) {
				t.Errorf("order %v nano %v: time %v, want %v", order, nano, pkts[0].Time, want)
			}
			if !bytes.Equal(pkts[0].Data, []byte{1, 2, 3}) || pkts[0].OrigLen != 7 {
				t.Errorf("packet %+v", pkts[0])
			}
		}
	}
}

// ngBlock builds one pcapng block.
func ngBlock(order bo, typ uint32, body []byte) []byte {
	for len(body)%4 != 0 {
		body = append(body, 0)
	}
	n := uint32(12 + len(body))
	b := make([]byte, 0, n)
	b = order.AppendUint32(b, typ)
	b = order.AppendUint32(b, n)
	b = append(b, body...)
	return order.AppendUint32(b, n)
}

func ngOpt(order bo, code uint16, val []byte) []byte {
	b := order.AppendUint16(nil, code)
	b = order.AppendUint16(b, uint16(len(val)))
	b = append(b, val...)
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

func ngSHB(order bo, comment string) []byte {
	body := order.AppendUint32(nil, 0x1A2B3C4D)
	body = order.AppendUint16(body, 1)
	body = order.AppendUint16(body, 0)
	body = order.AppendUint64(body, ^uint64(0))
	if comment != "" {
		body = append(body, ngOpt(order, 1, []byte(comment))...)
		body = append(body, ngOpt(order, 0, nil)...)
	}
	return ngBlock(order, 0x0A0D0D0A, body)
}

func ngIDB(order bo, link uint16, tsresol byte, name string) []byte {
	body := order.AppendUint16(nil, link)
	body = order.AppendUint16(body, 0)
	body = order.AppendUint32(body, 262144)
	body = append(body, ngOpt(order, 2, []byte(name))...)
	body = append(body, ngOpt(order, 9, []byte{tsresol})...)
	body = append(body, ngOpt(order, 0, nil)...)
	return ngBlock(order, 1, body)
}

func ngEPB(order bo, iface uint32, ts uint64, data []byte, comment string) []byte {
	body := order.AppendUint32(nil, iface)
	body = order.AppendUint32(body, uint32(ts>>32))
	body = order.AppendUint32(body, uint32(ts))
	body = order.AppendUint32(body, uint32(len(data)))
	body = order.AppendUint32(body, uint32(len(data)))
	body = append(body, data...)
	for len(body)%4 != 0 {
		body = append(body, 0)
	}
	if comment != "" {
		body = append(body, ngOpt(order, 1, []byte(comment))...)
		body = append(body, ngOpt(order, 0, nil)...)
	}
	return ngBlock(order, 6, body)
}

// Requirements: 012/FR-002, 012/FR-003
func TestReadPcapngInterfacesResolutionsAndComments(t *testing.T) {
	for _, order := range []bo{binary.LittleEndian, binary.BigEndian} {
		var f []byte
		f = append(f, ngSHB(order, "section note")...)
		f = append(f, ngIDB(order, 1, 6, "eth0")...)      // microseconds
		f = append(f, ngIDB(order, 113, 9, "any")...)     // nanoseconds, Linux SLL
		f = append(f, ngIDB(order, 276, 0x80|10, "x")...) // 2^-10 seconds
		us := uint64(t0.UnixMicro()) + 1
		f = append(f, ngEPB(order, 0, us, []byte{0xaa, 0xbb, 0xcc}, "first")...)
		f = append(f, ngEPB(order, 1, uint64(t0.UnixNano())+7, []byte{0x01}, "")...)
		f = append(f, ngEPB(order, 2, uint64(t0.Unix())<<10|512, []byte{0x02}, "")...)
		f = append(f, ngBlock(order, 0x40000BAD, []byte{1, 2, 3, 4})...) // unknown block: skipped
		spb := order.AppendUint32(nil, 2)
		spb = append(spb, 0x10, 0x20)
		f = append(f, ngBlock(order, 3, spb)...)

		r, pkts := readAll(t, f)
		if r.Format() != FormatPcapng {
			t.Fatalf("format %v", r.Format())
		}
		if got := r.SectionComments(); !slices.Equal(got, []string{"section note"}) {
			t.Errorf("section comments %q", got)
		}
		ifs := r.Interfaces()
		if len(ifs) != 3 || ifs[0].Name != "eth0" || ifs[1].LinkType != 113 || ifs[2].LinkType != 276 {
			t.Fatalf("interfaces %+v", ifs)
		}
		if len(pkts) != 4 {
			t.Fatalf("%d packets", len(pkts))
		}
		checks := []struct {
			iface int
			at    time.Time
			data  []byte
		}{
			{0, t0.Add(time.Microsecond), []byte{0xaa, 0xbb, 0xcc}},
			{1, t0.Add(7), []byte{0x01}},
			{2, t0.Add(500 * time.Millisecond), []byte{0x02}},
			{0, time.Time{}, []byte{0x10, 0x20}},
		}
		for i, c := range checks {
			p := pkts[i]
			if p.Interface != c.iface || !bytes.Equal(p.Data, c.data) {
				t.Errorf("packet %d: %+v", i, p)
			}
			if !c.at.IsZero() && !p.Time.Equal(c.at) {
				t.Errorf("packet %d: time %v, want %v", i, p.Time, c.at)
			}
		}
		if !slices.Equal(pkts[0].Comments, []string{"first"}) {
			t.Errorf("packet comments %q", pkts[0].Comments)
		}
	}
}

// Requirements: 012/FR-003
func TestWritePcapngRoundTripAndStreams(t *testing.T) {
	var out bytes.Buffer
	w, err := NewWriter(&out, WriterOptions{Comments: []string{"anonymized by aztarn test"}})
	if err != nil {
		t.Fatal(err)
	}
	a, _ := w.AddInterface(Interface{LinkType: 1, SnapLen: 65535, Name: "eth0"})
	b, _ := w.AddInterface(Interface{LinkType: 113})
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	before := out.Len()
	in := []Packet{
		{Interface: a, Time: t0.Add(123456789), Data: []byte{1, 2, 3, 4, 5}, OrigLen: 9, Comments: []string{"c1"}},
		{Interface: b, Time: t0.Add(time.Hour), Data: []byte{6}},
	}
	for i := range in {
		if err := w.WritePacket(&in[i]); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	if out.Len() <= before {
		t.Fatal("packets were not written through on Flush")
	}
	if err := w.WritePacket(&Packet{Interface: 5, Data: []byte{1}}); err == nil {
		t.Error("unknown interface accepted")
	}
	r, got := readAll(t, out.Bytes())
	if !slices.Equal(r.SectionComments(), []string{"anonymized by aztarn test"}) {
		t.Errorf("section comments %q", r.SectionComments())
	}
	if len(got) != 2 {
		t.Fatalf("%d packets", len(got))
	}
	for i := range in {
		g, w := got[i], in[i]
		wantOrig := w.OrigLen
		if wantOrig == 0 {
			wantOrig = len(w.Data)
		}
		if g.Interface != w.Interface || !g.Time.Equal(w.Time) || !bytes.Equal(g.Data, w.Data) || g.OrigLen != wantOrig || !slices.Equal(g.Comments, w.Comments) {
			t.Errorf("packet %d: got %+v, want %+v", i, g, w)
		}
	}
	if r.Interfaces()[0].Name != "eth0" || r.Interfaces()[1].LinkType != 113 {
		t.Errorf("interfaces %+v", r.Interfaces())
	}
}

func TestRejectsMalformedInput(t *testing.T) {
	good := pcapFile(binary.LittleEndian, false, 1, []byte{1, 2, 3})
	cases := map[string][]byte{
		"empty":            {},
		"unknown magic":    {1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24},
		"truncated record": good[:len(good)-1],
		"bad block length": append(ngSHB(binary.LittleEndian, ""), ngBlock(binary.LittleEndian, 6, make([]byte, 4))[:8]...),
		"epb before idb":   append(ngSHB(binary.LittleEndian, ""), ngEPB(binary.LittleEndian, 0, 0, []byte{1}, "")...),
	}
	for name, data := range cases {
		r, err := NewReader(bytes.NewReader(data))
		if err == nil {
			for {
				_, err = r.Next()
				if err != nil {
					break
				}
			}
			if errors.Is(err, io.EOF) {
				err = nil
			}
		}
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	huge := ngSHB(binary.LittleEndian, "")
	huge = binary.LittleEndian.AppendUint32(huge, 6)
	huge = binary.LittleEndian.AppendUint32(huge, MaxBlockSize+4)
	r, err := NewReader(bytes.NewReader(huge))
	if err == nil {
		_, err = r.Next()
	}
	if err == nil || errors.Is(err, io.EOF) {
		t.Errorf("oversized block: %v", err)
	}
}
