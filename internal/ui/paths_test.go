package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/helloguille/backup-code/internal/cfg"
)

func TestAddPaths(t *testing.T) {
	home, _ := os.UserHomeDir()
	root := filepath.Join(t.TempDir(), "code")
	for _, d := range []string{"shop", "notes", "scripts"} {
		_ = os.MkdirAll(filepath.Join(root, d), 0o755)
	}
	_ = home
	c := &cfg.Config{Sets: map[string]*cfg.Set{"projects": {Include: []string{root}}}}
	shop := tilde(filepath.Join(root, "shop"))
	for _, tc := range []struct{ in, want string }{
		{"The Shop project is backed up weekly.", "The Shop project (`" + shop + "`) is backed up weekly."},
		{"The shop folder is excluded.", "The shop folder (`" + shop + "`) is excluded."},
		{"Run the scripts now.", "Run the scripts now."}, // a plain word
		{"Shop (" + shop + ") is fine. Shop again.", "Shop (" + shop + ") is fine. Shop again."},
		{"See `shop` there.", "See `shop` there."},
	} {
		if got := addPaths(c, tc.in); got != tc.want {
			t.Errorf("%q:\n got %q\nwant %q", tc.in, got, tc.want)
		}
	}
}
