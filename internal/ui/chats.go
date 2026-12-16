package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/helloguille/backup-code/internal/assistant"
	"github.com/helloguille/backup-code/internal/cfg"
)

// savedChat is one assistant conversation on disk, in
// <state dir>/chats/<id>.json: what the API saw (Messages, replayed
// as-is on restore) and what the screen showed (Entries).
type savedChat struct {
	ID       string            `json:"id"`
	Started  time.Time         `json:"started"`
	Updated  time.Time         `json:"updated"`
	Title    string            `json:"title"` // the first question
	Usage    assistant.Usage   `json:"usage"`
	Messages []json.RawMessage `json:"messages"`
	Entries  []savedEntry      `json:"entries"`
}

type savedEntry struct {
	Who    string `json:"who"`
	Text   string `json:"text"`
	ID     string `json:"id,omitempty"`
	Result string `json:"result,omitempty"`
	IsErr  bool   `json:"is_err,omitempty"`
	// Kinds keeps what each `name` was when the answer was shown (set,
	// storage, offline, included, excluded), so it reads the same later.
	Kinds map[string]string `json:"kinds,omitempty"`
}

func chatsDir() string { return filepath.Join(cfg.StateDir(), "chats") }

func newChatID() string { return time.Now().Format("20060102-150405") }

func saveChat(c *savedChat) error {
	if err := os.MkdirAll(chatsDir(), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", " ")
	if err != nil {
		return err
	}
	p := filepath.Join(chatsDir(), c.ID+".json")
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func loadChat(id string) (*savedChat, error) {
	b, err := os.ReadFile(filepath.Join(chatsDir(), id+".json"))
	if err != nil {
		return nil, err
	}
	var c savedChat
	return &c, json.Unmarshal(b, &c)
}

// listChats returns saved conversations, most recent first.
func listChats() []*savedChat {
	des, _ := os.ReadDir(chatsDir())
	var out []*savedChat
	for _, de := range des {
		id, ok := strings.CutSuffix(de.Name(), ".json")
		if !ok {
			continue
		}
		if c, err := loadChat(id); err == nil {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Updated.After(out[j].Updated) })
	return out
}
