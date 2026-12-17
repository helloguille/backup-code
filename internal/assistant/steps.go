package assistant

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// callArgs renders a tool's input compactly: set: projects, path: ~/code.
// Whole documents (a config, a policy) are shown as {…}.
func callArgs(raw json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		var v string
		switch x := m[k].(type) {
		case map[string]any, []any:
			v = "{…}"
		case string:
			v = x
		default:
			v = fmt.Sprint(x)
		}
		if k == "summary" && len(v) > 50 {
			v = v[:49] + "…"
		}
		parts = append(parts, k+": "+v)
	}
	return strings.Join(parts, ", ")
}

// resultSummary is the one line shown under a tool call.
func resultSummary(tool, out string, isErr bool) string {
	first := strings.TrimSpace(strings.SplitN(out, "\n", 2)[0])
	if isErr {
		return first
	}
	switch tool {
	case "get_config":
		return fmt.Sprintf("read config.json, %d lines", strings.Count(out, "\n")+1)
	case "update_config", "write_policy", "start_job", "eject_disk":
		return first
	case "ask_user":
		var ans Answer
		if json.Unmarshal([]byte(out), &ans) != nil {
			return first
		}
		got := strings.Join(ans.Selected, ", ")
		if ans.Other != "" {
			got = strings.TrimPrefix(got+", “"+ans.Other+"”", ", ")
		}
		if got == "" {
			got = "nothing ticked"
		}
		return got
	}
	var v any
	if json.Unmarshal([]byte(out), &v) != nil {
		return first
	}
	switch x := v.(type) {
	case []any:
		noun := map[string]string{"get_status": "set → storage pairs", "list_snapshots": "snapshots",
			"list_policies": "policies", "disk_usage": "entries"}[tool]
		if noun == "" {
			noun = "items"
		}
		return fmt.Sprintf("%d %s", len(x), noun)
	case map[string]any:
		if b, ok := x["backs_up"]; ok { // the dashboard's scan
			return fmt.Sprintf("%v in %v files, %v left out (from the dashboard scan at %v)", b, num(x["files"]), num(x["left_out_count"]), x["scanned_at"])
		}
		if b, ok := x["Bytes"]; ok { // a fresh scan
			return fmt.Sprintf("scanned: %s in %v files, %v left out", human(b), num(x["Files"]), num(x["ExcludedCount"]))
		}
		if r, ok := x["registered"].(map[string]any); ok {
			o, _ := x["unregistered_external"].([]any)
			return fmt.Sprintf("%d registered disks, %d other external", len(r), len(o))
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if len(keys) > 4 {
			keys = append(keys[:4], "…")
		}
		return "{" + strings.Join(keys, ", ") + "}"
	}
	return first
}

func num(v any) string {
	if f, ok := v.(float64); ok {
		s := fmt.Sprintf("%.0f", f)
		for i := len(s) - 3; i > 0; i -= 3 {
			s = s[:i] + "," + s[i:]
		}
		return s
	}
	return fmt.Sprint(v)
}

func human(v any) string {
	f, _ := v.(float64)
	units := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	i := 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%.0f B", f)
	}
	return fmt.Sprintf("%.1f %s", f, units[i])
}
