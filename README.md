# macops

**Single-binary macOS DevOps & developer local status hub — CLI + minimalist TUI, inspired by [Mole](https://github.com/tw93/mole).**

[![Go Version](https://img.shields.io/badge/Go-1.24%2B-00ADD8?logo=go&logoColor=white)](go.mod)
[![Platform](https://img.shields.io/badge/Platform-macOS%20(arm64%20%7C%20amd64)-000000?logo=apple&logoColor=white)](#installation)
[![License: MIT](https://img.shields.io/badge/License-MIT-green.svg)](LICENSE)

English | [简体中文](README.zh-CN.md)

---

`macops` gives macOS engineers a fast, zero-daemon, zero-`sudo`-by-default view and safe control plane over local machine state across four operational domains:

- **Ports** — Inspect listening TCP sockets (`lsof` + `ps`), auto-detect owning Git repositories, Docker Compose projects, and common dev services (`postgres`, `redis`, `node`, `go`, `python`, `nginx`, etc.), and safely terminate runaway processes.
- **Tunnels** — Parse `~/.ssh/config` host/forward metadata (never touching private keys), discover active SSH port-forward processes (`-L`/`-R`/`-D`), flag local port conflicts, and start/stop tunnels with `BatchMode=yes`.
- **Network** — Inspect macOS network services, system proxies (`scutil --proxy`), credential-redacted environment proxies, DNS resolvers (`scutil --dns`), custom `/etc/hosts` entries, TCP reachability/latency checks, and DNS cache flush previews.
- **Containers & Services** — Monitor Docker, OrbStack, Colima, and Rancher Desktop containers alongside Homebrew background services (`brew services`), with independent graceful degradation when runtimes are absent or stopped.

One static Go binary, two first-class modes:
1. **Interactive TUI** (`macops` on a TTY) — Full-width minimalist engineering dashboard built with Bubble Tea and Lip Gloss.
2. **Script & AI-Agent CLI** (`macops <subcommand> --json`) — Deterministic JSON output with non-null arrays (`[]`), explicit exit codes, and `--dry-run` previews for automation pipelines and AI coding agents.

---

## Architecture

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/architecture/macops-architecture-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/architecture/macops-architecture-light.png">
  <img alt="macops System Architecture" src="docs/architecture/macops-architecture-light.png" width="100%">
</picture>

> Explore the interactive diagram locally in [`docs/architecture/macops-architecture.html`](docs/architecture/macops-architecture.html) (or vector SVGs: [Light](docs/architecture/macops-architecture-light.svg) / [Dark](docs/architecture/macops-architecture-dark.svg)).

Key architectural invariants:
- **Zero third-party dependencies in domain packages** — `internal/model`, `internal/execx`, `internal/ports`, `internal/tunnels`, `internal/netinfo`, and `internal/docker` use Go stdlib only; Bubble Tea + Lip Gloss are isolated to `internal/tui`.
- **Single command-execution boundary** — Every external binary (`lsof`, `ps`, `kill`, `ssh`, `scutil`, `networksetup`, `dscacheutil`, `docker`, `brew`) runs through `internal/execx.OSRunner` with explicit argv vectors (never `sh -c`), finite timeouts, process-group cleanup (`Setpgid`), and 4 MiB output caps.
- **Clean provider contracts** — CLI and TUI depend solely on `internal/model.Providers`, keeping every domain independently testable offline via `execx.MockRunner`.

---

## Installation

### Homebrew (macOS)

```bash
brew install --cask penghao/tap/macops
```

Optional short alias (`mops` -> `macops`):

```bash
ln -sf "$(brew --prefix)/bin/macops" "$(brew --prefix)/bin/mops"
```

### Go Install

Requires Go 1.24+ on macOS:

```bash
go install github.com/penghao/macops/cmd/macops@latest
```

### Build from Source

```bash
git clone https://github.com/penghao/macops.git
cd macops
make install        # installs macops into GOBIN / GOPATH/bin
# or build locally into bin/macops:
make build && ./bin/macops --version
```

---

## Quick Start

### Interactive TUI

Run `macops` in any interactive terminal (pass `--dry-run` to preview every action safely inside the TUI):

```bash
macops
macops --dry-run
macops --timeout 10s
```

#### TUI Keybindings

| Key | Action |
|---|---|
| `1` – `5` | Jump directly to `Overview`, `Ports`, `Tunnels`, `Network`, or `Containers` |
| `Tab` / `Shift+Tab` or `h` / `←` / `→` | Cycle tabs forward / backward (`l` also advances on tabs 1–4) |
| `j` / `k` or `↓` / `↑` | Move selection cursor down / up |
| `Enter` | Toggle detail drawer (full argv, CWD, PPID, elapsed, forwards, ports) |
| `/` | Live substring filter on the active tab (`Enter` to apply, `Esc` to clear) |
| `a` | Toggle plain SSH hosts (Tunnels) or Apple mDNS/ARPA resolvers (Network) |
| `l` | Preview container logs in `Containers` tab (scrollable `j`/`k`/`g`/`G`, `r` refresh, `Esc`/`q`/`l` close) |
| `Esc` | Close detail drawer, clear active filter, and dismiss banner notice |
| `r` | Refresh all four domains asynchronously |
| `x` | Contextual safe action with inline `[y/N]` confirmation (`y` confirms, `N`/`Enter`/`Esc` cancels):<br>• **Ports**: send `SIGTERM` (press `f` for two-step `SIGKILL`; protected system processes are blocked immediately)<br>• **Tunnels**: start selected configured tunnel or stop active tunnel (plain SSH hosts without port forwards are refused safely)<br>• **Network**: flush/preview macOS DNS cache<br>• **Containers**: start/stop selected container or Homebrew service (press `r` on a running target to restart) |
| `?` | Toggle scrollable keyboard shortcuts help overlay (`j`/`k` scroll; `?`, `Esc`, or `q` closes) |
| `q` / `Ctrl+C` | Exit cleanly (`exit 0`) and cancel in-flight provider contexts |

---

### CLI Reference

#### Global Flags

Global flags may appear before or after the subcommand (`--` ends flag parsing):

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

# Tunnels: active port forwards, configured tunnels (--all includes plain SSH hosts), conflict checks, start/stop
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

---

### JSON & AI Coding Agent Integration

`macops` is designed as a safe, deterministic local inspection and action tool for shell pipelines and AI coding agents (Claude Code, Codex, Cursor, Gemini CLI, etc.):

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

Example `--json` error envelope (e.g., attempting to kill `launchd` PID 1):

```json
{
  "error": "protected system process: pid 1 (launchd) cannot be terminated",
  "code": "protected_process"
}
```

---

## Security & Safety Guarantees

`macops` treats local developer machines as high-trust environments and enforces defense-in-depth guardrails in code:

- **Zero `sudo` by default** — All inspections run unprivileged. Non-root `lsof` reports user-owned ports calmly with an informational note instead of escalating privileges. `macops net dns-flush` runs `dscacheutil -flushcache` and prints the exact copyable `dscacheutil -flushcache && sudo killall -HUP mDNSResponder` preview when non-root — it never spawns interactive `sudo`.
- **Zero SSH private key reads** — `internal/tunnels` reads only `~/.ssh/config` and safe relative `Include` files (bounded depth `<= 3`, skipping key-like filenames and unsafe symlinks). It never opens `IdentityFile` targets, `id_*`, `*.pem`, or `*.key` files and exposes only a boolean `has_identity_file`.
- **Automatic credential redaction** — Proxy environment variables (`HTTP_PROXY`, `HTTPS_PROXY`, `ALL_PROXY`, etc.) pass through `model.SanitizeProxyURL` / `model.SanitizeEnvValue`, stripping embedded `user:pass@` credentials to `***@` and redacting secret/token/password/key values to `***`.
- **Protected macOS system process denylist** — `model.CheckKillSafety` runs before any signal or `--dry-run` approval, refusing PID `<= 1`, the current `macops` PID, and 28 critical macOS daemons (`kernel_task`, `launchd`, `WindowServer`, `mDNSResponder`, `sshd`, `Dock`, `Finder`, etc.).
- **Mandatory `--dry-run` & option-injection validation** — Every mutating action supports `--dry-run` and validates user-supplied targets (`model.ValidateArgToken`) to reject leading `-` flags and control characters. SSH invocations pass `BatchMode=yes`, `ExitOnForwardFailure=yes`, and `-- <alias>`.
- **Timeout & process-group isolation** — `internal/execx.OSRunner` enforces finite deadlines (`--timeout`, default `5s`), isolates child processes in their own process group (`Setpgid: true`), kills the entire group (`-pgid`) on timeout/cancellation, and caps stdout/stderr at `4 MiB` each.

See [SECURITY.md](SECURITY.md) for vulnerability reporting and full host permission boundaries.

---

## Contributing

Contributions are welcome! Please read [CONTRIBUTING.md](CONTRIBUTING.md) for development setup, package boundaries, testing requirements (`go test -race -count=1 ./...`), and the PR checklist.

## License

MIT License — see [LICENSE](LICENSE) for details.
