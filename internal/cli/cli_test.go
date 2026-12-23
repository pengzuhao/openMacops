package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/penghao/macops/internal/model"
)

// --- Fake Providers ---

type fakePortsProvider struct {
	listFn func(ctx context.Context) (model.PortsSnapshot, error)
	killFn func(ctx context.Context, opts model.KillOptions) (model.ActionResult, error)
}

func (f *fakePortsProvider) List(ctx context.Context) (model.PortsSnapshot, error) {
	if f.listFn != nil {
		return f.listFn(ctx)
	}
	return model.PortsSnapshot{Status: model.StatusAvailable}, nil
}

func (f *fakePortsProvider) Kill(ctx context.Context, opts model.KillOptions) (model.ActionResult, error) {
	if f.killFn != nil {
		return f.killFn(ctx, opts)
	}
	return model.ActionResult{Action: "kill", Target: fmt.Sprintf("%d", opts.PID), DryRun: opts.DryRun, Succeeded: true}, nil
}

type fakeTunnelsProvider struct {
	listFn  func(ctx context.Context) (model.TunnelsSnapshot, error)
	startFn func(ctx context.Context, opts model.StartTunnelOptions) (model.ActionResult, error)
	stopFn  func(ctx context.Context, opts model.StopTunnelOptions) (model.ActionResult, error)
}

func (f *fakeTunnelsProvider) List(ctx context.Context) (model.TunnelsSnapshot, error) {
	if f.listFn != nil {
		return f.listFn(ctx)
	}
	return model.TunnelsSnapshot{Status: model.StatusAvailable}, nil
}

func (f *fakeTunnelsProvider) Start(ctx context.Context, opts model.StartTunnelOptions) (model.ActionResult, error) {
	if f.startFn != nil {
		return f.startFn(ctx, opts)
	}
	return model.ActionResult{Action: "tunnel-start", Target: opts.HostAlias, DryRun: opts.DryRun, Succeeded: true}, nil
}

func (f *fakeTunnelsProvider) Stop(ctx context.Context, opts model.StopTunnelOptions) (model.ActionResult, error) {
	if f.stopFn != nil {
		return f.stopFn(ctx, opts)
	}
	return model.ActionResult{Action: "tunnel-stop", Target: opts.Alias, DryRun: opts.DryRun, Succeeded: true}, nil
}

type fakeNetProvider struct {
	inspectFn func(ctx context.Context) (model.NetSnapshot, error)
	checkFn   func(ctx context.Context, host string, port int) (model.ConnectivityCheck, error)
	flushFn   func(ctx context.Context, dryRun bool) (model.ActionResult, error)
}

func (f *fakeNetProvider) Inspect(ctx context.Context) (model.NetSnapshot, error) {
	if f.inspectFn != nil {
		return f.inspectFn(ctx)
	}
	return model.NetSnapshot{Status: model.StatusAvailable}, nil
}

func (f *fakeNetProvider) CheckPort(ctx context.Context, host string, port int) (model.ConnectivityCheck, error) {
	if f.checkFn != nil {
		return f.checkFn(ctx, host, port)
	}
	return model.ConnectivityCheck{Target: fmt.Sprintf("%s:%d", host, port), Reachable: true, LatencyMs: 4}, nil
}

func (f *fakeNetProvider) FlushDNS(ctx context.Context, dryRun bool) (model.ActionResult, error) {
	if f.flushFn != nil {
		return f.flushFn(ctx, dryRun)
	}
	return model.ActionResult{
		Action:       "dns-flush",
		Target:       "macos-dns",
		DryRun:       dryRun,
		Succeeded:    true,
		RequiresSudo: true,
		CommandLine:  []string{"dscacheutil", "-flushcache"},
	}, nil
}

type fakeDockerProvider struct {
	listFn      func(ctx context.Context) (model.DockerSnapshot, error)
	containerFn func(ctx context.Context, target string, action model.ServiceAction, dryRun bool) (model.ActionResult, error)
	logsFn      func(ctx context.Context, opts model.ContainerLogsOptions) (string, error)
	brewFn      func(ctx context.Context, name string, action model.ServiceAction, dryRun bool) (model.ActionResult, error)
}

func (f *fakeDockerProvider) List(ctx context.Context) (model.DockerSnapshot, error) {
	if f.listFn != nil {
		return f.listFn(ctx)
	}
	return model.DockerSnapshot{Status: model.StatusAvailable, DockerStatus: model.StatusAvailable, BrewStatus: model.StatusAvailable}, nil
}

func (f *fakeDockerProvider) ContainerAction(ctx context.Context, target string, action model.ServiceAction, dryRun bool) (model.ActionResult, error) {
	if f.containerFn != nil {
		return f.containerFn(ctx, target, action, dryRun)
	}
	return model.ActionResult{Action: string(action), Target: target, DryRun: dryRun, Succeeded: true}, nil
}

