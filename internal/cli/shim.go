package cli

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/lukaszraczylo/claude-switcher/internal/config"
	"github.com/lukaszraczylo/claude-switcher/internal/launch"
	"github.com/lukaszraczylo/claude-switcher/internal/linker"
	"github.com/lukaszraczylo/claude-switcher/internal/merge"
	"github.com/lukaszraczylo/claude-switcher/internal/trust"
)

// Shim runs the real claude for the account the nearest .clauderc selects and returns the exit code.
func (a *App) Shim(args []string) int {
	if err := a.shim(args); err != nil {
		say(a.Stderr, "%s: %v\n", prog, err)
		return exitError
	}
	return exitOK
}

func (a *App) shim(args []string) error {
	g, _, cfgErr := a.loadGlobal()
	if cfgErr != nil {
		g = &config.Global{}
	}
	bin, err := a.realClaude(g)
	if err != nil {
		return err
	}
	env := a.Environ()
	if a.getenv(configDirEnv) != "" || a.getenv(disableEnv) == "1" {
		return a.passthrough(bin, args, env, cfgErr)
	}
	// Path rules live in the config, so a broken config could silently start a client folder on the default account.
	if cfgErr != nil {
		return fmt.Errorf("%w (fix the file, or set %s=1 to run claude unchanged)", cfgErr, disableEnv)
	}
	cwd, err := a.Getwd()
	if err != nil {
		return fmt.Errorf("get working dir: %w", err)
	}
	src, found, err := selectSource(g, cwd)
	if err != nil {
		return err
	}
	if !found {
		return a.Exec(bin, args, env)
	}
	eff, err := a.effectiveForSource(g, src)
	if err != nil {
		return err
	}
	if eff == nil {
		return a.Exec(bin, args, env)
	}
	rep, err := linker.Sync(eff.Main, eff.Dir, eff.Exclude.ByDir(), false)
	if err != nil {
		return err
	}
	a.warnConflicts(eff.Dir, rep.Conflicts)
	launchArgs, err := overlayArgs(eff, args)
	if err != nil {
		return err
	}
	return a.Exec(bin, launchArgs, launch.BuildEnv(env, eff.Dir, eff.Env))
}

// effectiveForSource resolves a path rule directly; a .clauderc must pass the trust check first.
func (a *App) effectiveForSource(g *config.Global, src source) (*config.Effective, error) {
	if src.rcPath == "" {
		return config.Resolve(g, &config.RC{Account: src.match.Account})
	}
	return a.effectiveFor(g, src.rcPath)
}

// effectiveFor checks trust for rcPath, then resolves it; a nil result means the default account.
func (a *App) effectiveFor(g *config.Global, rcPath string) (*config.Effective, error) {
	tpath, err := trust.DefaultPath()
	if err != nil {
		return nil, err
	}
	store, err := trust.Load(tpath)
	if err != nil {
		return nil, err
	}
	st, err := store.Check(rcPath)
	if err != nil {
		return nil, err
	}
	switch st {
	case trust.Allowed:
	case trust.Changed:
		return nil, fmt.Errorf("%s changed since it was allowed. Review it, then run: %s allow %s", rcPath, prog, rcPath)
	default:
		return nil, fmt.Errorf("%s is not allowed. Review it, then run: %s allow %s", rcPath, prog, rcPath)
	}
	rc, err := config.LoadRC(rcPath)
	if err != nil {
		return nil, err
	}
	return config.Resolve(g, rc)
}

// passthrough runs the real claude unchanged, warning about a config error it can ignore.
func (a *App) passthrough(bin string, args, env []string, cfgErr error) error {
	if cfgErr != nil {
		say(a.Stderr, "%s: warning: %v\n", prog, cfgErr)
	}
	return a.Exec(bin, args, env)
}

func (a *App) warnConflicts(dir string, conflicts []string) {
	for _, c := range conflicts {
		say(a.Stderr, "%s: warning: %s is not a symlink, left untouched\n", prog, filepath.Join(dir, c))
	}
}

// overlayArgs merges the user's --settings over the account settings and writes the overlay file when the result is non-empty.
func overlayArgs(eff *config.Effective, args []string) ([]string, error) {
	rest, user, err := launch.ExtractUserSettings(args)
	if err != nil {
		return nil, err
	}
	settings := merge.Deep(merge.Copy(eff.Settings), user)
	if len(settings) == 0 {
		return rest, nil
	}
	merged, err := launch.MergedSettings(filepath.Join(eff.Main, mainSettingsName), settings)
	if err != nil {
		return nil, err
	}
	overlay := filepath.Join(eff.Dir, overlayFileName)
	if err := launch.WriteOverlay(overlay, merged); err != nil {
		return nil, err
	}
	return launch.BuildArgs(rest, overlay), nil
}

var errNoRC = errors.New("no .clauderc found in the current dir or its parents")
