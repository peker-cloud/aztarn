// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package session

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// MaxPreferences is how many identities have preferences (data-model.md).
const MaxPreferences = 1000

// Themes and PageSizes are what a person can choose, besides the default.
var (
	Themes    = []string{"light", "dark"}
	PageSizes = []int{25, 50, 100, 200}
)

// Choice is what a person prefers. An empty language, zone or theme is that
// of the browser.
type Choice struct {
	Language  string
	Zone      string // IANA name
	Theme     string
	PageSize  int
	Shortcuts bool
	// Assistance is one of definitions.Levels; empty for the default of the
	// installation. A level over its maximum stays chosen, and shows less.
	Assistance string
}

// DefaultChoice is that of who chose nothing.
var DefaultChoice = Choice{PageSize: 50, Shortcuts: true}

// zoneName is compiled when it is first used, as an agent has it too.
var zoneName = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_+/-]{0,63}$`) })

// ValidZone tells whether a time zone can be chosen. The names have to mean
// the same to the browser, which does not know every file of a system.
func ValidZone(name string) bool {
	if !zoneName().MatchString(name) || name == "Local" || name == "Factory" || strings.HasPrefix(name, "posix") || strings.HasPrefix(name, "right/") {
		return false
	}
	_, err := time.LoadLocation(name)
	return err == nil
}

// Check returns AZ-1405 for a value that is not accepted.
func (c *Choice) Check() error {
	refuse := func(key string) error { return errcode.New(errcode.PreferenceInvalid, errcode.Say(key)) }
	switch {
	case c.Language != "" && !slices.Contains(i18n.Languages, c.Language):
		return refuse(i18n.Key("preferences.error.language"))
	case c.Zone != "" && !ValidZone(c.Zone):
		return refuse(i18n.Key("preferences.error.zone"))
	case c.Theme != "" && !slices.Contains(Themes, c.Theme):
		return refuse(i18n.Key("preferences.error.theme"))
	case !slices.Contains(PageSizes, c.PageSize):
		return refuse(i18n.Key("preferences.error.page_size"))
	case c.Assistance != "" && !slices.Contains(definitions.Levels, c.Assistance):
		return refuse(i18n.Key("preferences.error.assistance"))
	}
	return nil
}

// Names of the values in the file.
const (
	inLanguage   = "language"
	inZone       = "zone"
	inTheme      = "theme"
	inPageSize   = "page_size"
	inShortcuts  = "shortcuts"
	inIdentity   = "identity"
	inAssistance = "assistance"
)

// chosen are the preferences of one identity, as in the file. What this
// version does not know stays there, for the version that does.
type chosen struct {
	owner  Owner
	values map[string]json.RawMessage
}

// value reads one, or its default when it is absent or not known here.
func value[T any](x *chosen, name string, or T, known func(T) bool) T {
	var v T
	if b, ok := x.values[name]; !ok || json.Unmarshal(b, &v) != nil || !known(v) {
		return or
	}
	return v
}

func (x *chosen) choice() Choice {
	d := DefaultChoice
	return Choice{
		Language:   value(x, inLanguage, d.Language, func(s string) bool { return slices.Contains(i18n.Languages, s) }),
		Zone:       value(x, inZone, d.Zone, ValidZone),
		Theme:      value(x, inTheme, d.Theme, func(s string) bool { return slices.Contains(Themes, s) }),
		PageSize:   value(x, inPageSize, d.PageSize, func(n int) bool { return slices.Contains(PageSizes, n) }),
		Shortcuts:  value(x, inShortcuts, d.Shortcuts, func(bool) bool { return true }),
		Assistance: value(x, inAssistance, d.Assistance, func(s string) bool { return slices.Contains(definitions.Levels, s) }),
	}
}

// change writes a value when it is another one. One that is not known here
// was shown as its default, and stays unless somebody chooses.
func change[T comparable](to map[string]json.RawMessage, name string, was, now, or T) error {
	if was == now {
		return nil
	}
	if now == or {
		delete(to, name)
		return nil
	}
	b, err := json.Marshal(now)
	to[name] = b
	return err
}

// PreferenceOptions configure Preferences.
type PreferenceOptions struct {
	State state.State
	// Current returns who an identity is now, false once it is not valid.
	Current func(Owner) (*access.Identity, bool)
	// Gone tells whether an identity does not come back: a token that is
	// revoked or not listed, or an account that was deleted. A token that
	// expired can be renewed, and finds its preferences again.
	Gone func(Owner) bool
	// Expired returns when each token that is not valid any more ended.
	Expired func() map[string]time.Time
	Log     *slog.Logger
}

// Preferences keeps what each identity chose. A change is written before it
// takes effect.
type Preferences struct {
	o   PreferenceOptions
	mu  sync.Mutex
	all []*chosen // the last one that changed is at the end; never changed in place
}

// OpenPreferences reads the preferences, and deletes those of tokens that
// are gone since the collector stopped. A file that cannot be read does not
// stop the collector: everybody has the defaults.
func OpenPreferences(o PreferenceOptions) (*Preferences, error) {
	p := &Preferences{o: o}
	b, err := o.State.ReadSecret(state.FilePreferences)
	if errors.Is(err, fs.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return nil, err
	}
	var list []map[string]json.RawMessage
	if err := json.Unmarshal(b, &list); err != nil {
		o.Log.Warn("the file of preferences is not valid: everybody has the defaults", "file", state.FilePreferences, "error", err)
		return p, nil
	}
	for _, values := range list {
		x := &chosen{values: values}
		if json.Unmarshal(values[inIdentity], &x.owner) != nil || x.owner.ID == "" {
			continue
		}
		p.all = append(p.all, x)
	}
	kept := slices.DeleteFunc(slices.Clone(p.all), func(x *chosen) bool { return o.Gone(x.owner) })
	if len(kept) < len(p.all) {
		if err := p.save(kept); err != nil {
			return nil, err
		}
	}
	return p, nil
}

// save writes the preferences; p.mu is held.
func (p *Preferences) save(all []*chosen) error {
	list := make([]map[string]json.RawMessage, len(all))
	for i, x := range all {
		list[i] = x.values
	}
	b, err := json.Marshal(list)
	if err == nil {
		err = p.o.State.WriteSecret(state.FilePreferences, append(b, '\n'))
	}
	if err == nil {
		p.all = all
	}
	return err
}

func (p *Preferences) index(o Owner) int {
	return slices.IndexFunc(p.all, func(x *chosen) bool { return x.owner == o })
}

// Get returns what who chose.
func (p *Preferences) Get(who *access.Identity) Choice {
	p.mu.Lock()
	defer p.mu.Unlock()
	if i := p.index(who.Ref()); i >= 0 {
		return p.all[i].choice()
	}
	// The screen of a token is as that of its owner until it has its own.
	if holder, _ := who.Holder(); holder != who.Ref() {
		if i := p.index(holder); i >= 0 {
			return p.all[i].choice()
		}
	}
	return DefaultChoice
}

// Pass gives the preferences of a token to the person who gets it, when they
// have none (008 FR-024). Otherwise the token keeps them, for its screen.
func (p *Preferences) Pass(from, to Owner) {
	p.mu.Lock()
	defer p.mu.Unlock()
	i := p.index(from)
	if i < 0 || p.index(to) >= 0 {
		return
	}
	id, err := json.Marshal(to)
	if err != nil {
		return
	}
	next, x := slices.Clone(p.all), &chosen{owner: to, values: maps.Clone(p.all[i].values)}
	x.values[inIdentity] = id
	next[i] = x
	if p.save(next) != nil {
		p.all = next // the next change writes it
	}
}

// Set keeps what who chose. AZ-1405 tells that a value is not accepted.
func (p *Preferences) Set(who *access.Identity, c Choice) error {
	if err := c.Check(); err != nil {
		return err
	}
	owner := who.Ref()
	p.mu.Lock()
	defer p.mu.Unlock()
	// EndOf waits for the lock, so what a valid identity keeps here is
	// deleted when it ends.
	if _, ok := p.o.Current(owner); !ok {
		return errcode.New(errcode.APIUnauthenticated)
	}
	next, x := slices.Clone(p.all), &chosen{owner: owner, values: map[string]json.RawMessage{}}
	if i := p.index(owner); i >= 0 {
		maps.Copy(x.values, p.all[i].values)
		next = slices.Delete(next, i, i+1)
	}
	was, d := x.choice(), DefaultChoice
	if was == c {
		return nil
	}
	id, err := json.Marshal(owner)
	x.values[inIdentity] = id
	if err := errors.Join(
		err, change(x.values, inLanguage, was.Language, c.Language, d.Language), change(x.values, inZone, was.Zone, c.Zone, d.Zone), change(x.values, inTheme, was.Theme, c.Theme, d.Theme),
		change(x.values, inPageSize, was.PageSize, c.PageSize, d.PageSize), change(x.values, inShortcuts, was.Shortcuts, c.Shortcuts, d.Shortcuts), change(x.values, inAssistance, was.Assistance, c.Assistance, d.Assistance),
	); err != nil {
		return err
	}
	if len(next) >= MaxPreferences {
		next = p.without(next, len(next)-MaxPreferences+1)
	}
	return p.save(append(next, x))
}

// without takes n out: those of the tokens that ended first, and then those
// that nobody changed for the longest time.
func (p *Preferences) without(all []*chosen, n int) []*chosen {
	ended := p.o.Expired()
	when := func(x *chosen) (time.Time, bool) {
		t, ok := ended[x.owner.ID]
		return t, ok && x.owner.Kind == access.KindToken
	}
	order := slices.Clone(all)
	slices.SortStableFunc(order, func(a, b *chosen) int {
		at, aEnded := when(a)
		bt, bEnded := when(b)
		switch {
		case aEnded && bEnded:
			return at.Compare(bt)
		case aEnded:
			return -1
		case bEnded:
			return 1
		}
		return 0
	})
	return slices.DeleteFunc(all, func(x *chosen) bool { return slices.Contains(order[:n], x) })
}

// EndOf deletes the preferences of an identity that does not come back. When
// the file cannot be written, the next start deletes them.
func (p *Preferences) EndOf(who Owner, why access.TokenState) int {
	if !why.Forever() {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	i := p.index(who)
	if i < 0 {
		return 0
	}
	kept := slices.Delete(slices.Clone(p.all), i, i+1)
	if p.save(kept) != nil {
		p.all = kept
	}
	return 1
}
