---
title: Conventional Commits and hooks
section: 12
status: complete
---

# Conventional Commits and hooks

## Commit messages

Commit messages follow Conventional Commits. Versions and the changelog are computed from them, so nobody types a version number by hand.

```text
feat(agent): count RTP per direction
fix(collector): order ACK after its 2xx
feat(api)!: rename search fields
```

Types: `feat`, `fix`, `perf`, `docs`, `refactor`, `test`, `build`, `chore`, `revert`, `style`, `ci`. A `!` after the type, or a `BREAKING CHANGE:` footer, marks a breaking change.

## Hooks

Enable the repository hooks once after cloning:

```bash
git config core.hooksPath .githooks
```

| Hook | Blocks |
|---|---|
| `pre-commit` | A git identity whose address is not on the allowlist, and staged lines that add an address not on the allowlist |
| `commit-msg` | A subject that is not a Conventional Commit, and a message or trailer with an address not on the allowlist |

The allowlist is `.githooks/allowed-emails`: GitHub no-reply addresses, `noreply@anthropic.com`, addresses at example.com, example.org and example.net and their subdomains, and the SSH remote form `git@github.com`. Commit with your GitHub no-reply address. Never use `--no-verify`.

`make check` (sub-check `emails`) repeats the same scan over every file, captures included, and over the branch history, and reports only where an address was found, never the address.
