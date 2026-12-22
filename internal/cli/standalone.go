// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"context"

	"github.com/peker-cloud/aztarn/internal/i18n"
)

func init() {
	Register(Command{Name: "standalone", Short: i18n.Key("cli.standalone.short"), Run: runStandalone})
}

func runStandalone(_ context.Context, env *Env, args []string) int {
	return pending(env, "standalone", "cli.standalone.usage", args)
}
