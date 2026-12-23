-- SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
-- SPDX-License-Identifier: AGPL-3.0-or-later

-- details-YYYY-MM-DD.db: the messages and measurements of a call, zstd of
-- call.v1.CallDetail, and what arrived after it was stored, zstd of
-- call.v1.LateAddition. A block over the limit is NULL. The block is the last
-- column, so that the others are read without it.

CREATE TABLE call_detail (
    call_uuid BLOB    NOT NULL PRIMARY KEY CHECK (length(call_uuid) = 16),
    schema    INTEGER NOT NULL,
    dict_id   INTEGER NOT NULL,
    block     BLOB
) STRICT;

CREATE TABLE call_addition (
    addition_uuid BLOB    NOT NULL PRIMARY KEY CHECK (length(addition_uuid) = 16),
    call_uuid     BLOB    NOT NULL CHECK (length(call_uuid) = 16),
    schema        INTEGER NOT NULL,
    dict_id       INTEGER NOT NULL,
    block         BLOB
) STRICT;
CREATE INDEX call_addition_call ON call_addition (call_uuid);
