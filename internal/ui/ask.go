package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/helloguille/backup-code/internal/volume"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/helloguille/backup-code/internal/assistant"
	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/ops"
)

// questionMsg carries an ask_user question from the assistant's goroutine.
type questionMsg struct {
	q      assistant.Question
	answer chan askReply
}

type askReply struct {
	ans assistant.Answer
	ok  bool
}

// askState is the open checklist: like Claude Code's questions, one row per
// option plus a last row to type something else.
type askState struct {
	msg    questionMsg
	cursor int
	ticked []bool
	other  textinput.Model
	local  bool // built by the dashboard from an answer, not by ask_user
}

func newAsk(msg questionMsg) *askState {
	in := textinput.New()
	in.Prompt = ""
	in.Placeholder = "something else…"
	in.CharLimit = 500
	a := &askState{msg: msg, ticked: make([]bool, len(msg.q.Options)), other: in}
	for i, o := range msg.q.Options {
		a.ticked[i] = o.Checked
	}
	if !msg.q.Multi { // one choice: start on the recommended one
		for i, t := range a.ticked {
			if t {
				a.cursor = i
				break
			}
		}
	}
	return a
}

func (a *askState) onOther() bool { return a.cursor == len(a.msg.q.Options) }

// update handles a key; done is true once the user answered or dismissed.
func (a *askState) update(k tea.KeyMsg) (reply askReply, done bool) {
	n := len(a.msg.q.Options)
	switch k.String() {
	case "up", "ctrl+p":
		if a.cursor > 0 {
			a.cursor--
		}
	case "down", "ctrl+n":
		if a.cursor < n {
			a.cursor++
		}
	case "esc":
		return askReply{}, true
	case "enter":
		return a.answer(), true
	case " ", "x":
		if !a.onOther() {
			if a.msg.q.Multi {
				a.ticked[a.cursor] = !a.ticked[a.cursor]
			} else {
				return askReply{ans: assistant.Answer{Selected: []string{a.msg.q.Options[a.cursor].Label}}, ok: true}, true
			}
			return askReply{}, false
		}
		fallthrough
	default:
		if a.onOther() {
			a.other.Focus()
			a.other, _ = a.other.Update(k)
		} else if r := k.String(); len(r) == 1 && r[0] >= '1' && r[0] <= '9' && int(r[0]-'1') < n {
			a.cursor = int(r[0] - '1') // digits jump to an option
			if !a.msg.q.Multi {
				return a.answer(), true
			}
			a.ticked[a.cursor] = !a.ticked[a.cursor]
		}
	}
	if a.onOther() {
		a.other.Focus()
	} else {
		a.other.Blur()
	}
	return askReply{}, false
}

func (a *askState) answer() askReply {
	ans := assistant.Answer{Selected: []string{}, Other: withoutKey(strings.TrimSpace(a.other.Value()))}
	if a.msg.q.Multi {
		for i, t := range a.ticked {
			if t {
				ans.Selected = append(ans.Selected, a.msg.q.Options[i].Label)
			}
		}
	} else if !a.onOther() {
		ans.Selected = []string{a.msg.q.Options[a.cursor].Label}
	}
	return askReply{ans: ans, ok: true}
}

func (a *askState) view(v *chatView, width int) string {
	var b strings.Builder
	b.WriteString(sBold.Render(a.msg.q.Text) + "\n\n")
	for i, o := range a.msg.q.Options {
		pointer := "  "
		if i == a.cursor {
			pointer = sAccent.Render("› ")
		}
		box := "( )"
		if a.msg.q.Multi {
			box = "[ ]"
		}
		switch {
		case a.msg.q.Multi && a.ticked[i]:
			box = sOK.Render("[✓]")
		case !a.msg.q.Multi && i == a.cursor:
			box = sAccent.Render("(•)")
		}
		label := v.markup(o.Label)
		if !strings.Contains(o.Label, "`") && looksLikePath(o.Label) {
			label = v.markup("`" + o.Label + "`")
		}
		if i == a.cursor {
			label = sBold.Render(label)
		}
		line := fmt.Sprintf("%s%s %d. %s", pointer, box, i+1, label)
		b.WriteString(line + "\n")
		if o.Detail != "" {
			b.WriteString(lipgloss.NewStyle().Width(width-11).MarginLeft(11).Render(sDim.Render(o.Detail)) + "\n")
		}
	}
	pointer := "  "
	if a.onOther() {
		pointer = sAccent.Render("› ")
	}
	b.WriteString(fmt.Sprintf("%s    %d. %s\n", pointer, len(a.msg.q.Options)+1, a.other.View()))
	return sApprove.Width(width).Render(strings.TrimRight(b.String(), "\n"))
}

func (a *askState) help() string {
	if a.msg.q.Multi {
		return help("↑↓", "move", "space", "tick", "enter", "done", "esc", "skip")
	}
	return help("↑↓", "move", "enter", "choose", "esc", "skip")
}

// looksLikePath lets plain labels like ~/Pictures get the path colours.
func looksLikePath(s string) bool {
	return !strings.Contains(s, " ") && (strings.HasPrefix(s, "~") || strings.HasPrefix(s, "/") ||
		len(s) > 2 && s[1] == ':' && (s[2] == '\\' || s[2] == '/'))
}

// answered is the chat line left behind once the user answered.
func (a *askState) answered(r askReply) string {
	if !r.ok {
		return "skipped: " + a.msg.q.Text
	}
	got := r.ans.Selected
	if r.ans.Other != "" {
		got = append(got, "“"+r.ans.Other+"”")
	}
	if len(got) == 0 {
		return a.msg.q.Text + " → nothing"
	}
	return a.msg.q.Text + " → " + strings.Join(got, ", ")
}

