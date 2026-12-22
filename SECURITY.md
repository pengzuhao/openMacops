# Security Policy

## Supported Versions

`macops` is currently under active pre-1.0 development. Security fixes are applied to the `main` branch and the latest released tag.

| Version | Supported |
|---|---|
| `main` / latest `v0.x` release | Yes |
| Older pre-releases | No |

---

## Reporting a Vulnerability

Please **do not** disclose security vulnerabilities in public GitHub issues.

Instead, report vulnerabilities privately through one of these channels:

1. **GitHub Security Advisories** (preferred): Open a private vulnerability report via the repository's **Security → Advisories → Report a vulnerability** workflow on `github.com/penghao/macops`.
2. **Direct maintainer contact**: If GitHub Security Advisories are unavailable, contact the repository maintainer directly via the profile email listed on GitHub (`penghao`).

Please include:
- A clear description of the vulnerability and affected package/command.
- Reproduction steps, sample input, or proof-of-concept.
- Potential impact (e.g., credential disclosure, privilege escalation, command/option injection, unintended process termination).

We aim to acknowledge reports within **72 hours** and provide a remediation timeline or fix promptly once reproduced.

---

## Host Permission & Privacy Boundaries

Because `macops` inspects local processes, SSH configuration, network state, and container runtimes on macOS, its security model relies on strict, auditable boundaries:

### 1. Privilege Model (Zero `sudo` by Default)
- `macops` runs with the invoking user's standard privileges and **never** invokes interactive `sudo` or requests privilege escalation.
- Running `lsof` without root omits root-owned sockets on macOS; `macops` surfaces a non-fatal warning (`StatusDegraded`) rather than asking for root.
- `macops net dns-flush` runs only user-level `dscacheutil -flushcache` and prints `sudo killall -HUP mDNSResponder` for the user to run manually when a full root-level flush is desired.

### 2. Filesystem & Secret Boundaries
- **Read-only host files accessed:**
  - `~/.ssh/config` and safe relative `Include` config files (bounded recursion depth `<= 3`; skips key-like filenames such as `id_*`, `*.pem`, `*.key`, `known_hosts`, and unsafe symlinks).
  - `/etc/hosts` (read-only parsing of custom developer entries).
  - Process CWD parent traversal (up to 12 levels, bounded at `$HOME` or `/`) using `stat` only to detect `.git` directories and Compose filenames — `macops` never reads `.git/config` credentials or `.env` files.
- **Explicitly forbidden reads:**
  - `macops` **never** opens, reads, or prints SSH private keys (`IdentityFile` targets, `id_*`, `*.pem`, `*.key`), certificates, or keychain items. `SSHHostConfig` exposes only `has_identity_file: bool`.
- **Credential redaction:**
  - Proxy environment variables (`HTTP_PROXY`, `HTTPS_PROXY`, `ALL_PROXY`, lowercase variants) are sanitized via `model.SanitizeProxyURL` (`user:pass@` -> `***@`).
  - Secret-like environment keys (`SECRET`, `TOKEN`, `PASSWORD`, `PASSWD`, `*_KEY`) are redacted to `***` via `model.SanitizeEnvValue`.

### 3. External Process Execution & Injection Prevention
- `internal/execx.OSRunner` is the **sole** package permitted to import `os/exec`.
- Commands are always executed with explicit argument vectors (never `sh -c` or shell interpolation).
- Every subprocess executes with a bounded context timeout (default `5s`), an isolated process group (`Setpgid: true`), full process-group termination (`SIGKILL` to `-pgid`) on timeout/cancellation, and a `4 MiB` cap per output stream.
- User-supplied tokens (SSH host aliases, container targets, Homebrew service names) are validated by `model.ValidateArgToken` to reject empty strings, leading `-` flags (option injection), and control characters. SSH commands additionally pass `--` before the host alias and set `BatchMode=yes` and `ExitOnForwardFailure=yes`.

### 4. Destructive Action Guardrails
- Process termination (`macops ports kill`, TUI `x`) validates live process metadata and enforces `model.CheckKillSafety` before sending any signal or approving `--dry-run`, blocking PID `<= 1`, self PID, and 28 protected macOS system processes (`kernel_task`, `launchd`, `WindowServer`, `mDNSResponder`, `sshd`, `Dock`, `Finder`, etc.).
- Default kill signal is `SIGTERM`; `SIGKILL` requires explicit escalation (`--force` in CLI, two-step `f` -> `y` confirmation in TUI).
- Every mutating command supports `--dry-run` to preview the exact action without side effects.

### 5. Network & Telemetry
- `macops` is **100% local and offline**: it sends zero telemetry, analytics, crash reports, or update pings.
- The only outbound network traffic `macops` ever initiates is explicitly requested by the user via `macops net check <host:port>` or `macops tunnels start <alias>`.
