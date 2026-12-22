// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"encoding/json"
	"fmt"

	"github.com/peker-cloud/aztarn/internal/agent/status"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// printStatus prints the human view of a status response in the user's
// language.
func printStatus(env *Env, line []byte) int {
	var s status.Snapshot
	if err := json.Unmarshal(line, &s); err != nil {
		return Fail(env, errcode.Wrap(errcode.AgentStatusUnavailable, err, "status"), AgentExitNotRunning)
	}
	fmt.Fprint(env.Stdout, status.Render(env.Loc, &s))
	return ExitOK
}
