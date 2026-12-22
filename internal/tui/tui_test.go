package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/penghao/macops/internal/model"
)

// --- Fake Providers for TUI tests ---

type stubPorts struct {
	snap       model.PortsSnapshot
	killCalls  []model.KillOptions
	killResult model.ActionResult
	killErr    error
}

func (s *stubPorts) List(_ context.Context) (model.PortsSnapshot, error) {
	return s.snap, nil
}

func (s *stubPorts) Kill(_ context.Context, opts model.KillOptions) (model.ActionResult, error) {
	s.killCalls = append(s.killCalls, opts)
	if s.killErr != nil {
		return model.ActionResult{}, s.killErr
	}
	if s.killResult.Action != "" {
		res := s.killResult
		res.DryRun = opts.DryRun
		return res, nil
	}
	return model.ActionResult{
		Action:    "kill",
		Target:    fmt.Sprintf("%d", opts.PID),
		DryRun:    opts.DryRun,
		Succeeded: true,
		Summary:   fmt.Sprintf("sent %s to %d", opts.Signal, opts.PID),
	}, nil
}

type stubTunnels struct {
	snap       model.TunnelsSnapshot
	startCalls []model.StartTunnelOptions
	stopCalls  []model.StopTunnelOptions
}

func (s *stubTunnels) List(_ context.Context) (model.TunnelsSnapshot, error) {
	return s.snap, nil
}

func (s *stubTunnels) Start(_ context.Context, opts model.StartTunnelOptions) (model.ActionResult, error) {
	s.startCalls = append(s.startCalls, opts)
	return model.ActionResult{Action: "start", Target: opts.HostAlias, DryRun: opts.DryRun, Succeeded: true, Summary: "started " + opts.HostAlias}, nil
}

func (s *stubTunnels) Stop(_ context.Context, opts model.StopTunnelOptions) (model.ActionResult, error) {
	s.stopCalls = append(s.stopCalls, opts)
	return model.ActionResult{Action: "stop", Target: opts.Alias, DryRun: opts.DryRun, Succeeded: true, Summary: "stopped tunnel"}, nil
}

type stubNet struct {
	snap       model.NetSnapshot
	flushCalls []bool
}

func (s *stubNet) Inspect(_ context.Context) (model.NetSnapshot, error) {
	return s.snap, nil
}

func (s *stubNet) CheckPort(_ context.Context, host string, port int) (model.ConnectivityCheck, error) {
	return model.ConnectivityCheck{Target: fmt.Sprintf("%s:%d", host, port), Reachable: true, LatencyMs: 3}, nil
}

func (s *stubNet) FlushDNS(_ context.Context, dryRun bool) (model.ActionResult, error) {
	s.flushCalls = append(s.flushCalls, dryRun)
	return model.ActionResult{
		Action:       "dns-flush",
		Target:       "macos-dns",
		DryRun:       dryRun,
		Succeeded:    true,
		RequiresSudo: true,
		Summary:      "flushed user DNS cache",
		CommandLine:  []string{"dscacheutil", "-flushcache"},
	}, nil
}

type stubDocker struct {
	snap           model.DockerSnapshot
	containerCalls []struct {
		target string
		action model.ServiceAction
		dryRun bool
	}
	brewCalls []struct {
		name   string
		action model.ServiceAction
		dryRun bool
	}
}

func (s *stubDocker) List(_ context.Context) (model.DockerSnapshot, error) {
	return s.snap, nil
}

func (s *stubDocker) ContainerAction(_ context.Context, target string, action model.ServiceAction, dryRun bool) (model.ActionResult, error) {
	s.containerCalls = append(s.containerCalls, struct {
		target string
		action model.ServiceAction
		dryRun bool
	}{target, action, dryRun})
	return model.ActionResult{Action: string(action), Target: target, DryRun: dryRun, Succeeded: true, Summary: string(action) + " " + target}, nil
}

func (s *stubDocker) ContainerLogs(_ context.Context, _ model.ContainerLogsOptions) (string, error) {
	return "log line\n", nil
}

