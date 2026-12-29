// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package synth generates synthetic SIP and RTP traffic from a profile
// (spec 012 FR-008, R-18): calls with a configurable answer ratio and final
// responses, lognormal durations, codecs, media quality issues, B2BUA legs,
// forking, clock skew between nodes, and non-INVITE noise. The output is
// deterministic for a given seed. Output modes here are pcapng frames and
// HEP packets; the agent and storage-row modes are added by features 001
// and by the search data set task.
package synth

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net/netip"
	"os"
	"sort"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/peker-cloud/aztarn/internal/hep"
	"github.com/peker-cloud/aztarn/internal/netpkt"
	"github.com/peker-cloud/aztarn/internal/pcapio"
)

// Profile is a synthetic traffic profile (data-model.md Synthetic traffic
// profile).
type Profile struct {
	Seed     uint64   `yaml:"seed"`
	CallMix  CallMix  `yaml:"call_mix"`
	Duration Duration `yaml:"duration"`
	Codecs   []Codec  `yaml:"codecs"`
	Quality  Quality  `yaml:"quality"`
	Topology Topology `yaml:"topology"`
	Noise    Noise    `yaml:"noise"`
}

// CallMix sets how calls end.
type CallMix struct {
	AnswerRatio    float64         `yaml:"answer_ratio"`
	FinalResponses map[int]float64 `yaml:"final_responses"` // weights of the final responses of calls not answered; 487 is a CANCEL
}

// Duration of answered calls: lognormal in seconds, capped.
type Duration struct {
	Mu    float64 `yaml:"mu"`
	Sigma float64 `yaml:"sigma"`
	CapS  float64 `yaml:"cap_s"`
}

// Codec is one audio codec and its weight.
type Codec struct {
	Name        string  `yaml:"name"`
	PayloadType uint8   `yaml:"pt"`
	Bytes       int     `yaml:"bytes"` // payload bytes per 20 ms packet
	Weight      float64 `yaml:"weight"`
}

// Quality holds the fraction of answered calls that get each issue.
type Quality struct {
	Loss        float64 `yaml:"loss"`         // 5 % random packet loss
	Burst       float64 `yaml:"burst"`        // one burst of 20 lost packets
	Jitter      float64 `yaml:"jitter"`       // up to 30 ms of arrival jitter
	OneWay      float64 `yaml:"one_way"`      // media in one direction only
	NoMedia     float64 `yaml:"no_media"`     // no RTP at all
	MissingRTCP float64 `yaml:"missing_rtcp"` // no RTCP reports
}

// Topology describes the nodes calls cross.
type Topology struct {
	Nodes        int              `yaml:"nodes"`          // proxies or B2BUAs, from 203.0.113.10 on
	B2BUALegs    int              `yaml:"b2bua_legs"`     // 1: UA to UA; 2: UA to B2BUA to UA
	RelayMedia   bool             `yaml:"relay_media"`    // the B2BUA receives the audio of each leg and sends it on, equal
	Identifier   string           `yaml:"identifier"`     // a header that the B2BUA keeps, with one value for each call
	ForkingRatio float64          `yaml:"forking_ratio"`  // INVITEs forked to two contacts
	ClockSkewsUS map[string]int64 `yaml:"clock_skews_us"` // node name (node-a, node-b, …) → offset of its capture clock
}

// Noise is non-INVITE traffic.
type Noise struct {
	OptionsPerSecond    float64 `yaml:"options_per_second"`
	RegistersPerSecond  float64 `yaml:"registers_per_second"`
	RegisterChallenge   float64 `yaml:"register_challenge_ratio"` // share of REGISTERs answered with 401 first
	ScannerBursts       int     `yaml:"scanner_bursts"`
	ScannerBurstPackets int     `yaml:"scanner_burst_packets"`
}

// LoadProfile reads a profile file.
func LoadProfile(path string) (*Profile, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var p Profile
	dec := yaml.NewDecoder(strings.NewReader(string(b)))
	dec.KnownFields(true)
	if err := dec.Decode(&p); err != nil {
		return nil, fmt.Errorf("profile %s: %w", path, err)
	}
	return &p, p.Validate()
}

