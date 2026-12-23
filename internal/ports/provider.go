package ports

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/penghao/macops/internal/execx"
	"github.com/penghao/macops/internal/model"
)

const nonRootMessage = "user-owned ports (run with sudo for root sockets)"

// Provider implements model.PortsProvider using macOS lsof, ps, and kill via execx.Runner.
type Provider struct {
	runner  execx.Runner
	geteuid func() int
	getpid  func() int
	homeDir func() string
	stat    func(string) (os.FileInfo, error)
	now     func() time.Time
}

var _ model.PortsProvider = (*Provider)(nil)

// NewProvider creates a PortsProvider backed by runner.
// If runner is nil, a default OSRunner is used.
func NewProvider(runner execx.Runner) *Provider {
	if runner == nil {
		runner = execx.NewOSRunner(execx.DefaultTimeout)
	}
	return &Provider{
		runner:  runner,
		geteuid: os.Geteuid,
		getpid:  os.Getpid,
		homeDir: func() string {
			h, err := os.UserHomeDir()
			if err != nil {
				return ""
			}
			return h
		},
		stat: os.Stat,
		now:  time.Now,
	}
}

// List inspects local listening TCP and bound UDP sockets, enriches owning process metadata,
// detects Git repositories, Docker Compose files, and common developer services.
func (p *Provider) List(ctx context.Context) (model.PortsSnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	snap := model.PortsSnapshot{
		Status:      model.StatusAvailable,
		Warnings:    []string{},
		CollectedAt: p.now().UTC(),
		Entries:     []model.PortEntry{},
	}

	if p.geteuid() != 0 {
		snap.Message = nonRootMessage
	}

	res, err := p.runner.Run(ctx, execx.Command{
		Name: "lsof",
		Args: []string{"-nP", "-iTCP", "-sTCP:LISTEN", "-iUDP", "-F", "pcuLnPT"},
	})
	if err != nil {
		if errors.Is(err, execx.ErrCanceled) || errors.Is(err, execx.ErrTimeout) {
			snap.Status = model.StatusUnavailable
			snap.Message = err.Error()
			return snap, err
		}
		if errors.Is(err, execx.ErrCommandNotFound) {
			snap.Status = model.StatusUnavailable
			snap.Message = "lsof command not found"
			return snap, fmt.Errorf("%w: %v", model.ErrNotAvailable, err)
		}
		// Exit code 1 with empty stdout means zero listening sockets (normal on macOS).
		if res.ExitCode == 1 && strings.TrimSpace(res.Stdout) == "" {
			return snap, nil
		}
		// If lsof exited non-zero (e.g. code 1) with partial stdout, continue parsing and warn.
		if strings.TrimSpace(res.Stdout) == "" {
			snap.Status = model.StatusUnavailable
			snap.Message = err.Error()
			return snap, err
		}
		snap.Status = model.StatusDegraded
		if msg := strings.TrimSpace(res.Stderr); msg != "" {
			snap.Warnings = append(snap.Warnings, fmt.Sprintf("lsof reported warnings: %s", msg))
		}
	}

	sockets := parseLsofListen(res.Stdout)
	if len(sockets) == 0 {
		return snap, nil
	}

	// Collect sorted unique PIDs for batched ps and CWD enrichment.
	pidSet := make(map[int]struct{}, len(sockets))
	pids := make([]int, 0, len(sockets))
	for _, s := range sockets {
		if _, ok := pidSet[s.PID]; !ok {
			pidSet[s.PID] = struct{}{}
			pids = append(pids, s.PID)
		}
	}
	sort.Ints(pids)
	pidStrs := make([]string, len(pids))
	for i, pid := range pids {
		pidStrs[i] = strconv.Itoa(pid)
	}
	pidCSV := strings.Join(pidStrs, ",")

	psMap := p.fetchPSDetails(ctx, pidCSV, &snap)
	cwdMap := p.fetchCWDs(ctx, pidCSV)
	home := p.homeDir()

	// Cache repo/compose detection per CWD to avoid redundant stat walks.
	type dirContext struct {
		gitRepo     string
		composeFile string
	}
	dirCache := make(map[string]dirContext)

	entries := make([]model.PortEntry, 0, len(sockets))
	for _, s := range sockets {
		detail := psMap[s.PID]
		cwd := cwdMap[s.PID]

		procName := s.Command
		cmdLine := detail.CommandLine
		argv0 := firstArgToken(cmdLine)
		if procName == "" && argv0 != "" {
			procName = filepath.Base(argv0)
		}

		user := detail.User
		if user == "" {
			user = s.User
		}

		var dctx dirContext
		if cwd != "" {
			cached, ok := dirCache[cwd]
			if !ok {
				repoName, repoRoot := detectGitRepo(cwd, home, p.stat)
				composeFile := detectComposeFile(cwd, repoRoot, home, p.stat)
				cached = dirContext{
					gitRepo:     repoName,
					composeFile: composeFile,
				}
				dirCache[cwd] = cached
			}
			dctx = cached
		}

		project := dctx.gitRepo
		if project == "" && dctx.composeFile != "" {
			project = filepath.Base(filepath.Dir(dctx.composeFile))
		}
		if project == "" {
			project = extractProjectFromCWD(cwd, home)
		}

		protected, protectReason := p.checkEntryProtection(s.PID, procName, argv0, user)

		entries = append(entries, model.PortEntry{
			Protocol:      s.Protocol,
			Address:       s.Address,
			Port:          s.Port,
			PID:           s.PID,
			PPID:          detail.PPID,
			ProcessName:   procName,
			CommandLine:   cmdLine,
			User:          user,
			Elapsed:       detail.Elapsed,
			CWD:           cwd,
			Service:       classifyService(procName, cmdLine, s.Port),
			Project:       project,
			GitRepo:       dctx.gitRepo,
			ComposeFile:   dctx.composeFile,
			Protected:     protected,
			ProtectReason: protectReason,
		})
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Port != entries[j].Port {
			return entries[i].Port < entries[j].Port
		}
		if entries[i].Address != entries[j].Address {
			return entries[i].Address < entries[j].Address
		}
		if entries[i].PID != entries[j].PID {
			return entries[i].PID < entries[j].PID
		}
		return entries[i].Protocol < entries[j].Protocol
	})

	snap.Entries = entries
	return snap, nil
}

