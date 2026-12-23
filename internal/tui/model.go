package tui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/penghao/macops/internal/execx"
	"github.com/penghao/macops/internal/model"
)

// Tab identifies one of the 5 top-level views in the macops TUI.
type Tab int

const (
	TabOverview Tab = iota
	TabPorts
	TabTunnels
	TabNetwork
	TabContainers
)

const tabCount = 5

const (
	defaultAutoRefreshInterval = 3 * time.Second
	maxLogBufferLines          = 5000
	defaultNetCheckTarget      = "1.1.1.1:443"
	dnsFlushClipboardCmd       = "dscacheutil -flushcache && sudo killall -HUP mDNSResponder"
)

// Name returns the human-readable title of t.
func (t Tab) Name() string {
	switch t {
	case TabOverview:
		return "Overview"
	case TabPorts:
		return "Ports"
	case TabTunnels:
		return "Tunnels"
	case TabNetwork:
		return "Network"
	case TabContainers:
		return "Containers"
	default:
		return "Unknown"
	}
}

// Options configures a macops TUI instance.
type Options struct {
	Providers       model.Providers
	Runner          execx.Runner
	Version         string
	DryRun          bool
	Timeout         time.Duration
	RefreshInterval time.Duration
}

type noticeLevel int

const (
	noticeNone noticeLevel = iota
	noticeInfo
	noticeWarn
	noticeError
)

type notice struct {
	level noticeLevel
	text  string
}

type confirmKind int

const (
	confirmNone confirmKind = iota
	confirmKillTerm
	confirmKillForce
	confirmTunnelStart
	confirmTunnelStop
	confirmDNSFlush
	confirmContainerAction
	confirmBrewAction
)

type pendingConfirm struct {
	kind        confirmKind
	prompt      string
	targetLabel string
	pid         int
	alias       string
	name        string
	action      model.ServiceAction
	allowForce  bool
	allowSecond bool // allows 'r' for restart on running container/brew
}

// tunnelRow unifies active tunnels and configured SSH hosts for cursor navigation.
type tunnelRow struct {
	isActive bool
	active   model.ActiveTunnel
	config   model.SSHHostConfig
}

// containerRow unifies Docker containers and Homebrew services for cursor navigation.
type containerRow struct {
	isBrew    bool
	container model.Container
	brew      model.BrewService
}

// --- Async Bubble Tea messages ---

type portsLoadedMsg struct {
	snap model.PortsSnapshot
	err  error
}

type tunnelsLoadedMsg struct {
	snap model.TunnelsSnapshot
	err  error
}

type netLoadedMsg struct {
	snap model.NetSnapshot
	err  error
}

type dockerLoadedMsg struct {
	snap model.DockerSnapshot
	err  error
}

type actionDoneMsg struct {
	tab Tab
	res model.ActionResult
	err error
}

type logsLoadedMsg struct {
	target string
	logs   string
	err    error
}

type startAutoRefreshMsg struct{}

type autoRefreshTickMsg struct {
	seq int
	at  time.Time
}

type logsStreamChunkMsg struct {
	sessionID int
	lines     []string
	ch        <-chan string
	errCh     <-chan error
}

type logsStreamEndedMsg struct {
	sessionID int
	err       error
}

type quickActionDoneMsg struct {
	text  string
	level noticeLevel
	err   error
}

type netCheckDoneMsg struct {
	target string
	res    model.ConnectivityCheck
	err    error
}

type netCheckRecord struct {
	target string
	res    model.ConnectivityCheck
	err    string
}

// Model is the Bubble Tea state machine for macops.
type Model struct {
	ctx       context.Context
	cancel    context.CancelFunc
	providers model.Providers
	runner    execx.Runner
	version   string
	hostname  string
	dryRun    bool
	timeout   time.Duration

	refreshInterval   time.Duration
	autoRefreshPaused bool
	tickSeq           int

	width  int
	height int

	activeTab Tab
	cursors   [tabCount]int
	filters   [tabCount]string
	filtering bool

	showHelp   bool
	helpScroll int
	showDetail bool

	showAllHosts bool
	showAllDNS   bool

	showLogs       bool
	logsTarget     string
	logsLoading    bool
	logsFollowing  bool
	logsAutoScroll bool
	logsSessionID  int
	logsCancel     context.CancelFunc
	logsLines      []string
	logsScroll     int
	logsErr        string

	showNetCheck    bool
	netCheckInput   string
	netCheckLoading bool
	netCheckErr     string
	netCheckResults []netCheckRecord

	confirm *pendingConfirm
	notice  notice

	loadingPorts   bool
	loadingTunnels bool
	loadingNet     bool
	loadingDocker  bool
	lastUpdated    time.Time

	ports   model.PortsSnapshot
	tunnels model.TunnelsSnapshot
	net     model.NetSnapshot
	docker  model.DockerSnapshot
}

