// Package cli implements the claude-switcher subcommands and the claude shim.
package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/lukaszraczylo/claude-switcher/internal/config"
	"github.com/lukaszraczylo/claude-switcher/internal/launch"
)

const (
	prog             = "claude-switcher"
	configDirEnv     = "CLAUDE_CONFIG_DIR"
	disableEnv       = "CLAUDE_SWITCHER_DISABLE"
	keychainPrefix   = "Claude Code-credentials-"
	keychainHashLen  = 8
	exitOK           = 0
	exitError        = 1
	exitUsage        = 2
	securityBin      = "security"
	credentialsFile  = ".credentials.json"
	defaultVersion   = "dev"
	overlayFileName  = ".switcher-settings.json"
	mainSettingsName = "settings.json"
)

// App holds the injected dependencies of every command.
type App struct {
	Stdout io.Writer
	Stderr io.Writer
	// Getwd returns the working directory.
	Getwd func() (string, error)
	// Environ returns the process environment as KEY=VALUE entries.
	Environ func() []string
	// Exec replaces the process with bin; tests record the call instead.
	Exec func(bin string, args, env []string) error
	// Keychain reports whether a Keychain item with the given service name exists. It never reads the secret.
	Keychain func(service string) (bool, error)
	// Self returns the path of this binary.
	Self func() (string, error)
	// Ping sends the adoption ping with the release version; nil sends nothing.
	Ping    func(version string)
	Version string
}

// Default returns an App wired to the real process, terminal and Keychain.
func Default(version string) *App {
	return &App{
		Stdout:   os.Stdout,
		Stderr:   os.Stderr,
		Getwd:    os.Getwd,
		Environ:  os.Environ,
		Exec:     launch.Exec,
		Keychain: keychainProbe(runtime.GOOS),
		Self:     os.Executable,
		Version:  version,
	}
}

// Shim runs the claude wrapper with the real process dependencies and returns the exit code.
func Shim(args []string) int { return Default(defaultVersion).Shim(args) }

// Run runs a claude-switcher subcommand with the real process dependencies and returns the exit code.
func Run(args []string) int { return Default(defaultVersion).Run(args) }

// keychainProbe returns the Keychain check for goos; only macOS has a Keychain.
func keychainProbe(goos string) func(string) (bool, error) {
	if goos == "darwin" {
		return securityProbe
	}
	return func(string) (bool, error) { return false, nil }
}

// securityProbe checks for a Keychain item by exit code only; it never asks security for the secret.
func securityProbe(service string) (bool, error) {
	//nolint:gosec // G204: fixed binary; service is a prefix plus a hex hash
	cmd := exec.Command(securityBin, "find-generic-password", "-s", service)
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return true, nil
	case errors.As(err, &ee):
		return false, nil
	default:
		return false, fmt.Errorf("run %s: %w", securityBin, err)
	}
}

// keychainService returns the Keychain service name Claude Code uses for an account dir.
func keychainService(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", dir, err)
	}
	sum := sha256.Sum256([]byte(abs))
	return keychainPrefix + hex.EncodeToString(sum[:])[:keychainHashLen], nil
}

// usageError marks a mistake in how a command was called; it maps to exit code 2.
type usageError struct{ err error }

func (e usageError) Error() string { return e.err.Error() }
func (e usageError) Unwrap() error { return e.err }

func usagef(format string, args ...any) error {
	return usageError{fmt.Errorf(format, args...)}
}

type command struct {
	run     func(*App, []string) error
	name    string
	usage   string
	summary string
}

