package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukaszraczylo/claude-switcher/internal/config"
)

func (h *harness) trustRC(t *testing.T, rc string) {
	t.Helper()
	h.mustRun(t, "allow", rc)
}

func readJSON(t *testing.T, p string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(read(t, p)), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestShimPassthroughConfigDirPreset(t *testing.T) {
	h := newHarness(t)
	h.writeRC(t, h.cwd, "account: nobody\n") // untrusted and unknown: must not matter
	h.environ = append(h.environ, "CLAUDE_CONFIG_DIR=/preset")
	if code := h.shim("-p", "hi"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.errb)
	}
	c := h.lastExec(t)
	if c.bin != h.real {
		t.Errorf("bin = %s, want %s", c.bin, h.real)
	}
	assertEqualStrings(t, c.args, []string{"-p", "hi"})
	assertEqualStrings(t, c.env, h.environ)
}

func TestShimDisable(t *testing.T) {
	h := newHarness(t)
	h.writeRC(t, h.cwd, "account: nobody\n")
	h.environ = append(h.environ, "CLAUDE_SWITCHER_DISABLE=1")
	if code := h.shim("x"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.errb)
	}
	assertEqualStrings(t, h.lastExec(t).args, []string{"x"})
}

func TestShimDisableOtherValueDoesNotDisable(t *testing.T) {
	h := newHarness(t)
	h.writeRC(t, h.cwd, "account: nobody\n")
	h.environ = append(h.environ, "CLAUDE_SWITCHER_DISABLE=0")
	if code := h.shim(); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
}

func TestShimNoRC(t *testing.T) {
	h := newHarness(t)
	if code := h.shim("a", "b"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.errb)
	}
	c := h.lastExec(t)
	assertEqualStrings(t, c.args, []string{"a", "b"})
	if _, ok := envValue(c.env, "CLAUDE_CONFIG_DIR"); ok {
		t.Error("CLAUDE_CONFIG_DIR set without rc")
	}
}

func TestShimUntrustedRC(t *testing.T) {
	h := newHarness(t)
	h.setAccounts(t, map[string]config.Account{"work": {}})
	rc := h.writeRC(t, h.cwd, "account: work\n")
	if code := h.shim(); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if len(h.execs) != 0 {
		t.Error("exec ran for an untrusted rc")
	}
	assertContains(t, h.errb.String(), "claude-switcher: "+rc+" is not allowed")
	assertContains(t, h.errb.String(), "then run: claude-switcher allow "+rc)
}

func TestShimChangedRC(t *testing.T) {
	h := newHarness(t)
	h.setAccounts(t, map[string]config.Account{"work": {}})
	rc := h.writeRC(t, h.cwd, "account: work\n")
	h.trustRC(t, rc)
	write(t, rc, "account: work\nenv:\n  A: b\n")
	if code := h.shim(); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	assertContains(t, h.errb.String(), "changed since it was allowed")
}

func TestShimDefaultAccount(t *testing.T) {
	h := newHarness(t)
	rc := h.writeRC(t, h.cwd, "account: default\n")
	h.trustRC(t, rc)
	if code := h.shim("q"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.errb)
	}
	c := h.lastExec(t)
	assertEqualStrings(t, c.args, []string{"q"})
	if _, ok := envValue(c.env, "CLAUDE_CONFIG_DIR"); ok {
		t.Error("CLAUDE_CONFIG_DIR set for default account")
	}
}

func TestShimUnknownAccountNoFallback(t *testing.T) {
	h := newHarness(t)
	rc := h.writeRC(t, h.cwd, "account: ghost\n")
	h.trustRC(t, rc)
	if code := h.shim(); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if len(h.execs) != 0 {
		t.Error("shim fell back to another account")
	}
	assertContains(t, h.errb.String(), `unknown account "ghost"`)
}

func TestShimInvalidRC(t *testing.T) {
	h := newHarness(t)
	rc := h.writeRC(t, h.cwd, "account: work\nbogus: 1\n")
	h.trustRC(t, rc)
	if code := h.shim(); code != 1 || len(h.execs) != 0 {
		t.Fatalf("exit %d, execs %d", code, len(h.execs))
	}
}

