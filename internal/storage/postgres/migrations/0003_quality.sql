-- SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
-- SPDX-License-Identifier: AGPL-3.0-or-later

-- Findings, statistics and acknowledgements (spec 006 data-model.md).
--
-- The new columns of a call have no check: to verify it would read every
-- stored day. finding_severity is 1 (info) to 4 (critical).
ALTER TABLE calls.call
    ADD COLUMN mos_estimated boolean,
    ADD COLUMN trunk_out     text,
    ADD COLUMN media_class   text,
    ADD COLUMN count_node    text,
    ADD COLUMN destination   text,
    ADD COLUMN findings      json;

-- ONLY: the days that are stored have no value in these columns, and to
-- index them would read them whole. A day that is created later has the
-- index.
CREATE INDEX call_trunk_out ON ONLY calls.call (trunk_out) WHERE trunk_out IS NOT NULL;
CREATE INDEX call_finding ON ONLY calls.call (start_at, call_uuid) WHERE finding_severity IS NOT NULL;

-- The value of a minute is the sum of its rows, corrections included. A name
-- is empty when the scope does not have it.
CREATE TABLE calls.quality_minute (
    row_id      uuid        NOT NULL,
    at          timestamptz NOT NULL,
    day         date        NOT NULL,
    correction  boolean     NOT NULL,
    scope       text        NOT NULL CHECK (scope IN ('total', 'node', 'trunk', 'node_trunk', 'destination', 'node_destination')),
    node_id     text        NOT NULL,
    trunk       text        NOT NULL,
    destination text        NOT NULL,
    "values"    bytea       NOT NULL,
    PRIMARY KEY (day, row_id)
) PARTITION BY LIST (day);
CREATE INDEX quality_minute_scope ON calls.quality_minute (scope, trunk, at);
COMMENT ON TABLE calls.quality_minute IS 'call data: statistics of calls per minute';

CREATE TABLE calls.quality_quarter (
    row_id      uuid        NOT NULL,
    at          timestamptz NOT NULL,
    day         date        NOT NULL,
    correction  boolean     NOT NULL,
    scope       text        NOT NULL CHECK (scope IN ('total', 'node', 'trunk', 'node_trunk', 'destination', 'node_destination')),
    node_id     text        NOT NULL,
    trunk       text        NOT NULL,
    destination text        NOT NULL,
    "values"    bytea       NOT NULL,
    PRIMARY KEY (day, row_id)
) PARTITION BY LIST (day);
CREATE INDEX quality_quarter_scope ON calls.quality_quarter (scope, trunk, at);
COMMENT ON TABLE calls.quality_quarter IS 'call data: statistics of calls per quarter of an hour';

-- The latest row of a call and rule counts: identifiers grow with time.
CREATE TABLE calls.finding_ack (
    id        uuid        NOT NULL,
    call_uuid uuid        NOT NULL,
    at        timestamptz NOT NULL,
    call_day  date        NOT NULL,
    rule      text        NOT NULL,
    state     text        NOT NULL CHECK (state IN ('acknowledged', 'pending')),
    by_id     text        NOT NULL,
    by_name   text        NOT NULL,
    note      text,
    PRIMARY KEY (call_day, id)
) PARTITION BY LIST (call_day);
CREATE INDEX finding_ack_call ON calls.finding_ack (call_uuid, rule, id);
COMMENT ON TABLE calls.finding_ack IS 'append-only: acknowledged findings, by the day of their call';

ALTER TABLE ops.storage_day DROP CONSTRAINT storage_day_type_check;
ALTER TABLE ops.storage_day ADD CONSTRAINT storage_day_type_check
    CHECK (type IN ('call', 'detail', 'minute', 'non_invite', 'non_invite_tx', 'quality_minute', 'finding_ack'));

-- Days that are stored already: the quarters are kept with the minutes, and
-- the findings of a call can be acknowledged while the call is stored.
INSERT INTO ops.storage_day (type, day, state, origin, prepared_at)
    SELECT 'finding_ack', day, 'prepared', 'live', now() FROM ops.storage_day WHERE type = 'call' AND state <> 'dropped' AND origin = 'live';
DO $$
DECLARE
    d record;
BEGIN
    FOR d IN
        SELECT CASE type WHEN 'minute' THEN 'quality_quarter' ELSE type END AS name, day
        FROM ops.storage_day WHERE type IN ('minute', 'finding_ack') AND state <> 'dropped' ORDER BY day, type
    LOOP
        EXECUTE format('CREATE TABLE calls.%I PARTITION OF calls.%I FOR VALUES IN (%L)'
            ' WITH (autovacuum_vacuum_insert_threshold = -1, toast.autovacuum_vacuum_insert_threshold = -1)',
            d.name || '_' || to_char(d.day, 'YYYYMMDD'), d.name, d.day);
    END LOOP;
END
$$;
