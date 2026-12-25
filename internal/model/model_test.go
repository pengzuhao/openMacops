package model

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestCheckKillSafety(t *testing.T) {
	if err := CheckKillSafety(0, "node", "user"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("pid=0: got %v, want ErrInvalidInput", err)
	}
	if err := CheckKillSafety(-5, "node", "user"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("pid=-5: got %v, want ErrInvalidInput", err)
	}
	if err := CheckKillSafety(1, "launchd", "root"); !errors.Is(err, ErrProtectedProcess) {
		t.Fatalf("pid=1: got %v, want ErrProtectedProcess", err)
	}
	if err := CheckKillSafety(os.Getpid(), "macops", "user"); !errors.Is(err, ErrProtectedProcess) {
		t.Fatalf("self pid: got %v, want ErrProtectedProcess", err)
	}
	for _, proc := range []string{"WindowServer", "/usr/sbin/mDNSResponder", "kernel_task", "sshd", "Dock"} {
		if err := CheckKillSafety(99999, proc, "user"); !errors.Is(err, ErrProtectedProcess) {
			t.Fatalf("protected proc %q: got %v, want ErrProtectedProcess", proc, err)
		}
	}
	for _, proc := range []string{"node", "postgres", "redis-server", "ssh", "go"} {
		if err := CheckKillSafety(99999, proc, "user"); err != nil {
			t.Fatalf("allowed proc %q: unexpected error %v", proc, err)
		}
	}
}

func TestValidatePortAndArgToken(t *testing.T) {
	if err := ValidatePort(0); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("port 0: got %v, want ErrInvalidInput", err)
	}
	if err := ValidatePort(65536); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("port 65536: got %v, want ErrInvalidInput", err)
	}
	if err := ValidatePort(5432); err != nil {
		t.Fatalf("port 5432: unexpected error %v", err)
	}

	for _, bad := range []string{"", "   ", "-rf", "--force", "foo\nbar", "abc\x00def", "foo\n", "\rfoo", "\tfoo"} {
		if err := ValidateArgToken(bad); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("ValidateArgToken(%q): got %v, want ErrInvalidInput", bad, err)
		}
	}
	for _, good := range []string{"prod-db", "postgres_16", "my.container:1", "redis@7"} {
		if err := ValidateArgToken(good); err != nil {
			t.Fatalf("ValidateArgToken(%q): unexpected error %v", good, err)
		}
	}
}

func TestSanitizeProxyAndEnv(t *testing.T) {
	cases := []struct {
		key  string
		in   string
		want string
	}{
		{"HTTP_PROXY", "http://alice:supersecret@proxy.corp:8080", "http://***@proxy.corp:8080"},
		{"https_proxy", "https://tokenonly@proxy.corp:8443/path", "https://***@proxy.corp:8443/path"},
		{"ALL_PROXY", "socks5://127.0.0.1:7890", "socks5://127.0.0.1:7890"},
		{"HTTP_PROXY", "alice:s3cr3t@proxy.local:3128", "***@proxy.local:3128"},
		{"HTTP_PROXY", "http://alice:p@ss@proxy.local:3128/sub", "http://***@proxy.local:3128/sub"},
		{"HTTPS_PROXY", "https://proxy.corp/pac?env=prod&token=topsecret123#access_token=fragsecret", "https://proxy.corp/pac?env=prod&token=%2A%2A%2A#***"},
		{"NO_PROXY", "localhost,127.0.0.1,.corp.local", "localhost,127.0.0.1,.corp.local"},
		{"API_TOKEN", "ghp_secretvalue", "***"},
		{"DB_PASSWORD", "hunter2", "***"},
		{"CUSTOM_KEY", "abc123", "***"},
		{"AUTH_HEADER", "Bearer xyz", "***"},
		{"SESSION_COOKIE", "sid=secret", "***"},
	}

	for _, tc := range cases {
		got := SanitizeEnvValue(tc.key, tc.in)
		if got != tc.want {
			t.Errorf("SanitizeEnvValue(%q, %q) = %q, want %q", tc.key, tc.in, got, tc.want)
		}
		if strings.Contains(got, "supersecret") || strings.Contains(got, "s3cr3t") || strings.Contains(got, "hunter2") || strings.Contains(got, "topsecret123") || strings.Contains(got, "fragsecret") {
			t.Errorf("secret leaked in SanitizeEnvValue(%q): %q", tc.key, got)
		}
	}
}

func TestErrorCodeAndEnums(t *testing.T) {
	if !SignalTerm.IsValid() || !SignalKill.IsValid() || Signal("SIGHUP").IsValid() {
		t.Fatal("unexpected Signal.IsValid() behavior")
	}
	if !ActionStart.IsValid() || !ActionStop.IsValid() || !ActionRestart.IsValid() || ServiceAction("rm").IsValid() {
		t.Fatal("unexpected ServiceAction.IsValid() behavior")
	}
	if got := ErrorCode(ErrProtectedProcess); got != "protected_process" {
		t.Fatalf("ErrorCode(ErrProtectedProcess) = %q", got)
	}
	if got := ErrorCode(ErrConfirmationRequired); got != "confirmation_required" {
		t.Fatalf("ErrorCode(ErrConfirmationRequired) = %q", got)
	}
}

func TestStatusReportJSONSerialization(t *testing.T) {
	report := StatusReport{
		Hostname: "dev-mac.local",
		Ports: PortsSnapshot{
			Status:  StatusAvailable,
			Entries: []PortEntry{},
		},
		Tunnels: TunnelsSnapshot{
			Status:  StatusAvailable,
			Configs: []SSHHostConfig{},
			Active:  []ActiveTunnel{},
		},
		Network: NetSnapshot{
			Status:       StatusAvailable,
			Services:     []NetworkService{},
			EnvProxies:   []EnvProxy{},
			DNSResolvers: []DNSResolver{},
			CustomHosts:  []HostEntry{},
		},
		Docker: DockerSnapshot{
			Status:       StatusDegraded,
			Runtime:      "none",
			DockerStatus: StatusUnavailable,
			Containers:   []Container{},
			BrewStatus:   StatusAvailable,
			BrewServices: []BrewService{},
		},
	}

	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	if !strings.Contains(string(raw), `"entries":[]`) || !strings.Contains(string(raw), `"containers":[]`) {
		t.Fatalf("expected non-null empty arrays in JSON: %s", string(raw))
	}
}
