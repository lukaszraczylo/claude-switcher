package trust

import (
	"os"
	"path/filepath"
	"testing"
)

func newRC(t *testing.T, dir, content string) string {
	t.Helper()
	p := filepath.Join(dir, ".clauderc")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func mustCheck(t *testing.T, s *Store, p string) Status {
	t.Helper()
	st, err := s.Check(p)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestStatusString(t *testing.T) {
	tests := []struct {
		want string
		s    Status
	}{
		{"not allowed", NotAllowed},
		{"allowed", Allowed},
		{"changed", Changed},
		{"unknown", Status(99)},
	}
	for _, tc := range tests {
		if got := tc.s.String(); got != tc.want {
			t.Errorf("Status(%d) = %q, want %q", tc.s, got, tc.want)
		}
	}
}

func TestDefaultPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_SWITCHER_CONFIG", "")
	got, err := DefaultPath()
	want := filepath.Join(home, ".config", "claude-switcher", "allowed.json")
	if err != nil || got != want {
		t.Fatalf("got %q, %v; want %q", got, err, want)
	}
	t.Setenv("CLAUDE_SWITCHER_CONFIG", filepath.Join(home, "x", "c.yaml"))
	got, _ = DefaultPath()
	if got != filepath.Join(home, "x", "allowed.json") {
		t.Fatalf("env override: got %q", got)
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	t.Run("missing file", func(t *testing.T) {
		s, err := Load(filepath.Join(dir, "none.json"))
		if err != nil || s == nil {
			t.Fatalf("got %v, %v", s, err)
		}
	})
	t.Run("bad json", func(t *testing.T) {
		p := filepath.Join(dir, "bad.json")
		if err := os.WriteFile(p, []byte("{nope"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(p); err == nil {
			t.Fatal("want error")
		}
	})
}

func TestLifecycle(t *testing.T) {
	root := t.TempDir()
	store := filepath.Join(root, "cfg", "allowed.json")
	rc := newRC(t, root, "account: work\n")
	s, err := Load(store)
	if err != nil {
		t.Fatal(err)
	}

	steps := []struct {
		do   func(t *testing.T)
		name string
		want Status
	}{
		{name: "initially not allowed", do: func(*testing.T) {}, want: NotAllowed},
		{name: "allow", do: func(t *testing.T) {
			if err := s.Allow(rc); err != nil {
				t.Fatal(err)
			}
		}, want: Allowed},
		{name: "content edit", do: func(t *testing.T) {
			if err := os.WriteFile(rc, []byte("account: other\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, want: Changed},
		{name: "re-allow", do: func(t *testing.T) {
			if err := s.Allow(rc); err != nil {
				t.Fatal(err)
			}
		}, want: Allowed},
		{name: "deny", do: func(t *testing.T) {
			if err := s.Deny(rc); err != nil {
				t.Fatal(err)
			}
		}, want: NotAllowed},
		{name: "deny again is idempotent", do: func(t *testing.T) {
			if err := s.Deny(rc); err != nil {
				t.Fatal(err)
			}
		}, want: NotAllowed},
	}
	for _, st := range steps {
		st.do(t)
		if got := mustCheck(t, s, rc); got != st.want {
			t.Fatalf("%s: got %v, want %v", st.name, got, st.want)
		}
	}
}

func TestPersistenceAndModes(t *testing.T) {
	root := t.TempDir()
	store := filepath.Join(root, "sub", "allowed.json")
	rc := newRC(t, root, "account: w\n")
	s, _ := Load(store)
	if err := s.Allow(rc); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(store)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("file mode %v", fi.Mode().Perm())
	}
	di, _ := os.Stat(filepath.Dir(store))
	if di.Mode().Perm() != 0o700 {
		t.Errorf("dir mode %v", di.Mode().Perm())
	}
	s2, err := Load(store)
	if err != nil {
		t.Fatal(err)
	}
	if got := mustCheck(t, s2, rc); got != Allowed {
		t.Fatalf("reloaded store: %v", got)
	}
	if err := s2.Deny(rc); err != nil {
		t.Fatal(err)
	}
	s3, _ := Load(store)
	if got := mustCheck(t, s3, rc); got != NotAllowed {
		t.Fatalf("deny not persisted: %v", got)
	}
}

func TestSymlinkCanonicalised(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	if err := os.MkdirAll(real, 0o700); err != nil {
		t.Fatal(err)
	}
	rc := newRC(t, real, "account: w\n")
	link := filepath.Join(root, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	fileLink := filepath.Join(root, "rclink")
	if err := os.Symlink(rc, fileLink); err != nil {
		t.Fatal(err)
	}

	s, _ := Load(filepath.Join(root, "allowed.json"))
	if err := s.Allow(filepath.Join(link, ".clauderc")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{rc, filepath.Join(link, ".clauderc"), fileLink} {
		if got := mustCheck(t, s, p); got != Allowed {
			t.Errorf("%s: got %v, want Allowed", p, got)
		}
	}
	if len(s.entries) != 1 {
		t.Errorf("want 1 canonical entry, got %v", s.entries)
	}
	if err := s.Deny(fileLink); err != nil {
		t.Fatal(err)
	}
	if got := mustCheck(t, s, rc); got != NotAllowed {
		t.Errorf("deny via symlink: %v", got)
	}
}

func TestMissingRCFile(t *testing.T) {
	root := t.TempDir()
	s, _ := Load(filepath.Join(root, "a.json"))
	missing := filepath.Join(root, ".clauderc")
	if _, err := s.Check(missing); err == nil {
		t.Error("Check: want error")
	}
	if err := s.Allow(missing); err == nil {
		t.Error("Allow: want error")
	}
}

func TestDenyDeletedFile(t *testing.T) {
	root := t.TempDir()
	rc := newRC(t, root, "account: w\n")
	s, _ := Load(filepath.Join(root, "a.json"))
	if err := s.Allow(rc); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(rc); err != nil {
		t.Fatal(err)
	}
	if err := s.Deny(rc); err != nil {
		t.Fatalf("deny of a deleted file must still work: %v", err)
	}
	if len(s.entries) != 0 {
		t.Errorf("entry left: %v", s.entries)
	}
}
