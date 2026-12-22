// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package status

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Server limits (R-17).
const (
	Timeout     = time.Second
	MaxConns    = 4
	MaxRequest  = 4 << 10
	CmdStatus   = "status"
	CmdDiag     = "diag"
	deniedReply = `{"v":1,"error":"AZ-1051"}`
)

// Request is one status request: {"v":1,"cmd":"status"}.
type Request struct {
	V   int    `json:"v"`
	Cmd string `json:"cmd"`
}

// ErrRequest is a request that is not valid JSON, not version 1 or not a
// known command.
var ErrRequest = errors.New("status: bad request")

// ParseRequest parses one request line.
func ParseRequest(line []byte) (Request, error) {
	var r Request
	line = bytes.TrimSpace(line)
	if len(line) == 0 || len(line) > MaxRequest {
		return r, ErrRequest
	}
	d := json.NewDecoder(bytes.NewReader(line))
	d.DisallowUnknownFields()
	if err := d.Decode(&r); err != nil || d.More() {
		return Request{}, ErrRequest
	}
	if r.V != Version || (r.Cmd != CmdStatus && r.Cmd != CmdDiag) {
		return Request{}, ErrRequest
	}
	return r, nil
}

// ErrorReply is the response to a refused or bad request.
type ErrorReply struct {
	V     int    `json:"v"`
	Error string `json:"error"` // an error code
}

// Server answers status requests on a Unix socket.
type Server struct {
	// Handle returns the response for a valid request.
	Handle func(cmd string) (any, error)
	// Authorize checks the peer (SO_PEERCRED on Linux); nil allows all.
	Authorize func(net.Conn) error

	sem chan struct{}
}

// Serve accepts connections until ctx ends or ln fails. A connection
// beyond MaxConns is closed at once.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	s.sem = make(chan struct{}, MaxConns)
	go func() {
		<-ctx.Done()
		ln.Close()
	}()
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			return err
		}
		select {
		case s.sem <- struct{}{}:
		default:
			c.Close()
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-s.sem }()
			s.serve(c)
		}()
	}
}

func (s *Server) serve(c net.Conn) {
	defer c.Close()
	// End the write side first, so the client reads the end of the answer
	// even when it sent more than one line (some systems lose it when the
	// socket is closed with unread data).
	if cw, ok := c.(interface{ CloseWrite() error }); ok {
		defer cw.CloseWrite()
	}
	c.SetDeadline(time.Now().Add(Timeout))
	// The request is read before the peer check, so a refused client gets
	// its answer instead of a reset for unread data. It is bounded by
	// MaxRequest and the deadline, and not acted on.
	line, err := bufio.NewReaderSize(c, MaxRequest+1).ReadSlice('\n')
	if s.Authorize != nil {
		if err := s.Authorize(c); err != nil {
			fmt.Fprintln(c, deniedReply)
			return
		}
	}
	if err != nil && len(line) == 0 {
		return
	}
	req, err := ParseRequest(line)
	if err != nil {
		writeJSON(c, ErrorReply{V: Version, Error: errcode.AgentStatusBadRequest.ID()})
		return
	}
	resp, err := s.Handle(req.Cmd)
	if err != nil {
		writeJSON(c, ErrorReply{V: Version, Error: errcode.AgentStatusUnavailable.ID()})
		return
	}
	writeJSON(c, resp)
}

func writeJSON(c net.Conn, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	c.Write(append(b, '\n'))
}