// NewModel constructs a Bubble Tea Model wired to the given providers and lifecycle context.
func NewModel(parent context.Context, opts Options) *Model {
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = execx.DefaultTimeout
	}
	runner := opts.Runner
	if runner == nil {
		runner = execx.NewOSRunner(timeout)
	}
	refreshInterval := opts.RefreshInterval
	if refreshInterval <= 0 {
		refreshInterval = defaultAutoRefreshInterval
	}
	version := strings.TrimSpace(opts.Version)
	if version == "" {
		version = "dev"
	}
	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = "localhost"
	}

	return &Model{
		ctx:             ctx,
		cancel:          cancel,
		providers:       opts.Providers,
		runner:          runner,
		version:         version,
		hostname:        hostname,
		dryRun:          opts.DryRun,
		timeout:         timeout,
		refreshInterval: refreshInterval,
		logsAutoScroll:  true,
		width:           100,
		height:          30,
		activeTab:       TabOverview,
		ports: model.PortsSnapshot{
			Entries: []model.PortEntry{},
		},
		tunnels: model.TunnelsSnapshot{
			Configs: []model.SSHHostConfig{},
			Active:  []model.ActiveTunnel{},
		},
		net: model.NetSnapshot{
			Interfaces:   []model.NetworkInterface{},
			Services:     []model.NetworkService{},
			EnvProxies:   []model.EnvProxy{},
			DNSResolvers: []model.DNSResolver{},
			CustomHosts:  []model.HostEntry{},
		},
		docker: model.DockerSnapshot{
			Containers:   []model.Container{},
			BrewServices: []model.BrewService{},
		},
	}
}

// Cancel cancels the model's context, aborting any in-flight provider operations and log streams.
func (m *Model) Cancel() {
	m.stopLogStream()
	if m.cancel != nil {
		m.cancel()
	}
}

// ActiveTab returns the currently selected tab.
func (m *Model) ActiveTab() Tab {
	return m.activeTab
}

// Run starts the interactive Bubble Tea program in alt-screen mode.
func Run(ctx context.Context, opts Options) error {
	return runProgram(ctx, opts, tea.WithAltScreen())
}

func runProgram(ctx context.Context, opts Options, extraOpts ...tea.ProgramOption) error {
	if ctx == nil {
		ctx = context.Background()
	}
	m := NewModel(ctx, opts)
	defer m.Cancel()

	// Separate Bubble Tea's program signal context (ctx) from the model's worker
	// context (m.ctx) so pressing q/Ctrl+C cancels in-flight commands and exits
	// cleanly via tea.Quit with exit code 0.
	progOpts := make([]tea.ProgramOption, 0, len(extraOpts)+1)
	progOpts = append(progOpts, extraOpts...)
	progOpts = append(progOpts, tea.WithContext(ctx))

	prog := tea.NewProgram(m, progOpts...)
	_, err := prog.Run()
	return err
}

// Init kicks off asynchronous loading of all four domains and arms the 3s auto-refresh ticker.
func (m *Model) Init() tea.Cmd {
	m.loadingPorts = true
	m.loadingTunnels = true
	m.loadingNet = true
	m.loadingDocker = true
	return tea.Batch(
		m.fetchPortsCmd(),
		m.fetchTunnelsCmd(),
		m.fetchNetCmd(),
		m.fetchDockerCmd(),
		func() tea.Msg { return startAutoRefreshMsg{} },
	)
}

func (m *Model) scheduleTickCmd() tea.Cmd {
	if m.autoRefreshPaused || m.refreshInterval <= 0 {
		return nil
	}
	seq := m.tickSeq
	interval := m.refreshInterval
	return tea.Tick(interval, func(t time.Time) tea.Msg {
		return autoRefreshTickMsg{seq: seq, at: t}
	})
}

func (m *Model) stopLogStream() {
	if m.logsCancel != nil {
		m.logsCancel()
		m.logsCancel = nil
	}
	m.logsFollowing = false
	m.logsSessionID++
}

