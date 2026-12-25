package tunnels

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/penghao/macops/internal/execx"
	"github.com/penghao/macops/internal/model"
)

func TestParseSSHConfig_IncludesDepthAndSecretSafety(t *testing.T) {
	sshDir := t.TempDir()
	confDir := filepath.Join(sshDir, "conf.d")
	if err := os.MkdirAll(confDir, 0o755); err != nil {
		t.Fatalf("mkdir conf.d: %v", err)
	}

	const keySecret = "SUPER-SECRET-PRIVATE-KEY-DO-NOT-READ"

	// Create key-like files inside sshDir and conf.d that MUST NEVER be read.
	keyFiles := []string{
		filepath.Join(sshDir, "id_ed25519"),
		filepath.Join(confDir, "id_rsa"),
		filepath.Join(confDir, "id_rsa.pub"),
		filepath.Join(confDir, "prod.pem"),
		filepath.Join(confDir, "bastion.key"),
		filepath.Join(confDir, "known_hosts"),
	}
	for _, kf := range keyFiles {
		if err := os.WriteFile(kf, []byte("-----BEGIN OPENSSH PRIVATE KEY-----\n"+keySecret+"\n"), 0o600); err != nil {
			t.Fatalf("write key fixture %s: %v", kf, err)
		}
		// Make unreadable so any accidental open fails noisily too.
		if err := os.Chmod(kf, 0o000); err != nil {
			t.Fatalf("chmod 000 %s: %v", kf, err)
		}
		t.Cleanup(func() { _ = os.Chmod(kf, 0o600) })
	}

	// Create a symlink with a .conf name pointing to id_ed25519 — must also be skipped!
	if err := os.Symlink(filepath.Join(sshDir, "id_ed25519"), filepath.Join(confDir, "sneaky-link.conf")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	// Main config (depth 0) includes conf.d/* (depth 1) and depth1.conf (depth 1).
	mainCfg := `
# Global comment
Include conf.d/*
Include depth1.conf

Host *
  ServerAliveInterval 60
  IdentityFile ~/.ssh/id_ed25519

Host bastion
  HostName 10.0.0.10
  Port 2222
  User ops
  IdentityFile ` + filepath.Join(sshDir, "id_ed25519") + `
  LocalForward 127.0.0.1:5432 db.internal:5432
  RemoteForward 9000 localhost:3000
  DynamicForward 1080

Host staging prod !excluded *
  HostName=10.1.0.20
  ProxyJump bastion
  LocalForward [::1]:8443 [::1]:443

Match host *.internal
  User should-not-apply
`
	if err := os.WriteFile(filepath.Join(sshDir, "config"), []byte(mainCfg), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	// conf.d/app.conf (depth 1) — includes cycle back to ../config!
	appCfg := `
Include ../config
Host app-tunnel
  HostName 10.2.0.5
  User deploy
  LocalForward 8080 127.0.0.1:80
  DynamicForward [::1]:1081
`
	if err := os.WriteFile(filepath.Join(confDir, "app.conf"), []byte(appCfg), 0o600); err != nil {
		t.Fatalf("write app.conf: %v", err)
	}

	// Depth chain: config (0) -> depth1 (1) -> depth2 (2) -> depth3 (3) -> depth4 (4, MUST BE SKIPPED).
	if err := os.WriteFile(filepath.Join(sshDir, "depth1.conf"), []byte("Include depth2.conf\nHost d1\n  HostName 1.1.1.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sshDir, "depth2.conf"), []byte("Include depth3.conf\nHost d2\n  HostName 2.2.2.2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sshDir, "depth3.conf"), []byte("Include depth4.conf\nHost d3\n  HostName 3.3.3.3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sshDir, "depth4.conf"), []byte("Host d4-too-deep\n  HostName 4.4.4.4\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	runner := execx.NewMockRunner()
	runner.Stub("ps", []string{"-ww", "-axo", "pid=,user=,etime=,command="}, execx.Result{Stdout: ""}, nil)
	runner.Stub("lsof", []string{"-nP", "-iTCP", "-sTCP:LISTEN", "-F", "pcn"}, execx.Result{ExitCode: 1}, &execx.ExecError{Name: "lsof", ExitCode: 1})

	p := NewProvider(runner, WithSSHConfigPath(filepath.Join(sshDir, "config")), WithHomeDir(sshDir))
	snap, err := p.List(context.Background())
	if err != nil {
		t.Fatalf("List returned error: %v", err)
	}

	// Verify no secret material or key paths leaked anywhere in JSON output.
	rawJSON, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if strings.Contains(string(rawJSON), keySecret) {
		t.Fatalf("secret key content leaked into snapshot JSON")
	}
	if strings.Contains(string(rawJSON), "id_ed25519") || strings.Contains(string(rawJSON), "id_rsa") {
		t.Fatalf("identity file path leaked into snapshot JSON: %s", string(rawJSON))
	}

	byAlias := make(map[string]model.SSHHostConfig, len(snap.Configs))
	for _, cfg := range snap.Configs {
		byAlias[cfg.Alias] = cfg
	}

	if _, exists := byAlias["*"]; exists {
		t.Fatalf("wildcard-only Host '*' should be skipped")
	}
	if _, exists := byAlias["!excluded"]; exists {
		t.Fatalf("negated host pattern '!excluded' should be skipped")
	}
	if _, exists := byAlias["d4-too-deep"]; exists {
		t.Fatalf("depth 4 Include should be skipped due to maxIncludeDepth <= 3")
	}
	if _, exists := byAlias["d3"]; !exists {
		t.Fatalf("expected depth 3 host 'd3' to be parsed")
	}
	if len(snap.Warnings) == 0 {
		t.Fatalf("expected warning when Include depth limit is exceeded")
	}

	bastion, ok := byAlias["bastion"]
	if !ok {
		t.Fatalf("expected 'bastion' host config")
	}
	if bastion.HostName != "10.0.0.10" || bastion.Port != 2222 || bastion.User != "ops" || !bastion.HasIdentityFile {
		t.Fatalf("unexpected bastion fields: %+v", bastion)
	}
	if len(bastion.Forwards) != 3 {
		t.Fatalf("expected 3 forwards on bastion, got %d: %+v", len(bastion.Forwards), bastion.Forwards)
	}
	if bastion.Forwards[0].Type != model.ForwardLocal || bastion.Forwards[0].BindAddr != "127.0.0.1" || bastion.Forwards[0].BindPort != 5432 || bastion.Forwards[0].TargetHost != "db.internal" || bastion.Forwards[0].TargetPort != 5432 {
		t.Fatalf("unexpected bastion LocalForward: %+v", bastion.Forwards[0])
	}
	if bastion.Forwards[1].Type != model.ForwardRemote || bastion.Forwards[1].BindPort != 9000 || bastion.Forwards[1].TargetPort != 3000 {
		t.Fatalf("unexpected bastion RemoteForward: %+v", bastion.Forwards[1])
	}
	if bastion.Forwards[2].Type != model.ForwardDynamic || bastion.Forwards[2].BindPort != 1080 {
		t.Fatalf("unexpected bastion DynamicForward: %+v", bastion.Forwards[2])
	}

	staging, ok := byAlias["staging"]
	if !ok {
		t.Fatalf("expected 'staging' host config")
	}
	if staging.HostName != "10.1.0.20" || staging.ProxyJump != "bastion" || staging.User != "" {
		t.Fatalf("unexpected staging fields (Match block must not leak): %+v", staging)
	}
	if len(staging.Forwards) != 1 || staging.Forwards[0].BindAddr != "::1" || staging.Forwards[0].BindPort != 8443 || staging.Forwards[0].TargetHost != "::1" || staging.Forwards[0].TargetPort != 443 {
		t.Fatalf("unexpected staging IPv6 forward: %+v", staging.Forwards)
	}

	app, ok := byAlias["app-tunnel"]
	if !ok {
		t.Fatalf("expected included 'app-tunnel' host config")
	}
	if len(app.Forwards) != 2 || app.Forwards[0].BindPort != 8080 || app.Forwards[1].BindAddr != "::1" || app.Forwards[1].BindPort != 1081 {
		t.Fatalf("unexpected app-tunnel forwards: %+v", app.Forwards)
	}
}

func TestList_ActiveTunnelsAndConflictDetection(t *testing.T) {
	sshDir := t.TempDir()
	cfgText := `
Host db-tunnel
  HostName 10.0.0.2
  LocalForward 5432 10.0.0.5:5432

Host web-tunnel
  HostName 10.0.0.3
  LocalForward 8080 127.0.0.1:80
  RemoteForward 9090 127.0.0.1:9090
`
	if err := os.WriteFile(filepath.Join(sshDir, "config"), []byte(cfgText), 0o600); err != nil {
		t.Fatal(err)
	}

	psOut := strings.Join([]string{
		"    1 root             2-04:10:00 /sbin/launchd",
		"  200 root             1-00:00:00 /usr/sbin/sshd -D -L 8080:127.0.0.1:80",
		"  301 alice               05:12 /usr/bin/ssh -o BatchMode=yes -N -f -L 5432:10.0.0.5:5432 -- db-tunnel",
		"  302 alice               02:40 ssh -fNL127.0.0.1:6379:redis.internal:6379 -D1080 -R9000:localhost:3000 ops@cache-box",
		"  303 alice               01:00 ssh interactive-only-host",
		"  304 alice               01:00 /usr/bin/ssh-agent -l",
	}, "\n")

	lsofOut := strings.Join([]string{
		"p301",
		"cssh",
		"f5",
		"n127.0.0.1:5432",
		"p999",
		"cnode",
		"f12",
		"n*:8080",
		"p888",
		"cproxy",
		"f8",
		"n127.0.0.1:1080",
		"p777",
		"cprometheus",
		"f9",
		"n127.0.0.1:9090",
	}, "\n")

	runner := execx.NewMockRunner()
	runner.Stub("ps", []string{"-ww", "-axo", "pid=,user=,etime=,command="}, execx.Result{Stdout: psOut}, nil)
	runner.Stub("lsof", []string{"-nP", "-iTCP", "-sTCP:LISTEN", "-F", "pcn"}, execx.Result{Stdout: lsofOut}, nil)

	fixedTime := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	p := NewProvider(runner, WithSSHConfigPath(filepath.Join(sshDir, "config")), WithNowFunc(func() time.Time { return fixedTime }))
	snap, err := p.List(context.Background())
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}

	if snap.Status != model.StatusAvailable {
		t.Fatalf("expected StatusAvailable, got %s (warnings=%v)", snap.Status, snap.Warnings)
	}
	if !snap.CollectedAt.Equal(fixedTime) {
		t.Fatalf("unexpected CollectedAt: %v", snap.CollectedAt)
	}

	// Only PIDs 301 and 302 should be detected (sshd, interactive ssh, ssh-agent excluded).
	if len(snap.Active) != 2 {
		t.Fatalf("expected 2 active tunnels, got %d: %+v", len(snap.Active), snap.Active)
	}
	if snap.Active[0].PID != 301 || snap.Active[0].HostAlias != "db-tunnel" || len(snap.Active[0].Forwards) != 1 {
		t.Fatalf("unexpected active[0]: %+v", snap.Active[0])
	}
	if snap.Active[1].PID != 302 || snap.Active[1].HostAlias != "cache-box" || len(snap.Active[1].Forwards) != 3 {
		t.Fatalf("unexpected active[1]: %+v", snap.Active[1])
	}

	// Conflicts:
	// - port 5432 is owned by PID 301 (same db-tunnel alias) -> NOT a conflict!
	// - port 8080 (web-tunnel LocalForward) is owned by node (PID 999) -> CONFLICT!
	// - port 1080 (active cache-box -D1080, PID 302) is owned by proxy (PID 888) -> CONFLICT!
	// - port 9090 (web-tunnel RemoteForward) is remote -> NOT a conflict!
	if len(snap.Conflicts) != 2 {
		t.Fatalf("expected 2 conflicts, got %d: %+v", len(snap.Conflicts), snap.Conflicts)
	}

	var ports []int
	for _, c := range snap.Conflicts {
		ports = append(ports, c.Port)
	}
	slices.Sort(ports)
	if !slices.Equal(ports, []int{1080, 8080}) {
		t.Fatalf("expected conflicts on ports [1080 8080], got %v (%+v)", ports, snap.Conflicts)
	}
}

func TestStartTunnel_ValidationConflictDryRunAndExec(t *testing.T) {
	sshDir := t.TempDir()
	cfgText := `
Host staging
  HostName 10.0.0.10
  LocalForward 127.0.0.1:8080 127.0.0.1:80
  DynamicForward 1080

Host no-forwards
  HostName 10.0.0.11
`
	if err := os.WriteFile(filepath.Join(sshDir, "config"), []byte(cfgText), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("rejects option injection alias", func(t *testing.T) {
		runner := execx.NewMockRunner()
		p := NewProvider(runner, WithSSHConfigPath(filepath.Join(sshDir, "config")))

		for _, bad := range []string{"", "   ", "-oProxyCommand=id", "--help", "host\ninjected", "host with space"} {
			_, err := p.Start(context.Background(), model.StartTunnelOptions{HostAlias: bad})
			if !errors.Is(err, model.ErrInvalidInput) {
				t.Fatalf("Start(%q): expected ErrInvalidInput, got %v", bad, err)
			}
		}
		if len(runner.Calls()) != 0 {
			t.Fatalf("expected zero external calls on invalid alias, got %v", runner.Calls())
		}
	})

	t.Run("unknown alias returns ErrNotFound", func(t *testing.T) {
		runner := execx.NewMockRunner()
		p := NewProvider(runner, WithSSHConfigPath(filepath.Join(sshDir, "config")))
		_, err := p.Start(context.Background(), model.StartTunnelOptions{HostAlias: "missing"})
		if !errors.Is(err, model.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})

	t.Run("host with no forwards returns ErrInvalidInput", func(t *testing.T) {
		runner := execx.NewMockRunner()
		p := NewProvider(runner, WithSSHConfigPath(filepath.Join(sshDir, "config")))
		_, err := p.Start(context.Background(), model.StartTunnelOptions{HostAlias: "no-forwards"})
		if !errors.Is(err, model.ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput, got %v", err)
		}
	})

	t.Run("conflict returns ErrConflict without spawning ssh", func(t *testing.T) {
		runner := execx.NewMockRunner()
		runner.Stub("lsof", []string{"-nP", "-iTCP", "-sTCP:LISTEN", "-F", "pcn"}, execx.Result{
			Stdout: "p4444\ncnode\nf10\nn127.0.0.1:8080\n",
		}, nil)
		p := NewProvider(runner, WithSSHConfigPath(filepath.Join(sshDir, "config")))

		res, err := p.Start(context.Background(), model.StartTunnelOptions{HostAlias: "staging", DryRun: false})
		if !errors.Is(err, model.ErrConflict) {
			t.Fatalf("expected ErrConflict, got %v", err)
		}
		if res.Succeeded {
			t.Fatalf("expected Succeeded=false on conflict")
		}
		for _, c := range runner.Calls() {
			if c.Name == "ssh" {
				t.Fatalf("ssh must not be invoked when a local port conflict exists")
			}
		}
	})

	t.Run("dry-run validates and previews exact ssh command without spawning ssh", func(t *testing.T) {
		runner := execx.NewMockRunner()
		runner.Stub("lsof", []string{"-nP", "-iTCP", "-sTCP:LISTEN", "-F", "pcn"}, execx.Result{ExitCode: 1}, &execx.ExecError{Name: "lsof", ExitCode: 1})
		p := NewProvider(runner, WithSSHConfigPath(filepath.Join(sshDir, "config")))

		res, err := p.Start(context.Background(), model.StartTunnelOptions{HostAlias: "staging", DryRun: true})
		if err != nil {
			t.Fatalf("dry-run Start failed: %v", err)
		}
		if !res.DryRun || !res.Succeeded {
			t.Fatalf("unexpected dry-run result: %+v", res)
		}
		wantCmd := []string{
			"ssh",
			"-o", "ExitOnForwardFailure=yes",
			"-o", "BatchMode=yes",
			"-N", "-f",
			"-L", "127.0.0.1:8080:127.0.0.1:80",
			"-D", "1080",
			"--", "staging",
		}
		if !slices.Equal(res.CommandLine, wantCmd) {
			t.Fatalf("CommandLine mismatch:\n got: %v\nwant: %v", res.CommandLine, wantCmd)
		}
		for _, c := range runner.Calls() {
			if c.Name == "ssh" {
				t.Fatalf("dry-run must not spawn ssh")
			}
		}
	})

	t.Run("real start invokes ssh with BatchMode and ExitOnForwardFailure", func(t *testing.T) {
		runner := execx.NewMockRunner()
		runner.Stub("lsof", []string{"-nP", "-iTCP", "-sTCP:LISTEN", "-F", "pcn"}, execx.Result{ExitCode: 1}, &execx.ExecError{Name: "lsof", ExitCode: 1})
		expectedArgs := []string{
			"-o", "ExitOnForwardFailure=yes",
			"-o", "BatchMode=yes",
			"-N", "-f",
			"-L", "127.0.0.1:8080:127.0.0.1:80",
			"-D", "1080",
			"--", "staging",
		}
		runner.Stub("ssh", expectedArgs, execx.Result{ExitCode: 0}, nil)
		p := NewProvider(runner, WithSSHConfigPath(filepath.Join(sshDir, "config")))

		res, err := p.Start(context.Background(), model.StartTunnelOptions{HostAlias: "staging"})
		if err != nil {
			t.Fatalf("real Start failed: %v", err)
		}
		if res.DryRun || !res.Succeeded {
			t.Fatalf("unexpected real Start result: %+v", res)
		}

		sawSSH := false
		for _, c := range runner.Calls() {
			if c.Name == "ssh" {
				sawSSH = true
				if !slices.Equal(c.Args, expectedArgs) {
					t.Fatalf("unexpected ssh args: %v", c.Args)
				}
			}
		}
		if !sawSSH {
			t.Fatalf("expected ssh command invocation")
		}
	})

	t.Run("dry-run also reports ErrConflict when local port is occupied", func(t *testing.T) {
		runner := execx.NewMockRunner()
		runner.Stub("lsof", []string{"-nP", "-iTCP", "-sTCP:LISTEN", "-F", "pcn"}, execx.Result{
			Stdout: "p4444\ncnode\nf10\nn127.0.0.1:8080\n",
		}, nil)
		p := NewProvider(runner, WithSSHConfigPath(filepath.Join(sshDir, "config")))

		_, err := p.Start(context.Background(), model.StartTunnelOptions{HostAlias: "staging", DryRun: true})
		if !errors.Is(err, model.ErrConflict) {
			t.Fatalf("expected ErrConflict on dry-run with port conflict, got %v", err)
		}
	})

	t.Run("explicit forwards bypass config lookup and reject invalid specs", func(t *testing.T) {
		runner := execx.NewMockRunner()
		runner.Stub("lsof", []string{"-nP", "-iTCP", "-sTCP:LISTEN", "-F", "pcn"}, execx.Result{ExitCode: 1}, &execx.ExecError{Name: "lsof", ExitCode: 1})
		p := NewProvider(runner, WithSSHConfigPath(filepath.Join(t.TempDir(), "missing")))

		// Invalid target host (option injection)
		_, err := p.Start(context.Background(), model.StartTunnelOptions{
			HostAlias: "ad-hoc-host",
			Forwards: []model.ForwardSpec{
				{Type: model.ForwardLocal, BindPort: 8080, TargetHost: "-evil", TargetPort: 80},
			},
			DryRun: true,
		})
		if !errors.Is(err, model.ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput for invalid target host, got %v", err)
		}

		// Valid explicit IPv6 forward
		res, err := p.Start(context.Background(), model.StartTunnelOptions{
			HostAlias: "ad-hoc-host",
			Forwards: []model.ForwardSpec{
				{Type: model.ForwardLocal, BindAddr: "::1", BindPort: 8443, TargetHost: "::1", TargetPort: 443},
			},
			DryRun: true,
		})
		if err != nil {
			t.Fatalf("explicit forward dry-run failed: %v", err)
		}
		wantCmd := []string{
			"ssh",
			"-o", "ExitOnForwardFailure=yes",
			"-o", "BatchMode=yes",
			"-N", "-f",
			"-L", "[::1]:8443:[::1]:443",
			"--", "ad-hoc-host",
		}
		if !slices.Equal(res.CommandLine, wantCmd) {
			t.Fatalf("CommandLine mismatch:\n got: %v\nwant: %v", res.CommandLine, wantCmd)
		}
	})
}

func TestStopTunnel_SafetyDryRunAndSignal(t *testing.T) {
	psOut := strings.Join([]string{
		"    1 root   10:00 /sbin/launchd",
		"  200 root   10:00 /usr/sbin/sshd -D",
		"  500 alice  05:00 /usr/local/bin/node server.js",
		" 4201 alice  04:12 /usr/bin/ssh -N -L 8080:127.0.0.1:80 -- staging",
		" 4202 alice  02:00 /usr/bin/ssh -N -L 5432:127.0.0.1:5432 -- dup-host",
		" 4203 alice  01:00 /usr/bin/ssh -N -L 5433:127.0.0.1:5432 -- dup-host",
	}, "\n")

	makeProvider := func(sigFn func(int, syscall.Signal) error) *Provider {
		runner := execx.NewMockRunner()
		runner.Stub("ps", []string{"-ww", "-axo", "pid=,user=,etime=,command="}, execx.Result{Stdout: psOut}, nil)
		return NewProvider(runner, WithSSHConfigPath(filepath.Join(t.TempDir(), "config")), WithSignalFunc(sigFn))
	}

	t.Run("rejects PID 1 and self PID", func(t *testing.T) {
		p := makeProvider(func(int, syscall.Signal) error {
			t.Fatal("signal must not be sent")
			return nil
		})
		if _, err := p.Stop(context.Background(), model.StopTunnelOptions{PID: 1}); !errors.Is(err, model.ErrProtectedProcess) {
			t.Fatalf("expected ErrProtectedProcess for PID 1, got %v", err)
		}
		if _, err := p.Stop(context.Background(), model.StopTunnelOptions{PID: os.Getpid()}); !errors.Is(err, model.ErrProtectedProcess) {
			t.Fatalf("expected ErrProtectedProcess for self PID, got %v", err)
		}
	})

	t.Run("rejects sshd PID as protected process", func(t *testing.T) {
		p := makeProvider(func(int, syscall.Signal) error {
			t.Fatal("signal must not be sent to sshd")
			return nil
		})
		if _, err := p.Stop(context.Background(), model.StopTunnelOptions{PID: 200}); !errors.Is(err, model.ErrProtectedProcess) {
			t.Fatalf("expected ErrProtectedProcess for sshd, got %v", err)
		}
	})

	t.Run("rejects non-ssh PID as ErrNotFound", func(t *testing.T) {
		p := makeProvider(func(int, syscall.Signal) error {
			t.Fatal("signal must not be sent to non-ssh process")
			return nil
		})
		if _, err := p.Stop(context.Background(), model.StopTunnelOptions{PID: 500}); !errors.Is(err, model.ErrNotFound) {
			t.Fatalf("expected ErrNotFound for non-ssh process, got %v", err)
		}
	})

	t.Run("rejects option-injection alias", func(t *testing.T) {
		p := makeProvider(func(int, syscall.Signal) error {
			t.Fatal("signal must not be sent")
			return nil
		})
		if _, err := p.Stop(context.Background(), model.StopTunnelOptions{Alias: "-9"}); !errors.Is(err, model.ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput for -9 alias, got %v", err)
		}
	})

	t.Run("ambiguous alias returns ErrConflict", func(t *testing.T) {
		p := makeProvider(func(int, syscall.Signal) error {
			t.Fatal("signal must not be sent on ambiguous alias")
			return nil
		})
		if _, err := p.Stop(context.Background(), model.StopTunnelOptions{Alias: "dup-host"}); !errors.Is(err, model.ErrConflict) {
			t.Fatalf("expected ErrConflict for ambiguous alias, got %v", err)
		}
	})

	t.Run("dry-run previews kill -TERM without sending signal", func(t *testing.T) {
		called := false
		p := makeProvider(func(int, syscall.Signal) error {
			called = true
			return nil
		})
		res, err := p.Stop(context.Background(), model.StopTunnelOptions{Alias: "staging", DryRun: true})
		if err != nil {
			t.Fatalf("dry-run Stop failed: %v", err)
		}
		if called {
			t.Fatalf("dry-run must not send signal")
		}
		if !res.DryRun || !res.Succeeded || !slices.Equal(res.CommandLine, []string{"kill", "-TERM", "4201"}) {
			t.Fatalf("unexpected dry-run result: %+v", res)
		}
	})

	t.Run("real stop sends SIGTERM to verified ssh tunnel PID", func(t *testing.T) {
		var gotPID int
		var gotSig syscall.Signal
		p := makeProvider(func(pid int, sig syscall.Signal) error {
			gotPID = pid
			gotSig = sig
			return nil
		})
		res, err := p.Stop(context.Background(), model.StopTunnelOptions{PID: 4201})
		if err != nil {
			t.Fatalf("real Stop failed: %v", err)
		}
		if gotPID != 4201 || gotSig != syscall.SIGTERM {
			t.Fatalf("expected SIGTERM to 4201, got pid=%d sig=%v", gotPID, gotSig)
		}
		if res.DryRun || !res.Succeeded {
			t.Fatalf("unexpected Stop result: %+v", res)
		}
	})
}

func TestList_MissingConfigReturnsNonNullJSONSlices(t *testing.T) {
	runner := execx.NewMockRunner()
	runner.Stub("ps", []string{"-ww", "-axo", "pid=,user=,etime=,command="}, execx.Result{Stdout: ""}, nil)
	runner.Stub("lsof", []string{"-nP", "-iTCP", "-sTCP:LISTEN", "-F", "pcn"}, execx.Result{ExitCode: 1}, &execx.ExecError{Name: "lsof", ExitCode: 1})

	p := NewProvider(runner, WithSSHConfigPath(filepath.Join(t.TempDir(), "does-not-exist")))
	snap, err := p.List(context.Background())
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	s := string(b)
	if !strings.Contains(s, `"configs":[]`) || !strings.Contains(s, `"active":[]`) {
		t.Fatalf("expected non-null empty JSON arrays, got: %s", s)
	}
}

func TestRegression_SSHIncludeFIFOSkippedAndRegularParsed(t *testing.T) {
	sshDir := t.TempDir()
	confDir := filepath.Join(sshDir, "conf.d")
	if err := os.MkdirAll(confDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fifoPath := filepath.Join(confDir, "hang.conf")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Skipf("mkfifo unavailable: %v", err)
	}
	goodCfg := "Host good-box\n  HostName 10.9.0.1\n  LocalForward 8081 127.0.0.1:80\n"
	if err := os.WriteFile(filepath.Join(confDir, "good.conf"), []byte(goodCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sshDir, "config"), []byte("Include conf.d/*\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	configs, warnings, err := parseSSHConfigFile(filepath.Join(sshDir, "config"), sshDir, sshDir)
	if err != nil {
		t.Fatalf("parseSSHConfigFile failed: %v", err)
	}
	if len(configs) != 1 || configs[0].Alias != "good-box" {
		t.Fatalf("expected good-box parsed alongside skipped FIFO, got %+v", configs)
	}
	if !slices.ContainsFunc(warnings, func(w string) bool { return strings.Contains(w, "non-regular") }) {
		t.Fatalf("expected non-regular file warning, got %v", warnings)
	}
}

func TestRegression_RemoteCommandFlagsIgnoredAndForwardHostValidated(t *testing.T) {
	// Negative: ssh remote command containing `-L` after host MUST NOT be classified as active tunnel.
	// Positive: ssh with `-L` before host MUST be classified as active tunnel.
	psOut := strings.Join([]string{
		"  601 alice 01:00 /usr/bin/ssh bastion echo -L 9999:127.0.0.1:99",
		"  602 alice 01:00 /usr/bin/ssh -N -L 8082:127.0.0.1:80 bastion echo ok",
	}, "\n")
	active := parseActiveTunnels(psOut)
	if len(active) != 1 || active[0].PID != 602 || active[0].HostAlias != "bastion" {
		t.Fatalf("expected only PID 602 detected as tunnel, got %+v", active)
	}

	// Negative: reject Unix socket path '/' and malformed colon/bracket in forward host.
	for _, bad := range []model.ForwardSpec{
		{Type: model.ForwardLocal, BindPort: 8080, TargetHost: "/var/run/docker.sock", TargetPort: 80},
		{Type: model.ForwardLocal, BindAddr: "/tmp/sock", BindPort: 8080, TargetHost: "127.0.0.1", TargetPort: 80},
		{Type: model.ForwardLocal, BindPort: 8080, TargetHost: "db:5432:extra", TargetPort: 80},
		{Type: model.ForwardLocal, BindPort: 8080, TargetHost: "[::1", TargetPort: 80},
	} {
		if _, _, err := formatForwardFlag(bad); !errors.Is(err, model.ErrInvalidInput) {
			t.Fatalf("formatForwardFlag(%+v): expected ErrInvalidInput, got %v", bad, err)
		}
	}

	// Positive: valid wildcard bind and IPv6 target accepted.
	flag, val, err := formatForwardFlag(model.ForwardSpec{
		Type:       model.ForwardLocal,
		BindAddr:   "*",
		BindPort:   8080,
		TargetHost: "::1",
		TargetPort: 443,
	})
	if err != nil || flag != "-L" || val != "*:8080:[::1]:443" {
		t.Fatalf("unexpected valid forward format: flag=%q val=%q err=%v", flag, val, err)
	}
}
