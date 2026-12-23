package netinfo

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/penghao/macops/internal/execx"
	"github.com/penghao/macops/internal/model"
)

func TestInspect_ParsesAllSourcesAndRedactsSecrets(t *testing.T) {
	hostsFile := filepath.Join(t.TempDir(), "hosts")
	hostsContent := `
##
# Host Database
##
127.0.0.1	localhost
255.255.255.255	broadcasthost
::1             localhost
127.0.0.1	localhost api.local # local dev API
10.0.0.42	db.dev cache.dev  # staging cluster
`
	if err := os.WriteFile(hostsFile, []byte(hostsContent), 0o600); err != nil {
		t.Fatal(err)
	}

	networksetupOut := `An asterisk (*) denotes that a network service is disabled.
Wi-Fi
*Thunderbolt Bridge
USB 10/100/1000 LAN
`

	scutilProxyOut := `<dictionary> {
  ExceptionsList : <array> {
    0 : *.local
    1 : 169.254/16
    2 : 127.0.0.1
  }
  HTTPEnable : 1
  HTTPPort : 7890
  HTTPProxy : 127.0.0.1
  HTTPUser : alice-secret-user
  HTTPSEnable : 1
  HTTPSPort : 7890
  HTTPSProxy : 127.0.0.1
  ProxyAutoConfigEnable : 1
  ProxyAutoConfigURLString : http://pacuser:pacpass@pac.corp.internal/proxy.pac
  ProxyAutoDiscoveryEnable : 0
  SOCKSEnable : 1
  SOCKSPort : 7891
  SOCKSProxy : 127.0.0.1
}
`

	scutilDNSOut := `DNS configuration

resolver #1
  search domain[0] : corp.local
  search domain[1] : dev.local
  nameserver[0] : 1.1.1.1
  nameserver[1] : 8.8.8.8
  flags    : Request A records
  reach    : 0x00000002 (Reachable)

resolver #2
  domain   : local
  options  : mdns
  timeout  : 5
  flags    : Request A records
  reach    : 0x00000000 (Not Reachable)
  order    : 300000

DNS configuration (for scoped queries)

resolver #1
  nameserver[0] : 9.9.9.9
  flags    : Scoped, Request A records
  reach    : 0x00000002 (Reachable)
`

	envMap := map[string]string{
		"HTTP_PROXY":  "http://alice:super-secret-pass@proxy.corp.local:8080",
		"HTTPS_PROXY": "https://bob:another-secret@proxy.corp.local:8443",
		"ALL_PROXY":   "socks5://user:socks-secret@127.0.0.1:1080",
		"NO_PROXY":    "localhost,127.0.0.1,.corp.local",
		"http_proxy":  "user:schemeless-secret@127.0.0.1:7890",
	}

	runner := execx.NewMockRunner()
	runner.Stub("networksetup", []string{"-listallnetworkservices"}, execx.Result{Stdout: networksetupOut}, nil)
	runner.Stub("scutil", []string{"--proxy"}, execx.Result{Stdout: scutilProxyOut}, nil)
	runner.Stub("scutil", []string{"--dns"}, execx.Result{Stdout: scutilDNSOut}, nil)

	fixedTime := time.Date(2026, 4, 1, 10, 30, 0, 0, time.UTC)
	p := NewProvider(
		runner,
		WithHostsPath(hostsFile),
		WithEnvLookup(func(k string) (string, bool) {
			v, ok := envMap[k]
			return v, ok
		}),
		WithInterfacesFunc(func() ([]model.NetworkInterface, error) {
			return []model.NetworkInterface{
				{Name: "en0", Kind: "en", IPv4: []string{"192.168.1.10"}},
				{Name: "utun4", Kind: "vpn", IPv4: []string{"198.18.0.1"}, IsVPN: true},
			}, nil
		}),
		WithNowFunc(func() time.Time { return fixedTime }),
	)

	snap, err := p.Inspect(context.Background())
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}

	if snap.Status != model.StatusAvailable {
		t.Fatalf("expected StatusAvailable, got %s (warnings=%v)", snap.Status, snap.Warnings)
	}
	if !snap.CollectedAt.Equal(fixedTime) {
		t.Fatalf("unexpected CollectedAt: %v", snap.CollectedAt)
	}

	// Verify active interfaces including VPN hint.
	if len(snap.Interfaces) != 2 || snap.Interfaces[0].Name != "en0" || !snap.Interfaces[1].IsVPN {
		t.Fatalf("unexpected Interfaces: %+v", snap.Interfaces)
	}

	// Verify services.
	wantServices := []model.NetworkService{
		{Name: "Wi-Fi", Disabled: false},
		{Name: "Thunderbolt Bridge", Disabled: true},
		{Name: "USB 10/100/1000 LAN", Disabled: false},
	}
	if !slices.Equal(snap.Services, wantServices) {
		t.Fatalf("Services mismatch:\n got: %+v\nwant: %+v", snap.Services, wantServices)
	}

	// Verify system proxy.
	if !snap.SystemProxy.HTTP.Enabled || snap.SystemProxy.HTTP.Host != "127.0.0.1" || snap.SystemProxy.HTTP.Port != 7890 || !snap.SystemProxy.HTTP.Auth {
		t.Fatalf("unexpected HTTP proxy: %+v", snap.SystemProxy.HTTP)
	}
	if !snap.SystemProxy.HTTPS.Enabled || snap.SystemProxy.HTTPS.Port != 7890 {
		t.Fatalf("unexpected HTTPS proxy: %+v", snap.SystemProxy.HTTPS)
	}
	if !snap.SystemProxy.SOCKS.Enabled || snap.SystemProxy.SOCKS.Port != 7891 {
		t.Fatalf("unexpected SOCKS proxy: %+v", snap.SystemProxy.SOCKS)
	}
	if !snap.SystemProxy.PACEnabled || snap.SystemProxy.PACURL != "http://***@pac.corp.internal/proxy.pac" {
		t.Fatalf("unexpected PAC settings: enabled=%v url=%q", snap.SystemProxy.PACEnabled, snap.SystemProxy.PACURL)
	}
	if !slices.Equal(snap.SystemProxy.BypassList, []string{"*.local", "169.254/16", "127.0.0.1"}) {
		t.Fatalf("unexpected BypassList: %v", snap.SystemProxy.BypassList)
	}

	// Verify env proxies are sanitized.
	wantEnv := []model.EnvProxy{
		{Key: "HTTP_PROXY", Value: "http://***@proxy.corp.local:8080"},
		{Key: "HTTPS_PROXY", Value: "https://***@proxy.corp.local:8443"},
		{Key: "ALL_PROXY", Value: "socks5://***@127.0.0.1:1080"},
		{Key: "NO_PROXY", Value: "localhost,127.0.0.1,.corp.local"},
		{Key: "http_proxy", Value: "***@127.0.0.1:7890"},
	}
	if !slices.Equal(snap.EnvProxies, wantEnv) {
		t.Fatalf("EnvProxies mismatch:\n got: %+v\nwant: %+v", snap.EnvProxies, wantEnv)
	}

	// Verify zero secret leakage across the entire JSON output.
	rawJSON, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	for _, secret := range []string{"super-secret-pass", "another-secret", "socks-secret", "schemeless-secret", "pacpass", "alice-secret-user"} {
		if strings.Contains(string(rawJSON), secret) {
			t.Fatalf("secret %q leaked in JSON output: %s", secret, string(rawJSON))
		}
	}

	// Verify DNS resolvers (scoped section ignored, so only 2 primary resolvers).
	if len(snap.DNSResolvers) != 2 {
		t.Fatalf("expected 2 primary DNS resolvers, got %d: %+v", len(snap.DNSResolvers), snap.DNSResolvers)
	}
	if snap.DNSResolvers[0].Index != 1 || !snap.DNSResolvers[0].Reachable ||
		!slices.Equal(snap.DNSResolvers[0].Nameservers, []string{"1.1.1.1", "8.8.8.8"}) ||
		!slices.Equal(snap.DNSResolvers[0].SearchDomains, []string{"corp.local", "dev.local"}) {
		t.Fatalf("unexpected resolver #1: %+v", snap.DNSResolvers[0])
	}
	if snap.DNSResolvers[1].Index != 2 || snap.DNSResolvers[1].Domain != "local" || snap.DNSResolvers[1].Reachable {
		t.Fatalf("unexpected resolver #2: %+v", snap.DNSResolvers[1])
	}

	// Verify custom /etc/hosts entries only (default macOS entries stripped).
	if len(snap.CustomHosts) != 2 {
		t.Fatalf("expected 2 custom host entries, got %d: %+v", len(snap.CustomHosts), snap.CustomHosts)
	}
	if snap.CustomHosts[0].IP != "127.0.0.1" || !slices.Equal(snap.CustomHosts[0].Hostnames, []string{"api.local"}) || snap.CustomHosts[0].Comment != "local dev API" {
		t.Fatalf("unexpected custom host[0]: %+v", snap.CustomHosts[0])
	}
	if snap.CustomHosts[1].IP != "10.0.0.42" || !slices.Equal(snap.CustomHosts[1].Hostnames, []string{"db.dev", "cache.dev"}) || snap.CustomHosts[1].Comment != "staging cluster" {
		t.Fatalf("unexpected custom host[1]: %+v", snap.CustomHosts[1])
	}
}

