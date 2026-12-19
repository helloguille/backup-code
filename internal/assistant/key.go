package assistant

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/config"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// ErrNoCredentials is wrapped by the errors of an answer that failed for
// want of a working key, so the dashboard can ask for one.
var ErrNoCredentials = errors.New("Claude API: not signed in")

// HasCredentials reports whether the assistant has a way to sign in: its
// own key file, a key or token in the environment, or `ant auth login`.
// When it has none, the dashboard asks for a key.
func HasCredentials() bool {
	if KeyFromFile() != "" {
		return true
	}
	for _, v := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_PROFILE", "ANTHROPIC_FEDERATION_RULE_ID"} {
		if os.Getenv(v) != "" {
			return true
		}
	}
	_, err := config.LoadConfig()
	return err == nil
}

// LooksLikeKey reports whether text holds a Claude API key, so one pasted in
// the chat is not sent.
func LooksLikeKey(text string) bool { return strings.Contains(text, "sk-ant-") }

// CheckKey asks the API whether key works: listing the models costs nothing.
func CheckKey(ctx context.Context, key string) error {
	c := anthropic.NewClient(option.WithAPIKey(key), option.WithMaxRetries(1))
	_, err := c.Models.List(ctx, anthropic.ModelListParams{Limit: anthropic.Int(1)})
	var apierr *anthropic.Error
	if errors.As(err, &apierr) && (apierr.StatusCode == 401 || apierr.StatusCode == 403) {
		return errors.New("that key was refused: check it and paste it again")
	}
	if err != nil {
		return errors.New("could not reach the Claude API to check the key: " + err.Error())
	}
	return nil
}

// SaveKey writes key to KeyFile, readable only by the user. The file is
// replaced whole, so a half-written key is never read.
func SaveKey(key string) error {
	f := KeyFile()
	if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
		return err
	}
	tmp := f + ".tmp"
	if err := os.WriteFile(tmp, []byte("ANTHROPIC_API_KEY="+key+"\n"), 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil { // WriteFile keeps an older file's mode
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, f); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// UseKey makes the next answers use key. Call it only between answers.
func (a *Assistant) UseKey(key string) {
	a.client = anthropic.NewClient(option.WithAPIKey(key))
}
