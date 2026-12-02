// Package trust keeps a direnv-style allow-list of .clauderc files keyed by content hash.
package trust

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/lukaszraczylo/claude-switcher/internal/config"
)

// Status is the trust state of an rc file.
type Status int

// Trust states.
const (
	NotAllowed Status = iota
	Allowed
	Changed
)

// String returns a human-readable status.
func (s Status) String() string {
	switch s {
	case NotAllowed:
		return "not allowed"
	case Allowed:
		return "allowed"
	case Changed:
		return "changed"
	default:
		return "unknown"
	}
}

// Store maps canonical rc paths to the sha256 of their allowed content.
type Store struct {
	entries map[string]string
	path    string
}

// DefaultPath returns allowed.json next to the global config file.
func DefaultPath() (string, error) {
	cfg, err := config.DefaultPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(cfg), "allowed.json"), nil
}

// Load reads the store; a missing file yields an empty store.
func Load(path string) (*Store, error) {
	s := &Store{path: path, entries: map[string]string{}}
	data, err := os.ReadFile(path) //nolint:gosec // store path is the operator's own config location
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if err := json.Unmarshal(data, &s.entries); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if s.entries == nil {
		s.entries = map[string]string{}
	}
	return s, nil
}

// Check reports whether rcPath is allowed, changed since allowed, or unknown.
func (s *Store) Check(rcPath string) (Status, error) {
	key, sum, err := keyAndHash(rcPath)
	if err != nil {
		return NotAllowed, err
	}
	want, ok := s.entries[key]
	switch {
	case !ok:
		return NotAllowed, nil
	case want == sum:
		return Allowed, nil
	default:
		return Changed, nil
	}
}

// Allow records the current content hash of rcPath and saves.
func (s *Store) Allow(rcPath string) error {
	key, sum, err := keyAndHash(rcPath)
	if err != nil {
		return err
	}
	s.entries[key] = sum
	return s.save()
}

// Deny removes rcPath from the store and saves; the file may already be gone.
func (s *Store) Deny(rcPath string) error {
	key, err := canonical(rcPath)
	if errors.Is(err, os.ErrNotExist) {
		key, err = canonicalMissing(rcPath)
	}
	if err != nil {
		return err
	}
	delete(s.entries, key)
	return s.save()
}

func (s *Store) save() error {
	data, err := json.MarshalIndent(s.entries, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", s.path, err)
	}
	return config.WriteFileAtomic(s.path, append(data, '\n'))
}

func keyAndHash(rcPath string) (string, string, error) {
	key, err := canonical(rcPath)
	if err != nil {
		return "", "", err
	}
	data, err := os.ReadFile(key) //nolint:gosec // reading the rc file being trusted is the purpose
	if err != nil {
		return "", "", fmt.Errorf("read %s: %w", key, err)
	}
	sum := sha256.Sum256(data)
	return key, hex.EncodeToString(sum[:]), nil
}

func canonical(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", p, err)
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("resolve symlinks of %s: %w", abs, err)
	}
	return real, nil
}

// canonicalMissing resolves the parent dir so a deleted rc still maps to its stored key.
func canonicalMissing(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", p, err)
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		return "", fmt.Errorf("resolve symlinks of %s: %w", filepath.Dir(abs), err)
	}
	return filepath.Join(dir, filepath.Base(abs)), nil
}
