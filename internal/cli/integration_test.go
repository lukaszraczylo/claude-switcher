package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukaszraczylo/claude-switcher/internal/config"
)

func isSymlinkTo(t *testing.T, link, target string) bool {
	t.Helper()
	got, err := os.Readlink(link)
	return err == nil && got == target
}

// buildFixture creates the main tree, two accounts and nested rc dirs; it returns the strict and open rc dirs.
func buildFixture(t *testing.T, h *harness) (strictDir, openDir string) {
	t.Helper()
	m := h.mainDir
	write(t, filepath.Join(m, "settings.json"), `{"enabledPlugins":{"main@x":true},"model":"opus"}`)
	write(t, filepath.Join(m, "skills", "keep-a", "SKILL.md"), "a")
	write(t, filepath.Join(m, "skills", "drop-b", "SKILL.md"), "b")
	write(t, filepath.Join(m, "rules", "keep.md"), "keep")
	write(t, filepath.Join(m, "rules", "legacy-x.md"), "zd")
	write(t, filepath.Join(m, "history.jsonl"), "{}\n")
	mkdir(t, filepath.Join(m, "projects"))
	write(t, filepath.Join(m, ".claude.json"), "{}") // account-scoped: must not be linked
	write(t, filepath.Join(m, "CLAUDE.md"), "main memory")

	h.setAccounts(t, map[string]config.Account{
		"strict": {
			Exclude:  config.Exclude{Skills: []string{"drop-*"}, Rules: []string{"legacy-*"}},
			Settings: map[string]any{"enabledPlugins": map[string]any{"acct@x": true}},
			Env:      map[string]string{"ACCT_ENV": "strict"},
		},
		"open": {},
	})
	// a real file the account already owns where main has a file: must stay untouched
	write(t, filepath.Join(h.acctDir("strict"), "CLAUDE.md"), "own memory")

	strictDir = filepath.Join(h.home, "proj")
	openDir = filepath.Join(strictDir, "open-sub")
	h.trustRC(t, h.writeRC(t, strictDir, "account: strict\nenv:\n  RC_ENV: from-rc\n"))
	h.trustRC(t, h.writeRC(t, openDir, "account: open\n"))
	return strictDir, openDir
}

func assertEnv(t *testing.T, env []string, want map[string]string) {
	t.Helper()
	for k, w := range want {
		if got, _ := envValue(env, k); got != w {
			t.Errorf("env %s = %q, want %q", k, got, w)
		}
	}
}

func assertLayout(t *testing.T, mainDir, dir string) {
	t.Helper()
	linked := []string{"settings.json", "history.jsonl", "projects", filepath.Join("skills", "keep-a"), filepath.Join("rules", "keep.md")}
	for _, rel := range linked {
		if !isSymlinkTo(t, filepath.Join(dir, rel), filepath.Join(mainDir, rel)) {
			t.Errorf("%s is not a symlink to main", rel)
		}
	}
	for _, rel := range []string{filepath.Join("skills", "drop-b"), filepath.Join("rules", "legacy-x.md"), ".claude.json"} {
		if _, err := os.Lstat(filepath.Join(dir, rel)); err == nil {
			t.Errorf("%s must be absent from the account dir", rel)
		}
	}
	for _, farm := range []string{"skills", "rules"} {
		if st, err := os.Lstat(filepath.Join(dir, farm)); err != nil || !st.IsDir() {
			t.Errorf("%s must be a real directory, got %v %v", farm, st, err)
		}
	}
}

func assertOverlay(t *testing.T, overlay string) {
	t.Helper()
	ov := readJSON(t, overlay)
	plugins, _ := ov["enabledPlugins"].(map[string]any)
	if len(plugins) != 2 || plugins["main@x"] != true || plugins["acct@x"] != true {
		t.Errorf("enabledPlugins = %v, want main and account merged", plugins)
	}
	if _, ok := ov["model"]; ok {
		t.Error("overlay copied a key the account did not set")
	}
}

func assertConflictKept(t *testing.T, h *harness, dir string) {
	t.Helper()
	p := filepath.Join(dir, "CLAUDE.md")
	if got := read(t, p); got != "own memory" {
		t.Errorf("pre-existing real file changed: %q", got)
	}
	if st, _ := os.Lstat(p); st.Mode()&os.ModeSymlink != 0 {
		t.Error("pre-existing real file replaced by a symlink")
	}
	if warn := "claude-switcher: warning: " + p; !strings.Contains(h.errb.String(), warn) {
		t.Errorf("stderr %q lacks warning %q", h.errb, warn)
	}
}

func TestIntegrationShimEndToEnd(t *testing.T) {
	h := newHarness(t)
	strictDir, openDir := buildFixture(t, h)
	h.cwd = filepath.Join(strictDir, "src", "pkg") // two levels below the strict rc
	mkdir(t, h.cwd)
	if code := h.shim("-p", "hello"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.errb)
	}
	c := h.lastExec(t)
	dir := h.acctDir("strict")
	overlay := filepath.Join(dir, ".switcher-settings.json")
	if c.bin != h.real {
		t.Errorf("bin = %s, want %s", c.bin, h.real)
	}
	assertEqualStrings(t, c.args, []string{"--settings", overlay, "-p", "hello"})
	assertEnv(t, c.env, map[string]string{"CLAUDE_CONFIG_DIR": dir, "ACCT_ENV": "strict", "RC_ENV": "from-rc", "FOO": "bar"})
	assertLayout(t, h.mainDir, dir)
	assertOverlay(t, overlay)
	assertConflictKept(t, h, dir)

	if code := h.shim("-p", "again"); code != 0 { // a second run must behave the same
		t.Fatalf("second run exit %d: %s", code, h.errb)
	}
	h.lastExec(t)
	assertConflictKept(t, h, dir)

	// the nearer rc wins and selects the other account, which keeps everything
	h.cwd = openDir
	if code := h.shim(); code != 0 {
		t.Fatalf("open exit %d: %s", code, h.errb)
	}
	oc := h.lastExec(t)
	openAcct := h.acctDir("open")
	assertEnv(t, oc.env, map[string]string{"CLAUDE_CONFIG_DIR": openAcct})
	if len(oc.args) != 0 {
		t.Errorf("open account has no settings, args = %v", oc.args)
	}
	for _, rel := range []string{filepath.Join("skills", "drop-b"), filepath.Join("rules", "legacy-x.md"), "CLAUDE.md"} {
		if !isSymlinkTo(t, filepath.Join(openAcct, rel), filepath.Join(h.mainDir, rel)) {
			t.Errorf("open account: %s is not linked", rel)
		}
	}
}
