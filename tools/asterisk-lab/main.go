// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Command asterisk-lab tries the source of spec 007 (R-06) against real
// Asterisk servers in containers without network: it connects with an
// account that can only read, makes a call with two legs, and checks what
// the source says. It removes everything that it started.
//
//	go run ./tools/asterisk-lab [-record DIR]
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/correlation/platform"
)

// lab is one server.
type lab struct{ name, image, driver, variable string }

var labs = []lab{
	{"22-pjsip", "docker.io/andrius/asterisk:22", "PJSIP", "CHANNEL(pjsip,call-id)"},
	{"16-pjsip", "docker.io/andrius/asterisk:16", "PJSIP", "CHANNEL(pjsip,call-id)"},
	{"16-sip", "docker.io/andrius/asterisk:16", "SIP", "SIPCALLID"},
}

const (
	user, secret = "monitor", "lab-only" // of a server without network
	patience     = 60 * time.Second
)

// The server calls itself: 100 dials 200, which answers.
const start = `set -e
cd /etc/asterisk
cat > extensions.conf <<X
[in]
exten=>100,1,Dial(DRIVER/200@self)
exten=>200,1,Answer()
same=>n,Wait(3)
same=>n,Hangup()
X
cat > pjsip.conf <<X
[t]
type=transport
protocol=udp
bind=127.0.0.1:5060
[self]
type=endpoint
context=in
disallow=all
allow=ulaw
aors=self
[self]
type=aor
contact=sip:127.0.0.1:5060
[self]
type=identify
endpoint=self
match=127.0.0.1
X
cat > sip.conf <<X
[general]
udpbindaddr=127.0.0.1:5060
context=in
allowguest=yes
[self]
type=peer
host=127.0.0.1
context=in
insecure=port,invite
disallow=all
allow=ulaw
X
cat > manager.conf <<X
[general]
enabled=yes
bindaddr=127.0.0.1
port=5038
channelvars=VARIABLE
[monitor]
secret=lab-only
read=call
write=
X
if [ DRIVER = SIP ]; then
  sed -i '/chan_sip\|res_pjsip\|chan_pjsip/d' modules.conf
  printf '[modules]\nautoload=yes\nnoload=res_pjsip.so\nnoload=chan_pjsip.so\nload=chan_sip.so\n' > modules.conf
fi
exec asterisk -f
`

func main() {
	record := flag.String("record", "", "directory for what each server says")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	failed := false
	for _, l := range labs {
		err := l.try(ctx, *record)
		if err != nil {
			failed = true
			fmt.Printf("%s: FAILED: %v\n", l.name, err)
		}
		if ctx.Err() != nil {
			break
		}
	}
	if failed {
		stop()
		os.Exit(1)
	}
}

func docker(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("docker %s: %w: %s", args[0], err, bytes.TrimSpace(out))
	}
	return strings.TrimSpace(string(out)), nil
}

func until(ctx context.Context, what string, done func() bool) error {
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	for !done() {
		select {
		case <-ctx.Done():
			return fmt.Errorf("not in time: %s", what)
		case <-time.After(200 * time.Millisecond): //aztarn:allow-sleep a server in a container
		}
	}
	return nil
}

