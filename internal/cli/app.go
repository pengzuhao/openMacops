package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/penghao/macops/internal/execx"
	"github.com/penghao/macops/internal/model"
)

// TUIConfig carries runtime configuration when launching the interactive TUI.
type TUIConfig struct {
	Providers model.Providers
	Runner    execx.Runner
	Version   string
	DryRun    bool
	Timeout   time.Duration
}

// App is the top-level CLI dispatcher for macops.
type App struct {
	Providers      model.Providers
	Runner         execx.Runner
	Version        string
	DefaultTimeout time.Duration
	Stdout         io.Writer
	Stderr         io.Writer
	IsTTY          func() bool
	RunTUI         func(ctx context.Context, cfg TUIConfig) error
}

// GlobalOptions holds flags accepted across all subcommands.
type GlobalOptions struct {
	JSON    bool
	DryRun  bool
	Timeout time.Duration
	Version bool
	Help    bool
}

// ErrorEnvelope is the deterministic JSON error payload emitted in --json mode.
type ErrorEnvelope struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

// NewApp creates an App wired to standard streams with sane defaults.
func NewApp(providers model.Providers, version string, runTUI func(ctx context.Context, cfg TUIConfig) error) *App {
	if strings.TrimSpace(version) == "" {
		version = "dev"
	}
	return &App{
		Providers:      providers,
		Version:        version,
		DefaultTimeout: execx.DefaultTimeout,
		Stdout:         os.Stdout,
		Stderr:         os.Stderr,
		IsTTY:          defaultIsTTY,
		RunTUI:         runTUI,
	}
}

func defaultIsTTY() bool {
	inInfo, err := os.Stdin.Stat()
	if err != nil || (inInfo.Mode()&os.ModeCharDevice) == 0 {
		return false
	}
	outInfo, err := os.Stdout.Stat()
	if err != nil || (outInfo.Mode()&os.ModeCharDevice) == 0 {
		return false
	}
	return true
}

func (a *App) stdout() io.Writer {
	if a.Stdout != nil {
		return a.Stdout
	}
	return os.Stdout
}

func (a *App) stderr() io.Writer {
	if a.Stderr != nil {
		return a.Stderr
	}
	return os.Stderr
}

func (a *App) defaultTimeout() time.Duration {
	if a.DefaultTimeout > 0 {
		return a.DefaultTimeout
	}
	return execx.DefaultTimeout
}

func (a *App) versionString() string {
	if strings.TrimSpace(a.Version) != "" {
		return a.Version
	}
	return "dev"
}

func (a *App) isTTY() bool {
	if a.IsTTY != nil {
		return a.IsTTY()
	}
	return defaultIsTTY()
}

