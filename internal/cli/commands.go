package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"

	"github.com/penghao/macops/internal/model"
)

type containerLogsOutput struct {
	Target string `json:"target"`
	Tail   int    `json:"tail"`
	Logs   string `json:"logs"`
}

func (a *App) runVersion(opts *GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	registerGlobalFlags(fs, opts)

	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if opts.Help {
		a.printHelp("version")
		return errHelpRequested
	}
	if len(pos) > 0 {
		return fmt.Errorf("%w: version does not accept positional arguments (got %q)", model.ErrInvalidInput, pos[0])
	}
	if opts.JSON {
		return a.writeJSON(map[string]string{"version": a.versionString()})
	}
	fmt.Fprintf(a.stdout(), "macops %s\n", a.versionString())
	return nil
}

func (a *App) runStatus(ctx context.Context, opts *GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	registerGlobalFlags(fs, opts)

	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if opts.Help {
		a.printHelp("status")
		return errHelpRequested
	}
	if len(pos) > 0 {
		return fmt.Errorf("%w: status does not accept positional arguments (got %q)", model.ErrInvalidInput, pos[0])
	}
	if err := a.validateGlobalTimeout(opts); err != nil {
		return err
	}

	runCtx, cancel := a.withTimeout(ctx, opts)
	defer cancel()

	report := CollectStatus(runCtx, a.Providers)
	if opts.JSON {
		return a.writeJSON(report)
	}
	renderStatusReport(a.stdout(), report)
	return nil
}

