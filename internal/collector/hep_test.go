// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/hepsrv"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/hep"
)

func hepSIP(t *testing.T, key string, at time.Time, msg string) []byte {
	t.Helper()
	b, err := hep.Encode(&hep.Packet{
		Version: 3, Proto: 17, Src: netip.MustParseAddr("192.0.2.10"), Dst: netip.MustParseAddr("198.51.100.20"),
		SrcPort: 5060, DstPort: 5060, Time: at, Type: hep.TypeSIP, NodeID: 2001, AuthKey: key, Payload: []byte(msg),
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// HEP SIP over UDP and TCP and an RTCP JSON report join one call through
// the shards, with the node identity `<source>/<capture id>`.
//
// Requirements: 002/FR-002, 002/FR-003, 002/FR-027
func TestHEPJoinsCalls(t *testing.T) {
	t.Setenv("AZTARN_TEST_HEP_KEY", "s3cret-hep-key")
	cfg, path := testConfig(t, `hep:
  listen: {udp: "127.0.0.1:19064", tcp: "127.0.0.1:19064"}
  sources:
    - {name: edge-proxy, addresses: [127.0.0.1/32], node_ids: [2001], key_env: AZTARN_TEST_HEP_KEY}
`)
	cfg.HEP.Listen.UDP, cfg.HEP.Listen.TCP = "127.0.0.1:0", "127.0.0.1:0"
	var logs syncBuf
	rt, err := New(cfg, path, &logs, clock.Real())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- rt.Serve(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
		if _, tcp, _ := rt.HEP.Addrs(); tcp != nil {
			if c, err := net.Dial("tcp", tcp.String()); err == nil {
				c.Close()
				t.Error("HEP listener open after stop")
			}
		}
	}()
	<-rt.StartedC()
	udp, tcp, tlsAddr := rt.HEP.Addrs()
	if udp == nil || tcp == nil || tlsAddr != nil {
		t.Fatalf("listeners %v %v %v", udp, tcp, tlsAddr)
	}

	body := "v=0\r\no=- 1 1 IN IP4 192.0.2.10\r\ns=-\r\nc=IN IP4 192.0.2.10\r\nt=0 0\r\nm=audio 40000 RTP/AVP 0\r\n"
	head := "Via: SIP/2.0/UDP 192.0.2.10:5060;branch=z9hG4bK-7\r\nFrom: <sip:+15550101@example.com>;tag=a1\r\n" +
		"Call-ID: hep-join@example.com\r\nCSeq: 1 INVITE\r\n"
	invite := "INVITE sip:+15550100@example.com SIP/2.0\r\n" + head + "To: <sip:+15550100@example.com>\r\n" +
		"Content-Type: application/sdp\r\nContent-Length: " + strconv.Itoa(len(body)) + "\r\n\r\n" + body
	ok := "SIP/2.0 200 OK\r\n" + head + "To: <sip:+15550100@example.com>;tag=b1\r\nContent-Length: 0\r\n\r\n"
	now := time.Now()

	u, err := net.Dial("udp", udp.String())
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	u.Write(hepSIP(t, "s3cret-hep-key", now, invite))
	c, err := net.Dial("tcp", tcp.String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.Write(hepSIP(t, "s3cret-hep-key", now.Add(20*time.Millisecond), ok))
	c.Write(hepSIP(t, "wrong", now.Add(30*time.Millisecond), ok))
	rtcp, _ := hep.Encode(&hep.Packet{
		Version: 3, Proto: 17, Src: netip.MustParseAddr("192.0.2.10"), Dst: netip.MustParseAddr("198.51.100.20"),
		SrcPort: 40001, DstPort: 50001, Time: now.Add(time.Second), Type: hep.TypeRTCP, NodeID: 2001, AuthKey: "s3cret-hep-key",
		Payload: []byte(`{"type":201,"ssrc":1,"report_blocks":[{"source_ssrc":2,"fraction_lost":3}]}`),
	})
	// The report has no Call-ID: it finds its call once the INVITE has
	// announced the media.
	waitUntil(t, func() bool { return rt.Router.Flows().Len() > 0 })
	u.Write(rtcp)

	items := func(kind string) uint64 {
		return rt.Metrics.Counter("collector_ingest_items_total", kind, "hep").Value()
	}
	waitUntil(t, func() bool { return items("sip") == 2 && items("rtcp") == 1 })
	waitUntil(t, func() bool {
		return rt.Metrics.Counter("collector_hep_refused_total", hepsrv.ReasonWrongKey).Value() == 1
	})
	if n := rt.Metrics.Counter("collector_drops_total", "unmatched_flow").Value(); n != 0 {
		t.Errorf("RTCP not matched: %d", n)
	}
	var rows []*live.IndexRow
	waitUntil(t, func() bool {
		rows, _ = rt.Hub.Query(nil, access.Everything(), 10)
		return len(rows) == 1 && rows[0].Hops == 2
	})
	if !slices.Contains(rows[0].NodeIDs, "edge-proxy/2001") {
		t.Errorf("node IDs %v", rows[0].NodeIDs)
	}
	st := rt.StatusView()
	if len(st.HEP) != 1 || st.HEP[0].Name != "edge-proxy/2001" || st.HEP[0].Auth != nodes.AuthHEPKey || st.HEP[0].State != nodes.Receiving {
		t.Errorf("status HEP sources %+v", st.HEP)
	}
}

// waitUntil polls cond on a ticker for up to 5 s.
func waitUntil(t *testing.T, cond func() bool) {
	t.Helper()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(5 * time.Second)
	for !cond() {
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatal("condition not met in 5 s")
		}
	}
}
