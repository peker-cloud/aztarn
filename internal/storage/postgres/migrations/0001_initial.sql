-- SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
-- SPDX-License-Identifier: AGPL-3.0-or-later

-- Call data (spec 003 data-model.md, research R-03).
--
-- The comment of every table starts with its class, which decides the
-- rights of the writer and reader roles (rights.go):
--   call data    the writer inserts, the reader selects
--   operational  the writer and the reader select
--   append-only  the writer inserts, the reader selects
-- Rights on single columns are added to the class in rights.go.
--
-- Text has no length limit here: the collector cuts it before, and a value
-- refused by the database would block every record of its batch. An absent
-- value is NULL, never 0 or an empty text.

CREATE SCHEMA calls;
CREATE SCHEMA ops;

CREATE TABLE calls.call (
    call_uuid         uuid        NOT NULL,
    start_at          timestamptz NOT NULL,
    end_at            timestamptz NOT NULL,
    answer_at         timestamptz,
    setup_ms          bigint CHECK (setup_ms >= 0),
    duration_ms       bigint CHECK (duration_ms >= 0),
    rtp_fwd_packets   bigint,
    rtp_fwd_bytes     bigint,
    rtp_fwd_lost      bigint,
    rtp_fwd_jitter_us bigint,
    rtp_rev_packets   bigint,
    rtp_rev_bytes     bigint,
    rtp_rev_lost      bigint,
    rtp_rev_jitter_us bigint,
    correlation_group uuid,
    day               date        NOT NULL,
    final_status      integer CHECK (final_status BETWEEN 100 AND 699),
    release_status    integer,
    q850_cause        integer,
    hops              integer     NOT NULL,
    retransmissions   integer     NOT NULL,
    flows             integer     NOT NULL,
    src_port          integer CHECK (src_port BETWEEN 0 AND 65535),
    dst_port          integer CHECK (dst_port BETWEEN 0 AND 65535),
    mos_x100          integer,
    finding_severity  integer,
    partial           boolean     NOT NULL,
    call_id           text        NOT NULL,
    close_reason      text        NOT NULL,
    outcome           text,
    released_by       text CHECK (released_by IN ('caller', 'callee', 'network')),
    release_reason    text,
    caller            text,
    callee            text,
    caller_digits     text,
    callee_digits     text,
    caller_rev        text,
    callee_rev        text,
    from_uri          text,
    to_uri            text,
    src_ip            inet,
    dst_ip            inet,
    nodes             text[]      NOT NULL,
    user_agents       text[],
    codecs            text[],
    corrections       json,
    overflow          json,
    trunk             text,
    finding_rules     text[],
    analysis_ref      text,
    tenant            text,
    PRIMARY KEY (day, call_uuid)
) PARTITION BY LIST (day);
COMMENT ON TABLE calls.call IS 'call data: one row per closed call';

CREATE INDEX call_start ON calls.call (start_at, call_uuid);
CREATE INDEX call_caller_digits ON calls.call (caller_digits text_pattern_ops);
CREATE INDEX call_callee_digits ON calls.call (callee_digits text_pattern_ops);
CREATE INDEX call_caller_rev ON calls.call (caller_rev text_pattern_ops);
CREATE INDEX call_callee_rev ON calls.call (callee_rev text_pattern_ops);
CREATE INDEX call_call_id ON calls.call (call_id);
CREATE INDEX call_src_ip ON calls.call (src_ip);
CREATE INDEX call_dst_ip ON calls.call (dst_ip);
CREATE INDEX call_final_status ON calls.call (final_status);
CREATE INDEX call_trunk ON calls.call (trunk) WHERE trunk IS NOT NULL;
CREATE INDEX call_tenant ON calls.call (tenant) WHERE tenant IS NOT NULL;

-- Blocks are already compressed: they are stored out of line as they are.
-- A block over the limit is absent.
CREATE TABLE calls.call_detail (
    call_uuid uuid    NOT NULL,
    day       date    NOT NULL,
    schema    integer NOT NULL,
    dict_id   integer NOT NULL,
    block     bytea,
    PRIMARY KEY (day, call_uuid)
) PARTITION BY LIST (day);
ALTER TABLE calls.call_detail ALTER COLUMN block SET STORAGE EXTERNAL;
COMMENT ON TABLE calls.call_detail IS 'call data: messages and measurements of a call, zstd of call.v1.CallDetail';

CREATE TABLE calls.call_addition (
    addition_uuid uuid    NOT NULL,
    call_uuid     uuid    NOT NULL,
    day           date    NOT NULL,
    schema        integer NOT NULL,
    dict_id       integer NOT NULL,
    block         bytea,
    PRIMARY KEY (day, addition_uuid)
) PARTITION BY LIST (day);
ALTER TABLE calls.call_addition ALTER COLUMN block SET STORAGE EXTERNAL;
CREATE INDEX call_addition_call ON calls.call_addition (call_uuid);
COMMENT ON TABLE calls.call_addition IS 'call data: messages that arrived after a call was stored, zstd of call.v1.LateAddition';