func (a *App) runPorts(ctx context.Context, opts *GlobalOptions, args []string) error {
	var force bool
	fs := flag.NewFlagSet("ports", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	registerGlobalFlags(fs, opts)
	fs.BoolVar(&force, "force", false, "escalate kill signal to SIGKILL")

	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if opts.Help {
		a.printHelp("ports")
		return errHelpRequested
	}
	if err := a.validateGlobalTimeout(opts); err != nil {
		return err
	}
	if a.Providers.Ports == nil {
		return fmt.Errorf("%w: ports provider not configured", model.ErrNotAvailable)
	}

	action := "list"
	if len(pos) > 0 {
		action = pos[0]
		pos = pos[1:]
	}

	runCtx, cancel := a.withTimeout(ctx, opts)
	defer cancel()

	switch action {
	case "list":
		if len(pos) > 1 {
			return fmt.Errorf("%w: ports list accepts at most one filter query (got %q)", model.ErrInvalidInput, pos[1])
		}
		if force {
			return fmt.Errorf("%w: --force is only valid with 'ports kill'", model.ErrInvalidInput)
		}
		query := ""
		if len(pos) == 1 {
			query = pos[0]
		}
		return a.listPortsWithFilter(runCtx, opts, query)

	case "kill":
		if len(pos) != 1 {
			return fmt.Errorf("%w: usage: macops ports kill <pid> [--force] [--dry-run]", model.ErrInvalidInput)
		}
		pid, err := strconv.Atoi(pos[0])
		if err != nil || pid <= 0 {
			return fmt.Errorf("%w: invalid pid %q (must be positive integer)", model.ErrInvalidInput, pos[0])
		}
		sig := model.SignalTerm
		if force {
			sig = model.SignalKill
		}
		res, err := a.Providers.Ports.Kill(runCtx, model.KillOptions{
			PID:       pid,
			Signal:    sig,
			DryRun:    opts.DryRun,
			ForceKill: force,
		})
		if err != nil {
			return err
		}
		if opts.JSON {
			return a.writeJSON(res)
		}
		renderActionResult(a.stdout(), res)
		return nil

	default:
		// Treat a single positional argument (`macops ports 8080` or `macops ports node`) as a quick filter.
		if len(pos) > 0 {
			return fmt.Errorf("%w: unknown ports subcommand %q (expected list, kill, or a single <port|query> filter)", model.ErrInvalidInput, action)
		}
		if force {
			return fmt.Errorf("%w: --force is only valid with 'ports kill'", model.ErrInvalidInput)
		}
		return a.listPortsWithFilter(runCtx, opts, action)
	}
}

func (a *App) listPortsWithFilter(ctx context.Context, opts *GlobalOptions, query string) error {
	snap, err := a.Providers.Ports.List(ctx)
	if err != nil {
		return err
	}
	snap = normalizePortsSnapshot(snap)
	if strings.TrimSpace(query) != "" {
		snap.Entries = filterPortEntries(snap.Entries, query)
	}
	if opts.JSON {
		return a.writeJSON(snap)
	}
	renderPortsSnapshot(a.stdout(), snap, query)
	return nil
}

func filterPortEntries(entries []model.PortEntry, query string) []model.PortEntry {
	q := strings.TrimSpace(query)
	if q == "" {
		return entries
	}
	out := make([]model.PortEntry, 0, len(entries))
	if num, err := strconv.Atoi(q); err == nil && num > 0 {
		for _, e := range entries {
			if e.Port == num || e.PID == num {
				out = append(out, e)
			}
		}
		return out
	}
	lower := strings.ToLower(q)
	for _, e := range entries {
		hay := strings.ToLower(fmt.Sprintf("%d %s %s %d %s %s %s %s %s %s",
			e.Port, e.Protocol, e.Address, e.PID, e.ProcessName, e.Service, e.Project, e.GitRepo, e.User, e.CommandLine))
		if strings.Contains(hay, lower) {
			out = append(out, e)
		}
	}
	return out
}

func (a *App) runTunnels(ctx context.Context, opts *GlobalOptions, args []string) error {
	var showAll bool
	fs := flag.NewFlagSet("tunnels", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	registerGlobalFlags(fs, opts)
	fs.BoolVar(&showAll, "all", false, "include plain SSH host aliases without port forwards")

	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if opts.Help {
		a.printHelp("tunnels")
		return errHelpRequested
	}
	if err := a.validateGlobalTimeout(opts); err != nil {
		return err
	}
	if a.Providers.Tunnels == nil {
		return fmt.Errorf("%w: tunnels provider not configured", model.ErrNotAvailable)
	}

	action := "list"
	if len(pos) > 0 {
		action = pos[0]
		pos = pos[1:]
	}

	if showAll && action != "list" {
		return fmt.Errorf("%w: --all is only valid with 'tunnels list'", model.ErrInvalidInput)
	}

	runCtx, cancel := a.withTimeout(ctx, opts)
	defer cancel()

	switch action {
	case "list":
		if len(pos) > 0 {
			return fmt.Errorf("%w: tunnels list takes no arguments (got %q)", model.ErrInvalidInput, pos[0])
		}
		snap, err := a.Providers.Tunnels.List(runCtx)
		if err != nil {
			return err
		}
		snap = normalizeTunnelsSnapshot(snap)
		if opts.JSON {
			if !showAll {
				tunnelsOnly, _ := snap.SplitConfigs()
				snap.Configs = tunnelsOnly
			}
			return a.writeJSON(snap)
		}
		renderTunnelsSnapshot(a.stdout(), snap, showAll)
		return nil

	case "start":
		if len(pos) != 1 {
			return fmt.Errorf("%w: usage: macops tunnels start <alias> [--dry-run]", model.ErrInvalidInput)
		}
		alias := pos[0]
		if err := model.ValidateArgToken(alias); err != nil {
			return err
		}
		res, err := a.Providers.Tunnels.Start(runCtx, model.StartTunnelOptions{
			HostAlias: alias,
			DryRun:    opts.DryRun,
		})
		if err != nil {
			return err
		}
		if opts.JSON {
			return a.writeJSON(res)
		}
		renderActionResult(a.stdout(), res)
		return nil

	case "stop":
		if len(pos) != 1 {
			return fmt.Errorf("%w: usage: macops tunnels stop <pid|alias> [--dry-run]", model.ErrInvalidInput)
		}
		target := pos[0]
		stopOpts := model.StopTunnelOptions{DryRun: opts.DryRun}
		if pid, err := strconv.Atoi(target); err == nil && pid > 0 {
			stopOpts.PID = pid
		} else {
			if err := model.ValidateArgToken(target); err != nil {
				return err
			}
			stopOpts.Alias = target
		}
		res, err := a.Providers.Tunnels.Stop(runCtx, stopOpts)
		if err != nil {
			return err
		}
		if opts.JSON {
			return a.writeJSON(res)
		}
		renderActionResult(a.stdout(), res)
		return nil

	default:
		return fmt.Errorf("%w: unknown tunnels subcommand %q (expected list, start, or stop)", model.ErrInvalidInput, action)
	}
}

func (a *App) runNet(ctx context.Context, opts *GlobalOptions, args []string) error {
	var showAll bool
	fs := flag.NewFlagSet("net", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	registerGlobalFlags(fs, opts)
	fs.BoolVar(&showAll, "all", false, "include Apple mDNS and reverse-ARPA resolvers with no nameservers")

	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if opts.Help {
		a.printHelp("net")
		return errHelpRequested
	}
	if err := a.validateGlobalTimeout(opts); err != nil {
		return err
	}
	if a.Providers.Net == nil {
		return fmt.Errorf("%w: network provider not configured", model.ErrNotAvailable)
	}

	action := "status"
	if len(pos) > 0 {
		action = pos[0]
		pos = pos[1:]
	}

	if showAll && action != "status" {
		return fmt.Errorf("%w: --all is only valid with 'net status'", model.ErrInvalidInput)
	}

	runCtx, cancel := a.withTimeout(ctx, opts)
	defer cancel()

	switch action {
	case "status":
		if len(pos) > 0 {
			return fmt.Errorf("%w: net status takes no arguments (got %q)", model.ErrInvalidInput, pos[0])
		}
		snap, err := a.Providers.Net.Inspect(runCtx)
		if err != nil {
			return err
		}
		snap = normalizeNetSnapshot(snap)
		if opts.JSON {
			if !showAll {
				primary, _ := snap.PrimaryDNSResolvers()
				snap.DNSResolvers = primary
			}
			return a.writeJSON(snap)
		}
		renderNetSnapshot(a.stdout(), snap, showAll)
		return nil

	case "check":
		if len(pos) != 1 {
			return fmt.Errorf("%w: usage: macops net check <host:port>", model.ErrInvalidInput)
		}
		host, portStr, err := net.SplitHostPort(pos[0])
		if err != nil || strings.TrimSpace(host) == "" {
			return fmt.Errorf("%w: target %q must be in host:port format", model.ErrInvalidInput, pos[0])
		}
		port, err := strconv.Atoi(portStr)
		if err != nil {
			return fmt.Errorf("%w: invalid port %q in %q", model.ErrInvalidInput, portStr, pos[0])
		}
		if err := model.ValidatePort(port); err != nil {
			return err
		}
		res, err := a.Providers.Net.CheckPort(runCtx, host, port)
		if err != nil {
			return err
		}
		if opts.JSON {
			return a.writeJSON(res)
		}
		renderConnectivityCheck(a.stdout(), res)
		return nil

	case "dns-flush":
		if len(pos) > 0 {
			return fmt.Errorf("%w: net dns-flush takes no arguments (got %q)", model.ErrInvalidInput, pos[0])
		}
		res, err := a.Providers.Net.FlushDNS(runCtx, opts.DryRun)
		if err != nil {
			return err
		}
		if opts.JSON {
			return a.writeJSON(res)
		}
		renderActionResult(a.stdout(), res)
		return nil

	default:
		return fmt.Errorf("%w: unknown net subcommand %q (expected status, check, or dns-flush)", model.ErrInvalidInput, action)
	}
}

func (a *App) runDocker(ctx context.Context, opts *GlobalOptions, args []string) error {
	tail := 100
	tailSet := false

	fs := flag.NewFlagSet("docker", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	registerGlobalFlags(fs, opts)
	fs.IntVar(&tail, "tail", 100, "number of container log lines to fetch")

	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "tail" {
			tailSet = true
		}
	})

	if opts.Help {
		a.printHelp("docker")
		return errHelpRequested
	}
	if err := a.validateGlobalTimeout(opts); err != nil {
		return err
	}
	if a.Providers.Docker == nil {
		return fmt.Errorf("%w: docker provider not configured", model.ErrNotAvailable)
	}

	action := "list"
	if len(pos) > 0 {
		action = pos[0]
		pos = pos[1:]
	}

	if tailSet && action != "logs" {
		return fmt.Errorf("%w: --tail is only valid with 'docker logs'", model.ErrInvalidInput)
	}

	runCtx, cancel := a.withTimeout(ctx, opts)
	defer cancel()

	switch action {
	case "list":
		if len(pos) > 0 {
			return fmt.Errorf("%w: docker list takes no arguments (got %q)", model.ErrInvalidInput, pos[0])
		}
		snap, err := a.Providers.Docker.List(runCtx)
		if err != nil {
			return err
		}
		snap = normalizeDockerSnapshot(snap)
		if opts.JSON {
			return a.writeJSON(snap)
		}
		renderDockerSnapshot(a.stdout(), snap)
		return nil

	case "start", "stop", "restart":
		if len(pos) != 1 {
			return fmt.Errorf("%w: usage: macops docker %s <target> [--dry-run]", model.ErrInvalidInput, action)
		}
		target := pos[0]
		if err := model.ValidateArgToken(target); err != nil {
			return err
		}
		res, err := a.Providers.Docker.ContainerAction(runCtx, target, model.ServiceAction(action), opts.DryRun)
		if err != nil {
			return err
		}
		if opts.JSON {
			return a.writeJSON(res)
		}
		renderActionResult(a.stdout(), res)
		return nil

	case "logs":
		if len(pos) != 1 {
			return fmt.Errorf("%w: usage: macops docker logs <target> [--tail 100]", model.ErrInvalidInput)
		}
		target := pos[0]
		if err := model.ValidateArgToken(target); err != nil {
			return err
		}
		if tail <= 0 {
			return fmt.Errorf("%w: --tail must be >= 1 (got %d)", model.ErrInvalidInput, tail)
		}
		if tail > 1000 {
			tail = 1000
		}
		logs, err := a.Providers.Docker.ContainerLogs(runCtx, model.ContainerLogsOptions{
			Target: target,
			Tail:   tail,
		})
		if err != nil {
			return err
		}
		if opts.JSON {
			return a.writeJSON(containerLogsOutput{
				Target: target,
				Tail:   tail,
				Logs:   logs,
			})
		}
		if logs != "" {
			if strings.HasSuffix(logs, "\n") {
				fmt.Fprint(a.stdout(), logs)
			} else {
				fmt.Fprintln(a.stdout(), logs)
			}
		}
		return nil

	case "brew":
		if len(pos) != 2 {
			return fmt.Errorf("%w: usage: macops docker brew start|stop|restart <name> [--dry-run]", model.ErrInvalidInput)
		}
		brewAction := model.ServiceAction(pos[0])
		if !brewAction.IsValid() {
			return fmt.Errorf("%w: unknown brew action %q (expected start, stop, or restart)", model.ErrInvalidInput, pos[0])
		}
		name := pos[1]
		if err := model.ValidateArgToken(name); err != nil {
			return err
		}
		res, err := a.Providers.Docker.BrewServiceAction(runCtx, name, brewAction, opts.DryRun)
		if err != nil {
			return err
		}
		if opts.JSON {
			return a.writeJSON(res)
		}
		renderActionResult(a.stdout(), res)
		return nil

	default:
		return fmt.Errorf("%w: unknown docker subcommand %q (expected list, start, stop, restart, logs, or brew)", model.ErrInvalidInput, action)
	}
}
