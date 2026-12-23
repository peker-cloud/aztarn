// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Command dicttrain builds a zstd dictionary for call detail blocks
// (spec 003 R-11). It uses only the synthetic traffic of internal/synth
// with a fixed seed: no captured and no golden traffic.
//
//	go run ./tools/dicttrain -number 2 -out internal/calldetail/dict/0002.zdict
//	go run ./tools/dicttrain -measure
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/klauspost/compress/dict"
	"github.com/klauspost/compress/zstd"
	"google.golang.org/protobuf/proto"

	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/collector/assembly/goldenstage"
	"github.com/peker-cloud/aztarn/internal/collector/closer"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/golden"
	"github.com/peker-cloud/aztarn/internal/pcapio"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/synth"
)

const (
	trainSeed   = 1
	measureSeed = 2 // other calls than the ones trained on
	trainCalls  = 600
	maxSize     = 64 << 10
)

func main() {
	profile := flag.String("profile", "testdata/synth/profiles/typical.yaml", "synthetic traffic profile")
	number := flag.Uint("number", 1, "dictionary number")
	out := flag.String("out", "", "file to write")
	measure := flag.Bool("measure", false, "print block sizes with and without the current dictionary")
	flag.Parse()
	var err error
	switch {
	case *measure:
		err = runMeasure(*profile)
	case *out != "":
		err = train(*profile, uint32(*number), *out)
	default:
		flag.Usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "dicttrain:", err)
		os.Exit(1)
	}
}

func train(profile string, number uint32, out string) error {
	if _, err := os.Stat(out); err == nil {
		return fmt.Errorf("%s exists; a dictionary is never replaced", out)
	}
	details, err := details(profile, trainSeed, trainCalls)
	if err != nil {
		return err
	}
	samples := make([][]byte, len(details))
	for i, d := range details {
		if samples[i], err = (proto.MarshalOptions{Deterministic: true}).Marshal(d); err != nil {
			return err
		}
	}
	b, err := dict.BuildZstdDict(samples, dict.Options{
		MaxDictSize: maxSize - 1<<10, // the entropy tables come on top
		HashBytes:   6, ZstdDictID: calldetail.ZstdID(number), ZstdDictCompat: true, ZstdLevel: zstd.SpeedDefault,
	})
	if err != nil {
		return err
	}
	if err := unlinkAddresses(b); err != nil {
		return err
	}
	if len(b) > maxSize {
		return fmt.Errorf("dictionary has %d bytes, more than %d", len(b), maxSize)
	}
	sum := sha256.Sum256(b)
	fmt.Printf("%s: %d bytes from %d calls, sha256 %s\n", out, len(b), len(samples), hex.EncodeToString(sum[:]))
	return os.WriteFile(out, b, 0o644)
}

// address is the pattern of the repository check (tools/check emails), and
// example the part of its allowlist that synthetic traffic uses.
var (
	address = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	example = regexp.MustCompile(`@([A-Za-z0-9-]+\.)*example\.(com|org|net)\b`)
)

// unlinkAddresses replaces the @ of every string that looks like an address
// outside the example domains. The trainer joins pieces of its samples, and
// a join can look like an address that no sample has. Only the content is
// changed: any bytes are valid there.
func unlinkAddresses(b []byte) error {
	d, err := zstd.InspectDictionary(b)
	if err != nil {
		return err
	}
	content := b[len(b)-len(d.Content()):]
	for _, m := range address.FindAllIndex(content, -1) {
		if s := content[m[0]:m[1]]; !example.Match(s) {
			s[bytes.IndexByte(s, '@')] = ' '
		}
	}
	return nil
}

func runMeasure(profile string) error {
	details, err := details(profile, measureSeed, 300)
	if err != nil {
		return err
	}
	with, err := calldetail.NewEncoder()
	if err != nil {
		return err
	}
	without, err := calldetail.NewEncoderDict(0)
	if err != nil {
		return err
	}
	var raw, a, b []int
	for _, d := range details {
		x, err := without.Detail(d)
		if err != nil {
			return err
		}
		y, err := with.Detail(d)
		if err != nil {
			return err
		}
		raw, a, b = append(raw, proto.Size(d)), append(a, len(x.Data)), append(b, len(y.Data))
	}
	fmt.Printf("%d calls            median  average  largest (bytes)\n", len(details))
	for _, r := range []struct {
		name string
		v    []int
	}{{"not compressed", raw}, {"without a dictionary", a}, {"with the dictionary", b}} {
		slices.Sort(r.v)
		sum := 0
		for _, n := range r.v {
			sum += n
		}
		fmt.Printf("%-20s %7d  %7d  %7d\n", r.name, r.v[len(r.v)/2], sum/len(r.v), r.v[len(r.v)-1])
	}
	return nil
}

// details runs synthetic calls through the capture agent and one collector
// shard, and returns their detail messages.
func details(profile string, seed uint64, calls int) ([]*callv1.CallDetail, error) {
	p, err := synth.LoadProfile(profile)
	if err != nil {
		return nil, err
	}
	p.Seed = seed
	p.Duration.CapS = 20 // the detail of a flow does not grow with its length
	frames, _ := synth.Generate(p, synth.Options{Calls: calls, CPS: 20})

	dir, err := os.MkdirTemp("", "aztarn-dicttrain")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	c := &golden.Case{Dir: dir}
	if err := writeCapture(filepath.Join(dir, "capture.pcapng"), frames); err != nil {
		return nil, err
	}
	r, err := goldenstage.Load(c)
	if err != nil {
		return nil, err
	}
	closed, _ := goldenstage.Assemble(r)
	cl, err := closer.New(func(writeq.Record) {}, nil, metrics.New())
	if err != nil {
		return nil, err
	}
	out := make([]*callv1.CallDetail, 0, len(closed))
	for i, call := range closed {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(i))
		sum := sha256.Sum256(n[:]) // the same UUIDs on every run
		copy(call.UUID[:], sum[:])
		rec := cl.Record(call)
		d, err := calldetail.DecodeDetail(calldetail.Block{DictID: rec.DetailDictID, Data: rec.Detail})
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}

func writeCapture(path string, frames []synth.Frame) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w, err := pcapio.NewWriter(f, pcapio.WriterOptions{})
	if err != nil {
		return err
	}
	if _, err := w.AddInterface(pcapio.Interface{Name: "node-a", LinkType: 1}); err != nil {
		return err
	}
	for _, fr := range frames {
		if err := w.WritePacket(&pcapio.Packet{Time: fr.Time, Data: fr.Data, OrigLen: len(fr.Data)}); err != nil {
			return err
		}
	}
	return w.Flush()
}
