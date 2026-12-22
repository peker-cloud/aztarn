// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"context"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/config"
	"github.com/peker-cloud/aztarn/internal/agent/enroll"
	"github.com/peker-cloud/aztarn/internal/agent/transport"
	"github.com/peker-cloud/aztarn/internal/cli"
)

func init() { cli.AgentEnroll = enrollCmd }

func enrollClient() *enroll.Client {
	host, _ := os.Hostname()
	return &enroll.Client{Hostname: host, AgentVersion: cli.Version()}
}

// enrollCmd is `aztarn agent enroll`: one attempt, exit 4 on failure.
func enrollCmd(ctx context.Context, env *cli.Env, cfg *config.Config, collector, token string) int {
	tok, err := enroll.DecodeToken(strings.TrimSpace(token))
	if err != nil {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.agent.enroll.bad_token"))
		return cli.AgentExitEnroll
	}
	cr, err := enrollClient().Enroll(ctx, collector, tok)
	if err == nil {
		err = enroll.Write(cfg.Identity.Dir, cr)
	}
	if err == nil {
		err = chownIdentity(cfg.Identity.Dir, cfg.Run.User)
	}
	if err != nil {
		return cli.Fail(env, err, cli.AgentExitEnroll)
	}
	fmt.Fprintln(env.Stdout, env.Loc.T("cli.agent.enrolled", cr.NodeID, cfg.Identity.Dir))
	return cli.ExitOK
}

// EnrollUntilDone enrolls with enrollment.token when identity.dir holds
// no identity, retrying with the connection backoff, and no faster than
// once a minute after a token error (R-12). It returns nil when an
// identity exists.
func EnrollUntilDone(ctx context.Context, cfg *config.Config, log *slog.Logger, c *enroll.Client) error {
	if enroll.Exists(cfg.Identity.Dir) || cfg.Enrollment.Token == "" {
		return nil
	}
	tok, err := enroll.DecodeToken(strings.TrimSpace(cfg.Enrollment.Token))
	if err != nil {
		return err
	}
	addr := tok.Address
	if addr == "" && len(cfg.Collector.Addresses) > 0 {
		addr = cfg.Collector.Addresses[0]
	}
	backoff := time.Duration(0)
	for {
		cr, err := c.Enroll(ctx, addr, tok)
		if err == nil {
			if err = enroll.Write(cfg.Identity.Dir, cr); err == nil {
				err = chownIdentity(cfg.Identity.Dir, cfg.Run.User)
			}
			if err == nil {
				log.Info("enrolled", "node_id", cr.NodeID)
				return nil
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		backoff = transport.NextBackoff(backoff)
		wait := enroll.RetryAfter(err, transport.Jitter(backoff, rand.Float64()))
		log.Error("enrollment", "error", err, "retry_in", wait.String())
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}
