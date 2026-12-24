// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"net/http"

	"github.com/peker-cloud/aztarn"
)

func license(q *request) error {
	return q.Send(http.StatusOK, "text/plain; charset=utf-8", aztarn.License)
}
