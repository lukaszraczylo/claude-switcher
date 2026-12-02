// Package launch resolves the real claude binary and builds its launch arguments and environment.
package launch

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/lukaszraczylo/claude-switcher/internal/config"
	"github.com/lukaszraczylo/claude-switcher/internal/merge"
)

const (
	claudeName   = "claude"
	configDirEnv = "CLAUDE_CONFIG_DIR"
	settingsFlag = "--settings"
)

// FindClaude returns the configured claude path, or the first claude on pathEnv that is not self.
func FindClaude(configured, self, pathEnv string) (string, error) {
	if configured != "" {
		if !isExecutable(configured) {
			return "", fmt.Errorf("configured claude %q is not an executable file", configured)
		}
		return configured, nil
	}
	selfReal, err := filepath.EvalSymlinks(self)
	if err != nil {
		return "", fmt.Errorf("resolve self %q: %w", self, err)
	}
	for _, dir := range filepath.SplitList(pathEnv) {
		if dir == "" { // an empty entry means cwd to the shell; never trust it
			continue
		}
		cand := filepath.Join(dir, claudeName)
		if !isExecutable(cand) {
			continue
		}
		candReal, err := filepath.EvalSymlinks(cand)
		if err != nil || candReal == selfReal {
			continue
		}
		return cand, nil
	}
	return "", errors.New("no claude executable found on PATH other than this wrapper")
}

func isExecutable(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0o111 != 0
}

// MergedSettings pre-merges map-valued overlay keys with main's settings so --settings does not replace them wholesale.
func MergedSettings(mainSettingsPath string, overlay map[string]any) (map[string]any, error) {
	mainSettings := map[string]any{}
	data, err := os.ReadFile(mainSettingsPath) //nolint:gosec // G304: path is the user's own settings file
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, fmt.Errorf("read main settings: %w", err)
	default:
		if err := json.Unmarshal(data, &mainSettings); err != nil {
			return nil, fmt.Errorf("parse main settings %q: %w", mainSettingsPath, err)
		}
	}
	out := make(map[string]any, len(overlay))
	for k, ov := range overlay {
		om, ook := ov.(map[string]any)
		mm, mok := mainSettings[k].(map[string]any)
		if ook && mok {
			out[k] = merge.Deep(merge.Copy(mm), om)
			continue
		}
		out[k] = ov
	}
	return out, nil
}

// ExtractUserSettings removes --settings flags before a lone "--" from args and returns their merged content.
func ExtractUserSettings(args []string) (rest []string, user map[string]any, err error) {
	rest = make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			rest = append(rest, args[i:]...)
			break
		}
		var val string
		switch {
		case a == settingsFlag:
			if i+1 >= len(args) {
				return nil, nil, fmt.Errorf("%s requires a value", settingsFlag)
			}
			i++
			val = args[i] //nolint:gosec // G602: bounds checked above
		case strings.HasPrefix(a, settingsFlag+"="):
			val = strings.TrimPrefix(a, settingsFlag+"=")
		default:
			rest = append(rest, a)
			continue
		}
		parsed, err := parseSettingsValue(val)
		if err != nil {
			return nil, nil, err
		}
		user = merge.Deep(user, parsed)
	}
	return rest, user, nil
}

func parseSettingsValue(val string) (map[string]any, error) {
	data := []byte(val)
	if !strings.HasPrefix(strings.TrimSpace(val), "{") {
		var err error
		data, err = os.ReadFile(val) //nolint:gosec // G304: user-supplied --settings path
		if err != nil {
			return nil, fmt.Errorf("read --settings file: %w", err)
		}
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parse --settings: %w", err)
	}
	return m, nil
}

// WriteOverlay writes m as JSON to path with mode 0600 via config.WriteFileAtomic. The parent dir must exist.
func WriteOverlay(path string, m map[string]any) error {
	data, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("marshal overlay: %w", err)
	}
	if _, err := os.Stat(filepath.Dir(path)); err != nil { // WriteFileAtomic would create the dir
		return fmt.Errorf("overlay dir: %w", err)
	}
	return config.WriteFileAtomic(path, data)
}

// BuildArgs prepends --settings overlayPath to userArgs; an empty overlayPath returns userArgs unchanged.
func BuildArgs(userArgs []string, overlayPath string) []string {
	if overlayPath == "" {
		return userArgs
	}
	return append([]string{settingsFlag, overlayPath}, userArgs...)
}

// BuildEnv returns base with CLAUDE_CONFIG_DIR and extra keys replaced by the given values.
func BuildEnv(base []string, configDir string, extra map[string]string) []string {
	drop := make(map[string]struct{}, len(extra)+1)
	drop[configDirEnv] = struct{}{}
	for k := range extra {
		drop[k] = struct{}{}
	}
	out := make([]string, 0, len(base)+len(extra)+1)
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		if _, ok := drop[k]; !ok {
			out = append(out, kv)
		}
	}
	for k, v := range extra {
		if k != configDirEnv { // the account dir always wins
			out = append(out, k+"="+v)
		}
	}
	return append(out, configDirEnv+"="+configDir)
}

// Exec replaces the current process with bin, using bin as argv[0].
func Exec(bin string, args, env []string) error {
	//nolint:gosec // G204: bin is the resolved real claude
	if err := syscall.Exec(bin, append([]string{bin}, args...), env); err != nil {
		return fmt.Errorf("exec %q: %w", bin, err)
	}
	return nil
}
