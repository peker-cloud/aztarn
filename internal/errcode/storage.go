// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package errcode

// Codes of specification 003, storage (AZ-1200–1299,
// specs/003-storage-retention-archive/contracts/cli.md).
var (
	// Start
	StorageUnreachable       = Register(3, 1201)
	StorageSchemaNewer       = Register(3, 1202)
	StorageMigrationsPending = Register(3, 1203)
	StorageOtherWriter       = Register(3, 1204)
	StorageRoleRights        = Register(3, 1205)
	StorageMigrationFailed   = Register(3, 1206)

	// Events
	StoragePaused             = Register(3, 1210)
	StorageDaysNotPrepared    = Register(3, 1211)
	StorageStepFailed         = Register(3, 1212)
	StorageArchiveFailed      = Register(3, 1213)
	StorageEarlyDrop          = Register(3, 1214)
	StorageDropUnarchived     = Register(3, 1215)
	StorageMaintenanceOverdue = Register(3, 1216)

	// Reading and rehydration
	StorageDetailUnreadable = Register(3, 1220)
	StorageNotArchived      = Register(3, 1230)
	StorageArchiveMismatch  = Register(3, 1231)
	StorageNoSpace          = Register(3, 1232)

	// Backup and restore
	StorageBackupIncomplete = Register(3, 1240)
	StorageTargetNotEmpty   = Register(3, 1241)
	StorageBackupDamaged    = Register(3, 1242)
	StorageBackupNewer      = Register(3, 1243)
)
