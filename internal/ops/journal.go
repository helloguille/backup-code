package ops

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/helloguille/bak/internal/cfg"
)

// The journal is bak's own log, the same on every system: one line per event
// from the hourly job, the command line and the dashboard, in
// <state dir>/bak.log. The dashboard's Log tab reads it.

const journalMax = 4 << 20 // past this the file starts over, keeping one old copy

var journalMu sync.Mutex

// JournalPath is where the journal is written.
func JournalPath() string { return filepath.Join(cfg.StateDir(), "bak.log") }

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
		fmt.Fprintf(f, "%s  %-9s  %s\n", time.Now().Format("2006-01-02 15:04:05"), source, l)
	}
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
		at, err := time.ParseInLocation("2006-01-02 15:04:05", l[:19], time.Local)
		if err != nil {
			continue
		}
		rest := strings.TrimLeft(l[19:], " ")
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
