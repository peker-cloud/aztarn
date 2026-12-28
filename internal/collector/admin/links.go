// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package admin

import (
	"errors"

	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// RecordReview writes the audit record of a review of a link, before it is
// done. With failed it says that it was not done after all.
func (s *Server) RecordReview(by state.Actor, l *correlation.Link, before correlation.State, failed error) error {
	r := Record{
		At: s.d.Clock.Now(), Actor: by, Action: ActionLinkReview, Target: l.A.ID.String() + " " + l.B.ID.String(), Result: ResultOK,
		Changes: []string{"state: " + string(before) + " -> " + string(l.State)},
	}
	if l.Review != nil && l.Review.Note != "" {
		r.Changes = append(r.Changes, "note: "+l.Review.Note)
	}
	if failed != nil {
		r.Result, r.Code = ResultRefused, errcode.APIStorageNotAvailable.ID()
		if e, ok := errors.AsType[*errcode.Error](failed); ok {
			r.Code = e.Code.ID()
		}
	}
	return s.d.Audit.Write(r)
}
