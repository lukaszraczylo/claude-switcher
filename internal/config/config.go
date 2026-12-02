// Package config loads claude-switcher's global config and per-directory .clauderc files.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"

	"go.yaml.in/yaml/v3"

	"github.com/lukaszraczylo/claude-switcher/internal/merge"
	"github.com/lukaszraczylo/claude-switcher/internal/pathx"
)

// Exclude lists entry-name globs left out of an account's shared directories.
type Exclude struct {
	Skills   []string `yaml:"skills,omitempty"`
	Rules    []string `yaml:"rules,omitempty"`
	Agents   []string `yaml:"agents,omitempty"`
	Commands []string `yaml:"commands,omitempty"`
}

// ByDir returns the exclude lists keyed by directory name.
func (e Exclude) ByDir() map[string][]string {
	return map[string][]string{
		"skills":   e.Skills,
		"rules":    e.Rules,
		"agents":   e.Agents,
		"commands": e.Commands,
	}
}

// Account is one registered account in the global config.
type Account struct {
	Settings map[string]any    `yaml:"settings,omitempty"`
	Env      map[string]string `yaml:"env,omitempty"`
	Dir      string            `yaml:"dir,omitempty"`
	Paths    []string          `yaml:"paths,omitempty"` // folders whose subtrees use this account without a .clauderc
	Exclude  Exclude           `yaml:"exclude,omitempty"`
}

// Global is the user-level config file.
type Global struct {
	Accounts  map[string]Account `yaml:"accounts,omitempty"`
	ClaudeBin string             `yaml:"claude_bin,omitempty"`
	Main      string             `yaml:"main,omitempty"`
}

// RC is the content of a .clauderc file.
type RC struct {
	Settings map[string]any    `yaml:"settings,omitempty"`
	Env      map[string]string `yaml:"env,omitempty"`
	Account  string            `yaml:"account"`
	Exclude  Exclude           `yaml:"exclude,omitempty"`
}

// Effective is an account resolved against its .clauderc, with absolute paths.
type Effective struct {
	Settings map[string]any
	Env      map[string]string
	Name     string
	Dir      string
	Main     string
	Exclude  Exclude
}

// DefaultAccount names the main ~/.claude config; it needs no account directory.
const DefaultAccount = "default"

// RCName is the per-directory config file name.
const RCName = ".clauderc"

// ConfigEnv overrides the global config path.
const ConfigEnv = "CLAUDE_SWITCHER_CONFIG"

const (
	dirMode  = 0o700
	fileMode = 0o600
)

var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// DefaultPath returns $CLAUDE_SWITCHER_CONFIG, else ~/.config/claude-switcher/config.yaml.
func DefaultPath() (string, error) {
	if p := os.Getenv(ConfigEnv); p != "" {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}
	return filepath.Join(home, ".config", "claude-switcher", "config.yaml"), nil
}

// LoadGlobal reads the global config; a missing file yields an empty Global.
func LoadGlobal(path string) (*Global, error) {
	data, err := os.ReadFile(path) //nolint:gosec // path is the operator's own config location
	if errors.Is(err, os.ErrNotExist) {
		return &Global{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	var g Global
	if err := strictDecode(data, &g); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	for name, a := range g.Accounts {
		a.Settings = toMap(a.Settings)
		g.Accounts[name] = a
	}
	return &g, nil
}

// Save writes the config atomically with mode 0600 in a 0700 directory.
func (g *Global) Save(path string) error {
	data, err := yaml.Marshal(g)
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	return WriteFileAtomic(path, data)
}

// MainDir returns the expanded main config directory.
func (g *Global) MainDir() (string, error) {
	if g.Main == "" {
		return ExpandHome("~/.claude")
	}
	return ExpandHome(g.Main)
}

// AccountDir returns the expanded directory for the named account.
func (g *Global) AccountDir(name string) (string, error) {
	if d := g.Accounts[name].Dir; d != "" {
		return ExpandHome(d)
	}
	return ExpandHome("~/.claude-" + name)
}

// LoadRC reads a .clauderc strictly: unknown keys and an empty account are errors.
func LoadRC(path string) (*RC, error) {
	data, err := os.ReadFile(path) //nolint:gosec // rc path is chosen by the caller
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var rc RC
	if err := strictDecode(data, &rc); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if rc.Account == "" {
		return nil, fmt.Errorf("%s: account is required", path)
	}
	rc.Settings = toMap(rc.Settings)
	return &rc, nil
}

// FindRC walks up from start and returns the nearest .clauderc file.
func FindRC(start string) (string, bool, error) {
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", false, fmt.Errorf("resolve %s: %w", start, err)
	}
	for {
		p := filepath.Join(dir, RCName)
		fi, err := os.Stat(p)
		switch {
		case err == nil && fi.Mode().IsRegular():
			return p, true, nil
		case err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR):
			return "", false, fmt.Errorf("stat %s: %w", p, err)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false, nil
		}
		dir = parent
	}
}

