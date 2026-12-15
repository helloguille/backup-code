package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/helloguille/bak/internal/cfg"
)

func TestAddPaths(t *testing.T) {
	home, _ := os.UserHomeDir()
	root := filepath.Join(t.TempDir(), "webapps")
	for _, d := range []string{"pms", "cityguide", "scripts"} {
		_ = os.MkdirAll(filepath.Join(root, d), 0o755)
	}
	_ = home
	c := &cfg.Config{Sets: map[string]*cfg.Set{"projects": {Include: []string{root}}}}
	pms := tilde(filepath.Join(root, "pms"))
	for _, tc := range []struct{ in, want string }{
		{"The PMS project is backed up weekly.", "The PMS project (`" + pms + "`) is backed up weekly."},
		{"The pms folder is excluded.", "The pms folder (`" + pms + "`) is excluded."},
		{"Run the scripts now.", "Run the scripts now."}, // a plain word
		{"PMS (" + pms + ") is fine. PMS again.", "PMS (" + pms + ") is fine. PMS again."},
		{"See `pms` there.", "See `pms` there."},
	} {
		if got := addPaths(c, tc.in); got != tc.want {
			t.Errorf("%q:\n got %q\nwant %q", tc.in, got, tc.want)
		}
	}
}
