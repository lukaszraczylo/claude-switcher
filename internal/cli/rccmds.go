package cli

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/lukaszraczylo/claude-switcher/internal/config"
	"github.com/lukaszraczylo/claude-switcher/internal/trust"
)

func (a *App) cmdInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	force := fs.Bool("force", false, "overwrite an existing .clauderc")
	pos, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usagef("init needs exactly one account name")
	}
	account := pos[0]
	if account != config.DefaultAccount {
		g, _, err := a.loadGlobal()
		if err != nil {
			return err
		}
		if _, ok := g.Accounts[account]; !ok {
			return fmt.Errorf("unknown account %q; run: %s add %s", account, prog, account)
		}
	}
	cwd, err := a.Getwd()
	if err != nil {
		return fmt.Errorf("get working dir: %w", err)
	}
	rcPath := filepath.Join(cwd, config.RCName)
	if _, err := os.Lstat(rcPath); err == nil && !*force {
		return fmt.Errorf("%s exists; use --force to overwrite", rcPath)
	}
	if err := config.WriteFileAtomic(rcPath, []byte("account: "+account+"\n")); err != nil {
		return err
	}
	store, err := a.trustStore()
	if err != nil {
		return err
	}
	if err := store.Allow(rcPath); err != nil {
		return err
	}
	say(a.Stdout, "wrote and allowed %s\n", rcPath)
	return nil
}

func (a *App) trustStore() (*trust.Store, error) {
	path, err := trust.DefaultPath()
	if err != nil {
		return nil, err
	}
	return trust.Load(path)
}

// rcTarget returns the rc file named by the optional path argument, or the nearest one from the working dir.
func (a *App) rcTarget(name string, pos []string) (string, error) {
	switch len(pos) {
	case 0:
		cwd, err := a.Getwd()
		if err != nil {
			return "", fmt.Errorf("get working dir: %w", err)
		}
		p, found, err := config.FindRC(cwd)
		if err != nil {
			return "", err
		}
		if !found {
			return "", errNoRC
		}
		return p, nil
	case 1:
		if dirExists(pos[0]) {
			return filepath.Join(pos[0], config.RCName), nil
		}
		return pos[0], nil
	default:
		return "", usagef("%s takes at most one path", name)
	}
}

func (a *App) cmdAllow(args []string) error { return a.trustCmd("allow", "allowed", args) }

func (a *App) cmdDeny(args []string) error { return a.trustCmd("deny", "denied", args) }

func (a *App) trustCmd(name, past string, args []string) error {
	pos, err := parseFlags(flag.NewFlagSet(name, flag.ContinueOnError), args)
	if err != nil {
		return err
	}
	rcPath, err := a.rcTarget(name, pos)
	if err != nil {
		return err
	}
	store, err := a.trustStore()
	if err != nil {
		return err
	}
	if name == "allow" {
		err = store.Allow(rcPath)
	} else {
		err = store.Deny(rcPath)
	}
	if err != nil {
		return err
	}
	say(a.Stdout, "%s %s\n", past, rcPath)
	return nil
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}
