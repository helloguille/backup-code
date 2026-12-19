package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/helloguille/backup-code/internal/sched"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/helloguille/backup-code/internal/archiver"
	"github.com/helloguille/backup-code/internal/assistant"
	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/checker"
	"github.com/helloguille/backup-code/internal/ops"
)

// program lets background goroutines send messages into the UI.
var program *tea.Program

// Run starts the dashboard.
func Run(ctx context.Context) error { return run(ctx, -1) }

// RunDisks opens the dashboard on the Disks tab (backup-code disk).
func RunDisks(ctx context.Context) error { return run(ctx, tabDisks) }

func run(ctx context.Context, tab int) error {
	m := newModel(ctx)
	if tab >= 0 && m.cfgErr == nil {
		m.start = m.switchTab(tab)
	}
	program = tea.NewProgram(m, tea.WithAltScreen(), tea.WithContext(ctx))
	_, err := program.Run()
	if err == tea.ErrProgramKilled && ctx.Err() != nil {
		return nil
	}
	return err
}

func send(msg tea.Msg) {
	if program != nil {
		program.Send(msg)
	}
}

const (
	tabStatus = iota
	tabPlan
	tabSnapshots
	tabDisks
	tabLog
	tabAssistant
)

var tabNames = []string{"Overview", "Plan", "Snapshots", "Disks", "Log", "Assistant"}

// tabKey is the number that opens a tab.
func tabKey(t int) string { return fmt.Sprint(t + 1) }

type model struct {
	start   tea.Cmd  // what opening the first tab asked for (backup-code disk opens on Disks)
	confirm *confirm // a yes/no question waiting in the footer

	ctx    context.Context
	cfg    *cfg.Config
	cfgErr error
	state  *cfg.State
	w, h   int
	tab    int

	status statusView
	plan   planView
	snaps  snapsView
	chat   chatView

	spin  spinner.Model
	queue []assistant.Job
	// waiting: the assistant's start_job calls, each told when its job ends
	waiting map[assistant.Job][]chan assistant.JobDone
	job     *runningJob
	joblog  []string
	logs    logView
	flash   string
	disks   *diskTab // the Disks tab

	scans     map[string]*setScan // what each set would back up now
	scanGen   int
	scanForce bool         // rescan even unchanged sets (policies or files changed)
	auto      sched.Status // the hourly job, read every 30 seconds
	autoAt    time.Time
	frame     int // ticks, for the footer's pulse
}

type runningJob struct {
	job    assistant.Job
	prog   *archiver.Progress
	cancel context.CancelFunc
	start  time.Time
	line   atomic.Pointer[string] // written by the job, read by the footer
}

func (j *runningJob) say(s string) { j.line.Store(&s) }

func (j *runningJob) said() string {
	if s := j.line.Load(); s != nil {
		return *s
	}
	return ""
}

type (
	tickMsg    time.Time
	reloadMsg  struct{}
	jobLogMsg  string
	jobDoneMsg struct {
		job assistant.Job
		err error
		msg string
		ask *confirm // a question to ask once it is done
	}
	// queueJobMsg is a job the assistant started; its end is sent on done.
	queueJobMsg struct {
		job  assistant.Job
		done chan assistant.JobDone
	}
)

func newModel(ctx context.Context) *model {
	m := &model{ctx: ctx, spin: spinner.New(spinner.WithSpinner(spinner.MiniDot), spinner.WithStyle(sAccent))}
	m.reload()
	if m.cfg != nil { // a disk renamed in Finder: its storage follows
		if done := ops.Tidy(m.cfg, "dashboard"); len(done) > 0 {
			m.reload()
			m.flash = "renamed after its disk: " + strings.Join(done, " | ")
		}
	}
	m.chat = newChat(ctx)
	m.chat.conf = func() *cfg.Config { return m.cfg }
	m.plan = newPlanView()
	if m.cfgErr != nil {
		m.tab = tabAssistant // no config yet: start where help is
		if _, err := os.Stat(cfg.Path()); err == nil {
			m.tab = tabPlan // one with a mistake: show it, marked
			m.plan.activate()
		}
	}
	return m
}

func (m *model) reload() {
	m.cfg, m.cfgErr = cfg.Load()
	m.state, _ = cfg.LoadState()
	if m.state == nil {
		m.state = &cfg.State{}
	}
}

func (m *model) Init() tea.Cmd {
	return tea.Batch(m.spin.Tick, tick(), m.chat.input.Focus(), m.start)
}

