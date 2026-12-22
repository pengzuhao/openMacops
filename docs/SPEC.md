# macops — Architecture & Engineering Specification

> Open-source macOS DevOps / Developer local status hub written in Go.
> Single-binary CLI + minimalist full-width TUI, inspired by `tw93/mole`, installable via Homebrew.

---

## 1. Environment & Naming Verification

Verified on local development host (`darwin/arm64`):

| Check | Result |
|---|---|
| Go toolchain | `go1.26.1 darwin/arm64` (`go.mod` targets `go 1.24` for broad Homebrew compatibility) |
| Primary binary name | `macops` — no conflict in `PATH` (`command -v macops` -> none) |
| Optional short alias | `mops` — no conflict in `PATH` (`command -v mops` -> none; Homebrew formula may symlink `mops -> macops`) |
| Local macOS CLI probes | `/usr/sbin/lsof`, `/bin/ps`, `/usr/sbin/scutil`, `/usr/sbin/networksetup`, `/usr/bin/dscacheutil`, `/usr/bin/ssh`, `/usr/local/bin/docker`, `/opt/homebrew/bin/brew` |

Module path: `github.com/penghao/macops`

---

## 2. Product Positioning

`macops` gives macOS engineers a single, fast, zero-daemon, zero-sudo-by-default view and safe control plane over their local machine state across four operational domains:

1. **Ports** — What is listening on localhost/LAN, which repo/service owns it, and how to safely terminate runaway dev servers.
2. **Tunnels** — Configured SSH host/forward metadata and live SSH port-forward processes, with conflict detection and start/stop controls.
3. **Network** — Active macOS system proxies, sanitized env proxies, DNS resolvers, custom `/etc/hosts` entries, TCP reachability probes, and DNS cache flush preview.
4. **Containers & Services** — Docker / OrbStack / Colima containers and Homebrew background services, with graceful degradation when runtimes are absent or stopped.

It operates in two first-class modes from one static binary:
- **Interactive TUI** (`macops` on a TTY) — minimalist full-width engineering UI built with Bubble Tea + Lip Gloss.
- **Script & AI-Agent CLI** (`macops <subcommand> [--json] [--dry-run]`) — deterministic, machine-readable output suitable for shell pipelines and automation.

---

## 3. Core Domains

### 3.1 `ports` (`internal/ports`)

**Purpose:** Inspect macOS listening TCP sockets, enrich processes with developer context, and safely terminate processes.

**macOS Commands (no `sudo` required):**
- Listening sockets: `lsof -nP -iTCP -sTCP:LISTEN -F pcuLnPT`
  - Uses machine-parseable `-F` field output (`p` PID, `c` command, `u` UID, `L` login user, `f` FD, `P` protocol, `n` addr:port, `T` state) to avoid whitespace splitting bugs.
  - Exit code `1` with empty stdout means zero listening sockets (normal, not an error).
  - Running as non-root omits root-owned sockets on macOS; emit a `StatusDegraded` warning (`"running without root; system-owned sockets may be hidden"`) rather than demanding `sudo`.
- Process details: `ps -ww -o pid=,ppid=,user=,etime=,args= -p <pid1,pid2,...>`
  - First 4 whitespace fields (`pid`, `ppid`, `user`, `etime`) never contain spaces; the remainder of each line is the full untruncated `args` (`-ww`).
- Process CWD: `lsof -a -d cwd -F pn -p <pid1,pid2,...>`
  - Used for Git repo and Docker Compose detection.

**Auto-Detection Heuristics:**
- **Git repository:** Walk upward from process CWD (bounded depth, e.g. 12 levels, stopping at `$HOME` or `/`) looking for `.git` directory/file; report repo directory name. Never read `.git/config` credentials.
- **Docker Compose:** Check for `compose.yaml`, `compose.yml`, `docker-compose.yaml`, `docker-compose.yml` in CWD or detected repo root.
- **Common services:** Classify `postgres`, `redis`, `node`, `go`, `python`, `nginx`, `mysql`, `mongo`, `docker`, `caddy`, `java`, `ruby` from process name, command-line arguments, and well-known ports.

