// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"fmt"
	"net"
	"net/netip"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// System answers the checks that need the host. Validate skips them when
// it is nil (`--check-config --no-system`).
type System interface {
	InterfaceExists(name string) bool
	// Lower returns the interfaces below name: the parent of a VLAN, the
	// members of a bond.
	Lower(name string) []string
}

// PortRange is an inclusive range of ports.
type PortRange struct{ Lo, Hi int }

// Contains reports whether p is in the range.
func (r PortRange) Contains(p int) bool { return p >= r.Lo && p <= r.Hi }

// ParsePortRange parses "10000-20000" or "5004".
func ParsePortRange(s string) (PortRange, error) {
	lo, hi, found := strings.Cut(strings.TrimSpace(s), "-")
	if !found {
		hi = lo
	}
	a, err1 := strconv.Atoi(strings.TrimSpace(lo))
	b, err2 := strconv.Atoi(strings.TrimSpace(hi))
	if err1 != nil || err2 != nil || a < 1 || b > 65535 || a > b {
		return PortRange{}, fmt.Errorf("%q is not a port range such as 10000-20000", s)
	}
	return PortRange{a, b}, nil
}

var headerName = regexp.MustCompile(`^[A-Za-z0-9!#$%&'*+.^_` + "`" + `|~-]+$`)

const (
	codeInvalid = "AZ-1040"
	codeRange   = "AZ-1041"
)

