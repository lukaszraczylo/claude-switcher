// Package linker makes an account config dir mirror a main Claude Code config dir via symlinks.
package linker

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
)

const (
	lockName = ".switcher.lock"
	dirPerm  = 0o750
	rootPerm = 0o700
	lockPerm = 0o600
)

// AccountScoped lists path.Match patterns on top-level entry names that are never linked.
var AccountScoped = []string{
	".claude.json", ".claude.json.*", "backups", "policy-limits.json*", "remote-settings.json*",
	"daemon*", "*.lock", "sessions", "session-env", "ide", "statsig", "cache",
	"stats-cache.json", "telemetry", "mcp-needs-auth-cache.json", ".switcher*",
}

// Farmed lists top-level directories whose entries are linked one by one.
var Farmed = []string{"skills", "rules", "agents", "commands"}

// Report lists what a Sync changed, as paths relative to the account dir.
type Report struct {
	Linked    []string // created or repointed
	Removed   []string // stale or unshared symlinks removed
	Conflicts []string // a non-symlink blocks the expected link
}

type kind int

const (
	kindMissing kind = iota
	kindSymlink
	kindDir
	kindOther
)

type syncer struct {
	exclude map[string][]string
	main    string
	acct    string
	rep     Report
	dry     bool
}

// Sync mirrors mainDir into accountDir. With dryRun it reports without touching the disk.
func Sync(mainDir, accountDir string, exclude map[string][]string, dryRun bool) (rep *Report, err error) {
	mainAbs, err := filepath.Abs(mainDir)
	if err != nil {
		return nil, fmt.Errorf("resolve main dir %q: %w", mainDir, err)
	}
	acctAbs, err := filepath.Abs(accountDir)
	if err != nil {
		return nil, fmt.Errorf("resolve account dir %q: %w", accountDir, err)
	}
	if err := checkSeparate(mainAbs, acctAbs); err != nil {
		return nil, err
	}
	s := &syncer{main: mainAbs, acct: acctAbs, exclude: exclude, dry: dryRun}
	if !dryRun {
		unlock, lerr := s.lock()
		if lerr != nil {
			return nil, lerr
		}
		defer func() { err = errors.Join(err, unlock()) }()
	}
	if err := s.run(); err != nil {
		return nil, err
	}
	s.finish()
	return &s.rep, nil
}

// checkSeparate refuses overlapping dirs: syncing main into itself would replace main's own symlinks.
func checkSeparate(mainDir, acctDir string) error {
	m, err := realPath(mainDir)
	if err != nil {
		return err
	}
	a, err := realPath(acctDir)
	if err != nil {
		return err
	}
	if m == a || within(m, a) || within(a, m) {
		return fmt.Errorf("account dir %q overlaps main dir %q", acctDir, mainDir)
	}
	return nil
}

