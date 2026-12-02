package linker

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func write(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func trees(t *testing.T) (mainDir, acct string) {
	t.Helper()
	root := t.TempDir()
	mainDir = filepath.Join(root, "main")
	acct = filepath.Join(root, "acct")
	if err := os.MkdirAll(mainDir, 0o750); err != nil {
		t.Fatal(err)
	}
	return mainDir, acct
}

func sync(t *testing.T, mainDir, acct string, ex map[string][]string, dry bool) *Report {
	t.Helper()
	r, err := Sync(mainDir, acct, ex, dry)
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	return r
}

func isLinkTo(t *testing.T, link, target string) bool {
	t.Helper()
	got, err := os.Readlink(link)
	return err == nil && got == target
}

func missing(t *testing.T, p string) bool {
	t.Helper()
	_, err := os.Lstat(p)
	return os.IsNotExist(err)
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p) //nolint:gosec // test path under t.TempDir
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// snapshot captures type, link target and content of every entry under dir.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	snap := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		switch {
		case d.Type()&os.ModeSymlink != 0:
			l, rerr := os.Readlink(p)
			if rerr != nil {
				return rerr
			}
			snap[p] = "L:" + l
		case d.IsDir():
			snap[p] = "D"
		default:
			b, rerr := os.ReadFile(p) //nolint:gosec // test path under t.TempDir
			if rerr != nil {
				return rerr
			}
			snap[p] = "F:" + string(b)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func TestFreshAccountGetsAllLinks(t *testing.T) {
	mainDir, acct := trees(t)
	write(t, filepath.Join(mainDir, "settings.json"), "{}")
	write(t, filepath.Join(mainDir, ".hook-state"), "x")
	write(t, filepath.Join(mainDir, "projects", "p.txt"), "p")
	write(t, filepath.Join(mainDir, "skills", "a", "SKILL.md"), "a")
	write(t, filepath.Join(mainDir, "rules", "r.md"), "r")

	rep := sync(t, mainDir, acct, nil, false)

	for _, n := range []string{"settings.json", ".hook-state", "projects"} {
		if !isLinkTo(t, filepath.Join(acct, n), filepath.Join(mainDir, n)) {
			t.Errorf("%s not linked to main", n)
		}
	}
	for _, p := range []string{"skills/a", "rules/r.md"} {
		if !isLinkTo(t, filepath.Join(acct, p), filepath.Join(mainDir, p)) {
			t.Errorf("%s not linked to main", p)
		}
	}
	for _, d := range []string{"skills", "rules"} {
		fi, err := os.Lstat(filepath.Join(acct, d))
		if err != nil || !fi.IsDir() {
			t.Errorf("%s must be a real dir", d)
		}
	}
	want := []string{".hook-state", "projects", "rules/r.md", "settings.json", "skills/a"}
	if !reflect.DeepEqual(rep.Linked, want) {
		t.Errorf("Linked = %v, want %v", rep.Linked, want)
	}
	fi, err := os.Stat(acct)
	if err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("account dir perm = %v, err %v", fi.Mode().Perm(), err)
	}
}

func TestAccountScopedNotLinked(t *testing.T) {
	mainDir, acct := trees(t)
	names := []string{".claude.json", ".credentials.json", "policy-limits.json.signature.json", "daemon.lock", "daemon.pid", "x.lock", ".switcher-state"}
	for _, n := range names {
		write(t, filepath.Join(mainDir, n), "x")
	}
	for _, n := range []string{"sessions", "backups", "session-env"} {
		write(t, filepath.Join(mainDir, n, "f"), "x")
	}
	write(t, filepath.Join(mainDir, "keep.json"), "x")

	rep := sync(t, mainDir, acct, nil, false)

	for _, n := range append(names, "sessions", "backups", "session-env") {
		if !missing(t, filepath.Join(acct, n)) {
			t.Errorf("%s must not exist in account", n)
		}
	}
	if !reflect.DeepEqual(rep.Linked, []string{"keep.json"}) {
		t.Errorf("Linked = %v", rep.Linked)
	}
}

