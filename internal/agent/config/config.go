// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// DefaultPath is the configuration file of a packaged agent.
const DefaultPath = "/etc/aztarn/agent.yaml"

// EnvPrefix starts the environment variable of every key:
// AZTARN_AGENT_<PATH>, upper case, dots to underscores.
const EnvPrefix = "AZTARN_AGENT_"

// Duration is a time.Duration written as "5m", "32s" or "24h".
type Duration time.Duration

// D returns the value as a time.Duration.
func (d Duration) D() time.Duration { return time.Duration(d) }

func (d Duration) String() string { return time.Duration(d).String() }

// MarshalYAML writes a Go duration string, the form UnmarshalYAML reads.
func (d Duration) MarshalYAML() (any, error) { return time.Duration(d).String(), nil }

// UnmarshalYAML accepts a Go duration string.
func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	v, err := time.ParseDuration(strings.TrimSpace(n.Value))
	if err != nil {
		return fmt.Errorf("line %d: %q is not a duration such as 5m or 32s", n.Line, n.Value)
	}
	*d = Duration(v)
	return nil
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

// Rule selects traffic for capture.include and capture.exclude. Every
// field is optional; 0 or empty means any.
type Rule struct {
	CIDR string `yaml:"cidr"`
	Port int    `yaml:"port"`
	VLAN int    `yaml:"vlan"`
}

// HEPDestination is one optional HEP v3 output (spec 001 R-15).
type HEPDestination struct {
	Name       string   `yaml:"name"`
	Address    string   `yaml:"address"`
	Transport  string   `yaml:"transport"` // udp, tcp, tls
	NodeID     uint32   `yaml:"node_id"`
	Password   string   `yaml:"password"` // secret
	CAFile     string   `yaml:"ca_file"`
	QueueBytes Bytes    `yaml:"queue_bytes"`
	Send       []string `yaml:"send"` // sip, rtcp
}