-- The value of a minute is the sum of its rows, corrections included.
CREATE TABLE calls.minute_aggregate (
    row_id      uuid        NOT NULL,
    minute      timestamptz NOT NULL,
    count       bigint      NOT NULL CHECK (count >= 0),
    day         date        NOT NULL,
    correction  boolean     NOT NULL,
    node_id     text        NOT NULL,
    source_addr text        NOT NULL,
    name        text        NOT NULL,
    PRIMARY KEY (day, row_id)
) PARTITION BY LIST (day);
CREATE INDEX minute_aggregate_minute ON calls.minute_aggregate (minute);
COMMENT ON TABLE calls.minute_aggregate IS 'call data: closed calls per minute, node, source address and outcome';

CREATE TABLE calls.non_invite_aggregate (
    row_id      uuid        NOT NULL,
    minute      timestamptz NOT NULL,
    count       bigint      NOT NULL CHECK (count >= 0),
    day         date        NOT NULL,
    correction  boolean     NOT NULL,
    node_id     text        NOT NULL,
    source_addr text        NOT NULL,
    name        text        NOT NULL,
    PRIMARY KEY (day, row_id)
) PARTITION BY LIST (day);
CREATE INDEX non_invite_aggregate_minute ON calls.non_invite_aggregate (minute);
COMMENT ON TABLE calls.non_invite_aggregate IS 'call data: messages outside calls per minute, node, source address and method';

CREATE TABLE calls.non_invite_tx (
    tx_uuid      uuid        NOT NULL,
    start_at     timestamptz NOT NULL,
    end_at       timestamptz,
    day          date        NOT NULL,
    final_status integer,
    src_port     integer     NOT NULL CHECK (src_port BETWEEN 0 AND 65535),
    dst_port     integer     NOT NULL CHECK (dst_port BETWEEN 0 AND 65535),
    messages     integer     NOT NULL,
    dict_id      integer     NOT NULL,
    src_ip       inet        NOT NULL,
    dst_ip       inet        NOT NULL,
    node_id      text        NOT NULL,
    method       text        NOT NULL,
    from_uri     text,
    to_uri       text,
    block        bytea,
    PRIMARY KEY (day, tx_uuid)
) PARTITION BY LIST (day);
ALTER TABLE calls.non_invite_tx ALTER COLUMN block SET STORAGE EXTERNAL;
CREATE INDEX non_invite_tx_start ON calls.non_invite_tx (start_at);
CREATE INDEX non_invite_tx_src_ip ON calls.non_invite_tx (src_ip);
COMMENT ON TABLE calls.non_invite_tx IS 'call data: transactions outside calls, stored in full';

CREATE TABLE ops.schema_version (
    version        integer     PRIMARY KEY,
    name           text        NOT NULL,
    applied_at     timestamptz NOT NULL DEFAULT now(),
    binary_version text        NOT NULL
);
COMMENT ON TABLE ops.schema_version IS 'operational: applied migrations';

CREATE TABLE ops.storage_day (
    type             text        NOT NULL CHECK (type IN ('call', 'detail', 'minute', 'non_invite', 'non_invite_tx')),
    day              date        NOT NULL,
    state            text        NOT NULL CHECK (state IN ('prepared', 'frozen', 'archived', 'dropped')),
    origin           text        NOT NULL CHECK (origin IN ('live', 'rehydrated')),
    min_start        timestamptz,
    max_start        timestamptz,
    rows             bigint,
    bytes            bigint,
    prepared_at      timestamptz,
    frozen_at        timestamptz,
    archived_at      timestamptz,
    dropped_at       timestamptz,
    archive_checksum bytea CHECK (octet_length(archive_checksum) = 32),
    expires_at       timestamptz,
    drop_reason      text CHECK (drop_reason IN ('retention', 'early', 'expired_rehydration')),
    PRIMARY KEY (type, day)
) WITH (fillfactor = 70);
COMMENT ON TABLE ops.storage_day IS 'operational: state of each data type and day';

CREATE TABLE ops.storage_job (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    kind       text        NOT NULL CHECK (kind IN ('migrate', 'prepare', 'drop', 'freeze', 'archive', 'rehydrate', 'backup', 'restore')),
    type       text,
    day        date,
    started_at timestamptz NOT NULL,
    ended_at   timestamptz,
    result     text CHECK (result IN ('ok', 'failed')),
    code       text,
    rows       bigint,
    bytes      bigint
);
COMMENT ON TABLE ops.storage_job IS 'operational: history of maintenance steps';
