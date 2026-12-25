# macops

**Single-binary macOS DevOps & developer local status hub — minimalist TUI + deterministic `--json` CLI, inspired by [Mole](https://github.com/tw93/mole).**

English | [简体中文](README.zh-CN.md)

[![CI](https://img.shields.io/github/actions/workflow/status/penghao/macops/ci.yml?branch=main&style=flat-square&label=CI)](.github/workflows/ci.yml)
[![Platform](https://img.shields.io/badge/Platform-macOS%20(arm64%20%7C%20amd64)-000000?style=flat-square&logo=apple&logoColor=white)](#quick-start)
[![Go](https://img.shields.io/badge/Go-1.24%2B-00ADD8?style=flat-square&logo=go&logoColor=white)](go.mod)
[![License: MIT](https://img.shields.io/badge/License-MIT-2ea44f?style=flat-square)](LICENSE)

---

## Why macops?

macOS engineers routinely jump across half a dozen terminal commands (`lsof`, `ps`, `~/.ssh/config`, `scutil`, `docker ps`, `brew services`) just to answer *"what's holding port 3000?"*, *"why is my proxy/DNS broken?"*, or *"did that tunnel die?"* — while one mistyped `kill -9` or unredacted proxy variable creates avoidable damage.

`macops` unifies all four local operational domains into one zero-daemon, zero-`sudo`-by-default static Go binary:

- **Ports (TCP & UDP)** — Inspect listening TCP and bound UDP sockets (`lsof` + `ps`), auto-detect owning Git repositories, Docker Compose projects, and common dev services (`postgres`, `redis`, `node`, `go`, `python`, `nginx`, etc.), and safely terminate runaway processes behind a 28-daemon system denylist.
- **SSH Tunnels** — Parse `~/.ssh/config` host and port-forward metadata (never opening private keys), discover active `-L`/`-R`/`-D` SSH processes, flag local port conflicts, and start/stop tunnels with `BatchMode=yes`.
- **Network & Proxies** — View active interfaces/VPN, macOS network services, system proxies (`scutil --proxy`), credential-redacted environment proxies, DNS resolvers (`scutil --dns`), custom `/etc/hosts` entries, TCP latency probes, and safe DNS cache flush previews.
- **Containers & Homebrew Services** — Monitor Docker, OrbStack, Colima, and Rancher Desktop containers alongside `brew services`, with bounded/live-following container logs and independent graceful degradation when runtimes are absent or stopped.
- **Interactive TUI + AI-Agent CLI** — Run `macops` on a TTY for a full-width 5-tab Bubble Tea dashboard (with auto-refresh, live log tailing, browser open, clipboard copy, and inline TCP check), or run `macops <subcommand> --json` for deterministic output with non-null `[]` arrays, explicit exit codes, and `--dry-run` previews.

---

## System Architecture

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/architecture/macops-architecture-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/architecture/macops-architecture-light.png">
  <img alt="macops System Architecture" src="docs/architecture/macops-architecture-light.png" width="100%">
</picture>

> Explore interactively in [`docs/architecture/macops-architecture.html`](docs/architecture/macops-architecture.html) · Vector SVGs: [Light](docs/architecture/macops-architecture-light.svg) | [Dark](docs/architecture/macops-architecture-dark.svg)

**At a Glance:**
- **Dual-Mode Interface Layer** — `internal/cli` (stdlib `flag`) and `internal/tui` (Bubble Tea + Lip Gloss) share one contract (`internal/model.Providers`), wired at startup in `cmd/macops/main.go`.
- **Zero-Dependency Domain Layer** — `internal/model`, `internal/execx`, `internal/ports`, `internal/tunnels`, `internal/netinfo`, and `internal/docker` use Go stdlib only, degrade independently when host runtimes are absent, and stay 100% offline-testable via `execx.MockRunner`.
- **Single Execution Boundary** — `internal/execx.OSRunner` is the sole `os/exec` site in the repository: explicit argv vectors (never `sh -c`), finite deadlines, isolated process groups (`Setpgid`), full `-pgid` cleanup on timeout/cancel, and `4 MiB` per-stream output caps.

---

## Core Workflow

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/architecture/macops-workflow.dark.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/architecture/macops-workflow.light.png">
  <img alt="macops Core Workflow" src="docs/architecture/macops-workflow.light.png" width="100%">
</picture>

> Explore interactively in [`docs/architecture/macops-workflow.html`](docs/architecture/macops-workflow.html) · Vector SVGs: [Light](docs/architecture/macops-workflow.light.svg) | [Dark](docs/architecture/macops-workflow.dark.svg)

1. **Invoke & Select Mode (`CLI / TUI Entry`)** — `cmd/macops` binds OS signals (`SIGINT`/`SIGTERM`), constructs `OSRunner` and the four providers, and launches the Bubble Tea TUI on an interactive TTY or dispatches CLI subcommands / non-TTY status snapshots.
2. **Validate & Enforce Guardrails (`Safety Guardrails` → `Dry-Run / Refused`)** — Before any side effect, `model.ValidateArgToken` rejects leading `-` flags and control characters, `model.CheckKillSafety` blocks PID `<= 1`, self PID, and 28 protected macOS daemons, and `--dry-run` returns a validated command preview without executing.
3. **Collect Across Domains (`Domain Providers` & `Config & Redact`)** — `CollectStatus` (or TUI async `tea.Cmd`) queries all four domains concurrently; read-only parsers read `~/.ssh/config` metadata (never private keys) and `/etc/hosts`, while `model.SanitizeProxyURL` / `model.SanitizeEnvValue` strip credentials (`user:pass@` → `***@`).
4. **Execute in Isolation (`execx.OSRunner` → `macOS Host CLIs`)** — Every external binary (`lsof`, `ps`, `kill`, `ssh`, `scutil`, `networksetup`, `dscacheutil`, `docker`, `brew`) runs with explicit argv, bounded `--timeout`, `Setpgid` process-group isolation, and output caps (plus `StreamRunner` for `docker logs -f`).
5. **Degrade Gracefully & Render (`TUI / JSON Output`)** — Missing binaries or stopped daemons degrade per domain (`StatusAvailable` / `StatusDegraded` / `StatusUnavailable`), empty slices normalize to `[]`, and responses render to the live TUI or deterministic JSON/text with explicit exit codes (`0`, `1`, `2`).

---

## Key Capabilities

### Operational Domains

| Domain | Inspects & Detects | Safe Actions (`--dry-run` supported) | Graceful Degradation |
|---|---|---|---|
| **Ports** (`internal/ports`) | Listening TCP & bound UDP sockets (`lsof` + `ps`), CWD Git repo, Docker Compose project, common dev services (`postgres`, `redis`, `node`, `go`, `python`, `nginx`, etc.) | `ports kill <pid>` (`SIGTERM`, optional `--force` `SIGKILL` gated by 28-process macOS denylist) | Non-root `lsof` reports user-owned ports calmly without requesting `sudo` |
| **Tunnels** (`internal/tunnels`) | `~/.ssh/config` host/forward metadata (depth `<= 3`, zero key reads), active `-L`/`-R`/`-D` SSH processes, local port conflicts | `tunnels start <alias>` (`BatchMode=yes`, `ExitOnForwardFailure=yes`), `tunnels stop <pid\|alias>` | Missing `~/.ssh/config` or zero tunnels returns clean empty state |
| **Network** (`internal/netinfo`) | Active interfaces/VPN, `networksetup` services, `scutil --proxy`, credential-redacted env proxies, `scutil --dns`, custom `/etc/hosts` | `net check <host:port>` (TCP latency probe via `net.Dialer`), `net dns-flush` (user-level `dscacheutil -flushcache` + copyable `sudo` hint) | Never spawns interactive `sudo`; surfaces `RequiresSudo` advisory cleanly |
| **Containers & Services** (`internal/docker`) | Docker / OrbStack / Colima / Rancher Desktop containers (auto-detected runtime & Compose labels) + `brew services` | `docker start\|stop\|restart <target>`, `docker logs <target> [--tail 1..1000]`, `docker brew start\|stop\|restart <name>` | `DockerStatus` and `BrewStatus` degrade independently when absent or stopped |

### Interactive TUI Keybindings

Launch with `macops` in any TTY (auto-refreshes every `3s` while idle, pausing automatically during modals, filters, confirmations, and live log streams):

| Key | Action |
|---|---|
| `1` – `5` | Jump directly to `Overview`, `Ports`, `Tunnels`, `Network`, or `Containers` |
| `Tab` / `Shift+Tab` or `h` / `←` / `→` | Cycle tabs forward / backward (`l` also advances on tabs 1–4) |
| `j` / `k` or `↓` / `↑` | Move selection cursor down / up |
| `Enter` | Toggle detail drawer (full argv, CWD, PPID, elapsed, forwards, ports) |
| `/` | Live substring filter on the active tab (`Enter` to apply, `Esc` to clear) |
| `a` | Toggle plain SSH hosts (`Tunnels`) or Apple mDNS/ARPA resolvers (`Network`) |
| `l` | Preview container logs in `Containers` tab (`j`/`k`/`PgUp`/`PgDn`/`g`/`G` scroll, `r` refresh, `f` toggle follow, `Esc`/`q`/`l` close) |
| `f` | Live-follow (`docker logs -f`) selected container in `Containers` tab (ring buffer capped at 5,000 lines) |
| `o` | Open `http://localhost:<port>` in default browser (`Ports` or `Tunnels` tab; respects `--dry-run`) |
| `c` | Copy contextual value to clipboard via `pbcopy` (`localhost` URL, DNS flush command, or container/service name) |
| `n` | Open inline TCP connectivity & latency check modal (auto-prefills selected port/tunnel) |
| `p` | Pause / resume automatic 3-second background refresh |
| `r` | Refresh all four domains asynchronously immediately |
| `x` | Contextual safe action with inline `[y/N]` confirmation (`y` confirms, `N`/`Enter`/`Esc` cancels):<br>• **Ports**: send `SIGTERM` (press `f` for two-step `SIGKILL`; protected system processes blocked immediately)<br>• **Tunnels**: start selected configured tunnel or stop active tunnel (plain SSH hosts refused safely)<br>• **Network**: flush/preview macOS DNS cache<br>• **Containers**: start/stop selected container or Homebrew service (press `r` on a running target to restart) |
| `Esc` | Close detail drawer, clear active filter, and dismiss banner notice |
| `?` | Toggle scrollable keyboard shortcuts help overlay (`j`/`k` scroll; `?`, `Esc`, or `q` closes) |
| `q` / `Ctrl+C` | Exit cleanly (`exit 0`) and cancel all in-flight provider contexts |

### CLI Reference

#### Global Flags

Global flags may appear before or after any subcommand (`--` ends flag parsing):

| Flag | Default | Description |
|---|---|---|
| `--json` | `false` | Emit deterministic JSON to `stdout` (empty arrays serialize as `[]`, never `null`). Errors emit `{"error":"...","code":"..."}` to `stdout`. |
| `--dry-run` | `false` | Validate inputs and safety rules, then preview mutating commands without side effects. |
| `--timeout <duration>` | `5s` | Override command execution timeout (must be `> 0`, e.g. `10s`). |
| `-v`, `--version` | — | Print version string (or `{"version":"..."}` with `--json`). |
| `-h`, `--help` | — | Show root or subcommand help (`macops help <subcommand>` also supported). |

#### Subcommands

```bash
# Default invocation: TUI on TTY; aggregated status on non-TTY or with --json
macops
macops --json

# Aggregated concurrent snapshot across all 4 domains
macops status [--json]

# Ports: inspect or quick-filter listening sockets and safely terminate dev processes
macops ports [list|<port|query>] [--json]
macops ports kill <pid> [--force] [--dry-run] [--json]

# Tunnels: active port forwards, configured tunnels (--all includes plain SSH hosts), conflicts, start/stop
macops tunnels [list] [--all] [--json]
macops tunnels start <alias> [--dry-run] [--json]
macops tunnels stop <pid|alias> [--dry-run] [--json]

# Network: active interfaces/VPN, services, proxies, primary DNS (--all includes mDNS/ARPA), /etc/hosts, TCP probe, DNS flush
macops net [status] [--all] [--json]
macops net check <host:port> [--json]
macops net dns-flush [--dry-run] [--json]

# Docker & Homebrew: containers, logs, container & brew service lifecycle
macops docker [list] [--json]
macops docker start|stop|restart <target> [--dry-run] [--json]
macops docker logs <target> [--tail 100] [--json]
macops docker brew start|stop|restart <name> [--dry-run] [--json]

# Version information
macops version [--json]
```

#### Exit Codes & JSON Error Codes

| Exit Code | Meaning | JSON `code` Values |
|---|---|---|
| `0` | Success (including `--help`, `--version`, and `--dry-run`) | — |
| `2` | Invalid arguments, unknown flag/command, or option-injection rejection | `invalid_input` |
| `1` | Policy refusal or runtime failure | `protected_process`, `not_found`, `not_available`, `permission_denied`, `conflict`, `confirmation_required`, `internal_error` |

### JSON & AI Coding Agent Integration

`macops` is built as a deterministic local inspection and action tool for shell pipelines and AI coding agents:

```bash
# 1. Inspect the entire local dev environment in one concurrent JSON call
macops status --json

# 2. Find which local process holds port 3000 (with Git repo & service context)
macops ports --json | jq '.entries[] | select(.port == 3000) | {port, pid, process_name, service, git_repo, protected}'

# 3. Preview terminating a runaway dev server before sending SIGTERM
macops ports kill 48210 --dry-run --json

# 4. Check for SSH tunnel port conflicts before starting a tunnel
macops tunnels --json | jq '{active: (.active | length), conflicts}'
macops tunnels start prod-db --dry-run --json

# 5. Verify local database reachability & latency
macops net check 127.0.0.1:5432 --json

# 6. Fetch bounded logs (clamped to 1..1000 lines) from a failing container
macops docker logs postgres-dev --tail 50 --json
```

Example `--json` error envelope (attempting to terminate `launchd` PID 1):

```json
{
  "error": "protected system process: pid 1 (launchd) cannot be terminated",
  "code": "protected_process"
}
```

### Security & Safety Guarantees

- **Zero `sudo` by default** — All inspections run unprivileged; `macops net dns-flush` executes user-level `dscacheutil -flushcache` and prints `dscacheutil -flushcache && sudo killall -HUP mDNSResponder` instead of spawning interactive `sudo`.
- **Zero SSH private key reads** — `internal/tunnels` reads only `~/.ssh/config` and safe relative `Include` files (bounded depth `<= 3`, skipping `id_*`, `*.pem`, `*.key`, and unsafe symlinks) and exposes only a boolean `has_identity_file`.
- **Automatic credential redaction** — Proxy URLs pass through `model.SanitizeProxyURL` (`user:pass@` → `***@`) and secret-like env keys (`SECRET`, `TOKEN`, `PASSWORD`, `PASSWD`, `*_KEY`) redact to `***`.
- **Protected macOS process denylist** — `model.CheckKillSafety` blocks PID `<= 1`, current `macops` PID, and 28 critical macOS daemons (`kernel_task`, `launchd`, `WindowServer`, `mDNSResponder`, `sshd`, `Dock`, `Finder`, etc.) before any signal or `--dry-run` approval.
- **Option-injection & timeout isolation** — `model.ValidateArgToken` rejects leading `-` flags and control characters; `execx.OSRunner` enforces finite deadlines, `Setpgid` process-group cleanup, and `4 MiB` output caps.
- **100% local & offline** — Zero telemetry, analytics, crash reporting, or update pings.

---

## Quick Start

### Prerequisites

- **macOS** (`darwin/arm64` or `darwin/amd64`)
- **Go 1.24+** (only needed for `go install` or building from source)
- Standard macOS utilities (`lsof`, `ps`, `ssh`, `scutil`, `networksetup`, `dscacheutil`)
- Optional: Docker / OrbStack / Colima / Rancher Desktop and Homebrew

### Install

```bash
# Homebrew (macOS)
brew install --cask penghao/tap/macops

# Optional short alias (mops -> macops)
ln -sf "$(brew --prefix)/bin/macops" "$(brew --prefix)/bin/mops"

# Or via Go toolchain (Go 1.24+)
go install github.com/penghao/macops/cmd/macops@latest
```

### Build, Test & Run from Source

```bash
git clone https://github.com/penghao/macops.git
cd macops

# Static analysis & offline race-checked unit tests
make vet
make test-race

# Build locally into bin/macops (or install into GOBIN / GOPATH/bin with `make install`)
make build
./bin/macops --version
```

### First Run

```bash
macops                  # Launch interactive 5-tab TUI
macops --dry-run        # Launch TUI with all mutating actions in preview mode
macops --timeout 10s    # Override default 5s subprocess timeout
macops status --json    # Full 4-domain snapshot for scripts / AI agents
```

### OS Permissions Note

- **No `sudo`, no Full Disk Access, no Accessibility/TCC prompts required.**
- Without `sudo`, macOS `lsof` returns sockets owned by the current user; `macops` displays a calm informational note rather than escalating privileges.
- Full system DNS cache flushing (`sudo killall -HUP mDNSResponder`) is never executed automatically — `macops net dns-flush` runs user-level `dscacheutil -flushcache` and gives you the exact copyable command (or press `c` in the `Network` tab).

---

## Project Structure

```text
.
├── cmd/macops/                       # Thin entrypoint: signal context, OSRunner & provider wiring
├── internal/
│   ├── execx/                        # Sole os/exec boundary (OSRunner, StreamRunner, Setpgid, MockRunner)
│   ├── model/                        # Shared domain types, provider interfaces, error codes & safety guardrails
│   ├── ports/                        # Listening TCP/UDP sockets, Git/Compose/service detection, safe kill
│   ├── tunnels/                      # ~/.ssh/config metadata parser, active tunnels, conflicts, start/stop
│   ├── netinfo/                      # Network interfaces/services, system/env proxies, DNS, /etc/hosts, TCP probe
│   ├── docker/                       # Docker/OrbStack/Colima/Rancher containers & Homebrew services
│   ├── cli/                          # Stdlib-flag CLI dispatcher, concurrent status collector, JSON/text renderers
│   └── tui/                          # Bubble Tea + Lip Gloss interactive 5-tab TUI & live log viewer
├── docs/
│   ├── SPEC.md                       # Architecture & engineering specification
│   └── architecture/                 # Interactive HTML & Light/Dark PNG/SVG architecture and workflow diagrams
├── .github/
│   ├── ISSUE_TEMPLATE/               # Bug report & feature request forms
│   ├── PULL_REQUEST_TEMPLATE.md      # PR verification & safety checklist
│   └── workflows/                    # CI (macOS vet/test-race/build) & GoReleaser release workflow
├── Makefile                          # build, install, test, test-race, vet, clean
├── .goreleaser.yaml                  # macOS release & Homebrew cask packaging
├── CONTRIBUTING.md                   # Contributor guide & package invariants
├── SECURITY.md                       # Vulnerability disclosure & host permission boundaries
└── LICENSE                           # MIT License
```

---

## Documentation, Contributing & Security

| Document | Purpose |
|---|---|
| [docs/SPEC.md](docs/SPEC.md) | Full architecture, provider contracts, and engineering invariants |
| [CONTRIBUTING.md](CONTRIBUTING.md) | Local development setup, dependency rules, and PR checklist |
| [SECURITY.md](SECURITY.md) | Private vulnerability reporting and host permission / privacy boundaries |
| [LICENSE](LICENSE) | MIT License |
