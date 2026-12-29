// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package places has where a call was, for the packages that must not know
// who asks.
package places

// Places are where a call was, as far as limits are concerned: at most two
// tenants and two trunks, empty when there is none, and the nodes that
// observed it.
type Places struct {
	Tenants, Trunks [2]string
	Nodes           []string
}