// Validate checks ranges.
func (p *Profile) Validate() error {
	r := func(name string, v float64) error {
		if v < 0 || v > 1 {
			return fmt.Errorf("profile: %s must be between 0 and 1", name)
		}
		return nil
	}
	for name, v := range map[string]float64{
		"call_mix.answer_ratio": p.CallMix.AnswerRatio, "quality.loss": p.Quality.Loss, "quality.burst": p.Quality.Burst,
		"quality.jitter": p.Quality.Jitter, "quality.one_way": p.Quality.OneWay, "quality.no_media": p.Quality.NoMedia,
		"quality.missing_rtcp": p.Quality.MissingRTCP, "topology.forking_ratio": p.Topology.ForkingRatio,
		"noise.register_challenge_ratio": p.Noise.RegisterChallenge,
	} {
		if err := r(name, v); err != nil {
			return err
		}
	}
	if len(p.Codecs) == 0 {
		return fmt.Errorf("profile: codecs is empty")
	}
	for code := range p.CallMix.FinalResponses {
		if code < 300 || code > 699 {
			return fmt.Errorf("profile: final response %d is not a failure code", code)
		}
	}
	if p.Topology.B2BUALegs < 0 || p.Topology.B2BUALegs > 2 {
		return fmt.Errorf("profile: b2bua_legs must be 1 or 2")
	}
	return nil
}

// Frame is one generated Ethernet frame.
type Frame struct {
	Time time.Time
	Data []byte
}

// Options set the size of a run.
type Options struct {
	Calls int
	First int     // number of the first call: calls of other numbers have other addresses and ports
	CPS   float64 // call attempts per second
	Start time.Time
}

// Summary counts what was generated, for tests and for --stats.
type Summary struct {
	Calls     int
	Answered  int
	Finals    map[int]int // final response of each call not answered
	Forked    int
	Issues    map[string]int
	Options   int
	Registers int
	Scanner   int
	Frames    int
}

// Epoch is the default start of generated traffic.
var Epoch = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

type gen struct {
	p      *Profile
	rng    *rand.Rand
	frames []Frame
	ipID   uint16
	sum    *Summary
	skew   map[netip.Addr]time.Duration
	nodes  []netip.Addr
	ssrc   uint32
}

// Generate produces the frames of a run in time order.
func Generate(p *Profile, o Options) ([]Frame, *Summary) {
	if o.Start.IsZero() {
		o.Start = Epoch
	}
	if o.CPS <= 0 {
		o.CPS = 1
	}
	g := &gen{
		p: p, rng: rand.New(rand.NewPCG(p.Seed, p.Seed^0x9e3779b97f4a7c15)),
		sum: &Summary{Finals: map[int]int{}, Issues: map[string]int{}}, skew: map[netip.Addr]time.Duration{},
	}
	nodes := max(p.Topology.Nodes, 1)
	for i := range nodes {
		a := netip.AddrFrom4([4]byte{203, 0, 113, byte(10 + 10*i)})
		g.nodes = append(g.nodes, a)
		if us, ok := p.Topology.ClockSkewsUS[nodeName(i)]; ok {
			g.skew[a] = time.Duration(us) * time.Microsecond
		}
	}
	t := o.Start
	for i := range o.Calls {
		g.call(o.First+i, t)
		t = t.Add(time.Duration(g.rng.ExpFloat64() / o.CPS * float64(time.Second)))
	}
	g.noise(o.Start, t)
	sort.SliceStable(g.frames, func(a, b int) bool { return g.frames[a].Time.Before(g.frames[b].Time) })
	g.sum.Calls = o.Calls
	g.sum.Frames = len(g.frames)
	return g.frames, g.sum
}

func nodeName(i int) string { return "node-" + string(rune('a'+i)) }

func (g *gen) chance(p float64) bool { return p > 0 && g.rng.Float64() < p }

func (g *gen) hex(n int) string {
	const digits = "0123456789abcdef"
	b := make([]byte, n)
	for i := range b {
		b[i] = digits[g.rng.IntN(16)]
	}
	return string(b)
}

// udp encodes one UDP datagram as an Ethernet frame. Frames sent by a node
// with a clock skew are stamped with that node's clock.
func (g *gen) udp(t time.Time, src, dst netip.AddrPort, payload []byte) {
	g.ipID++
	b, err := netpkt.Encode(&netpkt.Packet{
		LinkType: netpkt.LinkEthernet, Link: []byte{0x02, 0, 0, 0, 0, 2, 0x02, 0, 0, 0, 0, 1, 0x08, 0x00}, EtherType: netpkt.EtherIPv4,
		IP:      netpkt.IP{Version: 4, Src: src.Addr(), Dst: dst.Addr(), Proto: netpkt.ProtoUDP, TTL: 64, ID: g.ipID},
		UDP:     &netpkt.UDP{SrcPort: src.Port(), DstPort: dst.Port()},
		Payload: payload,
	})
	if err != nil {
		panic(err) // generated datagrams are always encodable
	}
	g.frames = append(g.frames, Frame{Time: t.Add(g.skew[src.Addr()]), Data: b})
}

