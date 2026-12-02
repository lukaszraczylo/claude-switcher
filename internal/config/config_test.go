package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDefaultPath(t *testing.T) {
	home := t.TempDir()
	tests := []struct {
		name, env, want string
	}{
		{name: "env override", env: "/x/y.yaml", want: "/x/y.yaml"},
		{name: "default", env: "", want: filepath.Join(home, ".config", "claude-switcher", "config.yaml")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", home)
			t.Setenv("CLAUDE_SWITCHER_CONFIG", tc.env)
			got, err := DefaultPath()
			if err != nil || got != tc.want {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestExpandHome(t *testing.T) {
	t.Setenv("HOME", "/home/u")
	tests := []struct{ in, want string }{
		{"~", "/home/u"},
		{"~/a/b", "/home/u/a/b"},
		{"/abs/~", "/abs/~"},
		{"rel/x", "rel/x"},
		{"~other/x", "~other/x"},
		{"", ""},
	}
	for _, tc := range tests {
		got, err := ExpandHome(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("ExpandHome(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
}

func TestValidateName(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		wantErr bool
	}{
		{"simple", "work", false},
		{"digits first", "1abc", false},
		{"dash underscore", "a-b_c", false},
		{"max length", strings.Repeat("a", 32), false},
		{"too long", strings.Repeat("a", 33), true},
		{"empty", "", true},
		{"default reserved", "default", true},
		{"uppercase", "Work", true},
		{"leading dash", "-a", true},
		{"slash", "a/b", true},
		{"dotdot", "..", true},
		{"space", "a b", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateName(tc.in); (err != nil) != tc.wantErr {
				t.Fatalf("ValidateName(%q) err=%v, wantErr=%v", tc.in, err, tc.wantErr)
			}
		})
	}
}

func TestExcludeByDir(t *testing.T) {
	e := Exclude{Skills: []string{"s"}, Rules: []string{"r"}, Agents: []string{"a"}, Commands: []string{"c"}}
	want := map[string][]string{"skills": {"s"}, "rules": {"r"}, "agents": {"a"}, "commands": {"c"}}
	if got := e.ByDir(); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if got := (Exclude{}).ByDir(); len(got) != 4 {
		t.Fatalf("empty ByDir must still carry all four keys, got %v", got)
	}
}

func TestLoadGlobal(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		content *string
		check   func(t *testing.T, g *Global)
		name    string
		wantErr bool
	}{
		{name: "missing file", content: nil, check: func(t *testing.T, g *Global) {
			if g == nil || len(g.Accounts) != 0 {
				t.Fatalf("want empty global, got %+v", g)
			}
		}},
		{name: "valid", content: ptr("claude_bin: /usr/bin/claude\nmain: ~/m\naccounts:\n  work:\n    dir: ~/w\n    env:\n      A: b\n    settings:\n      permissions:\n        allow: [x]\n"), check: func(t *testing.T, g *Global) {
			if g.ClaudeBin != "/usr/bin/claude" || g.Main != "~/m" {
				t.Fatalf("bad scalars: %+v", g)
			}
			w := g.Accounts["work"]
			if w.Dir != "~/w" || w.Env["A"] != "b" {
				t.Fatalf("bad account: %+v", w)
			}
			if _, ok := w.Settings["permissions"].(map[string]any); !ok {
				t.Fatalf("nested settings must be map[string]any, got %T", w.Settings["permissions"])
			}
		}},
		{name: "unknown key", content: ptr("bogus: 1\n"), wantErr: true},
		{name: "bad yaml", content: ptr("accounts: [\n"), wantErr: true},
	}
	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(dir, "g", strconv.Itoa(i), "config.yaml")
			if tc.content != nil {
				writeFile(t, p, *tc.content)
			}
			g, err := LoadGlobal(p)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err=%v wantErr=%v", err, tc.wantErr)
			}
			if err == nil {
				tc.check(t, g)
			}
		})
	}
}

func ptr(s string) *string { return &s }

