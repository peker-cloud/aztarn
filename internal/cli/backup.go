// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"context"

	"github.com/peker-cloud/aztarn/internal/i18n"
)

func init() {
	Register(Command{Name: "backup", Short: i18n.Key("cli.backup.short"), Run: runBackup})
	Register(Command{Name: "restore", Short: i18n.Key("cli.restore.short"), Run: runRestore})
}

func runBackup(_ context.Context, env *Env, args []string) int {
	return pending(env, "backup", "cli.backup.usage", args)
}

func runRestore(_ context.Context, env *Env, args []string) int {
	return pending(env, "restore", "cli.restore.usage", args)
}
