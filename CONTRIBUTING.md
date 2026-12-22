# Contributing to macops

Thank you for your interest in contributing to `macops`! This guide covers local development setup, architecture rules, testing requirements, and our PR checklist.

---

## Prerequisites

- **macOS** (`darwin/arm64` or `darwin/amd64`)
- **Go 1.24+** (matches `go.mod`)
- Standard macOS utilities (`lsof`, `ps`, `ssh`, `scutil`, `networksetup`, `dscacheutil`)
- Optional for live integration testing: Docker / OrbStack / Colima and Homebrew

---

## Development Setup

```bash
git clone https://github.com/penghao/macops.git
cd macops

# Static analysis
make vet

# Full race-enabled test suite (required before every PR)
make test-race

# Build local binary into bin/macops
make build
./bin/macops --version
```

You can also run Go commands directly:

```bash
go vet ./...
go test -race -count=1 ./...
go build ./...
```

---

## Package Layout

```text
.
├── cmd/macops/           # Thin entrypoint: signal context, OSRunner & provider wiring
├── docs/
│   ├── SPEC.md           # Engineering specification
│   └── architecture/     # Archify architecture spec, interactive HTML, Light/Dark exports
└── internal/
    ├── execx/            # SOLE os/exec boundary (OSRunner, timeout, Setpgid, MockRunner)
    ├── model/            # Shared domain types, provider interfaces, error codes, safety guardrails
    ├── ports/            # Listening TCP sockets, Git/Compose/service detection, safe kill
    ├── tunnels/          # ~/.ssh/config metadata parser, active tunnels, conflicts, start/stop
    ├── netinfo/          # Network services, system/env proxies, DNS, /etc/hosts, TCP probe
    ├── docker/           # Docker/OrbStack/Colima containers & Homebrew services
    ├── cli/              # Stdlib-flag CLI dispatcher, concurrent status collector, JSON/text renderers
    └── tui/              # Bubble Tea + Lip Gloss interactive 5-tab TUI
```

---

## Engineering & Architecture Rules

Every contribution must uphold these invariants:

1. **Zero `os/exec` outside `internal/execx`**
   - Never import `os/exec` in `internal/ports`, `internal/tunnels`, `internal/netinfo`, `internal/docker`, `internal/cli`, `internal/tui`, or `internal/model`.
   - Route every external binary invocation through `execx.Runner` using explicit argument vectors (`Command{Name, Args}`). Never construct shell command strings (`sh -c`).
   - Verify with: `git grep 'os/exec'` (must match only `internal/execx/` and docs/tests referencing the rule).

2. **Minimal dependencies**
   - `internal/execx`, `internal/model`, `internal/ports`, `internal/tunnels`, `internal/netinfo`, `internal/docker`, and `internal/cli` MUST use **Go standard library only**.
   - Third-party UI packages (Bubble Tea, Lip Gloss) are restricted to `internal/tui`.

3. **Zero secret leakage & zero interactive `sudo`**
   - Never read SSH private keys (`IdentityFile` targets, `id_*`, `*.pem`, `*.key`).
   - Always sanitize proxy URLs and secret-like environment variables with `model.SanitizeProxyURL` / `model.SanitizeEnvValue`.
   - Never invoke interactive `sudo`.

4. **Safe mutations & graceful degradation**
   - All mutating operations must accept `dryRun bool` and return `model.ActionResult`.
   - All process kills must pass `model.CheckKillSafety`.
   - All user-supplied CLI tokens (aliases, container names, Homebrew service names) must pass `model.ValidateArgToken`.
   - Missing binaries or stopped daemons (e.g., Docker stopped, Homebrew absent) should degrade gracefully via `model.Availability` rather than crashing `status` or TUI views.

5. **Deterministic JSON & zero goroutine leaks**
   - Initialize slices as non-nil (`[]T{}`) so `--json` emits `[]` rather than `null`.
   - Every goroutine must exit promptly when its `context.Context` is canceled.

6. **Offline, deterministic tests**
   - Write unit tests using `execx.MockRunner` and provider options (`WithSSHConfigPath`, `WithHostsPath`, `WithEnvLookup`, etc.) so `go test -race -count=1 ./...` never depends on host daemons, live SSH servers, or network access.

---

## Pull Request Checklist

Before opening a pull request, verify every item below:

- [ ] `go vet ./...` passes with zero warnings.
- [ ] `go test -race -count=1 ./...` passes with 100% deterministic offline tests.
- [ ] `go build ./...` succeeds cleanly.
- [ ] No direct `os/exec` imports outside `internal/execx`.
- [ ] New mutating operations support `--dry-run`, input validation, and safety guardrails.
- [ ] New `--json` outputs serialize empty slices as `[]` and contain zero unredacted credentials.
- [ ] `README.md` and `README.zh-CN.md` are updated if CLI flags, subcommands, or TUI keybindings changed.
- [ ] Architecture diagram in `docs/architecture/` is updated if package boundaries or data flows changed (no raw Mermaid code blocks).
