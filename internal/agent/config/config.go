// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"os"
	"strings"

	"github.com/peker-cloud/aztarn/internal/conf"
)

// DefaultPath is the configuration file of a packaged agent.
const DefaultPath = "/etc/aztarn/agent.yaml"

// EnvPrefix starts the environment variable of every key:
// AZTARN_AGENT_<PATH>, upper case, dots to underscores.
const EnvPrefix = "AZTARN_AGENT_"

// Duration, Bytes, Field, Error and Errors are the shared types of
// internal/conf (spec 002 R-17).
type (
	Duration = conf.Duration
	Bytes    = conf.Bytes
	Field    = conf.Field
	Error    = conf.Error
	Errors   = conf.Errors
)

// ParseBytes parses a size such as 65536, 64KiB or 8MiB.
func ParseBytes(s string) (Bytes, error) { return conf.ParseBytes(s) }

// Schema is the agent's configuration schema.
var Schema = conf.Schema{EnvPrefix: EnvPrefix, InvalidCode: "AZ-1040"}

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
		InProgress         struct {
			Enabled bool `yaml:"enabled" default:"true" reload:"sighup" doc:"cfg.agent.rtp.in_progress.enabled"`
			Streams int  `yaml:"streams" default:"64" reload:"sighup" doc:"cfg.agent.rtp.in_progress.streams"`
		} `yaml:"in_progress"`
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

// Fields walks every leaf key of c in declaration order.
func Fields(c *Config) []Field { return Schema.Fields(c) }

// EnvName returns the environment variable of a key.
func EnvName(key string) string { return Schema.EnvName(key) }

// Defaults returns a configuration with every default applied.
func Defaults() *Config {
	c := &Config{}
	Schema.ApplyDefaults(c)
	return c
}

// Parse decodes YAML over the defaults, then applies environment
// overrides from getenv. Unknown keys are errors.
func Parse(data []byte, getenv func(string) string) (*Config, error) {
	c := Defaults()
	if err := Schema.Decode(data, c); err != nil {
		return nil, err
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
	if errs := Schema.ApplyEnv(c, getenv); len(errs) > 0 {
		return nil, errs
	}
	if getenv != nil {
		for i := range c.HEP.Destinations {
			d := &c.HEP.Destinations[i]
			if s := getenv(HEPPasswordEnv(d.Name)); s != "" {
				d.Password = s
			}
		}
	}
	return c, nil
}

// HEPPasswordEnv is the environment variable of a destination's password.
func HEPPasswordEnv(name string) string {
	return EnvPrefix + "HEP_DESTINATIONS_" + strings.ToUpper(strings.NewReplacer("-", "_", ".", "_").Replace(name)) + "_PASSWORD"
}

// Load reads and parses a configuration file.
func Load(path string) (*Config, error) {
	b, err := Schema.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(b, os.Getenv)
}

// RestartChanges lists the keys marked restart whose value differs
// between old and new (logged with AZ-1042 on reload).
func RestartChanges(old, new *Config) []string { return Schema.RestartChanges(old, new) }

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
