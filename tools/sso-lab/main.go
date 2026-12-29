// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Command sso-lab starts a provider of OpenID Connect and an LDAP directory
// in containers, prints the configuration of a collector that uses them, and
// removes them at the end. It needs Docker, and downloads public images.
//
//	go run ./tools/sso-lab [-url http://localhost:9063]
//	go test -tags ssolab ./tools/sso-lab
//
// The second one walks through the single sign-on of the quickstart of spec
// 008 by itself.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
)

func main() {
	url := flag.String("url", "http://localhost:9063", "address of the collector for browsers")
	flag.Parse()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := show(ctx, *url); err != nil {
		cancel()
		fmt.Fprintln(os.Stderr, "sso-lab:", err)
		os.Exit(1)
	}
}

func show(ctx context.Context, url string) error {
	dir, err := os.MkdirTemp("", "aztarn-sso-lab-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	l, stop, err := start(ctx, dir, url)
	defer stop()
	if err != nil {
		return err
	}
	fmt.Printf(`Add this to the configuration of the collector:

sso:
  public_url: %s
  oidc:
    - name: corp
      label: Example ID
      issuer: %s
      client_id: %s
      client_secret_file: %s
      scopes: [openid, profile, groups, offline_access]
  ldap:
    - name: directory
      label: Example directory
      url: %s
      ca_file: %s
      bind_dn: %s
      bind_password_file: %[4]s
      user_base: ou=people,%[8]s
      groups: search
      group_base: ou=groups,%[8]s

People: maria and pedro, of the group ops, and nadia, of none. Their password: %[9]s
The group is ops with OIDC, and %[10]s with LDAP.
Take maria out of it:

  docker exec %[11]s-ldap sh -c "printf 'dn: %[10]s\nchangetype: modify\ndelete: member\nmember: %[12]s\n' | ldapmodify -x -H ldap://localhost -D %[7]s -w %[13]s"

Ctrl+C removes everything.
`, url, l.issuer, clientID, filepath.ToSlash(l.secretFile), l.ldapURL, filepath.ToSlash(l.caFile), admin, base, password, group("ops"), l.id, person("maria"), secret)
	<-ctx.Done()
	return nil
}