// dialog holds the identifiers of one SIP dialog.
type dialog struct {
	callID, fromTag, toTag string
	from, to               string // user@host
	a, b                   netip.AddrPort
}

func (g *gen) msg(start string, d *dialog, method string, cseq int, toTag bool, extra []string, body string) []byte {
	var sb strings.Builder
	sb.WriteString(start)
	sb.WriteString("\r\nVia: SIP/2.0/UDP ")
	sb.WriteString(d.a.String())
	sb.WriteString(";branch=z9hG4bK")
	sb.WriteString(d.callID[:8])
	fmt.Fprintf(&sb, "%d\r\nFrom: <sip:%s>;tag=%s\r\nTo: <sip:%s>", cseq, d.from, d.fromTag, d.to)
	if toTag && d.toTag != "" {
		sb.WriteString(";tag=" + d.toTag)
	}
	fmt.Fprintf(&sb, "\r\nCall-ID: %s\r\nCSeq: %d %s\r\n", d.callID, cseq, method)
	for _, h := range extra {
		sb.WriteString(h + "\r\n")
	}
	if body != "" {
		sb.WriteString("Content-Type: application/sdp\r\n")
	}
	fmt.Fprintf(&sb, "Content-Length: %d\r\n\r\n%s", len(body), body)
	return []byte(sb.String())
}

func (g *gen) sdp(addr netip.Addr, port uint16, c Codec) string {
	return fmt.Sprintf("v=0\r\no=- %d 1 IN IP4 %s\r\ns=-\r\nc=IN IP4 %s\r\nt=0 0\r\nm=audio %d RTP/AVP %d\r\na=rtpmap:%d %s/8000\r\n",
		g.rng.Uint32(), addr, addr, port, c.PayloadType, c.PayloadType, c.Name)
}

func (g *gen) codec() Codec {
	total := 0.0
	for _, c := range g.p.Codecs {
		total += max(c.Weight, 0)
	}
	x := g.rng.Float64() * total
	for _, c := range g.p.Codecs {
		x -= max(c.Weight, 0)
		if x < 0 {
			return c
		}
	}
	return g.p.Codecs[0]
}

func (g *gen) finalCode() int {
	codes := make([]int, 0, len(g.p.CallMix.FinalResponses))
	total := 0.0
	for c, w := range g.p.CallMix.FinalResponses {
		codes = append(codes, c)
		total += w
	}
	if len(codes) == 0 {
		return 486
	}
	sort.Ints(codes)
	x := g.rng.Float64() * total
	for _, c := range codes {
		x -= g.p.CallMix.FinalResponses[c]
		if x < 0 {
			return c
		}
	}
	return codes[len(codes)-1]
}

var reasons = map[int]string{
	180: "Ringing", 200: "OK", 401: "Unauthorized", 404: "Not Found", 408: "Request Timeout",
	480: "Temporarily Unavailable", 486: "Busy Here", 487: "Request Terminated", 503: "Service Unavailable", 603: "Decline",
}

func reason(code int) string {
	if r, ok := reasons[code]; ok {
		return r
	}
	return "Failure"
}

// callees is how many addresses the called side has.
const callees = 200

// CalleeNetworks returns the addresses of the called side that belong to trunk
// i of n, for definitions that divide the calls evenly among them.
func CalleeNetworks(i, n int) (out []string) {
	for a := i; a < callees; a += n {
		out = append(out, fmt.Sprintf("198.51.100.%d/32", 10+a))
	}
	return out
}

// TenantOf returns which of n tenants has trunk i, for definitions that divide
// the trunks evenly among them.
func TenantOf(i, n int) string { return fmt.Sprintf("tenant-%02d", i%n) }

