package tunnels

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/penghao/macops/internal/execx"
	"github.com/penghao/macops/internal/model"
)

// Option customizes a tunnels Provider (primarily for offline testing).
type Option func(*Provider)

// WithSSHConfigPath overrides the SSH config file path (defaults to ~/.ssh/config).
func WithSSHConfigPath(path string) Option {
	return func(p *Provider) {
		p.sshConfigPath = path
		if !p.sshDirExplicit && path != "" {
			p.sshDir = filepath.Dir(path)
		}
	}
}

// WithSSHDir overrides the base directory used to resolve relative Include patterns.
func WithSSHDir(dir string) Option {
	return func(p *Provider) {
		p.sshDir = dir
		p.sshDirExplicit = true
	}
}

// WithHomeDir overrides the home directory used to expand "~/" in Include patterns.
func WithHomeDir(dir string) Option {
	return func(p *Provider) {
		p.homeDir = dir
	}
}

// WithSignalFunc overrides the process signaling function used by Stop (defaults to syscall.Kill).
func WithSignalFunc(fn func(pid int, sig syscall.Signal) error) Option {
	return func(p *Provider) {
		if fn != nil {
			p.signalFunc = fn
		}
	}
}

// WithNowFunc overrides the clock used for snapshot timestamps.
func WithNowFunc(fn func() time.Time) Option {
	return func(p *Provider) {
		if fn != nil {
			p.now = fn
		}
	}
}

// Provider inspects ~/.ssh/config metadata, active SSH tunnels, and manages tunnel lifecycle.
type Provider struct {
	runner         execx.Runner
	sshConfigPath  string
	sshDir         string
	sshDirExplicit bool
	homeDir        string
	signalFunc     func(pid int, sig syscall.Signal) error
	now            func() time.Time
}

var _ model.TunnelsProvider = (*Provider)(nil)

// NewProvider creates a TunnelsProvider backed by runner and optional overrides.
func NewProvider(runner execx.Runner, opts ...Option) *Provider {
	if runner == nil {
		runner = execx.NewOSRunner(execx.DefaultTimeout)
	}
	home, _ := os.UserHomeDir()
	defaultSSHDir := ""
	defaultConfigPath := ""
	if home != "" {
		defaultSSHDir = filepath.Join(home, ".ssh")
		defaultConfigPath = filepath.Join(defaultSSHDir, "config")
	}

	p := &Provider{
		runner:        runner,
		sshConfigPath: defaultConfigPath,
		sshDir:        defaultSSHDir,
		homeDir:       home,
		signalFunc:    syscall.Kill,
		now:           time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(p)
		}
	}
	return p
}

// List returns configured SSH host metadata, active SSH port-forward processes, and local port conflicts.
func (p *Provider) List(ctx context.Context) (model.TunnelsSnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	var (
		configs     []model.SSHHostConfig
		cfgWarnings []string
		cfgErr      error

		active []model.ActiveTunnel
		psErr  error

		listeners map[int][]tcpListener
		lsofErr   error
	)

	var wg sync.WaitGroup
	wg.Add(3)

	go func() {
		defer wg.Done()
		configs, cfgWarnings, cfgErr = parseSSHConfigFile(p.sshConfigPath, p.sshDir, p.homeDir)
	}()

	go func() {
		defer wg.Done()
		var res execx.Result
		res, psErr = p.runner.Run(ctx, execx.Command{
			Name: "ps",
			Args: []string{"-ww", "-axo", "pid=,user=,etime=,command="},
		})
		if psErr == nil {
			active = parseActiveTunnels(res.Stdout)
		} else {
			active = []model.ActiveTunnel{}
		}
	}()

	go func() {
		defer wg.Done()
		listeners, lsofErr = p.queryListeners(ctx)
	}()

	wg.Wait()

	if configs == nil {
		configs = []model.SSHHostConfig{}
	}
	if active == nil {
		active = []model.ActiveTunnel{}
	}

	warnings := make([]string, 0, len(cfgWarnings)+3)
	warnings = append(warnings, cfgWarnings...)

	failures := 0
	if cfgErr != nil {
		failures++
		warnings = append(warnings, fmt.Sprintf("ssh config unavailable: %v", cfgErr))
	}
	if psErr != nil {
		failures++
		warnings = append(warnings, fmt.Sprintf("unable to inspect active ssh processes: %v", psErr))
	}
	if lsofErr != nil {
		failures++
		warnings = append(warnings, fmt.Sprintf("unable to check local port conflicts via lsof: %v", lsofErr))
	}

	conflicts := detectPortConflicts(configs, active, listeners)

	status := model.StatusAvailable
	msg := ""
	switch {
	case failures == 3:
		status = model.StatusUnavailable
		msg = "unable to inspect ssh config, active tunnels, or listening ports"
	case failures > 0 || len(warnings) > 0:
		status = model.StatusDegraded
		if failures > 0 {
			msg = "partial tunnel inspection results"
		}
	}

	return model.TunnelsSnapshot{
		Status:      status,
		Message:     msg,
		Warnings:    warnings,
		CollectedAt: p.now(),
		Configs:     configs,
		Active:      active,
		Conflicts:   conflicts,
	}, nil
}