// Run parses args, executes the requested command (or TUI), and returns a process exit code.
func (a *App) Run(ctx context.Context, args []string) int {
	if ctx == nil {
		ctx = context.Background()
	}

	opts := GlobalOptions{
		Timeout: a.defaultTimeout(),
	}

	// Scan global flags before the first subcommand, while preserving remaining args
	// so global flags can also appear after the subcommand or positional arguments.
	subcmd, rest, earlyJSON, err := parseLeadingGlobalFlags(args, &opts)
	if err != nil {
		// Honor --json even if it appeared anywhere in args when an error occurred.
		if earlyJSON || hasJSONFlag(args) {
			opts.JSON = true
		}
		return a.handleError(opts.JSON, err)
	}

	if opts.Version {
		if opts.JSON || hasJSONFlag(rest) {
			if err := a.writeJSON(map[string]string{"version": a.versionString()}); err != nil {
				return a.handleError(true, err)
			}
			return 0
		}
		fmt.Fprintf(a.stdout(), "macops %s\n", a.versionString())
		return 0
	}

	if opts.Help && subcmd == "" {
		a.printRootHelp()
		return 0
	}

	if subcmd == "help" {
		target := ""
		if len(rest) > 0 {
			target = rest[0]
		}
		a.printHelp(target)
		return 0
	}

	if subcmd == "" {
		if opts.Timeout <= 0 {
			return a.handleError(opts.JSON, fmt.Errorf("%w: --timeout must be > 0", model.ErrInvalidInput))
		}
		if !opts.JSON && a.isTTY() && a.RunTUI != nil {
			if err := a.RunTUI(ctx, TUIConfig{
				Providers: a.Providers,
				Runner:    a.Runner,
				Version:   a.versionString(),
				DryRun:    opts.DryRun,
				Timeout:   opts.Timeout,
			}); err != nil {
				return a.handleError(false, err)
			}
			return 0
		}
		// Non-TTY or --json bare invocation falls back to status summary.
		if err := a.runStatus(ctx, &opts, nil); err != nil {
			return a.handleError(opts.JSON, err)
		}
		return 0
	}

	// Ensure --json anywhere in args is honored for error reporting even if flag parsing fails.
	err = a.dispatch(ctx, subcmd, rest, &opts)
	if err != nil {
		if errors.Is(err, errHelpRequested) {
			return 0
		}
		if hasJSONFlag(args) {
			opts.JSON = true
		}
		return a.handleError(opts.JSON, err)
	}
	return 0
}

var errHelpRequested = errors.New("help requested")

func (a *App) dispatch(ctx context.Context, subcmd string, args []string, opts *GlobalOptions) error {
	switch subcmd {
	case "version":
		return a.runVersion(opts, args)
	case "status":
		return a.runStatus(ctx, opts, args)
	case "ports":
		return a.runPorts(ctx, opts, args)
	case "tunnels":
		return a.runTunnels(ctx, opts, args)
	case "net":
		return a.runNet(ctx, opts, args)
	case "docker":
		return a.runDocker(ctx, opts, args)
	case "kill":
		if len(args) > 0 {
			return fmt.Errorf("%w: 'kill' is a subcommand of 'ports' — try: macops ports kill %s", model.ErrInvalidInput, strings.Join(args, " "))
		}
		return fmt.Errorf("%w: 'kill' is a subcommand of 'ports' — try: macops ports kill <pid> [--force] [--dry-run]", model.ErrInvalidInput)
	default:
		return fmt.Errorf("%w: unknown command %q (run 'macops --help' for usage)", model.ErrInvalidInput, subcmd)
	}
}

// registerGlobalFlags registers global flags on a subcommand FlagSet while keeping
// values already parsed before the subcommand.
func registerGlobalFlags(fs *flag.FlagSet, opts *GlobalOptions) {
	fs.BoolVar(&opts.JSON, "json", opts.JSON, "emit deterministic JSON output")
	fs.BoolVar(&opts.DryRun, "dry-run", opts.DryRun, "preview mutating operations without side effects")
	fs.DurationVar(&opts.Timeout, "timeout", opts.Timeout, "command timeout duration (e.g. 5s)")
	fs.BoolVar(&opts.Help, "h", opts.Help, "show help")
	fs.BoolVar(&opts.Help, "help", opts.Help, "show help")
}