// call generates one call attempt starting at t.
func (g *gen) call(i int, t time.Time) {
	ms := time.Millisecond
	caller := netip.AddrPortFrom(netip.AddrFrom4([4]byte{192, 0, 2, byte(10 + i%200)}), 5060)
	callee := netip.AddrPortFrom(netip.AddrFrom4([4]byte{198, 51, 100, byte(10 + i%callees)}), 5060)
	codec := g.codec()
	answered := g.chance(g.p.CallMix.AnswerRatio)
	code := 200
	if !answered {
		code = g.finalCode()
		g.sum.Finals[code]++
	} else {
		g.sum.Answered++
	}
	forked := g.chance(g.p.Topology.ForkingRatio)
	if forked {
		g.sum.Forked++
	}
	ringAt := t.Add(100 * ms)
	finalAt := ringAt.Add(time.Duration(1000+g.rng.IntN(4000)) * ms)

	legs := []*dialog{}
	relay := g.p.Topology.RelayMedia && g.p.Topology.B2BUALegs == 2
	from, to := fmt.Sprintf("caller%d@atlanta.example.com", i), fmt.Sprintf("callee%d@biloxi.example.org", i)
	if g.p.Topology.B2BUALegs == 2 {
		node := netip.AddrPortFrom(g.nodes[i%len(g.nodes)], 5060)
		legs = append(legs,
			&dialog{callID: g.hex(16) + "@atlanta.example.com", fromTag: g.hex(8), toTag: g.hex(8), from: from, to: to, a: caller, b: node},
			&dialog{callID: g.hex(16) + "@b2bua.example.net", fromTag: g.hex(8), toTag: g.hex(8), from: from, to: to, a: node, b: callee})
	} else {
		legs = append(legs, &dialog{callID: g.hex(16) + "@atlanta.example.com", fromTag: g.hex(8), toTag: g.hex(8), from: from, to: to, a: caller, b: callee})
	}
	mediaA := netip.AddrPortFrom(caller.Addr(), uint16(10000+2*(i%20000)))
	mediaB := netip.AddrPortFrom(callee.Addr(), uint16(30000+2*(i%15000)))
	offer := g.sdp(mediaA.Addr(), mediaA.Port(), codec)
	answer := g.sdp(mediaB.Addr(), mediaB.Port(), codec)
	offers, answers := []string{offer, offer}, []string{answer, answer}
	var relayA, relayB netip.AddrPort // where the B2BUA receives the audio of each leg
	if relay {
		node := g.nodes[i%len(g.nodes)]
		relayA, relayB = netip.AddrPortFrom(node, uint16(10000+4*(i%10000))), netip.AddrPortFrom(node, uint16(10002+4*(i%10000)))
		answers[0], offers[1] = g.sdp(node, relayA.Port(), codec), g.sdp(node, relayB.Port(), codec)
	}
	headers := []string{"Max-Forwards: 70"}
	if h := g.p.Topology.Identifier; h != "" {
		headers = append(headers, fmt.Sprintf("%s: call-%d", h, i))
	}
	ruri := "sip:" + to
	for li, d := range legs {
		lt := t.Add(time.Duration(li) * 10 * ms) // the second leg follows the first
		g.udp(lt, d.a, d.b, g.msg("INVITE "+ruri+" SIP/2.0", d, "INVITE", 1, false, append([]string{"Contact: <sip:" + d.a.String() + ">"}, headers...), offers[li]))
		g.udp(lt.Add(5*ms), d.b, d.a, g.msg("SIP/2.0 100 Trying", d, "INVITE", 1, false, nil, ""))
		g.udp(ringAt.Add(time.Duration(li)*ms), d.b, d.a, g.msg("SIP/2.0 180 Ringing", d, "INVITE", 1, true, nil, ""))
		if forked && li == len(legs)-1 {
			alt := *d
			alt.toTag = g.hex(8)
			g.udp(ringAt.Add(3*ms), d.b, d.a, g.msg("SIP/2.0 180 Ringing", &alt, "INVITE", 1, true, []string{"Contact: <sip:alt@" + d.b.Addr().String() + ">"}, ""))
		}
	}
	switch {
	case answered:
		for li := len(legs) - 1; li >= 0; li-- { // the answer travels back
			d := legs[li]
			at := finalAt.Add(time.Duration(len(legs)-1-li) * 5 * ms)
			g.udp(at, d.b, d.a, g.msg("SIP/2.0 200 OK", d, "INVITE", 1, true, []string{"Contact: <sip:" + d.b.String() + ">"}, answers[li]))
			g.udp(at.Add(5*ms), d.a, d.b, g.msg("ACK "+ruri+" SIP/2.0", d, "ACK", 1, true, nil, ""))
		}
		dur := time.Duration(math.Min(math.Exp(g.p.Duration.Mu+g.p.Duration.Sigma*g.rng.NormFloat64()), max(g.p.Duration.CapS, 1)) * float64(time.Second))
		switch {
		case relay && g.p.Quality.NoMedia >= 1:
			g.sum.Issues["no_media"]++
		case relay:
			g.relayed(finalAt.Add(20*ms), dur, [4]netip.AddrPort{mediaA, relayA, relayB, mediaB}, codec)
		default:
			g.media(finalAt.Add(20*ms), dur, mediaA, mediaB, codec)
		}
		byeAt := finalAt.Add(20*ms + dur)
		for _, d := range legs {
			g.udp(byeAt, d.a, d.b, g.msg("BYE "+ruri+" SIP/2.0", d, "BYE", 2, true, nil, ""))
			g.udp(byeAt.Add(5*ms), d.b, d.a, g.msg("SIP/2.0 200 OK", d, "BYE", 2, true, nil, ""))
			byeAt = byeAt.Add(10 * ms)
		}
	case code == 487:
		for _, d := range legs {
			g.udp(finalAt, d.a, d.b, g.msg("CANCEL "+ruri+" SIP/2.0", d, "CANCEL", 1, false, nil, ""))
			g.udp(finalAt.Add(5*ms), d.b, d.a, g.msg("SIP/2.0 200 OK", d, "CANCEL", 1, true, nil, ""))
			g.udp(finalAt.Add(10*ms), d.b, d.a, g.msg("SIP/2.0 487 Request Terminated", d, "INVITE", 1, true, nil, ""))
			g.udp(finalAt.Add(15*ms), d.a, d.b, g.msg("ACK "+ruri+" SIP/2.0", d, "ACK", 1, true, nil, ""))
		}
	default:
		for li := len(legs) - 1; li >= 0; li-- {
			d := legs[li]
			at := finalAt.Add(time.Duration(len(legs)-1-li) * 5 * ms)
			g.udp(at, d.b, d.a, g.msg(fmt.Sprintf("SIP/2.0 %d %s", code, reason(code)), d, "INVITE", 1, true, nil, ""))
			g.udp(at.Add(5*ms), d.a, d.b, g.msg("ACK "+ruri+" SIP/2.0", d, "ACK", 1, true, nil, ""))
		}
	}
}