func TestSaveRoundTripAndModes(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "sub", "dir", "config.yaml")
	g := &Global{
		ClaudeBin: "/bin/claude",
		Accounts: map[string]Account{
			"work": {Dir: "~/w", Env: map[string]string{"K": "v"}, Settings: map[string]any{"a": map[string]any{"b": 1}}, Exclude: Exclude{Skills: []string{"x"}}},
		},
	}
	if err := g.Save(p); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("file mode %v, want 0600", fi.Mode().Perm())
	}
	di, err := os.Stat(filepath.Dir(p))
	if err != nil {
		t.Fatal(err)
	}
	if di.Mode().Perm() != 0o700 {
		t.Errorf("dir mode %v, want 0700", di.Mode().Perm())
	}
	got, err := LoadGlobal(p)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, g) {
		t.Fatalf("round trip mismatch:\n got %+v\nwant %+v", got, g)
	}
	entries, _ := os.ReadDir(filepath.Dir(p))
	if len(entries) != 1 {
		t.Errorf("temp file left behind: %v", entries)
	}
}

func TestSaveOverwriteKeepsMode(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.yaml")
	writeFile(t, p, "main: x\n")
	if err := os.Chmod(p, 0o644); err != nil { //nolint:gosec // loose mode is the scenario under test
		t.Fatal(err)
	}
	if err := (&Global{Main: "y"}).Save(p); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(p)
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", fi.Mode().Perm())
	}
}

func TestDirs(t *testing.T) {
	t.Setenv("HOME", "/home/u")
	tests := []struct {
		name     string
		g        Global
		acct     string
		wantMain string
		wantDir  string
	}{
		{"defaults", Global{Accounts: map[string]Account{"w": {}}}, "w", "/home/u/.claude", "/home/u/.claude-w"},
		{"custom", Global{Main: "~/m", Accounts: map[string]Account{"w": {Dir: "~/x/w"}}}, "w", "/home/u/m", "/home/u/x/w"},
		{"unregistered uses default dir", Global{}, "zz", "/home/u/.claude", "/home/u/.claude-zz"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, err := tc.g.MainDir()
			if err != nil || m != tc.wantMain {
				t.Errorf("MainDir = %q, %v; want %q", m, err, tc.wantMain)
			}
			d, err := tc.g.AccountDir(tc.acct)
			if err != nil || d != tc.wantDir {
				t.Errorf("AccountDir = %q, %v; want %q", d, err, tc.wantDir)
			}
		})
	}
}

func TestLoadRC(t *testing.T) {
	tests := []struct {
		want    *RC
		name    string
		content string
		wantErr string
	}{
		{name: "minimal", content: "account: work\n", want: &RC{Account: "work"}},
		{name: "full", content: "account: work\nenv:\n  A: b\nexclude:\n  skills: [s]\nsettings:\n  x:\n    y: 1\n", want: &RC{
			Account: "work", Env: map[string]string{"A": "b"}, Exclude: Exclude{Skills: []string{"s"}},
			Settings: map[string]any{"x": map[string]any{"y": 1}},
		}},
		{name: "unknown key", content: "account: work\nbogus: 1\n", wantErr: "bogus"},
		{name: "empty account", content: "account: \"\"\n", wantErr: "account"},
		{name: "missing account", content: "env:\n  A: b\n", wantErr: "account"},
		{name: "empty file", content: "", wantErr: "account"},
		{name: "bad yaml", content: "account: [\n", wantErr: "parse"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), RCName)
			writeFile(t, p, tc.content)
			got, err := LoadRC(p)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err=%v, want containing %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
	t.Run("missing file", func(t *testing.T) {
		if _, err := LoadRC(filepath.Join(t.TempDir(), "nope")); err == nil {
			t.Fatal("want error")
		}
	})
}

func TestSettingsNormalizedDeep(t *testing.T) {
	p := filepath.Join(t.TempDir(), RCName)
	writeFile(t, p, "account: w\nsettings:\n  a:\n    b:\n      c: 1\n  l:\n    - m: 1\n")
	rc, err := LoadRC(p)
	if err != nil {
		t.Fatal(err)
	}
	a := rc.Settings["a"].(map[string]any)
	if _, ok := a["b"].(map[string]any); !ok {
		t.Fatalf("a.b is %T", a["b"])
	}
	if _, ok := rc.Settings["l"].([]any)[0].(map[string]any); !ok {
		t.Fatalf("list element is %T", rc.Settings["l"].([]any)[0])
	}
}

