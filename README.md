# claude-switcher

claude-switcher selects a Claude Code account for each directory on macOS and Linux.

The nearest `.clauderc` file names the account. The main config dir, `~/.claude`, is the default account. Every other account is a dir, for example `~/.claude-work`. Most entries in that dir are symlinks to the main dir. Login state, session data and caches stay inside the account dir.

A symlink named `claude` points to the `claude-switcher` binary. It runs before the real `claude` on your PATH. It reads the `.clauderc`, links the account dir, sets `CLAUDE_CONFIG_DIR` and starts the real `claude`.

## Install

### Homebrew (macOS and Linux)

```sh
brew install --cask lukaszraczylo/taps/claude-switcher
claude-switcher install
```

On Linux without Homebrew, download the `claude-switcher-linux-<arch>.tar.gz` archive from the GitHub release and put `claude-switcher` in a dir on PATH.

### From source

Run this command in the repository:

```sh
make install
```

The command builds `bin/claude-switcher`, copies it to `~/.local/bin/claude-switcher` and runs `claude-switcher install`.

### Create the shim

The `install` subcommand creates the symlink `~/.local/share/claude-switcher/bin/claude`. The link points at the `claude-switcher` entry on PATH, such as `/opt/homebrew/bin/claude-switcher`, so a `brew upgrade` does not break it. The command prints a PATH line and does not edit your shell files.

Add the printed line to `~/.zshrc`, after any line that adds `~/.local/bin`. The shim dir must come first on PATH:

```sh
export PATH="$HOME/.local/share/claude-switcher/bin:$PATH"
```

Run `claude-switcher doctor` to check the setup. It reports whether the shim is the first `claude` on PATH, whether the real `claude` is found, whether the config parses and whether each account dir has conflicts.

Use `claude-switcher install --bin-dir DIR` to put the symlink in another dir.

## Add an account and log in

1. Register the account:

   ```sh
   claude-switcher add work
   ```

   The command saves the account in the config file and links `~/.claude-work` to `~/.claude`. Use `--dir DIR` to choose another dir.