type autoStatusMsg sched.Status

func tick() tea.Cmd {
	return tea.Tick(500*time.Millisecond, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.chat.resize(m.w, m.bodyHeight())
		m.snaps.resize(m.w, m.bodyHeight())
		m.plan.resize(m.w, m.bodyHeight())
	case tickMsg:
		m.frame++
		if m.job == nil && len(m.queue) > 0 {
			cmds = append(cmds, m.startNext())
		}
		if m.job != nil && m.job.prog != nil {
			p := m.job.prog
			cur := p.Current()
			m.job.say(fmt.Sprintf("%d files | %s read | %s", p.Files.Load(), ops.HumanBytes(p.BytesRead.Load()), cur))
		}
		if time.Since(m.autoAt) > 30*time.Second {
			m.autoAt = time.Now()
			cmds = append(cmds, func() tea.Msg { return autoStatusMsg(sched.Get()) })
		}
		if m.cfg != nil {
			cmds = append(cmds, m.scanSets(m.scanForce))
			m.scanForce = false
		}
		return m, tea.Batch(append(cmds, tick())...)
	case autoStatusMsg:
		m.auto = sched.Status(msg)
		return m, nil
	case autoMsg:
		if msg.err != nil {
			m.flash = sFail.Render("✗ could not turn on automatic backups: " + msg.err.Error())
		} else {
			m.flash = sOK.Render("✓ " + msg.text)
		}
		m.autoAt = time.Time{} // read it again now
		return m, nil
	case reportMsg:
		m.status.gotReport(msg)
		return m, nil
	case sizeDoneMsg:
		for _, r := range m.status.stack {
			for i := range r.excluded {
				if e := &r.excluded[i]; e.Path == msg.path {
					e.bytes, e.files, e.partial = msg.bytes, msg.files, false
				}
			}
		}
		for _, sc := range m.scans {
			for i := range sc.excluded {
				if e := &sc.excluded[i]; e.Path == msg.path {
					e.bytes, e.files, e.partial = msg.bytes, msg.files, false
				}
			}
			sort.SliceStable(sc.excluded, func(i, j int) bool { return sc.excluded[i].bytes > sc.excluded[j].bytes })
		}
		for name, sc := range m.scans {
			publishScan(name, sc) // the assistant sees the full sizes too
		}
		return m, nil
	case scanDoneMsg:
		if cur := m.scans[msg.set]; cur != nil && cur.gen == msg.scan.gen {
			m.scans[msg.set] = msg.scan
			if !msg.scan.truncated || msg.scan.files > 0 {
				publishScan(msg.set, msg.scan)
			}
		}
		return m, nil
	case editedMsg:
		m.scanForce = true
		if msg.config {
			m.reload()
		}
		if msg.err != nil {
			m.flash = sFail.Render(".backup.json: " + msg.err.Error())
		}
		if m.cfg == nil { // the edit broke the config: nothing to measure with
			m.status.stack = nil
		} else if n := len(m.status.stack); n > 0 { // measure the folder again with its new policy
			top := m.status.stack[n-1]
			m.status.stack = m.status.stack[:n-1]
			if top.excl != nil {
				return m, m.status.openExcluded(m, *top.excl)
			}
			return m, m.status.openReport(m, top.path)
		}
	case spinner.TickMsg:
		var c tea.Cmd
		m.spin, c = m.spin.Update(msg)
		return m, c
	case reloadMsg:
		m.reload()
		return m, nil
	case queueJobMsg:
		m.enqueue(msg.job)
		if m.waiting == nil {
			m.waiting = map[assistant.Job][]chan assistant.JobDone{}
		}
		m.waiting[msg.job] = append(m.waiting[msg.job], msg.done)
		return m, nil
	case jobLogMsg:
		ops.Journal("dashboard", "%s", string(msg))
		m.logs.dirty = true
		m.joblog = append(m.joblog, time.Now().Format("15:04:05 ")+string(msg))
		if len(m.joblog) > 200 {
			m.joblog = m.joblog[len(m.joblog)-200:]
		}
		return m, nil
	case jobDoneMsg:
		line := jobLabel(msg.job) + ": "
		if msg.err != nil {
			line += sFail.Render("failed: " + msg.err.Error())
		} else {
			line += sOK.Render("done") + " " + msg.msg
		}
		m.joblog = append(m.joblog, time.Now().Format("15:04:05 ")+line)
		ops.Journal("dashboard", "%s", line)
		for _, ch := range m.waiting[msg.job] { // the assistant waits for it
			d := assistant.JobDone{Summary: msg.msg}
			if msg.err != nil {
				d.Err = msg.err.Error()
			}
			ch <- d
		}
		delete(m.waiting, msg.job)
		m.logs.dirty = true
		m.flash = line
		m.job = nil
		m.reload()
		if msg.ask != nil { // a question still open stays until it is answered
			m.confirm = msg.ask
		}
		if msg.job.Kind == "backup" {
			m.scanForce = true // files were read: the picture may have moved
		}
		return m, nil
	case diskScanMsg:
		if len(msg.renamed) > 0 {
			m.reload()
			m.flash = "renamed after its disk: " + strings.Join(msg.renamed, " | ")
		}
		if m.disks != nil && m.tab == tabDisks { // the scan loop stops off the tab
			return m, m.disks.update(msg)
		}
		return m, nil
	case diskDoneMsg:
		if m.disks == nil {
			return m, nil
		}
		c := m.disks.update(msg)
		if m.disks.changed != "" {
			m.reload()
			m.flash, m.disks.changed = m.disks.changed, ""
		}
		return m, c
	case tea.KeyMsg:
		m.flash = "" // footer notices last until the next key
		// A question in the footer (it removes snapshots) takes y, n or esc,
		// and only when keys are not text being typed somewhere.
		if q := m.confirm; q != nil && !m.typing() {
			switch msg.String() {
			case "y", "Y":
				m.confirm = nil
				m.enqueue(q.job)
				return m, nil
			case "n", "N", "esc":
				m.confirm = nil
				m.flash = "kept; remove them later with: backup-code migrate " + q.job.Set + " " + q.job.Storage + " --yes"
				return m, nil
			}
		}
		if c, handled := m.globalKey(msg); handled {
			return m, c
		}
		if m.tab == tabDisks && m.disks != nil {
			c := m.disks.update(msg)
			if m.disks.changed != "" { // a storage renamed
				m.reload()
				m.flash, m.disks.changed = m.disks.changed, ""
			}
			if m.disks.closed { // registered: start over with a fresh list
				m.reload()
				return m, m.openDisks()
			}
			return m, c
		}
	}

	// The assistant answers in the background: its messages reach the chat
	// whichever tab is open, and the footer says when it needs you.
	switch msg := msg.(type) {
	case activityMsg, stepMsg:
		return m, m.chat.update(m, msg)
	case approvalMsg, questionMsg:
		return m, m.chat.update(m, msg) // the footer shows it until decided
	case browseDirMsg, folderSizeMsg, restorePlanMsg, restoreDoneMsg, snapsLoadedMsg, snapOpenMsg, diffLoadedMsg:
		return m, m.snaps.update(m, msg) // arrive whichever tab is open
	case replyMsg:
		c := m.chat.update(m, msg)
		if m.tab != tabAssistant {
			m.flash = sOK.Render("● the assistant answered, press " + tabKey(tabAssistant))
		}
		return m, c
	}

	var c tea.Cmd
	switch m.tab {
	case tabStatus:
		c = m.status.update(m, msg)
	case tabPlan:
		c = m.plan.update(m, msg)
	case tabSnapshots:
		c = m.snaps.update(m, msg)
	case tabLog:
		c = m.logs.update(m, msg)
	case tabAssistant:
		c = m.chat.update(m, msg)
	}
	return m, tea.Batch(append(cmds, c)...)
}