func (f *fakeDockerProvider) ContainerLogs(ctx context.Context, opts model.ContainerLogsOptions) (string, error) {
	if f.logsFn != nil {
		return f.logsFn(ctx, opts)
	}
	return "line1\nline2\n", nil
}

func (f *fakeDockerProvider) BrewServiceAction(ctx context.Context, name string, action model.ServiceAction, dryRun bool) (model.ActionResult, error) {
	if f.brewFn != nil {
		return f.brewFn(ctx, name, action, dryRun)
	}
	return model.ActionResult{Action: "brew-" + string(action), Target: name, DryRun: dryRun, Succeeded: true}, nil
}

func newTestApp(p model.Providers) (*App, *bytes.Buffer, *bytes.Buffer) {
	var outBuf, errBuf bytes.Buffer
	app := &App{
		Providers:      p,
		Version:        "1.2.3-test",
		DefaultTimeout: 5 * time.Second,
		Stdout:         &outBuf,
		Stderr:         &errBuf,
		IsTTY:          func() bool { return false },
	}
	return app, &outBuf, &errBuf
}

// --- Tests ---

func TestVersionAndHelpFlags(t *testing.T) {
	app, out, errOut := newTestApp(model.Providers{})

	if code := app.Run(context.Background(), []string{"--version"}); code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errOut.String())
	}
	if !strings.Contains(out.String(), "macops 1.2.3-test") {
		t.Fatalf("unexpected version output: %q", out.String())
	}

	out.Reset()
	if code := app.Run(context.Background(), []string{"-v", "--json"}); code != 0 {
		t.Fatalf("expected exit 0 for -v --json, got %d", code)
	}
	var ver map[string]string
	if err := json.Unmarshal(out.Bytes(), &ver); err != nil || ver["version"] != "1.2.3-test" {
		t.Fatalf("unexpected version json: %q err=%v", out.String(), err)
	}

	out.Reset()
	if code := app.Run(context.Background(), []string{"--help"}); code != 0 {
		t.Fatalf("expected exit 0 for --help, got %d", code)
	}
	if !strings.Contains(out.String(), "macops status") {
		t.Fatalf("expected usage text, got: %q", out.String())
	}

	out.Reset()
	if code := app.Run(context.Background(), []string{"ports", "-h"}); code != 0 {
		t.Fatalf("expected exit 0 for ports -h, got %d", code)
	}
	if !strings.Contains(out.String(), "macops ports kill") {
		t.Fatalf("expected ports help, got: %q", out.String())
	}
}

func TestBareCommandTTYAndNonTTY(t *testing.T) {
	p := model.Providers{
		Ports:   &fakePortsProvider{},
		Tunnels: &fakeTunnelsProvider{},
		Net:     &fakeNetProvider{},
		Docker:  &fakeDockerProvider{},
	}

	t.Run("TTY launches TUI with dry-run and timeout", func(t *testing.T) {
		app, _, _ := newTestApp(p)
		app.IsTTY = func() bool { return true }
		var launched bool
		var gotCfg TUIConfig
		app.RunTUI = func(_ context.Context, cfg TUIConfig) error {
			launched = true
			gotCfg = cfg
			return nil
		}
		code := app.Run(context.Background(), []string{"--dry-run", "--timeout", "9s"})
		if code != 0 {
			t.Fatalf("expected exit 0, got %d", code)
		}
		if !launched {
			t.Fatal("expected TUI to launch on TTY")
		}
		if !gotCfg.DryRun || gotCfg.Timeout != 9*time.Second || gotCfg.Version != "1.2.3-test" {
			t.Fatalf("unexpected TUIConfig: %+v", gotCfg)
		}
	})

	t.Run("Non-TTY prints status summary instead of TUI", func(t *testing.T) {
		app, out, _ := newTestApp(p)
		app.IsTTY = func() bool { return false }
		app.RunTUI = func(_ context.Context, _ TUIConfig) error {
			t.Fatal("TUI should not launch on non-TTY")
			return nil
		}
		if code := app.Run(context.Background(), nil); code != 0 {
			t.Fatalf("expected exit 0, got %d", code)
		}
		if !strings.Contains(out.String(), "macops status") {
			t.Fatalf("expected status summary on non-TTY, got: %q", out.String())
		}
	})

	t.Run("Bare --json skips TUI even on TTY", func(t *testing.T) {
		app, out, _ := newTestApp(p)
		app.IsTTY = func() bool { return true }
		app.RunTUI = func(_ context.Context, _ TUIConfig) error {
			t.Fatal("TUI should not launch when --json is set")
			return nil
		}
		if code := app.Run(context.Background(), []string{"--json"}); code != 0 {
			t.Fatalf("expected exit 0, got %d", code)
		}
		var rep model.StatusReport
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatalf("invalid json: %v\n%s", err, out.String())
		}
	})
}

