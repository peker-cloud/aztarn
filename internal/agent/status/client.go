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
	"io"
	"net"
	"os"
	"syscall"

	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Client errors, mapped to exit codes 5 and 6 by the CLI.
var (
	ErrUnavailable = errors.New("status: socket not available")
	ErrDenied      = errors.New("status: permission denied")
)

// Query sends one request and returns the response line. A socket that
// does not exist or does not answer is ErrUnavailable; a socket the user
// may not open, or a peer refused by the agent, is ErrDenied.
func Query(ctx context.Context, path, cmd string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		if errors.Is(err, syscall.EACCES) || errors.Is(err, os.ErrPermission) {
			return nil, fmt.Errorf("%w: %w", ErrDenied, err)
		}
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	conn.SetDeadline(deadline)
	req, _ := json.Marshal(Request{V: Version, Cmd: cmd})
	if _, err := conn.Write(append(req, '\n')); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	line, err := bufio.NewReaderSize(conn, 1<<20).ReadBytes('\n')
	if err != nil && !(errors.Is(err, io.EOF) && len(line) > 0) {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	line = bytes.TrimSpace(line)
	var e ErrorReply
	if json.Unmarshal(line, &e) == nil && e.Error != "" {
		if e.Error == errcode.AgentStatusDenied.ID() {
			return nil, ErrDenied
		}
		return nil, fmt.Errorf("%w: the agent answered %s", ErrUnavailable, e.Error)
	}
	return line, nil
}
