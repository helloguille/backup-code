package filter

import (
	"path/filepath"
	"testing"
)

func TestRules(t *testing.T) {
	r, err := New([]string{"/root"}, []string{"node_modules/", "*.log", "/build", "docs/tmp", "~/abs/x"})
	if err != nil {
		t.Fatal(err)
	}
	userHome = func() (string, error) { return "/home", nil }
	cases := []struct {
		path string
		dir  bool
		want bool
	}{
		{"/root/a/node_modules", true, true},
		{"/root/a/node_modules", false, false}, // a file called node_modules
		{"/root/x.log", false, true},
		{"/root/deep/er/x.log", false, true},
		{"/root/build", true, true},
		{"/root/sub/build", true, false}, // anchored
		{"/root/docs/tmp", true, true},
		{"/root/a/docs/tmp", true, false},
		{"/other/x.log", false, false}, // outside the root
		{"/root/keep.txt", false, false},
	}
	for _, c := range cases {
		if got, _ := r.Excluded(c.path, c.dir, 0); got != c.want {
			t.Errorf("%s (dir=%v): excluded=%v, want %v", c.path, c.dir, got, c.want)
		}
	}
}

func TestWithPolicy(t *testing.T) {
	base, _ := New([]string{"/root"}, nil)
	r, err := base.With("/root/p", []string{"cache/", "/top.bin"}, "1KB")
	if err != nil {
		t.Fatal(err)
	}
	if ex, _ := r.Excluded("/root/p/x/cache", true, 0); !ex {
		t.Error("cache/ below policy folder should be excluded")
	}
	if ex, _ := r.Excluded("/root/q/cache", true, 0); ex {
		t.Error("policy must not apply outside its folder")
	}
	if ex, _ := r.Excluded("/root/p/top.bin", false, 1); !ex {
		t.Error("anchored policy pattern should match")
	}
	if ex, why := r.Excluded("/root/p/big", false, 5000); !ex || why == "" {
		t.Error("max_file_size should exclude")
	}
	if ex, _ := base.Excluded("/root/p/x/cache", true, 0); ex {
		t.Error("With must not change the original rules")
	}
	if err := Validate("[bad"); err == nil {
		t.Error("invalid glob accepted")
	}
}

// TestGitignore follows the examples of https://git-scm.com/docs/gitignore.
func TestGitignore(t *testing.T) {
	r, err := New([]string{"/r"}, []string{
		"# a comment", "", "*.log", "!keep.log", "doc/frotz/", "foo/**", "!foo/keep",
		"a/**/b", "**/cache", "x?y", "[ab]c", "[!z]q", `\#hash`, `\!bang`, "trail   ",
	})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		path string
		dir  bool
		want bool
	}{
		{"/r/x.log", false, true},
		{"/r/sub/keep.log", false, false}, // ! includes it again
		{"/r/doc/frotz", true, true},
		{"/r/a/doc/frotz", true, false}, // a middle slash anchors
		{"/r/foo", true, false},         // foo/** is the inside, not foo
		{"/r/foo/x", false, true},
		{"/r/foo/keep", false, false},
		{"/r/a/b", true, true}, // ** matches zero folders
		{"/r/a/x/y/b", true, true},
		{"/r/deep/er/cache", true, true},
		{"/r/xzy", false, true},
		{"/r/x/y", false, false}, // ? never matches /
		{"/r/ac", false, true},
		{"/r/zq", false, false},
		{"/r/aq", false, true},
		{"/r/#hash", false, true},
		{"/r/!bang", false, true},
		{"/r/trail", false, true}, // trailing spaces ignored
	}
	for _, c := range cases {
		if got, _ := r.Excluded(c.path, c.dir, 0); got != c.want {
			t.Errorf("%s (dir=%v): excluded=%v, want %v", c.path, c.dir, got, c.want)
		}
	}
	// A .backup.json can include again what the set left out.
	p, _ := r.With("/r/logs", []string{"!*.log"}, "")
	if ex, _ := p.Excluded("/r/logs/app.log", false, 0); ex {
		t.Error("a .backup.json ! should win over the set's pattern")
	}
	if ex, _ := r.Excluded("/r/other/app.log", false, 0); !ex {
		t.Error("the ! must apply only below its folder")
	}
	if Validate("# note") != nil || Validate("!x") != nil || Validate("!") == nil {
		t.Error("Validate: comments and ! patterns")
	}
}

func TestExpandHome(t *testing.T) {
	userHome = func() (string, error) { return filepath.FromSlash("/home"), nil }
	for in, want := range map[string]string{
		"~": "/home", "~/x/y": "/home/x/y", "~other/x": "~other/x", "/a/~/b": "/a/~/b", "C:/Users/ME~1/k": "C:/Users/ME~1/k", "": "",
	} {
		if got := filepath.ToSlash(ExpandHome(in)); got != want {
			t.Errorf("ExpandHome(%q) = %q, want %q", in, got, want)
		}
	}
}
