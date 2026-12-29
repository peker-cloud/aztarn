// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build storage && !integration

package collector

import "testing"

// Requirements: 008/FR-009, 008/FR-021
func TestTotalsOfATenantPostgres(t *testing.T) { checkTenants(t, postgresDB(t)) }
