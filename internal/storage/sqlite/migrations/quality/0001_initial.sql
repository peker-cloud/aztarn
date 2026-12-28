-- SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
-- SPDX-License-Identifier: AGPL-3.0-or-later

-- quality-YYYY-MM-DD.db: statistics per minute (spec 006 data-model.md). The
-- value is the sum of its rows, corrections included. A name is empty when
-- the scope does not have it.
--
-- The table is in the order in which the views read it: those of all the
-- trunks read their rows and no others.

CREATE TABLE quality_minute (
    row_id      BLOB    NOT NULL CHECK (length(row_id) = 16),
    at          INTEGER NOT NULL,
    scope       TEXT    NOT NULL CHECK (scope IN ('total', 'node', 'trunk', 'node_trunk', 'destination', 'node_destination')),
    node_id     TEXT    NOT NULL,
    trunk       TEXT    NOT NULL,
    destination TEXT    NOT NULL,
    correction  INTEGER NOT NULL CHECK (correction IN (0, 1)),
    "values"    BLOB    NOT NULL,
    PRIMARY KEY (scope, trunk, at, row_id)
) STRICT, WITHOUT ROWID;
