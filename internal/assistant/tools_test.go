package assistant

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
