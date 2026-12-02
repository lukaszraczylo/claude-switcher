package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lukaszraczylo/claude-switcher/internal/config"
)

type execCall struct {
	bin  string
	args []string
	env  []string
}

type harness struct {
	app      *App
	out      *bytes.Buffer
	errb     *bytes.Buffer
	keychain map[string]bool
	execErr  error
	home     string
	mainDir  string
	cfgPath  string
	cwd      string
	real     string
	self     string
	pathDir  string
	environ  []string
	execs    []execCall
}

// newHarness builds a fake HOME with a main dir, a fake real claude and a fake self binary.
func newHarness(t *testing.T) *harness {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	cfg := filepath.Join(home, "cfg", "config.yaml")
	t.Setenv(config.ConfigEnv, cfg)
	h := &harness{
		home:     home,
		mainDir:  filepath.Join(home, ".claude"),
		cfgPath:  cfg,
		cwd:      filepath.Join(home, "work"),
		pathDir:  filepath.Join(home, "realbin"),
		self:     filepath.Join(home, "shimbin", "claude-switcher"),
		out:      &bytes.Buffer{},
		errb:     &bytes.Buffer{},
		keychain: map[string]bool{},
	}
	h.real = filepath.Join(h.pathDir, "claude")
	writeExec(t, h.real, "#!/bin/sh\nexit 0\n")
	writeExec(t, h.self, "#!/bin/sh\nexit 0\n")
	mkdir(t, h.mainDir)
	mkdir(t, h.cwd)
	h.environ = []string{"PATH=" + h.pathDir, "HOME=" + home, "FOO=bar"}
	h.app = &App{
		Stdout:  h.out,
		Stderr:  h.errb,
		Getwd:   func() (string, error) { return h.cwd, nil },
		Environ: func() []string { return h.environ },
		Exec: func(bin string, args, env []string) error {
			h.execs = append(h.execs, execCall{bin, args, env})
			return h.execErr
		},
		Keychain: func(service string) (bool, error) { return h.keychain[service], nil },
		Self:     func() (string, error) { return h.self, nil },
		Version:  "1.2.3",
	}
	return h
}

func mkdir(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(p, 0o750); err != nil {
		t.Fatal(err)
	}
}

func write(t *testing.T, p, content string) {
	t.Helper()
	mkdir(t, filepath.Dir(p))
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeExec(t *testing.T, p, content string) {
	t.Helper()
	write(t, p, content)
	if err := os.Chmod(p, 0o700); err != nil { //nolint:gosec // test script must be executable
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	data, err := os.ReadFile(p) //nolint:gosec // test temp path
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func (h *harness) setAccounts(t *testing.T, accounts map[string]config.Account) {
	t.Helper()
	g := &config.Global{Accounts: accounts, Main: h.mainDir}
	if err := g.Save(h.cfgPath); err != nil {
		t.Fatal(err)
	}
}

func (h *harness) acctDir(name string) string { return filepath.Join(h.home, ".claude-"+name) }

func (h *harness) writeRC(t *testing.T, dir, content string) string {
	t.Helper()
	p := filepath.Join(dir, config.RCName)
	write(t, p, content)
	return p
}

func (h *harness) run(args ...string) int {
	h.out.Reset()
	h.errb.Reset()
	return h.app.Run(args)
}

func (h *harness) shim(args ...string) int {
	h.out.Reset()
	h.errb.Reset()
	h.execs = nil
	return h.app.Shim(args)
}

func (h *harness) mustRun(t *testing.T, args ...string) {
	t.Helper()
	if code := h.run(args...); code != 0 {
		t.Fatalf("%v exit %d, stderr: %s", args, code, h.errb)
	}
}

func envValue(env []string, key string) (string, bool) {
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, key+"="); ok {
			return v, true
		}
	}
	return "", false
}

func (h *harness) lastExec(t *testing.T) execCall {
	t.Helper()
	if len(h.execs) != 1 {
		t.Fatalf("exec calls = %d, want 1 (stderr: %s)", len(h.execs), h.errb)
	}
	return h.execs[0]
}

func assertContains(t *testing.T, got, want string) {
	t.Helper()
	if !strings.Contains(got, want) {
		t.Errorf("output %q does not contain %q", got, want)
	}
}

func assertEqualStrings(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

var errBoom = errors.New("boom")