func (m *Model) isLoading() bool {
	return m.loadingPorts || m.loadingTunnels || m.loadingNet || m.loadingDocker
}

func (m *Model) refreshAllCmd() tea.Cmd {
	m.loadingPorts = true
	m.loadingTunnels = true
	m.loadingNet = true
	m.loadingDocker = true
	return tea.Batch(
		m.fetchPortsCmd(),
		m.fetchTunnelsCmd(),
		m.fetchNetCmd(),
		m.fetchDockerCmd(),
	)
}

func (m *Model) refreshTabCmd(tab Tab) tea.Cmd {
	switch tab {
	case TabPorts:
		m.loadingPorts = true
		return m.fetchPortsCmd()
	case TabTunnels:
		m.loadingTunnels = true
		return m.fetchTunnelsCmd()
	case TabNetwork:
		m.loadingNet = true
		return m.fetchNetCmd()
	case TabContainers:
		m.loadingDocker = true
		return m.fetchDockerCmd()
	default:
		return m.refreshAllCmd()
	}
}

func (m *Model) fetchPortsCmd() tea.Cmd {
	p := m.providers.Ports
	baseCtx := m.ctx
	timeout := m.timeout
	return func() tea.Msg {
		if p == nil {
			return portsLoadedMsg{
				snap: model.PortsSnapshot{
					Status:  model.StatusUnavailable,
					Message: "ports provider not configured",
					Entries: []model.PortEntry{},
				},
			}
		}
		ctx, cancel := context.WithTimeout(baseCtx, timeout)
		defer cancel()
		snap, err := p.List(ctx)
		if snap.Entries == nil {
			snap.Entries = []model.PortEntry{}
		}
		return portsLoadedMsg{snap: snap, err: err}
	}
}

func (m *Model) fetchTunnelsCmd() tea.Cmd {
	p := m.providers.Tunnels
	baseCtx := m.ctx
	timeout := m.timeout
	return func() tea.Msg {
		if p == nil {
			return tunnelsLoadedMsg{
				snap: model.TunnelsSnapshot{
					Status:  model.StatusUnavailable,
					Message: "tunnels provider not configured",
					Configs: []model.SSHHostConfig{},
					Active:  []model.ActiveTunnel{},
				},
			}
		}
		ctx, cancel := context.WithTimeout(baseCtx, timeout)
		defer cancel()
		snap, err := p.List(ctx)
		if snap.Configs == nil {
			snap.Configs = []model.SSHHostConfig{}
		}
		if snap.Active == nil {
			snap.Active = []model.ActiveTunnel{}
		}
		return tunnelsLoadedMsg{snap: snap, err: err}
	}
}

func (m *Model) fetchNetCmd() tea.Cmd {
	p := m.providers.Net
	baseCtx := m.ctx
	timeout := m.timeout
	return func() tea.Msg {
		if p == nil {
			return netLoadedMsg{
				snap: model.NetSnapshot{
					Status:       model.StatusUnavailable,
					Message:      "network provider not configured",
					Interfaces:   []model.NetworkInterface{},
					Services:     []model.NetworkService{},
					EnvProxies:   []model.EnvProxy{},
					DNSResolvers: []model.DNSResolver{},
					CustomHosts:  []model.HostEntry{},
				},
			}
		}
		ctx, cancel := context.WithTimeout(baseCtx, timeout)
		defer cancel()
		snap, err := p.Inspect(ctx)
		if snap.Interfaces == nil {
			snap.Interfaces = []model.NetworkInterface{}
		}
		if snap.Services == nil {
			snap.Services = []model.NetworkService{}
		}
		if snap.EnvProxies == nil {
			snap.EnvProxies = []model.EnvProxy{}
		}
		if snap.DNSResolvers == nil {
			snap.DNSResolvers = []model.DNSResolver{}
		}
		if snap.CustomHosts == nil {
			snap.CustomHosts = []model.HostEntry{}
		}
		return netLoadedMsg{snap: snap, err: err}
	}
}

