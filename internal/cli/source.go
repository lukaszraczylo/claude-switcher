package cli

import (
	"path/filepath"

	"github.com/lukaszraczylo/claude-switcher/internal/config"
	"github.com/lukaszraczylo/claude-switcher/internal/pathx"
)

// source is what picked the account for a dir: a .clauderc or an account path rule.
type source struct {
	rcPath string
	match  config.PathMatch
}

// selectSource returns the nearest of the .clauderc and the path rule covering cwd.
// A .clauderc in the rule's own folder or below it wins, so one folder can opt out of a rule.
func selectSource(g *config.Global, cwd string) (source, bool, error) {
	rcPath, rcFound, err := config.FindRC(cwd)
	if err != nil {
		return source{}, false, err
	}
	m, ruleFound, err := config.MatchPath(g, cwd)
	if err != nil {
		return source{}, false, err
	}
	switch {
	case !rcFound && !ruleFound:
		return source{}, false, nil
	case !ruleFound:
		return source{rcPath: rcPath}, true, nil
	case !rcFound:
		return source{match: m}, true, nil
	}
	rcDir, err := pathx.Real(filepath.Dir(rcPath))
	if err != nil {
		return source{}, false, err
	}
	if pathx.Within(rcDir, m.Rule) {
		return source{match: m}, true, nil
	}
	return source{rcPath: rcPath}, true, nil
}
