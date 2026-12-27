-- SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
-- SPDX-License-Identifier: AGPL-3.0-or-later

-- acknowledgements-YYYY-MM-DD.db: who acknowledged a finding of a call of
-- this day, or took it back (spec 006 data-model.md). The latest row of a
-- call and rule counts: identifiers grow with time.

CREATE TABLE finding_ack (
    id        BLOB    NOT NULL PRIMARY KEY CHECK (length(id) = 16),
    call_uuid BLOB    NOT NULL CHECK (length(call_uuid) = 16),
    rule      TEXT    NOT NULL,
    state     TEXT    NOT NULL CHECK (state IN ('acknowledged', 'pending')),
    by_id     TEXT    NOT NULL,
    by_name   TEXT    NOT NULL,
    at        INTEGER NOT NULL,
    note      TEXT
) STRICT, WITHOUT ROWID;
CREATE INDEX finding_ack_call ON finding_ack (call_uuid, rule, id);