func (m *Model) fetchDockerCmd() tea.Cmd {
	p := m.providers.Docker
	baseCtx := m.ctx
	timeout := m.timeout
	return func() tea.Msg {
		if p == nil {
			return dockerLoadedMsg{
				snap: model.DockerSnapshot{
					Status:       model.StatusUnavailable,
					DockerStatus: model.StatusUnavailable,
					BrewStatus:   model.StatusUnavailable,
					Message:      "docker provider not configured",
					Containers:   []model.Container{},
					BrewServices: []model.BrewService{},
				},
			}
		}
		ctx, cancel := context.WithTimeout(baseCtx, timeout)
		defer cancel()
		snap, err := p.List(ctx)
		if snap.Containers == nil {
			snap.Containers = []model.Container{}
		}
		if snap.BrewServices == nil {
			snap.BrewServices = []model.BrewService{}
		}
		return dockerLoadedMsg{snap: snap, err: err}
	}
}

func (m *Model) fetchContainerLogsCmd(target string, tail int) tea.Cmd {
	p := m.providers.Docker
	baseCtx := m.ctx
	timeout := m.timeout
	return func() tea.Msg {
		if p == nil {
			return logsLoadedMsg{target: target, err: fmt.Errorf("%w: docker provider not configured", model.ErrNotAvailable)}
		}
		ctx, cancel := context.WithTimeout(baseCtx, timeout)
		defer cancel()
		logs, err := p.ContainerLogs(ctx, model.ContainerLogsOptions{
			Target: target,
			Tail:   tail,
		})
		return logsLoadedMsg{target: target, logs: logs, err: err}
	}
}

func (m *Model) startLogStreamCmd(target string, tail int) tea.Cmd {
	m.stopLogStream()
	sessionID := m.logsSessionID
	p := m.providers.Docker
	if p == nil {
		m.logsLoading = false
		m.logsErr = fmt.Sprintf("%v: docker provider not configured", model.ErrNotAvailable)
		return nil
	}

	streamCtx, streamCancel := context.WithCancel(m.ctx)
	m.logsCancel = streamCancel
	m.logsFollowing = true
	m.logsAutoScroll = true
	m.logsLoading = true
	m.logsErr = ""
	m.logsLines = nil
	m.logsScroll = 0

	lineCh := make(chan string, 128)
	errCh := make(chan error, 1)
	opts := model.ContainerLogsOptions{
		Target: target,
		Tail:   tail,
	}

	go func() {
		defer close(errCh)
		defer close(lineCh)
		var streamErr error
		if streamer, ok := p.(model.ContainerLogStreamer); ok {
			streamErr = streamer.StreamContainerLogs(streamCtx, opts, func(line string) {
				select {
				case lineCh <- line:
				case <-streamCtx.Done():
				}
			})
		} else {
			logs, err := p.ContainerLogs(streamCtx, opts)
			streamErr = err
			if err == nil {
				trimmed := strings.TrimRight(logs, "\n")
				if trimmed != "" {
					for _, line := range strings.Split(trimmed, "\n") {
						select {
						case lineCh <- strings.TrimSuffix(line, "\r"):
						case <-streamCtx.Done():
							errCh <- streamCtx.Err()
							return
						}
					}
				}
			}
		}
		errCh <- streamErr
	}()

	return waitForLogStreamCmd(sessionID, lineCh, errCh)
}

func waitForLogStreamCmd(sessionID int, ch <-chan string, errCh <-chan error) tea.Cmd {
	return func() tea.Msg {
		first, ok := <-ch
		if !ok {
			return logsStreamEndedMsg{
				sessionID: sessionID,
				err:       <-errCh,
			}
		}
		lines := make([]string, 1, 16)
		lines[0] = first
		// Drain any additional buffered lines without blocking so UI stays smooth under high log volume.
		for len(lines) < 64 {
			select {
			case next, open := <-ch:
				if !open {
					return logsStreamChunkMsg{
						sessionID: sessionID,
						lines:     lines,
						ch:        ch,
						errCh:     errCh,
					}
				}
				lines = append(lines, next)
			default:
				return logsStreamChunkMsg{
					sessionID: sessionID,
					lines:     lines,
					ch:        ch,
					errCh:     errCh,
				}
			}
		}
		return logsStreamChunkMsg{
			sessionID: sessionID,
			lines:     lines,
			ch:        ch,
			errCh:     errCh,
		}
	}
}

// --- Filtered row projections ---

