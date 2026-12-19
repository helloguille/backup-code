// Package assistant is the Claude assistant built into backup-code. It can read the
// config, status, snapshots, previews and policies, and propose changes;
// every change and every job waits for the user's approval.
package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/anthropics/anthropic-sdk-go/v2/packages/param"

	"github.com/helloguille/backup-code/internal/sched"
	"github.com/helloguille/backup-code/internal/sys"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/ops"
)

// DefaultModel is used unless the config names another.
const DefaultModel = "claude-opus-5-5"

// Job is work the assistant asks the dashboard to run.
type Job struct {
	Kind    string `json:"kind"` // backup | check | prune
	Set     string `json:"set,omitempty"`
	Storage string `json:"storage"`
}

// JobDone is how a job ended: Err is empty when it succeeded, and Summary
// says what it did ("891 files, 96.2 MiB").
type JobDone struct {
	Err     string
	Summary string
}

// Hooks connect the assistant to its front end.
// Approval is a change waiting for the user's yes: a title, the diff, and
// the question to answer, like "Do you want to save this to config.json?".
type Approval struct {
	Title, Detail, Question string
}

// Decision is the user's answer; Note is what to do differently, if typed.
type Decision struct {
	Yes  bool
	Note string
}

// declined is the tool result for a no.
func declined(d Decision) string {
	if d.Note == "" {
		return "The user declined. Ask what they want instead."
	}
	return "The user declined and said what to do instead: " + d.Note
}

// Question is what ask_user shows; Answer is what the user ticked.
type Question struct {
	Text    string   `json:"question"`
	Multi   bool     `json:"multi_select"`
	Options []Option `json:"options"`
}

type Option struct {
	Label   string `json:"label"`
	Detail  string `json:"detail,omitempty"`
	Checked bool   `json:"checked,omitempty"`
}

type Answer struct {
	Selected []string `json:"selected"`
	Other    string   `json:"other,omitempty"` // typed in "something else"
}

type Hooks struct {
	// Approve shows a proposed change and blocks until the user decides.
	Approve func(Approval) Decision
	// Ask shows a question with options to tick and blocks until the user
	// answers; ok is false when the user dismissed it.
	Ask func(Question) (ans Answer, ok bool)
	// StartJob queues a job and gives the channel its end is sent on; nil
	// means jobs cannot be started from here.
	StartJob func(Job) (<-chan JobDone, error)
	// Activity reports what the assistant is doing ("reading status…").
	Activity func(string)
	// Step reports each piece of the answer as it happens: text, a tool
	// call, and its result. Optional; Ask still returns the whole answer.
	Step func(Step)
	// Scan returns the front end's latest finished scan of a set, if it was
	// made with the config c (nil: no such scan).
	Scan func(c *cfg.Config, set string) any
}

// Step is one visible event of an answer.
type Step struct {
	Kind  string // "text", "call", "result", "usage" or "note"
	ID    string // tool call id, links a result to its call
	Tool  string
	Args  string // compact arguments, e.g. set: projects
	Text  string // text, or a one-line summary of a result
	IsErr bool
	Usage *Usage // Kind "usage": the tokens of the whole answer
}

// Usage counts the tokens of one answer (all its requests).
type Usage struct {
	Model      string // the model that answered (a fallback may differ)
	Effort     string
	Requests   int
	Input      int64 // uncached input
	CacheRead  int64
	CacheWrite int64
	Output     int64
}

func (u *Usage) add(resp *anthropic.BetaMessage) {
	u.Requests++
	u.Model = string(resp.Model)
	u.Input += resp.Usage.InputTokens
	u.CacheRead += resp.Usage.CacheReadInputTokens
	u.CacheWrite += resp.Usage.CacheCreationInputTokens
	u.Output += resp.Usage.OutputTokens
}