func TestAccountScopedSymlinkIntoMainRemoved(t *testing.T) {
	mainDir, acct := trees(t)
	write(t, filepath.Join(mainDir, ".claude.json"), "main")
	write(t, filepath.Join(mainDir, "sessions", "s"), "main")
	symlink(t, filepath.Join(mainDir, ".claude.json"), filepath.Join(acct, ".claude.json"))
	symlink(t, filepath.Join(mainDir, "sessions"), filepath.Join(acct, "sessions"))
	write(t, filepath.Join(acct, "backups", "own"), "own")
	write(t, filepath.Join(mainDir, "backups", "m"), "m")

	rep := sync(t, mainDir, acct, nil, false)

	if !missing(t, filepath.Join(acct, ".claude.json")) || !missing(t, filepath.Join(acct, "sessions")) {
		t.Error("scoped symlinks into main must be removed")
	}
	if readFile(t, filepath.Join(acct, "backups", "own")) != "own" {
		t.Error("account-own scoped dir must be untouched")
	}
	if !reflect.DeepEqual(rep.Removed, []string{".claude.json", "sessions"}) {
		t.Errorf("Removed = %v", rep.Removed)
	}
	if readFile(t, filepath.Join(mainDir, ".claude.json")) != "main" {
		t.Error("main file damaged")
	}
}

func TestAccountScopedSymlinkElsewhereKept(t *testing.T) {
	mainDir, acct := trees(t)
	write(t, filepath.Join(mainDir, "sessions", "s"), "x")
	other := filepath.Join(filepath.Dir(mainDir), "other")
	write(t, filepath.Join(other, "f"), "x")
	symlink(t, other, filepath.Join(acct, "sessions"))

	sync(t, mainDir, acct, nil, false)

	if !isLinkTo(t, filepath.Join(acct, "sessions"), other) {
		t.Error("scoped symlink outside main must be left alone")
	}
}

func TestFarmedExclude(t *testing.T) {
	mainDir, acct := trees(t)
	write(t, filepath.Join(mainDir, "skills", "drop-me", "SKILL.md"), "x")
	write(t, filepath.Join(mainDir, "skills", "keep", "SKILL.md"), "x")

	rep := sync(t, mainDir, acct, map[string][]string{"skills": {"drop-*"}}, false)

	if !missing(t, filepath.Join(acct, "skills", "drop-me")) {
		t.Error("excluded entry must be absent")
	}
	if !isLinkTo(t, filepath.Join(acct, "skills", "keep"), filepath.Join(mainDir, "skills", "keep")) {
		t.Error("kept entry must be linked")
	}
	if !reflect.DeepEqual(rep.Linked, []string{"skills/keep"}) {
		t.Errorf("Linked = %v", rep.Linked)
	}
}

func TestNewlyExcludedEntryLinkRemoved(t *testing.T) {
	mainDir, acct := trees(t)
	write(t, filepath.Join(mainDir, "skills", "drop-me", "SKILL.md"), "x")
	write(t, filepath.Join(mainDir, "skills", "keep", "SKILL.md"), "x")
	sync(t, mainDir, acct, nil, false)

	rep := sync(t, mainDir, acct, map[string][]string{"skills": {"drop-*"}}, false)

	if !missing(t, filepath.Join(acct, "skills", "drop-me")) {
		t.Error("newly excluded symlink must be removed")
	}
	if !reflect.DeepEqual(rep.Removed, []string{"skills/drop-me"}) || len(rep.Linked) != 0 {
		t.Errorf("report = %+v", rep)
	}
}

func TestExcludedRealEntryIsConflict(t *testing.T) {
	mainDir, acct := trees(t)
	write(t, filepath.Join(mainDir, "skills", "drop-me", "SKILL.md"), "main")
	write(t, filepath.Join(acct, "skills", "drop-me", "own.md"), "own")

	rep := sync(t, mainDir, acct, map[string][]string{"skills": {"drop-*"}}, false)

	if readFile(t, filepath.Join(acct, "skills", "drop-me", "own.md")) != "own" {
		t.Error("real excluded entry must be untouched")
	}
	if !reflect.DeepEqual(rep.Conflicts, []string{"skills/drop-me"}) {
		t.Errorf("Conflicts = %v", rep.Conflicts)
	}
}

