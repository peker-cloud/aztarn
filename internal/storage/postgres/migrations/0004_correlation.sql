-- SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
-- SPDX-License-Identifier: AGPL-3.0-or-later

-- Links between the legs of a call (spec 007 data-model.md Link). A link has
-- two rows, one on the day of each call. The latest row of a pair counts:
-- identifiers grow with time.
CREATE TABLE calls.leg_link (
    id         uuid        NOT NULL,
    call_uuid  uuid        NOT NULL,
    other_uuid uuid        NOT NULL,
    found_at   timestamptz NOT NULL,
    at         timestamptz NOT NULL,
    call_day   date        NOT NULL,
    other_day  date        NOT NULL,
    confidence smallint    CHECK (confidence BETWEEN 1 AND 99),
    first      boolean     NOT NULL,
    transfer   boolean     NOT NULL,
    method     text        NOT NULL CHECK (method IN ('header', 'replaces', 'platform', 'external', 'media_fingerprint', 'similarity')),
    kind       text        NOT NULL CHECK (kind IN ('deterministic', 'probable')),
    state      text        NOT NULL CHECK (state IN ('automatic', 'confirmed', 'rejected', 'withdrawn')),
    evidence   json        NOT NULL,
    by_id      text,
    by_name    text,
    note       text,
    PRIMARY KEY (call_day, id),
    CHECK (call_uuid <> other_uuid),
    CHECK ((kind = 'probable') = (confidence IS NOT NULL))
) PARTITION BY LIST (call_day);
CREATE INDEX leg_link_pair ON calls.leg_link (call_uuid, other_uuid, id);
CREATE INDEX leg_link_review ON calls.leg_link (found_at, id) WHERE first AND (kind = 'probable' OR state <> 'automatic');
COMMENT ON TABLE calls.leg_link IS 'append-only: links between the legs of a call, by the day of each leg';

ALTER TABLE ops.storage_day DROP CONSTRAINT storage_day_type_check;
ALTER TABLE ops.storage_day ADD CONSTRAINT storage_day_type_check
    CHECK (type IN ('call', 'detail', 'minute', 'non_invite', 'non_invite_tx', 'quality_minute', 'finding_ack', 'leg_link'));

-- A call that is stored already can be linked with a new one.
INSERT INTO ops.storage_day (type, day, state, origin, prepared_at)
    SELECT 'leg_link', day, 'prepared', 'live', now() FROM ops.storage_day WHERE type = 'call' AND state <> 'dropped' AND origin = 'live';
DO $$
DECLARE
    d record;
BEGIN
    FOR d IN SELECT day FROM ops.storage_day WHERE type = 'leg_link' AND state <> 'dropped' ORDER BY day LOOP
        EXECUTE format('CREATE TABLE calls.%I PARTITION OF calls.leg_link FOR VALUES IN (%L)'
            ' WITH (autovacuum_vacuum_insert_threshold = -1, toast.autovacuum_vacuum_insert_threshold = -1)',
            'leg_link_' || to_char(d.day, 'YYYYMMDD'), d.day);
    END LOOP;
END
$$;
