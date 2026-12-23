// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package conf is the configuration machinery shared by every mode of the
// binary (spec 002 R-17): leaf keys from struct tags, defaults, YAML with
// unknown keys refused, environment overrides, key-path errors and the
// reload classes. Each mode declares its own struct with the tags
//
//	yaml:"name"  default:"text form"  reload:"sighup|restart"  doc:"catalog key"  secret:"true"
//
// and a Schema naming its environment prefix and error codes.
package conf

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"reflect"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Schema describes one mode's configuration.
type Schema struct {
	// EnvPrefix starts the environment variable of every key, for example
	// AZTARN_AGENT_ (upper case, dots and dashes to underscores).
	EnvPrefix string
	// InvalidCode is the error code of an invalid value or file.
	InvalidCode string
}

// EnvName returns the environment variable of a key.
func (s Schema) EnvName(key string) string {
	return s.EnvPrefix + strings.ToUpper(strings.NewReplacer(".", "_", "-", "_").Replace(key))
}

// Duration is a time.Duration written as "5m", "32s" or "24h".
type Duration time.Duration

// D returns the value as a time.Duration.
func (d Duration) D() time.Duration { return time.Duration(d) }

func (d Duration) String() string { return time.Duration(d).String() }

// MarshalYAML writes a Go duration string, the form UnmarshalYAML reads.
func (d Duration) MarshalYAML() (any, error) { return time.Duration(d).String(), nil }

// UnmarshalYAML accepts a Go duration string.
func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	v, err := ParseDuration(n.Value)
	if err != nil {
		return fmt.Errorf("line %d: %q is not a duration such as 5m or 32s", n.Line, n.Value)
	}
	*d = Duration(v)
	return nil
}

// ParseDuration parses a Go duration, also accepting a day suffix ("90d").
func ParseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if days, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.Atoi(days)
		if err != nil || n < 0 || n > 36500 {
			return 0, fmt.Errorf("%q is not a duration", s)
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	return time.ParseDuration(s)
}

// Bytes is a size written as an integer number of bytes or with a binary
// unit: "64KiB", "20MiB", "1GiB".
type Bytes int64

var byteUnits = []struct {
	suffix string
	mult   int64
}{{"GiB", 1 << 30}, {"MiB", 1 << 20}, {"KiB", 1 << 10}, {"B", 1}}

