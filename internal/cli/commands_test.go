package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lukaszraczylo/claude-switcher/internal/config"
)

func TestRunDispatch(t *testing.T) {
	h := newHarness(t)
	tests := []struct {
		name string
		args []string
		want int
	}{
		{"no args", nil, 2},
		{"unknown command", []string{"frobnicate"}, 2},
		{"help", []string{"help"}, 0},
		{"help extra arg", []string{"help", "x"}, 2},
		{"version", []string{"version"}, 0},
		{"version extra arg", []string{"version", "x"}, 2},
		{"bad flag", []string{"add", "--nope", "x"}, 2},
		{"flag help", []string{"add", "-h"}, 0},
		{"list extra arg", []string{"list", "x"}, 2},
		{"status extra arg", []string{"status", "x"}, 2},
		{"doctor extra arg", []string{"doctor", "x"}, 2},
		{"install extra arg", []string{"install", "x"}, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := h.run(tt.args...); got != tt.want {
				t.Errorf("exit = %d, want %d (stderr %q)", got, tt.want, h.errb)
			}
		})
	}
}

func TestHelpAndVersionOutput(t *testing.T) {
	h := newHarness(t)
	h.mustRun(t, "help")
	for _, c := range commands() {
		assertContains(t, h.out.String(), c.usage)
	}
	h.mustRun(t, "version")
	if got := h.out.String(); got != "claude-switcher 1.2.3\n" {
		t.Errorf("version output = %q", got)
	}
	if h.run() != 2 {
		t.Fatal("no args must exit 2")
	}
	assertContains(t, h.errb.String(), "Usage: claude-switcher")
}

func TestUsageErrorPrintsSynopsis(t *testing.T) {
	h := newHarness(t)
	if h.run("add") != 2 {
		t.Fatal("want exit 2")
	}
	assertContains(t, h.errb.String(), "usage: claude-switcher add <name> [--dir D]")
}

