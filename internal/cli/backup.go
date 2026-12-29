// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"strings"
	"time"

	"filippo.io/age"
	"golang.org/x/term"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/storage/backup"
)

// Exit codes of restore (003 contracts/cli.md).
const (
	RestoreExitNotEmpty = 12
	RestoreExitDamaged  = 13
)

func init() {
	Register(Command{Name: "backup", Short: i18n.Key("cli.backup.short"), Run: runBackup})
	Register(Command{Name: "restore", Short: i18n.Key("cli.restore.short"), Run: runRestore})
}

// console is the terminal of the operator; tests replace it.
type console struct {
	terminal func() bool
	password func() (string, error)
	line     func() (string, error)
}

var operator = console{
	terminal: func() bool { return term.IsTerminal(int(os.Stdin.Fd())) },
	password: func() (string, error) {
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		return string(b), err
	},
	line: func() (string, error) { return bufio.NewReader(os.Stdin).ReadString('\n') },
}

// readPrivate reads a file that only its owner may read.
func readPrivate(path string) (string, error) { return config.ReadSecret(config.HostEnv(), "", path) }

func runBackup(ctx context.Context, env *Env, args []string) int {
	fs := NewFlagSet(env, "backup", "cli.backup.usage")
	out := fs.String("out", "", env.Loc.T("cli.backup.flag.out"))
	calls := fs.Bool("with-calls", false, env.Loc.T("cli.backup.flag.with_calls"))
	secrets := fs.Bool("with-secrets", false, env.Loc.T("cli.backup.flag.with_secrets"))
	recipient := fs.String("recipient", "", env.Loc.T("cli.backup.flag.recipient"))
	passphrase := fs.String("passphrase-file", "", env.Loc.T("cli.backup.flag.passphrase_file"))
	file := configFlags(env, fs)
	maint := maintenanceFlag(env, fs)
	if code, ok := ParseFlags(env, fs, args); !ok {
		return code
	}
	if fs.NArg() > 0 || *out == "" || *recipient != "" && *passphrase != "" {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.backup.usage"))
		return ExitUsage
	}
	f := file()
	c, err := config.LoadMode(f.path, f.standalone)
	if err != nil {
		printCollectorConfigErrors(env, f.path, err)
		return CollectorExitConfig
	}
	maint(c)
	if errs := config.CheckMaintenance(c, config.HostEnv()); len(errs) > 0 {
		printCollectorConfigErrors(env, f.path, errs)
		return CollectorExitConfig
	}
	o := backup.Options{Config: c, ConfigPath: f.path, Env: config.HostEnv(), Calls: *calls, Secrets: *secrets}
	if o.Recipient, err = recipientOf(*recipient, *passphrase); err != nil {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.backup.key_error", err))
		return ExitUsage
	}

	var rep *backup.Report
	info := env.Stdout
	if *out == "-" {
		if o, ok := env.Stdout.(*os.File); ok && term.IsTerminal(int(o.Fd())) {
			fmt.Fprintln(env.Stderr, env.Loc.T("cli.backup.to_terminal"))
			return ExitUsage
		}
		info = env.Stderr
		rep, err = backup.Write(ctx, env.Stdout, o)
	} else {
		rep, err = backup.WriteFile(ctx, *out, o)
	}
	if err != nil {
		return Fail(env, err, CollectorExitRuntime)
	}
	if o.Recipient == nil {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.backup.warning"))
		kinds := []string{"ca_key", "tokens", "api_tokens", "accounts", "access", "config"}
		if *secrets {
			kinds = append(kinds, "credentials")
		}
		if *calls {
			kinds = append(kinds, "calls")
		}
		for _, k := range kinds {
			fmt.Fprintln(env.Stderr, "  - "+env.Loc.T("cli.backup.secret."+k))
		}
	}
	fmt.Fprintln(info, env.Loc.T("cli.backup.done", *out, rep.Entries, rep.Bytes>>10))
	if !*calls && c.Storage.Backend != config.BackendMemory {
		fmt.Fprintln(info, env.Loc.T("cli.backup.without_calls"))
	}
	if len(rep.LeftOut) > 0 {
		fmt.Fprintln(info, env.Loc.T("cli.backup.left_out"))
		printKeyFiles(info, rep.LeftOut)
	}
	if l := c.AlertSecretNames(); len(l) > 0 {
		fmt.Fprintln(info, env.Loc.T("cli.backup.alert_secrets"))
		for _, s := range l {
			fmt.Fprintln(info, "  "+s)
		}
	}
	return ExitOK
}

