// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package zabbix

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"regexp"
	"strconv"
	"time"

	"github.com/peker-cloud/aztarn/internal/alerts/notify"
)

// Limits of a packet (R-11).
const (
	maxValues = 250
	maxPacket = 128 << 10

	headerSize = 13
	flagPlain  = 0x01
)

var magic = [4]byte{'Z', 'B', 'X', 'D'}

// value is one value of an item.
type value struct {
	Host  string `json:"host"`
	Key   string `json:"key"`
	Value string `json:"value"`
	Clock int64  `json:"clock"`
}

type request struct {
	Request string  `json:"request"`
	Data    []value `json:"data"`
	Clock   int64   `json:"clock"`
}

// packet frames a message: the mark, one byte of flags, and the length and a
// reserved field of 4 bytes each, little-endian.
func packet(body []byte) []byte {
	out := make([]byte, headerSize, headerSize+len(body))
	copy(out, magic[:])
	out[4] = flagPlain
	binary.LittleEndian.PutUint32(out[5:], uint32(len(body)))
	return append(out, body...)
}

// readPacket reads a framed message of at most notify.MaxAnswer.
func readPacket(r io.Reader) ([]byte, error) {
	var head [headerSize]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil, fmt.Errorf("the answer was cut: %w", err)
	}
	if [4]byte(head[:4]) != magic || head[4] != flagPlain {
		return nil, errors.New("the answer is not of Zabbix")
	}
	n := binary.LittleEndian.Uint32(head[5:])
	if n > notify.MaxAnswer {
		return nil, errors.New("the answer is too long")
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, fmt.Errorf("the answer was cut: %w", err)
	}
	return body, nil
}

var processed = regexp.MustCompile(`^processed: (\d{1,9}); failed: (\d{1,9}); total: (\d{1,9})`)

// parseAnswer returns how many values were taken, and how many not.
func parseAnswer(b []byte) (taken, refused int, err error) {
	var a struct{ Response, Info string }
	if err := json.Unmarshal(b, &a); err != nil {
		return 0, 0, errors.New("the answer is not of Zabbix")
	}
	if a.Response != "success" {
		return 0, 0, notify.Refusal{Text: notify.Printable("Zabbix answers " + a.Response + ": " + a.Info)}
	}
	m := processed.FindStringSubmatch(a.Info)
	if m == nil {
		return 0, 0, errors.New("the answer does not say how many values were taken")
	}
	taken, _ = strconv.Atoi(m[1])
	refused, _ = strconv.Atoi(m[2])
	return taken, refused, nil
}

// exchange sends values in packets, each in its connection, as the sender of
// Zabbix does.
func exchange(ctx context.Context, address string, conf *tls.Config, list []value, now time.Time) (taken, refused int, err error) {
	for len(list) > 0 {
		n, size := 0, 256
		for n < min(len(list), maxValues) {
			v := &list[n]
			size += len(v.Host) + len(v.Key) + 2*len(v.Value) + 64
			if n > 0 && size > maxPacket {
				break
			}
			n++
		}
		body, err := json.Marshal(request{"sender data", list[:n], now.Unix()})
		if err != nil {
			return taken, refused, notify.Refusal{Text: err.Error()}
		}
		a, b, err := one(ctx, address, conf, body)
		if err != nil {
			return taken, refused, err
		}
		taken, refused, list = taken+a, refused+b, list[n:]
	}
	return taken, refused, nil
}

func one(ctx context.Context, address string, conf *tls.Config, body []byte) (taken, refused int, err error) {
	defer func() {
		var n net.Error
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) || errors.As(err, &n) && n.Timeout() {
			err = errors.New("no answer in time")
		}
	}()
	var c net.Conn
	d := net.Dialer{Timeout: notify.Timeout}
	if conf != nil {
		c, err = (&tls.Dialer{NetDialer: &d, Config: conf}).DialContext(ctx, "tcp", address)
	} else {
		c, err = d.DialContext(ctx, "tcp", address)
	}
	if err != nil {
		return 0, 0, err
	}
	defer c.Close()
	defer context.AfterFunc(ctx, func() { _ = c.SetDeadline(time.Unix(1, 0)) })()
	if _, err := c.Write(packet(body)); err != nil {
		return 0, 0, err
	}
	answer, err := readPacket(c)
	if err != nil {
		return 0, 0, err
	}
	return parseAnswer(answer)
}
