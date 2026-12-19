package ui

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/helloguille/backup-code/internal/assistant"
	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/ops"
)

type chatEntry struct {
	who    string // "you", "claude", "tool", "note", "error"
	text   string // for tools: name(args)
	id     string // tool call id
	result string // tool result summary ("" while running)
	isErr  bool
	kinds  map[string]string // what each `name` in it was when first shown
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
	question *askState // an open ask_user checklist
	w, h     int
	conf     func() *cfg.Config // the dashboard's config: one copy, always current
	changed  bool               // a change was approved during this answer
	sentAt   time.Time
	session  assistant.Usage // tokens since the conversation started
	chatID   string          // file name of this conversation in the state dir
	started  time.Time
	picker   *chatPicker     // saved conversations, open with ctrl+o
	stopped  bool            // the user pressed esc
	offered  map[string]bool // paths already put in a checklist
	back     int             // ↑ pressed: how many sent messages back the input shows (0: what is typed)
	draft    string          // what was typed before ↑
	key      *keyForm        // asking for a Claude API key, in place of the message box
}

type (
	replyMsg struct {
		text string
		err  error
	}
	activityMsg string
	stepMsg     assistant.Step
	approvalMsg struct {
		assistant.Approval
		answer chan assistant.Decision
		cursor int             // 0 yes, 1 no and say why
		note   textinput.Model // what to do differently
	}
)

func newChat(ctx context.Context) chatView {
	in := textinput.New()
	in.Prompt = "› "
	in.Placeholder = askPlaceholder
	in.CharLimit = 4000
	v := chatView{ctx: ctx, input: in, vp: viewport.New(80, 20), offered: map[string]bool{}}
	v.asst = assistant.New(assistant.Hooks{
		Approve: func(ap assistant.Approval) assistant.Decision {
			ch := make(chan assistant.Decision, 1)
			send(approvalMsg{Approval: ap, answer: ch})
			return <-ch
		},
		Ask: func(q assistant.Question) (assistant.Answer, bool) {
			ch := make(chan askReply, 1)
			send(questionMsg{q: q, answer: ch})
			r := <-ch
			return r.ans, r.ok
		},
		StartJob: func(j assistant.Job) (<-chan assistant.JobDone, error) {
			ch := make(chan assistant.JobDone, 1) // never blocks the dashboard
			send(queueJobMsg{j, ch})
			return ch, nil
		},
		Activity: func(s string) { send(activityMsg(s)) },
		Step:     func(s assistant.Step) { send(stepMsg(s)) },
		Scan:     scanForAssistant,
	})
	v.entries = []chatEntry{{who: "note", text: "I help you back up the information this computer can reach: its disks and folders, " +
		"external drives and cloud accounts. Press Enter to start, or ask anything. Every change waits for your yes. " +
		"Ctrl+L starts a new conversation, Ctrl+O opens an earlier one."}}
	v.chatID, v.started = newChatID(), time.Now()
	v.input.Placeholder = startPrompt
	if saved := listChats(); len(saved) > 0 {
		v.open(saved[0])
		v.input.Placeholder = askPlaceholder
	}
	if !assistant.HasCredentials() {
		v.key = newKeyForm()
	}
	return v
}

// typing reports whether keys should go to the Assistant tab (not to global
// shortcuts). Always: they are text, or the answer to an approval, whose
// 1 and 2 would otherwise switch tabs.
func (v *chatView) typing() bool { return true }