func printTokens(w io.Writer, l []access.Token) {
	for i := range l {
		fmt.Fprintf(w, "  %s  %s\n", l[i].ID, l[i].Name)
	}
}

func printKeyFiles(w io.Writer, l []backup.KeyFile) {
	for _, f := range l {
		fmt.Fprintf(w, "  %s: %s\n", f.Key, f.Path)
	}
}

// recipientOf returns the key of an encrypted backup; nil without one. A
// public key is no secret and may be an argument.
func recipientOf(key, passphraseFile string) (age.Recipient, error) {
	switch {
	case key != "":
		// Backups can be kept for years: the keys that a quantum computer
		// could open are not accepted.
		l, err := age.ParsePostQuantumRecipients(strings.NewReader(key))
		if err != nil {
			return nil, errors.New("--recipient: not a post-quantum age public key (age1pq…)") // not the value: it could be a private one
		}
		return l[0], nil
	case passphraseFile != "":
		p, err := readPrivate(passphraseFile)
		if err != nil {
			return nil, err
		}
		return age.NewScryptRecipient(p)
	}
	return nil, nil
}

func runRestore(ctx context.Context, env *Env, args []string) int {
	fs := NewFlagSet(env, "restore", "cli.restore.usage")
	in := fs.String("in", "", env.Loc.T("cli.restore.flag.in"))
	identity := fs.String("identity-file", "", env.Loc.T("cli.restore.flag.identity_file"))
	passphrase := fs.String("passphrase-file", "", env.Loc.T("cli.restore.flag.passphrase_file"))
	replace := fs.Bool("replace", false, env.Loc.T("cli.restore.flag.replace"))
	yes := fs.Bool("yes", false, env.Loc.T("cli.restore.flag.yes"))
	verifyOnly := fs.Bool("verify-only", false, env.Loc.T("cli.restore.flag.verify_only"))
	file := configFlags(env, fs)
	maint := maintenanceFlag(env, fs)
	if code, ok := ParseFlags(env, fs, args); !ok {
		return code
	}
	if fs.NArg() > 0 || *in == "" || *identity != "" && *passphrase != "" {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.restore.usage"))
		return ExitUsage
	}
	r, err := os.Open(*in)
	if err != nil {
		return Fail(env, err, CollectorExitRuntime)
	}
	defer r.Close()
	ids, err := identitiesOf(env, r, *identity, *passphrase)
	if err != nil {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.backup.key_error", err))
		return ExitUsage
	}
	a, err := backup.Verify(ctx, r, ids)
	if err != nil {
		return failRestore(env, err)
	}
	fmt.Fprintln(env.Stdout, env.Loc.T("cli.restore.verified", *in, a.Header.CreatedAt.Format(time.RFC3339), a.Header.Aztarn, a.Header.Engine, a.Header.Schema, len(a.Entries), a.Bytes()>>10))
	if !a.Header.Options.Calls {
		fmt.Fprintln(env.Stdout, env.Loc.T("cli.backup.without_calls"))
	}
	if *verifyOnly {
		return ExitOK
	}

	t := &backup.Target{Replace: *replace, Actor: actor()}
	if t.Config, t.ConfigPath, err = restoreConfig(a, file()); err != nil {
		printCollectorConfigErrors(env, t.ConfigPath, err)
		return CollectorExitConfig
	}
	t.Env = a.Env(config.HostEnv(), t.Config)
	maint(t.Config)
	if errs := config.CheckMaintenance(t.Config, t.Env); len(errs) > 0 {
		printCollectorConfigErrors(env, t.ConfigPath, errs)
		return CollectorExitConfig
	}
	if err := t.Open(ctx, a); err != nil {
		if errors.Is(err, backup.ErrEngine) {
			fmt.Fprintln(env.Stderr, env.Loc.T("cli.restore.engine", a.Header.Engine, t.Config.Storage.Backend))
			return CollectorExitRuntime
		}
		return failRestore(env, storageError(err))
	}
	defer t.Close()
	empty, err := t.Empty(ctx)
	if err != nil {
		return failRestore(env, storageError(err))
	}
	if !empty && *replace && !*yes && !confirmReplace(env, t.Config) {
		return CollectorExitRuntime
	}
	res, err := t.Restore(ctx)
	if err != nil {
		return failRestore(env, storageError(err))
	}
	say := func(key string, args ...any) { fmt.Fprintln(env.Stdout, env.Loc.T("cli.restore."+key, args...)) }
	say("done", t.Config.State.Dir)
	if res.ConfigCopy != "" {
		say("config_kept", t.ConfigPath, res.ConfigCopy)
	}
	if res.AuditKept != "" {
		say("audit_kept", res.AuditKept)
	}
	if res.AccessKept != "" {
		say("access_kept", res.AccessKept)
	}
	tokens := func(key string, list []access.Token) {
		if len(list) > 0 {
			say(key, len(list))
			printTokens(env.Stdout, list)
		}
	}
	tokens("tokens_revoked", res.TokensRevoked)
	tokens("tokens_valid", res.TokensValid)
	tokens("tokens_renewed", res.TokensRenewed)
	tokens("tokens_expired", res.TokensExpired)
	if len(res.TokensExpired) > 0 {
		say("tokens_renew")
	}
	if l := res.AccountsDisabled; len(l) > 0 {
		say("accounts_disabled", strings.Join(l, ", "))
	}
	if l := res.AccountsDeleted; len(l) > 0 {
		say("accounts_deleted", strings.Join(l, ", "))
	}
	if res.AlertsEnded > 0 {
		say("alerts_ended", res.AlertsEnded)
	}
	if len(res.Missing) > 0 {
		say("missing")
		printKeyFiles(env.Stdout, res.Missing)
	}
	return ExitOK
}