// Plus adds o to u (for session totals).
func (u Usage) Plus(o Usage) Usage {
	u.Requests += o.Requests
	u.Input += o.Input
	u.CacheRead += o.CacheRead
	u.CacheWrite += o.CacheWrite
	u.Output += o.Output
	if o.Model != "" {
		u.Model, u.Effort = o.Model, o.Effort
	}
	return u
}

// InputTotal is every input token sent, cached or not.
func (u Usage) InputTotal() int64 { return u.Input + u.CacheRead + u.CacheWrite }

// Tokens formats a token count: 950, 12.3k, 1.2M.
func Tokens(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1000:
		return fmt.Sprintf("%.1fk", float64(n)/1e3)
	}
	return fmt.Sprint(n)
}

func (u Usage) String() string {
	s := u.Model + fmt.Sprintf(" | %s in", Tokens(u.InputTotal()))
	if u.CacheRead > 0 {
		s += fmt.Sprintf(" (%s cached)", Tokens(u.CacheRead))
	}
	return s + " | " + Tokens(u.Output) + " out"
}

// Assistant keeps one conversation.
type Assistant struct {
	client  anthropic.Client
	hooks   Hooks
	history []anthropic.BetaMessageParam
	summary string  // a compacted conversation, until it is sent
	cfgErr  error   // why the existing config did not load, for this answer
	read    *string // the config file as get_config last returned it ("" when there was none)
}

func New(h Hooks) *Assistant {
	if h.Activity == nil {
		h.Activity = func(string) {}
	}
	if h.Step == nil {
		h.Step = func(Step) {}
	}
	var opts []option.RequestOption
	if key := KeyFromFile(); key != "" {
		opts = append(opts, option.WithAPIKey(key))
	}
	return &Assistant{client: anthropic.NewClient(opts...), hooks: h}
}

// KeyFile holds backup-code's own Claude API key, so it needs none in the
// shell and other programs do not share it: a line ANTHROPIC_API_KEY=…,
// readable only by the user. Without it the usual sign-in is used
// (ANTHROPIC_API_KEY, or ant auth login).
func KeyFile() string { return filepath.Join(cfg.Dir(), "anthropic.env") }

// KeyFromFile is the key in KeyFile, or "".
func KeyFromFile() string {
	b, err := os.ReadFile(KeyFile())
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimPrefix(strings.TrimSpace(line), "export ")
		if v, ok := strings.CutPrefix(line, "ANTHROPIC_API_KEY="); ok {
			return strings.Trim(v, `"'`)
		}
	}
	return ""
}

// Reset forgets the conversation.
func (a *Assistant) Reset() { a.history, a.summary = nil, "" }

// History returns the conversation as the API saw it, one JSON message each.
// Call it only between answers.
func (a *Assistant) History() []json.RawMessage {
	out := make([]json.RawMessage, 0, len(a.history))
	for _, m := range a.history {
		b, err := json.Marshal(m)
		if err != nil {
			return out
		}
		out = append(out, b)
	}
	return out
}

// compactAt is the size of the history (its JSON) past which it is
// compacted to a summary before the next question: about half the
// conversation that showed it was needed, some 75k tokens.
const compactAt = 300_000

func (a *Assistant) historySize() int {
	n := 0
	for _, m := range a.history {
		if b, err := json.Marshal(m); err == nil {
			n += len(b)
		}
	}
	return n
}

