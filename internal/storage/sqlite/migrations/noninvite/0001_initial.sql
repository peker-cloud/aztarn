-- SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
-- SPDX-License-Identifier: AGPL-3.0-or-later

-- noninvite-YYYY-MM-DD.db: messages outside calls per minute, node, source address and method.
-- The value of a minute is the sum of its rows, corrections included.

CREATE TABLE non_invite_aggregate (
    row_id      BLOB    NOT NULL PRIMARY KEY CHECK (length(row_id) = 16),
    minute      INTEGER NOT NULL,
    node_id     TEXT    NOT NULL,
    source_addr TEXT    NOT NULL,
    name        TEXT    NOT NULL,
    count       INTEGER NOT NULL CHECK (count >= 0),
    correction  INTEGER NOT NULL CHECK (correction IN (0, 1))
) STRICT, WITHOUT ROWID;
CREATE INDEX non_invite_aggregate_minute ON non_invite_aggregate (minute);
