package filter

import "testing"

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