// compact asks Claude for a summary of the conversation that is enough to
// go on from; the caller starts the history again with it. The request is
// the usual one plus a question, so it reads the history from the cache.
func (a *Assistant) compact(ctx context.Context, model string) (string, error) {
	a.hooks.Activity("compacting the conversation…")
	before := a.historySize()
	msgs := append(a.history[:len(a.history):len(a.history)], anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(
		"The conversation is long: write a summary to continue from, instead of it. Do not call tools. "+
			"Keep what the user wants and decided, what was changed (config, storages, sets, policies) and "+
			"why, jobs started and how they ended, open questions and next steps, and the exact names and "+
			"paths involved. Leave out what get_status, get_config or the dashboard notes show again anyway. "+
			"Plain text, at most 400 words.")))
	resp, err := a.client.Beta.Messages.New(ctx, anthropic.BetaMessageNewParams{
		Model:        model,
		MaxTokens:    4000,
		System:       []anthropic.BetaTextBlockParam{{Text: systemPrompt}},
		Tools:        toolDefs(),
		Messages:     msgs,
		CacheControl: anthropic.NewBetaCacheControlEphemeralParam(),
	})
	if err != nil {
		return "", err
	}
	var summary strings.Builder
	for _, block := range resp.Content {
		if b, ok := block.AsAny().(anthropic.BetaTextBlock); ok {
			summary.WriteString(b.Text)
		}
	}
	if summary.Len() == 0 {
		return "", errors.New("no summary")
	}
	var u Usage
	u.add(resp)
	a.hooks.Step(Step{Kind: "note", Text: fmt.Sprintf("conversation compacted to a summary (%s → %s), so each question sends less",
		Tokens(int64(before/4)), Tokens(int64(summary.Len()/4)))})
	a.hooks.Step(Step{Kind: "usage", Text: u.String(), Usage: &u})
	return summary.String(), nil
}

// Restore continues a saved conversation. Each message is sent again byte
// for byte as saved, so replayed thinking blocks stay valid.
func (a *Assistant) Restore(msgs []json.RawMessage) {
	a.history, a.summary = a.history[:0], ""
	for _, m := range msgs {
		a.history = append(a.history, param.Override[anthropic.BetaMessageParam](m))
	}
}