// parseLeadingGlobalFlags parses flags appearing before the first positional argument
// (the subcommand name), returning the subcommand and the remaining arguments.
func parseLeadingGlobalFlags(args []string, opts *GlobalOptions) (subcmd string, rest []string, sawJSON bool, err error) {
	fs := flag.NewFlagSet("macops", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	registerGlobalFlags(fs, opts)
	fs.BoolVar(&opts.Version, "version", opts.Version, "print version")
	fs.BoolVar(&opts.Version, "v", opts.Version, "print version")

	if err := fs.Parse(args); err != nil {
		return "", nil, opts.JSON, fmt.Errorf("%w: %v", model.ErrInvalidInput, err)
	}
	rem := fs.Args()
	if len(rem) == 0 {
		return "", nil, opts.JSON, nil
	}
	return rem[0], rem[1:], opts.JSON, nil
}

// parseInterspersed parses flags that may appear before, between, or after positional
// arguments, while respecting `--` as an explicit end-of-flags delimiter.
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var flagArgs []string
	var positionals []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positionals = append(positionals, args[i+1:]...)
			break
		}
		if strings.HasPrefix(arg, "-") && arg != "-" {
			name := strings.TrimLeft(arg, "-")
			hasEq := false
			if eq := strings.IndexByte(name, '='); eq >= 0 {
				name = name[:eq]
				hasEq = true
			}
			f := fs.Lookup(name)
			if f == nil {
				// Let fs.Parse produce a standard unknown-flag error.
				flagArgs = append(flagArgs, arg)
				continue
			}
			flagArgs = append(flagArgs, arg)
			if !hasEq && !isBoolFlag(f) {
				if i+1 < len(args) {
					i++
					flagArgs = append(flagArgs, args[i])
				}
			}
			continue
		}
		positionals = append(positionals, arg)
	}

	if err := fs.Parse(flagArgs); err != nil {
		return nil, fmt.Errorf("%w: %v", model.ErrInvalidInput, err)
	}
	return positionals, nil
}

func isBoolFlag(f *flag.Flag) bool {
	if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok {
		return bf.IsBoolFlag()
	}
	return false
}

func hasJSONFlag(args []string) bool {
	for _, a := range args {
		if a == "--" {
			break
		}
		if a == "--json" || a == "-json" || a == "--json=true" || a == "-json=true" {
			return true
		}
	}
	return false
}

func (a *App) validateGlobalTimeout(opts *GlobalOptions) error {
	if opts.Timeout <= 0 {
		return fmt.Errorf("%w: --timeout must be > 0", model.ErrInvalidInput)
	}
	return nil
}

func (a *App) withTimeout(ctx context.Context, opts *GlobalOptions) (context.Context, context.CancelFunc) {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = a.defaultTimeout()
	}
	return context.WithTimeout(ctx, timeout)
}

