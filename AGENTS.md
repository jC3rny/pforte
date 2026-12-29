# AGENTS.md

pforte is a terminal UI for the macOS pf firewall with automatic rollback. `cmd/pforte` is the UI and runs as the user. `cmd/pfortectl` is the helper that runs as root. The design and its reasons are in [docs/design.md](docs/design.md).

## Never on a developer machine

- No `sudo`, no root command of `pfortectl` (everything but `check`, `version` and `help`), no `pfctl` that loads, flushes, enables or disables. A mistake cuts the machine off from the network.
- No `make integration`, and never set the variables that make it run outside a GitHub runner.
- Allowed: `make check-pf`, which only parses.

## Commands

`make` is the only entry point, and `make help` lists the targets. Never call `go`, linters or scripts directly: the targets run them in pinned containers. After a change run `make lint test`, and on a Mac also `make build check-pf` when rendering changed. `make fresh` is the full gate without the layer cache.

## Layout and dependencies

| Path | Rule |
|---|---|
| `internal/rules`, `internal/render` | Pure: no files, no network, no clock. Standard library only |
| `internal/pf` | The only place that runs `pfctl`. No function may take the name of an anchor to change |
| `internal/helper/launchd` | The only place that runs `launchctl` |
| `internal/helper/host` | Paths, time limits, tools. Everything from outside comes in here, tests build their own |
| `internal/helper/<command>` | One package per command or concern |
| `internal/helper/report` | The JSON of `status` and the events of `apply --json`. Add fields freely, raise `Version` when one of `status` changes or goes away, give `apply` another flag when an event does |
| `internal/ui` | The UI. From `internal/helper` it may import only `report` |
| `internal/ui/privileged` | The only place of the UI that runs `sudo` |

- `pfortectl` uses the Go standard library and `internal/` only, not even `golang.org/x`. `make lint` checks it.
- A new command is an entry in `cmd/pfortectl/commands.go` and a package in `internal/helper`.

## Conventions

- Every source, script and build file starts with the SPDX and copyright lines of its neighbours.
- Tests live beside the code, need no pf and no network, and run on Linux. `internal/pf/pftest` stands in for `pfctl` as a real process.
- After a change of the rendering run `make golden` and review the diff.
- Error messages of the helper never repeat unchecked input. Text of other programs is cleaned before it reaches a terminal.
- Comments say why, not what. A change of behaviour updates README.md and docs/design.md too.
- Examples use `example.com`, `192.0.2.0/24`, `198.51.100.0/24`, `203.0.113.0/24` and `2001:db8::/32`. No e-mail addresses. Plain hyphens, no emojis.
- Commits follow Conventional Commits: `feat` and `fix` lead to a release.
- Everything is pinned: images by digest, actions by commit, tools and modules by version. The Go version is in `Dockerfile` and `go.mod`, keep both equal.

## Resolved (don't re-litigate)

- Two binaries, and no third-party code in the one that runs as root.
- JSON for the rules, because the standard library reads it.
- The anchor is `com.apple/900.pforte`. `/etc/pf.conf` is never edited.
- The snapshot for a rollback is the live state, not the confirmed rules.
- The watchdog decides alone about confirmation and expiry. A closed pipe is never consent.
- Replacing `/etc/pforte/rules.json` is the commit. `pforte.conf` is never read back as rules.
- pf is enabled with `pfctl -E` and released with its token, never switched with `-e` or `-d`.
- `boot` uses the stored addresses and no network.
- Dependency updates get a human look and no auto-merge, because the helper runs as root.
- The release pull request is opened with `GITHUB_TOKEN`, which starts no CI: close and reopen it. No personal token for it.

## Intentional limitations (don't fix)

- No default policy, and no rules per application.
- When both processes of an apply are killed, the next `apply`, `boot` or `refresh` rolls back. There is no third process.
- `pass` is final for the whole pf ruleset. The UI warns, it does not prevent.
- Open connections are ended only for `block` rules that cover a whole remote, because `pfctl -k` knows only addresses.
- Host names are resolved at `apply` and `refresh` only.
- `off` lasts until the next boot.
- The self-check looks at owner and mode, not at ACLs.
- No Developer ID signature, no notarization, no Homebrew tap.