// Kill safely validates and terminates a live process by PID.
// It checks live process metadata and enforces model.CheckKillSafety BEFORE sending
// any signal or approving --dry-run.
func (p *Provider) Kill(ctx context.Context, opts model.KillOptions) (model.ActionResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	if opts.PID <= 0 {
		return model.ActionResult{}, fmt.Errorf("%w: pid must be > 0 (got %d)", model.ErrInvalidInput, opts.PID)
	}
	if opts.Signal != "" && !opts.Signal.IsValid() {
		return model.ActionResult{}, fmt.Errorf("%w: unsupported signal %q", model.ErrInvalidInput, opts.Signal)
	}

	// Refuse PID 1 and self PID immediately before invoking ps.
	if opts.PID == 1 {
		return model.ActionResult{}, model.CheckKillSafety(opts.PID, "", "")
	}
	if opts.PID == p.getpid() {
		return model.ActionResult{}, fmt.Errorf("%w: refusing to terminate current macops process (pid %d)", model.ErrProtectedProcess, opts.PID)
	}

	pidStr := strconv.Itoa(opts.PID)
	psRes, err := p.runner.Run(ctx, execx.Command{
		Name: "ps",
		Args: []string{"-ww", "-o", "pid=,user=,comm=", "-p", pidStr},
	})
	if err != nil {
		if errors.Is(err, execx.ErrCanceled) || errors.Is(err, execx.ErrTimeout) {
			return model.ActionResult{}, err
		}
		if errors.Is(err, execx.ErrCommandNotFound) {
			return model.ActionResult{}, fmt.Errorf("%w: %v", model.ErrNotAvailable, err)
		}
		// ps exits 1 when the PID does not exist (empty stdout or "process id too large").
		if psRes.ExitCode == 1 && strings.TrimSpace(psRes.Stdout) == "" {
			return model.ActionResult{}, fmt.Errorf("%w: pid %d", model.ErrNotFound, opts.PID)
		}
		return model.ActionResult{}, err
	}

	proc, ok := parsePSLookup(psRes.Stdout)
	if !ok || proc.PID != opts.PID {
		return model.ActionResult{}, fmt.Errorf("%w: pid %d", model.ErrNotFound, opts.PID)
	}

	// Enforce mandatory safety denylist BEFORE signal resolution or dry-run approval.
	if err := model.CheckKillSafety(opts.PID, proc.Comm, proc.User); err != nil {
		return model.ActionResult{}, err
	}

	sig := opts.Signal
	if sig == "" {
		if opts.ForceKill {
			sig = model.SignalKill
		} else {
			sig = model.SignalTerm
		}
	}
	if sig == model.SignalKill && !opts.ForceKill {
		return model.ActionResult{}, fmt.Errorf("%w: sending SIGKILL to pid %d requires ForceKill (--force)", model.ErrConfirmationRequired, opts.PID)
	}

	sigFlag := "-TERM"
	if sig == model.SignalKill {
		sigFlag = "-KILL"
	}

	cmdLine := []string{"kill", sigFlag, pidStr}
	procBase := filepath.Base(strings.TrimSpace(proc.Comm))
	result := model.ActionResult{
		Action:      "kill",
		Target:      pidStr,
		DryRun:      opts.DryRun,
		CommandLine: cmdLine,
	}

	if opts.DryRun {
		result.Succeeded = true
		result.Summary = fmt.Sprintf("dry-run: would send %s to pid %d (%s)", sig, opts.PID, procBase)
		return result, nil
	}

	killRes, killErr := p.runner.Run(ctx, execx.Command{
		Name: "kill",
		Args: []string{sigFlag, pidStr},
	})
	if killErr != nil {
		result.Succeeded = false
		result.Summary = fmt.Sprintf("failed to send %s to pid %d (%s)", sig, opts.PID, procBase)
		stderrLower := strings.ToLower(killRes.Stderr)
		switch {
		case strings.Contains(stderrLower, "no such process"):
			return result, fmt.Errorf("%w: pid %d exited before signal delivery", model.ErrNotFound, opts.PID)
		case strings.Contains(stderrLower, "not permitted") || strings.Contains(stderrLower, "permission denied"):
			return result, fmt.Errorf("%w: cannot signal pid %d (%s)", model.ErrPermissionDenied, opts.PID, procBase)
		default:
			return result, killErr
		}
	}

	result.Succeeded = true
	result.Summary = fmt.Sprintf("sent %s to pid %d (%s)", sig, opts.PID, procBase)
	return result, nil
}