func (m *Model) filteredPorts() []model.PortEntry {
	q := strings.ToLower(strings.TrimSpace(m.filters[TabPorts]))
	if q == "" {
		return m.ports.Entries
	}
	out := make([]model.PortEntry, 0, len(m.ports.Entries))
	for _, e := range m.ports.Entries {
		hay := strings.ToLower(fmt.Sprintf("%d %s %s %d %s %s %s %s %s",
			e.Port, e.Protocol, e.Address, e.PID, e.ProcessName, e.Service, e.GitRepo, e.Project, e.User))
		if strings.Contains(hay, q) {
			out = append(out, e)
		}
	}
	return out
}

func tunnelLocalBindPort(r tunnelRow) (int, bool) {
	var fwds []model.ForwardSpec
	if r.isActive {
		fwds = r.active.Forwards
	} else {
		fwds = r.config.Forwards
	}
	fallback := 0
	for _, f := range fwds {
		if f.BindPort <= 0 {
			continue
		}
		if f.Type == model.ForwardLocal {
			return f.BindPort, true
		}
		if fallback == 0 && f.Type == model.ForwardDynamic {
			fallback = f.BindPort
		}
	}
	if fallback > 0 {
		return fallback, true
	}
	return 0, false
}

func (m *Model) filteredTunnels() []tunnelRow {
	q := strings.ToLower(strings.TrimSpace(m.filters[TabTunnels]))
	out := make([]tunnelRow, 0, len(m.tunnels.Active)+len(m.tunnels.Configs))
	for _, a := range m.tunnels.Active {
		if q == "" || strings.Contains(strings.ToLower(fmt.Sprintf("active %d %s %s %s", a.PID, a.HostAlias, a.User, a.CommandLine)), q) {
			out = append(out, tunnelRow{isActive: true, active: a})
		}
	}
	tunnelConfigs, plainHosts := m.tunnels.SplitConfigs()
	for _, c := range tunnelConfigs {
		if q == "" || strings.Contains(strings.ToLower(fmt.Sprintf("tunnel %s %s %s %s", c.Alias, c.HostName, c.User, c.ProxyJump)), q) {
			out = append(out, tunnelRow{isActive: false, config: c})
		}
	}
	if m.showAllHosts {
		for _, c := range plainHosts {
			if q == "" || strings.Contains(strings.ToLower(fmt.Sprintf("host %s %s %s %s", c.Alias, c.HostName, c.User, c.ProxyJump)), q) {
				out = append(out, tunnelRow{isActive: false, config: c})
			}
		}
	}
	return out
}

func (m *Model) filteredNetLines() []string {
	lines := m.buildNetLines()
	q := strings.ToLower(strings.TrimSpace(m.filters[TabNetwork]))
	if q == "" {
		return lines
	}
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		if strings.Contains(strings.ToLower(l), q) {
			out = append(out, l)
		}
	}
	return out
}

func (m *Model) filteredContainers() []containerRow {
	q := strings.ToLower(strings.TrimSpace(m.filters[TabContainers]))
	out := make([]containerRow, 0, len(m.docker.Containers)+len(m.docker.BrewServices))
	for _, c := range m.docker.Containers {
		if q == "" || strings.Contains(strings.ToLower(fmt.Sprintf("container %s %s %s %s %s", c.Name, c.Image, c.State, c.Status, c.ComposeProject)), q) {
			out = append(out, containerRow{isBrew: false, container: c})
		}
	}
	for _, b := range m.docker.BrewServices {
		if q == "" || strings.Contains(strings.ToLower(fmt.Sprintf("brew %s %s %s %d", b.Name, b.Status, b.User, b.PID)), q) {
			out = append(out, containerRow{isBrew: true, brew: b})
		}
	}
	return out
}

func (m *Model) activeRowCount() int {
	switch m.activeTab {
	case TabPorts:
		return len(m.filteredPorts())
	case TabTunnels:
		return len(m.filteredTunnels())
	case TabNetwork:
		return len(m.filteredNetLines())
	case TabContainers:
		return len(m.filteredContainers())
	default:
		return 0
	}
}

func (m *Model) clampCursor(tab Tab) {
	var n int
	switch tab {
	case TabPorts:
		n = len(m.filteredPorts())
	case TabTunnels:
		n = len(m.filteredTunnels())
	case TabNetwork:
		n = len(m.filteredNetLines())
	case TabContainers:
		n = len(m.filteredContainers())
	default:
		m.cursors[tab] = 0
		return
	}
	if n == 0 {
		m.cursors[tab] = 0
		return
	}
	m.cursors[tab] = clampInt(m.cursors[tab], 0, n-1)
}