// Validate applies the rules of contracts/configuration.md.
func Validate(c *Config, sys System) Errors {
	var errs Errors
	bad := func(key, format string, a ...any) {
		errs = append(errs, Error{Key: key, Code: codeInvalid, Msg: fmt.Sprintf(format, a...)})
	}
	rng := func(key string, ok bool, format string, a ...any) {
		if !ok {
			errs = append(errs, Error{Key: key, Code: codeRange, Msg: fmt.Sprintf(format, a...)})
		}
	}

	if len(c.Collector.Addresses) == 0 {
		bad("collector.addresses", "at least one collector address is required")
	}
	for i, a := range c.Collector.Addresses {
		if err := hostPort(a); err != nil {
			bad(fmt.Sprintf("collector.addresses[%d]", i), "%v", err)
		}
	}

	if len(c.Capture.Interfaces) == 0 {
		bad("capture.interfaces", "at least one interface is required")
	}
	seen := map[string]bool{}
	for i, n := range c.Capture.Interfaces {
		key := fmt.Sprintf("capture.interfaces[%d]", i)
		switch {
		case n == "":
			bad(key, "empty interface name")
		case seen[n]:
			bad(key, "interface %s is listed twice", n)
		case sys != nil && !sys.InterfaceExists(n):
			bad(key, "interface %s does not exist on this host", n)
		}
		seen[n] = true
	}
	if sys != nil && !c.Capture.AllowOverlap {
		for i, n := range c.Capture.Interfaces {
			for _, low := range sys.Lower(n) {
				if seen[low] {
					bad(fmt.Sprintf("capture.interfaces[%d]", i), "%s and its lower interface %s are both listed, so packets would be captured twice; remove one or set capture.allow_overlap", n, low)
				}
			}
		}
	}

	rng("capture.ring.blocks", c.Capture.Ring.Blocks >= 1 && c.Capture.Ring.Blocks <= 256, "must be 1–256")
	bb := int64(c.Capture.Ring.BlockBytes)
	rng("capture.ring.block_bytes", bb >= 65536 && bb <= 1<<28 && bb&(bb-1) == 0, "must be a power of two from 65536 to 256MiB")
	rng("capture.fragment_table", c.Capture.FragmentTable >= 1 && c.Capture.FragmentTable <= 65536, "must be 1–65536")

	var ranges []PortRange
	for i, s := range c.Capture.RTP.PortRanges {
		r, err := ParsePortRange(s)
		if err != nil {
			bad(fmt.Sprintf("capture.rtp.port_ranges[%d]", i), "%v", err)
			continue
		}
		ranges = append(ranges, r)
	}
	if len(c.Capture.RTP.PortRanges) == 0 {
		bad("capture.rtp.port_ranges", "at least one RTP port range is required")
	}
	if len(c.Capture.SIP.Ports) == 0 {
		bad("capture.sip.ports", "at least one SIP port is required")
	}
	for _, list := range []struct {
		key   string
		ports []int
	}{{"capture.sip.ports", c.Capture.SIP.Ports}, {"capture.sip.ws_ports", c.Capture.SIP.WSPorts}} {
		for i, p := range list.ports {
			key := fmt.Sprintf("%s[%d]", list.key, i)
			if p < 1 || p > 65535 {
				rng(key, false, "port %d is not 1–65535", p)
				continue
			}
			for _, r := range ranges {
				if r.Contains(p) {
					bad(key, "SIP port %d overlaps the RTP range %d-%d", p, r.Lo, r.Hi)
				}
			}
		}
	}
	rng("capture.rtp.max_header_bytes", c.Capture.RTP.MaxHeaderBytes >= 12 && c.Capture.RTP.MaxHeaderBytes <= 1500, "must be 12–1500")
	for _, list := range []struct {
		key   string
		rules []Rule
	}{{"capture.include", c.Capture.Include}, {"capture.exclude", c.Capture.Exclude}} {
		for i, r := range list.rules {
			key := fmt.Sprintf("%s[%d]", list.key, i)
			if r.CIDR == "" && r.Port == 0 && r.VLAN == 0 {
				bad(key, "a rule needs at least one of cidr, port or vlan")
			}
			if r.CIDR != "" {
				if _, err := netip.ParsePrefix(r.CIDR); err != nil {
					bad(key+".cidr", "%q is not a CIDR prefix such as 192.0.2.0/24", r.CIDR)
				}
			}
			rng(key+".port", r.Port >= 0 && r.Port <= 65535, "must be 0–65535")
			rng(key+".vlan", r.VLAN >= 0 && r.VLAN <= 4094, "must be 0–4094")
		}
	}

	rng("sip.max_message_bytes", c.SIP.MaxMessageBytes >= 512 && c.SIP.MaxMessageBytes <= 65535, "must be 512–65535")
	rng("sip.custom_headers", len(c.SIP.CustomHeaders) <= 16, "at most 16 header names")
	for i, h := range c.SIP.CustomHeaders {
		if !headerName.MatchString(h) {
			bad(fmt.Sprintf("sip.custom_headers[%d]", i), "%q is not a header name", h)
		}
	}
	switch c.SIP.NonInvite.Mode {
	case "summary", "full", "sample":
	default:
		bad("sip.non_invite.mode", "%q is not summary, full or sample", c.SIP.NonInvite.Mode)
	}
	rng("sip.non_invite.sample_every", c.SIP.NonInvite.SampleEvery >= 1, "must be at least 1")
	rng("sip.non_invite.max_rows", c.SIP.NonInvite.MaxRows >= 1 && c.SIP.NonInvite.MaxRows <= 65536, "must be 1–65536")
	rng("sip.tcp.max_streams", c.SIP.TCP.MaxStreams >= 1 && c.SIP.TCP.MaxStreams <= 65536, "must be 1–65536")
	rng("sip.tcp.max_buffer_bytes", c.SIP.TCP.MaxBufferBytes >= 4096 && c.SIP.TCP.MaxBufferBytes <= 1<<20, "must be 4KiB–1MiB")

	rng("rtp.silence_threshold", c.RTP.SilenceThreshold.D() >= 100*time.Millisecond, "must be at least 100ms")
	rng("rtp.fingerprint_packets", c.RTP.FingerprintPackets >= 0 && c.RTP.FingerprintPackets <= 64, "must be 0–64")

	t := c.Dialog.Timeouts
	for _, d := range []struct {
		key string
		v   Duration
	}{{"dialog.timeouts.no_media", t.NoMedia}, {"dialog.timeouts.session_timer_grace", t.SessionTimerGrace}, {"dialog.timeouts.max_duration", t.MaxDuration}, {"dialog.timeouts.unanswered", t.Unanswered}} {
		rng(d.key, d.v.D() >= time.Second, "must be at least 1s")
	}

	l := c.Limits
	rng("limits.dialogs", l.Dialogs >= 1 && l.Dialogs <= 1_000_000, "must be 1–1000000")
	rng("limits.flows", l.Flows >= 1 && l.Flows <= 4_000_000, "must be 1–4000000")
	rng("limits.candidates", l.Candidates >= 0 && l.Candidates <= 1_000_000, "must be 0–1000000")
	rng("limits.full_length", l.FullLength >= 0 && l.FullLength <= 640, "must be 0–640 (the kernel filter instruction limit)")
	rng("limits.full_length_fingerprint", l.FullLengthFingerprint >= 0 && l.FullLengthFingerprint <= l.FullLength, "must be 0–limits.full_length")
	rng("limits.memory_soft", l.MemorySoft >= 4<<20, "must be at least 4MiB")
	rng("limits.max_procs", l.MaxProcs >= 1 && l.MaxProcs <= 256, "must be 1–256")

	rng("batch.interval", c.Batch.Interval.D() >= 100*time.Millisecond && c.Batch.Interval.D() <= 10*time.Second, "must be 100ms–10s")
	rng("batch.max_bytes", c.Batch.MaxBytes >= 16<<10 && c.Batch.MaxBytes <= 2<<20, "must be 16KiB–2MiB")
	rng("queue.max_bytes", c.Queue.MaxBytes >= 256<<10, "must be at least 256KiB")
	rng("clock.offset_interval", c.Clock.OffsetInterval.D() >= 10*time.Second, "must be at least 10s")

	ic, il := c.Instructions.Capture, c.Instructions.Live
	rng("instructions.capture.max_duration", ic.MaxDuration.D() >= time.Second, "must be at least 1s")
	rng("instructions.capture.max_bytes", ic.MaxBytes >= 1<<10, "must be at least 1KiB")
	rng("instructions.capture.max_active", ic.MaxActive >= 1 && ic.MaxActive <= 256, "must be 1–256")
	rng("instructions.live.max_duration", il.MaxDuration.D() >= time.Second, "must be at least 1s")
	rng("instructions.live.max_bytes", il.MaxBytes >= 1<<10, "must be at least 1KiB")
	rng("instructions.live.max_active", il.MaxActive >= 1 && il.MaxActive <= 64, "must be 1–64")
	rng("instructions.live.buffer_bytes", il.BufferBytes >= 64<<10 && il.BufferBytes <= 64<<20, "must be 64KiB–64MiB")

	names := map[string]bool{}
	for i, d := range c.HEP.Destinations {
		key := fmt.Sprintf("hep.destinations[%d]", i)
		switch {
		case d.Name == "":
			bad(key+".name", "a name is required")
		case names[d.Name]:
			bad(key+".name", "name %q is used twice", d.Name)
		}
		names[d.Name] = true
		if err := hostPort(d.Address); err != nil {
			bad(key+".address", "%v", err)
		}
		switch d.Transport {
		case "udp", "tcp", "tls":
		default:
			bad(key+".transport", "%q is not udp, tcp or tls", d.Transport)
		}
		if d.CAFile != "" && d.Transport != "tls" {
			bad(key+".ca_file", "ca_file needs transport tls")
		}
		rng(key+".queue_bytes", d.QueueBytes >= 4<<10 && d.QueueBytes <= 64<<20, "must be 4KiB–64MiB")
		for j, s := range d.Send {
			if s != "sip" && s != "rtcp" {
				bad(fmt.Sprintf("%s.send[%d]", key, j), "%q is not sip or rtcp", s)
			}
		}
	}

	// Agent paths are Linux paths, whatever the OS running --check-config.
	if !path.IsAbs(c.Status.Socket) {
		bad("status.socket", "%q is not an absolute path", c.Status.Socket)
	}
	if c.Status.Group == "" {
		bad("status.group", "a group is required")
	}
	if !path.IsAbs(c.Identity.Dir) {
		bad("identity.dir", "%q is not an absolute path", c.Identity.Dir)
	}
	switch c.Log.Level {
	case "debug", "info", "warn", "error":
	default:
		bad("log.level", "%q is not debug, info, warn or error", c.Log.Level)
	}
	return errs
}

func hostPort(a string) error {
	host, port, err := net.SplitHostPort(a)
	if err != nil || host == "" {
		return fmt.Errorf("%q is not host:port", a)
	}
	if p, err := strconv.Atoi(port); err != nil || p < 1 || p > 65535 {
		return fmt.Errorf("%q has no valid port", a)
	}
	return nil
}

// HostSystem checks interfaces on the running host.
type HostSystem struct{}

// InterfaceExists reports whether the host has an interface with that name.
func (HostSystem) InterfaceExists(name string) bool {
	_, err := net.InterfaceByName(name)
	return err == nil
}

// Lower reads /sys/class/net/<name>/lower_* (Linux); elsewhere it is empty.
func (HostSystem) Lower(name string) []string {
	matches, _ := filepath.Glob(filepath.Join("/sys/class/net", name, "lower_*"))
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		out = append(out, strings.TrimPrefix(filepath.Base(m), "lower_"))
	}
	if _, err := os.Stat(filepath.Join("/sys/class/net", name)); err != nil {
		return nil
	}
	return out
}
