// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Command protogen is `make proto`: it regenerates internal/proto/**/*.pb.go.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/peker-cloud/aztarn/tools/protogen/gen"
)

func main() {
	root, err := os.Getwd()
	if err == nil {
		err = gen.Generate(root, filepath.Join(root, gen.ProtoDir))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "protogen:", err)
		os.Exit(1)
	}
	files, _ := gen.Files(filepath.Join(root, gen.ProtoDir))
	for _, f := range files {
		fmt.Println("protogen: wrote", gen.ProtoDir+"/"+f)
	}
}
