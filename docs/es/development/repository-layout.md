---
title: Organización del repositorio
section: 12
status: complete
source_sha256: b5c7212eb6c5cad8e810117b4c7cc0c56b154d8f15760627ff1e3cda78aa7670
---

# Organización del repositorio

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

- El código del producto es solo Go, compilado como un único binario estático sin CGO.
- Cada programa bajo `tools/` es código Go con pruebas; el `Makefile` solo los invoca.
- Las páginas de documentación generadas conviven con las escritas a mano y comienzan con una línea de "no editar".
