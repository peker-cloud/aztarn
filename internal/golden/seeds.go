// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package golden

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"github.com/peker-cloud/aztarn/internal/hep"
	"github.com/peker-cloud/aztarn/internal/netpkt"
	"github.com/peker-cloud/aztarn/internal/pcapio"
)

// Seed kinds extracted from golden captures for fuzz corpora
// (data-model.md Fuzz target.seed_source = golden-extract).
const (
	SeedSIP  = "sip"
	SeedSDP  = "sdp"
	SeedRTCP = "rtcp"
	SeedHEP  = "hep"
)

var sipMethods = [][]byte{
	[]byte("SIP/2.0 "), []byte("INVITE "), []byte("ACK "), []byte("BYE "), []byte("CANCEL "),
	[]byte("REGISTER "), []byte("OPTIONS "), []byte("PRACK "), []byte("SUBSCRIBE "), []byte("NOTIFY "),
	[]byte("PUBLISH "), []byte("INFO "), []byte("REFER "), []byte("MESSAGE "), []byte("UPDATE "),
}

// ClassifyPayload returns the seed kinds found in one transport payload:
// a SIP message (and its SDP body), an RTCP compound packet, or a HEP
// packet.
func ClassifyPayload(p []byte) map[string][]byte {
	out := map[string][]byte{}
	switch {
	case bytes.HasPrefix(p, []byte("HEP3")) || len(p) > 2 && p[0] == 2 && p[1] >= 16:
		if _, err := hep.Decode(p); err == nil {
			out[SeedHEP] = p
		}
	case isSIP(p):
		out[SeedSIP] = p
		if i := bytes.Index(p, []byte("\r\n\r\n")); i >= 0 && len(p) > i+4 &&
			bytes.Contains(bytes.ToLower(p[:i]), []byte("application/sdp")) {
			out[SeedSDP] = p[i+4:]
		}
	case len(p) >= 8 && p[0]>>6 == 2 && p[1] >= 200 && p[1] <= 207:
		out[SeedRTCP] = p
	}
	return out
}

func isSIP(p []byte) bool {
	for _, m := range sipMethods {
		if bytes.HasPrefix(p, m) {
			return true
		}
	}
	return false
}

// ExtractSeeds reads a capture and returns its distinct payloads by kind,
// in capture order.
func ExtractSeeds(path string) (map[string][][]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r, err := pcapio.NewReader(f)
	if err != nil {
		return nil, err
	}
	out := map[string][][]byte{}
	seen := map[[32]byte]bool{}
	for {
		p, err := r.Next()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		pkt, err := netpkt.Decode(r.Interfaces()[p.Interface].LinkType, p.Data)
		if err != nil || pkt.IP.Fragment || len(pkt.Payload) == 0 {
			continue
		}
		for kind, data := range ClassifyPayload(pkt.Payload) {
			h := sha256.Sum256(append([]byte(kind), data...))
			if !seen[h] {
				seen[h] = true
				out[kind] = append(out[kind], bytes.Clone(data))
			}
		}
	}
}

// WriteCorpusFile writes one []byte input in the Go fuzz corpus format into
// dir (for example internal/sip/testdata/fuzz/FuzzParse) under a name
// derived from its content, and returns the file path.
func WriteCorpusFile(dir string, data []byte) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	path := filepath.Join(dir, "golden-"+hex.EncodeToString(sum[:8]))
	body := fmt.Sprintf("go test fuzz v1\n[]byte(%s)\n", strconv.Quote(string(data)))
	return path, os.WriteFile(path, []byte(body), 0o644)
}
