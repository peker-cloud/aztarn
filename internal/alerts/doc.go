// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package alerts decides what is true: it keeps windows of the calls that end,
// start and are in progress, evaluates the rules of the definitions over them,
// and keeps alerts, silences and history (spec 009). It does not know who is
// told: that is notify.
package alerts
