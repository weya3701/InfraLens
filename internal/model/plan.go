package model

import (
	"sort"
	"strings"
)

// plan uses only declared installation prerequisites, never service calls.
func (c *checker) plan() {
	left := map[string]int{}
	next := map[string][]string{}
	ready := []string{}
	for _, s := range c.tables["software"] {
		id := Str(s, "id")
		deps := ids(s, "deployAfter")
		left[id] = len(deps)
		if len(deps) == 0 {
			ready = append(ready, id)
		}
		for _, a := range deps {
			next[a] = append(next[a], id)
		}
	}
	for len(ready) > 0 {
		layer := ready
		ready = nil
		sort.Slice(layer, func(i, j int) bool {
			a, b := layer[i], layer[j]
			x, y := Str(c.byID[a], "deviceId"), Str(c.byID[b], "deviceId")
			if x == y {
				return a < b
			}
			return x < y
		})
		c.Stages = append(c.Stages, layer)
		for _, a := range layer {
			delete(left, a)
			for _, b := range next[a] {
				left[b]--
				if left[b] == 0 {
					ready = append(ready, b)
				}
			}
		}
	}
	// Only a node with a return path belongs to a cycle. Keep witness paths.
	remaining := []string{}
	for id := range left {
		remaining = append(remaining, id)
		sort.Strings(next[id])
	}
	sort.Strings(remaining)
	member := map[string]bool{}
	for _, start := range remaining {
		if member[start] {
			continue
		}
		seen := map[string]bool{}
		var path []string
		var search func(string) bool
		search = func(id string) bool {
			if seen[id] {
				return id == start
			}
			seen[id] = true
			path = append(path, id)
			for _, to := range next[id] {
				if search(to) {
					return true
				}
			}
			path = path[:len(path)-1]
			return false
		}
		if !search(start) {
			c.Blocked = append(c.Blocked, start)
			continue
		}
		for _, id := range path {
			member[id] = true
		}
		path = append(path, start)
		c.Cycles = append(c.Cycles, path)
		c.bad("V14", c.byID[start], "deployAfter", "部署循環 "+strings.Join(path, " → "))
	}
	if len(c.Cycles) > 0 && Str(row(c.doc["machine"]), "state") == "asBuilt" {
		c.bad("V09", row(c.doc["machine"]), "state", "順序待修，僅可保存規劃稿")
	}
}