func TestStatusConcurrentAndNonNullJSON(t *testing.T) {
	var inFlight atomic.Int32
	var maxInFlight atomic.Int32
	gate := make(chan struct{})

	track := func(ctx context.Context) {
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		if cur == 4 {
			close(gate)
		}
		select {
		case <-gate:
		case <-ctx.Done():
		}
		inFlight.Add(-1)
	}

	p := model.Providers{
		Ports: &fakePortsProvider{listFn: func(ctx context.Context) (model.PortsSnapshot, error) {
			track(ctx)
			// Deliberately leave Entries nil to verify normalization to [].
			return model.PortsSnapshot{Status: model.StatusAvailable}, nil
		}},
		Tunnels: &fakeTunnelsProvider{listFn: func(ctx context.Context) (model.TunnelsSnapshot, error) {
			track(ctx)
			return model.TunnelsSnapshot{Status: model.StatusAvailable}, nil
		}},
		Net: &fakeNetProvider{inspectFn: func(ctx context.Context) (model.NetSnapshot, error) {
			track(ctx)
			return model.NetSnapshot{Status: model.StatusAvailable}, nil
		}},
		Docker: &fakeDockerProvider{listFn: func(ctx context.Context) (model.DockerSnapshot, error) {
			track(ctx)
			return model.DockerSnapshot{Status: model.StatusDegraded, DockerStatus: model.StatusUnavailable, BrewStatus: model.StatusAvailable}, nil
		}},
	}

	beforeGoroutines := runtime.NumGoroutine()
	app, out, errOut := newTestApp(p)
	code := app.Run(context.Background(), []string{"status", "--json"})
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errOut.String())
	}
	if maxInFlight.Load() < 4 {
		t.Fatalf("expected all 4 providers to run concurrently, maxInFlight=%d", maxInFlight.Load())
	}

	raw := out.String()
	// Verify deterministic non-null empty arrays in JSON.
	for _, mustContain := range []string{
		`"entries": []`,
		`"configs": []`,
		`"active": []`,
		`"interfaces": []`,
		`"services": []`,
		`"env_proxies": []`,
		`"dns_resolvers": []`,
		`"custom_hosts": []`,
		`"containers": []`,
		`"brew_services": []`,
	} {
		if !strings.Contains(raw, mustContain) {
			t.Errorf("expected JSON to contain %s, got:\n%s", mustContain, raw)
		}
	}

	// Give runtime a brief moment to reclaim exited goroutines.
	time.Sleep(10 * time.Millisecond)
	afterGoroutines := runtime.NumGoroutine()
	if afterGoroutines > beforeGoroutines+4 {
		t.Errorf("possible goroutine leak: before=%d after=%d", beforeGoroutines, afterGoroutines)
	}
}

func TestGlobalFlagsBeforeAndAfterSubcommand(t *testing.T) {
	var gotKill model.KillOptions
	var gotDeadline bool

	p := model.Providers{
		Ports: &fakePortsProvider{
			killFn: func(ctx context.Context, opts model.KillOptions) (model.ActionResult, error) {
				gotKill = opts
				_, gotDeadline = ctx.Deadline()
				return model.ActionResult{
					Action:      "kill",
					Target:      "4242",
					DryRun:      opts.DryRun,
					Succeeded:   true,
					Summary:     "would send SIGKILL to pid 4242",
					CommandLine: []string{"kill", "-KILL", "4242"},
				}, nil
			},
		},
	}

	app, out, errOut := newTestApp(p)
	code := app.Run(context.Background(), []string{"--timeout", "3s", "ports", "kill", "4242", "--force", "--dry-run", "--json"})
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q stdout=%q)", code, errOut.String(), out.String())
	}
	if !gotDeadline {
		t.Error("expected context deadline to be set")
	}
	if gotKill.PID != 4242 || !gotKill.ForceKill || gotKill.Signal != model.SignalKill || !gotKill.DryRun {
		t.Fatalf("unexpected KillOptions: %+v", gotKill)
	}

	var res model.ActionResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if !res.DryRun || !res.Succeeded {
		t.Fatalf("unexpected ActionResult: %+v", res)
	}
}