// Config is agent.yaml (contracts/configuration.md). The tags feed the
// generated configuration reference: default, reload (sighup or restart)
// and doc (the catalog key of the description).
type Config struct {
	Collector struct {
		Addresses  []string `yaml:"addresses" reload:"sighup" doc:"cfg.agent.collector.addresses"`
		ServerName string   `yaml:"server_name" reload:"sighup" doc:"cfg.agent.collector.server_name"`
	} `yaml:"collector"`
	Identity struct {
		Dir string `yaml:"dir" default:"/var/lib/aztarn/agent" reload:"restart" doc:"cfg.agent.identity.dir"`
	} `yaml:"identity"`
	Enrollment struct {
		Token string `yaml:"token" reload:"restart" doc:"cfg.agent.enrollment.token" secret:"true"`
	} `yaml:"enrollment"`
	Capture struct {
		Interfaces   []string `yaml:"interfaces" reload:"restart" doc:"cfg.agent.capture.interfaces"`
		Promiscuous  bool     `yaml:"promiscuous" default:"false" reload:"restart" doc:"cfg.agent.capture.promiscuous"`
		AllowOverlap bool     `yaml:"allow_overlap" default:"false" reload:"restart" doc:"cfg.agent.capture.allow_overlap"`
		Ring         struct {
			Blocks     int   `yaml:"blocks" default:"4" reload:"restart" doc:"cfg.agent.capture.ring.blocks"`
			BlockBytes Bytes `yaml:"block_bytes" default:"1048576" reload:"restart" doc:"cfg.agent.capture.ring.block_bytes"`
		} `yaml:"ring"`
		Fragments     bool `yaml:"fragments" default:"true" reload:"sighup" doc:"cfg.agent.capture.fragments"`
		FragmentTable int  `yaml:"fragment_table" default:"256" reload:"restart" doc:"cfg.agent.capture.fragment_table"`
		SIP           struct {
			Ports   []int `yaml:"ports" default:"5060" reload:"sighup" doc:"cfg.agent.capture.sip.ports"`
			WSPorts []int `yaml:"ws_ports" reload:"sighup" doc:"cfg.agent.capture.sip.ws_ports"`
		} `yaml:"sip"`
		RTP struct {
			PortRanges     []string `yaml:"port_ranges" default:"10000-20000" reload:"sighup" doc:"cfg.agent.capture.rtp.port_ranges"`
			MaxHeaderBytes int      `yaml:"max_header_bytes" default:"72" reload:"sighup" doc:"cfg.agent.capture.rtp.max_header_bytes"`
		} `yaml:"rtp"`
		Include []Rule `yaml:"include" reload:"sighup" doc:"cfg.agent.capture.include"`
		Exclude []Rule `yaml:"exclude" reload:"sighup" doc:"cfg.agent.capture.exclude"`
	} `yaml:"capture"`
	SIP struct {
		MaxMessageBytes int      `yaml:"max_message_bytes" default:"65535" reload:"sighup" doc:"cfg.agent.sip.max_message_bytes"`
		CustomHeaders   []string `yaml:"custom_headers" reload:"sighup" doc:"cfg.agent.sip.custom_headers"`
		NonInvite       struct {
			Mode        string `yaml:"mode" default:"summary" reload:"sighup" doc:"cfg.agent.sip.non_invite.mode"`
			SampleEvery int    `yaml:"sample_every" default:"100" reload:"sighup" doc:"cfg.agent.sip.non_invite.sample_every"`
			MaxRows     int    `yaml:"max_rows" default:"4096" reload:"sighup" doc:"cfg.agent.sip.non_invite.max_rows"`
		} `yaml:"non_invite"`
		TCP struct {
			MaxStreams     int   `yaml:"max_streams" default:"1024" reload:"restart" doc:"cfg.agent.sip.tcp.max_streams"`
			MaxBufferBytes Bytes `yaml:"max_buffer_bytes" default:"65536" reload:"sighup" doc:"cfg.agent.sip.tcp.max_buffer_bytes"`
		} `yaml:"tcp"`
	} `yaml:"sip"`
	RTP struct {
		SilenceThreshold   Duration `yaml:"silence_threshold" default:"1s" reload:"sighup" doc:"cfg.agent.rtp.silence_threshold"`
		FingerprintPackets int      `yaml:"fingerprint_packets" default:"20" reload:"sighup" doc:"cfg.agent.rtp.fingerprint_packets"`
	} `yaml:"rtp"`
	Dialog struct {
		Timeouts struct {
			NoMedia           Duration `yaml:"no_media" default:"5m" reload:"sighup" doc:"cfg.agent.dialog.timeouts.no_media"`
			SessionTimerGrace Duration `yaml:"session_timer_grace" default:"32s" reload:"sighup" doc:"cfg.agent.dialog.timeouts.session_timer_grace"`
			MaxDuration       Duration `yaml:"max_duration" default:"24h" reload:"sighup" doc:"cfg.agent.dialog.timeouts.max_duration"`
			Unanswered        Duration `yaml:"unanswered" default:"3m" reload:"sighup" doc:"cfg.agent.dialog.timeouts.unanswered"`
		} `yaml:"timeouts"`
	} `yaml:"dialog"`
	Limits struct {
		Dialogs               int   `yaml:"dialogs" default:"5000" reload:"restart" doc:"cfg.agent.limits.dialogs"`
		Flows                 int   `yaml:"flows" default:"20000" reload:"restart" doc:"cfg.agent.limits.flows"`
		Candidates            int   `yaml:"candidates" default:"1024" reload:"restart" doc:"cfg.agent.limits.candidates"`
		FullLength            int   `yaml:"full_length" default:"512" reload:"restart" doc:"cfg.agent.limits.full_length"`
		FullLengthFingerprint int   `yaml:"full_length_fingerprint" default:"128" reload:"restart" doc:"cfg.agent.limits.full_length_fingerprint"`
		MemorySoft            Bytes `yaml:"memory_soft" default:"20MiB" reload:"sighup" doc:"cfg.agent.limits.memory_soft"`
		MaxProcs              int   `yaml:"max_procs" default:"1" reload:"restart" doc:"cfg.agent.limits.max_procs"`
	} `yaml:"limits"`
	Batch struct {
		Interval Duration `yaml:"interval" default:"1s" reload:"sighup" doc:"cfg.agent.batch.interval"`
		MaxBytes Bytes    `yaml:"max_bytes" default:"262144" reload:"sighup" doc:"cfg.agent.batch.max_bytes"`
	} `yaml:"batch"`
	Queue struct {
		MaxBytes Bytes `yaml:"max_bytes" default:"8MiB" reload:"sighup" doc:"cfg.agent.queue.max_bytes"`
	} `yaml:"queue"`
	Clock struct {
		OffsetInterval Duration `yaml:"offset_interval" default:"5m" reload:"sighup" doc:"cfg.agent.clock.offset_interval"`
	} `yaml:"clock"`
	Instructions struct {
		Capture struct {
			Enabled     bool     `yaml:"enabled" default:"false" reload:"sighup" doc:"cfg.agent.instructions.capture.enabled"`
			MaxDuration Duration `yaml:"max_duration" default:"1h" reload:"sighup" doc:"cfg.agent.instructions.capture.max_duration"`
			MaxBytes    Bytes    `yaml:"max_bytes" default:"100MiB" reload:"sighup" doc:"cfg.agent.instructions.capture.max_bytes"`
			MaxActive   int      `yaml:"max_active" default:"16" reload:"sighup" doc:"cfg.agent.instructions.capture.max_active"`
		} `yaml:"capture"`
		Live struct {
			Enabled     bool     `yaml:"enabled" default:"false" reload:"sighup" doc:"cfg.agent.instructions.live.enabled"`
			MaxDuration Duration `yaml:"max_duration" default:"30m" reload:"sighup" doc:"cfg.agent.instructions.live.max_duration"`
			MaxBytes    Bytes    `yaml:"max_bytes" default:"50MiB" reload:"sighup" doc:"cfg.agent.instructions.live.max_bytes"`
			MaxActive   int      `yaml:"max_active" default:"4" reload:"sighup" doc:"cfg.agent.instructions.live.max_active"`
			BufferBytes Bytes    `yaml:"buffer_bytes" default:"1MiB" reload:"sighup" doc:"cfg.agent.instructions.live.buffer_bytes"`
		} `yaml:"live"`
	} `yaml:"instructions"`
	HEP struct {
		Destinations []HEPDestination `yaml:"destinations" reload:"sighup" doc:"cfg.agent.hep.destinations"`
	} `yaml:"hep"`
	Status struct {
		Socket string `yaml:"socket" default:"/run/aztarn/agent.sock" reload:"restart" doc:"cfg.agent.status.socket"`
		Group  string `yaml:"group" default:"aztarn" reload:"restart" doc:"cfg.agent.status.group"`
	} `yaml:"status"`
	Run struct {
		User string `yaml:"user" default:"aztarn" reload:"restart" doc:"cfg.agent.run.user"`
	} `yaml:"run"`
	Log struct {
		Level string `yaml:"level" default:"info" reload:"sighup" doc:"cfg.agent.log.level"`
	} `yaml:"log"`
}