func (v *chatView) resize(w, h int) {
	v.w, v.h = w, h
	v.input.Width = w - 6
	v.vp.Width = w - 2
	v.vp.Height = h - 5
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
		case "note":
			v.entries = append(v.entries, chatEntry{who: "note", text: msg.Text})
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
			m.reload() // a tool may have changed the config: what follows names it as it is now
		}
		v.render()
		return nil
	case approvalMsg:
		msg.note = textinput.New()
		msg.note.Prompt = ""
		msg.note.Placeholder = "and tell backup-code what to do differently"
		msg.note.CharLimit = 500
		v.approval = &msg
		v.render()
		return nil
	case questionMsg:
		v.question = newAsk(msg)
		v.render()
		return nil
	case replyMsg:
		v.busy, v.activity = false, "" // the text arrived step by step
		switch {
		case msg.err != nil && v.stopped:
			v.entries = append(v.entries, chatEntry{who: "note", text: "stopped"})
		case msg.err != nil:
			v.entries = append(v.entries, chatEntry{who: "error", text: msg.err.Error()})
			if errors.Is(msg.err, assistant.ErrNoCredentials) {
				v.key = newKeyForm()
				v.key.retry = v.lastAsked()
			}
		}
		v.stopped = false
		m.reload() // the assistant may have changed config or policies
		if msg.err == nil {
			// Name every folder by its path, even when the model did not.
			for i := len(v.entries) - 1; i >= 0 && v.entries[i].who != "you"; i-- {
				if v.entries[i].who == "claude" {
					v.entries[i].text = addPaths(v.conf(), v.entries[i].text)
				}
			}
			v.offerSuggestions()
		}
		if v.changed {
			m.scanForce, v.changed = true, false
		}
		v.render() // the answer is complete: its labels are fixed now
		v.save()
		return nil
	case keySavedMsg:
		if v.key == nil {
			return nil
		}
		if msg.err != nil {
			v.key.failed(msg.err)
			return nil
		}
		retry := v.key.retry
		v.key = nil
		v.asst.UseKey(msg.key)
		v.entries = append(v.entries, chatEntry{who: "note", text: "✓ API key saved in " + tilde(assistant.KeyFile())})
		if retry != "" && !v.busy {
			return v.send(m, retry)
		}
		v.render()
		return nil
	case tea.KeyMsg:
		if v.picker != nil {
			if pick, done := v.picker.update(msg); done {
				v.picker = nil
				if pick != nil {
					v.open(pick)
				}
				v.render()
			}
			return nil
		}
		if q := v.question; q != nil {
			if r, done := q.update(msg); done {
				v.question = nil
				if q.local {
					if text := localAnswer(q, r); text != "" {
						return v.send(m, text)
					}
					v.render()
					return nil
				}
				v.entries = append(v.entries, chatEntry{who: "you", text: q.answered(r)})
				q.msg.answer <- r
			}
			v.render()
			return nil
		}
		if a := v.approval; a != nil {
			switch k := msg.String(); {
			case k == "up" || k == "ctrl+p":
				a.cursor = 0
			case k == "down" || k == "ctrl+n" || k == "tab":
				a.cursor = 1
			case k == "esc":
				v.decide(assistant.Decision{Note: strings.TrimSpace(a.note.Value())})
				return nil
			case k == "enter":
				v.decide(assistant.Decision{Yes: a.cursor == 0, Note: strings.TrimSpace(a.note.Value())})
				return nil
			case a.cursor == 0 && (k == "1" || k == "y" || k == "Y"):
				v.decide(assistant.Decision{Yes: true})
				return nil
			case a.cursor == 0 && (k == "2" || k == "n" || k == "N"):
				a.cursor = 1
			case a.cursor == 1:
				a.note, _ = a.note.Update(msg) // typing the note
			}
			if a.cursor == 1 {
				a.note.Focus()
			} else {
				a.note.Blur()
			}
			v.render()
			return nil
		}
		if v.key != nil && !v.busy {
			c, done := v.key.key(msg)
			if done {
				v.key = nil
			}
			return c
		}
		switch msg.String() {
		case "enter":
			text := strings.TrimSpace(v.input.Value())
			if text == "" && v.input.Placeholder == startPrompt {
				text = startPrompt
			}
			if text == "" || v.busy {
				return nil
			}
			v.input.SetValue("")
			if assistant.LooksLikeKey(text) { // never into the conversation
				v.key = newKeyForm()
				v.key.problem = "that looks like an API key: paste it here, not in the chat"
				return nil
			}
			v.input.Placeholder = askPlaceholder
			v.back, v.draft = 0, ""
			return v.send(m, text)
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
				v.chatID, v.started = newChatID(), time.Now()
				v.offered = map[string]bool{}
				v.input.Placeholder = startPrompt
				v.render()
			}
			return nil
		case "ctrl+o":
			if !v.busy {
				v.picker = newChatPicker(v.w)
			}
			return nil
		case "ctrl+k":
			if !v.busy {
				v.key = newKeyForm()
			}
			return nil
		case "up", "down": // like a shell: earlier messages, to edit and send again
			v.recall(msg.String() == "up")
			return nil
		case "pgup", "pgdown":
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