**Safe Kill Protocol:**
1. Validate PID (`> 0`) and look up live process metadata (`ps -ww -o pid=,user=,comm= -p <pid>`). Return `model.ErrNotFound` if process does not exist.
2. Call `model.CheckKillSafety(pid, processName, user)` **before** any signal or dry-run approval. Refuses PID `<= 1`, self PID (`os.Getpid()`), and all protected macOS system processes (`launchd`, `WindowServer`, `mDNSResponder`, `sshd`, etc.) with `model.ErrProtectedProcess`.
3. Default signal is `SIGTERM` (`model.SignalTerm`). Escalating to `SIGKILL` (`model.SignalKill`) requires `opts.ForceKill == true` (CLI `--force`; TUI two-step confirmation).
4. `--dry-run` performs all validation and safety checks, then returns `model.ActionResult{DryRun: true, Succeeded: true, CommandLine: ["kill", "-TERM", "<pid>"]}` without sending a signal.

---

### 3.2 `tunnels` (`internal/tunnels`)

**Purpose:** Inspect `~/.ssh/config` host/forward metadata and active SSH port-forward processes, detect local port conflicts, and start/stop tunnels safely.

**Strict Secret-Safety Boundary (HARD RULE):**
- **ONLY** read `~/.ssh/config` (and `Include` config files matched relative to `~/.ssh/`, bounded depth <= 3, skipping any file that looks like a key file).
- **NEVER** read, open, stat-dump, or print private key files (`IdentityFile` targets, `id_*`, `*.pem`, `*.key`), certificates, or `known_hosts` secrets.
- `model.SSHHostConfig` records only `HasIdentityFile bool` — never key material.

**Inspection Commands (no `sudo` required):**
- Config parser: Pure Go line-oriented parser for `Host` (ignoring wildcard-only `*`), `HostName`, `Port`, `User`, `ProxyJump`, `LocalForward`, `RemoteForward`, `DynamicForward`, `IdentityFile` (presence bool only), and `Include`.
- Active tunnels: `ps -ww -axo pid=,user=,etime=,command=`
  - Filter for `ssh` client processes (basename `ssh`, never `sshd`) with `-L`, `-R`, or `-D` forward flags (both attached `-L8080:127.0.0.1:80` and space-separated `-L 8080:127.0.0.1:80`).
- Conflict detection: Query listening TCP ports (`lsof -nP -iTCP -sTCP:LISTEN -F pcn`) and cross-check all configured/active `local` (`-L`) and `dynamic` (`-D`) bind ports. Flag `model.PortConflict` when another PID owns the bind port.

**Start / Stop Operations:**
- `Start(ctx, opts)`:
  - Validates `HostAlias` (non-empty, no leading `-` to prevent SSH option injection).
  - Resolves forwards (from `opts.Forwards` or `~/.ssh/config` entry).
  - Checks for local port conflicts; returns `model.ErrConflict` if occupied.
  - Builds `ssh -o ExitOnForwardFailure=yes -o BatchMode=yes -N -f <forward-flags...> -- <host_alias>`.
  - `BatchMode=yes` guarantees SSH never hangs waiting for an interactive passphrase/password prompt in background/CLI mode.
  - `--dry-run` validates and returns `ActionResult` preview without spawning `ssh`.
- `Stop(ctx, opts)`:
  - Resolves target active SSH tunnel by `PID` or `Alias`.
  - Verifies target is an active `ssh` client process and passes `model.CheckKillSafety`.
  - Sends `SIGTERM` (or previews on `--dry-run`).

---

### 3.3 `net` (`internal/netinfo`)

**Purpose:** Inspect macOS network services, system proxies, sanitized environment proxy variables, DNS resolvers, and custom `/etc/hosts` entries; run TCP connectivity checks and DNS flush previews.

**macOS Commands & Sources (no `sudo` required):**
- Network services: `networksetup -listallnetworkservices` (skip informational header line; strip leading `*` and mark `Disabled: true`).
- System proxies: `scutil --proxy` (parse `HTTPEnable`/`HTTPProxy`/`HTTPPort`, `HTTPSEnable`/`HTTPSProxy`/`HTTPSPort`, `SOCKSEnable`/`SOCKSProxy`/`SOCKSPort`, `ProxyAutoConfigEnable`/`ProxyAutoConfigURLString`, `ProxyAutoDiscoveryEnable`, `ExceptionsList`). Never expose proxy credentials.
- Environment proxies: Inspect `HTTP_PROXY`, `HTTPS_PROXY`, `ALL_PROXY`, `NO_PROXY`, `http_proxy`, `https_proxy`, `all_proxy`, `no_proxy`. **Every** value MUST pass through `model.SanitizeEnvValue` to redact embedded `user:pass@` URL credentials.
- DNS resolvers: `scutil --dns` (parse `resolver #N` blocks: `domain`, `search domain`, `nameserver`, `flags`, `reach`).
- `/etc/hosts`: Read-only parse; skip comments, blank lines, and default macOS entries (`127.0.0.1 localhost`, `255.255.255.255 broadcasthost`, `::1 localhost`) to present only custom developer entries.
- Connectivity / port check: Pure Go `net.Dialer` with `ctx` timeout dialing `net.JoinHostPort(host, port)` — returns reachability and latency in milliseconds.
- DNS flush (`FlushDNS(ctx, dryRun)`):
  - Full macOS DNS cache flush requires `dscacheutil -flushcache` (user-level) + `sudo killall -HUP mDNSResponder` (root-level).
  - With `dryRun == true`: returns exact command preview (`dscacheutil -flushcache` and `sudo killall -HUP mDNSResponder`) with `RequiresSudo: true`.
  - With `dryRun == false`: executes `dscacheutil -flushcache` via `execx.Runner`. **NEVER** invokes interactive `sudo` (which would hang TUI or non-interactive scripts). If `os.Geteuid() != 0`, sets `RequiresSudo: true` and returns a warning telling the user to run `sudo killall -HUP mDNSResponder` manually.

