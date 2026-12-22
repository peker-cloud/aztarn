-- SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
-- SPDX-License-Identifier: AGPL-3.0-or-later

-- ops.db: the state of the days, the history of maintenance and the batch
-- journal (spec 003 data-model.md, research R-13). Times are microseconds
-- since 1970 in UTC, days are YYYY-MM-DD, an unknown value is NULL.

CREATE TABLE schema_version (
    version        INTEGER PRIMARY KEY,
    name           TEXT    NOT NULL,
    applied_at     INTEGER NOT NULL,
    binary_version TEXT    NOT NULL
) STRICT;

-- min_start and max_start are the smallest and largest start of a call, or
-- minute of an aggregate, in the file: they tell which files a read needs.
CREATE TABLE storage_day (
    type             TEXT NOT NULL CHECK (type IN ('call', 'detail', 'minute', 'non_invite', 'non_invite_tx')),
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
    PRIMARY KEY (type, day)
) STRICT, WITHOUT ROWID;

CREATE TABLE storage_job (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    kind       TEXT NOT NULL CHECK (kind IN ('migrate', 'prepare', 'drop', 'freeze', 'archive', 'rehydrate', 'backup', 'restore')),
    type       TEXT,
    day        TEXT,
    started_at INTEGER NOT NULL,
    ended_at   INTEGER,
    result     TEXT CHECK (result IN ('ok', 'failed')),
    code       TEXT,
    rows       INTEGER,
    bytes      INTEGER
) STRICT;

-- The batch that is being applied to the day files (journal.go). It is empty
-- between batches.
CREATE TABLE batch_journal (
    id     INTEGER PRIMARY KEY,
    format INTEGER NOT NULL,
    data   BLOB    NOT NULL
) STRICT;