// recall puts an earlier message of this conversation in the input: up
// goes back one, down forward, and past the newest the draft comes back.
func (v *chatView) recall(up bool) {
	var sent []string
	for _, e := range v.entries {
		if e.who == "you" {
			sent = append(sent, e.text)
		}
	}
	switch {
	case up && v.back < len(sent):
		if v.back == 0 {
			v.draft = v.input.Value()
		}
		v.back++
	case !up && v.back > 0:
		v.back--
	default:
		return
	}
	if v.back == 0 {
		v.input.SetValue(v.draft)
	} else {
		v.input.SetValue(sent[len(sent)-v.back])
	}
	v.input.CursorEnd()
}

func (v *chatView) decide(d assistant.Decision) {
	a := v.approval
	v.approval = nil
	d.Note = withoutKey(d.Note)
	word := "declined"
	if d.Yes {
		word, v.changed = "approved", true
	}
	if d.Yes && a.Detail != "" { // like Claude Code: what changed, as it was approved
		v.entries = append(v.entries, chatEntry{who: "applied", text: a.Title, result: a.Detail})
	} else {
		text := word + ": " + a.Title
		if d.Note != "" {
			text += ": “" + d.Note + "”"
		}
		v.entries = append(v.entries, chatEntry{who: "note", text: text})
	}
	a.answer <- d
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
	lastAsk := 0 // where the answer in progress starts
	for i, e := range v.entries {
		if e.who == "you" {
			lastAsk = i
		}
	}
	for i, e := range v.entries {
		switch e.who {
		case "you":
			// Like Claude Code: your message on a full-width, slightly lighter band.
			body := lipgloss.NewStyle().Width(width - 2).Render(e.text)
			var band []string
			for j, l := range strings.Split(body, "\n") {
				mark := "  "
				if j == 0 {
					mark = "› "
				}
				band = append(band, sYou.Render(cell(mark+l, width)))
			}
			b.WriteString(strings.Join(band, "\n") + "\n\n")
		case "claude":
			kinds := map[string]string{} // the answer in progress: labels as things are now
			if !v.busy || i < lastAsk {
				if e.kinds == nil {
					v.entries[i].kinds = map[string]string{}
				}
				kinds = v.entries[i].kinds // a complete answer keeps the labels it had
			}
			b.WriteString(hang("● ", v.markupAs(e.text, kinds), sText) + "\n\n")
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
		case "applied": // an approved change: title, counts, then the diff
			add, del := diffCounts(e.result)
			counts := ""
			if add > 0 {
				counts += sOK.Render(fmt.Sprintf(" +%d", add))
			}
			if del > 0 {
				counts += sFail.Render(fmt.Sprintf(" -%d", del))
			}
			b.WriteString(hang(sOK.Render("● "), sBold.Render("Applied")+" "+e.text+counts, sText) + "\n")
			diffLines := strings.Split(strings.TrimRight(colorDiff(strings.TrimRight(e.result, "\n")), "\n"), "\n")
			for j, l := range diffLines {
				mark := "     "
				if j == 0 {
					mark = "  " + sDim.Render("⎿  ")
				}
				b.WriteString(mark + cell(l, width-5) + "\n")
			}
			b.WriteString("\n")
		case "usage": // per answer: not shown; the line under the prompt has the totals
		case "error":
			b.WriteString(sFail.Render(wrap.Render(e.text)) + "\n\n")
		default:
			b.WriteString(sDim.Render(wrap.Render(e.text)) + "\n\n")
		}
	}
	if a := v.approval; a != nil {
		b.WriteString(a.view(width) + "\n")
	}
	if q := v.question; q != nil {
		b.WriteString(q.view(v, width) + "\n")
	}
	v.vp.SetContent(b.String())
	v.vp.GotoBottom()
}