---

### 3.4 `docker` (`internal/docker`)

**Purpose:** Monitor Docker / OrbStack / Colima containers and Homebrew services, inspect port mappings, perform start/stop/restart actions, and fetch bounded container logs.

**Runtime Detection (no `sudo` required):**
1. Inspect `DOCKER_HOST` env var and `docker context show` output.
2. Check socket hints (`~/.orbstack/run/docker.sock`, `~/.colima/default/docker.sock`, `~/.rd/docker.sock`, `/var/run/docker.sock`).
3. Classify runtime as `orbstack`, `colima`, `docker-desktop`, `rancher-desktop`, `docker`, or `none`.

**Inspection Commands:**
- Containers: `docker ps -a --no-trunc --format '{{json .}}'` (NDJSON parsed via stdlib `encoding/json`). Parse `Ports` strings (e.g. `0.0.0.0:5432->5432/tcp`, `:::5432->5432/tcp`, `80/tcp`) into structured `model.PortMapping`. Extract `com.docker.compose.project` from `Labels` when present.
- Homebrew services: `brew services info --all --json` (JSON array; fallback to parsing tabular `brew services list` if older Homebrew does not support `--json`).

**Graceful Degradation (REQUIRED):**
- `DockerStatus` and `BrewStatus` are tracked **independently** inside `model.DockerSnapshot`:
  - If `docker` binary is missing (`LookPath` fails) or daemon is stopped/unreachable: `DockerStatus = StatusUnavailable`, `DockerMessage = "docker daemon is not running"` (or `"docker CLI not installed"`), `Containers = []model.Container{}`.
  - If `brew` binary is missing: `BrewStatus = StatusUnavailable`, `BrewMessage = "homebrew not installed"`, `BrewServices = []model.BrewService{}`.
  - Overall `Status`: `StatusAvailable` (both available), `StatusDegraded` (one available, one unavailable), `StatusUnavailable` (both unavailable). `List()` returns a valid snapshot and `nil` error in all missing/stopped scenarios so overview/TUI/JSON stay healthy.

**Actions:**
- `ContainerAction(ctx, target, action, dryRun)`: validates `target` (non-empty, no leading `-`) and `action` (`start|stop|restart`); runs `docker <action> <target>` or returns `ActionResult` preview on `--dry-run`.
- `ContainerLogs(ctx, opts)`: runs `docker logs --tail <N> <target>` where `N` defaults to `100` and is clamped to `[1, 1000]`.
- `BrewServiceAction(ctx, name, action, dryRun)`: validates `name` (non-empty, no leading `-`) and `action` (`start|stop|restart`); runs `brew services <action> <name>` or returns `ActionResult` preview on `--dry-run`.

---

### 3.5 `tui` & `cli` (`internal/tui`, `internal/cli`, `cmd/macops`)

#### CLI Design (`internal/cli`)
Zero-bloat subcommand parser using stdlib `flag` (no Cobra bloat unless strictly warranted; stdlib keeps binary small and fast).

**Global flags** (accepted before or after subcommand where practical):
- `--json` — emit deterministic JSON to `stdout` (empty slices serialized as `[]`, never `null`, where initialized). On error with `--json`, emit `{"error":"...","code":"..."}` to `stdout` and exit non-zero.
- `--dry-run` — preview any mutating operation without side effects.
- `--timeout <duration>` — override default command timeout (default `5s`).
- `--version` / `-v` — print version info.
- `-h` / `--help` — usage help.

