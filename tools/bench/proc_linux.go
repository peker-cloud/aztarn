// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux

package main

import (
	"os"
	"strconv"
)

// procPID reads /proc/<pid>/{stat,status,io}.
type procPID int

func (p procPID) file(name string) ([]byte, error) {
	return os.ReadFile("/proc/" + strconv.Itoa(int(p)) + "/" + name)
}

func (p procPID) Stat() ([]byte, error)   { return p.file("stat") }
func (p procPID) Status() ([]byte, error) { return p.file("status") }
func (p procPID) IO() ([]byte, error)     { return p.file("io") }

// ProcOf returns the /proc reader for a running process.
func ProcOf(pid int) ProcFiles { return procPID(pid) }
