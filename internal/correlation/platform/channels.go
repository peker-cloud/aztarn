// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package platform

import (
	"container/list"
	"slices"

	"github.com/peker-cloud/aztarn/internal/correlation"
)

// MaxChannels bounds the channels of a platform. The oldest leaves.
const MaxChannels = 50_000

// channel is one in progress.
type channel struct {
	id     string
	callID string
	linked string
	bridge string
	age    *list.Element
}

// set names a linkedid or a bridge.
type set struct {
	basis, id string
}

// channels follows those of a platform since the connection.
type channels struct {
	max  int
	byID map[string]*channel
	sets map[set][]*channel // the oldest first
	ages *list.List
}

func newChannels(limit int) *channels {
	return &channels{max: limit, byID: map[string]*channel{}, sets: map[set][]*channel{}, ages: list.New()}
}

// joined is a set with a new call.
type joined struct {
	set
	callIDs []string
}

// take reads an event, and returns the sets that it changed when they have
// two calls or more.
func (c *channels) take(e *event) (out []joined) {
	switch e.name {
	case "DialBegin", "Newstate", "BridgeEnter":
		out = c.see(&e.from, e.bridge, e.name == "BridgeEnter", out)
		out = c.see(&e.to, "", false, out)
	case "BridgeLeave":
		if x := c.byID[e.from.id]; x != nil && x.bridge == e.bridge {
			c.leave(x, set{basis: correlation.Bridge, id: x.bridge})
			x.bridge = ""
		}
	case "Hangup":
		if x := c.byID[e.from.id]; x != nil {
			c.remove(x)
		}
	}
	return out
}

func (c *channels) see(n *end, bridge string, enters bool, out []joined) []joined {
	if n.id == "" {
		return out
	}
	x := c.byID[n.id]
	if x == nil {
		if n.callID == "" && !enters && n.linkedid == "" {
			return out
		}
		for len(c.byID) >= c.max {
			c.remove(c.ages.Front().Value.(*channel))
		}
		x = &channel{id: n.id}
		x.age = c.ages.PushBack(x)
		c.byID[x.id] = x
	}
	named := n.callID != "" && n.callID != x.callID
	if named {
		x.callID = n.callID
	}
	if n.linkedid != "" && n.linkedid != x.linked {
		c.leave(x, set{basis: correlation.Linkedid, id: x.linked})
		x.linked = n.linkedid
		out = c.enter(x, set{basis: correlation.Linkedid, id: x.linked}, out)
	} else if named && x.linked != "" {
		out = c.with(set{basis: correlation.Linkedid, id: x.linked}, out)
	}
	if enters && bridge != "" && bridge != x.bridge {
		c.leave(x, set{basis: correlation.Bridge, id: x.bridge})
		x.bridge = bridge
		out = c.enter(x, set{basis: correlation.Bridge, id: x.bridge}, out)
	} else if named && x.bridge != "" {
		out = c.with(set{basis: correlation.Bridge, id: x.bridge}, out)
	}
	return out
}

func (c *channels) enter(x *channel, s set, out []joined) []joined {
	c.sets[s] = append(c.sets[s], x)
	if x.callID == "" {
		return out
	}
	return c.with(s, out)
}

func (c *channels) leave(x *channel, s set) {
	if s.id == "" {
		return
	}
	l := slices.DeleteFunc(c.sets[s], func(o *channel) bool { return o == x })
	if len(l) == 0 {
		delete(c.sets, s)
	} else {
		c.sets[s] = l
	}
}

// with returns the calls of a set. A group has a limit, so the first ones
// and the newest are enough.
func (c *channels) with(s set, out []joined) []joined {
	var ids []string
	members := c.sets[s]
	if n := correlation.MaxGroup; len(members) > n {
		members = append(slices.Clone(members[:n-1]), members[len(members)-1])
	}
	for _, x := range members {
		if x.callID != "" && !slices.Contains(ids, x.callID) {
			ids = append(ids, x.callID)
		}
	}
	if len(ids) < 2 {
		return out
	}
	return append(out, joined{s, ids})
}

func (c *channels) remove(x *channel) {
	c.leave(x, set{basis: correlation.Linkedid, id: x.linked})
	c.leave(x, set{basis: correlation.Bridge, id: x.bridge})
	c.ages.Remove(x.age)
	delete(c.byID, x.id)
}