func TestAdd(t *testing.T) {
	h := newHarness(t)
	write(t, filepath.Join(h.mainDir, "settings.json"), "{}")
	h.mustRun(t, "add", "work")
	dir := h.acctDir("work")
	if link, err := os.Readlink(filepath.Join(dir, "settings.json")); err != nil || link != filepath.Join(h.mainDir, "settings.json") {
		t.Errorf("settings.json link = %q, %v", link, err)
	}
	g, err := config.LoadGlobal(h.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := g.Accounts["work"]; !ok {
		t.Errorf("account not saved: %v", g.Accounts)
	}
	out := h.out.String()
	assertContains(t, out, dir)
	assertContains(t, out, "/login")
	assertContains(t, out, ".clauderc")
}

func TestAddFlagAfterNameAndRelativeDir(t *testing.T) {
	h := newHarness(t)
	h.mustRun(t, "add", "work", "--dir", "rel-acct")
	want := filepath.Join(h.cwd, "rel-acct")
	g, err := config.LoadGlobal(h.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if g.Accounts["work"].Dir != want {
		t.Errorf("stored dir = %q, want %q", g.Accounts["work"].Dir, want)
	}
	if !dirExists(want) {
		t.Error("account dir not created")
	}
}

func TestAddKeepsTildeDir(t *testing.T) {
	h := newHarness(t)
	h.mustRun(t, "add", "--dir", "~/acct-x", "work")
	g, _ := config.LoadGlobal(h.cfgPath)
	if g.Accounts["work"].Dir != "~/acct-x" {
		t.Errorf("stored dir = %q", g.Accounts["work"].Dir)
	}
	if !dirExists(filepath.Join(h.home, "acct-x")) {
		t.Error("account dir not created under HOME")
	}
}

func TestAddErrors(t *testing.T) {
	h := newHarness(t)
	if got := h.run("add", "Bad Name"); got != 2 {
		t.Errorf("invalid name exit = %d, want 2", got)
	}
	if got := h.run("add", "default"); got != 2 {
		t.Errorf("reserved name exit = %d, want 2", got)
	}
	if got := h.run("add", "a", "b"); got != 2 {
		t.Errorf("two names exit = %d, want 2", got)
	}
	h.mustRun(t, "add", "work")
	if got := h.run("add", "work"); got != 1 {
		t.Errorf("duplicate exit = %d, want 1", got)
	}
	assertContains(t, h.errb.String(), "already exists")
}

func TestAddReportsConflict(t *testing.T) {
	h := newHarness(t)
	write(t, filepath.Join(h.mainDir, "CLAUDE.md"), "m")
	write(t, filepath.Join(h.acctDir("work"), "CLAUDE.md"), "own")
	h.mustRun(t, "add", "work", "--adopt")
	assertContains(t, h.errb.String(), "warning")
}

func TestAddRefusesNonEmptyDirWithoutAdopt(t *testing.T) {
	h := newHarness(t)
	own := filepath.Join(h.acctDir("work"), "history.jsonl")
	write(t, own, "mine")
	if code := h.run("add", "work"); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	assertContains(t, h.errb.String(), "--adopt")
	if got := read(t, own); got != "mine" {
		t.Errorf("existing file changed: %q", got)
	}
	g, err := config.LoadGlobal(h.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := g.Accounts["work"]; ok {
		t.Error("refused account was registered")
	}
}

func TestAddEmptyExistingDirAllowed(t *testing.T) {
	h := newHarness(t)
	mkdir(t, h.acctDir("work"))
	h.mustRun(t, "add", "work")
}

func TestRemove(t *testing.T) {
	h := newHarness(t)
	h.mustRun(t, "add", "work")
	h.mustRun(t, "remove", "work")
	assertContains(t, h.out.String(), "kept dir "+h.acctDir("work"))
	if !dirExists(h.acctDir("work")) {
		t.Error("remove deleted the account dir")
	}
	g, _ := config.LoadGlobal(h.cfgPath)
	if len(g.Accounts) != 0 {
		t.Errorf("accounts = %v", g.Accounts)
	}
	if got := h.run("remove", "work"); got != 1 {
		t.Errorf("unknown exit = %d, want 1", got)
	}
	if got := h.run("remove"); got != 2 {
		t.Errorf("no name exit = %d, want 2", got)
	}
}

func TestKeychainServiceName(t *testing.T) {
	got, err := keychainService("/tmp/x")
	if err != nil {
		t.Fatal(err)
	}
	if want := "Claude Code-credentials-2e56aa36"; got != want { // sha256("/tmp/x")[:8]
		t.Errorf("service = %q, want %q", got, want)
	}
}

func TestList(t *testing.T) {
	h := newHarness(t)
	h.mustRun(t, "add", "work")
	h.mustRun(t, "add", "personal", "--dir", filepath.Join(h.home, "elsewhere"))
	svc, err := keychainService(h.acctDir("work"))
	if err != nil {
		t.Fatal(err)
	}
	h.keychain[svc] = true
	h.mustRun(t, "list")
	lines := strings.Split(strings.TrimSpace(h.out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("lines = %q", lines)
	}
	if f := strings.Fields(lines[1]); f[0] != "personal" || f[2] != "yes" || f[3] != "no" {
		t.Errorf("personal row = %v", f)
	}
	if f := strings.Fields(lines[2]); f[0] != "work" || f[1] != h.acctDir("work") || f[2] != "yes" || f[3] != "yes" {
		t.Errorf("work row = %v", f)
	}
}

func TestListMissingDirAndProbeError(t *testing.T) {
	h := newHarness(t)
	h.setAccounts(t, map[string]config.Account{"ghost": {}})
	h.app.Keychain = func(string) (bool, error) { return false, errBoom }
	h.mustRun(t, "list")
	f := strings.Fields(strings.Split(strings.TrimSpace(h.out.String()), "\n")[1])
	if f[2] != "no" || f[3] != "unknown" {
		t.Errorf("row = %v", f)
	}
}

func TestStatus(t *testing.T) {
	h := newHarness(t)
	h.mustRun(t, "status")
	out := h.out.String()
	assertContains(t, out, "cwd:         "+h.cwd)
	assertContains(t, out, "rc:          none")
	assertContains(t, out, "account:     default")
	assertContains(t, out, "dir:         "+h.mainDir)
	assertContains(t, out, "real claude: "+h.real)

	h.mustRun(t, "add", "work")
	rc := h.writeRC(t, h.cwd, "account: work\n")
	h.mustRun(t, "status")
	out = h.out.String()
	assertContains(t, out, "rc:          "+rc)
	assertContains(t, out, "trust:       not allowed")
	assertContains(t, out, "account:     work")
	assertContains(t, out, "dir:         "+h.acctDir("work"))

	h.mustRun(t, "allow")
	h.mustRun(t, "status")
	assertContains(t, h.out.String(), "trust:       allowed")
}

func TestStatusDefaultRCAndNoClaude(t *testing.T) {
	h := newHarness(t)
	h.writeRC(t, h.cwd, "account: default\n")
	h.environ = []string{"PATH=" + filepath.Join(h.home, "empty")}
	h.mustRun(t, "status")
	assertContains(t, h.out.String(), "account:     default")
	assertContains(t, h.out.String(), "real claude: not found")
}

func TestStatusBadRC(t *testing.T) {
	h := newHarness(t)
	h.writeRC(t, h.cwd, "account: ghost\n")
	if got := h.run("status"); got != 1 {
		t.Errorf("exit = %d, want 1", got)
	}
}

func TestInit(t *testing.T) {
	h := newHarness(t)
	h.mustRun(t, "add", "work")
	h.mustRun(t, "init", "work")
	rc := filepath.Join(h.cwd, ".clauderc")
	if got := read(t, rc); got != "account: work\n" {
		t.Errorf("rc = %q", got)
	}
	if code := h.shim(); code != 0 {
		t.Fatalf("shim exit %d: %s", code, h.errb)
	}
	if got := h.run("init", "work"); got != 1 {
		t.Errorf("overwrite exit = %d, want 1", got)
	}
	assertContains(t, h.errb.String(), "--force")
	h.mustRun(t, "init", "--force", "default")
	if got := read(t, rc); got != "account: default\n" {
		t.Errorf("rc after force = %q", got)
	}
	if code := h.shim(); code != 0 {
		t.Errorf("forced rc not allowed again: %d %s", code, h.errb)
	}
}

func TestInitErrors(t *testing.T) {
	h := newHarness(t)
	if got := h.run("init", "ghost"); got != 1 {
		t.Errorf("unknown account exit = %d, want 1", got)
	}
	if _, err := os.Stat(filepath.Join(h.cwd, ".clauderc")); err == nil {
		t.Error("rc written for unknown account")
	}
	if got := h.run("init"); got != 2 {
		t.Errorf("no name exit = %d, want 2", got)
	}
}

func TestAllowDeny(t *testing.T) {
	h := newHarness(t)
	h.mustRun(t, "add", "work")
	rc := h.writeRC(t, h.cwd, "account: work\n")
	sub := filepath.Join(h.cwd, "sub")
	mkdir(t, sub)
	h.cwd = sub // nearest rc comes from the parent
	h.mustRun(t, "allow")
	assertContains(t, h.out.String(), "allowed "+rc)
	if code := h.shim(); code != 0 {
		t.Fatalf("shim after allow: %d %s", code, h.errb)
	}
	h.mustRun(t, "deny")
	assertContains(t, h.out.String(), "denied "+rc)
	if code := h.shim(); code != 1 {
		t.Errorf("shim after deny exit = %d, want 1", code)
	}
	h.mustRun(t, "allow", filepath.Dir(rc)) // a dir argument means its .clauderc
	if code := h.shim(); code != 0 {
		t.Errorf("shim after allow dir: %d %s", code, h.errb)
	}
	h.mustRun(t, "deny", rc)
	if code := h.shim(); code != 1 {
		t.Errorf("shim after deny file exit = %d", code)
	}
}

func TestAllowErrors(t *testing.T) {
	h := newHarness(t)
	if got := h.run("allow"); got != 1 {
		t.Errorf("no rc exit = %d, want 1", got)
	}
	assertContains(t, h.errb.String(), "no .clauderc")
	if got := h.run("deny", "a", "b"); got != 2 {
		t.Errorf("two paths exit = %d, want 2", got)
	}
	if got := h.run("allow", filepath.Join(h.home, "missing", ".clauderc")); got != 1 {
		t.Errorf("missing file exit = %d, want 1", got)
	}
}

func TestSync(t *testing.T) {
	h := newHarness(t)
	h.mustRun(t, "add", "work")
	write(t, filepath.Join(h.mainDir, "new.json"), "{}")
	h.mustRun(t, "sync", "--dry-run", "work")
	assertContains(t, h.out.String(), "work: 1 linked")
	assertContains(t, h.out.String(), "would link new.json")
	if _, err := os.Lstat(filepath.Join(h.acctDir("work"), "new.json")); err == nil {
		t.Error("dry run changed the disk")
	}
	h.mustRun(t, "sync", "work")
	if _, err := os.Readlink(filepath.Join(h.acctDir("work"), "new.json")); err != nil {
		t.Errorf("not linked: %v", err)
	}
	h.mustRun(t, "sync", "work")
	assertContains(t, h.out.String(), "0 linked, 0 removed")
}

func TestSyncUsesAccountExclude(t *testing.T) {
	h := newHarness(t)
	write(t, filepath.Join(h.mainDir, "skills", "keep", "SKILL.md"), "k")
	write(t, filepath.Join(h.mainDir, "skills", "drop-x", "SKILL.md"), "d")
	h.setAccounts(t, map[string]config.Account{"work": {Exclude: config.Exclude{Skills: []string{"drop-*"}}}})
	h.mustRun(t, "sync", "work")
	if _, err := os.Lstat(filepath.Join(h.acctDir("work"), "skills", "keep")); err != nil {
		t.Errorf("keep not linked: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(h.acctDir("work"), "skills", "drop-x")); err == nil {
		t.Error("excluded skill linked")
	}
}

func TestSyncAll(t *testing.T) {
	h := newHarness(t)
	h.mustRun(t, "add", "b")
	h.mustRun(t, "add", "a")
	write(t, filepath.Join(h.mainDir, "x.json"), "{}")
	h.mustRun(t, "sync", "--all")
	out := h.out.String()
	if ia, ib := strings.Index(out, "a: 1 linked"), strings.Index(out, "b: 1 linked"); ia < 0 || ia > ib {
		t.Errorf("output = %q", out)
	}
}

func TestSyncUsageAndErrors(t *testing.T) {
	h := newHarness(t)
	for _, args := range [][]string{{"sync"}, {"sync", "a", "b"}, {"sync", "a", "--all"}} {
		if got := h.run(args...); got != 2 {
			t.Errorf("%v exit = %d, want 2", args, got)
		}
	}
	if got := h.run("sync", "ghost"); got != 1 {
		t.Errorf("unknown exit = %d, want 1", got)
	}
}

func TestSyncConflictWarns(t *testing.T) {
	h := newHarness(t)
	h.mustRun(t, "add", "work")
	write(t, filepath.Join(h.mainDir, "CLAUDE.md"), "m")
	write(t, filepath.Join(h.acctDir("work"), "CLAUDE.md"), "own")
	h.mustRun(t, "sync", "work")
	assertContains(t, h.errb.String(), "warning")
	assertContains(t, h.out.String(), "1 conflicts")
}

func TestInstall(t *testing.T) {
	h := newHarness(t)
	bin := filepath.Join(h.home, "shimdir")
	h.mustRun(t, "install", "--bin-dir", bin)
	link := filepath.Join(bin, "claude")
	if got, err := os.Readlink(link); err != nil || got != h.self {
		t.Errorf("link = %q, %v; want %q", got, err, h.self)
	}
	assertContains(t, h.out.String(), `export PATH="`+bin+`:$PATH"`)
	h.mustRun(t, "install", "--bin-dir", bin) // idempotent
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/elsewhere", link); err != nil {
		t.Fatal(err)
	}
	h.mustRun(t, "install", "--bin-dir", bin) // repoints
	if got, _ := os.Readlink(link); got != h.self {
		t.Errorf("not repointed: %q", got)
	}
}

func TestInstallDefaultDirAndRefusal(t *testing.T) {
	h := newHarness(t)
	h.mustRun(t, "install")
	want := filepath.Join(h.home, ".local", "share", "claude-switcher", "bin")
	if _, err := os.Readlink(filepath.Join(want, "claude")); err != nil {
		t.Errorf("default link missing: %v", err)
	}
	bin := filepath.Join(h.home, "other")
	write(t, filepath.Join(bin, "claude"), "real file")
	if got := h.run("install", "--bin-dir", bin); got != 1 {
		t.Errorf("exit = %d, want 1", got)
	}
	if got := read(t, filepath.Join(bin, "claude")); got != "real file" {
		t.Error("install overwrote a real file")
	}
}

func TestDoctor(t *testing.T) {
	h := newHarness(t)
	h.mustRun(t, "add", "work")
	shimDir := filepath.Join(h.home, "shimdir")
	h.mustRun(t, "install", "--bin-dir", shimDir)
	h.environ = []string{"PATH=" + shimDir + ":" + h.pathDir}
	if got := h.run("doctor"); got != 0 {
		t.Fatalf("exit = %d\nout: %s\nerr: %s", got, h.out, h.errb)
	}
	out := h.out.String()
	for _, want := range []string{"config parses", "first claude on PATH is the shim", "real claude: " + h.real, "account work"} {
		assertContains(t, out, want)
	}
	if strings.Contains(out, "FAIL") {
		t.Errorf("unexpected failure: %s", out)
	}
}

func TestDoctorFailures(t *testing.T) {
	h := newHarness(t)
	write(t, filepath.Join(h.mainDir, "CLAUDE.md"), "m")
	write(t, filepath.Join(h.acctDir("work"), "CLAUDE.md"), "own")
	h.setAccounts(t, map[string]config.Account{"work": {}, "gone": {}})
	// the real claude comes first, so the shim is not first on PATH
	if got := h.run("doctor"); got != 1 {
		t.Fatalf("exit = %d, want 1", got)
	}
	out := h.out.String()
	assertContains(t, out, "FAIL first claude on PATH is "+h.real)
	assertContains(t, out, "FAIL account work: 1 conflicts")
	assertContains(t, out, "FAIL account gone: dir")
}

func TestDoctorBrokenConfigAndNoClaude(t *testing.T) {
	h := newHarness(t)
	write(t, h.cfgPath, "accounts: [oops\n")
	h.environ = []string{"PATH=" + filepath.Join(h.home, "empty")}
	if got := h.run("doctor"); got != 1 {
		t.Fatalf("exit = %d, want 1", got)
	}
	assertContains(t, h.out.String(), "FAIL config")
	assertContains(t, h.out.String(), "FAIL no claude on PATH")
}

func TestStatusPathRule(t *testing.T) {
	h := newHarness(t)
	h.setAccounts(t, map[string]config.Account{"acme": {Paths: []string{"~/work"}}})
	h.mustRun(t, "status")
	out := h.out.String()
	assertContains(t, out, "path rule:   "+h.cwd)
	assertContains(t, out, "account:     acme")
	assertContains(t, out, "dir:         "+h.acctDir("acme"))
}

func TestInstallPrefersStablePathEntry(t *testing.T) {
	h := newHarness(t)
	versioned := filepath.Join(h.home, "Caskroom", "claude-switcher", "1.0.0", "claude-switcher")
	writeExec(t, versioned, "#!/bin/sh\n")
	brewBin := filepath.Join(h.home, "brew", "bin")
	mkdir(t, brewBin)
	stable := filepath.Join(brewBin, "claude-switcher")
	if err := os.Symlink(versioned, stable); err != nil {
		t.Fatal(err)
	}
	h.self = versioned
	h.environ = []string{"PATH=" + filepath.Join(h.home, "empty") + "::" + brewBin + ":" + h.pathDir}
	binDir := filepath.Join(h.home, "shim")
	h.mustRun(t, "install", "--bin-dir", binDir)
	got, err := os.Readlink(filepath.Join(binDir, "claude"))
	if err != nil {
		t.Fatal(err)
	}
	if got != stable {
		t.Errorf("shim target = %s, want the stable PATH entry %s", got, stable)
	}
}

func TestInstallFallsBackToResolvedSelf(t *testing.T) {
	h := newHarness(t)
	binDir := filepath.Join(h.home, "shim")
	h.mustRun(t, "install", "--bin-dir", binDir)
	got, err := os.Readlink(filepath.Join(binDir, "claude"))
	if err != nil {
		t.Fatal(err)
	}
	if got != h.self {
		t.Errorf("shim target = %s, want %s", got, h.self)
	}
}

func TestListCredentialsFile(t *testing.T) {
	tests := []struct {
		setup func(t *testing.T, h *harness)
		name  string
		want  string
	}{
		{name: "regular file means logged in", want: "yes", setup: func(t *testing.T, h *harness) {
			write(t, filepath.Join(h.acctDir("work"), credentialsFile), "{}")
		}},
		{name: "symlink is not this account's login", want: "no", setup: func(t *testing.T, h *harness) {
			write(t, filepath.Join(h.mainDir, credentialsFile), "{}")
			if err := os.Symlink(filepath.Join(h.mainDir, credentialsFile), filepath.Join(h.acctDir("work"), credentialsFile)); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "absent", want: "no", setup: func(*testing.T, *harness) {}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.setAccounts(t, map[string]config.Account{"work": {}})
			mkdir(t, h.acctDir("work"))
			tc.setup(t, h)
			h.mustRun(t, "list")
			f := strings.Fields(strings.Split(strings.TrimSpace(h.out.String()), "\n")[1])
			if f[3] != tc.want {
				t.Errorf("logged in = %s, want %s", f[3], tc.want)
			}
		})
	}
}

func TestKeychainProbeOnlyOnDarwin(t *testing.T) {
	ok, err := keychainProbe("linux")("any")
	if ok || err != nil {
		t.Errorf("linux probe = %v, %v; want false, nil", ok, err)
	}
}

func TestRunPingsOncePerRealCommand(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want []string
	}{
		{"no args", nil, nil},
		{"unknown command", []string{"frobnicate"}, nil},
		{"help", []string{"help"}, nil},
		{"version", []string{"version"}, nil},
		{"flag help", []string{"add", "-h"}, nil},
		{"long flag help", []string{"add", "--help"}, nil},
		{"list", []string{"list"}, []string{"1.2.3"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			var got []string
			h.app.Ping = func(v string) { got = append(got, v) }
			h.run(tt.args...)
			if !slices.Equal(got, tt.want) {
				t.Errorf("pings = %v, want %v", got, tt.want)
			}
		})
	}
}
