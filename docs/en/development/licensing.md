---
title: Licensing
section: 12
status: complete
---

# Licensing

Aztarn is free software under the GNU Affero General Public License, version 3 or later (`AGPL-3.0-or-later`). The full text is in `LICENSE`.

## What the license asks of operators and forks

- You may run, study, change and share Aztarn.
- If you distribute it, changed or not, you give the recipients its source code under the same license.
- If you run a **changed** version that users reach over a network, section 13 asks you to offer those users the source code of the version you run. Aztarn helps: the web interface, the API and `aztarn version` show a source code link taken from the configuration key `server.source_url`. Point it to the source of your version.
- Running an unchanged release needs nothing more: the default link points to the official source of that release.

## Headers

Every source file starts with:

```text
SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
SPDX-License-Identifier: AGPL-3.0-or-later
```

in the comment syntax of its language.

## Dependency licenses

A dependency must be compatible with AGPL-3.0:

| Accepted | Not accepted |
|---|---|
| MIT, BSD, ISC, Apache-2.0, zlib, 0BSD, MPL-2.0, LGPL-3.0, GPL-3.0, AGPL-3.0 | GPL-2.0-only, source-available and non-commercial licenses (SSPL, BUSL, Elastic License, Commons Clause) |

`tools/check/licenses.yaml` lists the license of every module in the build list. Read the module's license file and add it there in the same commit that adds the module; `make check` (sub-check `licenses`) fails on a module missing from the list or with a license outside the accepted set.