func (s *stubDocker) BrewServiceAction(_ context.Context, name string, action model.ServiceAction, dryRun bool) (model.ActionResult, error) {
	s.brewCalls = append(s.brewCalls, struct {
		name   string
		action model.ServiceAction
		dryRun bool
	}{name, action, dryRun})
	return model.ActionResult{Action: "brew-" + string(action), Target: name, DryRun: dryRun, Succeeded: true, Summary: "brew " + string(action) + " " + name}, nil
}

func sampleProviders() (*stubPorts, *stubTunnels, *stubNet, *stubDocker) {
	sp := &stubPorts{
		snap: model.PortsSnapshot{
			Status: model.StatusAvailable,
			Entries: []model.PortEntry{
				{Port: 80, PID: 100, ProcessName: "launchd", User: "root", Protected: true, ProtectReason: "system denylist"},
				{Port: 3000, PID: 4201, ProcessName: "node", Service: "node", GitRepo: "web-app", User: "dev", Protected: false},
				{Port: 5432, PID: 4202, ProcessName: "postgres", Service: "postgres", GitRepo: "api-svc", User: "dev", Protected: false},
			},
		},
	}
	st := &stubTunnels{
		snap: model.TunnelsSnapshot{
			Status: model.StatusAvailable,
			Active: []model.ActiveTunnel{
				{PID: 7777, HostAlias: "prod-bastion", User: "ops", Forwards: []model.ForwardSpec{{Type: model.ForwardLocal, BindPort: 15432, TargetHost: "10.0.0.2", TargetPort: 5432}}},
			},
			Configs: []model.SSHHostConfig{
				{Alias: "staging-db", HostName: "10.1.0.5", User: "ops"},
			},
		},
	}
	sn := &stubNet{
		snap: model.NetSnapshot{
			Status:      model.StatusAvailable,
			Services:    []model.NetworkService{{Name: "Wi-Fi", Disabled: false}},
			SystemProxy: model.SystemProxy{HTTP: model.ProxyEndpoint{Enabled: true, Host: "127.0.0.1", Port: 7890}},
			EnvProxies:  []model.EnvProxy{{Key: "HTTPS_PROXY", Value: "http://***@proxy:8080"}},
			DNSResolvers: []model.DNSResolver{
				{Index: 1, Domain: "local", Nameservers: []string{"1.1.1.1"}, Reachable: true},
			},
			CustomHosts: []model.HostEntry{{IP: "127.0.0.1", Hostnames: []string{"api.local"}}},
		},
	}
	sd := &stubDocker{
		snap: model.DockerSnapshot{
			Status:       model.StatusAvailable,
			Runtime:      "orbstack",
			DockerStatus: model.StatusAvailable,
			BrewStatus:   model.StatusAvailable,
			Containers: []model.Container{
				{ID: "c1", Name: "pg-dev", Image: "postgres:16", State: "running", Status: "Up 1h", ComposeProject: "myapp"},
				{ID: "c2", Name: "redis-dev", Image: "redis:7", State: "exited", Status: "Exited (0)"},
			},
			BrewServices: []model.BrewService{
				{Name: "postgresql@16", Status: "started", PID: 888, User: "dev"},
			},
		},
	}
	return sp, st, sn, sd
}

func keyRunes(s string) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func loadAllSnapshots(t *testing.T, m *Model) {
	t.Helper()
	cmd := m.Init()
	if cmd == nil {
		t.Fatal("expected Init to return refresh batch cmd")
	}
	// Execute batch messages synchronously.
	msg := cmd()
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		t.Fatalf("expected tea.BatchMsg, got %T", msg)
	}
	for _, sub := range batch {
		if sub == nil {
			continue
		}
		m.Update(sub())
	}
}

// --- Tests ---

