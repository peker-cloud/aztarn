-- SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
-- SPDX-License-Identifier: AGPL-3.0-or-later

-- The tenant of the outgoing trunk, when it is not that of the column tenant
-- (spec 008 data-model.md).

ALTER TABLE call ADD COLUMN tenant_out TEXT;

-- Only in new files. An older one has no value in this column, and to index
-- it would read all of it while a search waits.
CREATE INDEX call_tenant_out ON call (tenant_out) WHERE tenant_out IS NOT NULL;
