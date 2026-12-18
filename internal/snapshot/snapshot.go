package snapshot

import (
	"encoding/json"
	"fmt"
	"github.com/chromedp/cdproto/accessibility"
	"github.com/chromedp/cdproto/cdp"
	"strings"
)

type Ref struct {
	Backend    cdp.BackendNodeID
	Role, Name string
}
type Entry struct {
	Ref    string         `json:"ref,omitempty"`
	Role   string         `json:"role"`
	Name   string         `json:"name,omitempty"`
	States map[string]any `json:"states,omitempty"`
}

func Value(v *accessibility.Value) string {
	if v == nil {
		return ""
	}
	var s string
	if json.Unmarshal(v.Value, &s) == nil {
		return s
	}
	return string(v.Value)
}
func Build(nodes []*accessibility.Node, root cdp.BackendNodeID, limit int, next *uint64) ([]Entry, map[string]Ref, bool) {
	included := map[accessibility.NodeID]bool{}
	if root != 0 {
		for _, n := range nodes {
			if n.BackendDOMNodeID == root {
				included[n.NodeID] = true
			}
		}
		for changed := true; changed; {
			changed = false
			for _, n := range nodes {
				if included[n.ParentID] && !included[n.NodeID] {
					included[n.NodeID] = true
					changed = true
				}
			}
		}
	}
	entries := []Entry{}
	refs := map[string]Ref{}
	for _, n := range nodes {
		if n.Ignored || (root != 0 && !included[n.NodeID]) {
			continue
		}
		role, name := Value(n.Role), Value(n.Name)
		interactive := strings.Contains("|button|link|textbox|searchbox|checkbox|radio|combobox|listbox|option|switch|slider|spinbutton|menuitem|menuitemcheckbox|menuitemradio|tab|treeitem|", "|"+role+"|")
		if !interactive && role != "heading" && role != "alert" && role != "StaticText" {
			continue
		}
		if name == "" && !interactive {
			continue
		}
		if len(entries) >= limit {
			return entries, refs, true
		}
		entry := Entry{Role: role, Name: name}
		if len([]rune(name)) > 300 {
			entry.Name = string([]rune(name)[:300]) + "…"
		}
		if n.BackendDOMNodeID != 0 && (interactive || role == "heading") {
			*next++
			entry.Ref = fmt.Sprintf("e%d", *next)
			refs[entry.Ref] = Ref{n.BackendDOMNodeID, role, name}
		}
		for _, p := range n.Properties {
			switch string(p.Name) {
			case "disabled", "checked", "selected", "expanded", "required", "focused", "readonly", "level", "pressed":
				var value any
				if p.Value != nil && json.Unmarshal(p.Value.Value, &value) == nil {
					if entry.States == nil {
						entry.States = map[string]any{}
					}
					entry.States[string(p.Name)] = value
				}
			}
		}
		entries = append(entries, entry)
	}
	return entries, refs, false
}
