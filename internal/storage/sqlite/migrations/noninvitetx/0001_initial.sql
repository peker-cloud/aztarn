-- SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
-- SPDX-License-Identifier: AGPL-3.0-or-later

-- noninvitetx-YYYY-MM-DD.db: transactions outside calls, stored in full.

CREATE TABLE non_invite_tx (
    tx_uuid      BLOB    NOT NULL PRIMARY KEY CHECK (length(tx_uuid) = 16),
    start_at     INTEGER NOT NULL,
    end_at       INTEGER,
    node_id      TEXT    NOT NULL,
    method       TEXT    NOT NULL,
    final_status INTEGER,
    src_ip       TEXT    NOT NULL,
    src_port     INTEGER NOT NULL CHECK (src_port BETWEEN 0 AND 65535),
    dst_ip       TEXT    NOT NULL,
    dst_port     INTEGER NOT NULL CHECK (dst_port BETWEEN 0 AND 65535),
    from_uri     TEXT,
    to_uri       TEXT,
    messages     INTEGER NOT NULL,
    dict_id      INTEGER NOT NULL,
    block        BLOB
) STRICT;
CREATE INDEX non_invite_tx_start ON non_invite_tx (start_at);
CREATE INDEX non_invite_tx_src_ip ON non_invite_tx (src_ip);
