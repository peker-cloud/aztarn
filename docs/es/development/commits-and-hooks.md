---
title: Conventional Commits y hooks
section: 12
status: complete
source_sha256: a66deaec977753d28eccf0ed8d92421074fb7cfc5e17fd52ab087c1dc96ecba4
---

# Conventional Commits y hooks

## Mensajes de commit

Los mensajes de commit siguen Conventional Commits. Las versiones y el registro de cambios se calculan a partir de ellos, de modo que nadie escribe un número de versión a mano.

```text
feat(agent): count RTP per direction
fix(collector): order ACK after its 2xx
feat(api)!: rename search fields
```

Tipos: `feat`, `fix`, `perf`, `docs`, `refactor`, `test`, `build`, `chore`, `revert`, `style`, `ci`. Un `!` después del tipo, o un pie `BREAKING CHANGE:`, marca un cambio incompatible.

## Hooks

Active los hooks del repositorio una vez después de clonarlo:

```bash
git config core.hooksPath .githooks
```

| Hook | Bloquea |
|---|---|
| `pre-commit` | Una identidad de git cuya dirección no está en la lista permitida, y líneas preparadas que agregan una dirección que no está en la lista |
| `commit-msg` | Un asunto que no es un Conventional Commit, y un mensaje o trailer con una dirección que no está en la lista |

La lista permitida es `.githooks/allowed-emails`: direcciones no-reply de GitHub, `noreply@anthropic.com`, direcciones de example.com, example.org y example.net y sus subdominios, y la forma de remoto SSH `git@github.com`. Haga sus commits con su dirección no-reply de GitHub. Nunca use `--no-verify`.

`make check` (verificación `emails`) repite el mismo análisis sobre todos los archivos, capturas incluidas, y sobre el historial de la rama, e informa solo dónde encontró una dirección, nunca la dirección.
