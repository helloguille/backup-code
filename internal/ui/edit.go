package ui

import (
	"os"
	"path/filepath"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/helloguille/bak/internal/cfg"
	"github.com/helloguille/bak/internal/sys"
)

// editedMsg reports that the editor closed on a .backup.json.
type editedMsg struct{ err error }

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
