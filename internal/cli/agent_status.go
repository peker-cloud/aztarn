// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import "fmt"

// printStatus renders the status response for people. The full view
// comes with the status socket of user story 1; until then the response
// is printed as received.
func printStatus(env *Env, line []byte) int {
	fmt.Fprintln(env.Stdout, string(line))
	return ExitOK
}