func TestInspect_GracefulDegradationAndNonNullJSON(t *testing.T) {
	runner := execx.NewMockRunner()
	runner.Stub("networksetup", []string{"-listallnetworkservices"}, execx.Result{Stdout: "Wi-Fi\n"}, nil)
	runner.Stub("scutil", []string{"--proxy"}, execx.Result{ExitCode: 1}, &execx.ExecError{Name: "scutil", ExitCode: 1})
	runner.Stub("scutil", []string{"--dns"}, execx.Result{ExitCode: 1}, &execx.ExecError{Name: "scutil", ExitCode: 1})

	p := NewProvider(
		runner,
		WithHostsPath(filepath.Join(t.TempDir(), "missing-hosts")),
		WithEnvLookup(func(string) (string, bool) { return "", false }),
		WithInterfacesFunc(func() ([]model.NetworkInterface, error) { return nil, nil }),
	)

	snap, err := p.Inspect(context.Background())
	if err != nil {
		t.Fatalf("Inspect should degrade gracefully, got error: %v", err)
	}
	if snap.Status != model.StatusDegraded {
		t.Fatalf("expected StatusDegraded, got %s", snap.Status)
	}
	if len(snap.Warnings) != 3 {
		t.Fatalf("expected 3 warnings, got %d: %v", len(snap.Warnings), snap.Warnings)
	}

	rawJSON, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	s := string(rawJSON)
	for _, field := range []string{`"interfaces":[]`, `"env_proxies":[]`, `"dns_resolvers":[]`, `"custom_hosts":[]`} {
		if !strings.Contains(s, field) {
			t.Fatalf("expected non-null empty array %s in JSON: %s", field, s)
		}
	}
}