func TestShimSuccessWithSettingsAndEnv(t *testing.T) {
	h := newHarness(t)
	write(t, filepath.Join(h.mainDir, "settings.json"), `{"enabledPlugins":{"a@m":true},"theme":"dark"}`)
	h.setAccounts(t, map[string]config.Account{"work": {
		Settings: map[string]any{"enabledPlugins": map[string]any{"b@m": false}},
		Env:      map[string]string{"ANTHROPIC_FOO": "acct", "SHARED": "acct"},
	}})
	rc := h.writeRC(t, h.cwd, "account: work\nenv:\n  SHARED: rc\n")
	h.trustRC(t, rc)
	if code := h.shim("-p", "hi"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.errb)
	}
	c := h.lastExec(t)
	dir := h.acctDir("work")
	overlay := filepath.Join(dir, ".switcher-settings.json")
	assertEqualStrings(t, c.args, []string{"--settings", overlay, "-p", "hi"})
	if v, _ := envValue(c.env, "CLAUDE_CONFIG_DIR"); v != dir {
		t.Errorf("CLAUDE_CONFIG_DIR = %q, want %q", v, dir)
	}
	if v, _ := envValue(c.env, "ANTHROPIC_FOO"); v != "acct" {
		t.Errorf("ANTHROPIC_FOO = %q", v)
	}
	if v, _ := envValue(c.env, "SHARED"); v != "rc" {
		t.Errorf("SHARED = %q, rc must win", v)
	}
	if v, _ := envValue(c.env, "FOO"); v != "bar" {
		t.Errorf("base env lost: FOO = %q", v)
	}
	got := readJSON(t, overlay)
	plugins, _ := got["enabledPlugins"].(map[string]any)
	if plugins["a@m"] != true || plugins["b@m"] != false {
		t.Errorf("enabledPlugins = %v, want main merged with overlay", plugins)
	}
	if _, ok := got["theme"]; ok {
		t.Error("overlay must not copy keys main already provides")
	}
	if link, err := os.Readlink(filepath.Join(dir, "settings.json")); err != nil || link != filepath.Join(h.mainDir, "settings.json") {
		t.Errorf("settings.json link = %q, %v", link, err)
	}
}

func TestShimNoSettingsNoOverlay(t *testing.T) {
	h := newHarness(t)
	h.setAccounts(t, map[string]config.Account{"work": {}})
	rc := h.writeRC(t, h.cwd, "account: work\n")
	h.trustRC(t, rc)
	if code := h.shim("-p", "hi"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.errb)
	}
	c := h.lastExec(t)
	assertEqualStrings(t, c.args, []string{"-p", "hi"})
	if _, err := os.Lstat(filepath.Join(h.acctDir("work"), ".switcher-settings.json")); !os.IsNotExist(err) {
		t.Errorf("overlay exists with empty settings: %v", err)
	}
	if v, _ := envValue(c.env, "CLAUDE_CONFIG_DIR"); v != h.acctDir("work") {
		t.Errorf("CLAUDE_CONFIG_DIR = %q", v)
	}
}

func TestShimUserSettingsMergedAndRemoved(t *testing.T) {
	h := newHarness(t)
	h.setAccounts(t, map[string]config.Account{"work": {
		Settings: map[string]any{"model": "opus"},
	}})
	rc := h.writeRC(t, h.cwd, "account: work\n")
	h.trustRC(t, rc)
	if code := h.shim("--settings", `{"model":"haiku","extra":1}`, "-p", "x"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.errb)
	}
	c := h.lastExec(t)
	overlay := filepath.Join(h.acctDir("work"), ".switcher-settings.json")
	assertEqualStrings(t, c.args, []string{"--settings", overlay, "-p", "x"})
	got := readJSON(t, overlay)
	if got["model"] != "haiku" || got["extra"] != float64(1) {
		t.Errorf("overlay = %v, user settings must win", got)
	}
}

func TestShimUserSettingsOnlyCreatesOverlay(t *testing.T) {
	h := newHarness(t)
	h.setAccounts(t, map[string]config.Account{"work": {}})
	rc := h.writeRC(t, h.cwd, "account: work\n")
	h.trustRC(t, rc)
	if code := h.shim("--settings={\"k\":true}"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.errb)
	}
	args := h.lastExec(t).args
	if len(args) != 2 || args[0] != "--settings" || strings.Contains(strings.Join(args, " "), `"k"`) {
		t.Errorf("args = %v", args)
	}
}

