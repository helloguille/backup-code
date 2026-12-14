package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/helloguille/bak/internal/bak"
	"github.com/helloguille/bak/internal/cfg"
	"github.com/helloguille/bak/internal/diff"
	"github.com/helloguille/bak/internal/ops"
	"github.com/helloguille/bak/internal/volume"
	"github.com/pmezard/go-difflib/difflib"
)

type tool struct {
	name, desc string
	props      map[string]any
	required   []string
}

var tools = []tool{
	{"get_config", "Read bak's config file (storages, sets, excludes, schedules, retention). Returns the JSON, or says there is none yet.", nil, nil},
	{"update_config", "Propose a new complete config. The user sees a diff and approves or declines; it is validated first.",
		map[string]any{
			"config":  map[string]any{"type": "object", "description": "The complete new config"},
			"summary": map[string]any{"type": "string", "description": "One line saying what changes and why"},
		}, []string{"config", "summary"}},
	{"get_status", "Every set → storage pair: schedule, last success, next run, size, errors; plus the last check of each storage.", nil, nil},
	{"list_snapshots", "List snapshots stored on a storage (newest first, at most 50).",
		map[string]any{"storage": str("Storage name"), "set": str("Only this set (optional)")}, []string{"storage"}},
	{"diff_snapshots", "What changed between two snapshots of a set: added, removed and modified paths.",
		map[string]any{"storage": str("Storage name"), "set": str("Set name"),
			"from": str("Older snapshot: ID prefix or latest~N (default latest~1)"),
			"to":   str("Newer snapshot: ID prefix or latest (default latest)")}, []string{"storage", "set"}},
	{"preview_set", "Walk a set's folders with all rules and policies applied (no files read): totals, largest included folders, and excluded paths with the rule that excluded each.",
		map[string]any{"set": str("Set name"), "storage": str("Storage, since policies can differ per storage (optional)")}, []string{"set"}},
	{"disk_usage", "Sizes of the immediate sub-folders and files of a folder, largest first. Use it to find what is big before suggesting excludes.",
		map[string]any{"path": str("Folder, ~ allowed")}, []string{"path"}},
	{"list_volumes", "Registered disks (connected or not, free space) and other mounted external disks with their UUIDs.", nil, nil},
	{"list_policies", "Find every .backup.json under the configured sets.", nil, nil},
	{"read_policy", "Read the .backup.json of one folder.",
		map[string]any{"dir": str("Folder, ~ allowed")}, []string{"dir"}},
	{"write_policy", "Propose a .backup.json for a folder (or delete it). The user sees it and approves or declines.",
		map[string]any{"dir": str("Folder, ~ allowed"),
			"policy":  map[string]any{"type": "object", "description": "Complete policy: skip, exclude, only_storages, skip_storages, max_file_size, note"},
			"delete":  map[string]any{"type": "boolean", "description": "Remove the policy file instead"},
			"summary": str("One line saying what this does and why")}, []string{"dir", "summary"}},
	{"start_job", "Queue a job in the dashboard after the user approves: a backup of a set to a storage, a check of a storage (structure, 5% data read, 10 files compared), or a prune (apply keep rules, delete unused data).",
		map[string]any{"kind": map[string]any{"type": "string", "enum": []string{"backup", "check", "prune"}},
			"set": str("Set (backup only)"), "storage": str("Storage name")}, []string{"kind", "storage"}},
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }

func toolDefs() []anthropic.BetaToolUnionParam {
	out := make([]anthropic.BetaToolUnionParam, 0, len(tools))
	for _, t := range tools {
		props := t.props
		if props == nil {
			props = map[string]any{}
		}
		out = append(out, anthropic.BetaToolUnionParam{OfTool: &anthropic.BetaToolParam{
			Name:        t.name,
			Description: anthropic.String(t.desc),
			InputSchema: anthropic.BetaToolInputSchemaParam{Properties: props, Required: t.required},
		}})
	}
	return out
}