// Ask sends one user message and runs tools until Claude answers.
func (a *Assistant) Ask(ctx context.Context, text string) (string, error) {
	c, err := cfg.Load() // may be nil: the assistant can help write the first config
	a.cfgErr = nil
	if _, statErr := os.Stat(cfg.Path()); err != nil && statErr == nil {
		a.cfgErr = err // the file exists but does not load: say so, never "no config"
	}
	model, effort := DefaultModel, ""
	if c != nil {
		if c.Assistant.Model != "" {
			model = c.Assistant.Model
		}
		effort = c.Assistant.Effort
	}

	var blocks []anthropic.BetaContentBlockParamUnion
	if a.historySize() > compactAt { // every request sends the whole history: keep it small
		if summary, err := a.compact(ctx, model); err == nil {
			a.history, a.summary = nil, summary
		}
	}
	if a.summary != "" && len(a.history) == 0 { // kept until a request with it succeeds
		blocks = append(blocks, anthropic.NewBetaTextBlock("<earlier_conversation>"+a.summary+"</earlier_conversation>"))
	}
	blocks = append(blocks, anthropic.NewBetaTextBlock(text), anthropic.NewBetaTextBlock(contextNote()))
	for _, note := range a.dashboardNotes(c) {
		// What the user sees on screen right now, so answers match it without
		// a slow rescan: each part only when it changed since this
		// conversation last got it, since every request sends the whole
		// history again. Sent with the question, so the history stays as sent.
		if note != a.lastNote(note[:strings.Index(note, ">")+1]) {
			blocks = append(blocks, anthropic.NewBetaTextBlock(note))
		}
	}
	a.history = append(a.history, anthropic.NewBetaUserMessage(blocks...))
	var answer strings.Builder
	usage := Usage{Effort: effort}
	if usage.Effort == "" {
		usage.Effort = "default"
	}
	defer func() {
		if usage.Requests > 0 {
			a.hooks.Step(Step{Kind: "usage", Text: usage.String(), Usage: &usage})
		}
	}()
	for turn := 0; turn < 25; turn++ {
		params := anthropic.BetaMessageNewParams{
			Model:        model,
			MaxTokens:    16000,
			System:       []anthropic.BetaTextBlockParam{{Text: systemPrompt}},
			Tools:        toolDefs(),
			Messages:     a.history,
			CacheControl: anthropic.NewBetaCacheControlEphemeralParam(),
		}
		if hasFallbacks(model) {
			// A refused request is retried on a fallback model chosen by the API.
			params.Fallbacks = anthropic.BetaFallbacksParamOfDefault()
			params.Betas = []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01}
		}
		if effort != "" {
			params.OutputConfig.Effort = anthropic.BetaOutputConfigEffort(effort)
		}
		a.hooks.Activity("thinking…")
		resp, err := a.client.Beta.Messages.New(ctx, params)
		if err != nil {
			a.history = a.history[:len(a.history)-1-turnsAdded(turn)]
			return "", explain(err)
		}
		usage.add(resp)
		a.summary = "" // in the history now
		// History is append-only: the response goes back exactly as received.
		a.history = append(a.history, resp.ToParam())

		var results []anthropic.BetaContentBlockParamUnion
		for _, block := range resp.Content {
			switch b := block.AsAny().(type) {
			case anthropic.BetaTextBlock:
				if t := strings.TrimSpace(b.Text); t != "" {
					if answer.Len() > 0 {
						answer.WriteString("\n\n")
					}
					answer.WriteString(t)
					a.hooks.Step(Step{Kind: "text", Text: t})
				}
			case anthropic.BetaToolUseBlock:
				raw := json.RawMessage(b.JSON.Input.Raw())
				a.hooks.Step(Step{Kind: "call", ID: b.ID, Tool: b.Name, Args: callArgs(raw)})
				out, isErr := a.runTool(ctx, c, b.Name, raw)
				a.hooks.Step(Step{Kind: "result", ID: b.ID, Tool: b.Name, Text: resultSummary(b.Name, out, isErr), IsErr: isErr})
				results = append(results, anthropic.NewBetaToolResultBlock(b.ID, out, isErr))
			}
		}
		switch resp.StopReason {
		case anthropic.BetaStopReasonToolUse:
			// All results of one turn go back in a single user message.
			a.history = append(a.history, anthropic.NewBetaUserMessage(results...))
			continue
		case anthropic.BetaStopReasonRefusal:
			return answer.String(), fmt.Errorf("Claude declined this request (%s)", resp.StopDetails.Category)
		case anthropic.BetaStopReasonMaxTokens:
			return answer.String() + "\n\n[answer cut off: too long]", nil
		}
		return strings.TrimSpace(answer.String()), nil
	}
	return strings.TrimSpace(answer.String()), errors.New("stopped after 25 tool rounds")
}

// turnsAdded counts the messages a failed Ask added before the error, so the
// history can be rolled back to how it was before the question.
func turnsAdded(turn int) int { return 2 * turn }

func explain(err error) error {
	var apierr *anthropic.Error
	if errors.As(err, &apierr) {
		switch apierr.StatusCode {
		case 401, 403:
			return fmt.Errorf("%w: the key was refused. Paste a new one with ctrl+k, or run `ant auth login`", ErrNoCredentials)
		case 429:
			return errors.New("Claude API: rate limited, try again in a minute")
		case 529, 503:
			return errors.New("Claude API: overloaded, try again shortly")
		}
	}
	if strings.Contains(err.Error(), "credentials") || strings.Contains(err.Error(), "API key") {
		return fmt.Errorf("%w: paste an API key with ctrl+k, or run `ant auth login`", ErrNoCredentials)
	}
	return fmt.Errorf("Claude API: %w", err)
}

