// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build golden

package pipeline_test

import (
	"os"
	"path/filepath"

	"github.com/peker-cloud/aztarn/internal/golden"
)

func readExpected(c *golden.Case, file string) ([]byte, error) {
	return os.ReadFile(filepath.Join(c.ExpectedDir(), file))
}
