// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/alerts/notify"
)

// Headers of a request (contracts/notifications.md).
const (
	HeaderID        = "Aztarn-Notification-Id"
	HeaderTime      = "Aztarn-Timestamp"
	HeaderSignature = "Aztarn-Signature"
)

// Options of a webhook.
type Options struct {
	URL     string
	Secrets []string       // that sign: the present one and, while it changes, the previous
	Roots   *x509.CertPool // nil: those of the system
	Texts   *notify.Texts
	Public  string // address of the installation; empty: no links
	Now     func() time.Time
}

// Sender implements notify.Sender.
type Sender struct {
	o      Options
	client *http.Client
}

// New returns a webhook.
func New(o Options) *Sender { return &Sender{o: o, client: notify.Client(o.Roots)} }

// TakesReminders implements notify.Reminded.
func (s *Sender) TakesReminders() {}

// Close implements notify.Sender.
func (s *Sender) Close() { s.client.CloseIdleConnections() }

// Sign returns the value of HeaderSignature.
func Sign(secrets []string, stamp string, body []byte) string {
	var out []string
	for _, secret := range secrets {
		h := hmac.New(sha256.New, []byte(secret))
		h.Write([]byte(stamp + "."))
		h.Write(body)
		out = append(out, "v1="+hex.EncodeToString(h.Sum(nil)))
	}
	return strings.Join(out, ",")
}

// Send implements notify.Sender.
func (s *Sender) Send(ctx context.Context, m *notify.Message) error {
	doc := notify.Document{Format: notify.Format, ID: m.ID, Kind: m.Kind, Alerts: []notify.Item{}}
	if s.o.Public != "" {
		doc.Installation = &s.o.Public
	}
	for i := range m.Notices {
		n := &m.Notices[i]
		doc.Alerts = append(doc.Alerts, notify.ItemOf(&n.Alert, n.Change, n.Event, s.o.Texts, s.o.Public))
	}
	body, err := json.Marshal(&doc)
	if err != nil {
		return notify.Refusal{Text: err.Error()}
	}
	stamp := strconv.FormatInt(s.o.Now().Unix(), 10)
	return notify.Post(ctx, s.client, s.o.URL, http.Header{HeaderID: {m.ID}, HeaderTime: {stamp}, HeaderSignature: {Sign(s.o.Secrets, stamp, body)}}, body)
}
