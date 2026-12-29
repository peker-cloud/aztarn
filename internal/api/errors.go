// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Error is the structure of every error of the API (FR-013).
type Error struct {
	Error ErrorBody `json:"error"`
}

// ErrorBody says what happened.
type ErrorBody struct {
	Code      string        `json:"code"`       // AZ code; the error reference explains it
	Message   string        `json:"message"`    // in English
	RequestID string        `json:"request_id"` // also in X-Request-Id and in the log
	Details   *ErrorDetails `json:"details,omitempty"`
	Values    []ValueError  `json:"values,omitempty"` // of definitions that are not valid: all that are not accepted
}

// ValueError is a value that is not accepted.
type ValueError struct {
	Path    string `json:"path"`    // such as `rules.media.loss.severity`; empty for the whole document
	Message string `json:"message"` // in English
}

func valueErrors(err error, l i18n.Localizer) (out []ValueError) {
	list, _ := errors.AsType[definitions.Errors](err)
	for i := range list {
		out = append(out, ValueError{list[i].Path, list[i].Localized(l)})
	}
	return out
}

// ErrorDetails point at the part of a query that is not valid.
type ErrorDetails struct {
	Position int      `json:"position"`           // bytes of the text before it, in UTF-8
	Length   int      `json:"length"`             // in bytes
	Accepted []string `json:"accepted,omitempty"` // what would be valid there
}

// statuses of the codes; every other error is one of the server.
var statuses = map[errcode.Code]int{
	errcode.QueryInvalid:        http.StatusBadRequest,
	errcode.QueryUnknownField:   http.StatusBadRequest,
	errcode.QueryFieldNotHere:   http.StatusBadRequest,
	errcode.QueryLimit:          http.StatusBadRequest,
	errcode.SearchRangeInvalid:  http.StatusBadRequest,
	errcode.SearchRangeTooLong:  http.StatusBadRequest,
	errcode.SearchCursorInvalid: http.StatusBadRequest,
	errcode.APIRequestInvalid:   http.StatusBadRequest,
	errcode.APINotEncrypted:     http.StatusBadRequest,
	errcode.DefinitionsInvalid:  http.StatusBadRequest,
	errcode.TooManyLegs:         http.StatusBadRequest,

	errcode.DefinitionsChanged: http.StatusPreconditionFailed,

	errcode.DeepSearchExpression: http.StatusBadRequest,

	errcode.APIUnauthenticated:   http.StatusUnauthorized,
	errcode.APIPermissionMissing: http.StatusForbidden,
	errcode.APINotForNodeTokens:  http.StatusForbidden,
	errcode.APINotFound:          http.StatusNotFound,
	errcode.NotLinked:            http.StatusNotFound,
	errcode.DefinitionNotFound:   http.StatusNotFound,
	errcode.AccountUnknown:       http.StatusNotFound,

	errcode.SignInRefused:     http.StatusUnauthorized,
	errcode.OtherSite:         http.StatusForbidden,
	errcode.NotForMonitoring:  http.StatusForbidden,
	errcode.SessionLimit:      http.StatusServiceUnavailable,
	errcode.PreferenceInvalid: http.StatusBadRequest,

	errcode.DeepSearchDisabled:  http.StatusConflict,
	errcode.SavedSearchChanged:  http.StatusConflict,
	errcode.CollectorTokenLimit: http.StatusConflict,
	errcode.SavedSearchLimit:    http.StatusConflict,
	errcode.DefinitionsLimit:    http.StatusConflict,
	errcode.NoDetailToEvaluate:  http.StatusConflict,
	errcode.NoSuchFinding:       http.StatusConflict,
	errcode.NotAcknowledged:     http.StatusConflict,
	errcode.LinkInProgress:      http.StatusConflict,
	errcode.FewReviewedLinks:    http.StatusConflict,

	errcode.APIRateLimit:        http.StatusTooManyRequests,
	errcode.TooManyPairs:        http.StatusTooManyRequests,
	errcode.APITooManyStreams:   http.StatusTooManyRequests,
	errcode.DeepSearchQueueFull: http.StatusTooManyRequests,

	errcode.SearchBusy:               http.StatusServiceUnavailable,
	errcode.SearchNoProgress:         http.StatusServiceUnavailable,
	errcode.APIStorageNotAvailable:   http.StatusServiceUnavailable,
	errcode.CollectorAuditUnwritable: http.StatusServiceUnavailable,
	errcode.AccessLogUnwritable:      http.StatusServiceUnavailable,
	errcode.DefinitionsUnreadable:    http.StatusServiceUnavailable,

	errcode.AccountRefused:      http.StatusUnauthorized,
	errcode.TokensOnlyMonitor:   http.StatusForbidden,
	errcode.NoMappedGroup:       http.StatusForbidden,
	errcode.NeedsPerson:         http.StatusForbidden,
	errcode.AccountChanged:      http.StatusConflict,
	errcode.SignInOver:          http.StatusConflict,
	errcode.LastAdministrator:   http.StatusConflict,
	errcode.FromProvider:        http.StatusConflict,
	errcode.DisableFirst:        http.StatusConflict,
	errcode.AccountsLimit:       http.StatusConflict,
	errcode.APITokenLimit:       http.StatusConflict,
	errcode.APITokenNoRenewal:   http.StatusConflict,
	errcode.PasswordNotAccepted: http.StatusUnprocessableEntity,
	errcode.FactorCodeWrong:     http.StatusUnprocessableEntity,
	errcode.PermissionWithLimit: http.StatusUnprocessableEntity,
	errcode.BeyondOwnRights:     http.StatusUnprocessableEntity,
	errcode.AccountNameInvalid:  http.StatusUnprocessableEntity,
	errcode.ProviderFailed:      http.StatusBadGateway,
	errcode.SignInBusy:          http.StatusServiceUnavailable,
	errcode.AccountsUnreadable:  http.StatusServiceUnavailable,

	errcode.AlertRuleInvalid:        http.StatusBadRequest,
	errcode.AlertRuleExists:         http.StatusConflict,
	errcode.AlertRuleLimit:          http.StatusConflict,
	errcode.AlertDestinationTenants: http.StatusConflict,
	errcode.AlertNotFound:           http.StatusNotFound,
	errcode.SilenceInvalid:          http.StatusBadRequest,
	errcode.SilenceEnded:            http.StatusConflict,
	errcode.AlertWithoutPreview:     http.StatusUnprocessableEntity,
	errcode.AlertBusy:               http.StatusTooManyRequests,
	errcode.AlertTenantsChange:      http.StatusConflict,
}

