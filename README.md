# muster-tui

Check services and servers from your terminal. Filter by name, preview a deploy,
follow logs and see why a service failed. The [muster CLI](https://github.com/Muster-dev/muster)
runs the actual commands. The TUI supports keyboard and mouse input.

[Contribute](CONTRIBUTING.md) · [Issues](https://github.com/Muster-dev/muster-tui/issues) · [Release notes](CHANGELOG.md)

## Try it offline

```bash
muster-tui --demo
```

No project or server required. Use Enter to step through a sample deployment,
the left arrow to go back, `r` to start over and `q` to exit. From a source
checkout, run `go run . --demo`. In the app, open the command palette with
Ctrl+K and type `demo`.

## Install

```bash
go install github.com/Muster-dev/muster-tui@latest
```

or download a binary from
[Releases](https://github.com/Muster-dev/muster-tui/releases) (macOS and Linux,
amd64 and arm64), or build from source:

```bash
git clone https://github.com/Muster-dev/muster-tui.git
cd muster-tui
go build -o muster-tui .
```

Live project and fleet operations require [muster](https://github.com/Muster-dev/muster) on your `PATH` (and
Docker for the Docker screen). Use Go 1.25.5 or newer to build.

muster 0.7.0 or newer is recommended. With an older CLI, muster-tui still
works, but `explain`, `ask`, `restart` via the CLI, in-app hook approval and
the single-call deploy are hidden. It says so at startup; run `muster update`.
Rollouts (blue-green / canary) and Env & flags need muster 0.8; they're
detected from `muster --help` and say "needs muster 0.8" otherwise.

## Use

```bash
muster            # launches muster-tui when it's installed (tui_mode = go)
muster-tui        # or run it directly
muster-tui -C ~/src/acme-store
```

Switch back to the classic bash menus with `muster settings --global tui_mode bash`
(or in Settings → Global → Interactive UI).

### Commands (ctrl+k)

`ctrl+k` (or `/` or `:`) opens the palette. Type to fuzzy-search actions
("Deploy", "Logs", "Add server"…), servers ("Go to byricky"), services and
combinations ("deploy byr" → Deploy byricky). You can also type a command as
words; `/deploy` works too. Tab completes services, servers and containers,
and anything it doesn't recognise gets a "did you mean" you accept with Tab.
Your last commands are listed first.

macOS terminals keep ⌘K for themselves (Terminal and iTerm2 clear the screen),
so muster-tui can only see `ctrl+k`. If your terminal can forward ⌘K as
ctrl+k, it works too. In Ghostty that's `keybind = cmd+k=text:\x0b`.

| Command | What it does |
|---|---|
| `deploy` | Deploy everything (asks first, offers a dry run) |
| `deploy api web` | Deploy those services, in order |
| `dry-run` / `plan` | Show the plan, change nothing |
| `logs api` | Follow logs |
| `rollback api` | Roll back (asks first) |
| `restart web` | Restart via the stack (restart hook, k8s, compose, docker) or redeploy |
| `explain [api]` | Why the last deploy failed: Likely cause / Try, and a one-key fix |
| `ask [question]` | Muster Assistant (Fleet Cloud): explains failures, proposes actions you approve |
| `status` | Check health now |
| `open api` | Service detail |
| `history [api]` | Deploy timeline (versions, strategy, promote/abort) |
| `rollout [api]` | Rollout card: versions, traffic split, step, next gate (muster 0.8) |
| `promote api [--full]` | Continue a paused blue-green/canary rollout (asks next step or full) |
| `abort rollout api` | All traffic back to the stable version (asks first) |
| `env [staging]`, `flags [env]` | Config and secrets per environment (masked), feature flags |
| `flag toggle new_checkout [env]` | Flip a bool flag (asks first outside `local`) |
| `doctor [--fix]` | Diagnose and fix |
| `docker`, `images`, `volumes`, `prune` | Docker — works outside a project |
| `exec <container>` | Shell inside a container |
| `servers`, `server prod-1` | Your servers, one server's page |
| `ssh prod-1` | Shell on an SSH server (not offered for Fleet Cloud servers) |
| `pair prod-1` | Pair a server that runs muster (`muster fleet pair`) |
| `fleet deploy\|status\|test\|rollback [target]` | Fleet operations |
| `fleet add prod-1 deploy@10.0.0.5` | Add a server |
| `cloud login\|logout\|status` | Fleet Cloud |
| `setup` | Review the services found in this folder before creating muster.json |
| `demo` | Open the interactive sample tour |
| `settings [api]` | Edit global and project settings |
| `approve` | Review and approve changed hooks |
| `edit api [hook]` | Open a hook in `$EDITOR` |
| `cleanup` | Clean stuck processes and old logs |
| `retry`, `skip`, `abort` | Answer a failed deploy |
| `help`, `quit` | |

Filler words are fine (`logs for api`), so are unique prefixes (`dep api`).

### Keys

| Key | Everywhere |
|---|---|
| `ctrl+k` `/` `:` | Command palette (history in `~/.muster/tui_history`) |
| `?` | Help for the current screen |
| `↑` `↓` / `j` `k` | Move in lists · `Enter` opens |
| `Esc` | Close · cancel the running task · back |
| `ctrl+o` | Full-screen deploy log |
| `ctrl+c` | Close the popup · cancel the task · twice to quit |
| `q` | Back (quit on the home screen) |

Screen keys (also in `?`):

* **Project dashboard** — `f` filter, `Enter` keep filter, `Esc` clear, `g` / `G` first / last result, `v` preview service, `H` history, `L` logs. With a filter active, `d` on a service opens its details for review.
* **Deploy failure** — `r` retry · `b` rollback · `s` skip · `a` abort · `f` fix · `e` explain with AI, `←` `→` + Enter
* **Logs** — `/` search, `n`/`N`, `e`/`E` jump to errors, `L` level filter, `w` wrap, `y` copy, `End` follow
* **Docker** — `1`-`4` tabs, `l` logs, `r` restart, `s` stop/start, `x` shell, `d` remove, `p` pull, `P` prune
* **Servers** — `Enter` open, `d` deploy (asks first), `s` status, `t` test, `b` rollback, `p` pair, `a` add, `c` Fleet Cloud, `r` check now
* **Server** — `d` deploy, `s` status, `t` test, `b` rollback, `o` shell (SSH servers), `p` pair, `a` ask, `r` check again
* **Explain** — `f` apply the fix (asks first), `a` explain with AI, `l` logs, `d` deploy
* **Assistant** — `y`/`n` run or decline a proposed action, Enter sends a follow-up (empty finishes)
* **Service** — `d` deploy, `p` dry run, `l` logs, `b` rollback, `r` restart, `e` edit hook, `s` settings, `o` rollout; during a blue-green/canary rollout `p` promote, `a` abort, `w` watch
* **Rollout** — `p` promote (next step or full), `a` abort (asks, in red), `w` watch live, `r` refresh
* **Env & flags** — `e`/`E` environment, `tab` / `1`-`5` keys · flags · diff · history · check, `space` toggle a flag, `L` local override, `b` compare with, `s` show unchanged
* **Settings** — `[` `]` sections, Enter/Space edit, `←` `→` cycle, `J`/`K` reorder, `Ctrl+S` save, `e` `$EDITOR`
* **History** — `s` service, `f` result, `a` action filters · **Doctor** — `f` fix what you can

**Mouse:** click a row to select it, click again (or double-click) to open
it; the wheel scrolls lists, logs and the palette; footer hints, actions and
palette rows are clickable; a click outside a popup closes it. Mouse reporting
blocks the terminal's own text selection — hold Option (iTerm2, Terminal) or
Shift to select, or turn the mouse off with `--no-mouse`,
`MUSTER_TUI_MOUSE=off` or `"tui_mouse": "off"` in `~/.muster/settings.json`
(Settings → Global).

### Screens

* **Servers home** — in a folder without `muster.json`: every server with a
  live status (checked on open and every 30s), how it connects and how many
  services are healthy. With no servers either, a welcome offers Set up this
  folder, Add a server and Docker. Press `t` on the welcome screen for the guided tour.
* **Server** — one server: connection, how it runs (muster on the server, or
  hooks sent over SSH), its services, and big actions. Logs and Restart are
  shown disabled until muster has fleet commands for them.
* **Onboarding** — `setup` in a folder without `muster.json`: scan, review detected
  services with health checks and deploy order, customise, create, then
  press Enter for a dry run.
* **Dashboard** — health per service, last deploy, a short Servers section,
  recent activity and changes that need attention. A wide window adds details for the selected service or server.
* **Deploy** — step list with timings and streamed output; on failure the
  likely cause and what to try, and Retry / Rollback / Skip / Abort, plus
  Fix when muster has a safe one and Explain with AI when you're signed in
  to Fleet Cloud.
* **Hook approval** — when hooks changed since you approved them: the files,
  risky commands, and a coloured diff against the approved copy; Approve
  asks first, then runs `muster hooks approve --yes`.
* **Explain** — muster's offline explanation of the last failure.
* **Assistant** — the Muster Assistant (`muster ask`): streamed answers, the
  tools it reads, and actions that only run after you say yes.
* **Rollout** — a card per rollout: Canary · paused at 25%, stable vs
  candidate (version, image tag, pods, share), the traffic bar with the
  target marked when the effective share differs, step dots, the next gate
  and the last checks; promote, abort and a live watch.
* **Env & flags** — keys per environment (secrets only as
  `‹secret:fingerprint›`, never revealed), flags with toggles, a diff
  between environments, history and `env check`.
* **Service detail**, **Logs**, **Docker**, **Servers**, **History**,
  **Doctor**, **Settings** (global settings and every `muster.json` field,
  validated before saving; unknown keys and key order are kept).

## Headless and scripting

Use the CLI directly — it is the stable interface:

```bash
muster deploy --json            # NDJSON events
muster status --json
muster history --json --all
muster --minimal doctor         # plain text
MUSTER_TOKEN=… muster deploy api --json
```

## Auth

The CLI requires a token for every `--json` command. When `muster` launches
the TUI it creates an admin token named `muster-tui` and saves it with
`muster-tui --set-token`, so normally there's nothing to do. muster-tui
looks for it in `$MUSTER_TOKEN`, `~/.muster/tui/config.json`, then the
legacy `~/.muster-tui/config.json`. If none exists and the machine has no
tokens yet, muster-tui creates one itself. Otherwise it still opens (Docker,
settings and the project files work) and the suggestion bar explains how to
pair:

```bash
muster auth create muster-tui --scope admin
muster-tui --set-token <token>
```

muster-tui runs the CLI's token-checked commands one at a time: muster
0.5.x can corrupt `~/.muster/tokens/auth.json` when several `--json`
commands start at once (see [ENGINE-GAPS #0](docs/ENGINE-GAPS.md)). If it
finds that file empty, it restores the empty structure and pairs again.

## Environment

| Variable | Effect |
|---|---|
| `NO_COLOR` / `MUSTER_COLOR=never` | No colour (focus is marked with ▸ and brackets) |
| `MUSTER_THEME=light\|dark` | Skip terminal background detection |
| `MUSTER_BIN` | Path to the muster CLI |
| `MUSTER_DOCKER_BIN` | Path to docker |
| `MUSTER_TOKEN` | Token for `--json` commands |
| `VISUAL` / `EDITOR` | Editor for `edit` and Settings → `e` |

## Development

Start with the [contribution guide](CONTRIBUTING.md) for focused tests and snapshot review.

```bash
go vet ./...
go test ./...
go test ./internal/tui -update     # refresh golden snapshots
```

Architecture: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md). What the TUI
still needs from the CLI: [docs/ENGINE-GAPS.md](docs/ENGINE-GAPS.md).

## License

Apache 2.0 — see [LICENSE](LICENSE).