// HEP destination defaults, applied to each list item.
const (
	DefaultHEPQueueBytes = Bytes(1 << 20)
	DefaultHEPTransport  = "udp"
)

// Field is one leaf key of the configuration.
type Field struct {
	Key    string // dotted path, e.g. capture.ring.blocks
	Env    string // AZTARN_AGENT_CAPTURE_RING_BLOCKS
	Reload string // sighup or restart
	Secret bool
	Value  reflect.Value
	Tag    reflect.StructTag
}

// Fields walks every leaf key of c in declaration order.
func Fields(c *Config) []Field {
	var out []Field
	walk("", reflect.ValueOf(c).Elem(), &out)
	return out
}

func walk(prefix string, v reflect.Value, out *[]Field) {
	t := v.Type()
	for i := range t.NumField() {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
		key := name
		if prefix != "" {
			key = prefix + "." + name
		}
		fv := v.Field(i)
		if f.Type.Kind() == reflect.Struct && f.Tag.Get("doc") == "" {
			walk(key, fv, out)
			continue
		}
		*out = append(*out, Field{
			Key: key, Env: EnvName(key), Reload: f.Tag.Get("reload"),
			Secret: f.Tag.Get("secret") == "true", Value: fv, Tag: f.Tag,
		})
	}
}

// EnvName returns the environment variable of a key.
func EnvName(key string) string {
	return EnvPrefix + strings.ToUpper(strings.NewReplacer(".", "_", "-", "_").Replace(key))
}

var (
	durationType = reflect.TypeFor[Duration]()
	bytesType    = reflect.TypeFor[Bytes]()
)

// setText sets a leaf from its text form: the default tag or an
// environment variable. Lists are comma-separated.
func setText(v reflect.Value, s string) error {
	switch {
	case v.Type() == durationType:
		d, err := time.ParseDuration(s)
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
	case v.Kind() == reflect.Slice && (v.Type().Elem().Kind() == reflect.String || v.Type().Elem().Kind() == reflect.Int):
		s = strings.TrimSpace(s)
		items := []string{}
		if s != "" && s != "[]" {
			items = strings.Split(s, ",")
		}
		sl := reflect.MakeSlice(v.Type(), len(items), len(items))
		for i, it := range items {
			if err := setText(sl.Index(i), strings.TrimSpace(it)); err != nil {
				return err
			}
		}
		v.Set(sl)
	default:
		return fmt.Errorf("cannot be set from text")
	}
	return nil
}

