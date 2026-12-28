-- SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
-- SPDX-License-Identifier: AGPL-3.0-or-later

-- links-YYYY-MM-DD.db: the links of the calls of this day with other legs
-- (spec 007 data-model.md Link). The latest row of a pair counts: identifiers
-- grow with time.

CREATE TABLE leg_link (
    id         BLOB    NOT NULL PRIMARY KEY CHECK (length(id) = 16),
    call_uuid  BLOB    NOT NULL CHECK (length(call_uuid) = 16),
    other_uuid BLOB    NOT NULL CHECK (length(other_uuid) = 16 AND other_uuid <> call_uuid),
    other_day  TEXT    NOT NULL CHECK (other_day IS date(other_day)),
    first      INTEGER NOT NULL CHECK (first IN (0, 1)),
    method     TEXT    NOT NULL CHECK (method IN ('header', 'replaces', 'platform', 'external', 'media_fingerprint', 'similarity')),
    kind       TEXT    NOT NULL CHECK (kind IN ('deterministic', 'probable')),
    confidence INTEGER CHECK (confidence BETWEEN 1 AND 99),
    transfer   INTEGER NOT NULL CHECK (transfer IN (0, 1)),
    state      TEXT    NOT NULL CHECK (state IN ('automatic', 'confirmed', 'rejected', 'withdrawn')),
    evidence   TEXT    NOT NULL,
    found_at   INTEGER NOT NULL,
    at         INTEGER NOT NULL,
    by_id      TEXT,
    by_name    TEXT,
    note       TEXT,
    CHECK ((kind = 'probable') = (confidence IS NOT NULL))
) STRICT, WITHOUT ROWID;
CREATE INDEX leg_link_pair ON leg_link (call_uuid, other_uuid, id);
CREATE INDEX leg_link_review ON leg_link (found_at, id) WHERE first AND (kind = 'probable' OR state <> 'automatic');