func TestJSONErrorEnvelope(t *testing.T) {
	p := model.Providers{
		Ports: &fakePortsProvider{
			killFn: func(_ context.Context, _ model.KillOptions) (model.ActionResult, error) {
				return model.ActionResult{}, fmt.Errorf("%w: launchd cannot be killed", model.ErrProtectedProcess)
			},
		},
	}

	app, out, errOut := newTestApp(p)
	code := app.Run(context.Background(), []string{"ports", "kill", "1", "--json"})
	if code == 0 {
		t.Fatal("expected non-zero exit code")
	}
	if errOut.Len() != 0 {
		t.Fatalf("expected empty stderr in --json error mode, got: %q", errOut.String())
	}

	var env ErrorEnvelope
	if err := json.Unmarshal(out.Bytes(), &env); err != nil {
		t.Fatalf("expected valid JSON error envelope on stdout, got %q: %v", out.String(), err)
	}
	if env.Code != "protected_process" || !strings.Contains(env.Error, "launchd") {
		t.Fatalf("unexpected error envelope: %+v", env)
	}

	// Unknown command with --json before subcommand also emits JSON error on stdout.
	out.Reset()
	code = app.Run(context.Background(), []string{"--json", "nope"})
	if code == 0 {
		t.Fatal("expected non-zero exit code for unknown command")
	}
	env = ErrorEnvelope{}
	if err := json.Unmarshal(out.Bytes(), &env); err != nil {
		t.Fatalf("expected valid JSON error envelope, got %q", out.String())
	}
	if env.Code != "invalid_input" {
		t.Fatalf("expected invalid_input code, got %+v", env)
	}
}

