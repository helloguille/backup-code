package assistant

import (
	"os"
	"testing"
)

// A key is saved readable only by the user, read back, and counts as a way
// to sign in; without it (and nothing else) the dashboard asks for one.
func TestSaveKey(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BACKUP_CODE_HOME", dir)
	t.Setenv("ANTHROPIC_CONFIG_DIR", t.TempDir()) // no `ant auth login`
	for _, v := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_PROFILE", "ANTHROPIC_FEDERATION_RULE_ID"} {
		t.Setenv(v, "")
	}
	if HasCredentials() {
		t.Fatal("no key anywhere, but HasCredentials is true")
	}
	if err := SaveKey("sk-ant-test-1"); err != nil {
		t.Fatal(err)
	}
	if err := SaveKey("sk-ant-test-2"); err != nil { // replacing it
		t.Fatal(err)
	}
	if got := KeyFromFile(); got != "sk-ant-test-2" {
		t.Fatalf("KeyFromFile = %q", got)
	}
	st, err := os.Stat(KeyFile())
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("key file mode %v, want 0600", st.Mode().Perm())
	}
	if !HasCredentials() {
		t.Fatal("a saved key, but HasCredentials is false")
	}
	if !LooksLikeKey("my key is sk-ant-api03-abc") || LooksLikeKey("back up my photos") {
		t.Fatal("LooksLikeKey")
	}
}
