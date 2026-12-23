// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package admin

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

const auditEnv = "AZTARN_TEST_AUDIT_WRITER"

const auditRecords = 200

func writeAuditRecords(dir, actor string) error {
	s, err := OpenAudit(dir)
	if err != nil {
		return err
	}
	s.MaxFileBytes = 20_000 // the files rotate meanwhile
	for i := range auditRecords {
		if err := s.Write(Record{At: time.Now(), Action: ActionStorageRestore, Target: actor + strconv.Itoa(i), Result: ResultOK}); err != nil {
			return err
		}
		time.Sleep(2 * time.Millisecond) //aztarn:allow-sleep the lock must be free at times
	}
	return nil
}

// Two processes append at once and the records stay one chain.
//
// Requirements: 003/FR-033
func TestAuditFromTwoProcesses(t *testing.T) {
	if dir := os.Getenv(auditEnv); dir != "" {
		if err := writeAuditRecords(dir, "child"); err != nil {
			t.Fatal(err)
		}
		fmt.Println("written")
		return
	}
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestAuditFromTwoProcesses$", "-test.v")
	cmd.Env = append(os.Environ(), auditEnv+"="+dir)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := writeAuditRecords(dir, "parent"); err != nil {
		t.Error(err)
	}
	written := false
	for sc := bufio.NewScanner(out); sc.Scan(); {
		written = written || strings.Contains(sc.Text(), "written")
	}
	if err := cmd.Wait(); err != nil || !written {
		t.Errorf("child: %v", err)
	}
	if v := VerifyAudit(dir); !v.Verified || v.Records != 2*auditRecords || v.Files < 2 {
		t.Errorf("%+v", v)
	}
}

// A sink continues after the records that another one wrote.
//
// Requirements: 003/FR-033
func TestAuditContinuesAfterAnotherSink(t *testing.T) {
	dir := t.TempDir()
	a, err := OpenAudit(dir)
	if err != nil {
		t.Fatal(err)
	}
	b, err := OpenAudit(dir)
	if err != nil {
		t.Fatal(err)
	}
	for i, s := range []*FileSink{a, b, b, a, b} {
		if err := s.Write(Record{Action: ActionStorageRehydrate, Target: strconv.Itoa(i), Result: ResultOK}); err != nil {
			t.Fatal(err)
		}
	}
	if v := VerifyAudit(dir); !v.Verified || v.Records != 5 {
		t.Errorf("%+v", v)
	}
}