func TestTabSwitchingAndCursorNavigation(t *testing.T) {
	sp, st, sn, sd := sampleProviders()
	m := NewModel(context.Background(), Options{
		Providers: model.Providers{Ports: sp, Tunnels: st, Net: sn, Docker: sd},
		Version:   "0.1.0",
	})
	defer m.Cancel()
	loadAllSnapshots(t, m)

	if m.ActiveTab() != TabOverview {
		t.Fatalf("expected initial tab Overview, got %v", m.ActiveTab())
	}

	// Direct 1-5 keys
	m.Update(keyRunes("2"))
	if m.ActiveTab() != TabPorts {
		t.Fatalf("expected TabPorts, got %v", m.ActiveTab())
	}
	m.Update(keyRunes("5"))
	if m.ActiveTab() != TabContainers {
		t.Fatalf("expected TabContainers, got %v", m.ActiveTab())
	}

	// tab / shift+tab / h / l
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	if m.ActiveTab() != TabOverview {
		t.Fatalf("expected wrap to TabOverview, got %v", m.ActiveTab())
	}
	m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	if m.ActiveTab() != TabContainers {
		t.Fatalf("expected shift+tab to TabContainers, got %v", m.ActiveTab())
	}
	m.Update(keyRunes("h"))
	if m.ActiveTab() != TabNetwork {
		t.Fatalf("expected h to TabNetwork, got %v", m.ActiveTab())
	}
	m.Update(keyRunes("l"))
	if m.ActiveTab() != TabContainers {
		t.Fatalf("expected l to TabContainers, got %v", m.ActiveTab())
	}

	// Cursor j/k movement and clamping on Ports tab
	m.Update(keyRunes("2"))
	m.Update(keyRunes("j"))
	m.Update(keyRunes("j"))
	m.Update(keyRunes("j")) // clamped at index 2 (3 items)
	if m.cursors[TabPorts] != 2 {
		t.Fatalf("expected cursor clamped at 2, got %d", m.cursors[TabPorts])
	}
	m.Update(keyRunes("k"))
	if m.cursors[TabPorts] != 1 {
		t.Fatalf("expected cursor at 1, got %d", m.cursors[TabPorts])
	}
}

func TestLiveFilteringAndEscClear(t *testing.T) {
	sp, st, sn, sd := sampleProviders()
	m := NewModel(context.Background(), Options{
		Providers: model.Providers{Ports: sp, Tunnels: st, Net: sn, Docker: sd},
	})
	defer m.Cancel()
	loadAllSnapshots(t, m)

	m.Update(keyRunes("2")) // Ports tab
	m.Update(keyRunes("/"))
	if !m.filtering {
		t.Fatal("expected filtering mode active")
	}
	for _, ch := range "postgres" {
		m.Update(keyRunes(string(ch)))
	}
	if len(m.filteredPorts()) != 1 || m.filteredPorts()[0].ProcessName != "postgres" {
		t.Fatalf("expected filtered ports to contain only postgres, got %+v", m.filteredPorts())
	}

	// Enter applies filter and exits typing focus.
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.filtering {
		t.Fatal("expected filtering input mode closed on Enter")
	}
	if len(m.filteredPorts()) != 1 {
		t.Fatal("expected filter to remain active after Enter")
	}

	// Esc clears active filter.
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.filters[TabPorts] != "" || len(m.filteredPorts()) != 3 {
		t.Fatalf("expected Esc to clear filter, got query=%q count=%d", m.filters[TabPorts], len(m.filteredPorts()))
	}
}