// typing reports whether keys are text on the open tab: only ctrl+c and
// shift+tab get past.
func (m *model) typing() bool {
	return m.tab == tabAssistant && m.chat.typing() ||
		m.tab == tabPlan && m.plan.editing ||
		m.tab == tabDisks && m.disks != nil && (m.disks.step == stepForm || m.disks.renaming != "" || m.disks.setup != nil)
}

func (m *model) globalKey(k tea.KeyMsg) (tea.Cmd, bool) {
	typing := m.typing()
	switch k.String() {
	case "ctrl+c":
		if m.job != nil {
			m.job.cancel()
		}
		return tea.Quit, true
	case "shift+tab": // the one key that cycles the tabs; tab is left to what is on screen
		return m.switchTab((m.tab + 1) % len(tabNames)), true
	}
	if typing {
		return nil, false
	}
	switch k.String() {
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		if t := int(k.String()[0] - '1'); t < len(tabNames) {
			return m.switchTab(t), true
		}
	case "S": // from any tab: the footer offers it
		if !m.auto.Running(time.Now()) {
			return installAuto(), true
		}
	case "x":
		if m.job != nil {
			m.job.cancel()
			m.flash = "cancelling…"
			return nil, true
		}
	}
	return nil, false
}

func (m *model) switchTab(t int) tea.Cmd {
	m.tab = t
	switch t {
	case tabPlan:
		return m.plan.activate()
	case tabSnapshots:
		return m.snaps.activate(m)
	case tabDisks:
		return m.openDisks()
	case tabLog:
		m.logs.load(m)
	case tabAssistant:
		return m.chat.input.Focus()
	}
	return nil
}

