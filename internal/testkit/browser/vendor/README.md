<!--
SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
SPDX-License-Identifier: AGPL-3.0-or-later
-->

# Vendored files

The browser tests inject axe-core into the pages that they look at (spec 005 R-14). It is never served by the collector or linked into the binary.

| File | Project | Version | License | SHA-256 |
|---|---|---|---|---|
| `axe.min.js` | axe-core (`axe.min.js` of the npm package) | 4.14.1 | MPL-2.0, see `LICENSE`; parts under MIT and others, see `LICENSE-3RD-PARTY.txt` | `29348999450cdf2849a8e70b7912fc2da85a849da39c0d0d5394f51d4a9ed95c` |
| `LICENSE` | axe-core license text | 4.14.1 | MPL-2.0 | `af175b9d96ee93c21a036152e1b905b0b95304d4ae8c2c921c7609100ba8df7e` |
| `LICENSE-3RD-PARTY.txt` | Notices of the parts inside | 4.14.1 | – | `4f8563870d0fca38bbc3e00b6f670cb7fa9f380ba9f26a7f7d1184a6b18b1653` |

The npm tarball `axe-core-4.14.1.tgz` was verified against its registry integrity `sha512-FHfa+lmNjQZfJz1q8wKqIDwC6DExcHt/pkjNQb09a3NPjCKg2rhu5qb2S4r76ASyFNNtuFooJpZe37OgudVGtQ==` before extraction.

To update: download the new tarball, verify its integrity value, copy the three files here, update this table and `axeSHA256` in `internal/testkit/browser/axe.go`, and run `go test ./internal/testkit/browser`.