// Defaults returns a configuration with every default applied.
func Defaults() *Config {
	c := &Config{}
	for _, f := range Fields(c) {
		if d, ok := f.Tag.Lookup("default"); ok {
			if err := setText(f.Value, d); err != nil {
				panic(fmt.Sprintf("config: default of %s: %v", f.Key, err))
			}
		}
	}
	return c
}

// Error is a configuration problem with its key path and error code.
type Error struct {
	Key  string
	Code string // AZ-1040 invalid, AZ-1041 out of range
	Msg  string
}

func (e Error) Error() string { return e.Code + " " + e.Key + ": " + e.Msg }

// Errors is a list of problems.
type Errors []Error

func (e Errors) Error() string {
	s := make([]string, len(e))
	for i, x := range e {
		s[i] = x.Error()
	}
	return strings.Join(s, "\n")
}

// Parse decodes YAML over the defaults, then applies environment
// overrides from getenv. Unknown keys are errors.
func Parse(data []byte, getenv func(string) string) (*Config, error) {
	c := Defaults()
	if len(bytes.TrimSpace(data)) > 0 {
		dec := yaml.NewDecoder(bytes.NewReader(data))
		dec.KnownFields(true)
		if err := dec.Decode(c); err != nil {
			return nil, Errors{{Key: "(file)", Code: "AZ-1040", Msg: yamlMessage(err)}}
		}
	}
	for i := range c.HEP.Destinations {
		d := &c.HEP.Destinations[i]
		if d.QueueBytes == 0 {
			d.QueueBytes = DefaultHEPQueueBytes
		}
		if d.Transport == "" {
			d.Transport = DefaultHEPTransport
		}
		if len(d.Send) == 0 {
			d.Send = []string{"sip", "rtcp"}
		}
	}
	var errs Errors
	if getenv != nil {
		for _, f := range Fields(c) {
			if s := getenv(f.Env); s != "" {
				if err := setText(f.Value, s); err != nil {
					errs = append(errs, Error{Key: f.Key, Code: "AZ-1040", Msg: f.Env + ": " + err.Error()})
				}
			}
		}
		for i := range c.HEP.Destinations {
			d := &c.HEP.Destinations[i]
			if s := getenv(HEPPasswordEnv(d.Name)); s != "" {
				d.Password = s
			}
		}
	}
	if len(errs) > 0 {
		return nil, errs
	}
	return c, nil
}

// HEPPasswordEnv is the environment variable of a destination's password.
func HEPPasswordEnv(name string) string {
	return EnvPrefix + "HEP_DESTINATIONS_" + strings.ToUpper(strings.NewReplacer("-", "_", ".", "_").Replace(name)) + "_PASSWORD"
}

func yamlMessage(err error) string {
	if te, ok := errors.AsType[*yaml.TypeError](err); ok {
		return strings.Join(te.Errors, "; ")
	}
	return err.Error()
}

// Load reads and parses a configuration file.
func Load(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, Errors{{Key: "(file)", Code: "AZ-1040", Msg: err.Error()}}
	}
	return Parse(b, os.Getenv)
}

// RestartChanges lists the keys marked restart whose value differs
// between old and new (logged with AZ-1042 on reload).
func RestartChanges(old, new *Config) []string {
	a, b := Fields(old), Fields(new)
	var out []string
	for i := range a {
		if a[i].Reload == "restart" && !reflect.DeepEqual(a[i].Value.Interface(), b[i].Value.Interface()) {
			out = append(out, a[i].Key)
		}
	}
	return out
}

// Redacted returns a copy without secrets, for the diag bundle.
func Redacted(c *Config) *Config {
	r := *c
	r.HEP.Destinations = append([]HEPDestination(nil), c.HEP.Destinations...)
	if r.Enrollment.Token != "" {
		r.Enrollment.Token = "(redacted)"
	}
	for i := range r.HEP.Destinations {
		if r.HEP.Destinations[i].Password != "" {
			r.HEP.Destinations[i].Password = "(redacted)"
		}
	}
	return &r
}
