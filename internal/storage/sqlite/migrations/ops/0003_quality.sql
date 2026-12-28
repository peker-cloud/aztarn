-- SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
-- SPDX-License-Identifier: AGPL-3.0-or-later

-- Two more types of day (spec 006 data-model.md). SQLite cannot change a
-- check, so the table is written again.

CREATE TABLE storage_day_new (
    type             TEXT NOT NULL CHECK (type IN ('call', 'detail', 'minute', 'non_invite', 'non_invite_tx', 'quality_minute', 'finding_ack')),
    day              TEXT NOT NULL CHECK (day IS date(day)),
    state            TEXT NOT NULL CHECK (state IN ('prepared', 'frozen', 'archived', 'dropped')),
    origin           TEXT NOT NULL CHECK (origin IN ('live', 'rehydrated')),
    min_start        INTEGER,
    max_start        INTEGER,
    rows             INTEGER,
    bytes            INTEGER,
    prepared_at      INTEGER,
    frozen_at        INTEGER,
    archived_at      INTEGER,
    dropped_at       INTEGER,
    archive_checksum BLOB CHECK (length(archive_checksum) = 32),
    expires_at       INTEGER,
    drop_reason      TEXT CHECK (drop_reason IN ('retention', 'early', 'expired_rehydration')),
    archive_entry    TEXT,
    PRIMARY KEY (type, day)
) STRICT, WITHOUT ROWID;
INSERT INTO storage_day_new (type, day, state, origin, min_start, max_start, rows, bytes, prepared_at, frozen_at, archived_at, dropped_at, archive_checksum, expires_at, drop_reason, archive_entry)
    SELECT type, day, state, origin, min_start, max_start, rows, bytes, prepared_at, frozen_at, archived_at, dropped_at, archive_checksum, expires_at, drop_reason, archive_entry FROM storage_day;
DROP TABLE storage_day;
ALTER TABLE storage_day_new RENAME TO storage_day;

-- The findings of a call can be acknowledged while the call is stored.
INSERT INTO storage_day (type, day, state, origin, prepared_at)
    SELECT 'finding_ack', day, 'prepared', 'live', CAST(unixepoch('subsec') * 1000000 AS INTEGER) FROM storage_day WHERE type = 'call' AND state <> 'dropped' AND origin = 'live';
