// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package definitions

import (
	"fmt"
	"maps"
	"math"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// Limits (data-model.md Bounds).
const (
	MaxBytes        = 3 << 19 // 1.5 MiB, of which the alert rules have MaxAlertBytes
	MaxTrunks       = 500
	MaxMatches      = 64
	MaxPorts        = 16
	MaxNodes        = 64
	MaxDestinations = 200
	MaxPrefixes     = 200
	MaxNumbers      = 100
	MaxTrunkNumbers = 50
	MaxProfiles     = 20
	MaxOverrides    = 1000
	MaxLabel        = 100
	MaxPriority     = 1000
	DefaultPriority = 100
	MaxMinimumCalls = 1_000_000

	maxNode   = 128
	maxHeader = 256
	maxDigits = 32
	maxRemove = 16
	maxAdd    = 16
)

// Error is a value that is not accepted.
type Error struct {
	// Path of the value, as in trunks[0].matches[2].network; empty for the
	// document.
	Path string
	Key  string
	Args []any
	// Limit: the value is accepted, but there are too many.
	Limit bool
}

// Localized says why, without the path.
func (e *Error) Localized(l i18n.Localizer) string { return l.T(e.Key, e.Args...) }

// Errors are all the values that are not accepted, in the order of the
// document.
type Errors []Error

// Error implements error, in English.
func (e Errors) Error() string {
	var out []string
	for i := range e {
		s := e[i].Localized(i18n.For(i18n.Fallback))
		if e[i].Path != "" {
			s = e[i].Path + ": " + s
		}
		out = append(out, s)
	}
	return strings.Join(out, "; ")
}

// Err is AZ-1503 when only limits were passed, and AZ-1501 otherwise.
func (e Errors) Err() error {
	if len(e) == 0 {
		return nil
	}
	var paths []string
	code := errcode.DefinitionsLimit
	for i := range e {
		if !e[i].Limit {
			code = errcode.DefinitionsInvalid
		}
		if p := e[i].Path; len(paths) < 5 && p != "" && !slices.Contains(paths, p) {
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 {
		paths = []string{"JSON"}
	}
	return errcode.Wrap(code, e, strings.Join(paths, ", "))
}

var (
	nameRe   = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`) })
	headerRe = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile("^[A-Za-z0-9.!%*_+`'~-]{1,64}$") })
)

// Reserved names: calls without a trunk or group, and those over the limit
// of combinations.
var Reserved = []string{"none", "other"}

// Validate returns AZ-1501, or AZ-1503 for a limit, with every value that is
// not accepted.
func Validate(d *Document) error {
	v := &validator{}
	if d.Format != Format {
		v.add("format", i18n.Key("definitions.error.format"), Format)
	}
	if d.Version < 0 {
		v.add("version", i18n.Key("definitions.error.range"), 0, int64(math.MaxInt64))
	}
	v.trunks(d.Trunks)
	v.destinations(d.Destinations)
	v.numbers("numbers", d.Numbers, MaxNumbers)
	v.profiles(d)
	v.rules("rules", d.Rules)
	trunk := map[string]bool{}
	for i := range d.Trunks {
		trunk[d.Trunks[i].Name] = true
	}
	v.overrides(d.Overrides, trunk, d.Tenants)
	v.metrics("metrics.all", d.Metrics.All)
	for _, name := range slices.Sorted(maps.Keys(d.Metrics.Trunks)) {
		path := "metrics.trunks." + name
		if !trunk[name] {
			v.add(path, i18n.Key("definitions.error.trunk"))
		}
		v.metrics(path, d.Metrics.Trunks[name])
	}
	v.assistance(&d.Assistance)
	v.correlation(&d.Correlation, trunk)
	v.tenants(d.Tenants, trunk)
	v.alerts(&d.Alerts)
	return v.errs.Err()
}

type validator struct{ errs Errors }

func tooLarge() Errors {
	return Errors{{Key: i18n.Key("definitions.error.too_large"), Args: []any{number64(float64(MaxBytes) / (1 << 20))}, Limit: true}}
}

func (v *validator) add(path, key string, args ...any) {
	v.errs = append(v.errs, Error{Path: path, Key: key, Args: args})
}

func (v *validator) most(path string, n, limit int) {
	if n > limit {
		v.errs = append(v.errs, Error{Path: path, Key: i18n.Key("definitions.error.limit"), Args: []any{limit}, Limit: true})
	}
}

func (v *validator) between(path string, n, low, high int) {
	if n < low || n > high {
		v.add(path, i18n.Key("definitions.error.range"), low, high)
	}
}

// name checks the name of a trunk, a group or a profile, and that there is
// only one with it.
func (v *validator) name(path, name string, reserved []string, seen map[string]bool) {
	switch {
	case !nameRe().MatchString(name):
		v.add(path, i18n.Key("definitions.error.name"))
	case slices.Contains(reserved, name):
		v.add(path, i18n.Key("definitions.error.reserved"), name)
	case seen[name]:
		v.add(path, i18n.Key("definitions.error.repeated"), name)
	}
	seen[name] = true
}

func printable(s string, most int) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= most && !strings.ContainsFunc(s, unicode.IsControl)
}

func (v *validator) trunks(list []Trunk) {
	v.most("trunks", len(list), MaxTrunks)
	seen := map[string]bool{}
	for i := range list {
		t, path := &list[i], fmt.Sprintf("trunks[%d]", i)
		v.name(path+".name", t.Name, Reserved, seen)
		if !printable(t.Label, MaxLabel) {
			v.add(path+".label", i18n.Key("definitions.error.text"), MaxLabel)
		}
		if t.Priority != nil {
			v.between(path+".priority", *t.Priority, 0, MaxPriority)
		}
		if len(t.Matches) == 0 {
			v.add(path+".matches", i18n.Key("definitions.error.empty"))
		}
		v.most(path+".matches", len(t.Matches), MaxMatches)
		for j := range t.Matches {
			v.match(fmt.Sprintf("%s.matches[%d]", path, j), &t.Matches[j])
		}
		v.numbers(path+".numbers", t.Numbers, MaxTrunkNumbers)
	}
}

func (v *validator) match(path string, m *Match) {
	if _, err := ParseNetwork(m.Network); err != nil {
		v.add(path+".network", i18n.Key("definitions.error.network"))
	}
	v.most(path+".ports", len(m.Ports), MaxPorts)
	for i, p := range m.Ports {
		if _, _, err := ParsePorts(p); err != nil {
			v.add(fmt.Sprintf("%s.ports[%d]", path, i), i18n.Key("definitions.error.ports"))
		}
	}
	v.most(path+".nodes", len(m.Nodes), MaxNodes)
	for i, n := range m.Nodes {
		if n == "" || !printable(n, maxNode) {
			v.add(fmt.Sprintf("%s.nodes[%d]", path, i), i18n.Key("definitions.error.text"), maxNode)
		}
	}
	if h := m.Header; h != nil {
		if !headerRe().MatchString(h.Name) {
			v.add(path+".header.name", i18n.Key("definitions.error.header_name"))
		}
		if (h.Equals == "") == (h.Prefix == "") {
			v.add(path+".header", i18n.Key("definitions.error.header_value"))
		}
		if !printable(h.Equals+h.Prefix, maxHeader) {
			v.add(path+".header", i18n.Key("definitions.error.text"), maxHeader)
		}
	}
}

// ParseNetwork reads an address or a network in CIDR form.
func ParseNetwork(s string) (netip.Prefix, error) {
	if !strings.Contains(s, "/") {
		a, err := netip.ParseAddr(s)
		if err != nil {
			return netip.Prefix{}, err
		}
		a = a.WithZone("").Unmap()
		return netip.PrefixFrom(a, a.BitLen()), nil
	}
	p, err := netip.ParsePrefix(s)
	if err != nil {
		return p, err
	}
	if p.Addr().Is4In6() {
		if p.Bits() < 96 {
			return p, fmt.Errorf("%s: neither IPv4 nor IPv6", s)
		}
		p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
	}
	return p.Masked(), nil
}

// ParsePorts reads one port, or two with a hyphen.
func ParsePorts(s string) (from, to uint16, err error) {
	a, b, both := strings.Cut(s, "-")
	if !both {
		b = a
	}
	x, err1 := strconv.ParseUint(a, 10, 16)
	y, err2 := strconv.ParseUint(b, 10, 16)
	if err1 != nil || err2 != nil || x == 0 || x > y {
		return 0, 0, fmt.Errorf("ports %q", s)
	}
	return uint16(x), uint16(y), nil
}

func digits(s string) bool { return strings.Trim(s, "0123456789") == "" }

func (v *validator) destinations(list []Destination) {
	v.most("destinations", len(list), MaxDestinations)
	seen, prefixes := map[string]bool{}, map[string]bool{}
	for i := range list {
		d, path := &list[i], fmt.Sprintf("destinations[%d]", i)
		v.name(path+".name", d.Name, Reserved, seen)
		if len(d.Prefixes) == 0 {
			v.add(path+".prefixes", i18n.Key("definitions.error.empty"))
		}
		v.most(path+".prefixes", len(d.Prefixes), MaxPrefixes)
		for j, p := range d.Prefixes {
			at := fmt.Sprintf("%s.prefixes[%d]", path, j)
			switch {
			case p == "" || len(p) > maxDigits || !digits(p):
				v.add(at, i18n.Key("definitions.error.digits"), maxDigits)
			case prefixes[p]:
				v.add(at, i18n.Key("definitions.error.repeated"), p)
			}
			prefixes[p] = true
		}
	}
}

func (v *validator) numbers(path string, list []NumberRule, limit int) {
	v.most(path, len(list), limit)
	for i := range list {
		r, path := &list[i], fmt.Sprintf("%s[%d]", path, i)
		v.option(path+".side", r.Side, []string{SideCaller, SideCallee, SideBoth})
		if len(r.Prefix) > maxDigits || !digits(r.Prefix) {
			v.add(path+".prefix", i18n.Key("definitions.error.digits"), maxDigits)
		}
		if r.MinLength != 0 {
			v.between(path+".min_length", r.MinLength, 1, maxDigits)
		}
		if r.MaxLength != 0 {
			v.between(path+".max_length", r.MaxLength, max(r.MinLength, 1), maxDigits)
		}
		v.between(path+".remove", r.Remove, 0, maxRemove)
		if len(r.Add) > maxAdd || !digits(r.Add) {
			v.add(path+".add", i18n.Key("definitions.error.digits"), maxAdd)
		}
	}
}

func (v *validator) option(path, value string, options []string) bool {
	ok := slices.Contains(options, value)
	if !ok {
		v.add(path, i18n.Key("definitions.error.option"), strings.Join(options, ", "))
	}
	return ok
}

func (v *validator) profiles(d *Document) {
	v.most("profiles", len(d.Profiles), MaxProfiles)
	seen := map[string]bool{}
	for i := range d.Profiles {
		p, path := &d.Profiles[i], fmt.Sprintf("profiles[%d]", i)
		v.name(path+".name", p.Name, ProductProfiles, seen)
		v.option(path+".base", p.Base, ProductProfiles)
		v.rules(path+".rules", p.Rules)
	}
	if d.Profile != "" && !slices.Contains(ProductProfiles, d.Profile) && !seen[d.Profile] {
		v.add("profile", i18n.Key("definitions.error.profile"))
	}
}

func (v *validator) rules(path string, rules map[string]RuleChange) {
	for _, id := range slices.Sorted(maps.Keys(rules)) {
		c, path := rules[id], path+"."+id
		i := RuleIndex(id)
		if i < 0 {
			v.add(path, i18n.Key("definitions.error.rule"))
			continue
		}
		if _, ok := writeq.ParseSeverity(c.Severity); c.Severity != "" && !ok {
			v.add(path+".severity", i18n.Key("definitions.error.option"), "info, notice, warning, critical")
		}
		for _, name := range slices.Sorted(maps.Keys(c.Parameters)) {
			path := path + ".parameters." + name
			j := Rules[i].ParamIndex(name)
			if j < 0 {
				v.add(path, i18n.Key("definitions.error.parameter"))
				continue
			}
			p := &Rules[i].Params[j]
			if _, ok := p.Read(c.Parameters[name]); ok {
				continue
			}
			switch p.Kind {
			case Choice:
				v.add(path, i18n.Key("definitions.error.option"), strings.Join(p.Options, ", "))
			case Flag:
				v.add(path, i18n.Key("definitions.error.option"), "true, false")
			case Count:
				v.add(path, i18n.Key("definitions.error.whole"), number64(p.Min), number64(p.Max))
			default:
				v.add(path, i18n.Key("definitions.error.range"), number64(p.Min), number64(p.Max))
			}
		}
	}
}

func number64(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// Read returns the number for a value of the document, and whether the
// parameter takes it.
func (p *Param) Read(v any) (float64, bool) {
	switch p.Kind {
	case Choice:
		s, _ := v.(string)
		i := slices.Index(p.Options, s)
		return float64(i), i >= 0
	case Flag:
		b, ok := v.(bool)
		if b {
			return 1, ok
		}
		return 0, ok
	}
	f, ok := v.(float64)
	return f, ok && f >= p.Min && f <= p.Max && (p.Kind != Count || f == math.Trunc(f))
}

// Write is the opposite of Read.
func (p *Param) Write(f float64) any {
	switch p.Kind {
	case Choice:
		return p.Options[int(f)]
	case Flag:
		return f != 0
	}
	return f
}

func (v *validator) overrides(list []Override, trunk map[string]bool, tenants []Tenant) {
	v.most("overrides", len(list), MaxOverrides)
	seen := map[Scope]bool{}
	for i := range list {
		o, path := &list[i], fmt.Sprintf("overrides[%d]", i)
		switch s := o.Scope; {
		case !exactlyOne(s.Tenant, s.Node, s.Trunk):
			v.add(path+".scope", i18n.Key("definitions.error.scope"))
		case s.Trunk != "" && !trunk[s.Trunk]:
			v.add(path+".scope.trunk", i18n.Key("definitions.error.trunk"))
		case s.Tenant != "" && !slices.ContainsFunc(tenants, func(t Tenant) bool { return t.Name == s.Tenant }):
			v.add(path+".scope.tenant", i18n.Key("definitions.error.no_tenant"))
		case !printable(s.Node, maxNode):
			v.add(path+".scope.node", i18n.Key("definitions.error.text"), maxNode)
		case seen[s]:
			v.add(path+".scope", i18n.Key("definitions.error.repeated"), s.Tenant+s.Node+s.Trunk)
		}
		seen[o.Scope] = true
		v.rules(path+".rules", o.Rules)
	}
}

func (v *validator) metrics(path string, list map[string]MetricChange) {
	for _, name := range slices.Sorted(maps.Keys(list)) {
		c, path := list[name], path+"."+name
		i := MetricIndex(name)
		if i < 0 {
			v.add(path, i18n.Key("definitions.error.metric"))
			continue
		}
		m := &ViewMetrics[i]
		for _, x := range []struct {
			name  string
			value *float64
		}{{".warning", c.Warning}, {".critical", c.Critical}} {
			if x.value != nil && !(*x.value >= m.Min && *x.value <= m.Max) {
				v.add(path+x.name, i18n.Key("definitions.error.range"), number64(m.Min), number64(m.Max))
			}
		}
		// The other one may come from the defaults.
		first, second := c.Warning, c.Critical
		if first == nil {
			first = m.First
		}
		if second == nil {
			second = m.Second
		}
		if first != nil && second != nil && *first != *second && (*second < *first) != m.Under {
			v.add(path+".critical", i18n.Key("definitions.error.order"), number64(*first))
		}
		if c.MinimumCalls != nil {
			v.between(path+".minimum_calls", *c.MinimumCalls, 1, MaxMinimumCalls)
		}
	}
}

func (v *validator) assistance(a *Assistance) {
	if a.Default != "" && !v.option("assistance.default", a.Default, Levels) || a.Maximum != "" && !v.option("assistance.maximum", a.Maximum, Levels) {
		return
	}
	if x := (&Set{doc: &Document{Assistance: *a}}).Assistance(); slices.Index(Levels, x.Default) > slices.Index(Levels, x.Maximum) {
		v.add("assistance.default", i18n.Key("definitions.error.level"), x.Maximum)
	}
}

func exactlyOne(names ...string) bool {
	n := 0
	for _, x := range names {
		if x != "" {
			n++
		}
	}
	return n == 1
}