func TestProtectedProcessBlockAndTwoStepForceKill(t *testing.T) {
	sp, st, sn, sd := sampleProviders()
	m := NewModel(context.Background(), Options{
		Providers: model.Providers{Ports: sp, Tunnels: st, Net: sn, Docker: sd},
		DryRun:    true,
	})
	defer m.Cancel()
	loadAllSnapshots(t, m)

	m.Update(keyRunes("2")) // Ports tab, cursor=0 is launchd (Protected: true)
	m.Update(keyRunes("x"))
	if m.confirm != nil {
		t.Fatal("protected process MUST NOT open confirmation prompt")
	}
	if m.notice.level != noticeError || !strings.Contains(m.notice.text, "Blocked") {
		t.Fatalf("expected blocked error notice, got %+v", m.notice)
	}

	// Move to cursor=1 (node, pid 4201, unprotected)
	m.Update(keyRunes("j"))
	m.Update(keyRunes("x"))
	if m.confirm == nil || m.confirm.kind != confirmKillTerm {
		t.Fatalf("expected confirmKillTerm prompt, got %+v", m.confirm)
	}
	viewWithConfirm := m.View()
	if !strings.Contains(viewWithConfirm, "[DRY-RUN]") || !strings.Contains(viewWithConfirm, "SIGTERM") {
		t.Fatalf("expected confirm prompt in view, got:\n%s", viewWithConfirm)
	}

	// Press 'f' to escalate to step 2 (SIGKILL confirmation)
	m.Update(keyRunes("f"))
	if m.confirm == nil || m.confirm.kind != confirmKillForce {
		t.Fatalf("expected two-step confirmKillForce, got %+v", m.confirm)
	}
	if len(sp.killCalls) != 0 {
		t.Fatal("pressing 'f' alone must not execute kill before step-2 confirmation")
	}

	// Confirm step 2 with 'y'
	_, cmd := m.Update(keyRunes("y"))
	if cmd == nil {
		t.Fatal("expected async kill tea.Cmd")
	}
	m.Update(cmd())

	if len(sp.killCalls) != 1 {
		t.Fatalf("expected 1 kill call, got %d", len(sp.killCalls))
	}
	got := sp.killCalls[0]
	if got.PID != 4201 || got.Signal != model.SignalKill || !got.ForceKill || !got.DryRun {
		t.Fatalf("unexpected kill options: %+v", got)
	}
}

func TestContextualActionsAcrossTunnelsNetworkContainers(t *testing.T) {
	sp, st, sn, sd := sampleProviders()
	m := NewModel(context.Background(), Options{
		Providers: model.Providers{Ports: sp, Tunnels: st, Net: sn, Docker: sd},
	})
	defer m.Cancel()
	loadAllSnapshots(t, m)

	// 1. Tunnels: cursor=0 is active tunnel -> stop; cursor=1 is config -> start.
	m.Update(keyRunes("3"))
	m.Update(keyRunes("x"))
	if m.confirm == nil || m.confirm.kind != confirmTunnelStop {
		t.Fatalf("expected confirmTunnelStop, got %+v", m.confirm)
	}
	_, cmd := m.Update(keyRunes("y"))
	m.Update(cmd())
	if len(st.stopCalls) != 1 || st.stopCalls[0].PID != 7777 {
		t.Fatalf("unexpected tunnel stop calls: %+v", st.stopCalls)
	}

	m.Update(keyRunes("j"))
	m.Update(keyRunes("x"))
	if m.confirm == nil || m.confirm.kind != confirmTunnelStart {
		t.Fatalf("expected confirmTunnelStart, got %+v", m.confirm)
	}
	_, cmd = m.Update(keyRunes("y"))
	m.Update(cmd())
	if len(st.startCalls) != 1 || st.startCalls[0].HostAlias != "staging-db" {
		t.Fatalf("unexpected tunnel start calls: %+v", st.startCalls)
	}

	// 2. Network: x -> DNS flush
	m.Update(keyRunes("4"))
	m.Update(keyRunes("x"))
	if m.confirm == nil || m.confirm.kind != confirmDNSFlush {
		t.Fatalf("expected confirmDNSFlush, got %+v", m.confirm)
	}
	_, cmd = m.Update(keyRunes("y"))
	m.Update(cmd())
	if len(sn.flushCalls) != 1 || sn.flushCalls[0] {
		t.Fatalf("unexpected flush calls: %+v", sn.flushCalls)
	}

	// 3. Containers: cursor=0 running pg-dev -> 'r' restart; cursor=2 brew postgresql@16 -> 'y' stop
	m.Update(keyRunes("5"))
	m.Update(keyRunes("x"))
	_, cmd = m.Update(keyRunes("r"))
	m.Update(cmd())
	if len(sd.containerCalls) != 1 || sd.containerCalls[0].target != "pg-dev" || sd.containerCalls[0].action != model.ActionRestart {
		t.Fatalf("unexpected container calls: %+v", sd.containerCalls)
	}

	m.Update(keyRunes("j"))
	m.Update(keyRunes("j"))
	m.Update(keyRunes("x"))
	_, cmd = m.Update(keyRunes("y"))
	m.Update(cmd())
	if len(sd.brewCalls) != 1 || sd.brewCalls[0].name != "postgresql@16" || sd.brewCalls[0].action != model.ActionStop {
		t.Fatalf("unexpected brew calls: %+v", sd.brewCalls)
	}
}