// ---- folders the assistant mentioned that no set covers ----

var codeSpanRe = regexp.MustCompile("`([^`\n]+)`")

// proposes reports whether a lead-in line offers the list below it as
// folders to add: "Not in any set yet, and worth adding:". A list under
// any other line (what the next run holds, what changed) answers a
// question, and gets no checklist.
func proposes(leadIn string) bool {
	low := strings.ToLower(leadIn)
	for _, no := range []string{"skip", "reinstall", "rebuil", "don't need", "not worth"} {
		if strings.Contains(low, no) {
			return false
		}
	}
	for _, yes := range []string{"not in any set", "not in a set", "in no set", "not covered", "not backed up", "n't backed up",
		"not being backed up", "worth adding", "worth backing up", "could add", "can add", "want to add", "to add", "missing from"} {
		if strings.Contains(low, yes) {
			return true
		}
	}
	return false
}

// suggestions finds the paths the answer proposes to add: in a bullet list
// introduced as not backed up yet (see proposes), existing, and neither
// included in a set nor excluded by a rule. The user ticks them instead of
// answering in prose. Anything already offered in this conversation is
// left out.
func (v *chatView) suggestions(text string) []assistant.Option {
	var opts []assistant.Option
	proposing := false
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(line)
		item := strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* ")
		if !item && t != "" { // a lead-in line decides the list below it
			proposing = proposes(t)
		}
		if !proposing || !item { // a sentence naming a path states a fact
			continue
		}
		for _, m := range codeSpanRe.FindAllStringSubmatch(line, -1) {
			p := strings.TrimSuffix(m[1], "/")
			if !looksLikePath(strings.ReplaceAll(p, " ", "_")) || v.offered[p] { // spaces are fine in backticks
				continue
			}
			if _, err := os.Stat(cfg.ExpandHome(p)); err != nil {
				continue
			}
			if c := v.conf(); ops.Classify(c, p) != ops.Unknown || isBackupPlace(c, cfg.ExpandHome(p)) {
				continue
			}
			v.offered[p] = true
			opts = append(opts, assistant.Option{Label: p, Detail: detailFrom(line, m[0])})
		}
	}
	if len(opts) > 12 {
		opts = opts[:12]
	}
	return opts
}

// detailFrom keeps the rest of the bullet as the option's explanation,
// without the paths themselves: "Dotfiles and keys: (check which exist)".
func detailFrom(line, _ string) string {
	d := codeSpanRe.ReplaceAllString(line, "")
	d = regexp.MustCompile(`(,\s*)+(and\s*)?(,\s*)*`).ReplaceAllString(d, ", ")
	d = regexp.MustCompile(`:\s*,\s*`).ReplaceAllString(d, ": ")
	d = strings.Trim(strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(d), "-*[] ")), ", ")
	d = strings.TrimSpace(strings.TrimPrefix(d, "like"))
	if len([]rune(d)) > 110 {
		d = string([]rune(d)[:109]) + "…"
	}
	return d
}

// offerSuggestions opens the checklist after an answer; the user's ticks go
// back to the assistant as the next message.
func (v *chatView) offerSuggestions() {
	if v.question != nil || v.approval != nil {
		return
	}
	var text strings.Builder
	for i := len(v.entries) - 1; i >= 0 && v.entries[i].who != "you"; i-- {
		if v.entries[i].who == "claude" {
			text.WriteString(v.entries[i].text + "\n")
		}
	}
	opts := v.suggestions(text.String())
	if len(opts) == 0 {
		return
	}
	v.question = newAsk(questionMsg{q: assistant.Question{
		Text:    "These are not in any set yet. Tick what to back up:",
		Multi:   true,
		Options: opts,
	}})
	v.question.local = true
}

// localAnswer turns the ticks into the next message to the assistant.
func localAnswer(a *askState, r askReply) string {
	if !r.ok {
		return ""
	}
	var not []string
	for i, o := range a.msg.q.Options {
		if !a.ticked[i] {
			not = append(not, o.Label)
		}
	}
	var b strings.Builder
	if len(r.ans.Selected) > 0 {
		b.WriteString("Back these up: " + strings.Join(r.ans.Selected, ", ") + ". ")
	}
	if r.ans.Other != "" {
		b.WriteString("Also: " + r.ans.Other + ". ")
	}
	if b.Len() == 0 {
		return ""
	}
	if len(not) > 0 {
		b.WriteString("Not these: " + strings.Join(not, ", ") + ". ")
	}
	b.WriteString("Propose the config change.")
	return b.String()
}

// isBackupPlace: p is where backups go, never a source: a storage folder,
// a registered disk (storage or skip disk), or a folder holding one.
func isBackupPlace(c *cfg.Config, p string) bool {
	if c == nil {
		return false
	}
	inside := func(a, b string) bool { // a is b or inside it
		rel, err := filepath.Rel(b, a)
		return err == nil && (rel == "." || filepath.IsLocal(rel))
	}
	var places []string
	for _, st := range c.Storages {
		if !st.IsFolder() {
			continue
		}
		if lp, err := ops.LocalPath(st); err == nil {
			places = append(places, lp)
		}
	}
	for _, name := range c.DiskNames() { // the whole disk, not only the folder
		if in, ok := volume.Find(diskUUID(c, name)); ok && in.Mount != "" {
			places = append(places, in.Mount)
		}
	}
	for _, pl := range places {
		if inside(p, pl) || inside(pl, p) {
			return true
		}
	}
	return false
}
