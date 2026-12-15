package cfg

import (
	"errors"
	"testing"
)

func TestParseRejectsTextAfterTheConfig(t *testing.T) {
	ok := `{"storages": {"s": {"type": "local", "path": "/tmp/x"}}, "sets": {}}` + "\n"
	if _, err := Parse([]byte(ok)); err != nil {
		t.Fatalf("valid config refused: %v", err)
	}
	// A brace too many closes the object early; the rest used to be ignored.
	bad := `{"storages": {"s": {"type": "local", "path": "/tmp/x"}}}, "sets": {}}`
	_, err := Parse([]byte(bad))
	var xe *ExtraTextError
	if !errors.As(err, &xe) {
		t.Fatalf("got %v, want ExtraTextError", err)
	}
	if xe.Offset != 56 {
		t.Fatalf("offset %d, want 56 (just after the early closing brace)", xe.Offset)
	}
}
