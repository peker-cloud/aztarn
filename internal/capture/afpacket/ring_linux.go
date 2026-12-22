// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux

package afpacket

import (
	"context"
	"errors"
	"fmt"
	"net"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/net/bpf"
	"golang.org/x/sys/unix"

	"github.com/peker-cloud/aztarn/internal/capture"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/netpkt"
)

// Ring settings (R-01).
const (
	PollTimeout    = 100 * time.Millisecond
	retireTimeout  = 8 // ms: a partly filled block is retired after this (R-01)
	retireWait     = retireTimeout * time.Millisecond
	frameAlignment = 16
	backoffMin     = time.Second
	backoffMax     = 30 * time.Second
)

// Options open a ring on one interface.
type Options struct {
	Iface       string
	Index       int // the source's interface index in capture.Packet.Iface
	Blocks      int // capture.ring.blocks
	BlockBytes  int // capture.ring.block_bytes, a multiple of the page size
	Promiscuous bool
	Filter      []bpf.RawInstruction
}

// Ring is a TPACKET_V3 receive ring on one AF_PACKET socket.
type Ring struct {
	opts      Options
	fd        int
	mem       []byte
	held      []atomic.Bool // blocks handed to the pipeline and not released
	blocks    []block       // one walker per ring block: no allocation per block
	released  chan struct{} // signaled when the pipeline returns a block
	heldCount atomic.Int32  // blocks with the pipeline
	timer     *time.Timer
	cur       int
	ifindex   int
	linkType  uint16

	statsMu sync.Mutex
	stats   capture.Stats
}

func htons(v uint16) uint16 { return v<<8 | v>>8 }