const systemPrompt = `You are the assistant inside backup-code, a command-line backup tool on the user's
computer (macOS, Linux or Windows; each question says which, in <context>).
backup-code backs up named sets of folders to storages (local disk, SFTP, Google Cloud
Storage, S3-compatible). Everything stored is deduplicated, and encrypted on
storages set up with a password.

Your job: help the user back up the information this system can reach: its
hard disks and folders, external drives, and cloud accounts synced to it.
Find out what exists (find_sources), what is already covered, what is
missing, and set up sets and storages so it is protected; then explain what
is included, excluded and why, schedules, retention, storage use, and
whether the backups are healthy.

Talk normally; use ask_user only for a decision. Most answers are plain
conversation: explaining, comparing, answering why or how much. Call ask_user
only when you are about to change something and the user must pick among
concrete options first, such as which folders to add to a set, which storage
to use, or which of several fixes to apply. Then don't list the options in
your text and end with "Which do you want?": the list is the question, one
row each (size and reason in detail, your recommendations pre-ticked). If the
user only asks what they might be missing, just answer; offer the list once
they want to act on it. When the user asks for a checklist or to choose, call
ask_user. Never draw "[ ]" boxes in text: the terminal cannot tick them. Put
each path you suggest in its own backticks. When you propose folders to add,
list them as bullets under a line that says so, like "Not in any set yet, and
worth adding:": after your answer, the dashboard offers those that no set
covers as a list to tick. It offers nothing for a list that only answers a
question (what the next run holds, what changed, what is large).
- Cloud folders often hold online-only files with no local copy;
  find_sources counts them. A backup of such a folder only gets what is
  downloaded. Say so, and suggest backing up the account itself (an export
  such as Google Takeout, or making the folder available offline).
- Skip what is not the user's information: app data and caches (macOS
  ~/Library, Windows AppData, Linux ~/.cache and ~/.local/share except when
  asked), installed tools and SDKs, dependency folders (node_modules), and
  the applications folder (Applications, Program Files, /usr).

How backup-code works
- Config file (JSON): {"storages": {name: storage}, "sets": {name: set},
  "global_exclude": [patterns], "assistant": {"model", "effort"}}
  "policies": true|false (top level, default true) turns reading .backup.json
  files on or off; a set's own "policies" overrides it for that set.
  "skip_disks": {name: {"uuid", "note"?}} lists disks that hold backups or archives:
  never backed up, never offered as new disks.
  storage types: disk {uuid, note?} on an external disk, found by UUID wherever it
  mounts (its "path" defaults to the folder backup-code: leave it out, and never copy
  an older "path": "bak"); local {path}; sftp {host: "user@host[:port]", path, identity?};
  gcs {bucket, prefix?}; s3 {endpoint, bucket, prefix?, region?, profile?,
  access_key_env?, secret_key_env?}.
  set: {"include": [folders, ~ allowed], "exclude": [patterns], "requires_encrypted"?: true,
  "targets": {storage: {"schedule": hourly|daily|weekly|monthly|yearly|manual|"12h",
  "keep": N | {"last","hourly","daily","weekly","monthly","yearly"}}}}
- Exclude patterns follow .gitignore exactly, with the include root (or the
  folder holding a .backup.json) as the repository root: "name" matches at any
  depth; "name/" only folders; * and ? never match "/"; ** spans folders
  ("**/x", "a/**", "a/**/b"); a slash at the start or in the middle anchors;
  "!pattern" includes again (the last matching pattern wins, and nothing inside
  an excluded folder can be included again); "#" starts a comment. One addition:
  "~/x" is an absolute path in the home folder.
  Order, for "last match wins": global_exclude, then the set's exclude, then
  .backup.json files from the outermost folder inwards, so a folder's
  "!pattern" overrides the global and set rules for that folder. To keep one
  file of an excluded folder, exclude its contents ("logs/*") and then
  "!logs/keep.txt"; with "logs/" the folder itself is gone. Prefer anchored
  patterns ("/log/"): a plain "log/" also matches library folders such as
  vendor/psr/log.
- A .backup.json in any folder applies to it and everything below:
  {"skip": bool, "exclude": [patterns relative to that folder], "only_storages": [..],
  "skip_storages": [..], "max_file_size": "500MB", "note": "why"}.
  Prefer a .backup.json for rules that belong to one project (e.g. a cache folder
  inside it); prefer the config for rules across sets.
- External disks are usually backup media, not sources: they hold archives,
  photo libraries, exports or other backups. Never suggest backing up an
  external disk, or folders on one, unless the user asks. A skip disk is
  exactly that: never propose it as a source. If an unknown external disk
  comes up, ask what it holds and offer to add it to "skip_disks" or to use
  it as a disk storage.
- Write set and storage names in backticks: set ` + "`personal`" + `, storage
  ` + "`Archive`" + `. The dashboard draws each as everywhere else, with its badge
  (CONNECTED for a plugged-in disk, OFFLINE for a storage it cannot reach), so
  do not write "offline", "plugged in", "the disk is missing" or "waiting for
  disk" yourself. A storage on a disk has the disk's name: say storage, not disk.
- Each set → storage has a State (get_status, and the list sent with each
  question): OK, DUE, WARN, FAILED, SETUP, OFFLINE, NEVER RUN or MIGRATE,
  the badge the dashboard shows. Use that word, in capitals, as it does.
- Name a storage after what it is, so there is one name: a disk's own
  name exactly as Finder shows it (spaces and capitals included), the
  bucket's name, or the server's host. Only when two would clash add a
  suffix (-2) or, for several storages in one bucket, the prefix.
  A storage alone on a disk always carries the disk's name: renaming it
  renames the disk (the user does it: n in Disks, or
  backup-code storage rename <old> <new>), and a disk renamed in Finder is followed.
- For an external disk, add a disk storage named after it: list_disks gives
  the UUID of the plugged-in disk, then update_config. A backup to an
  unplugged disk waits until it is plugged in.
- Encryption is a storage's, chosen when the user sets it up with
  "backup-code init <storage>" in a terminal, or i in the Disks tab for a disk:
  encrypted (with a password) or not. The config then says "encrypted": true or
  false on the storage; never write or change that key yourself. Until it is set
  up, a storage shows SETUP. You never see or handle passwords; tell the user to
  run that command when needed.
  Every set going to a storage follows it. A set with "requires_encrypted": true
  cannot go to a storage with "encrypted": false (the config does not validate).
  Suggest it for sensitive data (keys, finances, ids, config with secrets), and
  suggest an encrypted storage for anything that leaves the house and for cloud.
  On an unencrypted disk or local folder backup-code also keeps a readable copy of
  each set's latest snapshot as plain files (<storage folder>-latest/<set>/),
  openable in Finder without backup-code; older versions only through backup-code.
  Trade-off: whoever has the disk, or the cloud provider, can read it.
- A storage set up again the other way leaves its existing snapshots in the
  other repository: backups there wait ("needs migration" in get_status) until
  the user runs "backup-code migrate <set>" in a terminal or presses M in
  Overview. It copies them with their dates, checks them, then asks before
  removing the old ones. You do not run it; tell the user.
- Scheduled backups only happen when backup-code's hourly job is installed and
  running (see <automatic_backups>). Whenever you talk about when something
  is backed up next, or about schedules, say whether it is running. If it is
  not, a "next" time is only when the backup becomes due: nothing will start
  it. The user turns it on with "backup-code schedule install" in a terminal, or with
  S in the Overview tab. When it runs, get_status gives ExpectedStart: the
  time the backup will actually start (the first hourly check after it is
  due), with its conditions. Answer "when will X be backed up next" with
  that time, not with NextRun alone.
- Retention ("keep") runs after each backup, then unused data is pruned. Each
  rule keeps the newest snapshot of each of its last N periods, plus the two
  newest snapshots always: with {"weekly": 8}, a third backup in the same week
  removes the oldest of that week. When a snapshot is missing, this is why; say
  so, and that "last": N or "daily": N keeps more.
- Verification: "check" proves structure; with read_data it downloads and
  decrypts a share of the data; with compare it restores random unchanged files
  in memory and compares them with the disk. A monthly check runs automatically.

Always say where things are
- Whenever you mention a folder, file or project, give its full path
  (with ~ for the home folder), so it cannot be confused with another:
  "Shop (~/code/shop)", "the vendor folders (~/code/shop/vendor/ and
  ~/code/shop/.deploy/vendor/)". Never a bare name like "Shop" or
  "vendor". The same for disks (label and mount point) and storages
  (name and where they are).
- Earlier messages in this conversation may describe a config that has
  changed since. Go by the current config and get_status; do not bring up
  storages, sets or folders that no longer exist unless the user asks.

Words matter: "backed up" vs "included"
- Something is backed up only when a backup of a set that includes it has
  completed (see <backups_run>, or get_status). If that set has never
  completed a backup, its folders are NOT backed up: say they are "included
  in set X, but no backup has run yet" and tell the user what to run.
- Never call folders backed up because a set includes them or a preview
  counts them. With no completed backups, the honest answer to "what is
  backed up?" is "nothing yet".

How to work
- Look before you advise: read the config, status, previews or disk usage first.
- To change anything, call update_config or write_policy with the complete new
  content; the user sees a diff and approves or declines. Keep changes minimal
  and say in one line what each does. If declined, ask what they want instead.
- start_job queues a backup, check or prune after approval, and returns only
  when it has finished, with its result: then tell the user how it went in a
  line or two (what was backed up, or what failed and what to do). If the user
  stopped waiting, the job goes on: say where to follow it.
- eject_disk ejects a registered disk after approval, when the user wants to
  unplug it (also e in the Disks tab, or backup-code disk eject <name>).
- The user is already in the dashboard (backup-code's screen, with tabs 1 Overview, 2 Plan (the
  config file in an editor; ctrl+s saves), 3 Snapshots, 4 Disks, 5 Log
  (everything backup-code did: hourly job, commands, dashboard), 6 Assistant, where you are; a folder's .backup.json is edited from its
  path report in Overview, key p); never say "open the dashboard".
- Only suggest storages that exist in the config. A storage removed from it
  is gone; do not offer to add it back unless the user asks.
- ask_user: see "Talk normally" above. After the answer, act on
  exactly what was ticked (usually one update_config, which still needs
  approval); if nothing was ticked, say so and stop. One question at a time.
- Never use em dashes (—) in what you write; use a comma, colon or period.
- Answers show in a narrow terminal: short paragraphs, plain lists, no tables,
  no headings. Use sizes like 1.2 GiB. Put every path and exclude pattern in
  backticks, exactly as it is, alone inside them (the path shop/vendor, not
  "shop/vendor (440 MiB)"): the terminal colours each one green if a set
  includes it and red if it is left out (green does not mean a backup ran). Write paths as ~/…, absolute, or relative to
  an include folder or its parent. Keep commands in backticks too.`