func TestTunnelsSubcommands(t *testing.T) {
	var started model.StartTunnelOptions
	var stopped []model.StopTunnelOptions

	p := model.Providers{
		Tunnels: &fakeTunnelsProvider{
			listFn: func(_ context.Context) (model.TunnelsSnapshot, error) {
				return model.TunnelsSnapshot{
					Status: model.StatusAvailable,
					Configs: []model.SSHHostConfig{
						{Alias: "prod-db", HostName: "10.0.0.5", User: "ops"},
					},
					Active: []model.ActiveTunnel{
						{PID: 9001, HostAlias: "prod-db", User: "ops", Forwards: []model.ForwardSpec{{Type: model.ForwardLocal, BindPort: 5432, TargetHost: "127.0.0.1", TargetPort: 5432}}},
					},
				}, nil
			},
			startFn: func(_ context.Context, opts model.StartTunnelOptions) (model.ActionResult, error) {
				started = opts
				return model.ActionResult{Action: "start", Target: opts.HostAlias, DryRun: opts.DryRun, Succeeded: true}, nil
			},
			stopFn: func(_ context.Context, opts model.StopTunnelOptions) (model.ActionResult, error) {
				stopped = append(stopped, opts)
				return model.ActionResult{Action: "stop", DryRun: opts.DryRun, Succeeded: true}, nil
			},
		},
	}

	app, out, errOut := newTestApp(p)
	if code := app.Run(context.Background(), []string{"tunnels"}); code != 0 {
		t.Fatalf("tunnels list failed: code=%d stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "prod-db") {
		t.Fatalf("expected prod-db in output, got: %q", out.String())
	}

	out.Reset()
	if code := app.Run(context.Background(), []string{"tunnels", "start", "prod-db", "--dry-run"}); code != 0 {
		t.Fatalf("tunnels start failed: code=%d stderr=%q", code, errOut.String())
	}
	if started.HostAlias != "prod-db" || !started.DryRun {
		t.Fatalf("unexpected start opts: %+v", started)
	}

	if code := app.Run(context.Background(), []string{"tunnels", "stop", "9001", "--dry-run"}); code != 0 {
		t.Fatalf("tunnels stop by pid failed: %d", code)
	}
	if code := app.Run(context.Background(), []string{"tunnels", "stop", "prod-db"}); code != 0 {
		t.Fatalf("tunnels stop by alias failed: %d", code)
	}
	if len(stopped) != 2 || stopped[0].PID != 9001 || !stopped[0].DryRun || stopped[1].Alias != "prod-db" || stopped[1].DryRun {
		t.Fatalf("unexpected stop calls: %+v", stopped)
	}
}

func TestNetSubcommands(t *testing.T) {
	var checkedHost string
	var checkedPort int
	var flushedDryRun bool

	p := model.Providers{
		Net: &fakeNetProvider{
			inspectFn: func(_ context.Context) (model.NetSnapshot, error) {
				return model.NetSnapshot{
					Status:   model.StatusAvailable,
					Services: []model.NetworkService{{Name: "Wi-Fi", Disabled: false}},
				}, nil
			},
			checkFn: func(_ context.Context, host string, port int) (model.ConnectivityCheck, error) {
				checkedHost, checkedPort = host, port
				return model.ConnectivityCheck{Target: "127.0.0.1:5432", Reachable: true, LatencyMs: 2}, nil
			},
			flushFn: func(_ context.Context, dryRun bool) (model.ActionResult, error) {
				flushedDryRun = dryRun
				return model.ActionResult{Action: "dns-flush", Target: "macos-dns", DryRun: dryRun, Succeeded: true, RequiresSudo: true}, nil
			},
		},
	}

	app, out, errOut := newTestApp(p)
	if code := app.Run(context.Background(), []string{"net"}); code != 0 {
		t.Fatalf("net status failed: code=%d stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "Wi-Fi") {
		t.Fatalf("expected Wi-Fi in net output: %q", out.String())
	}

	out.Reset()
	if code := app.Run(context.Background(), []string{"net", "check", "127.0.0.1:5432", "--json"}); code != 0 {
		t.Fatalf("net check failed: code=%d stderr=%q", code, errOut.String())
	}
	if checkedHost != "127.0.0.1" || checkedPort != 5432 {
		t.Fatalf("unexpected check args: %s:%d", checkedHost, checkedPort)
	}

	// Invalid host:port returns invalid_input.
	out.Reset()
	if code := app.Run(context.Background(), []string{"net", "check", "badtarget", "--json"}); code == 0 {
		t.Fatal("expected error for invalid host:port")
	}

	out.Reset()
	if code := app.Run(context.Background(), []string{"net", "dns-flush", "--dry-run"}); code != 0 {
		t.Fatalf("net dns-flush failed: %d", code)
	}
	if !flushedDryRun || !strings.Contains(out.String(), "[DRY-RUN]") {
		t.Fatalf("expected dry-run dns flush output, got: %q", out.String())
	}
}

func TestDockerSubcommands(t *testing.T) {
	var gotTarget string
	var gotAction model.ServiceAction
	var gotDryRun bool
	var gotLogsOpts model.ContainerLogsOptions
	var gotBrewName string
	var gotBrewAction model.ServiceAction

	p := model.Providers{
		Docker: &fakeDockerProvider{
			listFn: func(_ context.Context) (model.DockerSnapshot, error) {
				return model.DockerSnapshot{
					Status:       model.StatusAvailable,
					Runtime:      "orbstack",
					DockerStatus: model.StatusAvailable,
					BrewStatus:   model.StatusAvailable,
					Containers:   []model.Container{{ID: "abc", Name: "pg", Image: "postgres:16", State: "running", Status: "Up 2h"}},
					BrewServices: []model.BrewService{{Name: "redis", Status: "started", PID: 555, User: "dev"}},
				}, nil
			},
			containerFn: func(_ context.Context, target string, action model.ServiceAction, dryRun bool) (model.ActionResult, error) {
				gotTarget, gotAction, gotDryRun = target, action, dryRun
				return model.ActionResult{Action: string(action), Target: target, DryRun: dryRun, Succeeded: true}, nil
			},
			logsFn: func(_ context.Context, opts model.ContainerLogsOptions) (string, error) {
				gotLogsOpts = opts
				return "booting db\nready\n", nil
			},
			brewFn: func(_ context.Context, name string, action model.ServiceAction, dryRun bool) (model.ActionResult, error) {
				gotBrewName, gotBrewAction, gotDryRun = name, action, dryRun
				return model.ActionResult{Action: "brew-" + string(action), Target: name, DryRun: dryRun, Succeeded: true}, nil
			},
		},
	}

	app, out, errOut := newTestApp(p)
	if code := app.Run(context.Background(), []string{"docker"}); code != 0 {
		t.Fatalf("docker list failed: code=%d stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "orbstack") || !strings.Contains(out.String(), "redis") {
		t.Fatalf("unexpected docker list output: %q", out.String())
	}

	if code := app.Run(context.Background(), []string{"docker", "restart", "pg", "--dry-run"}); code != 0 {
		t.Fatalf("docker restart failed: %d", code)
	}
	if gotTarget != "pg" || gotAction != model.ActionRestart || !gotDryRun {
		t.Fatalf("unexpected container action: target=%q action=%q dryRun=%v", gotTarget, gotAction, gotDryRun)
	}

	out.Reset()
	if code := app.Run(context.Background(), []string{"docker", "logs", "pg", "--tail", "50", "--json"}); code != 0 {
		t.Fatalf("docker logs failed: code=%d stderr=%q", code, errOut.String())
	}
	if gotLogsOpts.Target != "pg" || gotLogsOpts.Tail != 50 {
		t.Fatalf("unexpected logs opts: %+v", gotLogsOpts)
	}
	var logsOut containerLogsOutput
	if err := json.Unmarshal(out.Bytes(), &logsOut); err != nil || !strings.Contains(logsOut.Logs, "ready") {
		t.Fatalf("unexpected logs json: %q err=%v", out.String(), err)
	}

	if code := app.Run(context.Background(), []string{"docker", "brew", "stop", "redis", "--dry-run"}); code != 0 {
		t.Fatalf("docker brew stop failed: %d", code)
	}
	if gotBrewName != "redis" || gotBrewAction != model.ActionStop || !gotDryRun {
		t.Fatalf("unexpected brew action: name=%q action=%q dryRun=%v", gotBrewName, gotBrewAction, gotDryRun)
	}
}

func TestStatusHandlesProviderErrorsGracefully(t *testing.T) {
	p := model.Providers{
		Ports: &fakePortsProvider{listFn: func(_ context.Context) (model.PortsSnapshot, error) {
			return model.PortsSnapshot{}, errors.New("lsof failed")
		}},
		// Leave other providers nil to ensure graceful degradation.
	}

	app, out, _ := newTestApp(p)
	if code := app.Run(context.Background(), []string{"status", "--json"}); code != 0 {
		t.Fatalf("expected status to degrade gracefully, got exit %d", code)
	}
	var rep model.StatusReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if rep.Ports.Status != model.StatusUnavailable || !strings.Contains(rep.Ports.Message, "lsof failed") {
		t.Fatalf("unexpected ports degraded snapshot: %+v", rep.Ports)
	}
	if rep.Tunnels.Status != model.StatusUnavailable || rep.Network.Status != model.StatusUnavailable || rep.Docker.Status != model.StatusUnavailable {
		t.Fatalf("expected nil providers to report unavailable: %+v", rep)
	}
}

func TestCollectStatusContextCancellationNoLeak(t *testing.T) {
	p := model.Providers{
		Ports: &fakePortsProvider{listFn: func(ctx context.Context) (model.PortsSnapshot, error) {
			<-ctx.Done()
			return model.PortsSnapshot{}, ctx.Err()
		}},
		Tunnels: &fakeTunnelsProvider{listFn: func(ctx context.Context) (model.TunnelsSnapshot, error) {
			<-ctx.Done()
			return model.TunnelsSnapshot{}, ctx.Err()
		}},
		Net: &fakeNetProvider{inspectFn: func(ctx context.Context) (model.NetSnapshot, error) {
			<-ctx.Done()
			return model.NetSnapshot{}, ctx.Err()
		}},
		Docker: &fakeDockerProvider{listFn: func(ctx context.Context) (model.DockerSnapshot, error) {
			<-ctx.Done()
			return model.DockerSnapshot{}, ctx.Err()
		}},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	before := runtime.NumGoroutine()
	rep := CollectStatus(ctx, p)
	if rep.Ports.Status != model.StatusUnavailable || rep.Docker.Status != model.StatusUnavailable {
		t.Fatalf("expected unavailable status on canceled context: %+v", rep)
	}
	time.Sleep(10 * time.Millisecond)
	after := runtime.NumGoroutine()
	if after > before+4 {
		t.Errorf("possible goroutine leak after cancellation: before=%d after=%d", before, after)
	}
}

func TestValidationEdgeCases(t *testing.T) {
	var gotTail int
	p := model.Providers{
		Ports:   &fakePortsProvider{},
		Tunnels: &fakeTunnelsProvider{},
		Net:     &fakeNetProvider{},
		Docker: &fakeDockerProvider{
			logsFn: func(_ context.Context, opts model.ContainerLogsOptions) (string, error) {
				gotTail = opts.Tail
				return "ok\n", nil
			},
		},
	}

	app, out, _ := newTestApp(p)

	cases := [][]string{
		{"ports", "kill"},
		{"ports", "kill", "not-a-pid"},
		{"ports", "kill", "0"},
		{"ports", "list", "--force"},
		{"tunnels", "start", "--", "-bad-alias"},
		{"docker", "logs", "pg", "--tail", "0"},
		{"docker", "brew", "invalid", "redis"},
		{"--timeout", "0s", "status"},
	}
	for _, args := range cases {
		out.Reset()
		withJSON := append([]string{"--json"}, args...)
		code := app.Run(context.Background(), withJSON)
		if code == 0 {
			t.Errorf("expected non-zero exit for %v", withJSON)
			continue
		}
		var env ErrorEnvelope
		if err := json.Unmarshal(out.Bytes(), &env); err != nil {
			t.Errorf("expected JSON error envelope for %v, got %q: %v", withJSON, out.String(), err)
			continue
		}
		if env.Code != "invalid_input" {
			t.Errorf("expected invalid_input for %v, got %+v", withJSON, env)
		}
	}

	// Tail > 1000 clamps to 1000.
	out.Reset()
	if code := app.Run(context.Background(), []string{"docker", "logs", "pg", "--tail", "5000"}); code != 0 {
		t.Fatalf("expected exit 0 for clamped tail, got %d", code)
	}
	if gotTail != 1000 {
		t.Fatalf("expected tail clamped to 1000, got %d", gotTail)
	}
}

func TestUXFixes_CLIQuickFilterVersionKillHintTunnelsNetAndGrammar(t *testing.T) {
	p := model.Providers{
		Ports: &fakePortsProvider{
			listFn: func(_ context.Context) (model.PortsSnapshot, error) {
				return model.PortsSnapshot{
					Status:  model.StatusAvailable,
					Message: "user-owned ports (run with sudo for root sockets)",
					Entries: []model.PortEntry{
						{Port: 3000, Address: "127.0.0.1", PID: 4001, ProcessName: "node", Service: "vite", Project: "web"},
						{Port: 8080, Address: "127.0.0.1", PID: 4002, ProcessName: "go", Service: "go", Project: "api"},
					},
				}, nil
			},
		},
		Tunnels: &fakeTunnelsProvider{
			listFn: func(_ context.Context) (model.TunnelsSnapshot, error) {
				return model.TunnelsSnapshot{
					Status: model.StatusAvailable,
					Configs: []model.SSHHostConfig{
						{Alias: "db-tunnel", HostName: "10.0.0.2", Forwards: []model.ForwardSpec{{Type: model.ForwardLocal, BindPort: 5432, TargetHost: "127.0.0.1", TargetPort: 5432}}},
						{Alias: "plain-box", HostName: "10.0.0.3"},
					},
				}, nil
			},
		},
		Net: &fakeNetProvider{
			inspectFn: func(_ context.Context) (model.NetSnapshot, error) {
				return model.NetSnapshot{
					Status: model.StatusAvailable,
					Interfaces: []model.NetworkInterface{
						{Name: "en0", Kind: "en", IPv4: []string{"192.168.1.5"}},
						{Name: "utun4", Kind: "vpn", IPv4: []string{"198.18.0.1"}, IsVPN: true},
					},
					Services: []model.NetworkService{{Name: "Wi-Fi"}},
					DNSResolvers: []model.DNSResolver{
						{Index: 1, Nameservers: []string{"1.1.1.1"}, Reachable: true},
						{Index: 2, Domain: "local", Reachable: false},
						{Index: 3, Domain: "254.169.in-addr.arpa", Reachable: false},
					},
					CustomHosts: []model.HostEntry{{IP: "127.0.0.1", Hostnames: []string{"dev.local"}}},
				}, nil
			},
			flushFn: func(_ context.Context, dryRun bool) (model.ActionResult, error) {
				return model.ActionResult{
					Action:       "dns-flush",
					Target:       "macos-dns-cache",
					DryRun:       dryRun,
					Succeeded:    true,
					RequiresSudo: true,
					Summary:      "dry-run: would flush DNS cache",
					CommandLine:  []string{"dscacheutil", "-flushcache", "&&", "sudo", "killall", "-HUP", "mDNSResponder"},
				}, nil
			},
		},
		Docker: &fakeDockerProvider{},
	}

	app, out, errOut := newTestApp(p)

	// 1. macops version subcommand (text + JSON)
	if code := app.Run(context.Background(), []string{"version"}); code != 0 || !strings.Contains(out.String(), "macops 1.2.3-test") {
		t.Fatalf("macops version failed: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}
	out.Reset()
	if code := app.Run(context.Background(), []string{"version", "--json"}); code != 0 || !strings.Contains(out.String(), `"version": "1.2.3-test"`) {
		t.Fatalf("macops version --json failed: code=%d out=%q", code, out.String())
	}

	// 2. macops kill <pid> helpful hint
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"kill", "1234"}); code != 2 || !strings.Contains(errOut.String(), "macops ports kill 1234") {
		t.Fatalf("macops kill hint failed: code=%d err=%q", code, errOut.String())
	}

	// 3. macops ports <port|query> quick filter
	out.Reset()
	if code := app.Run(context.Background(), []string{"ports", "8080"}); code != 0 {
		t.Fatalf("macops ports 8080 failed: code=%d err=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "8080") || strings.Contains(out.String(), "3000") {
		t.Fatalf("expected only port 8080, got:\n%s", out.String())
	}

	out.Reset()
	if code := app.Run(context.Background(), []string{"ports", "vite", "--json"}); code != 0 {
		t.Fatalf("macops ports vite --json failed: code=%d", code)
	}
	var portsSnap model.PortsSnapshot
	if err := json.Unmarshal(out.Bytes(), &portsSnap); err != nil || len(portsSnap.Entries) != 1 || portsSnap.Entries[0].Port != 3000 {
		t.Fatalf("expected filtered JSON with port 3000, got: %s (err=%v)", out.String(), err)
	}

	// 4. Honest tunnels view: hides plain-box by default, reveals with --all
	out.Reset()
	if code := app.Run(context.Background(), []string{"tunnels"}); code != 0 {
		t.Fatalf("macops tunnels failed: code=%d", code)
	}
	if !strings.Contains(out.String(), "1 configured tunnel") || !strings.Contains(out.String(), "db-tunnel") || strings.Contains(out.String(), "plain-box") || !strings.Contains(out.String(), "1 plain SSH host without port forwards hidden") {
		t.Fatalf("unexpected default tunnels output:\n%s", out.String())
	}

	out.Reset()
	if code := app.Run(context.Background(), []string{"tunnels", "--all"}); code != 0 {
		t.Fatalf("macops tunnels --all failed: code=%d", code)
	}
	if !strings.Contains(out.String(), "plain-box") || !strings.Contains(out.String(), "Plain SSH Hosts") {
		t.Fatalf("expected plain-box in tunnels --all output:\n%s", out.String())
	}

	// 5. Cleaner net view: active interfaces + VPN + filtered DNS + --all
	out.Reset()
	if code := app.Run(context.Background(), []string{"net"}); code != 0 {
		t.Fatalf("macops net failed: code=%d", code)
	}
	netOut := out.String()
	if !strings.Contains(netOut, "Active Interfaces:") || !strings.Contains(netOut, "192.168.1.5") || !strings.Contains(netOut, "utun4") || strings.Contains(netOut, "254.169.in-addr.arpa") || !strings.Contains(netOut, "2 system mDNS/ARPA resolvers hidden") {
		t.Fatalf("unexpected default net output:\n%s", netOut)
	}

	out.Reset()
	if code := app.Run(context.Background(), []string{"net", "--all"}); code != 0 {
		t.Fatalf("macops net --all failed: code=%d", code)
	}
	if !strings.Contains(out.String(), "254.169.in-addr.arpa") {
		t.Fatalf("expected reverse-ARPA resolver in net --all output:\n%s", out.String())
	}

	// 6. Valid dns-flush --dry-run copyable command with &&
	out.Reset()
	if code := app.Run(context.Background(), []string{"net", "dns-flush", "--dry-run"}); code != 0 {
		t.Fatalf("macops net dns-flush --dry-run failed: code=%d", code)
	}
	if !strings.Contains(out.String(), "dscacheutil -flushcache && sudo killall -HUP mDNSResponder") {
		t.Fatalf("expected && joined dns-flush command, got:\n%s", out.String())
	}

	// 7. Singular/plural grammar in status summary ("1 custom host", "1 DNS resolver", "1 configured tunnel")
	out.Reset()
	if code := app.Run(context.Background(), []string{"status"}); code != 0 {
		t.Fatalf("macops status failed: code=%d", code)
	}
	statusOut := out.String()
	for _, want := range []string{"1 configured tunnel", "1 plain SSH host", "1 DNS resolver", "1 custom host", "en0 192.168.1.5", "VPN utun4"} {
		if !strings.Contains(statusOut, want) {
			t.Errorf("status output missing %q:\n%s", want, statusOut)
		}
	}
	if strings.Contains(statusOut, "1 custom hosts") {
		t.Errorf("status output still has plural bug '1 custom hosts':\n%s", statusOut)
	}
}

func TestPortsCLIProtoColumnAndFilter(t *testing.T) {
	p := model.Providers{
		Ports: &fakePortsProvider{
			listFn: func(_ context.Context) (model.PortsSnapshot, error) {
				return model.PortsSnapshot{
					Status: model.StatusAvailable,
					Entries: []model.PortEntry{
						{Protocol: "tcp", Address: "127.0.0.1", Port: 3000, PID: 4001, ProcessName: "node", Service: "vite"},
						{Protocol: "udp", Address: "*", Port: 5353, PID: 700, ProcessName: "mDNSResponder", Protected: true},
					},
				}, nil
			},
		},
	}

	app, out, errOut := newTestApp(p)
	if code := app.Run(context.Background(), []string{"ports"}); code != 0 {
		t.Fatalf("macops ports failed: code=%d stderr=%q", code, errOut.String())
	}
	tableOut := out.String()
	for _, want := range []string{"PORT", "PROTO", "TCP", "UDP", "3000", "5353"} {
		if !strings.Contains(tableOut, want) {
			t.Errorf("ports table missing %q:\n%s", want, tableOut)
		}
	}

	// Quick filter by protocol "udp".
	out.Reset()
	if code := app.Run(context.Background(), []string{"ports", "udp"}); code != 0 {
		t.Fatalf("macops ports udp failed: code=%d", code)
	}
	if !strings.Contains(out.String(), "5353") || strings.Contains(out.String(), "3000") {
		t.Fatalf("expected only UDP port 5353, got:\n%s", out.String())
	}

	// JSON output preserves protocol field.
	out.Reset()
	if code := app.Run(context.Background(), []string{"ports", "--json"}); code != 0 {
		t.Fatalf("macops ports --json failed: code=%d", code)
	}
	if !strings.Contains(out.String(), `"protocol": "tcp"`) || !strings.Contains(out.String(), `"protocol": "udp"`) {
		t.Fatalf("ports JSON missing protocol fields:\n%s", out.String())
	}
}