func (v *chatView) view(m *model) string {
	if v.picker != nil {
		return v.picker.view()
	}
	var bottom string
	switch {
	case v.approval != nil:
		bottom = " " + help("↑↓", "move", "enter", "select", "esc", "decline")
	case v.question != nil:
		bottom = " " + v.question.help()
	case v.busy:
		bottom = " " + m.spin.View() + " " + sDim.Render(v.activity) + "   " + help("esc", "stop")
	case v.key != nil:
		return lipgloss.NewStyle().PaddingLeft(1).Render(v.vp.View()) + "\n\n" + v.key.view(v.w)
	default:
		bottom = " " + v.input.View()
	}
	model := assistant.DefaultModel
	if m.cfg != nil && m.cfg.Assistant.Model != "" {
		model = m.cfg.Assistant.Model
	}
	info := model
	if v.session.Requests > 0 {
		info = fmt.Sprintf("%s | this conversation: %s in, %s out", v.session.Model,
			assistant.Tokens(v.session.InputTotal()), assistant.Tokens(v.session.Output))
	}
	bottom += "\n " + sDim.Render(info)
	if v.approval == nil && v.question == nil && !v.busy {
		bottom += "\n " + help("ctrl+l", "new conversation", "ctrl+o", "earlier conversations", "ctrl+k", "API key")
	} else {
		bottom += "\n" // the same height, so the conversation does not jump
	}
	return lipgloss.NewStyle().PaddingLeft(1).Render(v.vp.View()) + "\n\n" + bottom
}

// markup renders the light Markdown Claude writes: **bold**, and `code`
// spans without their backticks, each drawn as what it names right now.
func (v *chatView) markup(text string) string { return v.markupAs(text, map[string]string{}) }

// markupAs is markup with the names judged earlier: a span missing from
// kinds is judged now and kept there, so an answer keeps the labels it
// had when it was given (a storage OFFLINE then stays OFFLINE in it).
func (v *chatView) markupAs(text string, kinds map[string]string) string {
	text = v.dropStorageWord(text)
	var b strings.Builder
	for i, part := range strings.Split(text, "`") {
		if i%2 == 1 {
			writeName(&b, part, v.kindOf(part, kinds))
			continue
		}
		for j, seg := range strings.Split(part, "**") {
			switch {
			case j%2 == 1 && v.isName(seg):
				writeName(&b, seg, v.kindOf(seg, kinds))
			case j%2 == 1:
				b.WriteString(sBold.Render(seg))
			default:
				b.WriteString(v.labelNames(seg, kinds))
			}
		}
	}
	return b.String()
}

// dropStorageWord drops the word storage after a storage name ("the
// `RED` storage"): its label already says storage.
func (v *chatView) dropStorageWord(text string) string {
	c := v.conf()
	if c == nil {
		return text
	}
	var alts []string
	for _, n := range c.StorageNames() {
		alts = append(alts, regexp.QuoteMeta(n))
	}
	if len(alts) == 0 {
		return text
	}
	re := regexp.MustCompile("((?:`|\\*\\*)?(?:" + strings.Join(alts, "|") + ")(?:`|\\*\\*)?) storage\\b")
	return re.ReplaceAllString(text, "$1")
}