// media generates RTP every 20 ms in both directions, and RTCP sender
// reports every 5 s, with the quality issues drawn for this call.
func (g *gen) media(start time.Time, dur time.Duration, a, b netip.AddrPort, c Codec) {
	q := g.p.Quality
	issue := func(name string, p float64) bool {
		if g.chance(p) {
			g.sum.Issues[name]++
			return true
		}
		return false
	}
	noMedia := issue("no_media", q.NoMedia)
	oneWay := issue("one_way", q.OneWay)
	loss := issue("loss", q.Loss)
	burst := issue("burst", q.Burst)
	jitter := issue("jitter", q.Jitter)
	noRTCP := issue("missing_rtcp", q.MissingRTCP)
	if noMedia {
		return
	}
	n := int(dur / (20 * time.Millisecond))
	burstAt := -1
	if burst && n > 40 {
		burstAt = 20 + g.rng.IntN(n-40)
	}
	dirs := [][2]netip.AddrPort{{a, b}, {b, a}}
	if oneWay {
		dirs = dirs[:1]
	}
	for _, d := range dirs {
		g.ssrc++
		ssrc := g.ssrc*2654435761 + 1
		sent, octets := 0, 0
		for k := range n {
			at := start.Add(time.Duration(k) * 20 * time.Millisecond)
			if k > 0 && k%250 == 0 && !noRTCP {
				g.udp(at, netip.AddrPortFrom(d[0].Addr(), d[0].Port()+1), netip.AddrPortFrom(d[1].Addr(), d[1].Port()+1), rtcpSR(ssrc, uint32(sent), uint32(octets), d[0].Addr()))
			}
			if loss && g.chance(0.05) || burstAt >= 0 && k >= burstAt && k < burstAt+20 {
				continue
			}
			if jitter {
				at = at.Add(time.Duration(g.rng.IntN(30)) * time.Millisecond)
			}
			pkt := make([]byte, 12+c.Bytes)
			pkt[0], pkt[1] = 0x80, c.PayloadType
			if k == 0 {
				pkt[1] |= 0x80 // marker on the first packet
			}
			binary.BigEndian.PutUint16(pkt[2:], uint16(k))
			binary.BigEndian.PutUint32(pkt[4:], uint32(k*160))
			binary.BigEndian.PutUint32(pkt[8:], ssrc)
			g.udp(at, d[0], d[1], pkt)
			sent++
			octets += c.Bytes
		}
	}
}