func (p *Provider) fetchPSDetails(ctx context.Context, pidCSV string, snap *model.PortsSnapshot) map[int]psDetail {
	res, err := p.runner.Run(ctx, execx.Command{
		Name: "ps",
		Args: []string{"-ww", "-o", "pid=,ppid=,user=,etime=,args=", "-p", pidCSV},
	})
	details := parsePSDetails(res.Stdout)
	if err != nil && len(details) == 0 && !errors.Is(err, execx.ErrCanceled) {
		if snap.Status == model.StatusAvailable {
			snap.Status = model.StatusDegraded
		}
		snap.Warnings = append(snap.Warnings, fmt.Sprintf("ps enrichment incomplete: %v", err))
	}
	return details
}

func (p *Provider) fetchCWDs(ctx context.Context, pidCSV string) map[int]string {
	res, _ := p.runner.Run(ctx, execx.Command{
		Name: "lsof",
		Args: []string{"-a", "-d", "cwd", "-F", "pn", "-p", pidCSV},
	})
	return parseLsofCWD(res.Stdout)
}

func (p *Provider) checkEntryProtection(pid int, procName, argv0, user string) (bool, string) {
	if pid == p.getpid() {
		return true, fmt.Sprintf("%s: refusing to terminate current macops process (pid %d)", model.ErrProtectedProcess, pid)
	}
	if err := model.CheckKillSafety(pid, procName, user); errors.Is(err, model.ErrProtectedProcess) {
		return true, err.Error()
	}
	if argv0 != "" {
		if err := model.CheckKillSafety(pid, argv0, user); errors.Is(err, model.ErrProtectedProcess) {
			return true, err.Error()
		}
	}
	return false, ""
}

func firstArgToken(cmdLine string) string {
	fields := strings.Fields(cmdLine)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}
