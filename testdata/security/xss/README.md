<!--
SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
SPDX-License-Identifier: AGPL-3.0-or-later
-->

# Script corpus

Each line of `texts.txt` is a text that would run a script, or change the page, where a screen showed captured content as markup. The tests in `internal/ui/security` send every line through every captured field and through every parameter of every page (005 FR-004). A script that runs calls `alert`, asks for a file that does not exist or adds an element, and the tests notice each of them.

Add a line for each new way that somebody finds. Lines that begin with `# ` are comments.