// ParseBytes parses a size.
func ParseBytes(s string) (Bytes, error) {
	s = strings.TrimSpace(s)
	mult := int64(1)
	for _, u := range byteUnits {
		if rest, ok := strings.CutSuffix(s, u.suffix); ok {
			mult, s = u.mult, strings.TrimSpace(rest)
			break
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 || n > (1<<62)/mult {
		return 0, fmt.Errorf("%q is not a size such as 65536, 64KiB or 8MiB", s)
	}
	return Bytes(n * mult), nil
}

// UnmarshalYAML accepts an integer or a size with a unit.
func (b *Bytes) UnmarshalYAML(n *yaml.Node) error {
	v, err := ParseBytes(n.Value)
	if err != nil {
		return fmt.Errorf("line %d: %w", n.Line, err)
	}
	*b = v
	return nil
}

func (b Bytes) String() string {
	for _, u := range byteUnits[:3] {
		if b != 0 && int64(b)%u.mult == 0 {
			return strconv.FormatInt(int64(b)/u.mult, 10) + u.suffix
		}
	}
	return strconv.FormatInt(int64(b), 10)
}

// Field is one leaf key of a configuration.
type Field struct {
	Key    string // dotted path, e.g. capture.ring.blocks
	Env    string // environment variable
	Reload string // sighup or restart
	Secret bool
	Value  reflect.Value
	Tag    reflect.StructTag
}

// Fields walks every leaf key of the struct c points to, in declaration
// order. A struct field without a doc tag is a section and is walked into.
func (s Schema) Fields(c any) []Field {
	var out []Field
	s.walk("", reflect.ValueOf(c).Elem(), &out)
	return out
}

func (s Schema) walk(prefix string, v reflect.Value, out *[]Field) {
	t := v.Type()
	for i := range t.NumField() {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
		if name == "-" {
			continue // not a key
		}
		key := name
		if prefix != "" {
			key = prefix + "." + name
		}
		fv := v.Field(i)
		if f.Type.Kind() == reflect.Struct && f.Tag.Get("doc") == "" {
			s.walk(key, fv, out)
			continue
		}
		*out = append(*out, Field{
			Key: key, Env: s.EnvName(key), Reload: f.Tag.Get("reload"),
			Secret: f.Tag.Get("secret") == "true", Value: fv, Tag: f.Tag,
		})
	}
}

var (
	durationType = reflect.TypeFor[Duration]()
	bytesType    = reflect.TypeFor[Bytes]()
	tagsType     = reflect.TypeFor[map[string]string]()
)

// SetText sets a leaf from its text form: the default tag or an
// environment variable. Lists are comma-separated, maps are key=value
// pairs separated by commas.
func SetText(v reflect.Value, s string) error {
	switch {
	case v.Type() == durationType:
		d, err := ParseDuration(s)
		if err != nil {
			return fmt.Errorf("%q is not a duration such as 5m or 32s", s)
		}
		v.SetInt(int64(d))
	case v.Type() == bytesType:
		b, err := ParseBytes(s)
		if err != nil {
			return err
		}
		v.SetInt(int64(b))
	case v.Kind() == reflect.String:
		v.SetString(s)
	case v.Kind() == reflect.Bool:
		b, err := strconv.ParseBool(s)
		if err != nil {
			return fmt.Errorf("%q is not true or false", s)
		}
		v.SetBool(b)
	case v.Kind() == reflect.Int:
		n, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil {
			return fmt.Errorf("%q is not an integer", s)
		}
		v.SetInt(int64(n))
	case v.Kind() == reflect.Float64:
		f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil {
			return fmt.Errorf("%q is not a number", s)
		}
		v.SetFloat(f)
	case v.Kind() == reflect.Slice && (v.Type().Elem().Kind() == reflect.String || v.Type().Elem().Kind() == reflect.Int):
		s = strings.TrimSpace(s)
		items := []string{}
		if s != "" && s != "[]" {
			items = strings.Split(s, ",")
		}
		sl := reflect.MakeSlice(v.Type(), len(items), len(items))
		for i, it := range items {
			if err := SetText(sl.Index(i), strings.TrimSpace(it)); err != nil {
				return err
			}
		}
		v.Set(sl)
	case v.Type() == tagsType:
		m := map[string]string{}
		for it := range strings.SplitSeq(s, ",") {
			if it = strings.TrimSpace(it); it == "" {
				continue
			}
			k, val, ok := strings.Cut(it, "=")
			if _, dup := m[k]; !ok || k == "" || dup {
				return fmt.Errorf("%q is not a list such as class=calls,team=voice", s)
			}
			m[k] = val
		}
		v.Set(reflect.ValueOf(m))
	default:
		return fmt.Errorf("cannot be set from text")
	}
	return nil
}

// ApplyDefaults sets every leaf that has a default tag. A default that
// does not parse is a programming error and panics.
func (s Schema) ApplyDefaults(c any) {
	for _, f := range s.Fields(c) {
		if d, ok := f.Tag.Lookup("default"); ok {
			if err := SetText(f.Value, d); err != nil {
				panic(fmt.Sprintf("conf: default of %s: %v", f.Key, err))
			}
		}
	}
}

// Error is a configuration error with its key path and error code.
type Error struct {
	Key  string
	Code string
	Msg  string
}

func (e Error) Error() string { return e.Code + " " + e.Key + ": " + e.Msg }

// Errors is a list of configuration errors.
type Errors []Error

func (e Errors) Error() string {
	s := make([]string, len(e))
	for i, x := range e {
		s[i] = x.Error()
	}
	return strings.Join(s, "\n")
}

// Decode decodes YAML over c (which already holds its defaults). Unknown
// keys are errors.
func (s Schema) Decode(data []byte, c any) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(c); err != nil {
		return Errors{{Key: "(file)", Code: s.InvalidCode, Msg: yamlMessage(err)}}
	}
	return nil
}

// ApplyEnv sets every leaf whose environment variable is non-empty.
func (s Schema) ApplyEnv(c any, getenv func(string) string) Errors {
	if getenv == nil {
		return nil
	}
	var errs Errors
	for _, f := range s.Fields(c) {
		if v := getenv(f.Env); v != "" {
			if err := SetText(f.Value, v); err != nil {
				errs = append(errs, Error{Key: f.Key, Code: s.InvalidCode, Msg: f.Env + ": " + err.Error()})
			}
		}
	}
	return errs
}

// ReadFile reads a configuration file, wrapping a failure as an Error.
func (s Schema) ReadFile(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, Errors{{Key: "(file)", Code: s.InvalidCode, Msg: err.Error()}}
	}
	return b, nil
}

func yamlMessage(err error) string {
	if te, ok := errors.AsType[*yaml.TypeError](err); ok {
		return strings.Join(te.Errors, "; ")
	}
	return err.Error()
}

// RestartChanges lists the keys marked restart whose value differs
// between old and new, which point to the same struct type.
func (s Schema) RestartChanges(old, new any) []string {
	a, b := s.Fields(old), s.Fields(new)
	var out []string
	for i := range a {
		if a[i].Reload == "restart" && !reflect.DeepEqual(a[i].Value.Interface(), b[i].Value.Interface()) {
			out = append(out, a[i].Key)
		}
	}
	return out
}

// KeepRestartKeys copies the running value of every changed restart key
// from old into new, and returns the keys it reverted.
func (s Schema) KeepRestartKeys(old, new any) []string {
	a, b := s.Fields(old), s.Fields(new)
	var out []string
	for i := range a {
		if a[i].Reload == "restart" && !reflect.DeepEqual(a[i].Value.Interface(), b[i].Value.Interface()) {
			b[i].Value.Set(a[i].Value)
			out = append(out, a[i].Key)
		}
	}
	return out
}

// HostPort checks that a is host:port with a port in 1–65535. An empty
// host is accepted only when allowEmptyHost is set (listen addresses).
func HostPort(a string, allowEmptyHost bool) error {
	host, port, err := net.SplitHostPort(a)
	if err != nil || (host == "" && !allowEmptyHost) {
		return fmt.Errorf("%q is not host:port", a)
	}
	if p, err := strconv.Atoi(port); err != nil || p < 1 || p > 65535 {
		return fmt.Errorf("%q has no valid port", a)
	}
	return nil
}