// Start validates options, checks local port conflicts, and starts (or previews on dry-run) an SSH tunnel.
func (p *Provider) Start(ctx context.Context, opts model.StartTunnelOptions) (model.ActionResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	alias := strings.TrimSpace(opts.HostAlias)
	result := model.ActionResult{
		Action: "start",
		Target: alias,
		DryRun: opts.DryRun,
	}

	if err := validateHostToken(alias); err != nil {
		return result, err
	}

	forwards := opts.Forwards
	if len(forwards) == 0 {
		configs, _, err := parseSSHConfigFile(p.sshConfigPath, p.sshDir, p.homeDir)
		if err != nil {
			return result, fmt.Errorf("failed to read ssh config: %w", err)
		}
		var found *model.SSHHostConfig
		for i := range configs {
			if configs[i].Alias == alias {
				found = &configs[i]
				break
			}
		}
		if found == nil {
			return result, fmt.Errorf("%w: ssh host alias %q not found in config", model.ErrNotFound, alias)
		}
		forwards = found.Forwards
	}

	if len(forwards) == 0 {
		return result, fmt.Errorf("%w: no port forwards specified or configured for %q", model.ErrInvalidInput, alias)
	}

	args := []string{
		"-o", "ExitOnForwardFailure=yes",
		"-o", "BatchMode=yes",
		"-N",
		"-f",
	}

	localBindPorts := make([]int, 0, len(forwards))
	seenLocalPort := make(map[int]struct{}, len(forwards))
	for _, fwd := range forwards {
		flag, val, err := formatForwardFlag(fwd)
		if err != nil {
			return result, err
		}
		if isLocalBindForward(fwd.Type) {
			if _, dup := seenLocalPort[fwd.BindPort]; dup {
				return result, fmt.Errorf("%w: duplicate local bind port %d in tunnel %q", model.ErrConflict, fwd.BindPort, alias)
			}
			seenLocalPort[fwd.BindPort] = struct{}{}
			localBindPorts = append(localBindPorts, fwd.BindPort)
		}
		args = append(args, flag, val)
	}
	args = append(args, "--", alias)

	cmdLine := append([]string{"ssh"}, args...)
	result.CommandLine = cmdLine

	// Check local port conflicts for all -L and -D bind ports.
	if len(localBindPorts) > 0 {
		listeners, err := p.queryListeners(ctx)
		if err != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("unable to verify local port conflicts via lsof: %v", err))
		} else {
			for _, port := range localBindPorts {
				if ls := listeners[port]; len(ls) > 0 {
					l := ls[0]
					result.Summary = fmt.Sprintf("local port %d is already in use by %s (pid %d)", port, l.ProcessName, l.PID)
					return result, fmt.Errorf("%w: %s", model.ErrConflict, result.Summary)
				}
			}
		}
	}

	if opts.DryRun {
		result.Succeeded = true
		result.Summary = fmt.Sprintf("dry-run: would start SSH tunnel %q", alias)
		return result, nil
	}

	_, err := p.runner.Run(ctx, execx.Command{
		Name: "ssh",
		Args: args,
	})
	if err != nil {
		if errors.Is(err, execx.ErrCommandNotFound) {
			return result, fmt.Errorf("%w: ssh binary not found", model.ErrNotAvailable)
		}
		return result, err
	}

	result.Succeeded = true
	result.Summary = fmt.Sprintf("started SSH tunnel %q", alias)
	return result, nil
}

