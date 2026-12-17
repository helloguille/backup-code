package assistant

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/helloguille/backup-code/internal/cfg"
)

// TestTools runs each tool locally (no API calls): reads work, and changes
// only happen when Approve says yes.
func TestTools(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	_ = os.MkdirAll(filepath.Join(src, "cache"), 0o755)
	_ = os.WriteFile(filepath.Join(src, "a.txt"), []byte("hello"), 0o644)
	_ = os.WriteFile(filepath.Join(src, "cache", "big"), make([]byte, 4096), 0o644)
	t.Setenv("BACKUP_CODE_CONFIG", filepath.Join(dir, "config.json"))
	t.Setenv("BACKUP_CODE_STATE", filepath.Join(dir, "state"))

	approve := false
	var shown string
	a := New(Hooks{Approve: func(ap Approval) Decision { shown = ap.Title + "\n" + ap.Detail; return Decision{Yes: approve} }})
	run := func(c *cfg.Config, name string, in any) (string, bool) {
		b, _ := json.Marshal(in)
		return a.runTool(context.Background(), c, name, b)
	}

	conf := map[string]any{
		"storages": map[string]any{"ssd": map[string]any{"type": "local", "path": filepath.Join(dir, "repo")}},
		"sets": map[string]any{"p": map[string]any{"include": []string{src},
			"targets": map[string]any{"ssd": map[string]any{"schedule": "daily", "keep": 3}}}},
	}
	if out, _ := run(nil, "update_config", map[string]any{"config": conf, "summary": "unread"}); !strings.Contains(out, "get_config") {
		t.Fatalf("a change without reading the config first should be refused: %s", out)
	}
	run(nil, "get_config", nil)
	if out, _ := run(nil, "update_config", map[string]any{"config": conf, "summary": "first config"}); !strings.Contains(out, "declined") {
		t.Fatalf("declined change should say so: %s", out)
	}
	if _, err := os.Stat(cfg.Path()); err == nil {
		t.Fatal("declined config was written")
	}
	if !strings.Contains(shown, "+") {
		t.Errorf("approval should show a diff: %q", shown)
	}
	approve = true
	if out, isErr := run(nil, "update_config", map[string]any{"config": conf, "summary": "first config"}); isErr {
		t.Fatalf("update_config: %s", out)
	}
	c, err := cfg.Load()
	if err != nil {
		t.Fatal(err)
	}
	if out, isErr := run(c, "update_config", map[string]any{"config": map[string]any{"sets": map[string]any{"x": map[string]any{}}}, "summary": "bad"}); !isErr || !strings.Contains(out, "invalid") {
		t.Errorf("invalid config must be rejected: %s", out)
	}

	out, isErr := run(c, "preview_set", map[string]any{"set": "p"})
	if isErr || !strings.Contains(out, `"Files":2`) {
		t.Errorf("preview: %s", out)
	}
	if out, isErr = run(c, "write_policy", map[string]any{"dir": filepath.Join(src, "cache"), "policy": map[string]any{"skip": true, "note": "rebuildable"}, "summary": "skip cache"}); isErr {
		t.Fatalf("write_policy: %s", out)
	}
	out, _ = run(c, "preview_set", map[string]any{"set": "p"})
	if !strings.Contains(out, `"Files":1`) || !strings.Contains(out, `"reason":"skip"`) || !strings.Contains(out, `cache/.backup.json"`) {
		t.Errorf("policy not applied in preview: %s", out)
	}
	if out, isErr = run(c, "list_policies", nil); isErr || !strings.Contains(out, "rebuildable") {
		t.Errorf("list_policies: %s", out)
	}
	if out, isErr = run(c, "disk_usage", map[string]any{"path": src}); isErr || !strings.Contains(out, "cache/") {
		t.Errorf("disk_usage: %s", out)
	}
	if out, isErr = run(c, "get_status", nil); isErr || !strings.Contains(out, `"Set":"p"`) {
		t.Errorf("get_status: %s", out)
	}
	if out, isErr = run(c, "start_job", map[string]any{"kind": "backup", "set": "p", "storage": "ssd"}); !isErr {
		t.Errorf("start_job without a dashboard should explain: %s", out)
	}
	if len(toolDefs()) != len(tools) {
		t.Error("tool definitions incomplete")
	}
}

// The assistant cannot change a storage's encryption: only setting the
// storage up does.
func TestEncryptionIsNotTheAssistants(t *testing.T) {
	yes, no := true, false
	mk := func(e *bool) *cfg.Config {
		return &cfg.Config{Storages: map[string]*cfg.Storage{"RED": {Type: "local", Path: "/x", Encrypted: e}}}
	}
	for _, c := range []struct{ from, to *bool }{{&yes, &no}, {nil, &no}, {&yes, nil}} {
		if encryptionChanged(mk(c.from), mk(c.to)) == "" {
			t.Errorf("%v → %v was allowed", c.from, c.to)
		}
	}
	if why := encryptionChanged(mk(&yes), mk(&yes)); why != "" {
		t.Errorf("no change refused: %s", why)
	}
}

// start_job returns when the job has finished, with its result; or when
// the user stops waiting, while the job goes on.
func TestStartJobWaitsForTheResult(t *testing.T) {
	c := &cfg.Config{Storages: map[string]*cfg.Storage{"RED": {Type: "local", Path: "/x"}},
		Sets: map[string]*cfg.Set{"docs": {Targets: map[string]*cfg.Target{"RED": {}}}}}
	done := make(chan JobDone, 1)
	a := New(Hooks{
		Approve:  func(Approval) Decision { return Decision{Yes: true} },
		StartJob: func(Job) (<-chan JobDone, error) { return done, nil },
		Activity: func(string) {},
	})
	go func() { time.Sleep(50 * time.Millisecond); done <- JobDone{Summary: "891 files"} }()
	out, isErr := a.startJob(t.Context(), c, Job{Kind: "backup", Set: "docs", Storage: "RED"})
	if isErr || !strings.Contains(out, "finished: 891 files") {
		t.Fatalf("got %q", out)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if out, _ := a.startJob(ctx, c, Job{Kind: "backup", Set: "docs", Storage: "RED"}); !strings.Contains(out, "stopped waiting") {
		t.Fatalf("got %q", out)
	}
}
