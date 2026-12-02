// Package pathx compares filesystem paths after resolving symlinks.
package pathx

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Real returns p with symlinks resolved, resolving the nearest existing parent when p does not exist yet.
func Real(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", fmt.Errorf("resolve %q: %w", p, err)
	}
	r, err := filepath.EvalSymlinks(abs)
	if err == nil {
		return r, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("resolve %q: %w", p, err)
	}
	parent := filepath.Dir(abs)
	if parent == abs {
		return abs, nil
	}
	rp, err := Real(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(rp, filepath.Base(abs)), nil
}

// Within reports whether child lies strictly below parent. Both must be clean absolute paths.
func Within(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// AtOrWithin reports whether child equals parent or lies below it.
func AtOrWithin(parent, child string) bool {
	return parent == child || Within(parent, child)
}
