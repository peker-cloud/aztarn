-- SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
-- SPDX-License-Identifier: AGPL-3.0-or-later

-- What the analysis found, the trunks, and how statistics count the call
-- (spec 006 data-model.md). finding_severity is 1 (info) to 4 (critical).

ALTER TABLE call ADD COLUMN trunk_out TEXT;
ALTER TABLE call ADD COLUMN mos_estimated INTEGER;
ALTER TABLE call ADD COLUMN media_class TEXT;
ALTER TABLE call ADD COLUMN count_node TEXT;
ALTER TABLE call ADD COLUMN destination TEXT;
ALTER TABLE call ADD COLUMN findings TEXT;

-- Only in new files. An older one has no value in these columns, and to
-- index it would read all of it while a search waits.
CREATE INDEX call_trunk_out ON call (trunk_out) WHERE trunk_out IS NOT NULL;
CREATE INDEX call_finding ON call (start_at, call_uuid) WHERE finding_severity IS NOT NULL;
