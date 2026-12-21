---
title: Coding standards
section: 12
status: complete
---

# Coding standards

`make check` enforces most of these rules; run it, and `make test`, before every pull request.

## Code

- Go, formatted with gofumpt, clean under `go vet` and staticcheck.
- One static binary, `CGO_ENABLED=0`. A new dependency needs an accepted license (see [Licensing](licensing.md)) and as few transitive modules as possible.
- Every source file starts with its SPDX header:

```go
// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later
```

- Everything is bounded: queues, buffers, maps, messages and searches have a configured limit and a counter for what was dropped.
- Code takes time from `internal/clock`, never from `time.Now` directly where tests need control.
- Errors that reach users carry a stable code from `internal/errcode` (each specification owns a block of `AZ-NNNN` codes) and a catalog message in both languages.
- Logs, identifiers and API responses are in English; user-facing text goes through the catalogs (see [Translations and catalogs](translations.md)).
- Wording reports measurements, findings and thresholds, as `docs/speckit/terminology.md` defines them.

## Tests

- Each change comes with tests; each test names the requirements it verifies with a `// Requirements:` line.
- No sleeps in tests: use the fake clock.
- Parsers of network input get a fuzz target.
- Examples and fixtures use example.com, example.org and example.net, the documentation address ranges (192.0.2.0/24, 198.51.100.0/24, 203.0.113.0/24, 2001:db8::/32) and fictitious numbers. They never name companies, customers, providers or private environments, and never hold personal contact data.
