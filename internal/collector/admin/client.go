// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package admin

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"strconv"
	"syscall"

	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Query sends one request and returns the JSON reply. A socket that does
// not exist or does not answer is AZ-1150, one the user may not open is
// AZ-1151; an error reply becomes its *errcode.Error.
func Query(ctx context.Context, path string, req Request) ([]byte, error) {
	limit := Timeout
	if req.Cmd == CmdStatisticsRecompute || req.Cmd == CmdAlertTest {
		limit = LongTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		if errors.Is(err, syscall.EACCES) || errors.Is(err, os.ErrPermission) {
			return nil, errcode.Wrap(errcode.CollectorAdminDenied, err)
		}
		return nil, errcode.Wrap(errcode.CollectorAdminUnavailable, err, path)
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	req.V = Version
	b, _ := json.Marshal(req)
	if _, err := conn.Write(append(b, '\n')); err != nil {
		return nil, errcode.Wrap(errcode.CollectorAdminUnavailable, err, path)
	}
	line, err := bufio.NewReaderSize(conn, 1<<20).ReadBytes('\n')
	if err != nil && !(errors.Is(err, io.EOF) && len(line) > 0) {
		return nil, errcode.Wrap(errcode.CollectorAdminUnavailable, err, path)
	}
	line = bytes.TrimSpace(line)
	if err := ReplyError(line); err != nil {
		return nil, err
	}
	return line, nil
}

// ReplyError returns the *errcode.Error of an error reply, nil otherwise.
func ReplyError(line []byte) error {
	var e struct {
		Error string `json:"error"`
		Args  []any  `json:"args"`
	}
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.UseNumber()
	if dec.Decode(&e) != nil || e.Error == "" {
		return nil
	}
	args := make([]any, 0, len(e.Args))
	for _, a := range e.Args {
		if n, ok := a.(json.Number); ok {
			if i, err := strconv.ParseInt(string(n), 10, 64); err == nil {
				args = append(args, i)
				continue
			}
			args = append(args, string(n))
			continue
		}
		args = append(args, a)
	}
	for _, c := range errcode.All() {
		if c.ID() == e.Error {
			return errcode.New(c, args...)
		}
	}
	return errcode.New(errcode.CollectorAdminUnavailable, "the collector answered "+e.Error)
}
