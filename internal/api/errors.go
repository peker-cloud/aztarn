// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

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

	errcode.DeepSearchExpression: http.StatusBadRequest,

	errcode.APIUnauthenticated:   http.StatusUnauthorized,
	errcode.APIPermissionMissing: http.StatusForbidden,
	errcode.APINotForNodeTokens:  http.StatusForbidden,
	errcode.APINotFound:          http.StatusNotFound,

	errcode.DeepSearchDisabled:  http.StatusConflict,
	errcode.SavedSearchChanged:  http.StatusConflict,
	errcode.CollectorTokenLimit: http.StatusConflict,
	errcode.SavedSearchLimit:    http.StatusConflict,

	errcode.APIRateLimit:        http.StatusTooManyRequests,
	errcode.APITooManyStreams:   http.StatusTooManyRequests,
	errcode.DeepSearchQueueFull: http.StatusTooManyRequests,

	errcode.SearchBusy:               http.StatusServiceUnavailable,
	errcode.SearchNoProgress:         http.StatusServiceUnavailable,
	errcode.APIStorageNotAvailable:   http.StatusServiceUnavailable,
	errcode.CollectorAuditUnwritable: http.StatusServiceUnavailable,
	errcode.AccessLogUnwritable:      http.StatusServiceUnavailable,
}

// statusError changes the status that the code of an error has.
type statusError struct {
	error
	status int
}

func (e statusError) Unwrap() error { return e.error }

// describe makes the answer of an error. internal is set when its cause
// belongs only in the log.
func describe(err error, requestID string) (status int, body Error, internal bool) {
	body.Error.RequestID = requestID
	if q, ok := errors.AsType[*query.Error](err); ok {
		err = q.Coded(i18n.For(i18n.Fallback))
		if q.Length > 0 || q.Position > 0 || len(q.Accepted) > 0 {
			body.Error.Details = &ErrorDetails{Position: q.Position, Length: q.Length, Accepted: q.Accepted}
		}
	}
	e, ok := errors.AsType[*errcode.Error](err)
	if !ok {
		e = errcode.New(errcode.APIInternal)
		for _, known := range []error{storage.ErrUnavailable, storage.ErrTimeout, storage.ErrDayDropped, context.DeadlineExceeded} {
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
	body.Error.Code = e.Code.ID()
	body.Error.Message = strings.TrimPrefix(e.Localized(i18n.For(i18n.Fallback)), body.Error.Code+": ")
	return status, body, internal
}

// refusals are the reasons of collector_api_refused_total.
func refusal(status int, c errcode.Code) string {
	switch {
	case status == http.StatusRequestEntityTooLarge:
		return "size"
	case c == errcode.APIUnauthenticated:
		return "unauthenticated"
	case c == errcode.APIPermissionMissing:
		return "permission"
	case c == errcode.APINotForNodeTokens:
		return "scope"
	case c == errcode.APIRateLimit:
		return "rate"
	case c == errcode.APITooManyStreams:
		return "streams"
	}
	return ""
}
