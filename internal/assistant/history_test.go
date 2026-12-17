package assistant

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

// A restored conversation must be sent again exactly as saved: the API
// checks that replayed history (thinking blocks included) is unchanged.
func TestHistoryRoundTrip(t *testing.T) {
	a := &Assistant{}
	a.history = []anthropic.BetaMessageParam{
		anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock("what is in projects?")),
		{OfAssistant: &anthropic.BetaAssistantMessageParam{Content: []anthropic.BetaContentBlockParamUnion{
			anthropic.NewBetaThinkingBlock("sig-abc", "looking"),
			anthropic.NewBetaToolUseBlock("tu_1", map[string]any{"set": "projects"}, "preview_set"),
		}}},
		anthropic.NewBetaUserMessage(anthropic.NewBetaToolResultBlock("tu_1", `{"backs_up":"5.8 GiB"}`, false)),
	}
	saved := a.History()
	b := &Assistant{}
	b.Restore(saved)
	again := b.History()
	if len(again) != len(saved) {
		t.Fatalf("got %d messages, want %d", len(again), len(saved))
	}
	for i := range saved {
		if !bytes.Equal(saved[i], again[i]) {
			t.Errorf("message %d changed:\n%s\n%s", i, saved[i], again[i])
		}
	}
	// and inside a request body
	body, _ := json.Marshal(anthropic.BetaMessageNewParams{Model: "m", MaxTokens: 1, Messages: b.history})
	if !strings.Contains(string(body), `"signature":"sig-abc"`) || !strings.Contains(string(body), `"tool_use_id":"tu_1"`) {
		t.Errorf("request lost content: %s", body)
	}
}

// A dashboard note goes with a question only when it changed since the
// conversation last got it, also after the conversation was restored.
func TestNotesAreSentOnlyWhenChanged(t *testing.T) {
	a := New(Hooks{})
	if a.lastNote("<backups_run>") != "" {
		t.Fatal("a new conversation has a note")
	}
	a.history = append(a.history, anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock("hi"),
		anthropic.NewBetaTextBlock("<backups_run>one</backups_run>")))
	raw, _ := json.Marshal(a.history[0])
	a.Restore([]json.RawMessage{raw})
	if got := a.lastNote("<backups_run>"); got != "<backups_run>one</backups_run>" {
		t.Fatalf("restored: %q", got)
	}
	if a.lastNote("<dashboard_scan>") != "" {
		t.Fatal("found a note that was never sent")
	}
	if got := scanTime.ReplaceAllString(`{"a":{"files":1,"scanned_at":"03:46"}}`, ""); got != `{"a":{"files":1}}` {
		t.Fatalf("scan time kept: %s", got)
	}
}