// relayed generates RTP every 20 ms in both directions through a B2BUA, that
// sends each payload on 1 ms later in a stream of its own. No payload is
// equal to the one before it. The path has the addresses of the caller, of
// the B2BUA towards each side, and of the callee.
func (g *gen) relayed(start time.Time, dur time.Duration, path [4]netip.AddrPort, c Codec) {
	audio := make([]byte, c.Bytes)
	for _, way := range [2][4]netip.AddrPort{path, {path[3], path[2], path[1], path[0]}} {
		seed := uint64(g.rng.Uint32())<<32 | uint64(g.rng.Uint32()) | 1
		g.ssrc += 2
		for k := range int(dur / (20 * time.Millisecond)) {
			for i := range audio {
				seed ^= seed << 13
				seed ^= seed >> 7
				seed ^= seed << 17
				audio[i] = byte(seed)
			}
			at := start.Add(time.Duration(k) * 20 * time.Millisecond)
			for hop := range 2 {
				pkt := make([]byte, 12, 12+len(audio))
				pkt[0], pkt[1] = 0x80, c.PayloadType
				if k == 0 {
					pkt[1] |= 0x80
				}
				binary.BigEndian.PutUint16(pkt[2:], uint16(k+1000*hop))
				binary.BigEndian.PutUint32(pkt[4:], uint32((k+1000*hop)*160))
				binary.BigEndian.PutUint32(pkt[8:], (g.ssrc+uint32(hop))*2654435761+1)
				g.udp(at.Add(time.Duration(hop)*time.Millisecond), way[2*hop], way[2*hop+1], append(pkt, audio...))
			}
		}
	}
}

func rtcpSR(ssrc, packets, octets uint32, host netip.Addr) []byte {
	b := make([]byte, 28)
	b[0], b[1] = 0x80, 200
	binary.BigEndian.PutUint16(b[2:], 6)
	binary.BigEndian.PutUint32(b[4:], ssrc)
	binary.BigEndian.PutUint32(b[20:], packets)
	binary.BigEndian.PutUint32(b[24:], octets)
	cname := "ua@" + host.String()
	sdes := []byte{0x81, 202, 0, 0}
	sdes = binary.BigEndian.AppendUint32(sdes, ssrc)
	sdes = append(sdes, 1, byte(len(cname)))
	sdes = append(sdes, cname...)
	sdes = append(sdes, 0)
	for len(sdes)%4 != 0 {
		sdes = append(sdes, 0)
	}
	binary.BigEndian.PutUint16(sdes[2:], uint16(len(sdes)/4-1))
	return append(b, sdes...)
}

