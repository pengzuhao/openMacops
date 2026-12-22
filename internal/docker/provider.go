package docker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/penghao/macops/internal/execx"
	"github.com/penghao/macops/internal/model"
)

const (
	defaultLogsTail = 100
	minLogsTail     = 1
	maxLogsTail     = 1000
)

// Option customizes a Provider (primarily for deterministic offline unit tests).
type Option func(*Provider)

// WithEnvLookup overrides environment variable lookups (defaults to os.Getenv).
func WithEnvLookup(fn func(string) string) Option {
	return func(p *Provider) {
		if fn != nil {
			p.envLookup = fn
		}
	}
}

// WithHomeDir overrides the user home directory path (defaults to os.UserHomeDir).
func WithHomeDir(dir string) Option {
	return func(p *Provider) {
		p.homeDir = func() (string, error) { return dir, nil }
	}
}

// WithPathExists overrides filesystem existence checks for socket hints (defaults to os.Stat).
func WithPathExists(fn func(string) bool) Option {
	return func(p *Provider) {
		if fn != nil {
			p.pathExists = fn
		}
	}
}

// WithEvalSymlinks overrides symlink resolution for socket hints (defaults to filepath.EvalSymlinks).
func WithEvalSymlinks(fn func(string) (string, error)) Option {
	return func(p *Provider) {
		if fn != nil {
			p.evalSymlinks = fn
		}
	}
}

// WithNow overrides the timestamp clock (defaults to time.Now).
func WithNow(fn func() time.Time) Option {
	return func(p *Provider) {
		if fn != nil {
			p.now = fn
		}
	}
}

// Provider inspects Docker/OrbStack/Colima containers and Homebrew services and executes safe lifecycle actions.
type Provider struct {
	runner       execx.Runner
	envLookup    func(string) string
	homeDir      func() (string, error)
	pathExists   func(string) bool
	evalSymlinks func(string) (string, error)
	now          func() time.Time
}

// NewProvider creates a Provider backed by runner using host environment and filesystem probes.
func NewProvider(runner execx.Runner) *Provider {
	return NewProviderWithOptions(runner)
}

// NewProviderWithOptions creates a Provider with optional overrides for testing.
func NewProviderWithOptions(runner execx.Runner, opts ...Option) *Provider {
	if runner == nil {
		runner = execx.NewOSRunner(execx.DefaultTimeout)
	}
	p := &Provider{
		runner:    runner,
		envLookup: os.Getenv,
		homeDir:   os.UserHomeDir,
		pathExists: func(path string) bool {
			_, err := os.Stat(path)
			return err == nil
		},
		evalSymlinks: filepath.EvalSymlinks,
		now:          time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(p)
		}
	}
	return p
}

var _ model.DockerProvider = (*Provider)(nil)

type dockerResult struct {
	runtime    string
	status     model.Availability
	message    string
	containers []model.Container
	warnings   []string
}

type brewResult struct {
	status   model.Availability
	message  string
	services []model.BrewService
	warnings []string
}

// List inspects local containers and Homebrew services concurrently with independent graceful degradation.
// Missing CLIs or stopped daemons are reflected in DockerStatus / BrewStatus with a nil error.
func (p *Provider) List(ctx context.Context) (model.DockerSnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return model.DockerSnapshot{
			Status:       model.StatusUnavailable,
			CollectedAt:  p.now(),
			Runtime:      RuntimeNone,
			DockerStatus: model.StatusUnavailable,
			Containers:   []model.Container{},
			BrewStatus:   model.StatusUnavailable,
			BrewServices: []model.BrewService{},
		}, ctx.Err()
	}

	var (
		wg        sync.WaitGroup
		dockerRes dockerResult
		brewRes   brewResult
	)

	wg.Add(2)
	go func() {
		defer wg.Done()
		dockerRes = p.inspectDocker(ctx)
	}()
	go func() {
		defer wg.Done()
		brewRes = p.inspectBrew(ctx)
	}()
	wg.Wait()

	if errors.Is(ctx.Err(), context.Canceled) {
		return model.DockerSnapshot{
			Status:       model.StatusUnavailable,
			CollectedAt:  p.now(),
			Runtime:      dockerRes.runtime,
			DockerStatus: model.StatusUnavailable,
			Containers:   []model.Container{},
			BrewStatus:   model.StatusUnavailable,
			BrewServices: []model.BrewService{},
		}, ctx.Err()
	}

	overallStatus, overallMsg := combineAvailability(dockerRes.status, dockerRes.message, brewRes.status, brewRes.message)

	var warnings []string
	warnings = append(warnings, dockerRes.warnings...)
	warnings = append(warnings, brewRes.warnings...)

	return model.DockerSnapshot{
		Status:        overallStatus,
		Message:       overallMsg,
		Warnings:      warnings,
		CollectedAt:   p.now(),
		Runtime:       dockerRes.runtime,
		DockerStatus:  dockerRes.status,
		DockerMessage: dockerRes.message,
		Containers:    dockerRes.containers,
		BrewStatus:    brewRes.status,
		BrewMessage:   brewRes.message,
		BrewServices:  brewRes.services,
	}, nil
}

