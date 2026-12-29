// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package receivers

import (
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
)

// ZabbixValue is a value that came to the trapper.
type ZabbixValue struct {
	Host, Key, Value string
	Clock            int64
}

// Zabbix is a trapper as its documentation of the protocol says. It is written
// apart from the code that sends.
type Zabbix struct {
	ln net.Listener

	mu      sync.Mutex
	values  map[string]string
	packets [][]ZabbixValue
	largest int
	knows   func(key string) bool
	raw     func(c net.Conn) // instead of an answer
	broken  []string
}

// NewZabbix starts one. conf gives it encryption.
func NewZabbix(conf *tls.Config) (*Zabbix, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	if conf != nil {
		ln = tls.NewListener(ln, conf)
	}
	z := &Zabbix{ln: ln, values: map[string]string{}}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go z.serve(c)
		}
	}()
	return z, nil
}

// Address is where it listens.
func (z *Zabbix) Address() string { return z.ln.Addr().String() }

// Close stops it.
func (z *Zabbix) Close() { _ = z.ln.Close() }

// Knows says which keys have an item; nil: all.
func (z *Zabbix) Knows(fn func(key string) bool) {
	z.mu.Lock()
	defer z.mu.Unlock()
	z.knows = fn
}

// Raw writes something else than an answer; nil: the answer.
func (z *Zabbix) Raw(fn func(net.Conn)) {
	z.mu.Lock()
	defer z.mu.Unlock()
	z.raw = fn
}

// Value is the last one of an item.
func (z *Zabbix) Value(key string) string {
	z.mu.Lock()
	defer z.mu.Unlock()
	if v, ok := z.values[key]; ok {
		return v
	}
	return "-"
}

// Packets returns those since the last time, the largest size of all, and what
// was not as the protocol says.
func (z *Zabbix) Packets() (packets [][]ZabbixValue, largest int, broken []string) {
	z.mu.Lock()
	defer z.mu.Unlock()
	packets, z.packets = z.packets, nil
	return packets, z.largest, z.broken
}

func (z *Zabbix) serve(c net.Conn) {
	defer c.Close()
	fail := func(format string, args ...any) {
		z.mu.Lock()
		z.broken = append(z.broken, fmt.Sprintf(format, args...))
		z.mu.Unlock()
	}
	head := make([]byte, 13)
	if _, err := io.ReadFull(c, head); err != nil {
		return // such as a handshake that did not end
	}
	if string(head[:4]) != "ZBXD" || head[4] != 1 || binary.LittleEndian.Uint32(head[9:]) != 0 {
		fail("header %x", head)
		return
	}
	body := make([]byte, binary.LittleEndian.Uint32(head[5:]))
	if _, err := io.ReadFull(c, body); err != nil {
		fail("body: %v", err)
		return
	}
	var in struct {
		Request string
		Data    []ZabbixValue
	}
	if err := json.Unmarshal(body, &in); err != nil || in.Request != "sender data" {
		fail("%s: %v", body, err)
		return
	}
	z.mu.Lock()
	z.packets, z.largest = append(z.packets, in.Data), max(z.largest, len(body))
	taken := 0
	for _, v := range in.Data {
		if strings.Contains(v.Key, "[") && !strings.HasSuffix(v.Key, `"]`) {
			z.broken = append(z.broken, "key "+v.Key)
		}
		if z.raw == nil && (z.knows == nil || z.knows(v.Key)) {
			z.values[v.Key] = v.Value
			taken++
		}
	}
	raw := z.raw
	z.mu.Unlock()
	if raw != nil {
		raw(c)
		return
	}
	info, _ := json.Marshal(map[string]string{"response": "success", "info": fmt.Sprintf("processed: %d; failed: %d; total: %d; seconds spent: 0.000055", taken, len(in.Data)-taken, len(in.Data))})
	out := append([]byte("ZBXD\x01"), 0, 0, 0, 0, 0, 0, 0, 0)
	binary.LittleEndian.PutUint32(out[5:], uint32(len(info)))
	_, _ = c.Write(append(out, info...))
}
