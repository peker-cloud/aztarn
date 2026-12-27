// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Transaction is a request outside calls with its answers.
type Transaction struct {
	TransactionUUID string     `json:"transaction_uuid"` // identifies it in Aztarn
	Method          string     `json:"method"`
	StartAt         time.Time  `json:"start_at"`
	EndAt           *time.Time `json:"end_at"` // null without a final response
	Node            string     `json:"node"`   // the node that observed it
	FinalStatus     *int       `json:"final_status"`
	FromURI         *string    `json:"from_uri"`
	ToURI           *string    `json:"to_uri"`
	Src             *string    `json:"src"`      // address:port of the requester
	Dst             *string    `json:"dst"`      // address:port
	Messages        int        `json:"messages"` // how many messages
}

// Transactions is the answer of GET /transactions.
type Transactions struct {
	Transactions []Transaction `json:"transactions"`
	PageInfo
}

// TransactionDetail is the answer of GET /transactions/{uuid}.
type TransactionDetail struct {
	TransactionHead
	Messages []Message `json:"messages"` // in causal order
}

// TransactionHead is a TransactionDetail without its messages.
type TransactionHead struct {
	Transaction Transaction  `json:"transaction"`
	DetailState string       `json:"detail_state"` // `found`, `detail_expired`, `detail_unreadable` or `detail_too_large`
	RawWithheld *string      `json:"raw_withheld"` // why there is no captured text: `permission` or `request`
	Corrections []Correction `json:"corrections"`
}

func transactionEndpoints(o *Options) []endpoint {
	view := access.Rule{Permission: access.ViewCalls}
	return []endpoint{
		{
			method: http.MethodGet, path: "/transactions", doc: "Searches the traffic outside calls that is stored in full, the newest first.", rule: view,
			params: searchParams(), answer: Transactions{}, records: []accesslog.Action{accesslog.TransactionsSearch},
			serve: func(c *call) error {
				r, err := c.searchRequest()
				if err != nil {
					return err
				}
				out, err := c.SearchTransactions(r)
				if err != nil {
					return err
				}
				return c.answer(http.StatusOK, out)
			},
		},
		{
			method: http.MethodGet, path: "/transactions/{uuid}", doc: "One request outside calls with its messages.", rule: view,
			params: rawParam, answer: TransactionDetail{}, records: []accesslog.Action{accesslog.CallReadRaw},
			serve: func(c *call) error {
				raw, err := c.flag("raw", true)
				if err != nil {
					return err
				}
				id, withheld, err := c.opening(c.vars["uuid"], raw)
				if err != nil {
					return err
				}
				if o.Transactions == nil {
					return errcode.New(errcode.APIStorageNotAvailable)
				}
				t, err := o.Transactions.ReadTransaction(c.ctx, id, c.scope)
				if err != nil {
					return err
				}
				if t.State == storage.StateNotFound {
					return errcode.New(errcode.APINotFound)
				}
				head := TransactionHead{Transaction: transaction(&t.Row), DetailState: string(t.State), RawWithheld: withheld, Corrections: corrections(t.Detail.GetCorrections())}
				read := reading(always)
				if withheld != nil {
					read = nil
				}
				messages, _, err := c.messages(t.Detail, nil, read, &accesslog.Object{Transaction: id.String()})
				if err != nil {
					return err
				}
				return stream(c, &head, "messages", messages)
			},
		},
	}
}

func transaction(r *storage.TransactionRow) Transaction {
	t := Transaction{
		TransactionUUID: r.UUID.String(), Method: r.Method, StartAt: r.StartAt.UTC(), Node: r.Node, FinalStatus: r.FinalStatus,
		FromURI: r.FromURI, ToURI: r.ToURI, Src: address(r.Src), Dst: address(r.Dst), Messages: r.Messages,
	}
	if r.EndAt != nil {
		t.EndAt = new(r.EndAt.UTC())
	}
	return t
}
