// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build storage && !integration

package collector

import "testing"

// Requirements: 007/FR-001, 007/FR-009, 007/FR-016
func TestCorrelationPostgres(t *testing.T) { checkCorrelation(t, postgresDB(t)) }

// Requirements: 007/FR-009
func TestCorrelationWithoutStoragePostgres(t *testing.T) {
	checkCorrelationWithoutStorage(t, postgresDB(t))
}

// Requirements: 007/FR-010, 007/FR-018, 007/FR-020
func TestLinksChangeNothingPostgres(t *testing.T) { checkLinksChangeNothing(t, postgresDB) }

// Requirements: 007/FR-014
func TestSharedValueIsWithdrawnPostgres(t *testing.T) { checkSharedValue(t, postgresDB(t)) }

// Requirements: 007/FR-008, 007/FR-009, 007/FR-018
func TestPlatformPostgres(t *testing.T) { checkPlatform(t, postgresDB(t)) }

// Requirements: 007/FR-017, 007/FR-030
func TestPairsPostgres(t *testing.T) { checkPairs(t, postgresDB(t)) }

// Requirements: 007/FR-006, 007/FR-012
func TestReviewPostgres(t *testing.T) { checkReview(t, postgresDB(t)) }
