// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package audit reads the administrative and the access record as one list,
// verifies and exports them, and sends copies to syslog (spec 008 R-10). The
// records are written where they were: collector/admin and accesslog.
package audit
