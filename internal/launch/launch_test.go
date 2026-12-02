package launch

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeExe(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o755); err != nil { //nolint:gosec // test executable
		t.Fatal(err)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestFindClaudeConfigured(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "myclaude")
	writeExe(t, exe)
	got, err := FindClaude(exe, "/nonexistent/self", "")
	if err != nil || got != exe {
		t.Fatalf("got %q, %v", got, err)
	}

	plain := filepath.Join(dir, "plain")
	writeFile(t, plain, "x")
	if _, err := FindClaude(plain, "", ""); err == nil {
		t.Error("non-executable configured path accepted")
	}
	if _, err := FindClaude(filepath.Join(dir, "missing"), "", ""); err == nil {
		t.Error("missing configured path accepted")
	}
	if _, err := FindClaude(dir, "", ""); err == nil {
		t.Error("directory accepted as configured path")
	}
}

func TestFindClaudePathSkipsSelf(t *testing.T) {
	root := t.TempDir()
	selfDir, realDir := filepath.Join(root, "a"), filepath.Join(root, "b")
	self := filepath.Join(selfDir, "claude")
	real := filepath.Join(realDir, "claude")
	writeExe(t, self)
	writeExe(t, real)
	got, err := FindClaude("", self, strings.Join([]string{selfDir, realDir}, string(os.PathListSeparator)))
	if err != nil || got != real {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestFindClaudeSelfViaSymlink(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "switcher")
	writeExe(t, bin)
	shimDir, realDir := filepath.Join(root, "shim"), filepath.Join(root, "real")
	if err := os.MkdirAll(shimDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(bin, filepath.Join(shimDir, "claude")); err != nil {
		t.Fatal(err)
	}
	// real claude is itself a symlink into a versions dir; must be accepted.
	versioned := filepath.Join(root, "versions", "1.0")
	writeExe(t, versioned)
	if err := os.MkdirAll(realDir, 0o750); err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(realDir, "claude")
	if err := os.Symlink(versioned, real); err != nil {
		t.Fatal(err)
	}
	// self is given as the binary path; the PATH candidate is a symlink to it.
	got, err := FindClaude("", bin, shimDir+string(os.PathListSeparator)+realDir)
	if err != nil || got != real {
		t.Fatalf("got %q, %v", got, err)
	}
	// self given as the symlink path too.
	got, err = FindClaude("", filepath.Join(shimDir, "claude"), shimDir+string(os.PathListSeparator)+realDir)
	if err != nil || got != real {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestFindClaudeNoCandidate(t *testing.T) {
	root := t.TempDir()
	self := filepath.Join(root, "a", "claude")
	writeExe(t, self)
	if _, err := FindClaude("", self, filepath.Dir(self)); err == nil {
		t.Error("only self on PATH must error")
	}
	if _, err := FindClaude("", self, ""); err == nil {
		t.Error("empty PATH must error")
	}
}

func TestFindClaudeEmptyPathEntries(t *testing.T) {
	root := t.TempDir()
	self := filepath.Join(root, "a", "claude")
	writeExe(t, self)
	t.Chdir(filepath.Dir(self)) // an empty entry would resolve to cwd and find self-named file
	real := filepath.Join(root, "b", "claude")
	writeExe(t, real)
	sep := string(os.PathListSeparator)
	got, err := FindClaude("", filepath.Join(root, "other"), sep+sep+filepath.Dir(real))
	if err == nil && got != real {
		t.Fatalf("empty entry used: %q", got)
	}
}

func TestMergedSettings(t *testing.T) {
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "settings.json")

	t.Run("main missing", func(t *testing.T) {
		got, err := MergedSettings(filepath.Join(dir, "nope.json"), map[string]any{"a": 1})
		if err != nil || !reflect.DeepEqual(got, map[string]any{"a": 1}) {
			t.Fatalf("got %v, %v", got, err)
		}
	})

	writeFile(t, mainPath, `{"enabledPlugins":{"x":true,"y":true},"model":"opus","other":1}`)

	t.Run("map merge scalar override absent key", func(t *testing.T) {
		got, err := MergedSettings(mainPath, map[string]any{
			"enabledPlugins": map[string]any{"y": false, "z": true},
			"model":          "sonnet",
		})
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]any{
			"enabledPlugins": map[string]any{"x": true, "y": false, "z": true},
			"model":          "sonnet",
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v want %v", got, want)
		}
		if _, ok := got["other"]; ok {
			t.Error("key absent from overlay was copied")
		}
	})

	t.Run("map over scalar and no mutation", func(t *testing.T) {
		got, err := MergedSettings(mainPath, map[string]any{"model": map[string]any{"a": 1}})
		if err != nil || !reflect.DeepEqual(got["model"], map[string]any{"a": 1}) {
			t.Fatalf("got %v, %v", got, err)
		}
	})

	t.Run("invalid main", func(t *testing.T) {
		bad := filepath.Join(dir, "bad.json")
		writeFile(t, bad, `{`)
		if _, err := MergedSettings(bad, map[string]any{"a": 1}); err == nil {
			t.Fatal("expected error")
		}
	})
}

func TestExtractUserSettings(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "s.json")
	writeFile(t, f, `{"a":1}`)
	want := map[string]any{"a": float64(1)}

	tests := []struct {
		wantUser map[string]any
		name     string
		args     []string
		wantRest []string
		wantErr  bool
	}{
		{want, "separate file", []string{"-p", "--settings", f, "hi"}, []string{"-p", "hi"}, false},
		{want, "equals file", []string{"--settings=" + f, "hi"}, []string{"hi"}, false},
		{want, "inline", []string{"--settings", `{"a":1}`, "x"}, []string{"x"}, false},
		{want, "inline equals", []string{`--settings={"a":1}`}, []string{}, false},
		{nil, "after lone --", []string{"--", "--settings", f}, []string{"--", "--settings", f}, false},
		{nil, "missing value", []string{"-p", "--settings"}, nil, true},
		{nil, "bad json inline", []string{"--settings", `{bad`}, nil, true},
		{nil, "bad json file", []string{"--settings", writeBad(t, dir)}, nil, true},
		{nil, "missing file", []string{"--settings", filepath.Join(dir, "none.json")}, nil, true},
		{nil, "absent", []string{"-p", "hi"}, []string{"-p", "hi"}, false},
		{nil, "nil args", nil, nil, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rest, user, err := ExtractUserSettings(tc.args)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v", err)
			}
			if tc.wantErr {
				return
			}
			if len(rest) != len(tc.wantRest) || (len(rest) > 0 && !reflect.DeepEqual(rest, tc.wantRest)) {
				t.Errorf("rest = %v want %v", rest, tc.wantRest)
			}
			if !reflect.DeepEqual(user, tc.wantUser) {
				t.Errorf("user = %v want %v", user, tc.wantUser)
			}
		})
	}
}