func (p *Provider) inspectDocker(ctx context.Context) dockerResult {
	out := dockerResult{
		runtime:    RuntimeNone,
		status:     model.StatusUnavailable,
		containers: []model.Container{},
	}

	_, lookErr := p.runner.LookPath("docker")
	dockerInstalled := lookErr == nil
	out.runtime = p.detectRuntime(ctx, dockerInstalled)

	if !dockerInstalled {
		out.message = "docker CLI not installed"
		return out
	}

	res, err := p.runner.Run(ctx, execx.Command{
		Name: "docker",
		Args: []string{"ps", "-a", "--no-trunc", "--format", "{{json .}}"},
	})
	if err != nil {
		out.message = classifyDockerUnavailableMessage(err, res.Stderr)
		return out
	}

	if out.runtime == RuntimeNone {
		out.runtime = RuntimeDocker
	}

	containers, warnings := parseContainersNDJSON(res.Stdout)
	out.status = model.StatusAvailable
	out.containers = containers
	out.warnings = warnings
	return out
}

func (p *Provider) inspectBrew(ctx context.Context) brewResult {
	out := brewResult{
		status:   model.StatusUnavailable,
		services: []model.BrewService{},
	}

	if _, err := p.runner.LookPath("brew"); err != nil {
		out.message = "homebrew not installed"
		return out
	}

	res, err := p.runner.Run(ctx, execx.Command{
		Name: "brew",
		Args: []string{"services", "info", "--all", "--json"},
		Env:  brewCommandEnv(),
	})
	if err == nil {
		services, parseErr := parseBrewServicesJSON(res.Stdout)
		if parseErr == nil {
			out.status = model.StatusAvailable
			out.services = services
			return out
		}
		// Malformed/non-JSON output: fall through to tabular fallback.
	} else if errors.Is(err, execx.ErrCommandNotFound) {
		out.message = "homebrew not installed"
		return out
	} else if errors.Is(err, execx.ErrCanceled) || errors.Is(err, context.Canceled) {
		out.message = "brew services canceled"
		return out
	} else if errors.Is(err, execx.ErrTimeout) || errors.Is(err, context.DeadlineExceeded) {
		out.message = "brew services timed out"
		return out
	}

	// Fallback to tabular `brew services list` for older Homebrew versions.
	listRes, listErr := p.runner.Run(ctx, execx.Command{
		Name: "brew",
		Args: []string{"services", "list"},
		Env:  brewCommandEnv(),
	})
	if listErr != nil {
		out.message = classifyBrewUnavailableMessage(listErr, listRes.Stderr)
		return out
	}

	out.status = model.StatusAvailable
	out.services = parseBrewServicesTable(listRes.Stdout)
	return out
}