// Stop resolves an active SSH client tunnel by PID or Alias, checks kill safety, and sends SIGTERM (or previews on dry-run).
func (p *Provider) Stop(ctx context.Context, opts model.StopTunnelOptions) (model.ActionResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	alias := strings.TrimSpace(opts.Alias)
	targetLabel := alias
	if opts.PID > 0 {
		targetLabel = strconv.Itoa(opts.PID)
	}

	result := model.ActionResult{
		Action: "stop",
		Target: targetLabel,
		DryRun: opts.DryRun,
	}

	if opts.PID < 0 {
		return result, fmt.Errorf("%w: pid must be > 0 (got %d)", model.ErrInvalidInput, opts.PID)
	}
	if opts.PID == 0 && alias == "" {
		return result, fmt.Errorf("%w: either pid or alias must be specified", model.ErrInvalidInput)
	}
	if alias != "" {
		if err := validateHostToken(alias); err != nil {
			return result, err
		}
	}
	if opts.PID > 0 {
		// Enforce mandatory PID-based guardrails early (PID 1, current macops PID).
		if err := model.CheckKillSafety(opts.PID, "", ""); err != nil {
			return result, err
		}
	}

	res, err := p.runner.Run(ctx, execx.Command{
		Name: "ps",
		Args: []string{"-ww", "-axo", "pid=,user=,etime=,command="},
	})
	if err != nil {
		if errors.Is(err, execx.ErrCommandNotFound) {
			return result, fmt.Errorf("%w: ps binary not found", model.ErrNotAvailable)
		}
		return result, err
	}

	procs := parsePSOutput(res.Stdout)
	active := make([]model.ActiveTunnel, 0)
	var matchedProc *psProcess
	for i := range procs {
		if opts.PID > 0 && procs[i].PID == opts.PID {
			matchedProc = &procs[i]
		}
		if t, ok := parseSSHClientTunnel(procs[i]); ok {
			active = append(active, t)
		}
	}

	var target *model.ActiveTunnel
	if opts.PID > 0 {
		for i := range active {
			if active[i].PID == opts.PID {
				target = &active[i]
				break
			}
		}
		if target == nil {
			// If PID belongs to a protected process (e.g. sshd), surface ErrProtectedProcess explicitly.
			if matchedProc != nil && len(matchedProc.Args) > 0 {
				if err := model.CheckKillSafety(matchedProc.PID, matchedProc.Args[0], matchedProc.User); err != nil {
					return result, err
				}
			}
			return result, fmt.Errorf("%w: pid %d is not an active ssh tunnel", model.ErrNotFound, opts.PID)
		}
	} else {
		var matches []model.ActiveTunnel
		for _, t := range active {
			if t.HostAlias == alias {
				matches = append(matches, t)
			}
		}
		switch len(matches) {
		case 0:
			return result, fmt.Errorf("%w: no active ssh tunnel found for alias %q", model.ErrNotFound, alias)
		case 1:
			target = &matches[0]
		default:
			pids := make([]string, len(matches))
			for i, m := range matches {
				pids[i] = strconv.Itoa(m.PID)
			}
			return result, fmt.Errorf("%w: multiple active ssh tunnels match alias %q (pids: %s); specify pid", model.ErrConflict, alias, strings.Join(pids, ", "))
		}
	}

	if err := model.CheckKillSafety(target.PID, "ssh", target.User); err != nil {
		return result, err
	}

	cmdLine := []string{"kill", "-TERM", strconv.Itoa(target.PID)}
	result.CommandLine = cmdLine
	if target.HostAlias != "" {
		result.Target = fmt.Sprintf("%s (pid %d)", target.HostAlias, target.PID)
	} else {
		result.Target = strconv.Itoa(target.PID)
	}

	if opts.DryRun {
		result.Succeeded = true
		result.Summary = fmt.Sprintf("dry-run: would send SIGTERM to ssh tunnel pid %d", target.PID)
		return result, nil
	}

	if err := p.signalFunc(target.PID, syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return result, fmt.Errorf("%w: ssh tunnel pid %d no longer exists", model.ErrNotFound, target.PID)
		}
		if errors.Is(err, syscall.EPERM) {
			return result, fmt.Errorf("%w: permission denied sending SIGTERM to pid %d", model.ErrPermissionDenied, target.PID)
		}
		return result, err
	}

	result.Succeeded = true
	result.Summary = fmt.Sprintf("sent SIGTERM to ssh tunnel pid %d", target.PID)
	return result, nil
}

func (p *Provider) queryListeners(ctx context.Context) (map[int][]tcpListener, error) {
	res, err := p.runner.Run(ctx, execx.Command{
		Name: "lsof",
		Args: []string{"-nP", "-iTCP", "-sTCP:LISTEN", "-F", "pcn"},
	})
	if err != nil {
		// On macOS, lsof exits with status 1 and empty stdout when zero matching sockets exist.
		if res.ExitCode == 1 && strings.TrimSpace(res.Stdout) == "" {
			return map[int][]tcpListener{}, nil
		}
		return map[int][]tcpListener{}, err
	}
	return parseLSOFListeners(res.Stdout), nil
}
