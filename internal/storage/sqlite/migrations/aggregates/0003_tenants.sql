-- SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
-- SPDX-License-Identifier: AGPL-3.0-or-later

-- Statistics and counts by tenant (spec 008 data-model.md). tenants and trunks
-- are those of the calls that a row counts, as lists; null when they have
-- none. Each different set has its own row.

ALTER TABLE minute_aggregate ADD COLUMN tenants TEXT;
ALTER TABLE minute_aggregate ADD COLUMN trunks TEXT;

-- Empty in the rows that count the calls of everybody. In the others the scope
-- is total, node, trunk or destination, of the calls of that tenant.
ALTER TABLE quality_quarter ADD COLUMN tenant TEXT NOT NULL DEFAULT '';

-- Only in new files. There the rows of a tenant are in a place of their own, so
-- that who reads those of everybody does not go through them. An older file
-- has hardly any row of a tenant, and to put it in another order would write
-- all of it again.
DROP TABLE quality_quarter;
CREATE TABLE quality_quarter (
    row_id      BLOB    NOT NULL CHECK (length(row_id) = 16),
    at          INTEGER NOT NULL,
    scope       TEXT    NOT NULL CHECK (scope IN ('total', 'node', 'trunk', 'node_trunk', 'destination', 'node_destination')),
    node_id     TEXT    NOT NULL,
    trunk       TEXT    NOT NULL,
    destination TEXT    NOT NULL,
    correction  INTEGER NOT NULL CHECK (correction IN (0, 1)),
    "values"    BLOB    NOT NULL,
    tenant      TEXT    NOT NULL DEFAULT '',
    PRIMARY KEY (tenant, scope, trunk, at, row_id)
) STRICT, WITHOUT ROWID;
