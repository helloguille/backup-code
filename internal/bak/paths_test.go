package bak

import (
	"path/filepath"
	"testing"
)

func TestSnapshotPath(t *testing.T) {
	cases := map[string]string{"/Users/me/x": "/Users/me/x", "/": "/", "/a/": "/a"}
	if filepath.Separator == '\\' {
		cases = map[string]string{`C:\Users\me`: "/C/Users/me", `D:\`: "/D", `C:\a\b\`: "/C/a/b"}
	}
	for in, want := range cases {
		if got := SnapshotPath(in); got != want {
			t.Errorf("SnapshotPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCheckName(t *testing.T) {
	for _, ok := range []string{"a", "a.txt", ".git", "name with spaces", "…", "a..b"} {
		if err := CheckName(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", ".", "..", "a/b", "/a", "../a", "a\x00b"} {
		if CheckName(bad) == nil {
			t.Errorf("%q passed", bad)
		}
	}
}
