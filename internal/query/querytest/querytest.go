// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package querytest helps to test the search language and what is built on
// it.
package querytest

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

var (
	tokens = regexp.MustCompile(`\s+|'[^']*'|"[^"]*"|[$?][0-9]+|[A-Za-z_][A-Za-z_0-9]*|[0-9]+|<>|<=|>=|::|&&|\|\||~>=~|~<~|[-+*/~<>=(),]|\[\]|.`)
	words  = strings.Fields(`
		AND OR NOT NULL IS TRUE FALSE EXISTS SELECT FROM WHERE AS IN from CASE WHEN THEN END COLLATE CAST REAL ANY
		lower starts_with right length position substr instr hex COALESCE cardinality NULLIF substring translate array_to_string chr unnest json_each
		aztarn_in_block aztarn_user aztarn_digits bigint text float8 inet uuid ANY e v value
		caller caller_digits caller_rev callee callee_digits callee_rev call_id src_ip src_port dst_ip dst_port nodes final_status user_agents codecs
		end_at timestamptz duration_ms setup_ms q850_cause released_by partial trunk trunk_out destination mos_x100 media_class count_node analysis_ref finding_rules finding_severity call_uuid correlation_group tenant tenant_out
		rtp_fwd_lost rtp_fwd_packets rtp_rev_lost rtp_rev_packets rtp_fwd_jitter_us rtp_rev_jitter_us
		node_id method from_uri to_uri`)
	texts = []string{`"C"`, `''`, `'-'`, `'[]'`, `'+-.() '`, `'^(?:sips:|sip:|tel:)?([^@;>]*)'`, `'^[+]?[0-9(). -]+$'`, `'^[0-9]{1,64}$'`}
	// numbers are those of the formulas; a value is always a parameter.
	numbers = strings.Fields("0 1 4 8 9 13 17 21 31 100")
	signs   = strings.Fields(`<> <= >= :: && || ~>=~ ~<~ - + * / ~ < > = ( ) , []`)
)

// CheckStatement refuses a statement with anything but the constants of the
// compiler: this is how a value that was written into it shows.
func CheckStatement(sql string) error {
	for _, t := range tokens.FindAllString(sql, -1) {
		known := strings.TrimSpace(t) == "" && !strings.ContainsAny(t, "\n\r\t")
		switch t[0] {
		case '$', '?':
			known = len(t) > 1
		case '\'', '"':
			known = slices.Contains(texts, t)
		}
		if !known && !slices.Contains(words, t) && !slices.Contains(numbers, t) && !slices.Contains(signs, t) {
			return fmt.Errorf("%q is not a constant of the compiler, in %s", t, sql)
		}
	}
	return nil
}

// Queries has every field with each of its operators, and combinations.
var Queries = strings.Split(strings.TrimSpace(`
from:15550001
from:1555*
from:*0001
from:*5500*
from:alice
from:Ali*
from:*ice
from:*LIC*
from:none
-from:15550001
-from:alice
to:5550002
to:*0002
number:5550002
number:*0001
number:*55*
number:none
-number:5550002
-number:none
from.raw:+1-555-0001
from.raw:+1*
to.raw:*2
to.raw:Alice
to.raw:none
callid:call-1@example.com
callid:call-1*
callid:*@EXAMPLE.com
callid:*all-1*
src:192.0.2.10
src:192.0.2.0/24
src:192.0.2.8/29
src:192.0.0.0/9
src:0.0.0.0/3
src:none
dst:2001:db8::20
dst:2001:db8::/64
ip:198.51.100.0/24
ip:2001:db8::/32
-ip:192.0.2.0/24
port:5060
port:>5060
port:5061..65535
-port:5060
node:edge-a
node:EDGE*
node:*b
node:*dg*
node:none
-node:edge-a
code:486
code:>=500
code:>486
code:<200
code:<=200
code:400..499
code:none
-code:200
ua:phone
ua:"Phone/1.0, (x)"
ua:"<x> & y"
ua:Phone*
ua:*pbx
ua:none
-ua:phone
-ua:none
codec:PCMA
codec:pcm*
-codec:pcma
duration:59500ms
duration:>3
duration:1ms..1500.5ms
duration:0.5ms
duration:<=1000.5ms
duration:none
-duration:>3s
srd:0
pdd:>=1.5s
release:callee
release:16
release:none
-release:network
-release:16
loss:0
loss:>0.5
loss:1..50
loss:none
-loss:>1
jitter:1.25ms
jitter:>10ms
-jitter:>1ms
partial:yes
partial:no
-partial:yes
partial:none
trunk:a
trunk.in:a
trunk.out:a*
destination:*a
trunk:none
mos:>3.5
ended:>=2026-01-05T10:00:00Z
ended:2026-01-05T10:00:00.5Z..2026-01-05T12:00:00-03:00
-ended:<2026-01-05
ended:none
finding:media.loss
finding:media.*
finding:none
-finding:none
-finding:media.loss
severity:warning
severity:none
-severity:notice
media:one_way
media:none
node.first:edge-a
-node.first:edge*
mos:none
-mos:3..4
group:00000000-0000-0000-0000-000000000001
tenant:a*
from:1* code:>=500
from:*0001 OR to:*0002
-(from:1555* code:486)
-(ua:phone code:200)
-(ua:phone OR codec:PCMA)
(src:192.0.2.0/24 OR dst:192.0.2.0/24) release:callee
srd:>1s -codec:PCMU
number:none partial:yes
-(-(code:486 OR duration:>10s) partial:no)
`), "\n")

// Transactions has every field that works for traffic outside calls.
var Transactions = strings.Split(strings.TrimSpace(`
from:15550001
from:1555*
from:*0001
from:*55*
from:alice
from:none
-from:alice
-from:1555*
number:5550002
number:none
to.raw:Bob
src:192.0.2.0/24
dst:192.0.2.1
ip:2001:db8::/32
port:5060
node:edge-a
-node:EDGE-A
code:200
code:none
-code:>=400
method:REGISTER
-method:options
method:OPTIONS (from:alice OR code:>=400)
`), "\n")