2. Map folders to the account. Add `paths` to the account in the config file (see [Path rules](#path-rules)):

   ```yaml
   accounts:
     work:
       paths: ["~/projects/client"]
   ```

   Every dir below `~/projects/client` now uses the account. As an alternative, write a `.clauderc` in one dir with `claude-switcher init work`.

3. Run `claude` in a mapped dir, then run `/login` inside it.

You log in once for each account. Claude Code keeps the login with the account dir, so every mapped project dir uses the same login. On macOS the login is a Keychain item named after the account dir. On Linux it is the file `.credentials.json` in the account dir.

Account names match `^[a-z0-9][a-z0-9_-]{0,31}$`. The name `default` is reserved.

## The .clauderc file

A `.clauderc` is a YAML file. The shim uses the nearest one, starting in the current dir and going up. The keys are strict. An unknown key is an error.

```yaml
account: work            # required; "default" runs the plain main config
settings:                # optional; merged over the account settings
  model: opus
env:                     # optional; wins over the account env
  ANTHROPIC_LOG: debug
exclude:                 # optional; added to the account exclude lists
  skills: ["scratch-*"]
```

The account `default` starts the real `claude` unchanged.

## The config file

The config file is `~/.config/claude-switcher/config.yaml`. Set `CLAUDE_SWITCHER_CONFIG` to use another path.

```yaml
claude_bin: ~/.local/bin/claude   # optional; default is the first other claude on PATH
main: ~/.claude                   # optional; default ~/.claude
accounts:
  work:
    dir: ~/.claude-work           # optional; default ~/.claude-<name>
    exclude:                      # glob patterns on entry names
      skills: ["drop-*"]
      rules: ["legacy-*"]
      agents: []
      commands: []
    settings:                     # becomes a --settings overlay file
      enabledPlugins:
        work-plugin@market: true
    env:                          # added to the claude environment
      ANTHROPIC_LOG: info
    paths:                        # folders whose subtrees use this account
      - ~/projects/client
```

### Path rules

Each entry in `paths` is a folder, written as an absolute path or with `~/`. The account applies to the folder and to every dir below it. Path rules do not need `allow`, because you wrote the config file yourself.

The shim picks the account in this order:

1. The most specific source wins. A `.clauderc` in the rule folder or below it wins over the rule. A path rule wins over a `.clauderc` in a dir above the rule folder.
2. When two rules cover a dir, the longer folder wins.
3. When two accounts list the same folder, the launch stops with an error.

To keep one project on your personal account inside a mapped folder, put a `.clauderc` with `account: default` in that project and allow it.

### Exclude

The `exclude` lists apply to the entries inside `skills`, `rules`, `agents` and `commands`. Each pattern uses `path.Match` syntax. The account lists and the `.clauderc` lists are joined.

### Settings

When the merged settings are not empty, the shim writes `<account dir>/.switcher-settings.json` and starts `claude` with `--settings` and that path. For a key that holds a map, such as `enabledPlugins`, the shim merges the map with the value in the main `settings.json`. Claude Code replaces a top-level key from `--settings`, so the shim does the merge itself.

If you pass `--settings` to `claude`, the shim removes it from the arguments and merges its content over the account settings. Your values win.

### Environment

The shim adds the `env` entries to the environment of the real `claude`. It always sets `CLAUDE_CONFIG_DIR` to the account dir.

## Trust

A `.clauderc` can change settings and environment, so the shim runs only an allowed file. If the file is new or changed, the shim prints an error and exits with code 1. It does not fall back to another account.

```sh
claude-switcher allow [path]   # trust the file; default is the nearest .clauderc
claude-switcher deny [path]    # remove the trust
```

The trust list is `allowed.json` next to the config file. It stores a sha256 hash of each allowed file. `claude-switcher init` allows the file it writes.

## What is shared and what is account-scoped

For each entry in the main dir, the account dir holds one of these:

- A symlink to the same entry in the main dir. This is the default.
- A real dir for `skills`, `rules`, `agents` and `commands`. The dir holds one symlink for each entry that no exclude pattern matches.
- Nothing, if the name matches the account-scoped list.

The account-scoped patterns come from `AccountScoped` in `internal/linker/linker.go`:

```
.claude.json   .claude.json.*   backups   policy-limits.json*
remote-settings.json*   daemon*   *.lock   sessions   session-env
ide   statsig   cache   stats-cache.json   telemetry
mcp-needs-auth-cache.json   .switcher*   .credentials.json
```

The linker never deletes or overwrites a file that is not a symlink. If a real file sits where a link belongs, the shim prints `claude-switcher: warning:` with the path and starts `claude` anyway.

The shim syncs the account dir on every launch. Use `claude-switcher sync [name] [--all] [--dry-run]` to sync without launching. The `sync` subcommand uses the exclude lists from the config file only.

## Commands

```
add <name> [--dir D] [--adopt]     register an account and link it to the main dir
remove <name>                      unregister an account and keep its dir
list                               list accounts with dir, existence and login state
status                             show the account chosen for the current dir
init <account> [--force]           write ./.clauderc and allow it
allow [path]                       trust a .clauderc
deny [path]                        revoke trust for a .clauderc
sync [name] [--all] [--dry-run]    relink account dirs to the main dir
doctor                             check PATH, real claude, config and account dirs
install [--bin-dir D]              create the claude shim symlink
version                            print the version
help                               print the usage
```

Exit codes: 0 for success, 1 for an error, 2 for a usage error.

The `list` command shows the login state. It first checks for a regular `.credentials.json` file in the account dir. On macOS it then checks for the Keychain item `Claude Code-credentials-<first 8 hex characters of sha256(account dir)>`. It runs `security find-generic-password -s <service>` and uses only the exit code. It never reads the secret.

## Limits

- The shim runs only when you start `claude` from a shell that finds the shim first on PATH. An IDE extension that starts its own bundled `claude` bypasses the shim.
- If `CLAUDE_CONFIG_DIR` is already set, the shim starts the real `claude` unchanged. This also covers child processes of a running session.
- If `CLAUDE_SWITCHER_DISABLE=1` is set, the shim starts the real `claude` unchanged.
- Without a `.clauderc` or a path rule for the current dir, the shim starts the real `claude` unchanged.
- If the config file does not parse, the shim stops with an error. A path rule could otherwise start a client dir on the default account. Fix the file, or set `CLAUDE_SWITCHER_DISABLE=1`.
- The release build targets macOS and Linux on amd64 and arm64.
- Separate account dirs do not keep two Claude Console sign-ins without an API key apart. Claude Code stores that kind of sign-in outside the config dir.

## Development

```sh
make build      # bin/claude-switcher
make test       # go test -race -count=1 ./...
make lint       # golangci-lint run ./...
make snapshot   # goreleaser release --snapshot --clean
```

## Release

A push to `main` that changes Go code, `go.mod`, `go.sum` or `.goreleaser.yaml` starts the release workflow. The workflow uses `lukaszraczylo/shared-actions`. It computes the version from the commit subjects with `semver.yaml`:

- `feat:` starts a minor release.
- `fix:`, `chore:`, `docs:` and the other conventional types start a patch release.
- Only a `Semver-Major:` trailer line starts a major release.

GoReleaser then publishes the GitHub release, signs the checksum file with cosign and updates the cask in `lukaszraczylo/homebrew-taps`.

## Telemetry

Each `claude-switcher` command sends one anonymous adoption ping: project name, version and timestamp. It has a 2-second timeout and cannot block the command. The `claude` shim, `version`, `help` and the help flags send no ping.

To opt out, set `DO_NOT_TRACK=1`, `OSS_TELEMETRY_DISABLED=1` or `CLAUDE_SWITCHER_DISABLE_TELEMETRY=1`. See [oss-telemetry](https://github.com/lukaszraczylo/oss-telemetry#disabling-telemetry) for the wire format and source.

## License

MIT. See [LICENSE](LICENSE).
