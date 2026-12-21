---
title: Repository layout
section: 12
status: complete
---

# Repository layout

```text
cmd/aztarn/            the single binary's entry point
internal/              product code, one package per concern
  cli/                 commands and flags
  i18n/catalog/        message catalogs (en.yaml, es.yaml)
  errcode/             error code registry (AZ-NNNN)
  clock/               real and fake clocks
  pcapio/ netpkt/ hep/ capture formats and packet codecs
  anonymize/ replay/ synth/   test data tools shipped in the binary
  golden/              golden corpus runner and canonical YAML
  testkit/             test helpers (PostgreSQL, SQLite, PKI, namespaces, browser)
tools/                 developer programs behind the Makefile targets
testdata/              golden cases, fixtures, fuzz corpora, profiles
bench/                 budgets, benchmark profiles and release reports
docs/en/ docs/es/      this documentation, one tree per language
docs/map.yaml          sections and navigation of the documentation
docs/speckit/          constitution, terminology, decisions
specs/NNN-name/        one directory per feature specification
assets/brand/          logo and icons
.githooks/             commit hooks and the email allowlist
```

- Product code is Go only, built as one static binary without CGO.
- Every program under `tools/` is tested Go code; the `Makefile` only calls them.
- Generated documentation pages live next to hand-written ones and start with a "do not edit" line.
