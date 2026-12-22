# Contributing

Thank you for your interest in Aztarn.

## Ground rules

- Read the [constitution](docs/speckit/constitution.md) first. Every change must comply with it.
- Features start from a specification in `specs/` and follow the Spec Kit workflow in [docs/speckit/README.md](docs/speckit/README.md).
- Tests come first. Field bugs become anonymized golden captures before they are fixed.
- User-facing text goes through the message catalogs, with English and Spanish translations.
- Documentation in English and Spanish is part of every change.
- Do not name companies, customers or private environments in code, tests, captures or documentation. Use documentation IP ranges (RFC 5737) and example domains.

## Privacy of contributors

Enable the repository hooks once after cloning:

```bash
git config core.hooksPath .githooks
```

They reject commits made with a non no-reply email address, changes or commit messages that contain personal email addresses, and commit messages that do not follow Conventional Commits. Use your GitHub no-reply address for commits. Never commit with `--no-verify`.

| Hook | Blocks |
|---|---|
| `.githooks/pre-commit` | A git identity (author or committer) whose address is not on the allowlist, and staged added lines that contain an address not on the allowlist |
| `.githooks/commit-msg` | A subject line that is not a Conventional Commit, and a message (trailers such as `Co-authored-by` included) that contains an address not on the allowlist |

The allowlist is one file, `.githooks/allowed-emails`: one extended regular expression per line. It allows GitHub no-reply addresses, `noreply@anthropic.com`, addresses at `example.com`, `example.org` and `example.net` and their subdomains, and the SSH remote form `git@github.com`. Both hooks and `make check` read it, so they cannot drift apart. Change it only in a reviewed pull request.

`make check` repeats the hooks' work on everything, in case a hook was not enabled: its `emails` sub-check reads every tracked and untracked-but-not-ignored file as bytes (captures included) and the current branch's history (author and committer addresses, messages and trailers, and every added patch line, so an address that was added and later removed is still found). It reports the file and line, or the commit and where in it, and never prints the address. To clean an address out of history, rewrite the affected commits on your branch before opening a pull request.

## Local checks

This repository has no CI. Run the checks locally before opening a pull request:

```bash
make check
make test
make fuzz   # for parsers you touched
make bench  # for changes on hot paths
```

## Pull requests

- Keep them small and focused, referencing the requirement IDs (FR-xxx) they implement or change.
- Commit messages follow [Conventional Commits](https://www.conventionalcommits.org/); the `commit-msg` hook enforces it. Versions and the changelog are generated from them, so never edit version numbers by hand.
- Workflow files (CI definitions) are not accepted in this repository.
- New dependencies need a short justification and a license compatible with AGPL-3.0-or-later (accepted and rejected licenses are listed in the constitution, Principle XII; `make check` enforces them).
- Every new source file starts with the SPDX header, in the comment syntax of its language:

  ```go
  // SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
  // SPDX-License-Identifier: AGPL-3.0-or-later
  ```

## License of contributions

Aztarn is licensed under the GNU Affero General Public License, version 3 or later. By submitting a contribution you agree that it is licensed under the same terms. There is no contributor license agreement and you keep the copyright of your work.