func TestCheckPort_LocalListenerClosedAndValidation(t *testing.T) {
	p := NewProvider(execx.NewMockRunner())

	// Start a real local TCP listener on an ephemeral loopback port.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	tcpAddr := ln.Addr().(*net.TCPAddr)
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, acceptErr := ln.Accept()
		if acceptErr == nil {
			_ = conn.Close()
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	res, err := p.CheckPort(ctx, "127.0.0.1", tcpAddr.Port)
	if err != nil {
		t.Fatalf("CheckPort returned error: %v", err)
	}
	if !res.Reachable {
		t.Fatalf("expected Reachable=true for active local listener, got %+v", res)
	}
	if res.LatencyMs < 0 {
		t.Fatalf("expected non-negative latency, got %d", res.LatencyMs)
	}
	if res.Target != ln.Addr().String() {
		t.Fatalf("expected target %q, got %q", ln.Addr().String(), res.Target)
	}

	// Close listener and verify CheckTCP reports Reachable=false without returning an error.
	_ = ln.Close()
	<-done

	closedRes, err := p.CheckTCP(ctx, "127.0.0.1", tcpAddr.Port)
	if err != nil {
		t.Fatalf("CheckTCP on closed port should not return error, got %v", err)
	}
	if closedRes.Reachable || closedRes.Error == "" {
		t.Fatalf("expected Reachable=false with error message on closed port, got %+v", closedRes)
	}

	// Invalid inputs.
	if _, err := p.CheckPort(ctx, "", 80); !errors.Is(err, model.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for empty host, got %v", err)
	}
	if _, err := p.CheckPort(ctx, "bad\nhost", 80); !errors.Is(err, model.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for control char host, got %v", err)
	}
	if _, err := p.CheckPort(ctx, "127.0.0.1", 0); !errors.Is(err, model.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for port 0, got %v", err)
	}
	if _, err := p.CheckPort(ctx, "127.0.0.1", 70000); !errors.Is(err, model.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for port 70000, got %v", err)
	}
}

func TestFlushDNS_DryRunAndNonRootNeverInvokesSudo(t *testing.T) {
	t.Run("dry-run previews exact commands with RequiresSudo=true and makes zero calls", func(t *testing.T) {
		runner := execx.NewMockRunner()
		p := NewProvider(runner, WithGetEUID(func() int { return 501 }))

		res, err := p.FlushDNS(context.Background(), true)
		if err != nil {
			t.Fatalf("dry-run FlushDNS failed: %v", err)
		}
		if !res.DryRun || !res.Succeeded || !res.RequiresSudo {
			t.Fatalf("unexpected dry-run result: %+v", res)
		}
		wantCmds := []string{"dscacheutil", "-flushcache", "&&", "sudo", "killall", "-HUP", "mDNSResponder"}
		if !slices.Equal(res.CommandLine, wantCmds) {
			t.Fatalf("CommandLine mismatch:\n got: %v\nwant: %v", res.CommandLine, wantCmds)
		}
		if got := strings.Join(res.CommandLine, " "); got != "dscacheutil -flushcache && sudo killall -HUP mDNSResponder" {
			t.Fatalf("joined CommandLine = %q", got)
		}
		if len(runner.Calls()) != 0 {
			t.Fatalf("dry-run must not execute commands, got %v", runner.Calls())
		}
	})

	t.Run("real run as non-root executes only dscacheutil and warns about manual sudo", func(t *testing.T) {
		runner := execx.NewMockRunner()
		runner.Stub("dscacheutil", []string{"-flushcache"}, execx.Result{ExitCode: 0}, nil)
		p := NewProvider(runner, WithGetEUID(func() int { return 501 }))

		res, err := p.FlushDNS(context.Background(), false)
		if err != nil {
			t.Fatalf("FlushDNS failed: %v", err)
		}
		if res.DryRun || !res.Succeeded || !res.RequiresSudo {
			t.Fatalf("unexpected non-root FlushDNS result: %+v", res)
		}
		if len(res.Warnings) == 0 || !strings.Contains(res.Warnings[0], "sudo killall -HUP mDNSResponder") {
			t.Fatalf("expected warning with manual sudo command, got %v", res.Warnings)
		}

		calls := runner.Calls()
		if len(calls) != 1 || calls[0].Name != "dscacheutil" || !slices.Equal(calls[0].Args, []string{"-flushcache"}) {
			t.Fatalf("expected ONLY dscacheutil -flushcache call (never sudo), got %+v", calls)
		}
	})

	t.Run("dry-run as root previews both commands without sudo and makes zero calls", func(t *testing.T) {
		runner := execx.NewMockRunner()
		p := NewProvider(runner, WithGetEUID(func() int { return 0 }))

		res, err := p.FlushDNS(context.Background(), true)
		if err != nil {
			t.Fatalf("dry-run FlushDNS as root failed: %v", err)
		}
		if !res.DryRun || !res.Succeeded || res.RequiresSudo {
			t.Fatalf("unexpected root dry-run result: %+v", res)
		}
		wantCmds := []string{"dscacheutil", "-flushcache", "&&", "killall", "-HUP", "mDNSResponder"}
		if !slices.Equal(res.CommandLine, wantCmds) {
			t.Fatalf("CommandLine mismatch:\n got: %v\nwant: %v", res.CommandLine, wantCmds)
		}
		if len(runner.Calls()) != 0 {
			t.Fatalf("dry-run must not execute commands, got %v", runner.Calls())
		}
	})

	t.Run("real run as root executes BOTH dscacheutil and killall -HUP mDNSResponder", func(t *testing.T) {
		runner := execx.NewMockRunner()
		runner.Stub("dscacheutil", []string{"-flushcache"}, execx.Result{ExitCode: 0}, nil)
		runner.Stub("killall", []string{"-HUP", "mDNSResponder"}, execx.Result{ExitCode: 0}, nil)
		p := NewProvider(runner, WithGetEUID(func() int { return 0 }))

		res, err := p.FlushDNS(context.Background(), false)
		if err != nil {
			t.Fatalf("FlushDNS as root failed: %v", err)
		}
		if res.DryRun || !res.Succeeded || res.RequiresSudo || len(res.Warnings) != 0 {
			t.Fatalf("unexpected root FlushDNS result: %+v", res)
		}
		wantCmds := []string{"dscacheutil", "-flushcache", "&&", "killall", "-HUP", "mDNSResponder"}
		if !slices.Equal(res.CommandLine, wantCmds) {
			t.Fatalf("CommandLine = %v, want %v", res.CommandLine, wantCmds)
		}
		calls := runner.Calls()
		if len(calls) != 2 {
			t.Fatalf("expected 2 calls (dscacheutil + killall), got %+v", calls)
		}
		if calls[0].Name != "dscacheutil" || !slices.Equal(calls[0].Args, []string{"-flushcache"}) {
			t.Fatalf("unexpected first call: %+v", calls[0])
		}
		if calls[1].Name != "killall" || !slices.Equal(calls[1].Args, []string{"-HUP", "mDNSResponder"}) {
			t.Fatalf("unexpected second call: %+v", calls[1])
		}
	})

	t.Run("real run as root propagates killall failure", func(t *testing.T) {
		runner := execx.NewMockRunner()
		runner.Stub("dscacheutil", []string{"-flushcache"}, execx.Result{ExitCode: 0}, nil)
		runner.Stub("killall", []string{"-HUP", "mDNSResponder"},
			execx.Result{ExitCode: 1, Stderr: "No matching processes were found"},
			&execx.ExecError{Name: "killall", ExitCode: 1, Err: errors.New("exit status 1")})
		p := NewProvider(runner, WithGetEUID(func() int { return 0 }))

		res, err := p.FlushDNS(context.Background(), false)
		if err == nil {
			t.Fatal("expected error when killall fails")
		}
		if res.Succeeded {
			t.Fatalf("expected Succeeded=false when killall fails, got %+v", res)
		}
	})

	t.Run("missing dscacheutil binary returns ErrNotAvailable", func(t *testing.T) {
		runner := execx.NewMockRunner()
		runner.Stub("dscacheutil", []string{"-flushcache"}, execx.Result{ExitCode: -1}, &execx.ExecError{
			Name:     "dscacheutil",
			ExitCode: -1,
			Err:      execx.ErrCommandNotFound,
		})
		p := NewProvider(runner)

		_, err := p.FlushDNS(context.Background(), false)
		if !errors.Is(err, model.ErrNotAvailable) {
			t.Fatalf("expected ErrNotAvailable, got %v", err)
		}
	})
}

func TestDNSResolverNoiseFilteringAndInterfaceKind(t *testing.T) {
	snap := model.NetSnapshot{
		DNSResolvers: []model.DNSResolver{
			{Index: 1, Nameservers: []string{"1.1.1.1"}, Reachable: true},
			{Index: 2, Domain: "local", Reachable: false},
			{Index: 3, Domain: "254.169.in-addr.arpa", Reachable: false},
			{Index: 4, Domain: "8.e.f.ip6.arpa", Reachable: false},
			{Index: 5, Domain: "corp.local", Nameservers: []string{"10.0.0.53"}, Reachable: true},
			{Index: 6, Domain: "local", Nameservers: []string{"127.0.0.1"}, Reachable: true},
		},
	}

	primary, hidden := snap.PrimaryDNSResolvers()
	if hidden != 3 {
		t.Fatalf("hidden = %d, want 3", hidden)
	}
	if len(primary) != 3 {
		t.Fatalf("len(primary) = %d, want 3 (%+v)", len(primary), primary)
	}
	if primary[0].Index != 1 || primary[1].Index != 5 || primary[2].Index != 6 {
		t.Fatalf("unexpected primary resolvers: %+v", primary)
	}

	if kind, vpn := classifyInterfaceKind("utun4"); kind != "vpn" || !vpn {
		t.Errorf("utun4: got kind=%q vpn=%v", kind, vpn)
	}
	if kind, vpn := classifyInterfaceKind("en0"); kind != "en" || vpn {
		t.Errorf("en0: got kind=%q vpn=%v", kind, vpn)
	}
}
