// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package nodes

import (
	"slices"
	"testing"

	"github.com/peker-cloud/aztarn/internal/collector/metrics"
)

const sec = int64(1e9)

// Requirements: 006/FR-025
func TestDropsOfBatches(t *testing.T) {
	l := NewDropLog(metrics.New())
	l.Window("a", "boot-1", 1, 0, 1*sec)
	l.Window("a", "boot-1", 2, 1*sec, 2*sec)
	if d := l.Between("a", 0, 2*sec); d != nil {
		t.Errorf("batches in a row lost data: %v", d)
	}
	l.Window("a", "boot-1", 7, 6*sec, 7*sec) // 3 to 6 were lost while there was no connection
	l.Window("a", "boot-1", 2, 1*sec, 2*sec) // sent again
	l.Window("a", "boot-1", 8, 7*sec, 8*sec)
	l.Window("a", "boot-2", 1, 20*sec, 21*sec)
	want := []Drop{{"a", 2 * sec, 6 * sec, DropBatches}, {"a", 8 * sec, 20 * sec, DropRestart}}
	if d := l.Between("a", 0, 21*sec); !slices.Equal(d, want) {
		t.Errorf("%v, want %v", d, want)
	}
	// Only what touches the call, and not more than the call.
	if d := l.Between("a", 5*sec, 9*sec); !slices.Equal(d, []Drop{{"a", 5 * sec, 6 * sec, DropBatches}, {"a", 8 * sec, 9 * sec, DropRestart}}) {
		t.Errorf("%v", d)
	}
	if d := l.Between("b", 0, 21*sec); d != nil {
		t.Errorf("a node that is not known lost data: %v", d)
	}
	// The node is behind: what it saw afterwards has not arrived.
	if d := l.Between("a", 20*sec, 22*sec); d != nil {
		t.Errorf("a batch on its way counts as lost: %v", d)
	}
	if d := l.Between("a", 20*sec, 40*sec); !slices.Equal(d, []Drop{{"a", 21 * sec, 40 * sec, DropNotReceived}}) {
		t.Errorf("%v", d)
	}
}

// Requirements: 006/FR-025
func TestDropsOfKernel(t *testing.T) {
	l := NewDropLog(metrics.New())
	l.Kernel("a", "boot-1", 10*sec, 5) // of before: when is not known
	l.Kernel("a", "boot-1", 70*sec, 5)
	l.Kernel("a", "boot-1", 130*sec, 9)
	if d := l.Between("a", 0, 200*sec); !slices.Equal(d, []Drop{{"a", 70 * sec, 130 * sec, DropKernel}}) {
		t.Errorf("%v", d)
	}
	// A new start counts from zero.
	l.Window("a", "boot-2", 1, 300*sec, 301*sec)
	l.Kernel("a", "boot-2", 360*sec, 2)
	if d := l.Between("a", 250*sec, 301*sec); !slices.Contains(d, Drop{"a", 300 * sec, 301 * sec, DropKernel}) {
		t.Errorf("%v", d)
	}
}

// Requirements: 006/FR-025
func TestDropsJoin(t *testing.T) {
	reg := metrics.New()
	l := NewDropLog(reg)
	l.Add("a", 10*sec, 11*sec, DropTable)
	l.Add("a", 11*sec, 12*sec, DropTable) // continues
	if d := l.Between("a", 0, 100*sec); !slices.Equal(d, []Drop{{"a", 10 * sec, 12 * sec, DropTable}}) {
		t.Errorf("%v", d)
	}
	for i := range int64(MaxDrops) {
		l.Add("a", (100+10*i)*sec, (101+10*i)*sec, DropTable)
	}
	d := l.Between("a", 0, 10000*sec)
	if len(d) != MaxDrops || d[0] != (Drop{"a", 10 * sec, 101 * sec, DropTable}) || d[1].FromNS != 110*sec {
		t.Errorf("%d intervals, the first two %v", len(d), d[:2])
	}
	if n := reg.Counter("collector_node_drop_intervals_joined_total").Value(); n != 1 {
		t.Errorf("%d joined", n)
	}

	many := []Drop{{"a", 1, 2, "x"}, {"a", 3, 4, "x"}, {"a", 5, 6, "x"}, {"b", 1, 2, "x"}, {"b", 7, 8, "x"}}
	if got := JoinDrops(slices.Clone(many), 3); !slices.Equal(got, []Drop{{"a", 1, 6, "x"}, {"b", 1, 2, "x"}, {"b", 7, 8, "x"}}) {
		t.Errorf("%v", got)
	}
	if got := JoinDrops([]Drop{{"a", 1, 2, "x"}, {"b", 1, 2, "x"}}, 1); len(got) != 2 {
		t.Errorf("intervals of two nodes were joined: %v", got)
	}
}