// kindOf is spanKind, judged once per answer and kept in kinds.
func (v *chatView) kindOf(s string, kinds map[string]string) string {
	k, ok := kinds[s]
	if !ok {
		k = v.spanKind(s)
		kinds[s] = k
	}
	return k
}

// isName reports a set or storage name.
func (v *chatView) isName(s string) bool {
	c := v.conf()
	return c != nil && (c.Sets[s] != nil || c.Storages[s] != nil)
}

// labelNames draws the storage names in plain text, and set names after
// the word set, as the rest of the dashboard does, whether or not the
// answer put them in backticks. A name inside a path is left alone.
func (v *chatView) labelNames(text string, kinds map[string]string) string {
	c := v.conf()
	if c == nil || text == "" {
		return text
	}
	var alts []string
	for _, n := range c.StorageNames() {
		alts = append(alts, regexp.QuoteMeta(n))
	}
	for n := range c.Sets {
		alts = append(alts, `[Ss]ets? `+regexp.QuoteMeta(n))
	}
	if len(alts) == 0 {
		return text
	}
	sort.Slice(alts, func(i, j int) bool { return len(alts[i]) > len(alts[j]) }) // longest first
	re := regexp.MustCompile(`(^|[^\w/.~-])(` + strings.Join(alts, "|") + `)($|[^\w/-])`)
	var b strings.Builder
	last := 0
	for _, m := range re.FindAllStringSubmatchIndex(text, -1) {
		word := text[m[4]:m[5]]
		name := word
		if i := strings.LastIndex(word, " "); i >= 0 && c.Storages[word] == nil {
			b.WriteString(text[last:m[4]] + word[:i+1]) // "set " stays plain
			name = word[i+1:]
		} else {
			b.WriteString(text[last:m[4]])
		}
		writeName(&b, name, v.kindOf(name, kinds))
		last = m[5]
	}
	return b.String() + text[last:]
}

// spanKind says what a name in backticks is: a set, a storage (offline or
// not), or a path a backup includes or leaves out.
func (v *chatView) spanKind(s string) string {
	c := v.conf()
	switch {
	case c != nil && c.Sets[s] != nil:
		return "set"
	case c != nil && c.Storages[s] != nil:
		if ok, _ := ops.Available(c, s); !ok {
			return "offline"
		}
		if c.Storages[s].OnDisk() {
			return "connected"
		}
		return "storage"
	}
	switch ops.Classify(c, s) {
	case ops.Included:
		return "included"
	case ops.Excluded:
		return "excluded"
	}
	return ""
}

// writeName draws a name after what b holds. A storage's label says the
// word storage itself, so the one the answer wrote before it goes.
func writeName(b *strings.Builder, name, kind string) {
	if kind == "offline" || kind == "connected" || kind == "storage" {
		before := b.String()
		for _, w := range []string{"storage ", "Storage "} {
			if strings.HasSuffix(before, w) {
				b.Reset()
				b.WriteString(strings.TrimSuffix(before, w))
				break
			}
		}
	}
	b.WriteString(spanStyle(name, kind))
}

// spanStyle draws a name as Overview, Disks and Snapshots do.
func spanStyle(s, kind string) string {
	switch kind {
	case "set":
		return sKey.Render(s)
	case "offline", "connected", "storage":
		return storageLabel(s, kind)
	case "included":
		return sOK.Render(s)
	case "excluded":
		return sFail.Render(s)
	}
	return sCode.Render(s)
}

// save writes the conversation to disk after each answer.
func (v *chatView) save() {
	if len(v.entries) <= 1 {
		return
	}
	for i, e := range v.entries { // names not shown yet are judged now, so the file keeps them
		if e.who == "claude" {
			if e.kinds == nil {
				v.entries[i].kinds = map[string]string{}
			}
			v.markupAs(e.text, v.entries[i].kinds)
		}
	}
	c := &savedChat{ID: v.chatID, Started: v.started, Updated: time.Now(), Usage: v.session, Messages: v.asst.History()}
	for _, e := range v.entries[1:] {
		if e.who == "resumed" { // screen-only marker
			continue
		}
		if c.Title == "" && e.who == "you" {
			c.Title = e.text
		}
		c.Entries = append(c.Entries, savedEntry{Who: e.who, Text: e.text, ID: e.id, Result: e.result, IsErr: e.isErr, Kinds: e.kinds})
	}
	if err := saveChat(c); err != nil {
		v.entries = append(v.entries, chatEntry{who: "error", text: "could not save this conversation: " + err.Error()})
	}
}