// ContainerAction runs `docker start|stop|restart <target>` or returns a preview when dryRun is true.
func (p *Provider) ContainerAction(ctx context.Context, target string, action model.ServiceAction, dryRun bool) (model.ActionResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	target = strings.TrimSpace(target)
	if err := model.ValidateArgToken(target); err != nil {
		return model.ActionResult{}, fmt.Errorf("invalid container target: %w", err)
	}
	if !action.IsValid() {
		return model.ActionResult{}, fmt.Errorf("%w: unsupported container action %q", model.ErrInvalidInput, action)
	}

	cmdLine := []string{"docker", string(action), target}
	result := model.ActionResult{
		Action:      string(action),
		Target:      target,
		DryRun:      dryRun,
		CommandLine: cmdLine,
	}

	if dryRun {
		result.Succeeded = true
		result.Summary = fmt.Sprintf("dry-run: would run %s", strings.Join(cmdLine, " "))
		return result, nil
	}

	if _, err := p.runner.LookPath("docker"); err != nil {
		result.Summary = "docker CLI not installed"
		return result, fmt.Errorf("%w: docker CLI not installed", model.ErrNotAvailable)
	}

	res, err := p.runner.Run(ctx, execx.Command{
		Name: "docker",
		Args: []string{string(action), target},
	})
	if err != nil {
		classified := classifyDockerActionError(err, res.Stderr, target)
		result.Summary = classified.Error()
		return result, classified
	}

	result.Succeeded = true
	result.Summary = fmt.Sprintf("container %q: %s succeeded", target, action)
	return result, nil
}

// ContainerLogs runs `docker logs --tail <N> <target>` with N defaulting to 100 and clamped to [1, 1000].
func (p *Provider) ContainerLogs(ctx context.Context, opts model.ContainerLogsOptions) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	target := strings.TrimSpace(opts.Target)
	if err := model.ValidateArgToken(target); err != nil {
		return "", fmt.Errorf("invalid container target: %w", err)
	}

	tail := clampLogsTail(opts.Tail)

	if _, err := p.runner.LookPath("docker"); err != nil {
		return "", fmt.Errorf("%w: docker CLI not installed", model.ErrNotAvailable)
	}

	res, err := p.runner.Run(ctx, execx.Command{
		Name: "docker",
		Args: []string{"logs", "--tail", strconv.Itoa(tail), target},
	})
	if err != nil {
		return "", classifyDockerActionError(err, res.Stderr, target)
	}

	return combineLogStreams(res.Stdout, res.Stderr), nil
}

// BrewServiceAction runs `brew services start|stop|restart <name>` or returns a preview when dryRun is true.
func (p *Provider) BrewServiceAction(ctx context.Context, name string, action model.ServiceAction, dryRun bool) (model.ActionResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	name = strings.TrimSpace(name)
	if err := model.ValidateArgToken(name); err != nil {
		return model.ActionResult{}, fmt.Errorf("invalid brew service name: %w", err)
	}
	if !action.IsValid() {
		return model.ActionResult{}, fmt.Errorf("%w: unsupported brew service action %q", model.ErrInvalidInput, action)
	}

	cmdLine := []string{"brew", "services", string(action), name}
	result := model.ActionResult{
		Action:      string(action),
		Target:      name,
		DryRun:      dryRun,
		CommandLine: cmdLine,
	}

	if dryRun {
		result.Succeeded = true
		result.Summary = fmt.Sprintf("dry-run: would run %s", strings.Join(cmdLine, " "))
		return result, nil
	}

	if _, err := p.runner.LookPath("brew"); err != nil {
		result.Summary = "homebrew not installed"
		return result, fmt.Errorf("%w: homebrew not installed", model.ErrNotAvailable)
	}

	res, err := p.runner.Run(ctx, execx.Command{
		Name: "brew",
		Args: []string{"services", string(action), name},
		Env:  brewCommandEnv(),
	})
	if err != nil {
		classified := classifyBrewActionError(err, res.Stderr, name)
		result.Summary = classified.Error()
		return result, classified
	}

	result.Succeeded = true
	result.Summary = fmt.Sprintf("brew service %q: %s succeeded", name, action)
	return result, nil
}

func clampLogsTail(tail int) int {
	if tail == 0 {
		return defaultLogsTail
	}
	if tail < minLogsTail {
		return minLogsTail
	}
	if tail > maxLogsTail {
		return maxLogsTail
	}
	return tail
}

func combineLogStreams(stdout, stderr string) string {
	switch {
	case stdout == "":
		return stderr
	case stderr == "":
		return stdout
	case strings.HasSuffix(stdout, "\n"):
		return stdout + stderr
	default:
		return stdout + "\n" + stderr
	}
}

