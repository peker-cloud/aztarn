# Spec Kit Workflow

Aztarn is developed with [Spec Kit](https://github.com/github/spec-kit). This repository already contains the constitution and the feature specifications; plans, tasks and code are produced from them.

## Contents

| Path | Purpose |
| --- | --- |
| `docs/speckit/constitution.md` | Project constitution (source copy) |
| `docs/speckit/decisions.md` | Key technical decisions and their rationale |
| `docs/speckit/terminology.md` | Normative terminology for code, UI and docs (English and Spanish) |
| `specs/README.md` | Specification index, implementation order, deferred options |
| `specs/NNN-name/spec.md` | One feature specification per directory |
| `docs/design/ui-reference.md` | Visual language and screen reference for the web UI |
| `assets/brand/` | Icon and mark |

## Bootstrap

1. Initialize the repository, set a private git identity for it, enable the hooks, and make the first commit. Use your GitHub no-reply address (GitHub → Settings → Emails, with "Keep my email addresses private" and "Block command line pushes that expose my email" turned on):

   ```bash
   git init
   git config user.name "Benjamín Peker"
   git config user.email "<id>+<user>@users.noreply.github.com"
   git config core.hooksPath .githooks
   git add .
   git commit -m "chore: constitution and specifications"
   ```

   Optionally confirm that `LICENSE` matches the official AGPL-3.0 text, ignoring line wrapping; if it does not, the official text replaces it:

   ```bash
   curl -fsSL https://www.gnu.org/licenses/agpl-3.0.txt -o /tmp/agpl-3.0.txt
   if [ "$(tr -s '[:space:]' ' ' < /tmp/agpl-3.0.txt)" = "$(tr -s '[:space:]' ' ' < LICENSE)" ]; then
     echo "LICENSE OK"
   else
     cp /tmp/agpl-3.0.txt LICENSE && echo "LICENSE replaced with the official text"
   fi
   ```

   The hooks in `.githooks/` reject commits whose author or committer email is not a no-reply address, staged changes that add personal email addresses, and commit messages or trailers that contain them.

2. Install the Spec Kit CLI and initialize it in place, choosing your coding agent:

   ```bash
   uv tool install specify-cli --from git+https://github.com/github/spec-kit.git
   specify init --here --ai claude
   ```

   Accept merging into the non-empty directory. Spec Kit adds `.specify/` (templates, scripts, memory) and the agent command files.

3. Install the constitution (Spec Kit's template overwrites `.specify/memory/constitution.md` on init, so copy it after initializing):

   ```bash
   cp docs/speckit/constitution.md .specify/memory/constitution.md
   git checkout -- CLAUDE.md 2>/dev/null || true   # keep the repository's agent rules if init replaced them
   git add . && git commit -m "chore: initialize Spec Kit"
   ```

   Alternatively, run `/speckit.constitution` and instruct it to adopt `docs/speckit/constitution.md` verbatim.

## Per-feature cycle

Specifications already exist, so `/speckit.specify` is not needed. For each feature, in the order given in `specs/README.md`:

1. Create the feature branch with the same name as the specification directory (the Spec Kit scripts locate the specification from the branch name):

   ```bash
   git checkout main
   git checkout -b 012-quality-docs-testing
   ```

2. Run the Spec Kit commands in the agent:

   ```text
   /speckit.clarify      (optional: resolve open points, answers recorded in spec.md)
   /speckit.plan         (technical plan, research, data model, contracts, quickstart)
   /speckit.tasks        (ordered task list, tests first)
   /speckit.analyze      (consistency check across spec, plan, tasks and constitution)
   /speckit.implement    (execute the tasks)
   ```

   Useful context for `/speckit.plan`: "Follow the constitution's Technology Constraints and Performance and Resource Budgets, and the decisions in docs/speckit/decisions.md. Include the Constitution Check."

3. Verify the gates and merge:

   ```bash
   make check && make test
   git checkout main && git merge --no-ff 012-quality-docs-testing
   ```

Repeat for the next feature. Features 011 and 012 are revisited at the end to complete the release process and the documentation review.

## Gates (from the constitution)

A feature is complete only when `make check`, `make test`, the relevant `make fuzz` targets and `make bench` budgets pass, its English and Spanish documentation exists, and the generated configuration and API references are up to date.
