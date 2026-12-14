package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/helloguille/bak/internal/assistant"
	"github.com/helloguille/bak/internal/cfg"
	"github.com/helloguille/bak/internal/ops"
)

type chatEntry struct {
	who    string // "you", "claude", "tool", "note", "error"
	text   string // for tools: name(args)
	id     string // tool call id
	result string // tool result summary ("" while running)
	isErr  bool
}

type chatView struct {
	ctx      context.Context
	asst     *assistant.Assistant
	input    textinput.Model
	vp       viewport.Model
	entries  []chatEntry
	busy     bool
	activity string
	cancel   context.CancelFunc
	approval *approvalMsg
	w, h     int
	cfg      *cfg.Config
	cover    map[string]ops.Coverage
	changed  bool // a change was approved during this answer
	sentAt   time.Time
	session  assistant.Usage // tokens since the conversation started
	stopped  bool            // the user pressed esc
}

type (
	replyMsg struct {
		text string
		err  error
	}
	activityMsg string
	stepMsg     assistant.Step
	approvalMsg struct {
		title, detail string
		answer        chan bool
	}
)

func newChat(ctx context.Context) chatView {
	in := textinput.New()
	in.Prompt = "› "
	in.Placeholder = "Ask about your backups — e.g. “what's taking the most space in projects?”"
	in.CharLimit = 4000
	v := chatView{ctx: ctx, input: in, vp: viewport.New(80, 20)}
	v.asst = assistant.New(assistant.Hooks{
		Approve: func(title, detail string) bool {
			ch := make(chan bool, 1)
			send(approvalMsg{title: title, detail: detail, answer: ch})
			return <-ch
		},
		StartJob: func(j assistant.Job) error { send(queueJobMsg(j)); return nil },
		Activity: func(s string) { send(activityMsg(s)) },
		Step:     func(s assistant.Step) { send(stepMsg(s)) },
		Scan:     scanForAssistant,
	})
	v.entries = []chatEntry{{who: "note", text: "I can explain what is backed up and why, find what is taking space, " +
		"suggest excludes or .backup.json policies, read snapshots and diffs, and queue backups or checks. " +
		"Every change waits for your yes. Ctrl+L starts over."}}
	return v
}

// typing reports whether keys should go to the input (not to global shortcuts).
func (v *chatView) typing() bool { return v.approval == nil }

func (v *chatView) resize(w, h int) {
	v.w, v.h = w, h
	v.input.Width = w - 6
	v.vp.Width = w - 2
	v.vp.Height = h - 4
	v.render()
}

func (v *chatView) update(m *model, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case activityMsg:
		v.activity = string(msg)
		return nil
	case stepMsg:
		switch msg.Kind {
		case "text":
			v.entries = append(v.entries, chatEntry{who: "claude", text: msg.Text})
		case "call":
			v.entries = append(v.entries, chatEntry{who: "tool", id: msg.ID, text: msg.Tool + "(" + msg.Args + ")"})
		case "usage":
			v.entries = append(v.entries, chatEntry{who: "usage", text: msg.Text})
			v.session = v.session.Plus(*msg.Usage)
		case "result":
			for i := len(v.entries) - 1; i >= 0; i-- {
				if e := &v.entries[i]; e.who == "tool" && e.id == msg.ID {
					e.result, e.isErr = msg.Text, msg.IsErr
					break
				}
			}
		}
		v.render()
		return nil
	case approvalMsg:
		v.approval = &msg
		v.render()
		return nil
	case replyMsg:
		v.busy, v.activity = false, "" // the text arrived step by step
		switch {
		case msg.err != nil && v.stopped:
			v.entries = append(v.entries, chatEntry{who: "note", text: "stopped"})
		case msg.err != nil:
			v.entries = append(v.entries, chatEntry{who: "error", text: msg.err.Error()})
		}
		v.stopped = false
		m.reload() // the assistant may have changed config or policies
		v.cfg = m.cfg
		if v.changed {
			m.scanForce, v.changed = true, false
		}
		v.render()
		return nil
	case tea.KeyMsg:
		if v.approval != nil {
			switch msg.String() {
			case "y", "Y", "enter":
				v.decide(true)
			case "n", "N", "esc":
				v.decide(false)
			}
			return nil
		}
		switch msg.String() {
		case "enter":
			text := strings.TrimSpace(v.input.Value())
			if text == "" || v.busy {
				return nil
			}
			v.input.SetValue("")
			v.entries = append(v.entries, chatEntry{who: "you", text: text})
			v.cfg = m.cfg
			v.busy, v.activity = true, "thinking…"
			v.sentAt, v.stopped = time.Now(), false
			v.render()
			ctx, cancel := context.WithCancel(v.ctx)
			v.cancel = cancel
			asst := v.asst
			return func() tea.Msg {
				defer cancel()
				out, err := asst.Ask(ctx, text)
				return replyMsg{text: out, err: err}
			}
		case "esc":
			// A long paste can end in a stray escape byte; ignore esc right
			// after sending so it cannot cancel the question just asked.
			if v.busy && v.cancel != nil && time.Since(v.sentAt) > time.Second {
				v.stopped = true
				v.cancel()
			}
			return nil
		case "ctrl+l":
			if !v.busy {
				v.asst.Reset()
				v.entries = v.entries[:1]
				v.session = assistant.Usage{}
				v.render()
			}
			return nil
		case "pgup", "pgdown", "up", "down":
			var c tea.Cmd
			v.vp, c = v.vp.Update(msg)
			return c
		}
		var c tea.Cmd
		v.input, c = v.input.Update(msg)
		return c
	}
	return nil
}