// open continues a saved conversation.
func (v *chatView) open(c *savedChat) {
	v.offered = map[string]bool{}
	v.asst.Restore(c.Messages)
	v.entries = v.entries[:1]
	for _, e := range c.Entries {
		v.entries = append(v.entries, chatEntry{who: e.Who, text: e.Text, id: e.ID, result: e.Result, isErr: e.IsErr, kinds: e.Kinds})
	}
	v.entries = append(v.entries, chatEntry{who: "resumed", text: "continuing the conversation from " + c.Updated.Local().Format("Mon 2 Jan 15:04") + ". Ctrl+L starts a new one"})
	v.chatID, v.started, v.session = c.ID, c.Started, c.Usage
}

// lastAsked is the user's newest message, to ask again once a key is saved.
func (v *chatView) lastAsked() string {
	for i := len(v.entries) - 1; i >= 0; i-- {
		if v.entries[i].who == "you" {
			return v.entries[i].text
		}
	}
	return ""
}

// startPrompt is the placeholder of every new conversation: Enter on an
// empty input sends it, and typing replaces it.
const (
	startPrompt    = "Help me back up the information accessible from this system: hard disks and cloud accounts"
	askPlaceholder = "Ask about your backups"
)

// send puts the user's message in the chat and asks the assistant.
func (v *chatView) send(m *model, text string) tea.Cmd {
	v.entries = append(v.entries, chatEntry{who: "you", text: text})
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
}

// view draws the change and its question, like Claude Code's permission box:
//
//	Do you want to save this change to config.json?
//	› 1. Yes
//	  2. No, and tell backup-code what to do differently
func (a *approvalMsg) view(width int) string {
	body := sBold.Render(a.Title)
	if a.Detail != "" {
		body += "\n\n" + strings.TrimRight(colorDiff(strings.TrimRight(a.Detail, "\n")), "\n")
	}
	q := a.Question
	if q == "" {
		q = "Do you want to do this?"
	}
	body += "\n\n" + q + "\n"
	body += choiceRow(0, a.cursor, "Yes") + "\n"
	if a.cursor == 1 {
		body += sAccent.Render("› 2. ") + "No, " + a.note.View()
	} else {
		body += choiceRow(1, a.cursor, "No, and tell backup-code what to do differently") + sDim.Render(" (esc)")
	}
	return sApprove.Width(width).Render(body)
}

// choiceRow draws option i of a numbered choice, highlighted when it is
// the one selected.
func choiceRow(i, cursor int, text string) string {
	if i == cursor {
		return sAccent.Render("› "+fmt.Sprint(i+1)+". ") + sAccent.Bold(true).Render(text)
	}
	return "  " + sDim.Render(fmt.Sprint(i+1)+". ") + text
}

// diffCounts counts the added and removed lines of a unified diff.
func diffCounts(d string) (add, del int) {
	for _, l := range strings.Split(d, "\n") {
		switch {
		case strings.HasPrefix(l, "+++"), strings.HasPrefix(l, "---"):
		case strings.HasPrefix(l, "+"):
			add++
		case strings.HasPrefix(l, "-"):
			del++
		}
	}
	return add, del
}

// withoutKey drops text that holds an API key before it enters the
// conversation: it would be sent to the API and saved with the chat.
func withoutKey(text string) string {
	if assistant.LooksLikeKey(text) {
		return "(left out: it held an API key)"
	}
	return text
}
