// Command claude-switcher manages per-directory Claude Code accounts and acts as the claude shim.
package main

import (
	"os"
	"path/filepath"
	"time"

	"github.com/lukaszraczylo/claude-switcher/internal/cli"
	"github.com/lukaszraczylo/oss-telemetry"
)

const (
	telemetryProject = "claude-switcher"
	telemetryWait    = 2 * time.Second
)

var version = "dev"

func main() {
	app := cli.Default(version)
	if filepath.Base(os.Args[0]) == "claude" {
		os.Exit(app.Shim(os.Args[1:]))
	}
	app.Ping = func(v string) { telemetry.Send(telemetryProject, v) }
	code := app.Run(os.Args[1:])
	telemetry.Wait(telemetryWait)
	os.Exit(code)
}
