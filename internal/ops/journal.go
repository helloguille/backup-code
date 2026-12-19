package ops

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/helloguille/backup-code/internal/cfg"
)

// The journal is backup-code's own log, the same on every system: one line per event
// from the hourly job, the command line and the dashboard, in
// <state dir>/bak.log. The dashboard's Log tab reads it.

const journalMax = 4 << 20 // past this the file starts over, keeping one old copy

var journalMu sync.Mutex

// JournalPath is where the journal is written.
func JournalPath() string { return filepath.Join(cfg.StateDir(), cfg.Name+".log") }

// Journal appends a line; source says who did it: "auto", "cli" or "dashboard".
// Errors are ignored: a log must never stop a backup.
func Journal(source, format string, args ...any) {
	line := strings.TrimSpace(ansi.Strip(fmt.Sprintf(format, args...)))
	if line == "" {
		return
	}
	journalMu.Lock()
	defer journalMu.Unlock()
	p := JournalPath()
	if st, err := os.Stat(p); err == nil && st.Size() > journalMax {
		_ = os.Rename(p, p+".1")
	}
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	for _, l := range strings.Split(line, "\n") {
		writeEntry(f, JournalEntry{At: time.Now(), Source: source, Text: l})
	}
}

// journalTime is how a line's time is written; ReadJournal parses it back.
const journalTime = "2006-01-02 15:04:05"

func writeEntry(w io.Writer, e JournalEntry) {
	fmt.Fprintf(w, "%s  %-9s  %s\n", e.At.Local().Format(journalTime), e.Source, e.Text)
}

// JournalEntry is one line of the journal.
type JournalEntry struct {
	At     time.Time
	Source string
	Text   string
}

// ReadJournal returns the last n lines, oldest first.
func ReadJournal(n int) ([]JournalEntry, error) {
	f, err := os.Open(JournalPath())
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var all []JournalEntry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		l := sc.Text()
		if len(l) < 21 {
			continue
		}
		at, err := time.ParseInLocation(journalTime, l[:len(journalTime)], time.Local)
		if err != nil {
			continue
		}
		rest := strings.TrimLeft(l[len(journalTime):], " ")
		src, text, _ := strings.Cut(rest, " ")
		all = append(all, JournalEntry{At: at, Source: src, Text: strings.TrimLeft(text, " ")})
		if len(all) > 2*n {
			all = append([]JournalEntry(nil), all[len(all)-n:]...)
		}
	}
	if len(all) > n {
		all = all[len(all)-n:]
	}
	return all, sc.Err()
}

// SeedJournal adds, once, what backup-code's state already records
// (each set's last backup and last error, each storage's last check), so
// the Log tab has a history from the first day it is shown.
func SeedJournal(st *cfg.State) {
	if st == nil {
		return
	}
	have, _ := ReadJournal(1 << 20)
	for _, e := range have {
		if e.Source == "history" { // imported once already
			return
		}
	}
	var es []JournalEntry
	for key, r := range st.Runs {
		name := strings.Replace(key, "|", " → ", 1)
		if !r.LastSuccess.IsZero() {
			es = append(es, JournalEntry{At: r.LastSuccess, Text: fmt.Sprintf("backup %s: done %d files, +%s stored, %d warnings", name, r.Files, HumanBytes(r.NewBytes), r.Warnings)})
		}
		if r.LastError != "" && !r.LastErrorAt.IsZero() {
			es = append(es, JournalEntry{At: r.LastErrorAt, Text: fmt.Sprintf("backup %s failed: %s", name, r.LastError)})
		}
	}
	for name, v := range st.Verify {
		if v.At.IsZero() {
			continue
		}
		res := "ok: "
		if !v.OK {
			res = "failed: "
		}
		es = append(es, JournalEntry{At: v.At, Text: "check " + name + ": " + res + strings.TrimPrefix(strings.TrimPrefix(v.Summary, "ok: "), "failed: ")})
	}
	if len(es) == 0 {
		return
	}
	for i := range es {
		es[i].Source = "history"
	}
	// Merge with what is already written, in time order, and rewrite.
	es = append(es, have...)
	sort.SliceStable(es, func(i, j int) bool { return es[i].At.Before(es[j].At) })
	journalMu.Lock()
	defer journalMu.Unlock()
	_ = os.MkdirAll(filepath.Dir(JournalPath()), 0o700)
	tmp := JournalPath() + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return
	}
	for _, e := range es {
		writeEntry(f, e)
	}
	if f.Close() == nil {
		_ = os.Rename(tmp, JournalPath())
	}
}
