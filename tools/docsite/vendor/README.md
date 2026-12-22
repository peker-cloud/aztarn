<!--
SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
SPDX-License-Identifier: AGPL-3.0-or-later
-->

# Vendored files

`tools/docsite` uses these at `make docs` time only. They never reach the generated site, which has no JavaScript.

| File | Project | Version | License | SHA-256 |
|---|---|---|---|---|
| `mermaid.min.js` | Mermaid (`dist/mermaid.min.js` of the npm package) | 13.0.0 | MIT, see `LICENSE` | `bf855332d909c8a5ec994c173e012110dea009ff1fc5d562cd736a76d4971bc5` |
| `LICENSE` | Mermaid license text | 13.0.0 | MIT | `15df3015b013b1cf80d70fcc108c59d5acb281dac7571379dc45c4e4e5be4aaf` |

The npm tarball `mermaid-13.0.0.tgz` was verified against its registry integrity `sha512-0Uk8PJOpT+swi1Pl+tuja0rpeBFNpC8KXNQwFqyBvggxR3ywmM6fA4JJDSJCTjFvPHSjlly7dsuedjHZR4GGIQ==` before extraction.

To update: download the new tarball, verify its integrity value, copy `package/dist/mermaid.min.js` and `package/LICENSE` here, update this table and `MermaidVersion` in `tools/docsite/mermaid.go`, and run `go test ./tools/docsite` and `make docs`.