// openDisks shows the disk list, scanning again every two seconds while
// the tab is open; a form in progress is kept.
func (m *model) openDisks() tea.Cmd {
	if m.disks == nil || m.disks.closed || m.disks.step == stepDone {
		m.disks = &diskTab{}
	}
	if m.disks.step != stepPick {
		return nil
	}
	return m.disks.init()
}

func (m *model) enqueue(j assistant.Job) {
	for _, q := range m.queue {
		if q == j {
			return
		}
	}
	if m.job != nil && m.job.job == j {
		return
	}
	m.queue = append(m.queue, j)
	m.flash = "queued " + jobLabel(j)
}

func jobLabel(j assistant.Job) string {
	if j.Set != "" {
		return j.Kind + " " + j.Set + " → " + j.Storage
	}
	return j.Kind + " " + j.Storage
}

// startNext runs the first queued job in the background.
func (m *model) startNext() tea.Cmd {
	j := m.queue[0]
	m.queue = m.queue[1:]
	if m.cfg == nil { // say so: the assistant may be waiting for this job
		return func() tea.Msg {
			return jobDoneMsg{job: j, err: errors.New("the config does not load: fix it in Plan first")}
		}
	}
	ctx, cancel := context.WithCancel(m.ctx)
	rj := &runningJob{job: j, cancel: cancel, start: time.Now()}
	if j.Kind == "backup" {
		rj.prog = &archiver.Progress{}
	}
	m.job = rj
	c := m.cfg
	logf := func(f string, a ...any) { send(jobLogMsg(fmt.Sprintf(f, a...))) }
	return func() tea.Msg {
		defer cancel()
		var err error
		var msg string
		switch j.Kind {
		case "backup":
			var res *ops.BackupResult
			if res, err = ops.Backup(ctx, c, j.Set, j.Storage, rj.prog, logf); err == nil {
				s := res.Snapshot.Summary
				msg = fmt.Sprintf("%d files, +%s stored, %d warnings", s.TotalFiles, ops.HumanBytes(s.BytesAdded), len(s.Warnings))
				if res.Forgot > 0 {
					msg += fmt.Sprintf(", %d older snapshots removed by the keep rules", res.Forgot)
				}
			}
		case "check":
			var res *checker.Result
			res, err = ops.Verify(ctx, c, j.Storage, checker.Options{ReadDataPercent: 5, CompareFiles: 10,
				Report: rj.say})
			if err == nil {
				msg = res.Summary()
				if !res.OK() {
					err = fmt.Errorf("%s", res.Summary())
				}
			}
		case "prune":
			err = ops.ForgetAndPrune(ctx, c, j.Storage, false, logf)
		case "migrate":
			var res *ops.MigrateResult
			if res, err = ops.Migrate(ctx, c, j.Set, j.Storage, logf); err == nil {
				to, from := "unencrypted", "encrypted"
				if !res.ToOpen {
					to, from = from, to
				}
				msg = fmt.Sprintf("%d snapshots moved to the %s repository, checked", res.Copied+res.Skipped, to)
				if res.Old > 0 {
					ask := &confirm{text: fmt.Sprintf("Remove the %d old %s snapshots of %s from %s? y/n", res.Old, from, j.Set, j.Storage),
						job: assistant.Job{Kind: "remove-old", Set: j.Set, Storage: j.Storage}}
					return jobDoneMsg{job: j, msg: msg, ask: ask}
				}
			}
		case "remove-old":
			var n int
			if n, err = ops.RemoveMigrated(ctx, c, j.Set, j.Storage, logf); err == nil {
				msg = fmt.Sprintf("%d old snapshots removed", n)
			}
		default:
			err = fmt.Errorf("unknown job %q", j.Kind)
		}
		return jobDoneMsg{job: j, err: err, msg: msg}
	}
}

