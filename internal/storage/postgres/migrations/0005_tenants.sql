-- SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
-- SPDX-License-Identifier: AGPL-3.0-or-later

-- Whose each call is (spec 008 data-model.md). tenant exists since the first
-- migration; tenant_out is that of the outgoing trunk when it is another one.
ALTER TABLE calls.call ADD COLUMN tenant_out text;

-- ONLY: the days that are stored have no value in it. A day that is created
-- later has the index.
CREATE INDEX call_tenant_out ON ONLY calls.call (tenant_out) WHERE tenant_out IS NOT NULL;

-- The tenants and trunks of the calls that a row counts, null when they have
-- none. Each different set has its own row.
ALTER TABLE calls.minute_aggregate ADD COLUMN tenants text[], ADD COLUMN trunks text[];

-- Empty in the rows that count calls of everybody. In the others the scope is
-- total, node, trunk or destination, of the calls of that tenant.
ALTER TABLE calls.quality_minute ADD COLUMN tenant text NOT NULL DEFAULT '';
ALTER TABLE calls.quality_quarter ADD COLUMN tenant text NOT NULL DEFAULT '';
-- With the tenant first, who reads the rows of everybody does not go through
-- those of the tenants. One index for both is less to write than two, so the
-- stored days, which are small, get it too.
DROP INDEX calls.quality_minute_scope, calls.quality_quarter_scope;
CREATE INDEX quality_minute_scope ON calls.quality_minute (tenant, scope, trunk, at);
CREATE INDEX quality_quarter_scope ON calls.quality_quarter (tenant, scope, trunk, at);
