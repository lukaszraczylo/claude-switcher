package cli

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/lukaszraczylo/claude-switcher/internal/config"
	"github.com/lukaszraczylo/claude-switcher/internal/linker"
	"github.com/lukaszraczylo/claude-switcher/internal/trust"
)

func (a *App) cmdAdd(args []string) error {
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	dir := fs.String("dir", "", "account dir (default ~/.claude-<name>)")
	adopt := fs.Bool("adopt", false, "use an existing non-empty dir (its real files stay, links are added)")
	pos, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usagef("add needs exactly one account name")
	}
	name := pos[0]
	if err := config.ValidateName(name); err != nil {
		return usageError{err}
	}
	g, path, err := a.loadGlobal()
	if err != nil {
		return err
	}
	if _, ok := g.Accounts[name]; ok {
		return fmt.Errorf("account %q already exists in %s", name, path)
	}
	stored, err := a.storableDir(*dir)
	if err != nil {
		return err
	}
	if g.Accounts == nil {
		g.Accounts = map[string]config.Account{}
	}
	g.Accounts[name] = config.Account{Dir: stored}
	if !*adopt {
		if err := refuseNonEmpty(g, name); err != nil {
			return err
		}
	}
	if err := g.Save(path); err != nil {
		return err
	}
	rep, err := a.syncAccount(g, name, false)
	if err != nil {
		return err
	}
	acctDir, err := g.AccountDir(name)
	if err != nil {
		return err
	}
	say(a.Stdout, "added account %q at %s (%d linked)\n", name, acctDir, len(rep.Linked))
	say(a.Stdout, "Map folders to it: add paths: [~/your/folder] under accounts.%s in %s\n", name, path)
	say(a.Stdout, "Or write a .clauderc in one dir: %s init %s\n", prog, name)
	say(a.Stdout, "Then run claude in a mapped dir and run /login once.\n")
	return nil
}

// storableDir keeps "~" paths as written and makes other paths absolute against the working dir.
func (a *App) storableDir(dir string) (string, error) {
	if dir == "" || dir == "~" || strings.HasPrefix(dir, "~/") || filepath.IsAbs(dir) {
		return dir, nil
	}
	cwd, err := a.Getwd()
	if err != nil {
		return "", fmt.Errorf("get working dir: %w", err)
	}
	return filepath.Join(cwd, dir), nil
}

// syncAccount links the named account to the main dir using the account's own exclude lists.
func (a *App) syncAccount(g *config.Global, name string, dry bool) (*linker.Report, error) {
	mainDir, err := g.MainDir()
	if err != nil {
		return nil, err
	}
	dir, err := g.AccountDir(name)
	if err != nil {
		return nil, err
	}
	rep, err := linker.Sync(mainDir, dir, g.Accounts[name].Exclude.ByDir(), dry)
	if err != nil {
		return nil, fmt.Errorf("sync %s: %w", name, err)
	}
	a.warnConflicts(dir, rep.Conflicts)
	return rep, nil
}

func (a *App) cmdRemove(args []string) error {
	pos, err := parseFlags(flag.NewFlagSet("remove", flag.ContinueOnError), args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usagef("remove needs exactly one account name")
	}
	g, path, err := a.loadGlobal()
	if err != nil {
		return err
	}
	name := pos[0]
	if _, ok := g.Accounts[name]; !ok {
		return fmt.Errorf("unknown account %q", name)
	}
	dir, err := g.AccountDir(name)
	if err != nil {
		return err
	}
	delete(g.Accounts, name)
	if err := g.Save(path); err != nil {
		return err
	}
	say(a.Stdout, "removed account %q from %s; kept dir %s\n", name, path, dir)
	return nil
}

func (a *App) cmdList(args []string) error {
	if len(args) > 0 {
		return usagef("list takes no arguments")
	}
	g, _, err := a.loadGlobal()
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(a.Stdout, 0, 4, 2, ' ', 0)
	say(tw, "NAME\tDIR\tEXISTS\tLOGGED-IN\n")
	for _, name := range sortedAccounts(g) {
		dir, err := g.AccountDir(name)
		if err != nil {
			return err
		}
		say(tw, "%s\t%s\t%s\t%s\n", name, dir, yesNo(dirExists(dir)), a.loginState(dir))
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("write list: %w", err)
	}
	return nil
}

func (a *App) loginState(dir string) string {
	if fi, err := os.Lstat(filepath.Join(dir, credentialsFile)); err == nil && fi.Mode().IsRegular() {
		return "yes"
	}
	svc, err := keychainService(dir)
	if err != nil {
		return "unknown"
	}
	ok, err := a.Keychain(svc)
	if err != nil {
		return "unknown"
	}
	return yesNo(ok)
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func (a *App) cmdStatus(args []string) error {
	if len(args) > 0 {
		return usagef("status takes no arguments")
	}
	g, _, err := a.loadGlobal()
	if err != nil {
		return err
	}
	cwd, err := a.Getwd()
	if err != nil {
		return fmt.Errorf("get working dir: %w", err)
	}
	say(a.Stdout, "cwd:         %s\n", cwd)
	src, found, err := selectSource(g, cwd)
	if err != nil {
		return err
	}
	account, dir := config.DefaultAccount, ""
	switch {
	case !found:
		say(a.Stdout, "rc:          none\n")
	case src.rcPath == "":
		say(a.Stdout, "path rule:   %s\n", src.match.Rule)
		if account, dir, err = statusAccount(g, &config.RC{Account: src.match.Account}); err != nil {
			return err
		}
	default:
		if account, dir, err = a.statusRC(g, src.rcPath); err != nil {
			return err
		}
	}
	if dir == "" {
		if dir, err = g.MainDir(); err != nil {
			return err
		}
	}
	say(a.Stdout, "account:     %s\ndir:         %s\n", account, dir)
	if bin, err := a.realClaude(g); err != nil {
		say(a.Stdout, "real claude: not found (%v)\n", err)
	} else {
		say(a.Stdout, "real claude: %s\n", bin)
	}
	return nil
}

// statusRC prints rc and trust lines and returns the account name and dir the rc selects.
func (a *App) statusRC(g *config.Global, rcPath string) (account, dir string, err error) {
	tpath, err := trust.DefaultPath()
	if err != nil {
		return "", "", err
	}
	store, err := trust.Load(tpath)
	if err != nil {
		return "", "", err
	}
	st, err := store.Check(rcPath)
	if err != nil {
		return "", "", err
	}
	say(a.Stdout, "rc:          %s\ntrust:       %s\n", rcPath, st)
	rc, err := config.LoadRC(rcPath)
	if err != nil {
		return "", "", err
	}
	return statusAccount(g, rc)
}

// statusAccount returns the account name and dir rc selects; dir is empty for the default account.
func statusAccount(g *config.Global, rc *config.RC) (account, dir string, err error) {
	eff, err := config.Resolve(g, rc)
	if err != nil {
		return "", "", err
	}
	if eff == nil {
		return rc.Account, "", nil
	}
	return eff.Name, eff.Dir, nil
}

// refuseNonEmpty stops add from taking over an existing config dir, such as a hand-made copy of ~/.claude.
func refuseNonEmpty(g *config.Global, name string) error {
	dir, err := g.AccountDir(name)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read %s: %w", dir, err)
	}
	if len(entries) > 0 {
		return fmt.Errorf("%s exists and is not empty; pass --adopt to use it anyway", dir)
	}
	return nil
}