**Subcommands:**
```text
macops                                       # Launch TUI on TTY; status summary on non-TTY
macops status [--json]                       # Aggregate snapshot of all 4 domains (concurrent)
macops ports [list] [--json]                 # List listening ports & processes
macops ports kill <pid> [--force] [--dry-run] [--json]
macops tunnels [list] [--json]               # List SSH configs, active tunnels & conflicts
macops tunnels start <alias> [--dry-run] [--json]
macops tunnels stop <pid|alias> [--dry-run] [--json]
macops net [status] [--json]                 # Network services, proxies, DNS, /etc/hosts
macops net check <host:port> [--json]        # TCP connectivity & latency check
macops net dns-flush [--dry-run] [--json]    # Flush/preview macOS DNS cache
macops docker [list] [--json]                # Containers + Homebrew services
macops docker start|stop|restart <target> [--dry-run] [--json]
macops docker logs <target> [--tail 100] [--json]
macops docker brew start|stop|restart <name> [--dry-run] [--json]
```

#### TUI Design (`internal/tui`)
Built with **Bubble Tea** (`github.com/charmbracelet/bubbletea`) + **Lip Gloss** (`github.com/charmbracelet/lipgloss`), inspired by `tw93/mole`:
- **Visual language:** Clean full-width minimalist engineering aesthetic — crisp header bar with active tab indicator, subtle muted borders, semantic status pills (`OK`, `WARN`, `OFF`, `PROTECTED`), compact aligned tables, contextual footer keybinding bar.
- **Tabs:** `Overview` (`1`) | `Ports` (`2`) | `Tunnels` (`3`) | `Network` (`4`) | `Containers` (`5`). Switch via `1`-`5`, `tab`/`shift+tab`, or `h`/`l`.
- **Keybindings:**
  - `j` / `k` (or `↓` / `↑`): move cursor
  - `/`: live substring filter on current tab (`Esc` clears/exits filter)
  - `r`: asynchronous refresh of active/all tabs (`tea.Cmd`, never blocking `Update()`)
  - `x`: contextual safe action with inline confirmation prompt:
    - Ports tab: kill selected process (`SIGTERM`, with optional second confirmation for `SIGKILL`; blocked immediately with notice if `Protected == true`)
    - Tunnels tab: start configured tunnel or stop active tunnel
    - Network tab: preview/run DNS flush (`--dry-run` respected globally)
    - Containers tab: start/stop selected container or Homebrew service
  - `?`: toggle help overlay
  - `q` / `ctrl+c`: clean exit (cancels in-flight contexts; zero goroutine leaks)
- **Responsiveness:** Handles `tea.WindowSizeMsg`, adapts column widths to terminal width without overflowing or wrapping awkwardly.

---

## 4. Engineering & Safety Rules

1. **Idiomatic Go & Minimal Dependencies:**
   - Domain packages (`internal/execx`, `internal/model`, `internal/ports`, `internal/tunnels`, `internal/netinfo`, `internal/docker`) MUST use **Go stdlib only**.
   - Only `internal/tui` adds Bubble Tea + Lip Gloss (+ optional Bubbles helpers).
2. **Mandatory Timeout & Mockable Runner (`internal/execx`):**
   - **NEVER** call `os/exec.Command` directly in domain packages.
   - **EVERY** external command MUST go through `execx.Runner` with explicit argument vectors (NEVER `sh -c <interpolated string>`).
   - `OSRunner` enforces `context.WithTimeout` (default `5s`), process-group cleanup (`Setpgid` + `SIGKILL` to `-pgid` on cancel), `WaitDelay`, and capped output buffers (`4 MiB`) so commands never hang or leak child processes/goroutines.
3. **Zero Goroutine Leaks:**
   - Every goroutine spawned for concurrent snapshot fetching or TUI commands MUST select on `ctx.Done()` or finish promptly when its `context.Context` is canceled.
   - All packages must pass `go test -race -count=1 ./...`.
4. **Zero Secret Leakage:**
   - Never read SSH private keys or dump `~/.ssh/id_*`.
   - Always sanitize proxy URLs via `model.SanitizeEnvValue`.
   - Never log or serialize credentials in `ActionResult`, errors, or `--json` output.
5. **Destructive Action Guardrails:**
   - All mutating operations MUST accept `dryRun bool` and return `model.ActionResult`.
   - All process kills MUST pass `model.CheckKillSafety`.
   - All external CLI arguments derived from user input (container names, brew service names, SSH aliases) MUST reject leading `-` (option injection) and control characters.
6. **Non-Null JSON Slices:**
   - Providers should initialize returned slices as non-nil (`[]T{}` instead of `nil`) where appropriate so `--json` emits `[]` consistently.

---