func TestNormalizeMapAnyKeys(t *testing.T) {
	in := map[string]any{"a": map[any]any{"b": map[any]any{1: "x"}}, "l": []any{map[any]any{"k": "v"}}}
	got := normalize(in)
	want := map[string]any{"a": map[string]any{"b": map[string]any{"1": "x"}}, "l": []any{map[string]any{"k": "v"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestFindRC(t *testing.T) {
	root := t.TempDir()
	a := filepath.Join(root, "a")
	ab := filepath.Join(a, "b")
	abc := filepath.Join(ab, "c")
	other := filepath.Join(root, "other")
	for _, d := range []string{abc, other} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(a, RCName), "account: outer\n")
	writeFile(t, filepath.Join(ab, RCName), "account: inner\n")
	// a directory named .clauderc must not count
	if err := os.MkdirAll(filepath.Join(other, RCName), 0o700); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name      string
		start     string
		want      string
		wantFound bool
	}{
		{"same dir", ab, filepath.Join(ab, RCName), true},
		{"nested nearest wins", abc, filepath.Join(ab, RCName), true},
		{"parent only", a, filepath.Join(a, RCName), true},
		{"dir named rc ignored", other, "", false},
		{"not found", root, "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, found, err := FindRC(tc.start)
			if err != nil {
				t.Fatal(err)
			}
			if found != tc.wantFound || got != tc.want {
				t.Fatalf("got (%q,%v), want (%q,%v)", got, found, tc.want, tc.wantFound)
			}
		})
	}
	t.Run("relative start", func(t *testing.T) {
		t.Chdir(abc)
		got, found, err := FindRC(".")
		if err != nil || !found {
			t.Fatalf("got (%q,%v,%v)", got, found, err)
		}
		if !filepath.IsAbs(got) {
			t.Errorf("path %q not absolute", got)
		}
	})
}

func resolveFixture() *Global {
	return &Global{
		Accounts: map[string]Account{
			"work": {
				Settings: map[string]any{"perm": map[string]any{"a": 1, "b": 2}, "keep": "x"},
				Env:      map[string]string{"A": "acct", "B": "acct"},
				Exclude:  Exclude{Skills: []string{"s1", "s2"}, Rules: []string{"r"}},
			},
			"custom": {Dir: "~/elsewhere"},
		},
	}
}

func TestResolveErrors(t *testing.T) {
	t.Setenv("HOME", "/home/u")
	g := resolveFixture()
	t.Run("default returns nil", func(t *testing.T) {
		e, err := Resolve(g, &RC{Account: DefaultAccount})
		if e != nil || err != nil {
			t.Fatalf("got %+v, %v", e, err)
		}
	})
	t.Run("unknown account", func(t *testing.T) {
		t.Setenv("CLAUDE_SWITCHER_CONFIG", "/cfg/path.yaml")
		_, err := Resolve(g, &RC{Account: "nope"})
		if err == nil || !strings.Contains(err.Error(), `"nope"`) || !strings.Contains(err.Error(), "/cfg/path.yaml") {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("empty account", func(t *testing.T) {
		if _, err := Resolve(g, &RC{}); err == nil {
			t.Fatal("want error")
		}
	})
}

func TestResolveMerge(t *testing.T) {
	t.Setenv("HOME", "/home/u")
	g := resolveFixture()
	t.Run("merge", func(t *testing.T) {
		rc := &RC{
			Account:  "work",
			Settings: map[string]any{"perm": map[string]any{"b": 3, "c": 4}},
			Env:      map[string]string{"B": "rc", "C": "rc"},
			Exclude:  Exclude{Skills: []string{"s2", "s3", "s3"}, Agents: []string{"ag"}},
		}
		e, err := Resolve(g, rc)
		if err != nil {
			t.Fatal(err)
		}
		if e.Name != "work" || e.Dir != "/home/u/.claude-work" || e.Main != "/home/u/.claude" {
			t.Errorf("bad paths: %+v", e)
		}
		wantSettings := map[string]any{"perm": map[string]any{"a": 1, "b": 3, "c": 4}, "keep": "x"}
		if !reflect.DeepEqual(e.Settings, wantSettings) {
			t.Errorf("settings %v, want %v", e.Settings, wantSettings)
		}
		wantEnv := map[string]string{"A": "acct", "B": "rc", "C": "rc"}
		if !reflect.DeepEqual(e.Env, wantEnv) {
			t.Errorf("env %v, want %v", e.Env, wantEnv)
		}
		wantEx := Exclude{Skills: []string{"s1", "s2", "s3"}, Rules: []string{"r"}, Agents: []string{"ag"}}
		if !reflect.DeepEqual(e.Exclude, wantEx) {
			t.Errorf("exclude %+v, want %+v", e.Exclude, wantEx)
		}
		// inputs must not be mutated
		if g.Accounts["work"].Settings["perm"].(map[string]any)["c"] != nil {
			t.Error("account settings mutated")
		}
		if len(g.Accounts["work"].Exclude.Skills) != 2 {
			t.Error("account exclude mutated")
		}
	})
	t.Run("custom dir and nil maps", func(t *testing.T) {
		e, err := Resolve(g, &RC{Account: "custom"})
		if err != nil {
			t.Fatal(err)
		}
		if e.Dir != "/home/u/elsewhere" {
			t.Errorf("dir %q", e.Dir)
		}
		if e.Env == nil {
			t.Error("Env must be non-nil")
		}
	})
	t.Run("relative dir made absolute", func(t *testing.T) {
		g2 := &Global{Accounts: map[string]Account{"r": {Dir: "rel/dir"}}}
		e, err := Resolve(g2, &RC{Account: "r"})
		if err != nil {
			t.Fatal(err)
		}
		if !filepath.IsAbs(e.Dir) {
			t.Errorf("dir %q not absolute", e.Dir)
		}
	})
}

func TestMatchPath(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	work := filepath.Join(home, "work")
	for _, d := range []string{"work/acme/app", "work/globex/api/sub", "work/acme/special/x", "private/p"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(home, "via-link")
	if err := os.Symlink(filepath.Join(work, "globex"), link); err != nil {
		t.Fatal(err)
	}
	g := &Global{Accounts: map[string]Account{
		"biz-a":   {Paths: []string{"~/work/acme"}},
		"biz-b":   {Paths: []string{filepath.Join(work, "globex"), "~/missing/later"}},
		"special": {Paths: []string{"~/work/acme/special"}},
	}}
	tests := []struct {
		name, dir, account, rule string
		found                    bool
	}{
		{"rule folder itself", filepath.Join(work, "acme"), "biz-a", filepath.Join(work, "acme"), true},
		{"deep subfolder", filepath.Join(work, "acme/app"), "biz-a", filepath.Join(work, "acme"), true},
		{"most specific rule wins", filepath.Join(work, "acme/special/x"), "special", filepath.Join(work, "acme/special"), true},
		{"absolute rule", filepath.Join(work, "globex/api/sub"), "biz-b", filepath.Join(work, "globex"), true},
		{"cwd through symlink", filepath.Join(link, "api"), "biz-b", filepath.Join(work, "globex"), true},
		{"no rule", filepath.Join(home, "private/p"), "", "", false},
		{"sibling with shared prefix", filepath.Join(home, "work"), "", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, found, err := MatchPath(g, tc.dir)
			if err != nil {
				t.Fatal(err)
			}
			if found != tc.found || m.Account != tc.account || m.Rule != tc.rule {
				t.Errorf("got %+v %v, want {%s %s} %v", m, found, tc.account, tc.rule, tc.found)
			}
		})
	}
}

func TestMatchPathErrors(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	tests := []struct {
		accounts map[string]Account
		name     string
		want     string
	}{
		{
			name: "same folder in two accounts",
			accounts: map[string]Account{
				"a": {Paths: []string{"~/w"}},
				"b": {Paths: []string{"~/w/"}},
			},
			want: "claimed by accounts",
		},
		{name: "relative rule", accounts: map[string]Account{"a": {Paths: []string{"w"}}}, want: "absolute"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := MatchPath(&Global{Accounts: tc.accounts}, filepath.Join(home, "w", "x"))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestMatchPathSameAccountTwice(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	g := &Global{Accounts: map[string]Account{"a": {Paths: []string{"~/w", "~/w"}}}}
	if _, found, err := MatchPath(g, filepath.Join(home, "w")); err != nil || !found {
		t.Fatalf("found=%v err=%v", found, err)
	}
}

func TestLoadGlobalPaths(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.yaml")
	writeFile(t, p, "accounts:\n  a:\n    paths: [\"~/w\", \"/abs\"]\n")
	g, err := LoadGlobal(p)
	if err != nil {
		t.Fatal(err)
	}
	if got := g.Accounts["a"].Paths; !reflect.DeepEqual(got, []string{"~/w", "/abs"}) {
		t.Errorf("paths = %v", got)
	}
}