// Resolve combines the registered account with rc; nil, nil means plain main config.
func Resolve(g *Global, rc *RC) (*Effective, error) {
	if rc.Account == "" {
		return nil, errors.New("account is required")
	}
	if rc.Account == DefaultAccount {
		return nil, nil
	}
	acct, ok := g.Accounts[rc.Account]
	if !ok {
		hint, _ := DefaultPath()
		return nil, fmt.Errorf("unknown account %q (not in %s; run: claude-switcher add %s)", rc.Account, hint, rc.Account)
	}
	mainDir, err := g.MainDir()
	if err != nil {
		return nil, err
	}
	dir, err := g.AccountDir(rc.Account)
	if err != nil {
		return nil, err
	}
	if mainDir, err = filepath.Abs(mainDir); err != nil {
		return nil, fmt.Errorf("resolve main dir: %w", err)
	}
	if dir, err = filepath.Abs(dir); err != nil {
		return nil, fmt.Errorf("resolve account dir: %w", err)
	}
	env := make(map[string]string, len(acct.Env)+len(rc.Env))
	for _, m := range []map[string]string{acct.Env, rc.Env} {
		for k, v := range m {
			env[k] = v
		}
	}
	return &Effective{
		Settings: merge.Deep(merge.Copy(acct.Settings), rc.Settings),
		Env:      env,
		Name:     rc.Account,
		Dir:      dir,
		Main:     mainDir,
		Exclude: Exclude{
			Skills:   union(acct.Exclude.Skills, rc.Exclude.Skills),
			Rules:    union(acct.Exclude.Rules, rc.Exclude.Rules),
			Agents:   union(acct.Exclude.Agents, rc.Exclude.Agents),
			Commands: union(acct.Exclude.Commands, rc.Exclude.Commands),
		},
	}, nil
}

// ValidateName checks an account name: ^[a-z0-9][a-z0-9_-]{0,31}$ and not "default".
func ValidateName(name string) error {
	if name == DefaultAccount {
		return fmt.Errorf("account name %q is reserved", name)
	}
	if !nameRE.MatchString(name) {
		return fmt.Errorf("invalid account name %q: must match %s", name, nameRE)
	}
	return nil
}

// ExpandHome expands a leading "~" or "~/" to the home directory.
func ExpandHome(p string) (string, error) {
	if p != "~" && !strings.HasPrefix(p, "~/") {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("expand %q: %w", p, err)
	}
	return filepath.Join(home, p[1:]), nil
}

// WriteFileAtomic writes data to path via a same-dir temp file and rename, mode 0600, parent 0700.
func WriteFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file in %s: %w", dir, err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // no-op after a successful rename
	if err := tmp.Chmod(fileMode); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod %s: %w", tmp.Name(), err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write %s: %w", tmp.Name(), err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close %s: %w", tmp.Name(), err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("rename to %s: %w", path, err)
	}
	return nil
}

func strictDecode(data []byte, out any) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	return dec.Decode(out)
}

func union(a, b []string) []string {
	if len(a)+len(b) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, s := range append(append([]string{}, a...), b...) {
		if _, dup := seen[s]; !dup {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	return out
}

// toMap normalises decoded YAML so every nested map is map[string]any, as merge.Deep requires.
func toMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	return normalize(m).(map[string]any)
}

func normalize(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = normalize(e)
		}
		return out
	case map[any]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[fmt.Sprint(k)] = normalize(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = normalize(e)
		}
		return out
	default:
		return v
	}
}

// PathMatch is the account path rule that covers a dir.
type PathMatch struct {
	Account string
	Rule    string // the rule's folder, with symlinks resolved
}

// MatchPath finds the most specific account path rule at or above dir.
// Two accounts claiming the same folder is an error, so a launch never guesses.
func MatchPath(g *Global, dir string) (PathMatch, bool, error) {
	cwd, err := pathx.Real(dir)
	if err != nil {
		return PathMatch{}, false, err
	}
	var best PathMatch
	for _, name := range sortedNames(g) {
		for _, p := range g.Accounts[name].Paths {
			rule, err := canonicalRule(p)
			if err != nil {
				return PathMatch{}, false, fmt.Errorf("account %q path %q: %w", name, p, err)
			}
			if !pathx.AtOrWithin(rule, cwd) || len(rule) < len(best.Rule) {
				continue
			}
			if rule == best.Rule && name != best.Account {
				return PathMatch{}, false, fmt.Errorf("path %s is claimed by accounts %q and %q", rule, best.Account, name)
			}
			best = PathMatch{Account: name, Rule: rule}
		}
	}
	return best, best.Account != "", nil
}

func canonicalRule(p string) (string, error) {
	e, err := ExpandHome(p)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(e) {
		return "", errors.New("must be absolute or start with ~/")
	}
	return pathx.Real(e)
}

func sortedNames(g *Global) []string {
	names := make([]string, 0, len(g.Accounts))
	for n := range g.Accounts {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}
