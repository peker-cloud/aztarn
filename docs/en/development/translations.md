---
title: Translations and catalogs
section: 12
status: complete
---

# Translations and catalogs

English is the source language. Spanish is the first complete translation, and every user-facing text exists in both.

## Message catalogs

Every text a user sees comes from `internal/i18n/catalog/en.yaml` and `internal/i18n/catalog/es.yaml`:

```yaml
cli.anonymize.done: "Wrote %d packets to %s; %d identifiers replaced."
err.AZ-2120.message: "the IPv4 documentation pool is exhausted after %d addresses"
```

- Both catalogs have the same keys, with the same format verbs in the same order.
- Code reads them with `Loc.T("key", args...)` or `i18n.T("key", args...)`.
- `make check` (sub-check `translations`) fails when a key used in the code is missing from a catalog, or when the catalogs differ.
- Logs and API responses stay in English. Error codes, SIP methods, headers, response codes and metric names are never translated.
- Terms follow `docs/speckit/terminology.md`, which gives the reference Spanish term for each.

## Documentation

`docs/en/` and `docs/es/` have the same pages, headings and code blocks. Commands and configuration blocks are identical in both languages. Each Spanish page records the hash of the English page it translates:

```yaml
source_sha256: 4c1d0f7e9a2b
```

When the English page changes, `make check` (sub-check `docs`) fails until the Spanish page is updated. After updating it, record the new hash:

```bash
make docs-translated PAGE=testing/fuzzing.md
```

Reference pages are generated from code and catalogs with `make docs-gen`; never edit them by hand.