func TestExtractUserSettingsDoesNotMutateInput(t *testing.T) {
	args := []string{"--settings", `{"a":1}`, "x"}
	orig := append([]string(nil), args...)
	if _, _, err := ExtractUserSettings(args); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(args, orig) {
		t.Errorf("input mutated: %v", args)
	}
}

func writeBad(t *testing.T, dir string) string {
	t.Helper()
	p := filepath.Join(dir, "bad.json")
	writeFile(t, p, `not json`)
	return p
}

func TestWriteOverlay(t *testing.T) {
	p := filepath.Join(t.TempDir(), ".switcher-settings.json")
	for i := 0; i < 2; i++ { // second write replaces the first
		if err := WriteOverlay(p, map[string]any{"a": i}); err != nil {
			t.Fatal(err)
		}
	}
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", st.Mode().Perm())
	}
	data, err := os.ReadFile(p) //nolint:gosec // test temp path
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil || got["a"] != float64(1) {
		t.Errorf("got %v, %v", got, err)
	}
	entries, _ := os.ReadDir(filepath.Dir(p))
	if len(entries) != 1 {
		t.Errorf("temp file left behind: %v", entries)
	}
}

func TestWriteOverlayBadDir(t *testing.T) {
	if err := WriteOverlay(filepath.Join(t.TempDir(), "no", "such", "f.json"), map[string]any{}); err == nil {
		t.Fatal("expected error")
	}
}

func TestBuildArgs(t *testing.T) {
	if got := BuildArgs([]string{"-p", "x"}, ""); !reflect.DeepEqual(got, []string{"-p", "x"}) {
		t.Errorf("empty overlay: %v", got)
	}
	if got := BuildArgs([]string{"-p"}, "/o.json"); !reflect.DeepEqual(got, []string{"--settings", "/o.json", "-p"}) {
		t.Errorf("got %v", got)
	}
	if got := BuildArgs(nil, "/o.json"); !reflect.DeepEqual(got, []string{"--settings", "/o.json"}) {
		t.Errorf("got %v", got)
	}
}

func TestBuildEnv(t *testing.T) {
	base := []string{"A=1", "CLAUDE_CONFIG_DIR=/old", "FOO=old", "B=2", "FOO=dup"}
	got := BuildEnv(base, "/new", map[string]string{"FOO": "new"})
	count := map[string]int{}
	vals := map[string]string{}
	for _, kv := range got {
		k, v, _ := strings.Cut(kv, "=")
		count[k]++
		vals[k] = v
	}
	for _, k := range []string{"A", "B", "FOO", "CLAUDE_CONFIG_DIR"} {
		if count[k] != 1 {
			t.Errorf("%s appears %d times in %v", k, count[k], got)
		}
	}
	if vals["CLAUDE_CONFIG_DIR"] != "/new" || vals["FOO"] != "new" || vals["A"] != "1" || vals["B"] != "2" {
		t.Errorf("values: %v", vals)
	}
	if len(base) != 5 || base[1] != "CLAUDE_CONFIG_DIR=/old" {
		t.Error("base mutated")
	}
}

func TestBuildEnvExtraCannotOverrideConfigDir(t *testing.T) {
	got := BuildEnv(nil, "/new", map[string]string{"CLAUDE_CONFIG_DIR": "/evil"})
	n := 0
	for _, kv := range got {
		if strings.HasPrefix(kv, "CLAUDE_CONFIG_DIR=") {
			n++
			if kv != "CLAUDE_CONFIG_DIR=/new" {
				t.Errorf("got %s", kv)
			}
		}
	}
	if n != 1 {
		t.Errorf("count %d", n)
	}
}
