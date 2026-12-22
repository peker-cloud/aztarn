// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package agentsrv serves the collector side of the agent protocol: the TLS
// listener with ALPN routing, enrollment, sessions, acknowledgments and
// clock replies (spec 002 contracts/collector-session.md).
package agentsrv