func (l *lab) try(ctx context.Context, record string) error {
	name := fmt.Sprintf("aztarn-lab-%s-%d", l.name, os.Getpid())
	script := strings.NewReplacer("DRIVER", l.driver, "VARIABLE", l.variable).Replace(start)
	// The cleanup is also for when ctx ended.
	defer func() {
		end, cancel := context.WithTimeout(context.WithoutCancel(ctx), patience)
		defer cancel()
		_, _ = docker(end, "rm", "-f", name)
	}()
	if _, err := docker(ctx, "run", "-d", "--network", "none", "--name", name, "--user", "0", "--entrypoint", "bash", l.image, "-c", script); err != nil {
		return err
	}
	if err := until(ctx, "the server", func() bool {
		out, err := docker(ctx, "exec", name, "asterisk", "-rx", "core waitfullybooted")
		return err == nil && strings.Contains(out, "fully booted")
	}); err != nil {
		return err
	}
	version, err := docker(ctx, "exec", name, "asterisk", "-V")
	if err != nil {
		return err
	}

	at, err := tunnel(ctx, name)
	if err != nil {
		return err
	}
	if record != "" {
		raw, err := listen(at)
		if err != nil {
			return err
		}
		defer func() { _ = os.WriteFile(filepath.Join(record, l.name+".txt"), raw(), 0o644) }()
	}
	given := make(chan *correlation.Given, 100)
	notices := make(chan platform.Notice, 100)
	s := platform.New(platform.Options{
		Name: "lab", Address: at, User: user, Secret: func() (string, error) { return secret, nil }, Clock: clock.Real(),
		Give: func(g *correlation.Given) { given <- g }, Changed: func() {}, Failed: func(string) {},
		Notice: func(n platform.Notice) { notices <- n },
	})
	running, cancel := context.WithCancel(ctx)
	defer cancel()
	go s.Run(running)
	if err := until(ctx, "the connection", func() bool { return s.Status().State == platform.Connected }); err != nil {
		return fmt.Errorf("%w: %s", err, s.Status().Error)
	}
	if err := readOnly(at); err != nil {
		return err
	}
	if _, err := docker(ctx, "exec", name, "asterisk", "-rx", "channel originate "+l.driver+"/100@self application Wait 4"); err != nil {
		return err
	}
	var g *correlation.Given
	select {
	case g = <-given:
	case n := <-notices:
		return fmt.Errorf("a notice instead of a call: %+v", n)
	case <-time.After(patience):
		return errors.New("no link in time")
	}
	fmt.Printf("%s: %s: %s of %d Call-IDs\n", l.name, version, g.Basis, len(g.CallIDs))
	if len(g.CallIDs) != 2 || g.CallIDs[0] == g.CallIDs[1] {
		return fmt.Errorf("%q", g.CallIDs)
	}
	if err := until(ctx, "the bridge", func() bool {
		select {
		case g := <-given:
			return g.Basis == correlation.Bridge
		default:
			return false
		}
	}); err != nil {
		fmt.Printf("%s: no bridge with two Call-IDs\n", l.name) // the other channel can be joined by its linkedid only
	}
	if _, err := docker(ctx, "stop", "-t", "2", name); err != nil {
		return err
	}
	return until(ctx, "the end of the connection", func() bool {
		return s.Status().State == platform.Connecting && s.Status().Error != ""
	})
}

// tunnel listens here, and brings each connection to the manager interface
// inside the container, which has no network.
func tunnel(ctx context.Context, name string) (string, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	context.AfterFunc(ctx, func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				cmd := exec.CommandContext(ctx, "docker", "exec", "-i", name, "bash", "-c", "exec 3<>/dev/tcp/127.0.0.1/5038 4<&0; cat <&4 >&3 & exec cat <&3")
				cmd.Stdout = c
				in, err := cmd.StdinPipe()
				if err != nil || cmd.Start() != nil {
					return
				}
				go func() { _, _ = io.Copy(in, c); in.Close() }()
				_ = cmd.Wait()
			}()
		}
	}()
	return l.Addr().String(), nil
}

func login(at string) (net.Conn, error) {
	c, err := net.Dial("tcp", at)
	if err != nil {
		return nil, err
	}
	_, err = fmt.Fprintf(c, "Action: Login\r\nUsername: %s\r\nSecret: %s\r\nEvents: call\r\n\r\n", user, secret)
	return c, err
}

// listen keeps what the server says, for the tests of the reader.
func listen(at string) (func() []byte, error) {
	c, err := login(at)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	done := make(chan struct{})
	go func() { defer close(done); _, _ = io.Copy(&b, c) }()
	return func() []byte { c.Close(); <-done; return b.Bytes() }, nil
}

// readOnly checks that the account cannot do anything.
func readOnly(at string) error {
	c, err := login(at)
	if err != nil {
		return err
	}
	defer c.Close()
	if _, err := fmt.Fprint(c, "Action: Originate\r\nChannel: Local/200@in\r\nApplication: Wait\r\n\r\n"); err != nil {
		return err
	}
	_ = c.SetReadDeadline(time.Now().Add(patience))
	var all []byte
	for b := make([]byte, 4096); ; {
		n, err := c.Read(b)
		all = append(all, b[:n]...)
		if bytes.Contains(all, []byte("Permission denied")) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("an action was not refused: %s", all)
		}
	}
}
