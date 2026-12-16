package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/table"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/helloguille/backup-code/internal/assistant"
)

// chatPicker lists saved conversations in a Bubbles table.
type chatPicker struct {
	chats []*savedChat
	t     table.Model
}

func newChatPicker(width int) *chatPicker {
	p := &chatPicker{chats: listChats()}
	titleW := max(width-16-10-10-12, 20)
	var rows []table.Row
	for _, c := range p.chats {
		q := 0
		for _, e := range c.Entries {
			if e.Who == "you" {
				q++
			}
		}
		title := strings.Join(strings.Fields(c.Title), " ")
		rows = append(rows, table.Row{c.Updated.Local().Format("Mon 2 Jan 15:04"), fmt.Sprint(q),
			assistant.Tokens(c.Usage.InputTotal() + c.Usage.Output), title})
	}
	st := table.DefaultStyles()
	st.Header = sHeader.Padding(0, 1).BorderStyle(lipgloss.NormalBorder()).BorderBottom(true).BorderForeground(cFaint)
	st.Cell = lipgloss.NewStyle().Padding(0, 1)
	st.Selected = lipgloss.NewStyle().Bold(true).Foreground(cText).Background(cAccentBg)
	p.t = table.New(
		table.WithColumns([]table.Column{{Title: "LAST USED", Width: 16}, {Title: "QUESTIONS", Width: 9},
			{Title: "TOKENS", Width: 8}, {Title: "FIRST QUESTION", Width: titleW}}),
		table.WithRows(rows), table.WithStyles(st), table.WithFocused(true),
		table.WithHeight(min(len(rows), 15)+2))
	return p
}

// update returns the chosen conversation, or done with nil on esc.
func (p *chatPicker) update(k tea.KeyMsg) (*savedChat, bool) {
	switch k.String() {
	case "esc", "ctrl+o", "q":
		return nil, true
	case "enter":
		if i := p.t.Cursor(); i >= 0 && i < len(p.chats) {
			return p.chats[i], true
		}
		return nil, true
	}
	p.t, _ = p.t.Update(k)
	return nil, false
}

func (p *chatPicker) view() string {
	if len(p.chats) == 0 {
		return "\n " + sDim.Render("No saved conversations yet.") + "\n\n " + help("esc", "back")
	}
	return "\n " + sBold.Render("Conversations") + sDim.Render("  saved after every answer") + "\n\n" +
		indent(p.t.View(), " ") + "\n\n " + help("↑↓", "select", "enter", "continue it", "esc", "back")
}