// noise adds OPTIONS keep-alives, registrations and scanner bursts over
// [from, to).
func (g *gen) noise(from, to time.Time) {
	span := to.Sub(from)
	if span <= 0 {
		span = time.Second
	}
	ms := time.Millisecond
	proxy := netip.AddrPortFrom(g.nodes[0], 5060)
	if r := g.p.Noise.OptionsPerSecond; r > 0 {
		for at := from; at.Before(from.Add(span)); at = at.Add(time.Duration(float64(time.Second) / r)) {
			ua := netip.AddrPortFrom(netip.AddrFrom4([4]byte{192, 0, 2, byte(10 + g.rng.IntN(200))}), 5060)
			d := &dialog{callID: g.hex(16) + "@b2bua.example.net", fromTag: g.hex(8), toTag: g.hex(8), from: "ping@b2bua.example.net", to: "ua@" + ua.Addr().String(), a: proxy, b: ua}
			g.udp(at, proxy, ua, g.msg("OPTIONS sip:"+ua.String()+" SIP/2.0", d, "OPTIONS", 1, false, nil, ""))
			g.udp(at.Add(2*ms), ua, proxy, g.msg("SIP/2.0 200 OK", d, "OPTIONS", 1, true, nil, ""))
			g.sum.Options++
		}
	}
	if r := g.p.Noise.RegistersPerSecond; r > 0 {
		for at := from; at.Before(from.Add(span)); at = at.Add(time.Duration(float64(time.Second) / r)) {
			n := g.rng.IntN(200)
			ua := netip.AddrPortFrom(netip.AddrFrom4([4]byte{192, 0, 2, byte(10 + n)}), 5060)
			aor := fmt.Sprintf("user%d@atlanta.example.com", n)
			d := &dialog{callID: g.hex(16) + "@atlanta.example.com", fromTag: g.hex(8), toTag: g.hex(8), from: aor, to: aor, a: ua, b: proxy}
			contact := []string{"Contact: <sip:" + ua.String() + ">;expires=3600"}
			cseq := 1
			if g.chance(g.p.Noise.RegisterChallenge) {
				g.udp(at, ua, proxy, g.msg("REGISTER sip:atlanta.example.com SIP/2.0", d, "REGISTER", cseq, false, contact, ""))
				g.udp(at.Add(3*ms), proxy, ua, g.msg("SIP/2.0 401 Unauthorized", d, "REGISTER", cseq, true,
					[]string{`WWW-Authenticate: Digest realm="atlanta.example.com", nonce="` + g.hex(32) + `"`}, ""))
				cseq++
				at = at.Add(10 * ms)
				contact = append(contact, `Authorization: Digest username="`+aor[:strings.IndexByte(aor, '@')]+`", realm="atlanta.example.com", response="`+g.hex(32)+`"`)
			}
			g.udp(at, ua, proxy, g.msg("REGISTER sip:atlanta.example.com SIP/2.0", d, "REGISTER", cseq, false, contact, ""))
			g.udp(at.Add(3*ms), proxy, ua, g.msg("SIP/2.0 200 OK", d, "REGISTER", cseq, true, contact[:1], ""))
			g.sum.Registers++
		}
	}
	scanner := netip.AddrPortFrom(netip.MustParseAddr("203.0.113.250"), 5070)
	per := max(g.p.Noise.ScannerBurstPackets, 1)
	for range g.p.Noise.ScannerBursts {
		at := from.Add(time.Duration(g.rng.Int64N(int64(span))))
		for k := range per {
			target := netip.AddrPortFrom(netip.AddrFrom4([4]byte{198, 51, 100, byte(1 + k%254)}), 5060)
			d := &dialog{callID: g.hex(16), fromTag: g.hex(8), from: "100@203.0.113.250", to: "100@" + target.Addr().String(), a: scanner, b: target}
			g.udp(at.Add(time.Duration(k)*ms), scanner, target, g.msg("OPTIONS sip:100@"+target.Addr().String()+" SIP/2.0", d, "OPTIONS", 1, false, []string{"User-Agent: scanner"}, ""))
			g.sum.Scanner++
		}
	}
}

// WritePcapng writes frames as a pcapng with one Ethernet interface.
func WritePcapng(w io.Writer, frames []Frame) error {
	pw, err := pcapio.NewWriter(w, pcapio.WriterOptions{Comments: []string{"synthetic traffic generated by aztarn"}})
	if err != nil {
		return err
	}
	ifc, err := pw.AddInterface(pcapio.Interface{LinkType: netpkt.LinkEthernet, SnapLen: 65535, Name: "synth0"})
	if err != nil {
		return err
	}
	for _, f := range frames {
		if err := pw.WritePacket(&pcapio.Packet{Interface: ifc, Time: f.Time, Data: f.Data}); err != nil {
			return err
		}
	}
	return pw.Flush()
}

// HEP returns the SIP and RTCP frames (and RTP when withRTP) as HEP v3
// packets from the given node.
func HEP(frames []Frame, nodeID uint32, withRTP bool) ([][]byte, error) {
	var out [][]byte
	for _, f := range frames {
		p, err := netpkt.Decode(netpkt.LinkEthernet, f.Data)
		if err != nil {
			return nil, err
		}
		typ := hep.PayloadType(p.Payload)
		if typ == 0 || typ == hep.TypeRTP && !withRTP {
			continue
		}
		h, ok := hep.FromPacket(p, f.Time, typ)
		if !ok {
			continue
		}
		h.NodeID = nodeID
		b, err := hep.Encode(h)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, nil
}