// Open creates the socket, sets up the ring and binds it to the interface.
// The filter is attached before binding, so no unfiltered packet is read.
func Open(o Options) (*Ring, error) {
	if o.Blocks <= 0 {
		o.Blocks = 4
	}
	page := unix.Getpagesize()
	if o.BlockBytes <= 0 || o.BlockBytes%page != 0 {
		return nil, errcode.New(errcode.AgentSocketSetup, o.Iface, "block_bytes must be a positive multiple of the page size")
	}
	ifc, err := net.InterfaceByName(o.Iface)
	if err != nil {
		return nil, errcode.Wrap(errcode.AgentInterfaceDown, err, o.Iface)
	}
	// Protocol 0 until bound: nothing is queued before the filter.
	fd, err := unix.Socket(unix.AF_PACKET, unix.SOCK_RAW|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, errcode.Wrap(errcode.AgentSocketSetup, err, o.Iface)
	}
	r := &Ring{opts: o, fd: fd, ifindex: ifc.Index}
	fail := func(err error) (*Ring, error) {
		r.Close()
		return nil, errcode.Wrap(errcode.AgentSocketSetup, err, o.Iface)
	}
	if err := unix.SetsockoptInt(fd, unix.SOL_PACKET, unix.PACKET_VERSION, unix.TPACKET_V3); err != nil {
		return fail(err)
	}
	if len(o.Filter) > 0 {
		if err := r.SetFilter(o.Filter); err != nil {
			return fail(err)
		}
	}
	req := unix.TpacketReq3{
		Block_size: uint32(o.BlockBytes), Block_nr: uint32(o.Blocks),
		Frame_size: 2048, Frame_nr: uint32(o.BlockBytes / 2048 * o.Blocks),
		Retire_blk_tov: retireTimeout,
	}
	if err := unix.SetsockoptTpacketReq3(fd, unix.SOL_PACKET, unix.PACKET_RX_RING, &req); err != nil {
		return fail(err)
	}
	r.mem, err = unix.Mmap(fd, 0, o.BlockBytes*o.Blocks, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED|unix.MAP_LOCKED)
	if err != nil {
		// MAP_LOCKED needs RLIMIT_MEMLOCK; fall back to an unlocked ring.
		r.mem, err = unix.Mmap(fd, 0, o.BlockBytes*o.Blocks, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
		if err != nil {
			return fail(err)
		}
	}
	r.held = make([]atomic.Bool, o.Blocks)
	r.blocks = make([]block, o.Blocks)
	r.released = make(chan struct{}, 1)
	if o.Promiscuous {
		mreq := unix.PacketMreq{Ifindex: int32(ifc.Index), Type: unix.PACKET_MR_PROMISC}
		if err := unix.SetsockoptPacketMreq(fd, unix.SOL_PACKET, unix.PACKET_ADD_MEMBERSHIP, &mreq); err != nil {
			return fail(err)
		}
	}
	sa := &unix.SockaddrLinklayer{Protocol: htons(unix.ETH_P_ALL), Ifindex: ifc.Index}
	if err := unix.Bind(fd, sa); err != nil {
		return fail(err)
	}
	r.linkType = netpkt.LinkEthernet
	if ifc.Flags&net.FlagPointToPoint != 0 && len(ifc.HardwareAddr) == 0 {
		r.linkType = netpkt.LinkRaw // tun and similar: IP without a link header
	}
	return r, nil
}

// Name returns the interface name.
func (r *Ring) Name() string { return r.opts.Iface }

// LinkType returns the link type of the interface.
func (r *Ring) LinkType() uint16 { return r.linkType }

// SetFilter attaches or replaces the classic BPF filter atomically.
func (r *Ring) SetFilter(prog []bpf.RawInstruction) error {
	if len(prog) == 0 {
		return errors.New("afpacket: empty filter")
	}
	fp := unix.SockFprog{Len: uint16(len(prog)), Filter: (*unix.SockFilter)(unsafe.Pointer(&prog[0]))}
	err := unix.SetsockoptSockFprog(r.fd, unix.SOL_SOCKET, unix.SO_ATTACH_FILTER, &fp)
	runtime.KeepAlive(prog)
	return err
}

func (r *Ring) blockHdr(i int) *unix.TpacketHdrV1 {
	desc := (*unix.TpacketBlockDesc)(unsafe.Pointer(&r.mem[i*r.opts.BlockBytes]))
	return (*unix.TpacketHdrV1)(unsafe.Pointer(&desc.Hdr[0]))
}

// Wait returns the next retired block, or nil after PollTimeout without
// one. An interface that went down returns AZ-1002.
func (r *Ring) Wait(ctx context.Context) (capture.Block, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if b := r.ready(); b != nil {
		return b, nil
	}
	if r.heldCount.Load() > 0 {
		// A block is with the pipeline. TPACKET_V3 poll reports the socket
		// readable while the block before the kernel's current one is not
		// back in kernel hands, so polling now would return at once and
		// spin. Wait for a release or the next retire instead.
		if r.timer == nil {
			r.timer = time.NewTimer(retireWait)
		} else {
			r.timer.Reset(retireWait)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-r.released:
		case <-r.timer.C:
		}
		r.timer.Stop()
		if b := r.ready(); b != nil {
			return b, nil
		}
		// Still nothing: check the socket without waiting, so a removed
		// interface is noticed even while the pipeline holds blocks.
		return nil, r.poll(0)
	}
	if err := r.poll(PollTimeout); err != nil {
		return nil, err
	}
	return r.ready(), nil
}

// poll waits up to timeout for the socket and reports a socket error
// (the interface went away) as AZ-1002.
func (r *Ring) poll(timeout time.Duration) error {
	fds := []unix.PollFd{{Fd: int32(r.fd), Events: unix.POLLIN | unix.POLLERR}}
	n, err := unix.Poll(fds, int(timeout/time.Millisecond))
	if err != nil && !errors.Is(err, unix.EINTR) {
		return errcode.Wrap(errcode.AgentInterfaceDown, err, r.opts.Iface)
	}
	if n > 0 && fds[0].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 {
		_, serr := unix.GetsockoptInt(r.fd, unix.SOL_SOCKET, unix.SO_ERROR)
		if serr == nil {
			serr = fmt.Errorf("poll events %#x", fds[0].Revents)
		}
		return errcode.Wrap(errcode.AgentInterfaceDown, serr, r.opts.Iface)
	}
	return nil
}

func (r *Ring) ready() capture.Block {
	i := r.cur
	if r.held[i].Load() {
		return nil // the pipeline still holds this block: the ring is full
	}
	h := r.blockHdr(i)
	if atomic.LoadUint32(&h.Block_status)&unix.TP_STATUS_USER == 0 {
		return nil
	}
	r.held[i].Store(true)
	r.heldCount.Add(1)
	r.cur = (r.cur + 1) % r.opts.Blocks
	b := &r.blocks[i]
	*b = block{ring: r, idx: i, left: int(h.Num_pkts), off: int(h.Offset_to_first_pkt)}
	return b
}

// block walks the packets of one retired block.
type block struct {
	ring *Ring
	idx  int
	left int
	off  int
}

// Next fills p with the next packet of the block.
func (b *block) Next(p *capture.Packet) bool {
	if b.left == 0 {
		return false
	}
	r := b.ring
	base := b.idx * r.opts.BlockBytes
	if b.off <= 0 || b.off+unix.SizeofTpacket3Hdr > r.opts.BlockBytes {
		b.left = 0
		return false
	}
	h := (*unix.Tpacket3Hdr)(unsafe.Pointer(&r.mem[base+b.off]))
	start := base + b.off + int(h.Mac)
	end := start + int(h.Snaplen)
	if end > base+r.opts.BlockBytes {
		b.left = 0
		return false
	}
	*p = capture.Packet{
		TS:       int64(h.Sec)*1e9 + int64(h.Nsec),
		Data:     r.mem[start:end:end],
		WireLen:  int(h.Len),
		LinkType: r.linkType,
		Iface:    r.opts.Index,
	}
	b.left--
	b.off += int(h.Next_offset)
	if h.Next_offset == 0 {
		b.left = 0
	}
	return true
}

// Release hands the block back to the kernel.
func (b *block) Release() {
	r := b.ring
	if r == nil {
		return
	}
	atomic.StoreUint32(&r.blockHdr(b.idx).Block_status, unix.TP_STATUS_KERNEL)
	r.held[b.idx].Store(false)
	r.heldCount.Add(-1)
	b.ring = nil
	select {
	case r.released <- struct{}{}:
	default:
	}
}

// Close releases the ring and the socket.
func (r *Ring) Close() error {
	if r.mem != nil {
		_ = unix.Munmap(r.mem)
		r.mem = nil
	}
	if r.fd >= 0 {
		err := unix.Close(r.fd)
		r.fd = -1
		return err
	}
	return nil
}

// Reopening is a Source that re-opens the ring with backoff when the
// interface disappears or is recreated (AZ-1002, status down).
type Reopening struct {
	opts    Options
	ring    *Ring
	down    atomic.Bool
	lastErr atomic.Pointer[error]
	backoff time.Duration
	retryAt time.Time
	base    capture.Stats // counters of rings already closed
	// Reopened counts successful re-opens.
	Reopened atomic.Uint64
	// OnFilter returns the current filter for a new ring.
	OnFilter func() []bpf.RawInstruction
}

// NewReopening opens the ring, or starts down and retrying.
func NewReopening(o Options) *Reopening {
	s := &Reopening{opts: o}
	s.retryAt = time.Now()
	return s
}

// Open opens the ring now instead of on the first Wait, so the agent can
// drop its privileges after every socket exists (R-13). On failure the
// source stays down and Wait keeps retrying.
func (s *Reopening) Open() error {
	if s.ring != nil {
		return nil
	}
	if s.OnFilter != nil {
		s.opts.Filter = s.OnFilter()
	}
	r, err := Open(s.opts)
	if err != nil {
		s.fail(err)
		return err
	}
	s.ring, s.backoff = r, 0
	return nil
}

// Down reports whether the interface is down and the last error.
func (s *Reopening) Down() (bool, error) {
	if p := s.lastErr.Load(); p != nil {
		return s.down.Load(), *p
	}
	return s.down.Load(), nil
}

// Name returns the interface name.
func (s *Reopening) Name() string { return s.opts.Iface }

// LinkType returns the current ring's link type.
func (s *Reopening) LinkType() uint16 {
	if s.ring != nil {
		return s.ring.LinkType()
	}
	return netpkt.LinkEthernet
}

// SetFilter replaces the filter of the open ring; a ring opened later
// uses OnFilter.
func (s *Reopening) SetFilter(prog []bpf.RawInstruction) error {
	s.opts.Filter = prog
	if s.ring == nil {
		return nil
	}
	return s.ring.SetFilter(prog)
}

// Wait returns blocks, re-opening the ring when needed. While the
// interface is down it returns nil blocks every PollTimeout.
func (s *Reopening) Wait(ctx context.Context) (capture.Block, error) {
	if s.ring == nil {
		if time.Now().Before(s.retryAt) {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(min(PollTimeout, time.Until(s.retryAt))):
			}
			return nil, nil
		}
		if s.OnFilter != nil {
			s.opts.Filter = s.OnFilter()
		}
		r, err := Open(s.opts)
		if err != nil {
			s.fail(err)
			return nil, nil
		}
		if s.down.Swap(false) {
			s.Reopened.Add(1)
		}
		s.ring, s.backoff = r, 0
	}
	b, err := s.ring.Wait(ctx)
	if err != nil && ctx.Err() == nil {
		s.statsAdd(s.ring.Stats())
		s.ring.Close()
		s.ring = nil
		s.fail(err)
		return nil, nil
	}
	return b, err
}

func (s *Reopening) fail(err error) {
	s.down.Store(true)
	s.lastErr.Store(&err)
	s.backoff = min(max(2*s.backoff, backoffMin), backoffMax)
	s.retryAt = time.Now().Add(s.backoff)
}

func (s *Reopening) statsAdd(st capture.Stats) {
	s.base.Packets += st.Packets
	s.base.KernelDrops += st.KernelDrops
	s.base.Freezes += st.Freezes
}

// Stats returns the counters across re-opens.
func (s *Reopening) Stats() capture.Stats {
	st := s.base
	if s.ring != nil {
		cur := s.ring.Stats()
		st.Packets += cur.Packets
		st.KernelDrops += cur.KernelDrops
		st.Freezes += cur.Freezes
	}
	return st
}

// Close closes the ring.
func (s *Reopening) Close() error {
	if s.ring != nil {
		return s.ring.Close()
	}
	return nil
}
