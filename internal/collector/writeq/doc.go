// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package writeq is the bounded write queue in front of the CallSink
// interface, with batching, retries and the in-memory sinks (spec 002
// contracts/call-sink.md).
package writeq
