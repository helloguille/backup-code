package ui

import (
	"os"
	"path/filepath"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/sys"
)

// editedMsg reports that the editor closed on a .backup.json.
type editedMsg struct {
	err    error
	config bool // the config was edited: load it again
}

// editPolicy opens dir/.backup.json in $EDITOR (creating it from a
// template) and checks it afterwards.
func editPolicy(dir string) tea.Cmd {
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return func() tea.Msg { return editedMsg{err: os.ErrNotExist} }
	}
	file := filepath.Join(dir, cfg.PolicyFile)
	if _, err := os.Stat(file); os.IsNotExist(err) {
		_ = os.WriteFile(file, []byte(cfg.PolicyTemplate), 0o644)
	}
	c := sys.EditorCommand(file)
	return tea.ExecProcess(c, func(err error) tea.Msg {
		if err == nil {
			_, err = cfg.LoadPolicy(dir)
		}
		return editedMsg{err: err}
	})
}

// editRule opens the file an exclusion comes from: a .backup.json, or the
// config for global and set excludes.
func editRule(origin string) tea.Cmd {
	switch origin {
	case "":
		return nil
	case "global", "set":
		c := sys.EditorCommand(cfg.Path())
		return tea.ExecProcess(c, func(err error) tea.Msg {
			if err == nil {
				_, err = cfg.Load()
			}
			return editedMsg{err: err, config: true}
		})
	}
	return editPolicy(filepath.Dir(origin))
}