func (v *chatView) decide(yes bool) {
	a := v.approval
	v.approval = nil
	word := "declined"
	if yes {
		word, v.changed = "approved", true
	}
	v.entries = append(v.entries, chatEntry{who: "note", text: word + ": " + a.title})
	a.answer <- yes
	v.render()
}

func (v *chatView) render() {
	width := v.w - 6
	if width < 20 {
		width = 20
	}
	wrap := lipgloss.NewStyle().Width(width)
	var b strings.Builder
	// hang indents wrapped lines under a 2-column marker.
	hang := func(marker, text string, style lipgloss.Style) string {
		body := lipgloss.NewStyle().Width(width - 2).Render(text)
		return marker + strings.ReplaceAll(style.Render(body), "\n", "\n  ")
	}
	for i, e := range v.entries {
		switch e.who {
		case "you":
			b.WriteString(hang(sAccent.Render("› "), e.text, sBold) + "\n\n")
		case "claude":
			b.WriteString(hang("● ", v.markup(e.text), sText) + "\n\n")
		case "tool":
			name, args, _ := strings.Cut(e.text, "(")
			dot := sOK.Render("● ")
			res := e.result
			switch {
			case res == "" && v.busy:
				dot, res = sAccent.Render("● "), "running…"
			case e.isErr:
				dot = sFail.Render("● ")
			}
			b.WriteString(hang(dot, sBold.Render(name)+sDim.Render("("+args), sText) + "\n")
			resStyle := sDim
			if e.isErr {
				resStyle = sFail
			}
			b.WriteString(hang("  ", sDim.Render("⎿  ")+resStyle.Render(res), sText) + "\n")
			if i+1 >= len(v.entries) || v.entries[i+1].who != "tool" {
				b.WriteString("\n")
			}
		case "usage":
			b.WriteString(sDim.Render(wrap.Render("  "+e.text)) + "\n\n")
		case "error":
			b.WriteString(sFail.Render(wrap.Render(e.text)) + "\n\n")
		default:
			b.WriteString(sDim.Render(wrap.Render(e.text)) + "\n\n")
		}
	}
	if a := v.approval; a != nil {
		body := sBold.Render(a.title)
		if a.detail != "" {
			body += "\n\n" + colorDiff(a.detail)
		}
		b.WriteString(sApprove.Width(width).Render(body) + "\n")
	}
	v.vp.SetContent(b.String())
	v.cover = nil // judged again next time: the config may change
	v.vp.GotoBottom()
}

func (v *chatView) view(m *model) string {
	var bottom string
	switch {
	case v.approval != nil:
		bottom = " " + sBold.Render("Apply this?") + "  " + help("y", "yes", "n", "no")
	case v.busy:
		bottom = " " + m.spin.View() + " " + sDim.Render(v.activity) + "   " + help("esc", "stop")
	default:
		bottom = " " + v.input.View()
	}
	model := assistant.DefaultModel
	if v.cfg != nil && v.cfg.Assistant.Model != "" {
		model = v.cfg.Assistant.Model
	}
	info := model
	if v.session.Requests > 0 {
		info = fmt.Sprintf("%s · this conversation: %s in, %s out", v.session.Model,
			assistant.Tokens(v.session.InputTotal()), assistant.Tokens(v.session.Output))
	}
	bottom += "\n " + sDim.Render(info)
	return lipgloss.NewStyle().PaddingLeft(1).Render(v.vp.View()) + "\n\n" + bottom
}

// markup renders the light Markdown Claude writes: **bold**, and `code`
// spans without their backticks. A span naming a path or pattern is
// coloured by what a backup does with it: green backed up, red left out.
func (v *chatView) markup(text string) string {
	var b strings.Builder
	for i, part := range strings.Split(text, "`") {
		if i%2 == 1 {
			b.WriteString(v.codeSpan(part))
			continue
		}
		for j, seg := range strings.Split(part, "**") {
			if j%2 == 1 {
				b.WriteString(sBold.Render(seg))
			} else {
				b.WriteString(seg)
			}
		}
	}
	return b.String()
}

func (v *chatView) codeSpan(s string) string {
	if v.cover == nil {
		v.cover = map[string]ops.Coverage{}
	}
	c, ok := v.cover[s]
	if !ok {
		c = ops.Classify(v.cfg, s)
		v.cover[s] = c
	}
	switch c {
	case ops.Included:
		return sOK.Render(s)
	case ops.Excluded:
		return sFail.Render(s)
	}
	return sCode.Render(s)
}