// runTool executes one tool call. Errors are returned to Claude as text.
func (a *Assistant) runTool(ctx context.Context, c *cfg.Config, name string, raw json.RawMessage) (string, bool) {
	var in struct {
		Config  json.RawMessage `json:"config"`
		Policy  json.RawMessage `json:"policy"`
		Summary string          `json:"summary"`
		Storage string          `json:"storage"`
		Set     string          `json:"set"`
		From    string          `json:"from"`
		To      string          `json:"to"`
		Path    string          `json:"path"`
		Dir     string          `json:"dir"`
		Kind    string          `json:"kind"`
		Delete  bool            `json:"delete"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return "invalid tool input: " + err.Error(), true
	}
	needCfg := name != "get_config" && name != "update_config" && name != "disk_usage" && name != "read_policy" && name != "write_policy"
	if needCfg && c == nil {
		return "there is no config yet at " + cfg.Path() + "; propose one with update_config", true
	}
	a.hooks.Activity(activityLine(name, in.Set, in.Storage, in.Path+in.Dir))
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	var out any
	var err error
	switch name {
	case "get_config":
		b, rerr := os.ReadFile(cfg.Path())
		if rerr != nil {
			return fmt.Sprintf("no config yet (it would live at %s). Example:\n%s", cfg.Path(), cfg.Example), false
		}
		return string(b), false
	case "update_config":
		return a.updateConfig(in.Config, in.Summary)
	case "get_status":
		out, err = status(c)
	case "list_snapshots":
		out, err = listSnapshots(ctx, c, in.Storage, in.Set)
	case "diff_snapshots":
		out, err = diffSnapshots(ctx, c, in.Storage, in.Set, in.From, in.To)
	case "preview_set":
		if a.hooks.Scan != nil && in.Storage == "" {
			if s := a.hooks.Scan(c, in.Set); s != nil {
				out = s // the dashboard's scan with the current config: no need to walk again
				break
			}
		}
		out, err = ops.Preview(ctx, c, in.Set, in.Storage)
	case "disk_usage":
		out, err = diskUsage(ctx, cfg.ExpandHome(in.Path))
	case "list_policies":
		out = ops.FindPolicies(ctx, c)
	case "list_volumes":
		reg := map[string]any{}
		for _, n := range c.VolumeNames() {
			v := c.Volumes[n]
			in, ok := volume.Find(v.UUID)
			reg[n] = map[string]any{"label": v.Label, "uuid": v.UUID, "connected": ok, "mount": in.Mount, "free": ops.HumanBytes(in.Free)}
		}
		var other []volume.Info
		for _, in := range volume.Mounted() {
			known := false
			for _, v := range c.Volumes {
				known = known || strings.EqualFold(v.UUID, in.UUID)
			}
			if in.External && !known {
				other = append(other, in)
			}
		}
		out = map[string]any{"registered": reg, "unregistered_external": other}
	case "read_policy":
		var p *cfg.Policy
		p, err = cfg.LoadPolicy(cfg.ExpandHome(in.Dir))
		if err == nil && p == nil {
			return "no .backup.json in " + in.Dir, false
		}
		out = p
	case "write_policy":
		return a.writePolicy(cfg.ExpandHome(in.Dir), in.Policy, in.Delete, in.Summary)
	case "start_job":
		return a.startJob(c, Job{Kind: in.Kind, Set: in.Set, Storage: in.Storage})
	default:
		return "unknown tool " + name, true
	}
	if err != nil {
		return err.Error(), true
	}
	b, _ := json.Marshal(out)
	if len(b) > 40000 {
		b = append(b[:40000], []byte("…(truncated)")...)
	}
	return string(b), false
}

func activityLine(tool, set, storage, path string) string {
	s := strings.ReplaceAll(tool, "_", " ")
	for _, x := range []string{set, storage, path} {
		if x != "" {
			s += " " + x
		}
	}
	return s + "…"
}

func (a *Assistant) updateConfig(raw json.RawMessage, summary string) (string, bool) {
	next, err := cfg.Parse(raw)
	if err != nil {
		return err.Error(), true
	}
	newText, _ := next.Marshal()
	oldText, _ := os.ReadFile(cfg.Path())
	d := unified(string(oldText), string(newText), "config.json")
	if d == "" {
		return "no change", false
	}
	if !a.hooks.Approve("Change config: "+summary, d) {
		return "The user declined this change.", false
	}
	if err := cfg.Save(next); err != nil {
		return err.Error(), true
	}
	return "Saved. Note: new storages still need `bak init <storage>` in a terminal.", false
}

func (a *Assistant) writePolicy(dir string, raw json.RawMessage, del bool, summary string) (string, bool) {
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return dir + " is not a folder", true
	}
	file := filepath.Join(dir, cfg.PolicyFile)
	old, _ := os.ReadFile(file)
	if del {
		if len(old) == 0 {
			return "there is no policy to delete", false
		}
		if !a.hooks.Approve("Delete "+file+": "+summary, unified(string(old), "", cfg.PolicyFile)) {
			return "The user declined this change.", false
		}
		if err := os.Remove(file); err != nil {
			return err.Error(), true
		}
		return "Deleted.", false
	}
	p, err := cfg.ParsePolicy(raw)
	if err != nil {
		return err.Error(), true
	}
	b, _ := json.MarshalIndent(p, "", "  ")
	d := unified(string(old), string(b)+"\n", file)
	if d == "" {
		return "no change", false
	}
	if !a.hooks.Approve("Write "+file+": "+summary, d) {
		return "The user declined this change.", false
	}
	if err := cfg.SavePolicy(dir, p); err != nil {
		return err.Error(), true
	}
	return "Saved.", false
}

func (a *Assistant) startJob(c *cfg.Config, j Job) (string, bool) {
	if a.hooks.StartJob == nil {
		return "jobs can only be started from the dashboard (run `bak`); tell the user the command instead", true
	}
	if _, ok := c.Storages[j.Storage]; !ok {
		return "no storage " + j.Storage, true
	}
	if j.Kind == "backup" {
		if s, ok := c.Sets[j.Set]; !ok || s.Targets[j.Storage] == nil {
			return fmt.Sprintf("set %q has no target %q", j.Set, j.Storage), true
		}
	}
	what := fmt.Sprintf("%s %s", j.Kind, j.Storage)
	if j.Set != "" {
		what = fmt.Sprintf("%s %s → %s", j.Kind, j.Set, j.Storage)
	}
	if !a.hooks.Approve("Run "+what+"?", "") {
		return "The user declined.", false
	}
	if err := a.hooks.StartJob(j); err != nil {
		return err.Error(), true
	}
	return "Queued; progress shows in the dashboard.", false
}

func unified(a, b, name string) string {
	if a == b {
		return ""
	}
	s, _ := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
		A: difflib.SplitLines(a), B: difflib.SplitLines(b),
		FromFile: name + " (now)", ToFile: name + " (proposed)", Context: 2,
	})
	return s
}

func status(c *cfg.Config) (any, error) {
	st, err := cfg.LoadState()
	if err != nil {
		return nil, err
	}
	type row struct {
		Set, Storage, Schedule, Keep string
		LastSuccess, LastError       string `json:",omitempty"`
		NextRun                      string
		Files                        int64  `json:",omitempty"`
		Size                         string `json:",omitempty"`
		Uploaded                     string `json:",omitempty"`
		Warnings                     int    `json:",omitempty"`
		Initialised                  bool
	}
	now := time.Now()
	var rows []row
	for _, p := range c.Pairs() {
		r := row{Set: p.Set, Storage: p.Storage, Schedule: p.Target.Schedule, Keep: p.Target.Keep.String(), Initialised: cfg.HasPassword(p.Storage)}
		sch, _ := cfg.ParseSchedule(p.Target.Schedule)
		var last time.Time
		if run := st.Runs[p.Key()]; run != nil {
			last = run.LastSuccess
			if !last.IsZero() {
				r.LastSuccess = last.Local().Format("2006-01-02 15:04")
				r.Files, r.Size, r.Uploaded, r.Warnings = run.Files, ops.HumanBytes(run.Bytes), ops.HumanBytes(run.NewBytes), run.Warnings
			}
			if run.LastError != "" && run.LastErrorAt.After(last) {
				r.LastError = run.LastErrorAt.Local().Format("2006-01-02 15:04") + ": " + run.LastError
			}
		}
		switch next := sch.Next(last); {
		case sch.Manual():
			r.NextRun = "manual only"
		case !now.Before(next):
			r.NextRun = "due now"
		default:
			r.NextRun = next.Local().Format("2006-01-02 15:04")
		}
		rows = append(rows, r)
	}
	return map[string]any{"now": now.Format("2006-01-02 15:04 MST"), "pairs": rows, "checks": st.Verify}, nil
}

func listSnapshots(ctx context.Context, c *cfg.Config, storage, set string) (any, error) {
	repo, err := ops.Open(ctx, c, storage)
	if err != nil {
		return nil, err
	}
	defer repo.Close()
	snaps, err := repo.Snapshots(ctx)
	if err != nil {
		return nil, err
	}
	if set != "" {
		snaps = snaps.OfSet(set)
	}
	type item struct {
		ID, Time, Set string
		Files         int64  `json:",omitempty"`
		Size, Added   string `json:",omitempty"`
		Warnings      int    `json:",omitempty"`
	}
	var out []item
	for i, sn := range snaps {
		if i == 50 {
			break
		}
		it := item{ID: sn.ID().Str(), Time: sn.Time.Local().Format("2006-01-02 15:04"), Set: sn.Set}
		if s := sn.Summary; s != nil {
			it.Files, it.Size, it.Added, it.Warnings = s.TotalFiles, ops.HumanBytes(s.TotalBytes), ops.HumanBytes(s.BytesAdded), len(s.Warnings)
		}
		out = append(out, it)
	}
	return map[string]any{"total": len(snaps), "snapshots": out}, nil
}

func diffSnapshots(ctx context.Context, c *cfg.Config, storage, set, from, to string) (any, error) {
	if from == "" {
		from = "latest~1"
	}
	if to == "" {
		to = "latest"
	}
	repo, err := ops.Open(ctx, c, storage)
	if err != nil {
		return nil, err
	}
	defer repo.Close()
	snaps, err := repo.Snapshots(ctx)
	if err != nil {
		return nil, err
	}
	a, err := ops.FindSnapshot(snaps, set, from)
	if err != nil {
		return nil, err
	}
	b, err := ops.FindSnapshot(snaps, set, to)
	if err != nil {
		return nil, err
	}
	var changes []string
	st, err := diff.Trees(ctx, repo, a.Tree, b.Tree, func(ch diff.Change) {
		if len(changes) < 200 {
			changes = append(changes, fmt.Sprintf("%c %s (%s)", ch.Kind, ch.Path, ops.HumanBytes(ch.Size)))
		}
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"from": snapLabel(a), "to": snapLabel(b), "added": st.Added, "removed": st.Removed, "modified": st.Modified,
		"bytes_added": ops.HumanBytes(st.AddedBytes), "bytes_removed": ops.HumanBytes(st.RemovedBytes), "changes": changes,
	}, nil
}

func snapLabel(s *bak.Snapshot) string {
	return s.ID().Str() + " " + s.Time.Local().Format("2006-01-02 15:04")
}

// diskUsage sizes the children of dir, stopping at ctx's deadline.
func diskUsage(ctx context.Context, dir string) (any, error) {
	des, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	type entry struct {
		Name  string
		Size  string
		bytes int64
		Files int64 `json:",omitempty"`
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	var out []entry
	partial := false
	for _, de := range des {
		p := filepath.Join(dir, de.Name())
		e := entry{Name: de.Name()}
		if de.IsDir() {
			e.Name += "/"
			_ = filepath.WalkDir(p, func(_ string, d os.DirEntry, err error) error {
				if ctx.Err() != nil {
					partial = true
					return filepath.SkipAll
				}
				if err == nil && !d.IsDir() {
					if fi, err := d.Info(); err == nil {
						e.bytes += fi.Size()
						e.Files++
					}
				}
				return nil
			})
		} else if fi, err := de.Info(); err == nil {
			e.bytes = fi.Size()
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].bytes > out[j].bytes })
	var total int64
	for i := range out {
		total += out[i].bytes
		out[i].Size = ops.HumanBytes(out[i].bytes)
	}
	if len(out) > 40 {
		out = out[:40]
	}
	return map[string]any{"path": dir, "total": ops.HumanBytes(total), "partial": partial, "entries": out}, nil
}
