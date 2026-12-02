package cli

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/lukaszraczylo/claude-switcher/internal/config"
	"github.com/lukaszraczylo/claude-switcher/internal/linker"
)

const (
	claudeName     = "claude"
	shimDirDefault = "~/.local/share/claude-switcher/bin"
	binDirMode     = 0o750
)

func (a *App) cmdSync(args []string) error {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	all := fs.Bool("all", false, "sync every account")
	dry := fs.Bool("dry-run", false, "report without changing anything")
	pos, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 1 || (len(pos) == 1) == *all {
		return usagef("sync needs one account name or --all")
	}
	g, _, err := a.loadGlobal()
	if err != nil {
		return err
	}
	names := pos
	if *all {
		names = sortedAccounts(g)
	} else if _, ok := g.Accounts[pos[0]]; !ok {
		return fmt.Errorf("unknown account %q", pos[0])
	}
	for _, name := range names {
		rep, err := a.syncAccount(g, name, *dry)
		if err != nil {
			return err
		}
		a.printSync(name, rep, *dry)
	}
	return nil
}

func (a *App) printSync(name string, rep *linker.Report, dry bool) {
	say(a.Stdout, "%s: %d linked, %d removed, %d conflicts\n", name, len(rep.Linked), len(rep.Removed), len(rep.Conflicts))
	if !dry {
		return
	}
	for _, p := range rep.Linked {
		say(a.Stdout, "  would link %s\n", p)
	}
	for _, p := range rep.Removed {
		say(a.Stdout, "  would remove %s\n", p)
	}
}

func (a *App) cmdDoctor(args []string) error {
	if len(args) > 0 {
		return usagef("doctor takes no arguments")
	}
	d := &doctor{app: a}
	d.checkConfig()
	d.checkPath()
	d.checkClaude()
	d.checkAccounts()
	if d.failed {
		return errors.New("doctor found problems")
	}
	return nil
}

type doctor struct {
	app    *App
	g      *config.Global
	failed bool
}

func (d *doctor) report(ok bool, format string, args ...any) {
	status := "ok  "
	if !ok {
		status, d.failed = "FAIL", true
	}
	say(d.app.Stdout, "%s %s\n", status, fmt.Sprintf(format, args...))
}

func (d *doctor) checkConfig() {
	g, path, err := d.app.loadGlobal()
	if err != nil {
		d.report(false, "config: %v", err)
		return
	}
	d.g = g
	d.report(true, "config parses: %s", path)
}

func (d *doctor) checkPath() {
	self, err := d.app.Self()
	if err != nil {
		d.report(false, "resolve self: %v", err)
		return
	}
	first := lookPath(claudeName, d.app.getenv("PATH"))
	if first == "" {
		d.report(false, "no claude on PATH; run: %s install", prog)
		return
	}
	selfReal, err1 := filepath.EvalSymlinks(self)
	firstReal, err2 := filepath.EvalSymlinks(first)
	if err1 != nil || err2 != nil || selfReal != firstReal {
		d.report(false, "first claude on PATH is %s, not this binary; put the shim dir first (run: %s install)", first, prog)
		return
	}
	d.report(true, "first claude on PATH is the shim: %s", first)
}

func (d *doctor) checkClaude() {
	if d.g == nil {
		return
	}
	bin, err := d.app.realClaude(d.g)
	if err != nil {
		d.report(false, "real claude: %v", err)
		return
	}
	d.report(true, "real claude: %s", bin)
}

func (d *doctor) checkAccounts() {
	if d.g == nil {
		return
	}
	for _, name := range sortedAccounts(d.g) {
		dir, err := d.g.AccountDir(name)
		if err != nil {
			d.report(false, "account %s: %v", name, err)
			continue
		}
		if !dirExists(dir) {
			d.report(false, "account %s: dir %s does not exist; run: %s sync %s", name, dir, prog, name)
			continue
		}
		mainDir, err := d.g.MainDir()
		if err != nil {
			d.report(false, "account %s: %v", name, err)
			continue
		}
		rep, err := linker.Sync(mainDir, dir, d.g.Accounts[name].Exclude.ByDir(), true)
		switch {
		case err != nil:
			d.report(false, "account %s: %v", name, err)
		case len(rep.Conflicts) > 0:
			d.report(false, "account %s: %d conflicts: %v", name, len(rep.Conflicts), rep.Conflicts)
		default:
			d.report(true, "account %s: %s, no conflicts", name, dir)
		}
	}
}

// lookPath returns the first executable file called name in pathEnv, or "".
func lookPath(name, pathEnv string) string {
	for _, dir := range filepath.SplitList(pathEnv) {
		if dir == "" {
			continue
		}
		p := filepath.Join(dir, name)
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0o111 != 0 {
			return p
		}
	}
	return ""
}

func (a *App) cmdInstall(args []string) error {
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	binDir := fs.String("bin-dir", shimDirDefault, "dir that receives the claude symlink")
	pos, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return usagef("install takes no arguments")
	}
	dir, err := config.ExpandHome(*binDir)
	if err != nil {
		return err
	}
	self, err := a.Self()
	if err != nil {
		return fmt.Errorf("resolve self: %w", err)
	}
	if self, err = a.stableSelf(self); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, binDirMode); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	link := filepath.Join(dir, claudeName)
	if err := replaceSymlink(link, self); err != nil {
		return err
	}
	say(a.Stdout, "linked %s -> %s\n", link, self)
	say(a.Stdout, "Add this line to ~/.zshrc, after any line that adds ~/.local/bin, so the shim dir comes first on PATH:\n")
	say(a.Stdout, "export PATH=\"%s:$PATH\"\n", dir)
	return nil
}

// replaceSymlink points link at target; it refuses to replace anything that is not a symlink.
func replaceSymlink(link, target string) error {
	st, err := os.Lstat(link)
	switch {
	case err == nil && st.Mode()&os.ModeSymlink == 0:
		return fmt.Errorf("%s exists and is not a symlink", link)
	case err == nil:
		if cur, rerr := os.Readlink(link); rerr == nil && cur == target {
			return nil
		}
		if err := os.Remove(link); err != nil {
			return fmt.Errorf("remove %s: %w", link, err)
		}
	case !os.IsNotExist(err):
		return fmt.Errorf("stat %s: %w", link, err)
	}
	if err := os.Symlink(target, link); err != nil {
		return fmt.Errorf("symlink %s: %w", link, err)
	}
	return nil
}

// stableSelf prefers a PATH entry that resolves to this binary, such as Homebrew's
// bin symlink, because the resolved file sits in a versioned dir that an upgrade deletes.
func (a *App) stableSelf(self string) (string, error) {
	real, err := filepath.EvalSymlinks(self)
	if err != nil {
		return "", fmt.Errorf("resolve self: %w", err)
	}
	for _, dir := range filepath.SplitList(a.getenv("PATH")) {
		if dir == "" {
			continue
		}
		cand := filepath.Join(dir, prog)
		if r, err := filepath.EvalSymlinks(cand); err == nil && r == real {
			return cand, nil
		}
	}
	return real, nil
}