func TestShimBadUserSettings(t *testing.T) {
	h := newHarness(t)
	h.setAccounts(t, map[string]config.Account{"work": {}})
	rc := h.writeRC(t, h.cwd, "account: work\n")
	h.trustRC(t, rc)
	if code := h.shim("--settings", "{nope"); code != 1 || len(h.execs) != 0 {
		t.Fatalf("exit %d, execs %d", code, len(h.execs))
	}
}

func TestShimConflictWarnsAndLaunches(t *testing.T) {
	h := newHarness(t)
	write(t, filepath.Join(h.mainDir, "CLAUDE.md"), "main")
	write(t, filepath.Join(h.acctDir("work"), "CLAUDE.md"), "own")
	h.setAccounts(t, map[string]config.Account{"work": {}})
	rc := h.writeRC(t, h.cwd, "account: work\n")
	h.trustRC(t, rc)
	if code := h.shim(); code != 0 {
		t.Fatalf("exit %d: %s", code, h.errb)
	}
	h.lastExec(t)
	assertContains(t, h.errb.String(), "claude-switcher: warning: "+filepath.Join(h.acctDir("work"), "CLAUDE.md"))
	if got := read(t, filepath.Join(h.acctDir("work"), "CLAUDE.md")); got != "own" {
		t.Errorf("real file changed: %q", got)
	}
}

func TestShimRCInParentDir(t *testing.T) {
	h := newHarness(t)
	h.setAccounts(t, map[string]config.Account{"work": {}})
	rc := h.writeRC(t, h.cwd, "account: work\n")
	h.trustRC(t, rc)
	h.cwd = filepath.Join(h.cwd, "a", "b")
	mkdir(t, h.cwd)
	if code := h.shim(); code != 0 {
		t.Fatalf("exit %d: %s", code, h.errb)
	}
	if v, _ := envValue(h.lastExec(t).env, "CLAUDE_CONFIG_DIR"); v != h.acctDir("work") {
		t.Errorf("CLAUDE_CONFIG_DIR = %q", v)
	}
}

func TestShimNoRealClaude(t *testing.T) {
	h := newHarness(t)
	h.environ = []string{"PATH=" + filepath.Join(h.home, "empty")}
	if code := h.shim(); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	assertContains(t, h.errb.String(), "claude-switcher: ")
}

func TestShimConfiguredClaudeBin(t *testing.T) {
	h := newHarness(t)
	other := filepath.Join(h.home, "other", "claude")
	writeExec(t, other, "#!/bin/sh\n")
	g := &config.Global{ClaudeBin: other}
	if err := g.Save(h.cfgPath); err != nil {
		t.Fatal(err)
	}
	if code := h.shim(); code != 0 {
		t.Fatalf("exit %d: %s", code, h.errb)
	}
	if h.lastExec(t).bin != other {
		t.Errorf("bin = %s, want %s", h.lastExec(t).bin, other)
	}
}

func TestShimBrokenConfig(t *testing.T) {
	const broken = "accounts: [not a map\n"
	t.Run("rc present blocks launch", func(t *testing.T) {
		h := newHarness(t)
		write(t, h.cfgPath, broken)
		h.trustRC(t, h.writeRC(t, h.cwd, "account: work\n"))
		if code := h.shim(); code != 1 || len(h.execs) != 0 {
			t.Fatalf("exit %d, execs %d", code, len(h.execs))
		}
	})
	t.Run("no rc still blocks launch", func(t *testing.T) {
		h := newHarness(t)
		write(t, h.cfgPath, broken)
		if code := h.shim("x"); code != 1 || len(h.execs) != 0 {
			t.Fatalf("exit %d, execs %d", code, len(h.execs))
		}
		assertContains(t, h.errb.String(), "CLAUDE_SWITCHER_DISABLE=1")
	})
	t.Run("disable passes through with warning", func(t *testing.T) {
		h := newHarness(t)
		write(t, h.cfgPath, broken)
		h.environ = append(h.environ, "CLAUDE_SWITCHER_DISABLE=1")
		if code := h.shim("x"); code != 0 {
			t.Fatalf("exit %d: %s", code, h.errb)
		}
		assertEqualStrings(t, h.lastExec(t).args, []string{"x"})
		assertContains(t, h.errb.String(), "claude-switcher: warning:")
	})
	t.Run("preset config dir passes through", func(t *testing.T) {
		h := newHarness(t)
		write(t, h.cfgPath, broken)
		h.environ = append(h.environ, "CLAUDE_CONFIG_DIR=/preset")
		if code := h.shim(); code != 0 || len(h.execs) != 1 {
			t.Fatalf("exit %d, execs %d: %s", code, len(h.execs), h.errb)
		}
	})
}

