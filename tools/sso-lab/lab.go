// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-ldap/ldap/v3"
)

const (
	label          = "org.aztarn.sso-lab" // of everything that the lab makes
	directoryImage = "docker.io/osixia/openldap:1.5.0"
	providerImage  = "ghcr.io/dexidp/dex:v2.44.0"

	base     = "dc=example,dc=com"
	admin    = "cn=admin," + base
	secret   = "lab-only" // of servers that only this host reaches
	clientID = "aztarn"
	password = "a sentence for the lab"

	patience = 90 * time.Second
)

// lab is a directory, and a provider of OIDC that asks it.
type lab struct {
	dir        string // of files for the collector and for the containers
	issuer     string
	ldapURL    string
	caFile     string
	secretFile string
	conn       *ldap.Conn
	id         string
}

func docker(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("docker %s: %w: %s", args[0], err, bytes.TrimSpace(out))
	}
	return strings.TrimSpace(string(out)), nil
}

func until(ctx context.Context, what string, try func() error) error {
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	for {
		err := try()
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s: %w", what, err)
		case <-time.After(time.Second):
		}
	}
}

// start runs both. publicURL is that of the collector. stop has to be called
// also after an error.
func start(ctx context.Context, dir, publicURL string) (l *lab, stop func(), err error) {
	l = &lab{dir: dir, caFile: filepath.Join(dir, "ca.pem"), secretFile: filepath.Join(dir, "secret"), id: fmt.Sprintf("aztarn-sso-lab-%d", os.Getpid())}
	stop = l.stop
	if err := l.files(); err != nil {
		return l, stop, err
	}
	if _, err := docker(ctx, "network", "create", "--label", label, l.id); err != nil {
		return l, stop, err
	}
	at, err := l.run(ctx, "ldap", "636", directoryImage, map[string]string{
		"ldap.crt": "/container/service/slapd/assets/certs/ldap.crt", "ldap.key": "/container/service/slapd/assets/certs/ldap.key", "ca.pem": "/container/service/slapd/assets/certs/ca.crt",
	}, "", "-e", "LDAP_ORGANISATION=Example", "-e", "LDAP_DOMAIN=example.com", "-e", "LDAP_ADMIN_PASSWORD="+secret, "-e", "LDAP_TLS_VERIFY_CLIENT=never")
	if err != nil {
		return l, stop, err
	}
	l.ldapURL = "ldaps://" + at
	if err := until(ctx, "the directory", l.connect); err != nil {
		return l, stop, err
	}
	if err := l.fill(); err != nil {
		return l, stop, err
	}

	// The provider has its own address in its configuration.
	port, err := free()
	if err != nil {
		return l, stop, err
	}
	l.issuer = "http://127.0.0.1:" + port + "/dex"
	ca, err := os.ReadFile(l.caFile)
	if err != nil {
		return l, stop, err
	}
	conf := fmt.Sprintf(dexConfig, l.issuer, publicURL, l.id+"-ldap", base64.StdEncoding.EncodeToString(ca))
	if err := os.WriteFile(filepath.Join(dir, "dex.yaml"), []byte(conf), 0o600); err != nil {
		return l, stop, err
	}
	if _, err := l.run(ctx, "dex", port+":5556", providerImage, map[string]string{"dex.yaml": "/etc/dex/lab.yaml"}, "dex serve /etc/dex/lab.yaml", "--user", "0"); err != nil {
		return l, stop, err
	}
	return l, stop, until(ctx, "the provider", func() error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, l.issuer+"/.well-known/openid-configuration", nil)
		if err != nil {
			return err
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode != http.StatusOK {
			return errors.New(res.Status)
		}
		return nil
	})
}

func free() (string, error) {
	x, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	defer func() { _ = x.Close() }()
	_, port, err := net.SplitHostPort(x.Addr().String())
	return port, err
}

// run starts a container whose port only this host reaches, with files that
// are copied: a mount would need the paths of the host.
func (l *lab) run(ctx context.Context, name, port, image string, files map[string]string, command string, options ...string) (address string, err error) {
	host, inner, chosen := "", port, false
	if host, inner, chosen = strings.Cut(port, ":"); !chosen {
		host, inner = "", port
	}
	args := append([]string{"create", "--label", label, "--name", l.id + "-" + name, "--network", l.id, "-p", "127.0.0.1:" + host + ":" + inner}, options...)
	args = append(args, image)
	if _, err := docker(ctx, append(args, strings.Fields(command)...)...); err != nil {
		return "", err
	}
	for from, to := range files {
		if _, err := docker(ctx, "cp", filepath.Join(l.dir, from), l.id+"-"+name+":"+to); err != nil {
			return "", err
		}
	}
	if _, err := docker(ctx, "start", l.id+"-"+name); err != nil {
		return "", err
	}
	return docker(ctx, "port", l.id+"-"+name, inner)
}