func TestHelpOverlayResponsiveResizeAndCleanQuit(t *testing.T) {
	sp, st, sn, sd := sampleProviders()
	m := NewModel(context.Background(), Options{
		Providers: model.Providers{Ports: sp, Tunnels: st, Net: sn, Docker: sd},
		Timeout:   2 * time.Second,
	})
	loadAllSnapshots(t, m)

	// Help overlay toggle
	m.Update(keyRunes("?"))
	if !m.showHelp {
		t.Fatal("expected help overlay shown")
	}
	if !strings.Contains(m.View(), "Keyboard Shortcuts") {
		t.Fatalf("expected help text in View")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.showHelp {
		t.Fatal("expected Esc to close help overlay")
	}

	// Responsive window resizing across narrow, medium, and wide terminals on every tab
	sizes := []tea.WindowSizeMsg{
		{Width: 60, Height: 18},
		{Width: 100, Height: 30},
		{Width: 160, Height: 45},
	}
	for _, sz := range sizes {
		m.Update(sz)
		for tab := TabOverview; tab < tabCount; tab++ {
			m.activeTab = tab
			out := m.View()
			if strings.TrimSpace(out) == "" {
				t.Fatalf("empty View for tab=%v size=%dx%d", tab, sz.Width, sz.Height)
			}
		}
	}

	// Refresh triggers async batch cmd
	_, rCmd := m.Update(keyRunes("r"))
	if rCmd == nil {
		t.Fatal("expected 'r' to return async refresh tea.Cmd")
	}

	// Clean exit with 'q' cancels model context and returns tea.Quit
	_, quitCmd := m.Update(keyRunes("q"))
	if quitCmd == nil {
		t.Fatal("expected 'q' to return tea.Quit cmd")
	}
	select {
	case <-m.ctx.Done():
	default:
		t.Fatal("expected 'q' to cancel model context immediately")
	}
}

func TestSigtermConfirmCancelAndCtrlCInFilterMode(t *testing.T) {
	sp, st, sn, sd := sampleProviders()
	m := NewModel(context.Background(), Options{
		Providers: model.Providers{Ports: sp, Tunnels: st, Net: sn, Docker: sd},
	})
	defer m.Cancel()
	loadAllSnapshots(t, m)

	// Ports tab -> cursor 1 (node, pid 4201) -> x -> n cancels without calling Kill.
	m.Update(keyRunes("2"))
	m.Update(keyRunes("j"))
	m.Update(keyRunes("x"))
	if m.confirm == nil {
		t.Fatal("expected confirmation prompt")
	}
	m.Update(keyRunes("n"))
	if m.confirm != nil {
		t.Fatal("expected confirmation prompt dismissed on 'n'")
	}
	if len(sp.killCalls) != 0 {
		t.Fatal("expected zero kill calls when canceled")
	}

	// Now confirm SIGTERM directly with 'y'.
	m.Update(keyRunes("x"))
	_, cmd := m.Update(keyRunes("y"))
	if cmd == nil {
		t.Fatal("expected async kill cmd")
	}
	m.Update(cmd())
	if len(sp.killCalls) != 1 || sp.killCalls[0].Signal != model.SignalTerm || sp.killCalls[0].ForceKill {
		t.Fatalf("expected SIGTERM without force kill, got %+v", sp.killCalls)
	}

	// Enter filter mode, verify 'q' types into filter while ctrl+c quits & cancels ctx.
	m.Update(keyRunes("/"))
	m.Update(keyRunes("q"))
	if m.filters[TabPorts] != "q" {
		t.Fatalf("expected 'q' appended to filter, got %q", m.filters[TabPorts])
	}
	_, quitCmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if quitCmd == nil {
		t.Fatal("expected ctrl+c to return tea.Quit even in filter mode")
	}
	select {
	case <-m.ctx.Done():
	default:
		t.Fatal("expected ctrl+c to cancel model context")
	}
}