func TestFarmedMainDirIsSymlink(t *testing.T) {
	mainDir, acct := trees(t)
	real := filepath.Join(filepath.Dir(mainDir), "harness", "skills")
	write(t, filepath.Join(real, "s1", "SKILL.md"), "x")
	symlink(t, real, filepath.Join(mainDir, "skills"))

	rep := sync(t, mainDir, acct, nil, false)

	fi, err := os.Lstat(filepath.Join(acct, "skills"))
	if err != nil || !fi.IsDir() {
		t.Fatalf("account skills must be a real dir: %v", err)
	}
	if !isLinkTo(t, filepath.Join(acct, "skills", "s1"), filepath.Join(mainDir, "skills", "s1")) {
		t.Error("link target must use unresolved main path")
	}
	if !reflect.DeepEqual(rep.Linked, []string{"skills/s1"}) {
		t.Errorf("Linked = %v", rep.Linked)
	}
}

func TestWholeDirSymlinkConverted(t *testing.T) {
	mainDir, acct := trees(t)
	write(t, filepath.Join(mainDir, "rules", "r.md"), "main")
	symlink(t, filepath.Join(mainDir, "rules"), filepath.Join(acct, "rules"))

	sync(t, mainDir, acct, nil, false)

	fi, err := os.Lstat(filepath.Join(acct, "rules"))
	if err != nil || !fi.IsDir() {
		t.Fatalf("rules must be a real dir: %v", err)
	}
	if !isLinkTo(t, filepath.Join(acct, "rules", "r.md"), filepath.Join(mainDir, "rules", "r.md")) {
		t.Error("entry not linked")
	}
	if readFile(t, filepath.Join(mainDir, "rules", "r.md")) != "main" {
		t.Error("main damaged")
	}
	if fi, err := os.Lstat(filepath.Join(mainDir, "rules")); err != nil || !fi.IsDir() {
		t.Error("main rules dir must be intact")
	}
}

func TestConflictTopLevelFileUntouched(t *testing.T) {
	mainDir, acct := trees(t)
	write(t, filepath.Join(mainDir, "settings.json"), "main")
	write(t, filepath.Join(acct, "settings.json"), "mine")

	rep := sync(t, mainDir, acct, nil, false)

	if readFile(t, filepath.Join(acct, "settings.json")) != "mine" {
		t.Error("real file content changed")
	}
	if !reflect.DeepEqual(rep.Conflicts, []string{"settings.json"}) || len(rep.Linked) != 0 {
		t.Errorf("report = %+v", rep)
	}
}

func TestConflictInFarmedDirAndFarmedFile(t *testing.T) {
	mainDir, acct := trees(t)
	write(t, filepath.Join(mainDir, "skills", "x", "SKILL.md"), "main")
	write(t, filepath.Join(acct, "skills", "x"), "mine")
	write(t, filepath.Join(mainDir, "agents", "a.md"), "main")
	write(t, filepath.Join(acct, "agents"), "file")

	rep := sync(t, mainDir, acct, nil, false)

	if readFile(t, filepath.Join(acct, "skills", "x")) != "mine" || readFile(t, filepath.Join(acct, "agents")) != "file" {
		t.Error("real files must be untouched")
	}
	want := []string{"agents", "skills/x"}
	if !reflect.DeepEqual(rep.Conflicts, want) {
		t.Errorf("Conflicts = %v, want %v", rep.Conflicts, want)
	}
}

func TestAccountOwnEntriesInFarmedDirUntouched(t *testing.T) {
	mainDir, acct := trees(t)
	write(t, filepath.Join(mainDir, "skills", "a", "SKILL.md"), "x")
	write(t, filepath.Join(acct, "skills", "mine", "SKILL.md"), "own")
	elsewhere := filepath.Join(filepath.Dir(mainDir), "elsewhere")
	write(t, filepath.Join(elsewhere, "f"), "x")
	symlink(t, elsewhere, filepath.Join(acct, "skills", "ext"))

	rep := sync(t, mainDir, acct, nil, false)

	if readFile(t, filepath.Join(acct, "skills", "mine", "SKILL.md")) != "own" {
		t.Error("own entry touched")
	}
	if !isLinkTo(t, filepath.Join(acct, "skills", "ext"), elsewhere) {
		t.Error("account-own symlink outside main must be kept")
	}
	if len(rep.Removed) != 0 || len(rep.Conflicts) != 0 {
		t.Errorf("report = %+v", rep)
	}
}

