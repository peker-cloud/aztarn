// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package admin

import (
	"context"
	"time"

	"github.com/peker-cloud/aztarn/internal/alerts/notify"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Commands of the alerts (009 contracts/configuration.md).
const (
	CmdAlertList = "alert_list"
	CmdAlertTest = "alert_test"
)

// AlertsReply answers CmdAlertList.
type AlertsReply struct {
	V           int           `json:"v"`
	EvaluatedAt *time.Time    `json:"evaluated_at"` // null before the first evaluation
	Alerts      []ActiveAlert `json:"alerts"`
	Silences    []Silence     `json:"silences"` // active and planned
}

// ActiveAlert is an alert as a webhook gets it, and its state.
type ActiveAlert struct {
	notify.Item
	State   string `json:"state"`
	Silence string `json:"silence,omitempty"` // ID of the one that covers it
}

// Silence is one with the names of its rules.
type Silence struct {
	ID              string    `json:"id"`
	Rules           []string  `json:"rules,omitempty"`
	Trunks          []string  `json:"trunks,omitempty"`
	Nodes           []string  `json:"nodes,omitempty"`
	Tenants         []string  `json:"tenants,omitempty"`
	Everything      bool      `json:"everything,omitempty"`
	MinimumSeverity string    `json:"minimum_severity,omitempty"`
	StartsAt        time.Time `json:"starts_at"`
	EndsAt          time.Time `json:"ends_at"`
	Reason          string    `json:"reason"`
	By              string    `json:"by"`
}

// AlertTestReply answers CmdAlertTest.
type AlertTestReply struct {
	V           int    `json:"v"`
	Destination string `json:"destination"`
	Delivered   bool   `json:"delivered"`
	Reason      string `json:"reason,omitempty"` // why it was not
	Took        int64  `json:"took_ms"`
}

func (s *Server) alertTest(p Peer, name string) (any, error) {
	if name == "" {
		return nil, errcode.New(errcode.CollectorAdminBadRequest, "it needs the name of a destination")
	}
	ctx, cancel := context.WithTimeout(context.Background(), LongTimeout)
	defer cancel()
	t, err := s.d.TestDestination(ctx, name, func() error {
		return s.d.Audit.Write(Record{At: s.d.Clock.Now(), Actor: p.actor(), Action: ActionDestinationTest, Target: name, Result: ResultOK})
	})
	if err != nil {
		return nil, err
	}
	return AlertTestReply{V: Version, Destination: name, Delivered: t.Delivered, Reason: t.Error, Took: t.Took.Milliseconds()}, nil
}
