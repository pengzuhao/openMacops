package netinfo

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/penghao/macops/internal/execx"
	"github.com/penghao/macops/internal/model"
)

const (
	defaultHostsPath   = "/etc/hosts"
	defaultDialTimeout = 5 * time.Second
)

// Option customizes a netinfo Provider (primarily for offline testing).
type Option func(*Provider)

// WithHostsPath overrides the hosts file path (defaults to /etc/hosts).
func WithHostsPath(path string) Option {
	return func(p *Provider) {
		p.hostsPath = path
	}
}

// WithEnvLookup overrides environment variable lookup (defaults to os.LookupEnv).
func WithEnvLookup(fn func(string) (string, bool)) Option {
	return func(p *Provider) {
		if fn != nil {
			p.envLookup = fn
		}
	}
}

// WithGetEUID overrides effective UID detection used by FlushDNS (defaults to os.Geteuid).
func WithGetEUID(fn func() int) Option {
	return func(p *Provider) {
		if fn != nil {
			p.getEUID = fn
		}
	}
}

// WithDialTimeout overrides the default TCP dial timeout when ctx has no deadline.
func WithDialTimeout(timeout time.Duration) Option {
	return func(p *Provider) {
		if timeout > 0 {
			p.dialTimeout = timeout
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

// WithInterfacesFunc overrides active local network interface discovery (defaults to stdlib net.Interfaces).
func WithInterfacesFunc(fn func() ([]model.NetworkInterface, error)) Option {
	return func(p *Provider) {
		if fn != nil {
			p.listInterfaces = fn
		}
	}
}

// Provider inspects macOS network services, proxies, DNS, /etc/hosts, and runs diagnostics.
type Provider struct {
	runner         execx.Runner
	hostsPath      string
	envLookup      func(string) (string, bool)
	getEUID        func() int
	dialTimeout    time.Duration
	now            func() time.Time
	listInterfaces func() ([]model.NetworkInterface, error)
}

var _ model.NetProvider = (*Provider)(nil)

// NewProvider creates a NetProvider backed by runner and optional test/configuration overrides.
func NewProvider(runner execx.Runner, opts ...Option) *Provider {
	if runner == nil {
		runner = execx.NewOSRunner(execx.DefaultTimeout)
	}
	p := &Provider{
		runner:         runner,
		hostsPath:      defaultHostsPath,
		envLookup:      os.LookupEnv,
		getEUID:        os.Geteuid,
		dialTimeout:    defaultDialTimeout,
		now:            time.Now,
		listInterfaces: collectActiveInterfaces,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(p)
		}
	}
	return p
}

// Inspect collects macOS network services, system proxies, sanitized env proxies, DNS resolvers, and custom /etc/hosts entries.
func (p *Provider) Inspect(ctx context.Context) (model.NetSnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	var (
		services    []model.NetworkService
		servicesErr error

		sysProxy model.SystemProxy
		proxyErr error

		dnsResolvers []model.DNSResolver
		dnsErr       error

		customHosts []model.HostEntry
		hostsErr    error
	)

	var wg sync.WaitGroup
	wg.Add(4)

	go func() {
		defer wg.Done()
		res, err := p.runner.Run(ctx, execx.Command{
			Name: "networksetup",
			Args: []string{"-listallnetworkservices"},
		})
		if err != nil {
			servicesErr = err
			services = []model.NetworkService{}
			return
		}
		services = parseNetworkServices(res.Stdout)
	}()

	go func() {
		defer wg.Done()
		res, err := p.runner.Run(ctx, execx.Command{
			Name: "scutil",
			Args: []string{"--proxy"},
		})
		if err != nil {
			proxyErr = err
			return
		}
		sysProxy = parseSystemProxy(res.Stdout)
	}()

	go func() {
		defer wg.Done()
		res, err := p.runner.Run(ctx, execx.Command{
			Name: "scutil",
			Args: []string{"--dns"},
		})
		if err != nil {
			dnsErr = err
			dnsResolvers = []model.DNSResolver{}
			return
		}
		dnsResolvers = parseDNSResolvers(res.Stdout)
	}()

	go func() {
		defer wg.Done()
		customHosts, hostsErr = parseHostsFile(p.hostsPath)
	}()

	envProxies := collectEnvProxies(p.envLookup)
	interfaces := []model.NetworkInterface{}
	var ifaceErr error
	if p.listInterfaces != nil {
		interfaces, ifaceErr = p.listInterfaces()
		if interfaces == nil {
			interfaces = []model.NetworkInterface{}
		}
	}
	wg.Wait()

	if services == nil {
		services = []model.NetworkService{}
	}
	if envProxies == nil {
		envProxies = []model.EnvProxy{}
	}
	if dnsResolvers == nil {
		dnsResolvers = []model.DNSResolver{}
	}
	if customHosts == nil {
		customHosts = []model.HostEntry{}
	}

	warnings := make([]string, 0)
	failures := 0
	if servicesErr != nil {
		failures++
		warnings = append(warnings, fmt.Sprintf("networksetup unavailable: %v", servicesErr))
	}
	if proxyErr != nil {
		failures++
		warnings = append(warnings, fmt.Sprintf("scutil --proxy unavailable: %v", proxyErr))
	}
	if dnsErr != nil {
		failures++
		warnings = append(warnings, fmt.Sprintf("scutil --dns unavailable: %v", dnsErr))
	}
	if hostsErr != nil {
		failures++
		warnings = append(warnings, fmt.Sprintf("hosts file unavailable: %v", hostsErr))
	}
	if ifaceErr != nil {
		warnings = append(warnings, fmt.Sprintf("network interfaces unavailable: %v", ifaceErr))
	}

	status := model.StatusAvailable
	msg := ""
	switch {
	case failures == 4:
		status = model.StatusUnavailable
		msg = "unable to inspect macOS network configuration"
	case failures > 0:
		status = model.StatusDegraded
		msg = "partial network inspection results"
	}

	return model.NetSnapshot{
		Status:       status,
		Message:      msg,
		Warnings:     warnings,
		CollectedAt:  p.now(),
		Interfaces:   interfaces,
		Services:     services,
		SystemProxy:  sysProxy,
		EnvProxies:   envProxies,
		DNSResolvers: dnsResolvers,
		CustomHosts:  customHosts,
	}, nil
}

// CheckPort probes TCP reachability to host:port using net.Dialer and returns latency in milliseconds.
func (p *Provider) CheckPort(ctx context.Context, host string, port int) (model.ConnectivityCheck, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	trimmedHost := strings.TrimSpace(host)
	if trimmedHost == "" {
		return model.ConnectivityCheck{}, fmt.Errorf("%w: host must not be empty", model.ErrInvalidInput)
	}
	for _, r := range trimmedHost {
		if r < 0x20 || r == 0x7f || r == ' ' || r == '\t' {
			return model.ConnectivityCheck{}, fmt.Errorf("%w: host %q contains invalid characters", model.ErrInvalidInput, trimmedHost)
		}
	}
	if err := model.ValidatePort(port); err != nil {
		return model.ConnectivityCheck{}, err
	}

	target := net.JoinHostPort(trimmedHost, strconv.Itoa(port))

	dialCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		dialCtx, cancel = context.WithTimeout(ctx, p.dialTimeout)
		defer cancel()
	}

	dialer := &net.Dialer{}
	start := time.Now()
	conn, err := dialer.DialContext(dialCtx, "tcp", target)
	latencyMs := time.Since(start).Milliseconds()
	if err != nil {
		return model.ConnectivityCheck{
			Target:    target,
			Reachable: false,
			LatencyMs: latencyMs,
			Error:     err.Error(),
		}, nil
	}
	_ = conn.Close()

	return model.ConnectivityCheck{
		Target:    target,
		Reachable: true,
		LatencyMs: latencyMs,
	}, nil
}

// CheckTCP is an alias for CheckPort probing TCP reachability and latency to host:port.
func (p *Provider) CheckTCP(ctx context.Context, host string, port int) (model.ConnectivityCheck, error) {
	return p.CheckPort(ctx, host, port)
}

// FlushDNS flushes the macOS DNS cache or previews both required commands on dry-run.
// When running as root (geteuid() == 0), it runs BOTH `dscacheutil -flushcache` and
// `killall -HUP mDNSResponder`. When non-root, it runs only `dscacheutil -flushcache`
// and emits a manual sudo hint — it NEVER invokes interactive sudo.
func (p *Provider) FlushDNS(ctx context.Context, dryRun bool) (model.ActionResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	isRoot := p.getEUID() == 0

	if dryRun {
		if isRoot {
			return model.ActionResult{
				Action:       "dns-flush",
				Target:       "macos-dns-cache",
				DryRun:       true,
				Succeeded:    true,
				Summary:      "dry-run: would run `dscacheutil -flushcache && killall -HUP mDNSResponder`",
				CommandLine:  []string{"dscacheutil", "-flushcache", "&&", "killall", "-HUP", "mDNSResponder"},
				RequiresSudo: false,
			}, nil
		}
		return model.ActionResult{
			Action:       "dns-flush",
			Target:       "macos-dns-cache",
			DryRun:       true,
			Succeeded:    true,
			Summary:      "dry-run: would run `dscacheutil -flushcache && sudo killall -HUP mDNSResponder`",
			CommandLine:  []string{"dscacheutil", "-flushcache", "&&", "sudo", "killall", "-HUP", "mDNSResponder"},
			RequiresSudo: true,
		}, nil
	}

	cmdLine := []string{"dscacheutil", "-flushcache"}
	result := model.ActionResult{
		Action:      "dns-flush",
		Target:      "macos-dns-cache",
		DryRun:      false,
		CommandLine: cmdLine,
	}

	_, err := p.runner.Run(ctx, execx.Command{
		Name: "dscacheutil",
		Args: []string{"-flushcache"},
	})
	if err != nil {
		if errors.Is(err, execx.ErrCommandNotFound) {
			return result, fmt.Errorf("%w: dscacheutil binary not found", model.ErrNotAvailable)
		}
		return result, err
	}

	if !isRoot {
		result.Succeeded = true
		result.RequiresSudo = true
		result.Warnings = []string{
			"mDNSResponder restart requires root privileges; run manually: sudo killall -HUP mDNSResponder",
		}
		result.Summary = "flushed directory service cache (dscacheutil -flushcache); manual sudo required for mDNSResponder"
		return result, nil
	}

	result.CommandLine = []string{"dscacheutil", "-flushcache", "&&", "killall", "-HUP", "mDNSResponder"}
	_, killErr := p.runner.Run(ctx, execx.Command{
		Name: "killall",
		Args: []string{"-HUP", "mDNSResponder"},
	})
	if killErr != nil {
		result.Succeeded = false
		result.Summary = "flushed directory service cache (dscacheutil -flushcache), but failed to signal mDNSResponder"
		if errors.Is(killErr, execx.ErrCommandNotFound) {
			return result, fmt.Errorf("%w: killall binary not found", model.ErrNotAvailable)
		}
		return result, killErr
	}

	result.Succeeded = true
	result.RequiresSudo = false
	result.Summary = "flushed DNS cache (dscacheutil -flushcache && killall -HUP mDNSResponder)"
	return result, nil
}
