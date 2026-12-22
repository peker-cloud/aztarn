// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package enroll

import (
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"

	"github.com/peker-cloud/aztarn/internal/agent/transport"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// File modes of the identity (R-12).
const (
	DirMode  fs.FileMode = 0o700
	FileMode fs.FileMode = 0o600
)

// Write stores the credentials in dir: agent.key, agent.crt and ca.crt,
// each through a temporary file, fsync and rename, so a crash leaves
// either the old or the new file. These are the agent's only disk writes
// besides 010 captures.
func Write(dir string, c *Credentials) error {
	if err := os.MkdirAll(dir, DirMode); err != nil {
		return err
	}
	if err := os.Chmod(dir, DirMode); err != nil {
		return err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(c.Key)
	if err != nil {
		return err
	}
	var ca []byte
	for _, der := range c.CAChain {
		ca = append(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	}
	// The key first: a certificate is useless without it, and the old
	// certificate stays valid for the old key until it is replaced.
	files := []struct {
		name string
		data []byte
	}{
		{transport.KeyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})},
		{transport.CertFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Cert})},
		{transport.CAFile, ca},
	}
	for _, f := range files {
		if err := writeAtomic(dir, f.name, f.data); err != nil {
			return err
		}
	}
	return syncDir(dir)
}

func writeAtomic(dir, name string, data []byte) error {
	tmp, err := os.CreateTemp(dir, "."+name+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after the rename
	if err := tmp.Chmod(FileMode); err != nil && runtime.GOOS != "windows" {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, name))
}

func syncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil // directories cannot be opened for sync there
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// Exists reports whether dir holds an identity.
func Exists(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, transport.CertFile))
	return err == nil
}

// CheckPerms returns AZ-1015 when the identity directory or files are
// readable by group or others. Windows has no such modes.
func CheckPerms(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	paths := []string{dir}
	for _, n := range []string{transport.KeyFile, transport.CertFile, transport.CAFile} {
		paths = append(paths, filepath.Join(dir, n))
	}
	for _, p := range paths {
		st, err := os.Stat(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if st.Mode().Perm()&0o077 != 0 {
			return errcode.Wrap(errcode.AgentCredentialsPerms, fmt.Errorf("%s has mode %v", p, st.Mode().Perm()), p)
		}
	}
	return nil
}

// LoadKey reads agent.key.
func LoadKey(dir string) (*ecdsa.PrivateKey, error) {
	b, err := os.ReadFile(filepath.Join(dir, transport.KeyFile))
	if err != nil {
		return nil, err
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		return nil, errors.New("enroll: no key in " + transport.KeyFile)
	}
	k, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
	if err != nil {
		if ek, err2 := x509.ParseECPrivateKey(blk.Bytes); err2 == nil {
			return ek, nil
		}
		return nil, err
	}
	ek, ok := k.(*ecdsa.PrivateKey)
	if !ok {
		return nil, errors.New("enroll: agent.key is not an ECDSA key")
	}
	return ek, nil
}

// parseChain returns the DER certificates of a PEM file, in order.
func parseChain(b []byte) ([][]byte, error) {
	var out [][]byte
	for {
		var blk *pem.Block
		blk, b = pem.Decode(b)
		if blk == nil {
			break
		}
		if blk.Type == "CERTIFICATE" {
			out = append(out, blk.Bytes)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("enroll: no certificate in " + transport.CAFile)
	}
	return out, nil
}