// stop removes what start made.
func (l *lab) stop() {
	if l.conn != nil {
		_ = l.conn.Close()
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	for _, x := range [][]string{{"rm", "-f", "-v", l.id + "-dex"}, {"rm", "-f", "-v", l.id + "-ldap"}, {"network", "rm", l.id}} {
		if _, err := docker(ctx, x...); err != nil && !strings.Contains(strings.ToLower(err.Error()), "no such") && !strings.Contains(err.Error(), "not found") {
			fmt.Fprintln(os.Stderr, err)
		}
	}
}

// files makes the certificate of the directory and the secrets.
func (l *lab) files() error {
	now := time.Now()
	make := func(name string, serial int64, parent *x509.Certificate, by *ecdsa.PrivateKey, change func(*x509.Certificate)) (*x509.Certificate, *ecdsa.PrivateKey, error) {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, nil, err
		}
		c := &x509.Certificate{SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: name}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(7 * 24 * time.Hour), BasicConstraintsValid: true}
		change(c)
		if parent == nil {
			parent, by = c, key
		}
		der, err := x509.CreateCertificate(rand.Reader, c, parent, &key.PublicKey, by)
		if err != nil {
			return nil, nil, err
		}
		c, err = x509.ParseCertificate(der)
		return c, key, err
	}
	ca, caKey, err := make("sso-lab", 1, nil, nil, func(c *x509.Certificate) { c.IsCA, c.KeyUsage = true, x509.KeyUsageCertSign })
	if err != nil {
		return err
	}
	cert, key, err := make("directory", 2, ca, caKey, func(c *x509.Certificate) {
		c.DNSNames, c.IPAddresses = []string{"localhost", l.id + "-ldap"}, []net.IP{net.IPv4(127, 0, 0, 1)}
		c.KeyUsage, c.ExtKeyUsage = x509.KeyUsageDigitalSignature, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	})
	if err != nil {
		return err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	for name, b := range map[string][]byte{
		"ca.pem":   pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Raw}),
		"ldap.crt": pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}),
		"ldap.key": pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}),
		"secret":   []byte(secret + "\n"),
	} {
		if err := os.WriteFile(filepath.Join(l.dir, name), b, 0o600); err != nil {
			return err
		}
	}
	return nil
}

func (l *lab) connect() error {
	pool := x509.NewCertPool()
	ca, err := os.ReadFile(l.caFile)
	if err != nil {
		return err
	}
	pool.AppendCertsFromPEM(ca)
	c, err := ldap.DialURL(l.ldapURL, ldap.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}), ldap.DialWithTLSConfig(&tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}))
	if err != nil {
		return err
	}
	if err := c.Bind(admin, secret); err != nil {
		_ = c.Close()
		return err
	}
	l.conn = c
	return nil
}

func person(name string) string { return "uid=" + name + ",ou=people," + base }
func group(name string) string  { return "cn=" + name + ",ou=groups," + base }

// fill makes three people: maria and pedro are of the group ops, nadia of
// none.
func (l *lab) fill() error {
	add := func(dn string, values map[string][]string) error {
		r := ldap.NewAddRequest(dn, nil)
		for name, v := range values {
			r.Attribute(name, v)
		}
		return l.conn.Add(r)
	}
	for _, unit := range []string{"people", "groups"} {
		if err := add("ou="+unit+","+base, map[string][]string{"objectClass": {"organizationalUnit"}, "ou": {unit}}); err != nil {
			return err
		}
	}
	for _, name := range []string{"maria", "pedro", "nadia"} {
		if err := add(person(name), map[string][]string{
			"objectClass": {"inetOrgPerson"}, "uid": {name}, "cn": {name}, "sn": {"Example"}, "mail": {name + "@example.com"}, "userPassword": {password},
		}); err != nil {
			return err
		}
	}
	return add(group("ops"), map[string][]string{"objectClass": {"groupOfNames"}, "cn": {"ops"}, "member": {person("maria"), person("pedro")}})
}

const dexConfig = `issuer: %s
storage: {type: memory}
web: {http: 0.0.0.0:5556}
oauth2: {skipApprovalScreen: true}
expiry: {idTokens: 2400h}
staticClients:
  - id: aztarn
    name: Aztarn
    secret: lab-only
    redirectURIs: ["%s/sso/corp/callback"]
connectors:
  - type: ldap
    id: ldap
    name: Directory
    config:
      host: %s:636
      rootCAData: %s
      bindDN: cn=admin,dc=example,dc=com
      bindPW: lab-only
      userSearch:
        baseDN: ou=people,dc=example,dc=com
        username: uid
        idAttr: entryUUID
        emailAttr: mail
        nameAttr: cn
        preferredUsernameAttr: uid
      groupSearch:
        baseDN: ou=groups,dc=example,dc=com
        userMatchers: [{userAttr: DN, groupAttr: member}]
        nameAttr: cn
`
