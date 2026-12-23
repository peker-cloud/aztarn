-- SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
-- SPDX-License-Identifier: AGPL-3.0-or-later

-- The part of the archive manifest about this type and day. The archive has
-- no right to read the bucket, and a type that is uploaded later must not
-- remove the others from the manifest.
ALTER TABLE ops.storage_day ADD COLUMN archive_entry text;