// realPath resolves symlinks in p, or in its nearest existing parent when p does not exist yet.
func realPath(p string) (string, error) {
	r, err := filepath.EvalSymlinks(p)
	if err == nil {
		return r, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("resolve %q: %w", p, err)
	}
	parent := filepath.Dir(p)
	if parent == p {
		return p, nil
	}
	rp, err := realPath(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(rp, filepath.Base(p)), nil
}

func within(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// lock creates the account dir and takes an exclusive flock; closing the file releases it.
func (s *syncer) lock() (func() error, error) {
	if err := os.MkdirAll(s.acct, rootPerm); err != nil {
		return nil, fmt.Errorf("create account dir %q: %w", s.acct, err)
	}
	p := filepath.Join(s.acct, lockName)
	f, err := os.OpenFile(filepath.Clean(p), os.O_CREATE|os.O_RDWR, lockPerm) //nolint:gosec // lock path is derived from the account dir by design
	if err != nil {
		return nil, fmt.Errorf("open lock %q: %w", p, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil { //nolint:gosec // fd fits in int
		_ = f.Close() // lock failure is the error being reported
		return nil, fmt.Errorf("lock %q: %w", p, err)
	}
	return func() error {
		if err := f.Close(); err != nil {
			return fmt.Errorf("close lock %q: %w", p, err)
		}
		return nil
	}, nil
}

func (s *syncer) run() error {
	entries, err := os.ReadDir(s.main)
	if err != nil {
		return fmt.Errorf("read main dir %q: %w", s.main, err)
	}
	for _, e := range entries {
		if err := s.syncEntry(e.Name()); err != nil {
			return err
		}
	}
	return s.removeDangling()
}

func (s *syncer) finish() {
	for _, l := range []*[]string{&s.rep.Linked, &s.rep.Removed, &s.rep.Conflicts} {
		sort.Strings(*l)
		*l = slices.Compact(*l)
	}
}

func (s *syncer) syncEntry(name string) error {
	scoped, err := matchAny(AccountScoped, name)
	if err != nil {
		return err
	}
	if scoped {
		return s.dropScoped(name)
	}
	if slices.Contains(Farmed, name) {
		fi, serr := os.Stat(filepath.Join(s.main, name))
		switch {
		case errors.Is(serr, os.ErrNotExist):
			return nil // dangling main entry: nothing to mirror
		case serr != nil:
			return fmt.Errorf("stat %q: %w", filepath.Join(s.main, name), serr)
		case fi.IsDir():
			return s.syncFarmed(name)
		}
	}
	return s.ensureLink(filepath.Join(s.acct, name), filepath.Join(s.main, name), false)
}

func (s *syncer) dropScoped(name string) error {
	link := filepath.Join(s.acct, name)
	k, err := kindOf(link)
	if err != nil || k != kindSymlink {
		return err
	}
	into, err := s.linkIntoMain(link)
	if err != nil || !into {
		return err
	}
	return s.removeLink(link)
}

func (s *syncer) syncFarmed(name string) error {
	dir := filepath.Join(s.acct, name)
	fresh, ok, err := s.prepareFarmedDir(dir)
	if err != nil || !ok {
		return err
	}
	mdir := filepath.Join(s.main, name)
	entries, err := os.ReadDir(mdir)
	if err != nil {
		return fmt.Errorf("read %q: %w", mdir, err)
	}
	present := make(map[string]bool, len(entries))
	for _, e := range entries {
		present[e.Name()] = true
		if err := s.syncFarmedEntry(name, e.Name(), fresh); err != nil {
			return err
		}
	}
	if fresh {
		return nil
	}
	return s.removeStaleIn(dir, present)
}

// prepareFarmedDir makes dir a real directory. fresh means its prior content must be ignored;
// ok is false when a non-symlink non-dir blocks it (recorded as a conflict).
func (s *syncer) prepareFarmedDir(dir string) (fresh, ok bool, err error) {
	k, err := kindOf(dir)
	if err != nil {
		return false, false, err
	}
	switch k {
	case kindDir:
		return false, true, nil
	case kindOther:
		s.rep.Conflicts = append(s.rep.Conflicts, s.rel(dir))
		return false, false, nil
	case kindSymlink:
		if err := s.removeLink(dir); err != nil {
			return false, false, err
		}
	case kindMissing:
	}
	if !s.dry {
		if err := os.Mkdir(dir, dirPerm); err != nil {
			return false, false, fmt.Errorf("create dir %q: %w", dir, err)
		}
	}
	return true, true, nil
}

func (s *syncer) syncFarmedEntry(farm, name string, fresh bool) error {
	link := filepath.Join(s.acct, farm, name)
	excluded, err := matchAny(s.exclude[farm], name)
	if err != nil {
		return fmt.Errorf("exclude pattern for %q: %w", farm, err)
	}
	if !excluded {
		return s.ensureLink(link, filepath.Join(s.main, farm, name), fresh)
	}
	if fresh {
		return nil
	}
	k, err := kindOf(link)
	switch {
	case err != nil:
		return err
	case k == kindSymlink:
		return s.removeLink(link)
	case k != kindMissing:
		s.rep.Conflicts = append(s.rep.Conflicts, s.rel(link))
	}
	return nil
}

// removeStaleIn removes symlinks into main whose name is gone from main; account-own entries stay.
func (s *syncer) removeStaleIn(dir string, present map[string]bool) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("read %q: %w", dir, err)
	}
	for _, e := range entries {
		if present[e.Name()] || e.Type()&os.ModeSymlink == 0 {
			continue
		}
		link := filepath.Join(dir, e.Name())
		into, err := s.linkIntoMain(link)
		if err != nil {
			return err
		}
		if into {
			if err := s.removeLink(link); err != nil {
				return err
			}
		}
	}
	return nil
}

// removeDangling removes top-level symlinks into main whose target no longer exists.
func (s *syncer) removeDangling() error {
	entries, err := os.ReadDir(s.acct)
	if errors.Is(err, os.ErrNotExist) {
		return nil // dry run on a missing account dir
	}
	if err != nil {
		return fmt.Errorf("read account dir %q: %w", s.acct, err)
	}
	for _, e := range entries {
		if e.Type()&os.ModeSymlink == 0 {
			continue
		}
		link := filepath.Join(s.acct, e.Name())
		into, err := s.linkIntoMain(link)
		if err != nil || !into {
			if err != nil {
				return err
			}
			continue
		}
		if _, serr := os.Stat(link); errors.Is(serr, os.ErrNotExist) {
			if err := s.removeLink(link); err != nil {
				return err
			}
		}
	}
	return nil
}

// ensureLink creates or repoints link -> target; a non-symlink is a conflict and stays untouched.
func (s *syncer) ensureLink(link, target string, fresh bool) error {
	k := kindMissing
	if !fresh {
		var err error
		if k, err = kindOf(link); err != nil {
			return err
		}
	}
	switch k {
	case kindDir, kindOther:
		s.rep.Conflicts = append(s.rep.Conflicts, s.rel(link))
		return nil
	case kindSymlink:
		cur, err := os.Readlink(link)
		if err != nil {
			return fmt.Errorf("readlink %q: %w", link, err)
		}
		if cur == target {
			return nil
		}
		if err := s.removeLink(link); err != nil {
			return err
		}
		s.dropRemoved(link)
	case kindMissing:
	}
	if !s.dry {
		if err := os.Symlink(target, link); err != nil {
			return fmt.Errorf("symlink %q -> %q: %w", link, target, err)
		}
	}
	s.rep.Linked = append(s.rep.Linked, s.rel(link))
	return nil
}

// dropRemoved forgets a removal that was only the first half of a repoint.
func (s *syncer) dropRemoved(link string) {
	r := s.rel(link)
	if n := len(s.rep.Removed); n > 0 && s.rep.Removed[n-1] == r {
		s.rep.Removed = s.rep.Removed[:n-1]
	}
}

// removeLink deletes a symlink; it re-checks the type so a non-symlink is never removed.
func (s *syncer) removeLink(link string) error {
	k, err := kindOf(link)
	if err != nil {
		return err
	}
	if k != kindSymlink {
		return fmt.Errorf("refusing to remove non-symlink %q", link)
	}
	if !s.dry {
		if err := os.Remove(link); err != nil {
			return fmt.Errorf("remove %q: %w", link, err)
		}
	}
	s.rep.Removed = append(s.rep.Removed, s.rel(link))
	return nil
}

// linkIntoMain reports whether the symlink target lies inside the main dir (lexically).
func (s *syncer) linkIntoMain(link string) (bool, error) {
	t, err := os.Readlink(link)
	if err != nil {
		return false, fmt.Errorf("readlink %q: %w", link, err)
	}
	if !filepath.IsAbs(t) {
		t = filepath.Join(filepath.Dir(link), t)
	}
	t = filepath.Clean(t)
	return t == s.main || strings.HasPrefix(t, s.main+string(filepath.Separator)), nil
}

func (s *syncer) rel(p string) string {
	return strings.TrimPrefix(p, s.acct+string(filepath.Separator))
}

// kindOf classifies p without following a final symlink.
func kindOf(p string) (kind, error) {
	fi, err := os.Lstat(p)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return kindMissing, nil
	case err != nil:
		return kindMissing, fmt.Errorf("lstat %q: %w", p, err)
	case fi.Mode()&os.ModeSymlink != 0:
		return kindSymlink, nil
	case fi.IsDir():
		return kindDir, nil
	}
	return kindOther, nil
}

func matchAny(patterns []string, name string) (bool, error) {
	for _, p := range patterns {
		ok, err := path.Match(p, name)
		if err != nil {
			return false, fmt.Errorf("match pattern %q: %w", p, err)
		}
		if ok {
			return true, nil
		}
	}
	return false, nil
}
