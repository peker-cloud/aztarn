// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package definitions

import (
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// Limits of the section (spec 007 data-model.md Definitions).
const (
	MaxHeaders       = 16
	MaxHosts         = 200
	MaxHostAddresses = 16
	minHostAddresses = 2
)

// Correlation is how the legs of a call are found. What nobody set is
// absent, and the product decides it.
type Correlation struct {
	// Methods that are on or off, by name.
	Methods map[string]bool `json:"methods,omitempty"`
	// Headers replaces the list of the product, also with an empty one.
	Headers     []IdentifierHeader `json:"headers,omitzero"`
	Hosts       []Host             `json:"hosts,omitempty"`
	Fingerprint MediaLimits        `json:"fingerprint,omitzero"`
	Similarity  SimilarityLimits   `json:"similarity,omitzero"`
}

// IdentifierHeader is a header whose value names a call.
type IdentifierHeader struct {
	Name         string   `json:"name"`
	Compare      string   `json:"compare,omitempty"` // text (the default) or session_id
	IgnoreTrunks []string `json:"ignore_trunks,omitempty"`
}

// Host has several addresses.
type Host struct {
	Name      string   `json:"name"`
	Addresses []string `json:"addresses"`
}

// MediaLimits of the comparison of media.
type MediaLimits struct {
	Threshold *int `json:"threshold,omitempty"`
	Minimum   *int `json:"minimum,omitempty"`
	Margin    *int `json:"margin,omitempty"`
}

// SimilarityLimits of the comparison of behavior.
type SimilarityLimits struct {
	Threshold *int           `json:"threshold,omitempty"`
	Margin    *int           `json:"margin,omitempty"`
	Weights   map[string]int `json:"weights,omitempty"`
	// Previous are the values that were in use before, the last one first.
	// The collector writes it: what a request sends here is ignored.
	Previous []PreviousSimilarity `json:"previous,omitempty"`
}

// PreviousSimilarity are values that were in use.
type PreviousSimilarity struct {
	Threshold int            `json:"threshold"`
	Margin    int            `json:"margin"`
	Weights   map[string]int `json:"weights"`
	Version   int64          `json:"version"` // the last one with these values
	Until     time.Time      `json:"until"`
}

// MaxPrevious bounds the values of similarity that are kept.
const MaxPrevious = 10

// WeightsByName writes the weights as the definitions have them.
func WeightsByName(w correlation.Weights) map[string]int {
	out := make(map[string]int, len(w))
	for i, name := range correlation.SignalNames {
		out[name] = w[i]
	}
	return out
}

// keepPrevious writes the history of similarity in the document that follows
// another one.
func (c *Correlation) keepPrevious(cur *Correlation, version int64, now time.Time) {
	c.Similarity.Previous = cur.Similarity.Previous
	s := cur.settings().Similarity
	if s == c.settings().Similarity {
		return
	}
	last := PreviousSimilarity{s.Threshold, s.Margin, WeightsByName(s.Weights), version, now}
	l := append([]PreviousSimilarity{last}, cur.Similarity.Previous...)
	c.Similarity.Previous = l[:min(len(l), MaxPrevious)]
}

func (v *validator) correlation(c *Correlation, trunk map[string]bool) {
	const at = "correlation."
	for _, name := range slices.Sorted(maps.Keys(c.Methods)) {
		if !slices.Contains(correlation.Methods, correlation.Method(name)) {
			v.add(at+"methods."+name, i18n.Key("definitions.error.option"), options(correlation.Methods))
		}
	}
	v.most(at+"headers", len(c.Headers), MaxHeaders)
	seen := map[string]bool{}
	for i := range c.Headers {
		h, path := &c.Headers[i], fmt.Sprintf(at+"headers[%d]", i)
		if !headerRe().MatchString(h.Name) {
			v.add(path+".name", i18n.Key("definitions.error.header_name"))
		} else if n := strings.ToLower(h.Name); seen[n] {
			v.add(path+".name", i18n.Key("definitions.error.repeated"), h.Name)
		} else {
			seen[n] = true
		}
		if h.Compare != "" {
			v.option(path+".compare", h.Compare, []string{correlation.CompareText, correlation.CompareSessionID})
		}
		v.most(path+".ignore_trunks", len(h.IgnoreTrunks), MaxTrunks)
		for j, t := range h.IgnoreTrunks {
			if !trunk[t] {
				v.add(fmt.Sprintf("%s.ignore_trunks[%d]", path, j), i18n.Key("definitions.error.trunk"))
			}
		}
	}
	v.hosts(c.Hosts)
	limit := func(path string, n *int, low, high int) {
		if n != nil {
			v.between(at+path, *n, low, high)
		}
	}
	limit("fingerprint.threshold", c.Fingerprint.Threshold, 50, 99)
	limit("fingerprint.minimum", c.Fingerprint.Minimum, 4, 20)
	limit("fingerprint.margin", c.Fingerprint.Margin, 0, 50)
	limit("similarity.threshold", c.Similarity.Threshold, 50, 99)
	limit("similarity.margin", c.Similarity.Margin, 0, 50)
	for _, name := range slices.Sorted(maps.Keys(c.Similarity.Weights)) {
		if !slices.Contains(correlation.SignalNames[:], name) {
			v.add(at+"similarity.weights."+name, i18n.Key("definitions.error.option"), options(correlation.SignalNames[:]))
			continue
		}
		v.between(at+"similarity.weights."+name, c.Similarity.Weights[name], 0, 100)
	}
	if w := c.settings().Similarity.Weights; w == (correlation.Weights{}) {
		v.add(at+"similarity.weights", i18n.Key("definitions.error.weights"))
	}
}

func options[T ~string](list []T) string {
	out := make([]string, len(list))
	for i := range list {
		out[i] = string(list[i])
	}
	return strings.Join(out, ", ")
}

func (v *validator) hosts(list []Host) {
	v.most("correlation.hosts", len(list), MaxHosts)
	names, addresses := map[string]bool{}, map[netip.Addr]bool{}
	for i := range list {
		h, path := &list[i], fmt.Sprintf("correlation.hosts[%d]", i)
		v.name(path+".name", h.Name, nil, names)
		if len(h.Addresses) < minHostAddresses {
			v.add(path+".addresses", i18n.Key("definitions.error.host_addresses"), minHostAddresses)
		}
		v.most(path+".addresses", len(h.Addresses), MaxHostAddresses)
		for j, s := range h.Addresses {
			at := fmt.Sprintf("%s.addresses[%d]", path, j)
			a, err := netip.ParseAddr(s)
			a = a.WithZone("").Unmap()
			switch {
			case err != nil:
				v.add(at, i18n.Key("definitions.error.address"))
			case addresses[a]:
				v.add(at, i18n.Key("definitions.error.repeated"), s)
			}
			addresses[a] = true
		}
	}
}

// settings are the values in use of a valid section.
func (c *Correlation) settings() correlation.Settings {
	s := correlation.Defaults()
	for name, on := range c.Methods {
		s.Off[correlation.Method(name)] = !on
	}
	if c.Headers != nil {
		s.Headers = nil
		for _, h := range c.Headers {
			compare := h.Compare
			if compare == "" {
				compare = correlation.CompareText
			}
			s.Headers = append(s.Headers, correlation.Header{Name: h.Name, Compare: compare, IgnoreTrunks: h.IgnoreTrunks})
		}
	}
	for _, h := range c.Hosts {
		x := correlation.Host{Name: h.Name}
		for _, a := range h.Addresses {
			if ip, err := netip.ParseAddr(a); err == nil {
				x.Addresses = append(x.Addresses, ip.WithZone("").Unmap())
			}
		}
		s.Hosts = append(s.Hosts, x)
	}
	for _, x := range []struct {
		to   *int
		from *int
	}{
		{&s.Fingerprint.Threshold, c.Fingerprint.Threshold},
		{&s.Fingerprint.Minimum, c.Fingerprint.Minimum},
		{&s.Fingerprint.Margin, c.Fingerprint.Margin},
		{&s.Similarity.Threshold, c.Similarity.Threshold},
		{&s.Similarity.Margin, c.Similarity.Margin},
	} {
		if x.from != nil {
			*x.to = *x.from
		}
	}
	for i, name := range correlation.SignalNames {
		if w, ok := c.Similarity.Weights[name]; ok {
			s.Similarity.Weights[i] = w
		}
	}
	return s
}

// Correlation returns the settings in use.
func (s *Set) Correlation() correlation.Settings {
	out := s.doc.Correlation.settings()
	out.Version = s.doc.Version
	return out
}