func commands() []command {
	return []command{
		{(*App).cmdAdd, "add", "add <name> [--dir D] [--adopt]", "register an account and link it to the main dir"},
		{(*App).cmdRemove, "remove", "remove <name>", "unregister an account and keep its dir"},
		{(*App).cmdList, "list", "list", "list accounts with dir, existence and login state"},
		{(*App).cmdStatus, "status", "status", "show the account chosen for the current dir"},
		{(*App).cmdInit, "init", "init <account> [--force]", "write ./.clauderc and allow it"},
		{(*App).cmdAllow, "allow", "allow [path]", "trust a .clauderc (default: the nearest one)"},
		{(*App).cmdDeny, "deny", "deny [path]", "revoke trust for a .clauderc"},
		{(*App).cmdSync, "sync", "sync [name] [--all] [--dry-run]", "relink account dirs to the main dir"},
		{(*App).cmdDoctor, "doctor", "doctor", "check PATH, real claude, config and account dirs"},
		{(*App).cmdInstall, "install", "install [--bin-dir D]", "create the claude shim symlink"},
		{(*App).cmdVersion, "version", "version", "print the version"},
		{(*App).cmdHelp, "help", "help", "print this help"},
	}
}

// Run dispatches a subcommand and returns the exit code: 0 ok, 1 error, 2 usage.
func (a *App) Run(args []string) int {
	if len(args) == 0 {
		a.printHelp(a.Stderr)
		return exitUsage
	}
	for _, c := range commands() {
		if c.name != args[0] {
			continue
		}
		if a.Ping != nil && pingsFor(c.name, args[1:]) {
			a.Ping(a.Version)
		}
		err := c.run(a, args[1:])
		return a.report(c, err)
	}
	say(a.Stderr, "%s: unknown command %q\n", prog, args[0])
	a.printHelp(a.Stderr)
	return exitUsage
}

// pingsFor reports whether a command run counts as real use: not version, help or a help flag.
func pingsFor(name string, args []string) bool {
	if slices.Contains([]string{"version", "help"}, name) {
		return false
	}
	return !slices.ContainsFunc(args, func(arg string) bool { return arg == "-h" || arg == "--help" || arg == "-help" })
}

func (a *App) report(c command, err error) int {
	var ue usageError
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
		return exitOK
	case errors.As(err, &ue):
		say(a.Stderr, "%s: %v\nusage: %s %s\n", prog, err, prog, c.usage)
		return exitUsage
	default:
		say(a.Stderr, "%s: %v\n", prog, err)
		return exitError
	}
}

func (a *App) printHelp(w io.Writer) {
	say(w, "Usage: %s <command> [args]\n\nCommands:\n", prog)
	for _, c := range commands() {
		say(w, "  %-34s %s\n", c.usage, c.summary)
	}
}

func (a *App) cmdHelp(args []string) error {
	if len(args) > 0 {
		return usagef("help takes no arguments")
	}
	a.printHelp(a.Stdout)
	return nil
}

func (a *App) cmdVersion(args []string) error {
	if len(args) > 0 {
		return usagef("version takes no arguments")
	}
	say(a.Stdout, "%s %s\n", prog, a.Version)
	return nil
}

// parseFlags parses flags that can appear before or after positional arguments.
func parseFlags(fs *flag.FlagSet, args []string) ([]string, error) {
	fs.SetOutput(io.Discard)
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, err
			}
			return nil, usageError{err}
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos, nil
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
}

func (a *App) getenv(key string) string {
	prefix := key + "="
	for _, kv := range a.Environ() {
		if v, ok := strings.CutPrefix(kv, prefix); ok {
			return v
		}
	}
	return ""
}

func (a *App) loadGlobal() (*config.Global, string, error) {
	path, err := config.DefaultPath()
	if err != nil {
		return nil, "", err
	}
	g, err := config.LoadGlobal(path)
	if err != nil {
		return nil, "", err
	}
	return g, path, nil
}

// realClaude locates the real claude binary, skipping this wrapper.
func (a *App) realClaude(g *config.Global) (string, error) {
	self, err := a.Self()
	if err != nil {
		return "", fmt.Errorf("resolve self: %w", err)
	}
	configured, err := config.ExpandHome(g.ClaudeBin)
	if err != nil {
		return "", err
	}
	return launch.FindClaude(configured, self, a.getenv("PATH"))
}

func sortedAccounts(g *config.Global) []string {
	return slices.Sorted(maps.Keys(g.Accounts))
}

// say writes formatted output; a failed write to the terminal is not actionable.
func say(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}
