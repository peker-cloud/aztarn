-- SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
-- SPDX-License-Identifier: AGPL-3.0-or-later

-- calls-YYYY-MM-DD.db: one row per closed call (spec 003 data-model.md).
--
-- The day is the name of the file. Times are microseconds since 1970 in
-- UTC, addresses are text, lists are JSON, an unknown value is NULL, never 0
-- or an empty text. Text has no length limit here: the collector cuts it
-- before, and a refused value would block every record of its batch.

CREATE TABLE call (
    call_uuid         BLOB    NOT NULL PRIMARY KEY CHECK (length(call_uuid) = 16),
    start_at          INTEGER NOT NULL,
    end_at            INTEGER NOT NULL,
    answer_at         INTEGER,
    setup_ms          INTEGER CHECK (setup_ms >= 0),
    duration_ms       INTEGER CHECK (duration_ms >= 0),
    partial           INTEGER NOT NULL CHECK (partial IN (0, 1)),
    call_id           TEXT    NOT NULL,
    close_reason      TEXT    NOT NULL,
    outcome           TEXT,
    final_status      INTEGER CHECK (final_status BETWEEN 100 AND 699),
    released_by       TEXT    CHECK (released_by IN ('caller', 'callee', 'network')),
    release_status    INTEGER,
    q850_cause        INTEGER,
    release_reason    TEXT,
    caller            TEXT,
    callee            TEXT,
    caller_digits     TEXT,
    callee_digits     TEXT,
    caller_rev        TEXT,
    callee_rev        TEXT,
    from_uri          TEXT,
    to_uri            TEXT,
    src_ip            TEXT,
    src_port          INTEGER CHECK (src_port BETWEEN 0 AND 65535),
    dst_ip            TEXT,
    dst_port          INTEGER CHECK (dst_port BETWEEN 0 AND 65535),
    nodes             TEXT    NOT NULL,
    user_agents       TEXT,
    codecs            TEXT,
    rtp_fwd_packets   INTEGER,
    rtp_fwd_bytes     INTEGER,
    rtp_fwd_lost      INTEGER,
    rtp_fwd_jitter_us INTEGER,
    rtp_rev_packets   INTEGER,
    rtp_rev_bytes     INTEGER,
    rtp_rev_lost      INTEGER,
    rtp_rev_jitter_us INTEGER,
    hops              INTEGER NOT NULL,
    retransmissions   INTEGER NOT NULL,
    flows             INTEGER NOT NULL,
    corrections       TEXT,
    overflow          TEXT,
    trunk             TEXT,
    mos_x100          INTEGER,
    finding_rules     TEXT,
    finding_severity  INTEGER,
    analysis_ref      TEXT,
    correlation_group BLOB    CHECK (length(correlation_group) = 16),
    tenant            TEXT
) STRICT;

CREATE INDEX call_start ON call (start_at, call_uuid);
CREATE INDEX call_caller_digits ON call (caller_digits);
CREATE INDEX call_callee_digits ON call (callee_digits);
CREATE INDEX call_caller_rev ON call (caller_rev);
CREATE INDEX call_callee_rev ON call (callee_rev);
CREATE INDEX call_call_id ON call (call_id);
CREATE INDEX call_src_ip ON call (src_ip);
CREATE INDEX call_dst_ip ON call (dst_ip);
CREATE INDEX call_final_status ON call (final_status);
CREATE INDEX call_trunk ON call (trunk) WHERE trunk IS NOT NULL;
CREATE INDEX call_tenant ON call (tenant) WHERE tenant IS NOT NULL;