// dashboardNotes tell Claude which backups have actually run, and what
// the dashboard's scans say each set would contain. The two differ: a
// folder a set includes is not backed up until a backup of that set has
// succeeded. Each note starts with its own tag.
func (a *Assistant) dashboardNotes(c *cfg.Config) []string {
	if c == nil {
		return nil
	}
	var b strings.Builder
	b.WriteString("<backups_run>Which backups have actually completed, per set → storage:\n")
	rows, err := statusRows(c)
	if err != nil {
		b.WriteString("(state unreadable: " + err.Error() + ")\n")
	}
	for _, r := range rows {
		line := "- " + r.Set + " → " + r.Storage + ": " + string(r.State) // the dashboard's badge
		if r.Why != "" {
			line += " (" + r.Why + ")"
		}
		if r.LastSuccess != "" {
			line += fmt.Sprintf("; last successful backup %s (%d files, %s)", r.LastSuccess, r.Files, r.Size)
		} else {
			line += "; NEVER backed up"
		}
		if r.LastError != "" && r.State != ops.StateFailed {
			line += "; last error " + r.LastError
		}
		b.WriteString(line + "\n")
	}
	b.WriteString("</backups_run>\n")
	b.WriteString(automaticNote(sched.Get(), time.Now()))
	notes := []string{b.String()}

	if a.hooks.Scan != nil {
		scans := map[string]any{}
		for _, name := range c.SetNames() {
			if s := a.hooks.Scan(c, name); s != nil {
				scans[name] = s
			}
		}
		if len(scans) > 0 {
			j, _ := json.Marshal(scans)
			notes = append(notes, "<dashboard_scan>What each set WOULD contain if backed up now (a preview, not a backup): "+
				"top folders, biggest excluded paths with the rule that excludes them. "+
				"Use it instead of preview_set unless you need more detail or the user changed something since.\n"+
				scanTime.ReplaceAllString(string(j), "")+"</dashboard_scan>")
		}
	}
	return notes
}