// statusError changes the status that the code of an error has.
type statusError struct {
	error
	status int
}

func (e statusError) Unwrap() error { return e.error }

// waitError is a limit that gives way after some time.
type waitError struct {
	error
	wait time.Duration
}

func (e waitError) Unwrap() error { return e.error }

// describe makes the answer of an error. internal is set when its cause
// belongs only in the log.
func describe(err error, requestID string) (status int, body Error, internal bool) {
	l := i18n.For(i18n.Fallback)
	e, status, details, internal := classify(err, l)
	body.Error = ErrorBody{Code: e.Code.ID(), Message: strings.TrimPrefix(e.Localized(l), e.Code.ID()+": "), RequestID: requestID, Details: details, Values: valueErrors(err, l)}
	return status, body, internal
}

// classify returns what of an error can be told, and its status.
func classify(err error, l i18n.Localizer) (e *errcode.Error, status int, details *ErrorDetails, internal bool) {
	if q, ok := errors.AsType[*query.Error](err); ok {
		err = q.Coded(l)
		if q.Length > 0 || q.Position > 0 || len(q.Accepted) > 0 {
			details = &ErrorDetails{Position: q.Position, Length: q.Length, Accepted: q.Accepted}
		}
	}
	e, ok := errors.AsType[*errcode.Error](err)
	if !ok {
		e = errcode.New(errcode.APIInternal)
		for _, known := range []error{storage.ErrUnavailable, storage.ErrTimeout, storage.ErrDayDropped, storage.ErrPaused, context.DeadlineExceeded} {
			if errors.Is(err, known) {
				e = errcode.New(errcode.APIStorageNotAvailable)
			}
		}
	}
	status = statuses[e.Code]
	if status == 0 {
		e, status = errcode.New(errcode.APIInternal), http.StatusInternalServerError
	}
	if s, ok := errors.AsType[statusError](err); ok {
		status = s.status
	}
	internal = status == http.StatusInternalServerError
	if e.Code == errcode.CollectorAuditUnwritable { // its cause can name files
		e, internal = errcode.New(e.Code, "the log of the collector has the cause"), true
	}
	return e, status, details, internal
}

// refusedRequest is what of a request the record and the log of its error
// have.
type refusedRequest struct {
	id, place string
	from      netip.Addr
	client    string
	who       *access.Identity
	object    *accesslog.Object // what of the attempt can be told
}

// refused logs, counts and records an error of a request.
func (s *Server) refused(ctx context.Context, err error, r refusedRequest, l i18n.Localizer) Refusal {
	if cause := context.Cause(ctx); cause != nil && errors.Is(err, context.Canceled) {
		err = cause // 30 s passed
	}
	e, status, details, internal := classify(err, l)
	if internal {
		attrs := []any{"request_id", r.id, "endpoint", r.place, "error", err}
		if p, ok := errors.AsType[*panicError](err); ok {
			attrs = append(attrs, "stack", string(p.stack))
		}
		s.o.Log.Error("a request to the API failed", attrs...)
	}
	if reason := refusal(status, e.Code); reason != "" {
		s.o.Metrics.Counter("collector_api_refused_total", reason).Inc()
	}
	out := Refusal{Status: status, Error: e, Details: details}
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		// It is refused whether or not it can be recorded.
		_ = s.o.AccessLog.Failure(r.from, accesslog.Record{ID: r.id, Who: accesslog.WhoIs(r.who), Client: r.client, Object: r.object, Code: e.Code.ID()})
	case http.StatusServiceUnavailable, http.StatusTooManyRequests:
		out.Wait = 2
		if x, ok := errors.AsType[waitError](err); ok {
			out.Wait = max(int(math.Ceil(x.wait.Seconds())), 1)
		}
	}
	return out
}

// refusals are the reasons of collector_api_refused_total.
func refusal(status int, c errcode.Code) string {
	switch {
	case status == http.StatusRequestEntityTooLarge:
		return "size"
	case c == errcode.APIUnauthenticated || c == errcode.SignInRefused || c == errcode.AccountRefused:
		return "unauthenticated"
	case c == errcode.APIPermissionMissing:
		return "permission"
	case c == errcode.APINotForNodeTokens:
		return "scope"
	case c == errcode.OtherSite:
		return "site"
	case c == errcode.NotForMonitoring:
		return "monitoring"
	case c == errcode.APIRateLimit:
		return "rate"
	case c == errcode.APITooManyStreams:
		return "streams"
	}
	return ""
}