// restoreConfig returns the configuration that decides where a backup goes:
// the file of this host, or else the one of the backup.
func restoreConfig(a *backup.Archive, f configFile) (*config.Config, string, error) {
	if fileExists(f.path) {
		c, err := config.LoadMode(f.path, f.standalone)
		return c, f.path, err
	}
	standalone := f.standalone || a.Header.Options.Standalone
	if standalone && f.path == config.DefaultPath {
		f.path = config.StandalonePath
	}
	parse := config.Parse
	if standalone {
		parse = config.ParseStandalone
	}
	c, err := parse(a.Config, config.HostEnv())
	return c, f.path, err
}

func identitiesOf(env *Env, r io.ReadSeeker, identity, passphrase string) ([]age.Identity, error) {
	var phrase string
	switch {
	case identity != "":
		s, err := readPrivate(identity)
		if err != nil {
			return nil, err
		}
		ids, err := age.ParseIdentities(strings.NewReader(s))
		if err != nil {
			return nil, errors.New("--identity-file: not an age identity file") // not the content
		}
		return ids, nil
	case passphrase != "":
		s, err := readPrivate(passphrase)
		if err != nil {
			return nil, err
		}
		phrase = s
	default:
		enc, err := backup.Encrypted(r)
		if err != nil || !enc || !operator.terminal() {
			return nil, err // Verify tells that a key is needed
		}
		fmt.Fprint(env.Stderr, env.Loc.T("cli.restore.passphrase"))
		s, err := operator.password()
		fmt.Fprintln(env.Stderr)
		if err != nil {
			return nil, err
		}
		phrase = strings.TrimSpace(s) // as from a file
	}
	id, err := age.NewScryptIdentity(phrase)
	if err != nil {
		return nil, err
	}
	return []age.Identity{id}, nil
}

// confirmReplace asks for the name of the host, so that nobody replaces the
// data of another one by mistake.
func confirmReplace(env *Env, c *config.Config) bool {
	host, err := os.Hostname()
	if err != nil || !operator.terminal() {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.restore.needs_yes"))
		return false
	}
	fmt.Fprint(env.Stderr, env.Loc.T("cli.restore.confirm", c.State.Dir, host))
	if s, err := operator.line(); err != nil || strings.TrimSpace(s) != host {
		fmt.Fprintln(env.Stderr, env.Loc.T("cli.restore.not_confirmed"))
		return false
	}
	return true
}

func actor() state.Actor {
	a := state.Actor{Kind: state.ActorProcess, UID: uint32(max(os.Getuid(), 0)), User: "unknown"} // -1 on Windows
	if u, err := user.Current(); err == nil {
		a.User = u.Username
	}
	return a
}

func failRestore(env *Env, err error) int {
	exit := CollectorExitRuntime
	switch {
	case errcode.Is(err, errcode.CollectorAuditUnwritable):
		exit = CollectorExitAudit
	case errcode.Is(err, errcode.StorageTargetNotEmpty):
		exit = RestoreExitNotEmpty
	case errcode.Is(err, errcode.StorageBackupDamaged):
		exit = RestoreExitDamaged
	}
	Fail(env, err, exit)
	if e, ok := errors.AsType[*errcode.Error](err); ok && exit == RestoreExitDamaged && e.Unwrap() != nil {
		fmt.Fprintln(env.Stderr, "  "+e.Unwrap().Error())
	}
	return exit
}
