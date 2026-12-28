// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package platform

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"strings"
	"unicode/utf8"
)

// Limits of what a platform sends. A longer line is left out; a longer event
// ends the connection, since it is not one.
const (
	MaxLine  = 1024
	MaxEvent = 64 << 10
	maxID    = 128 // of a channel or a bridge
)

var errTooLong = errors.New("an event has more than 64 KiB")

// event is what is used of a packet of the manager interface.
type event struct {
	name     string // of an event; empty for an answer
	response string
	message  string

	from, to end
	bridge   string
}

// end is one of the channels of an event.
type end struct {
	channel  string // such as PJSIP/100-00000001
	id       string
	linkedid string
	callID   string
	told     bool // it has a variable with the Call-ID, even if it is empty
}

// reader reads events from a platform.
type reader struct {
	r    *bufio.Reader
	line []byte
}

func newReader(r io.Reader) *reader {
	return &reader{r: bufio.NewReaderSize(r, 4096), line: make([]byte, 0, MaxLine)}
}

// next line without its end; long tells that it was cut.
func (r *reader) next() (line []byte, long bool, n int, err error) {
	r.line = r.line[:0]
	for {
		part, err := r.r.ReadSlice('\n')
		n += len(part)
		if room := MaxLine + 2 - len(r.line); len(part) > room {
			part, long = part[:room], true
		}
		r.line = append(r.line, part...)
		if errors.Is(err, bufio.ErrBufferFull) {
			if n > MaxEvent {
				return nil, true, n, errTooLong
			}
			continue
		}
		if err != nil {
			return nil, long, n, err
		}
		return bytes.TrimRight(r.line, "\r\n"), long, n, nil
	}
}

// read returns the next packet that has something.
func (r *reader) read() (*event, error) {
	var e event
	size, lines := 0, 0
	for {
		line, long, n, err := r.next()
		if err != nil {
			return nil, err
		}
		if size += n; size > MaxEvent {
			return nil, errTooLong
		}
		if len(line) == 0 && !long {
			if lines == 0 {
				continue
			}
			return &e, nil
		}
		lines++
		if !long {
			e.take(line)
		}
	}
}

func (e *event) take(line []byte) {
	name, value, ok := strings.Cut(string(line), ":")
	if !ok {
		return
	}
	value = strings.TrimSpace(value)
	switch strings.ToLower(name) {
	case "event":
		e.name = value
	case "response":
		e.response = value
	case "message":
		e.message = value
	case "channel":
		e.from.channel = value
	case "uniqueid":
		e.from.id = identifier(value)
	case "linkedid":
		e.from.linkedid = identifier(value)
	case "chanvariable":
		e.from.variable(value)
	case "destchannel":
		e.to.channel = value
	case "destuniqueid":
		e.to.id = identifier(value)
	case "destlinkedid":
		e.to.linkedid = identifier(value)
	case "destchanvariable":
		e.to.variable(value)
	case "bridgeuniqueid":
		e.bridge = identifier(value)
	}
}

func identifier(s string) string {
	if len(s) > maxID || !utf8.ValidString(s) {
		return ""
	}
	return s
}

// variable reads the Call-ID of the channel, by the name that each driver
// has for it.
func (c *end) variable(s string) {
	name, value, ok := strings.Cut(s, "=")
	if !ok || !strings.EqualFold(name, "CHANNEL(pjsip,call-id)") && !strings.EqualFold(name, "SIPCALLID") {
		return
	}
	c.told = true
	if value != "" && utf8.ValidString(value) {
		c.callID = value
	}
}

// sip tells whether the channel is of a driver of SIP.
func (c *end) sip() bool {
	return strings.HasPrefix(c.channel, "PJSIP/") || strings.HasPrefix(c.channel, "SIP/")
}
