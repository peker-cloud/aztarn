# Aztarn

Follow the project constitution (`.specify/memory/constitution.md`, source copy in `docs/speckit/constitution.md`) and the specifications in `specs/`.

<!-- MANUAL ADDITIONS START -->
## Non-negotiable rules for any change

- Never write personal email addresses, phone numbers or other personal contact data anywhere: code, tests, fixtures, documentation, configuration, commit messages, commit trailers, package metadata or release notes. The only authorship line is "Benjamín Peker — https://peker.cloud".
- Never change the repository's git identity (`git config user.name` / `user.email`) and never pass `--author`. Commits use the identity already configured for this repository.
- Never add `Co-authored-by` trailers with personal email addresses.
- Keep the git hooks enabled (`git config core.hooksPath .githooks`). Never bypass them with `--no-verify`.
- In examples and tests use `example.com`, `example.org`, `example.net`, documentation IP ranges (192.0.2.0/24, 198.51.100.0/24, 203.0.113.0/24) and fictitious phone numbers.
- Never name companies, customers, providers or private environments.
- Never add CI workflow files (no `.github/workflows`).
- Commit messages follow Conventional Commits (`feat:`, `fix:`, `perf:`, `docs:`, `refactor:`, `test:`, `build:`, `chore:`, `revert:`; `!` or `BREAKING CHANGE:` for breaking changes). Never type version numbers by hand; versions come from `make version`.
- Use the terminology in `docs/speckit/terminology.md`: measurements, findings and thresholds; no judgments. Nothing acts automatically unless an operator configures it.
- English for code, docs, logs and UI strings; every UI string goes through the message catalogs with its Spanish translation.
- The license is AGPL-3.0-or-later. Every new source file starts with `SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors` and `SPDX-License-Identifier: AGPL-3.0-or-later` in the file's comment syntax. Check a dependency's license against the constitution (Principle XII) before adding it.
<!-- MANUAL ADDITIONS END -->