func (m *model) bodyHeight() int {
	h := m.h - 4 // header, rule, rule, footer
	if h < 5 {
		h = 5
	}
	return h
}

func (m *model) View() string {
	if m.w == 0 {
		return ""
	}
	var tabs []string
	for i, n := range tabNames {
		label := fmt.Sprintf("%d %s", i+1, n)
		if i == m.tab {
			tabs = append(tabs, sTabOn.Render(label))
		} else {
			tabs = append(tabs, sTab.Render(label))
		}
	}
	header := sTitle.Render(" backup-code ") + " " + strings.Join(tabs, "")
	rule := sDim.Render(strings.Repeat("─", m.w))

	var body string
	body = m.tabView()
	body = lipgloss.NewStyle().Height(m.bodyHeight()).MaxHeight(m.bodyHeight()).Render(body)
	return lipgloss.JoinVertical(lipgloss.Left, header, rule, body, rule, m.footer())
}

func (m *model) tabView() string {
	var body string
	switch m.tab {
	case tabStatus:
		body = m.status.view(m)
	case tabPlan:
		body = m.plan.view(m)
	case tabSnapshots:
		body = m.snaps.view(m)
	case tabDisks:
		if m.disks != nil {
			if m.disks.step == stepPick {
				body = m.disksView()
			} else {
				body = "\n " + strings.ReplaceAll(m.disks.view(m.w-2), "\n", "\n ")
			}
		}
	case tabLog:
		body = m.logs.view(m)
	case tabAssistant:
		body = m.chat.view(m)
	}
	return body
}

// footer is the bottom line: notices or progress on the left, and on the
// right whether automatic backups run, with a slow pulse while they do.
func (m *model) footer() string {
	right := m.autoBadge()
	left := strings.TrimRight(m.footerLeft(), " ")
	room := m.w - lipgloss.Width(right) - 2
	if lipgloss.Width(left) > room {
		left = ansi.Truncate(left, room, "…")
	}
	return left + strings.Repeat(" ", max(room-lipgloss.Width(left), 0)) + right + " "
}

// autoBadge is the footer's copy of Overview's automatic-backups label,
// with a slow pulse in front while the job runs.
func (m *model) autoBadge() string {
	if m.autoAt.IsZero() {
		return ""
	}
	now := time.Now()
	pulse, r := " ", m.reach()
	if m.auto.Installed && m.auto.Loaded && (m.auto.LastCheck.IsZero() || m.auto.Running(now)) && len(r.off) == 0 {
		pulse = sOK.Render([]string{"∙", "•", "●", "•"}[m.frame%4])
	}
	out := pulse + " " + autoBadgeOf(m.auto, now, r)
	if a := m.auto; !a.Installed || !a.Loaded || (!a.LastCheck.IsZero() && !a.Running(now)) { // OFF, STOPPED or LATE: S turns it on
		out = help("S", "start") + "  " + out
	}
	return out
}

// confirm is a yes/no question in the footer; y runs job.
type confirm struct {
	text string
	job  assistant.Job
}

func (m *model) footerLeft() string {
	if m.confirm != nil {
		return " " + sWarn.Render("● "+m.confirm.text)
	}
	if m.chat.approval != nil && m.tab != tabAssistant {
		return " " + sWarn.Render("● the assistant is waiting for your approval, press "+tabKey(tabAssistant))
	}
	if m.chat.question != nil && m.tab != tabAssistant {
		return " " + sWarn.Render("● the assistant has a question for you, press "+tabKey(tabAssistant))
	}
	if m.job != nil {
		el := time.Since(m.job.start).Round(time.Second)
		s := fmt.Sprintf("%s %s  %s  %s", m.spin.View(), sBold.Render(jobLabel(m.job.job)), sDim.Render(el.String()), sDim.Render(m.job.said()))
		if len(m.queue) > 0 {
			s += sDim.Render(fmt.Sprintf("  (+%d queued)", len(m.queue)))
		}
		return cell(s, m.w-1) + " "
	}
	if m.flash != "" {
		return cell(" "+m.flash, m.w)
	}
	if m.chat.busy && m.tab != tabAssistant {
		return " " + m.spin.View() + sDim.Render(" assistant: "+m.chat.activity+"  ("+tabKey(tabAssistant)+" to watch)") + "   " + help("shift+tab", "cycle tabs", "ctrl+c", "quit")
	}
	return " " + help("shift+tab", "cycle tabs", "ctrl+c", "quit")
}