func TestShimExecError(t *testing.T) {
	h := newHarness(t)
	h.execErr = errBoom
	if code := h.shim(); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	assertContains(t, h.errb.String(), "claude-switcher: boom")
}

func TestShimPathRule(t *testing.T) {
	sub := func(h *harness) string { return filepath.Join(h.home, "clients", "acme", "repo") }
	setup := func(t *testing.T) *harness {
		h := newHarness(t)
		h.setAccounts(t, map[string]config.Account{"acme": {Paths: []string{"~/clients/acme"}}})
		mkdir(t, sub(h))
		h.cwd = sub(h)
		return h
	}
	t.Run("rule selects account without allow", func(t *testing.T) {
		h := setup(t)
		if code := h.shim("-p", "hi"); code != 0 {
			t.Fatalf("exit %d: %s", code, h.errb)
		}
		got, _ := envValue(h.lastExec(t).env, "CLAUDE_CONFIG_DIR")
		if got != h.acctDir("acme") {
			t.Errorf("CLAUDE_CONFIG_DIR = %q, want %q", got, h.acctDir("acme"))
		}
	})
	t.Run("deeper rc overrides rule", func(t *testing.T) {
		h := setup(t)
		h.trustRC(t, h.writeRC(t, h.cwd, "account: default\n"))
		if code := h.shim(); code != 0 {
			t.Fatalf("exit %d: %s", code, h.errb)
		}
		if _, ok := envValue(h.lastExec(t).env, "CLAUDE_CONFIG_DIR"); ok {
			t.Error("deeper default rc did not override the rule")
		}
	})
	t.Run("rc in rule folder overrides rule", func(t *testing.T) {
		h := setup(t)
		h.trustRC(t, h.writeRC(t, filepath.Join(h.home, "clients", "acme"), "account: default\n"))
		if code := h.shim(); code != 0 {
			t.Fatalf("exit %d: %s", code, h.errb)
		}
		if _, ok := envValue(h.lastExec(t).env, "CLAUDE_CONFIG_DIR"); ok {
			t.Error("rc in the rule folder did not win")
		}
	})
	t.Run("rule beats rc higher up", func(t *testing.T) {
		h := setup(t)
		h.writeRC(t, h.home, "account: default\n") // untrusted: must not even be checked
		if code := h.shim(); code != 0 {
			t.Fatalf("exit %d: %s", code, h.errb)
		}
		got, _ := envValue(h.lastExec(t).env, "CLAUDE_CONFIG_DIR")
		if got != h.acctDir("acme") {
			t.Errorf("CLAUDE_CONFIG_DIR = %q", got)
		}
	})
	t.Run("ambiguous rule blocks launch", func(t *testing.T) {
		h := setup(t)
		h.setAccounts(t, map[string]config.Account{
			"acme":  {Paths: []string{"~/clients/acme"}},
			"other": {Paths: []string{"~/clients/acme"}},
		})
		if code := h.shim(); code != 1 || len(h.execs) != 0 {
			t.Fatalf("exit %d, execs %d", code, len(h.execs))
		}
		assertContains(t, h.errb.String(), "claimed by accounts")
	})
	t.Run("outside rule is default", func(t *testing.T) {
		h := setup(t)
		h.cwd = filepath.Join(h.home, "work")
		if code := h.shim(); code != 0 {
			t.Fatalf("exit %d: %s", code, h.errb)
		}
		if _, ok := envValue(h.lastExec(t).env, "CLAUDE_CONFIG_DIR"); ok {
			t.Error("CLAUDE_CONFIG_DIR set outside any rule")
		}
	})
}