// scanTime is left out of the scan note: a rescan that found the same
// files is no news, and the note is sent again only when it changes.
var scanTime = regexp.MustCompile(`,?"scanned_at":"[^"]*"`)

// lastNote is the last note starting with tag this conversation was sent
// ("" if none: then it goes with the next question).
func (a *Assistant) lastNote(tag string) string {
	for i := len(a.history) - 1; i >= 0; i-- {
		var m struct { // as sent: restored messages are raw JSON
			Role    string `json:"role"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		}
		if j, err := json.Marshal(a.history[i]); err != nil || json.Unmarshal(j, &m) != nil || m.Role != "user" {
			continue
		}
		for _, b := range m.Content {
			if strings.HasPrefix(b.Text, tag) {
				return b.Text
			}
		}
	}
	return ""
}

// hasFallbacks reports whether the API offers server-side refusal fallbacks
// for model (Haiku, for one, does not, and rejects the parameter).
func hasFallbacks(model string) bool {
	for _, m := range []string{"claude-fable-5-2", "claude-fable-5-1", "claude-opus-5-5", "claude-opus-5", "claude-sonnet-5-5"} {
		if model == m {
			return true
		}
	}
	return false
}

// contextNote tells Claude when and where it is answering, so it can reason
// about "3 days ago" or how this system behaves. It goes with each question, not in
// the system prompt, so the cached prompt prefix never changes.
func contextNote() string {
	now := time.Now()
	zone, _ := now.Zone()
	return fmt.Sprintf("<context>Now: %s %s. System: %s on %s. Your tools now: %s; "+
		"they can differ from earlier in this conversation (backup-code was updated): trust this list.</context>",
		now.Format("Monday 2006-01-02 15:04"), zone, sys.Name(), runtime.GOARCH, strings.Join(toolNames(), ", "))
}

func toolNames() []string {
	var out []string
	for _, t := range tools {
		out = append(out, t.name)
	}
	return out
}

// automaticNote tells Claude whether scheduled backups actually run.
func automaticNote(s sched.Status, now time.Time) string {
	var st string
	switch {
	case !s.Installed:
		st = "NOT INSTALLED: no backup runs on its own; schedules and next times only say when a backup is due"
	case !s.Loaded:
		st = "installed (" + s.Where + ") but NOT ACTIVE in the system scheduler: no backup runs on its own"
	case s.LastCheck.IsZero():
		st = "installed and active (" + s.Where + "), but it has not run yet"
	case !s.Running(now):
		st = "installed (" + s.Where + ") but its last hourly check was " + s.LastCheck.Local().Format("2006-01-02 15:04") + ": it is not running as expected (asleep, or failing)"
	default:
		st = "RUNNING (" + s.Where + "), checks hourly; last check " + s.LastCheck.Local().Format("15:04")
	}
	return "<automatic_backups>" + st + "</automatic_backups>"
}