func (a *App) writeJSON(v any) error {
	enc := json.NewEncoder(a.stdout())
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func (a *App) handleError(jsonMode bool, err error) int {
	code := model.ErrorCode(err)
	if jsonMode {
		_ = a.writeJSON(ErrorEnvelope{
			Error: err.Error(),
			Code:  code,
		})
	} else {
		fmt.Fprintf(a.stderr(), "error: %s\n", err.Error())
	}
	if errors.Is(err, model.ErrInvalidInput) {
		return 2
	}
	return 1
}

func (a *App) printHelp(topic string) {
	switch topic {
	case "version":
		fmt.Fprint(a.stdout(), `Usage: macops version [--json]

Print macops version information.

Global Flags:
  --json               Emit deterministic JSON output
  -h, --help           Show help
`)
	case "status":
		fmt.Fprint(a.stdout(), `Usage: macops status [flags]

Collect and display an aggregated status snapshot across all 4 domains
(ports, tunnels, network, docker/homebrew) concurrently.

Global Flags:
  --json               Emit deterministic JSON output
  --timeout duration   Override command timeout (default 5s)
  -h, --help           Show help
`)
	case "ports":
		fmt.Fprint(a.stdout(), `Usage:
  macops ports [list|<port|query>] [flags]
  macops ports kill <pid> [--force] [--dry-run] [flags]

Subcommands:
  list [query]         List listening TCP & UDP ports and owning processes (default)
  <port|query>         Quick-filter listening ports by port/PID or substring
  kill <pid>           Safely terminate a process (SIGTERM; --force for SIGKILL)

Flags:
  --force              Escalate kill signal from SIGTERM to SIGKILL
  --dry-run            Preview action without sending any signal
  --json               Emit deterministic JSON output
  --timeout duration   Override command timeout (default 5s)
  -h, --help           Show help
`)
	case "tunnels":
		fmt.Fprint(a.stdout(), `Usage:
  macops tunnels [list] [--all] [flags]
  macops tunnels start <alias> [--dry-run] [flags]
  macops tunnels stop <pid|alias> [--dry-run] [flags]

Subcommands:
  list                 List active tunnels, configured port forwards, and conflicts (default)
  start <alias>        Start a configured SSH port-forward tunnel
  stop <pid|alias>     Stop an active SSH port-forward tunnel by PID or alias

Flags:
  --all                Include plain SSH host aliases without port forwards
  --dry-run            Preview action without spawning or stopping ssh
  --json               Emit deterministic JSON output
  --timeout duration   Override command timeout (default 5s)
  -h, --help           Show help
`)
	case "net":
		fmt.Fprint(a.stdout(), `Usage:
  macops net [status] [--all] [flags]
  macops net check <host:port> [flags]
  macops net dns-flush [--dry-run] [flags]

Subcommands:
  status               Inspect active interfaces, services, proxies, DNS, and /etc/hosts (default)
  check <host:port>    Run TCP reachability and latency probe
  dns-flush            Flush user DNS cache and print/preview sudo mDNSResponder command

Flags:
  --all                Include Apple mDNS and reverse-ARPA resolvers with no nameservers
  --dry-run            Preview DNS flush commands without executing
  --json               Emit deterministic JSON output
  --timeout duration   Override command timeout (default 5s)
  -h, --help           Show help
`)
	case "docker":
		fmt.Fprint(a.stdout(), `Usage:
  macops docker [list] [flags]
  macops docker start|stop|restart <target> [--dry-run] [flags]
  macops docker logs <target> [--tail 100] [flags]
  macops docker brew start|stop|restart <name> [--dry-run] [flags]

Subcommands:
  list                 List Docker/OrbStack/Colima containers and Homebrew services (default)
  start|stop|restart   Control container lifecycle
  logs <target>        Fetch bounded container logs (--tail defaults to 100, max 1000)
  brew <action> <name> Control Homebrew background services (start|stop|restart)

Flags:
  --tail int           Number of log lines to fetch (default 100, range 1..1000)
  --dry-run            Preview mutating action without side effects
  --json               Emit deterministic JSON output
  --timeout duration   Override command timeout (default 5s)
  -h, --help           Show help
`)
	default:
		a.printRootHelp()
	}
}

func (a *App) printRootHelp() {
	fmt.Fprint(a.stdout(), `macops — macOS DevOps / Developer local status hub

Usage:
  macops                                       Launch TUI on TTY; status summary on non-TTY
  macops status [--json]                       Aggregate snapshot of all 4 domains
  macops ports [list|<port|query>] [--json]    List or quick-filter listening ports & processes
  macops ports kill <pid> [--force] [--dry-run] [--json]
  macops tunnels [list] [--all] [--json]       List SSH tunnels, configs & port conflicts
  macops tunnels start <alias> [--dry-run] [--json]
  macops tunnels stop <pid|alias> [--dry-run] [--json]
  macops net [status] [--all] [--json]         Interfaces, services, proxies, DNS, /etc/hosts
  macops net check <host:port> [--json]        TCP connectivity & latency check
  macops net dns-flush [--dry-run] [--json]    Flush/preview macOS DNS cache
  macops docker [list] [--json]                Containers + Homebrew services
  macops docker start|stop|restart <target> [--dry-run] [--json]
  macops docker logs <target> [--tail 100] [--json]
  macops docker brew start|stop|restart <name> [--dry-run] [--json]
  macops version [--json]                      Print version information

Global Flags:
  --json               Emit deterministic JSON output to stdout
  --dry-run            Preview mutating operations without side effects
  --timeout duration   Override command timeout (default 5s)
  -v, --version        Print version information
  -h, --help           Show help
`)
}
