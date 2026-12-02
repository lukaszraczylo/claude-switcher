// Command claude-switcher manages per-directory Claude Code accounts and acts as the claude shim.
package main

import (
	"os"
	"path/filepath"

	"github.com/lukaszraczylo/claude-switcher/internal/cli"
)

var version = "dev"

func main() {
	app := cli.Default(version)
	if filepath.Base(os.Args[0]) == "claude" {
		os.Exit(app.Shim(os.Args[1:]))
	}
	os.Exit(app.Run(os.Args[1:]))
}
