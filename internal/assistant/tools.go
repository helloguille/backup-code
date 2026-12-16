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

	"github.com/helloguille/backup-code/internal/sched"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/pmezard/go-difflib/difflib"

	"github.com/helloguille/backup-code/internal/bak"
	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/diff"
	"github.com/helloguille/backup-code/internal/ops"
	"github.com/helloguille/backup-code/internal/volume"
)

type tool struct {
	name, desc string
	props      map[string]any
	required   []string
}

var tools = []tool{
	{"get_config", "Read backup-code's config file (storages, sets, excludes, schedules, retention). Returns the JSON, or says there is none yet.", nil, nil},
	{"update_config", "Propose a new complete config. The user sees a diff and approves or declines; it is validated first.",
		map[string]any{
			"config":  map[string]any{"type": "object", "description": "The complete new config"},
			"summary": map[string]any{"type": "string", "description": "One line saying what changes and why"},
		}, []string{"config", "summary"}},
	{"get_status", "Every set → storage pair: schedule, last success, next run, size, errors; plus the last check of each storage, and whether the hourly job that runs scheduled backups is running.", nil, nil},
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
	{"find_sources", "Everything this computer can reach that may hold the user's information: home folders, cloud accounts synced here (iCloud Drive, Google Drive, Dropbox, OneDrive; with local size and online-only files), and external disks with their role. Each says whether a set includes it. Start here when asked what to back up.", nil, nil},
	{"list_volumes", "Registered disks (connected or not, free space) and other mounted external disks with their UUIDs.", nil, nil},
	{"list_policies", "Find every .backup.json under the configured sets.", nil, nil},
	{"read_policy", "Read the .backup.json of one folder.",
		map[string]any{"dir": str("Folder, ~ allowed")}, []string{"dir"}},
	{"write_policy", "Propose a .backup.json for a folder (or delete it). The user sees it and approves or declines.",
		map[string]any{"dir": str("Folder, ~ allowed"),
			"policy":  map[string]any{"type": "object", "description": "Complete policy: skip, exclude, only_storages, skip_storages, max_file_size, note"},
			"delete":  map[string]any{"type": "boolean", "description": "Remove the policy file instead"},
			"summary": str("One line saying what this does and why")}, []string{"dir", "summary"}},
	{"ask_user", "Show the user a checklist and wait for the answer. Only for a decision before a change (which folders to add, which storage, which fix), not for ordinary answers. Returns the labels ticked, and any text typed in the extra 'something else' row.",
		map[string]any{"question": str("The question, one short sentence"),
			"multi_select": map[string]any{"type": "boolean", "description": "true: tick any number (checkboxes); false: pick one"},
			"options": map[string]any{"type": "array", "minItems": 1, "maxItems": 12, "items": map[string]any{
				"type": "object", "required": []string{"label"},
				"properties": map[string]any{
					"label":   str("Short and unique, e.g. a path like ~/Pictures"),
					"detail":  str("Size and why, one line (optional)"),
					"checked": map[string]any{"type": "boolean", "description": "Pre-ticked: you recommend it"},
				}}}}, []string{"question", "options"}},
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
	if name == "ask_user" {
		return a.ask(raw)
	}
	needCfg := name != "get_config" && name != "update_config" && name != "disk_usage" && name != "read_policy" && name != "write_policy"
	if needCfg && c == nil {
		if a.cfgErr != nil {
			return "the config at " + cfg.Path() + " exists but could not be loaded: " + a.cfgErr.Error() +
				". Tell the user; read it with get_config and propose a fix with update_config", true
		}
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
		text := string(b)
		a.read = &text // update_config builds on exactly this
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
	case "find_sources":
		out = findSources(ctx, c)
	case "list_volumes":
		reg := map[string]any{}
		for _, n := range c.VolumeNames() {
			v := c.Volumes[n]
			in, ok := volume.Find(v.UUID)
			reg[n] = map[string]any{"label": v.Label, "uuid": v.UUID, "connected": ok, "mount": in.Mount, "free": ops.HumanBytes(in.Free),
				"backup_media": v.BackupMedia, "note": v.Note}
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
	if a.read == nil || *a.read != string(oldText) { // never from an older copy: it would undo what changed since
		a.read = nil
		return "the config file changed since you last read it (renamed in the dashboard, edited in Plan, or not read yet in this conversation). Call get_config, then propose the change again from what it returns", true
	}
	d := unified(string(oldText), string(newText), "config.json")
	if d == "" {
		return "no change", false
	}
	if dec := a.hooks.Approve(Approval{Title: "Change config: " + summary, Detail: d,
		Question: "Do you want to save this change to config.json?"}); !dec.Yes {
		return declined(dec), false
	}
	if err := cfg.Save(next); err != nil {
		return err.Error(), true
	}
	saved, _ := os.ReadFile(cfg.Path())
	text := string(saved)
	a.read = &text
	return "Saved. Note: new storages still need `backup-code init <storage>` in a terminal.", false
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
		if dec := a.hooks.Approve(Approval{Title: "Delete " + file + ": " + summary, Detail: unified(string(old), "", cfg.PolicyFile),
			Question: "Do you want to delete " + tildePath(file) + "?"}); !dec.Yes {
			return declined(dec), false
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
	if dec := a.hooks.Approve(Approval{Title: "Write " + file + ": " + summary, Detail: d,
		Question: "Do you want to write " + tildePath(file) + "?"}); !dec.Yes {
		return declined(dec), false
	}
	if err := cfg.SavePolicy(dir, p); err != nil {
		return err.Error(), true
	}
	return "Saved.", false
}

func (a *Assistant) startJob(c *cfg.Config, j Job) (string, bool) {
	if a.hooks.StartJob == nil {
		return "jobs can only be started from the dashboard (run `backup-code`); tell the user the command instead", true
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
	if dec := a.hooks.Approve(Approval{Title: "Run " + what,
		Question: "Do you want to start this " + j.Kind + " now?"}); !dec.Yes {
		return declined(dec), false
	}
	if err := a.hooks.StartJob(j); err != nil {
		return err.Error(), true
	}
	return "Queued. Jobs run one at a time. Tell the user: live progress is the bar at the bottom of the screen (on every tab); press 1 for the Overview tab, where each set shows its last good backup once it finishes.", false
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

type statusRow struct {
	Set, Storage, Schedule, Keep string
	State                        ops.State // the badge the dashboard shows: say it in these words
	Why                          string    `json:",omitempty"` // what the badge means
	LastSuccess, LastError       string    `json:",omitempty"`
	NextRun                      string    // when the schedule makes it due
	ExpectedStart                string    `json:",omitempty"` // when the hourly job will actually start it
	Files                        int64     `json:",omitempty"`
	Size                         string    `json:",omitempty"`
	Uploaded                     string    `json:",omitempty"`
	Warnings                     int       `json:",omitempty"`
	Unencrypted                  bool      `json:",omitempty"`
	ReadableCopy                 string    `json:",omitempty"` // the latest snapshot as plain files
}

// status is the get_status tool: every set → storage, plus checks.
func status(c *cfg.Config) (any, error) {
	rows, err := statusRows(c)
	if err != nil {
		return nil, err
	}
	st, _ := cfg.LoadState()
	var checks any
	if st != nil {
		checks = st.Verify
	}
	return map[string]any{"now": time.Now().Format("2006-01-02 15:04 MST"), "pairs": rows, "checks": checks,
		"automatic_backups": automaticNote(sched.Get(), time.Now())}, nil
}

func statusRows(c *cfg.Config) ([]statusRow, error) {
	st, err := cfg.LoadState()
	if err != nil {
		return nil, err
	}
	type row = statusRow
	now := time.Now()
	auto := sched.Get()
	var rows []row
	for _, p := range c.Pairs() {
		r := row{Set: p.Set, Storage: p.Storage, Schedule: p.Target.Schedule, Keep: p.Target.Keep.String()}
		r.State, r.Why = ops.Judge(c, st.Runs[p.Key()], p, now)
		if r.State == ops.StateMigrate {
			r.Why += ": the user runs backup-code migrate " + p.Set + " " + p.Storage + " (or M in Overview)"
		}
		if r.Unencrypted = c.Sets[p.Set].Open(); r.Unencrypted {
			if dir, err := ops.LatestDir(c, p.Storage, p.Set); err == nil {
				r.ReadableCopy = dir
			}
		}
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
		next := sch.Next(last)
		switch {
		case sch.Manual():
			r.NextRun = "manual only"
		case !now.Before(next):
			r.NextRun = "due now"
		default:
			r.NextRun = next.Local().Format("2006-01-02 15:04")
		}
		if !sch.Manual() {
			if at, ok := auto.Expected(next, now); ok {
				r.ExpectedStart = at.Local().Format("Mon 2006-01-02 15:04") + " (first hourly check after it is due"
				if r.State == ops.StateOffline {
					r.ExpectedStart += "; only if the storage is reachable then"
				} else if c.Storages[p.Storage] != nil && c.Storages[p.Storage].Volume != "" {
					r.ExpectedStart += "; only if the disk is connected then, otherwise at the first check after it is"
				}
				r.ExpectedStart += "; if the computer is asleep, at the first check after it wakes)"
			} else {
				r.ExpectedStart = "never on its own: automatic backups are not running"
			}
		}
		rows = append(rows, r)
	}
	return rows, nil
}

func listSnapshots(ctx context.Context, c *cfg.Config, storage, set string) (any, error) {
	snaps, err := ops.Snapshots(ctx, c, storage)
	if err != nil {
		return nil, err
	}
	if set != "" {
		snaps = snaps.OfSet(set)
	}
	type item struct {
		ID, Time, Set string
		Unencrypted   bool   `json:",omitempty"`
		Files         int64  `json:",omitempty"`
		Size, Added   string `json:",omitempty"`
		Warnings      int    `json:",omitempty"`
	}
	var out []item
	for i, sn := range snaps {
		if i == 50 {
			break
		}
		it := item{ID: sn.ID().Str(), Time: sn.Time.Local().Format("2006-01-02 15:04"), Set: sn.Set, Unencrypted: sn.Open}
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
	snaps, err := ops.Snapshots(ctx, c, storage)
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
	repo, err := ops.OpenPair(ctx, c, storage, a, b)
	if err != nil {
		return nil, err
	}
	defer repo.Close()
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

func (a *Assistant) ask(raw json.RawMessage) (string, bool) {
	var q Question
	if err := json.Unmarshal(raw, &q); err != nil || len(q.Options) == 0 {
		return "ask_user needs a question and at least one option", true
	}
	if a.hooks.Ask == nil {
		return "this interface cannot show a checklist; ask in your text instead", true
	}
	ans, ok := a.hooks.Ask(q)
	if !ok {
		return "the user dismissed the question without answering", false
	}
	b, _ := json.Marshal(ans)
	return string(b), false
}

func tildePath(p string) string {
	if home, err := os.UserHomeDir(); err == nil {
		return tilde(home, p)
	}
	return p
}