## 5. Package Layout & Phase 2 Strict File Ownership

```text
.
├── .gitignore                 # Phase 1 (architect) - frozen in Phase 2
├── go.mod                     # Phase 2: cli-tui-dev ONLY (for Bubble Tea / Lip Gloss)
├── go.sum                     # Phase 2: cli-tui-dev ONLY
├── docs/
│   └── SPEC.md                # Phase 1 (architect) - frozen in Phase 2
├── cmd/
│   └── macops/
│       └── main.go            # Phase 2: cli-tui-dev ONLY (wires providers after domain pkgs land)
└── internal/
    ├── execx/                 # Phase 1 (architect) - FROZEN in Phase 2
    │   ├── runner.go
    │   ├── mock.go
    │   └── runner_test.go
    ├── model/                 # Phase 1 (architect) - FROZEN in Phase 2
    │   ├── errors.go
    │   ├── types.go
    │   ├── safety.go
    │   ├── providers.go
    │   └── model_test.go
    ├── ports/                 # Phase 2: ports-dev ONLY
    ├── tunnels/               # Phase 2: net-tunnels-dev ONLY
    ├── netinfo/               # Phase 2: net-tunnels-dev ONLY
    ├── docker/                # Phase 2: docker-dev ONLY
    ├── cli/                   # Phase 2: cli-tui-dev ONLY
    └── tui/                   # Phase 2: cli-tui-dev ONLY
```

### Phase 2 Worker Ownership Table (ZERO Overlap)

| Worker | Exclusively Owned Paths | Dependencies Allowed | Must NOT Touch |
|---|---|---|---|
| `ports-dev` | `internal/ports/**` | Go stdlib, `internal/execx`, `internal/model` | `go.mod`, `go.sum`, `cmd/**`, `internal/{execx,model,tunnels,netinfo,docker,cli,tui}/**` |
| `net-tunnels-dev` | `internal/tunnels/**`, `internal/netinfo/**` | Go stdlib, `internal/execx`, `internal/model` | `go.mod`, `go.sum`, `cmd/**`, `internal/{execx,model,ports,docker,cli,tui}/**` |
| `docker-dev` | `internal/docker/**` | Go stdlib, `internal/execx`, `internal/model` | `go.mod`, `go.sum`, `cmd/**`, `internal/{execx,model,ports,tunnels,netinfo,cli,tui}/**` |
| `cli-tui-dev` | `internal/cli/**`, `internal/tui/**`, `cmd/macops/main.go`, `go.mod`, `go.sum` | Go stdlib, `internal/execx`, `internal/model`, Bubble Tea + Lip Gloss | `internal/{execx,model,ports,tunnels,netinfo,docker}/**` |

> **Important Integration Rule:**
> - During parallel Phase 2 development, `internal/cli` and `internal/tui` MUST depend ONLY on `internal/model` (accepting `model.Providers`) and `internal/execx`, tested with mock/fake providers.
> - Each domain package MUST export a clean constructor matching the exact contract below AND include a compile-time interface assertion (`var _ model.<X>Provider = (*Provider)(nil)`).
> - Once `ports-dev`, `net-tunnels-dev`, and `docker-dev` land their packages, `cli-tui-dev` performs the final ~15-line wiring in `cmd/macops/main.go`.

### Required Domain Constructor Contracts

```go
// internal/ports
func NewProvider(runner execx.Runner) *Provider
var _ model.PortsProvider = (*Provider)(nil)

// internal/tunnels
func NewProvider(runner execx.Runner, opts ...Option) *Provider
var _ model.TunnelsProvider = (*Provider)(nil)

// internal/netinfo
func NewProvider(runner execx.Runner, opts ...Option) *Provider
var _ model.NetProvider = (*Provider)(nil)

// internal/docker
func NewProvider(runner execx.Runner) *Provider
var _ model.DockerProvider = (*Provider)(nil)
```

Optional functional options (`Option`) in `internal/tunnels` and `internal/netinfo` allow injecting custom config/hosts paths and env lookups in unit tests (e.g., `WithSSHConfigPath`, `WithHostsPath`, `WithEnvLookup`) without touching the real host filesystem or environment.

---

## 6. Verification Checklist (All Phases)

- `go build ./...` succeeds with zero warnings/errors.
- `go test -race -count=1 ./...` passes with unit tests covering parsing, edge cases, graceful degradation, `--dry-run`, denylist enforcement, and secret redaction.
- `go vet ./...` reports zero issues.
- No direct `os/exec` usage outside `internal/execx`.
- No private key reads or unredacted proxy credentials anywhere in codebase or test outputs.