func combineAvailability(dockerStatus model.Availability, dockerMsg string, brewStatus model.Availability, brewMsg string) (model.Availability, string) {
	dockerOK := dockerStatus == model.StatusAvailable
	brewOK := brewStatus == model.StatusAvailable

	switch {
	case dockerOK && brewOK:
		return model.StatusAvailable, ""
	case dockerOK && !brewOK:
		return model.StatusDegraded, brewMsg
	case !dockerOK && brewOK:
		return model.StatusDegraded, dockerMsg
	default:
		if dockerStatus == model.StatusDegraded || brewStatus == model.StatusDegraded {
			return model.StatusDegraded, joinNonEmpty("; ", dockerMsg, brewMsg)
		}
		return model.StatusUnavailable, joinNonEmpty("; ", dockerMsg, brewMsg)
	}
}

func joinNonEmpty(sep string, parts ...string) string {
	var nonEmpty []string
	for _, s := range parts {
		if t := strings.TrimSpace(s); t != "" {
			nonEmpty = append(nonEmpty, t)
		}
	}
	return strings.Join(nonEmpty, sep)
}

func brewCommandEnv() []string {
	return []string{
		"HOMEBREW_NO_AUTO_UPDATE=1",
		"HOMEBREW_NO_ENV_HINTS=1",
	}
}

func classifyDockerUnavailableMessage(err error, stderr string) string {
	if errors.Is(err, execx.ErrCommandNotFound) {
		return "docker CLI not installed"
	}
	if errors.Is(err, execx.ErrTimeout) || errors.Is(err, context.DeadlineExceeded) {
		return "docker daemon timed out"
	}
	lower := strings.ToLower(stderr)
	if strings.Contains(lower, "permission denied") {
		return "permission denied connecting to docker daemon"
	}
	if isDockerDaemonDown(lower) {
		return "docker daemon is not running"
	}
	return "docker daemon is not running"
}

func classifyBrewUnavailableMessage(err error, stderr string) string {
	if errors.Is(err, execx.ErrCommandNotFound) {
		return "homebrew not installed"
	}
	if errors.Is(err, execx.ErrTimeout) || errors.Is(err, context.DeadlineExceeded) {
		return "brew services timed out"
	}
	if line := firstNonEmptyLine(stderr); line != "" {
		return fmt.Sprintf("brew services unavailable: %s", line)
	}
	return "brew services unavailable"
}

func classifyDockerActionError(err error, stderr string, target string) error {
	if errors.Is(err, execx.ErrCommandNotFound) {
		return fmt.Errorf("%w: docker CLI not installed", model.ErrNotAvailable)
	}
	lower := strings.ToLower(stderr)
	switch {
	case strings.Contains(lower, "no such container"):
		return fmt.Errorf("%w: container %q", model.ErrNotFound, target)
	case strings.Contains(lower, "permission denied"):
		return fmt.Errorf("%w: %s", model.ErrPermissionDenied, firstNonEmptyLine(stderr))
	case errors.Is(err, execx.ErrTimeout) || errors.Is(err, context.DeadlineExceeded) || isDockerDaemonDown(lower):
		return fmt.Errorf("%w: docker daemon is not running", model.ErrNotAvailable)
	default:
		return err
	}
}

func classifyBrewActionError(err error, stderr string, name string) error {
	if errors.Is(err, execx.ErrCommandNotFound) {
		return fmt.Errorf("%w: homebrew not installed", model.ErrNotAvailable)
	}
	lower := strings.ToLower(stderr)
	switch {
	case strings.Contains(lower, "no available formula") ||
		strings.Contains(lower, "no formula") ||
		strings.Contains(lower, "not installed") ||
		strings.Contains(lower, "could not find") ||
		strings.Contains(lower, "not found"):
		return fmt.Errorf("%w: brew service %q", model.ErrNotFound, name)
	case strings.Contains(lower, "permission denied"):
		return fmt.Errorf("%w: %s", model.ErrPermissionDenied, firstNonEmptyLine(stderr))
	default:
		return err
	}
}

func isDockerDaemonDown(lowerStderr string) bool {
	return strings.Contains(lowerStderr, "cannot connect") ||
		strings.Contains(lowerStderr, "is the docker daemon running") ||
		strings.Contains(lowerStderr, "connection refused") ||
		strings.Contains(lowerStderr, "failed to connect") ||
		strings.Contains(lowerStderr, "error during connect") ||
		strings.Contains(lowerStderr, "no such file or directory") ||
		strings.Contains(lowerStderr, "daemon is not running")
}

func firstNonEmptyLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			if len(trimmed) > 160 {
				return trimmed[:160] + "..."
			}
			return trimmed
		}
	}
	return ""
}