func TestStaleSymlinksRemoved(t *testing.T) {
	mainDir, acct := trees(t)
	write(t, filepath.Join(mainDir, "a.json"), "x")
	write(t, filepath.Join(mainDir, "skills", "s1", "f"), "x")
	write(t, filepath.Join(mainDir, "skills", "s2", "f"), "x")
	sync(t, mainDir, acct, nil, false)
	if err := os.Remove(filepath.Join(mainDir, "a.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(mainDir, "skills", "s2")); err != nil {
		t.Fatal(err)
	}

	rep := sync(t, mainDir, acct, nil, false)

	if !missing(t, filepath.Join(acct, "a.json")) || !missing(t, filepath.Join(acct, "skills", "s2")) {
		t.Error("stale links must be removed")
	}
	if !isLinkTo(t, filepath.Join(acct, "skills", "s1"), filepath.Join(mainDir, "skills", "s1")) {
		t.Error("live link must remain")
	}
	want := []string{"a.json", "skills/s2"}
	if !reflect.DeepEqual(rep.Removed, want) {
		t.Errorf("Removed = %v, want %v", rep.Removed, want)
	}
}

func TestStaleTopLevelDirLink(t *testing.T) {
	mainDir, acct := trees(t)
	write(t, filepath.Join(mainDir, "projects", "p"), "x")
	sync(t, mainDir, acct, nil, false)
	if err := os.RemoveAll(filepath.Join(mainDir, "projects")); err != nil {
		t.Fatal(err)
	}

	rep := sync(t, mainDir, acct, nil, false)

	if !missing(t, filepath.Join(acct, "projects")) || !reflect.DeepEqual(rep.Removed, []string{"projects"}) {
		t.Errorf("report = %+v", rep)
	}
}

func TestSymlinkPointingElsewhereRepointed(t *testing.T) {
	mainDir, acct := trees(t)
	write(t, filepath.Join(mainDir, "settings.json"), "x")
	write(t, filepath.Join(mainDir, "skills", "s", "f"), "x")
	other := filepath.Join(filepath.Dir(mainDir), "other")
	write(t, other, "x")
	symlink(t, other, filepath.Join(acct, "settings.json"))
	symlink(t, other, filepath.Join(acct, "skills", "s"))

	rep := sync(t, mainDir, acct, nil, false)

	if !isLinkTo(t, filepath.Join(acct, "settings.json"), filepath.Join(mainDir, "settings.json")) ||
		!isLinkTo(t, filepath.Join(acct, "skills", "s"), filepath.Join(mainDir, "skills", "s")) {
		t.Error("links not repointed")
	}
	want := []string{"settings.json", "skills/s"}
	if !reflect.DeepEqual(rep.Linked, want) {
		t.Errorf("Linked = %v, want %v", rep.Linked, want)
	}
	if readFile(t, other) != "x" {
		t.Error("foreign target damaged")
	}
}

func TestSecondRunIsNoop(t *testing.T) {
	mainDir, acct := trees(t)
	write(t, filepath.Join(mainDir, "settings.json"), "x")
	write(t, filepath.Join(mainDir, ".claude.json"), "x")
	write(t, filepath.Join(mainDir, "skills", "a", "f"), "x")
	write(t, filepath.Join(mainDir, "skills", "drop-b", "f"), "x")
	ex := map[string][]string{"skills": {"drop-*"}}
	sync(t, mainDir, acct, ex, false)

	rep := sync(t, mainDir, acct, ex, false)

	if len(rep.Linked)+len(rep.Removed)+len(rep.Conflicts) != 0 {
		t.Errorf("second run not a no-op: %+v", rep)
	}
}

func TestDryRunChangesNothingAndMatchesRealRun(t *testing.T) {
	mainDir, acct := trees(t)
	ex := map[string][]string{"skills": {"drop-*"}}
	write(t, filepath.Join(mainDir, "settings.json"), "x")
	write(t, filepath.Join(mainDir, "conf.json"), "main")
	write(t, filepath.Join(mainDir, "sessions", "s"), "x")
	write(t, filepath.Join(mainDir, "skills", "keep", "f"), "x")
	write(t, filepath.Join(mainDir, "skills", "drop-me", "f"), "x")
	write(t, filepath.Join(mainDir, "rules", "r.md"), "x")
	write(t, filepath.Join(acct, "conf.json"), "mine")
	symlink(t, filepath.Join(mainDir, "sessions"), filepath.Join(acct, "sessions"))
	symlink(t, filepath.Join(mainDir, "rules"), filepath.Join(acct, "rules"))
	symlink(t, filepath.Join(mainDir, "skills", "drop-me"), filepath.Join(acct, "x"))
	symlink(t, filepath.Join(mainDir, "gone.json"), filepath.Join(acct, "gone.json"))
	symlink(t, "/nonexistent-other", filepath.Join(acct, "settings.json"))

	before := snapshot(t, acct)
	dry := sync(t, mainDir, acct, ex, true)
	if !reflect.DeepEqual(before, snapshot(t, acct)) {
		t.Fatal("dry run changed the account dir")
	}
	if !missing(t, filepath.Join(acct, ".switcher.lock")) {
		t.Error("dry run must not create the lock file")
	}

	real := sync(t, mainDir, acct, ex, false)
	if !reflect.DeepEqual(dry, real) {
		t.Errorf("dry report %+v != real report %+v", dry, real)
	}
}

func TestDryRunMissingAccountDirNotCreated(t *testing.T) {
	mainDir, acct := trees(t)
	write(t, filepath.Join(mainDir, "skills", "a", "f"), "x")
	write(t, filepath.Join(mainDir, "s.json"), "x")

	rep := sync(t, mainDir, acct, nil, true)

	if !missing(t, acct) {
		t.Error("dry run must not create account dir")
	}
	if !reflect.DeepEqual(rep.Linked, []string{"s.json", "skills/a"}) {
		t.Errorf("Linked = %v", rep.Linked)
	}
}

func TestLockFileCreatedOnRealRun(t *testing.T) {
	mainDir, acct := trees(t)
	sync(t, mainDir, acct, nil, false)
	if missing(t, filepath.Join(acct, ".switcher.lock")) {
		t.Error("lock file missing")
	}
}

func TestInvalidExcludePatternErrors(t *testing.T) {
	mainDir, acct := trees(t)
	write(t, filepath.Join(mainDir, "skills", "a", "f"), "x")
	_, err := Sync(mainDir, acct, map[string][]string{"skills": {"[bad"}}, false)
	if err == nil || !strings.Contains(err.Error(), "[bad") {
		t.Errorf("want pattern error, got %v", err)
	}
}

func TestMissingMainDirErrors(t *testing.T) {
	root := t.TempDir()
	if _, err := Sync(filepath.Join(root, "nope"), filepath.Join(root, "acct"), nil, false); err == nil {
		t.Error("want error for missing main dir")
	}
}

func TestDanglingFarmedMainEntrySkipped(t *testing.T) {
	mainDir, acct := trees(t)
	symlink(t, filepath.Join(filepath.Dir(mainDir), "nowhere"), filepath.Join(mainDir, "skills"))

	rep := sync(t, mainDir, acct, nil, false)

	if len(rep.Linked)+len(rep.Removed)+len(rep.Conflicts) != 0 {
		t.Errorf("report = %+v", rep)
	}
	if !missing(t, filepath.Join(acct, "skills")) {
		t.Error("dangling farmed main entry must not be linked")
	}
}

func TestOverlappingDirsRefused(t *testing.T) {
	mainDir, _ := trees(t)
	link := filepath.Join(t.TempDir(), "main-link")
	if err := os.Symlink(mainDir, link); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(mainDir, "settings.json"), "{}")
	cases := []struct{ name, acct string }{
		{"same dir", mainDir},
		{"same dir via symlink", link},
		{"account inside main", filepath.Join(mainDir, "acct")},
		{"main inside account", filepath.Dir(mainDir)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, dry := range []bool{true, false} {
				if _, err := Sync(mainDir, tc.acct, nil, dry); err == nil || !strings.Contains(err.Error(), "overlaps") {
					t.Fatalf("dry=%v: err = %v, want overlap error", dry, err)
				}
			}
			if _, err := os.Lstat(filepath.Join(mainDir, "acct")); !os.IsNotExist(err) {
				t.Error("refused sync created a dir inside main")
			}
		})
	}
}

func TestSiblingWithSharedPrefixAllowed(t *testing.T) {
	mainDir, _ := trees(t)
	acct := mainDir + "-work"
	if _, err := Sync(mainDir, acct, nil, false); err != nil {
		t.Fatalf("sibling dir refused: %v", err)
	}
}
