package docker

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/penghao/macops/internal/execx"
	"github.com/penghao/macops/internal/model"
)

func isolatedOptions(env map[string]string, home string, existing map[string]bool, symlinks map[string]string) []Option {
	return []Option{
		WithEnvLookup(func(key string) string {
			if env == nil {
				return ""
			}
			return env[key]
		}),
		WithHomeDir(home),
		WithPathExists(func(path string) bool {
			if existing == nil {
				return false
			}
			return existing[path]
		}),
		WithEvalSymlinks(func(path string) (string, error) {
			if symlinks != nil {
				if target, ok := symlinks[path]; ok {
					return target, nil
				}
			}
			return path, nil
		}),
		WithNow(func() time.Time {
			return time.Date(2026, 2, 15, 12, 0, 0, 0, time.UTC)
		}),
	}
}

func TestNewProviderContract(t *testing.T) {
	var _ model.DockerProvider = NewProvider(execx.NewMockRunner())
	p := NewProvider(nil)
	if p == nil || p.runner == nil {
		t.Fatalf("NewProvider(nil) should initialize default runner")
	}
}

func TestRuntimeDetection(t *testing.T) {
	const home = "/Users/dev"

	tests := []struct {
		name            string
		dockerInstalled bool
		env             map[string]string
		contextOut      string
		contextErr      error
		existing        map[string]bool
		symlinks        map[string]string
		psOK            bool
		want            string
	}{
		{
			name:            "DOCKER_HOST orbstack overrides context",
			dockerInstalled: true,
			env:             map[string]string{"DOCKER_HOST": "unix:///Users/dev/.orbstack/run/docker.sock"},
			contextOut:      "colima\n",
			want:            RuntimeOrbStack,
		},
		{
			name:            "DOCKER_HOST colima",
			dockerInstalled: true,
			env:             map[string]string{"DOCKER_HOST": "unix:///Users/dev/.colima/default/docker.sock"},
			want:            RuntimeColima,
		},
		{
			name:            "DOCKER_HOST rancher-desktop",
			dockerInstalled: true,
			env:             map[string]string{"DOCKER_HOST": "unix:///Users/dev/.rd/docker.sock"},
			want:            RuntimeRancherDesktop,
		},
		{
			name:            "DOCKER_HOST docker-desktop",
			dockerInstalled: true,
			env:             map[string]string{"DOCKER_HOST": "unix:///Users/dev/.docker/run/docker.sock"},
			want:            RuntimeDockerDesktop,
		},
		{
			name:            "DOCKER_HOST symlink resolves to orbstack",
			dockerInstalled: true,
			env:             map[string]string{"DOCKER_HOST": "unix:///var/run/docker.sock"},
			symlinks:        map[string]string{"/var/run/docker.sock": "/Users/dev/.orbstack/run/docker.sock"},
			want:            RuntimeOrbStack,
		},
		{
			name:            "DOCKER_HOST generic tcp",
			dockerInstalled: true,
			env:             map[string]string{"DOCKER_HOST": "tcp://127.0.0.1:2375"},
			want:            RuntimeDocker,
		},
		{
			name:            "docker context orbstack",
			dockerInstalled: true,
			contextOut:      "orbstack\n",
			want:            RuntimeOrbStack,
		},
		{
			name:            "docker context colima",
			dockerInstalled: true,
			contextOut:      "colima\n",
			want:            RuntimeColima,
		},
		{
			name:            "docker context desktop-linux",
			dockerInstalled: true,
			contextOut:      "desktop-linux\n",
			want:            RuntimeDockerDesktop,
		},
		{
			name:            "docker context rancher-desktop",
			dockerInstalled: true,
			contextOut:      "rancher-desktop\n",
			want:            RuntimeRancherDesktop,
		},
		{
			name:            "docker context custom remote classifies as generic docker",
			dockerInstalled: true,
			contextOut:      "staging-ssh\n",
			want:            RuntimeDocker,
		},
		{
			name:            "default context uses /var/run/docker.sock symlink priority",
			dockerInstalled: true,
			contextOut:      "default\n",
			existing: map[string]bool{
				"/var/run/docker.sock":                   true,
				"/Users/dev/.orbstack/run/docker.sock":   true,
				"/Users/dev/.colima/default/docker.sock": true,
			},
			symlinks: map[string]string{
				"/var/run/docker.sock": "/Users/dev/.colima/default/docker.sock",
			},
			want: RuntimeColima,
		},
		{
			name:            "default context falls through to orbstack socket hint",
			dockerInstalled: true,
			contextOut:      "default\n",
			existing:        map[string]bool{"/Users/dev/.orbstack/run/docker.sock": true},
			want:            RuntimeOrbStack,
		},
		{
			name:            "context error falls through to colima socket hint",
			dockerInstalled: true,
			contextErr:      &execx.ExecError{Name: "docker", ExitCode: 1, Err: errors.New("exit status 1")},
			existing:        map[string]bool{"/Users/dev/.colima/default/docker.sock": true},
			want:            RuntimeColima,
		},
		{
			name:            "rancher socket hint",
			dockerInstalled: true,
			contextOut:      "default\n",
			existing:        map[string]bool{"/Users/dev/.rd/docker.sock": true},
			want:            RuntimeRancherDesktop,
		},
		{
			name:            "docker-desktop socket hint",
			dockerInstalled: true,
			contextOut:      "default\n",
			existing:        map[string]bool{"/Users/dev/.docker/run/docker.sock": true},
			want:            RuntimeDockerDesktop,
		},
		{
			name:            "plain /var/run/docker.sock classifies as generic docker",
			dockerInstalled: true,
			contextOut:      "default\n",
			existing:        map[string]bool{"/var/run/docker.sock": true},
			want:            RuntimeDocker,
		},
		{
			name:            "no hints but docker ps succeeds classifies as docker",
			dockerInstalled: true,
			contextOut:      "default\n",
			psOK:            true,
			want:            RuntimeDocker,
		},
		{
			name:            "no docker cli and no sockets classifies as none",
			dockerInstalled: false,
			want:            RuntimeNone,
		},
		{
			name:            "docker cli present but daemon down and no sockets classifies as none",
			dockerInstalled: true,
			contextOut:      "default\n",
			psOK:            false,
			want:            RuntimeNone,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mock := execx.NewMockRunner()
			if tc.dockerInstalled {
				mock.StubPath("docker", "/usr/local/bin/docker", nil)
				mock.Stub("docker", []string{"context", "show"}, execx.Result{Stdout: tc.contextOut}, tc.contextErr)
				if tc.psOK {
					mock.Stub("docker", []string{"ps", "-a", "--no-trunc", "--format", "{{json .}}"}, execx.Result{Stdout: ""}, nil)
				} else {
					mock.Stub("docker", []string{"ps", "-a", "--no-trunc", "--format", "{{json .}}"},
						execx.Result{ExitCode: 1, Stderr: "Cannot connect to the Docker daemon"},
						&execx.ExecError{Name: "docker", ExitCode: 1, Err: errors.New("exit status 1")})
				}
			}

			p := NewProviderWithOptions(mock, isolatedOptions(tc.env, home, tc.existing, tc.symlinks)...)
			snap, err := p.List(context.Background())
			if err != nil {
				t.Fatalf("List() unexpected error: %v", err)
			}
			if snap.Runtime != tc.want {
				t.Fatalf("Runtime = %q, want %q", snap.Runtime, tc.want)
			}
		})
	}
}

func TestParseContainersNDJSON(t *testing.T) {
	ndjson := strings.Join([]string{
		`{"ID":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","Names":"/myapp-db-1","Image":"postgres:16-alpine","State":"running","Status":"Up 2 hours (healthy)","Ports":"0.0.0.0:5432->5432/tcp, :::5432->5432/tcp","Labels":"com.docker.compose.service=db,com.docker.compose.project=myapp,custom=a=b","CreatedAt":"2026-02-15 10:00:00 +0800 CST"}`,
		`not-valid-json`,
		`{"ID":"bbbbbbbbbbbb","Names":"redis-cache","Image":"redis:7","State":"","Status":"Exited (0) 3 days ago","Ports":"6379/tcp","Labels":"","CreatedAt":"2026-02-12 08:00:00 +0800 CST"}`,
		``,
		`{"ID":"cccccccccccc","Names":"paused-worker","Image":"worker:latest","State":"","Status":"Up 10 minutes (Paused)","Ports":"","Labels":"com.docker.compose.project=jobs"}`,
	}, "\n")

	containers, warnings := parseContainersNDJSON(ndjson)
	if len(warnings) != 1 {
		t.Fatalf("warnings len = %d (%v), want 1", len(warnings), warnings)
	}
	if len(containers) != 3 {
		t.Fatalf("containers len = %d, want 3", len(containers))
	}

	c0 := containers[0]
	if c0.ID != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
		t.Errorf("c0.ID = %q", c0.ID)
	}
	if c0.Name != "myapp-db-1" {
		t.Errorf("c0.Name = %q, want myapp-db-1", c0.Name)
	}
	if c0.Image != "postgres:16-alpine" || c0.State != "running" || c0.Status != "Up 2 hours (healthy)" {
		t.Errorf("unexpected c0 metadata: %+v", c0)
	}
	if c0.ComposeProject != "myapp" {
		t.Errorf("c0.ComposeProject = %q, want myapp", c0.ComposeProject)
	}
	if len(c0.Ports) != 2 {
		t.Fatalf("c0.Ports len = %d, want 2", len(c0.Ports))
	}
	if c0.Ports[0] != (model.PortMapping{HostIP: "0.0.0.0", HostPort: 5432, ContainerPort: 5432, Protocol: "tcp", Raw: "0.0.0.0:5432->5432/tcp"}) {
		t.Errorf("c0.Ports[0] = %+v", c0.Ports[0])
	}
	if c0.Ports[1] != (model.PortMapping{HostIP: "::", HostPort: 5432, ContainerPort: 5432, Protocol: "tcp", Raw: ":::5432->5432/tcp"}) {
		t.Errorf("c0.Ports[1] = %+v", c0.Ports[1])
	}

	c1 := containers[1]
	if c1.State != "exited" {
		t.Errorf("c1.State = %q, want exited", c1.State)
	}
	if c1.ComposeProject != "" {
		t.Errorf("c1.ComposeProject = %q, want empty", c1.ComposeProject)
	}
	if len(c1.Ports) != 1 || c1.Ports[0].ContainerPort != 6379 || c1.Ports[0].HostPort != 0 || c1.Ports[0].Protocol != "tcp" {
		t.Errorf("c1.Ports = %+v", c1.Ports)
	}

	c2 := containers[2]
	if c2.State != "paused" || c2.ComposeProject != "jobs" {
		t.Errorf("c2 = %+v", c2)
	}
	if c2.Ports == nil || len(c2.Ports) != 0 {
		t.Errorf("c2.Ports should be empty non-nil slice, got %#v", c2.Ports)
	}
}

func TestParsePortMappings(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want []model.PortMapping
	}{
		{
			name: "empty",
			raw:  "",
			want: []model.PortMapping{},
		},
		{
			name: "ipv4 and bracketed ipv6 and exposed udp",
			raw:  "127.0.0.1:8080->80/tcp, [::]:8080->80/tcp, [::1]:8443->443/tcp, 53/udp",
			want: []model.PortMapping{
				{HostIP: "127.0.0.1", HostPort: 8080, ContainerPort: 80, Protocol: "tcp", Raw: "127.0.0.1:8080->80/tcp"},
				{HostIP: "::", HostPort: 8080, ContainerPort: 80, Protocol: "tcp", Raw: "[::]:8080->80/tcp"},
				{HostIP: "::1", HostPort: 8443, ContainerPort: 443, Protocol: "tcp", Raw: "[::1]:8443->443/tcp"},
				{HostIP: "", HostPort: 0, ContainerPort: 53, Protocol: "udp", Raw: "53/udp"},
			},
		},
		{
			name: "unbracketed ipv6",
			raw:  ":::5432->5432/tcp, ::1:6379->6379/tcp",
			want: []model.PortMapping{
				{HostIP: "::", HostPort: 5432, ContainerPort: 5432, Protocol: "tcp", Raw: ":::5432->5432/tcp"},
				{HostIP: "::1", HostPort: 6379, ContainerPort: 6379, Protocol: "tcp", Raw: "::1:6379->6379/tcp"},
			},
		},
		{
			name: "bare host port and empty host ip and range",
			raw:  "8080->80/tcp, :5432->5432/tcp, 0.0.0.0:8000-8002->8000-8002/tcp",
			want: []model.PortMapping{
				{HostIP: "", HostPort: 8080, ContainerPort: 80, Protocol: "tcp", Raw: "8080->80/tcp"},
				{HostIP: "", HostPort: 5432, ContainerPort: 5432, Protocol: "tcp", Raw: ":5432->5432/tcp"},
				{HostIP: "0.0.0.0", HostPort: 8000, ContainerPort: 8000, Protocol: "tcp", Raw: "0.0.0.0:8000-8002->8000-8002/tcp"},
			},
		},
		{
			name: "skips malformed entries",
			raw:  "garbage, 99999/tcp, 443/TCP",
			want: []model.PortMapping{
				{HostIP: "", HostPort: 0, ContainerPort: 443, Protocol: "tcp", Raw: "443/TCP"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := parsePortMappings(tc.raw)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("parsePortMappings(%q) = %+v, want %+v", tc.raw, got, tc.want)
			}
		})
	}
}

func TestBrewServicesJSONAndTabularFallback(t *testing.T) {
	t.Run("json parsing", func(t *testing.T) {
		raw := `[
			{"name":"postgresql@16","running":true,"pid":4321,"user":"alice","status":"started","file":"/Users/alice/Library/LaunchAgents/homebrew.mxcl.postgresql@16.plist"},
			{"name":"redis","running":false,"pid":null,"user":null,"status":"none","file":"/opt/homebrew/opt/redis/homebrew.mxcl.redis.plist"},
			{"name":"caddy","running":true,"pid":-1,"user":"alice","status":"","file":""}
		]`
		got, err := parseBrewServicesJSON(raw)
		if err != nil {
			t.Fatalf("parseBrewServicesJSON unexpected error: %v", err)
		}
		want := []model.BrewService{
			{Name: "postgresql@16", Status: "started", User: "alice", File: "/Users/alice/Library/LaunchAgents/homebrew.mxcl.postgresql@16.plist", PID: 4321},
			{Name: "redis", Status: "none", User: "", File: "/opt/homebrew/opt/redis/homebrew.mxcl.redis.plist", PID: 0},
			{Name: "caddy", Status: "started", User: "alice", File: "", PID: 0},
		}
		if !slices.Equal(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	})

	t.Run("tabular fallback on non-zero exit", func(t *testing.T) {
		mock := execx.NewMockRunner()
		mock.StubPath("brew", "/opt/homebrew/bin/brew", nil)
		mock.Stub("brew", []string{"services", "info", "--all", "--json"},
			execx.Result{ExitCode: 1, Stderr: "Error: invalid option: --json"},
			&execx.ExecError{Name: "brew", ExitCode: 1, Err: errors.New("exit status 1")})
		mock.Stub("brew", []string{"services", "list"}, execx.Result{
			Stdout: strings.Join([]string{
				"Name          Status  User  File",
				"postgresql@16 started alice ~/Library/LaunchAgents/homebrew.mxcl.postgresql@16.plist",
				"redis         none",
				"nginx         error   256   root /Library/LaunchDaemons/homebrew.mxcl.nginx.plist",
				"mysql         stopped ~/Library/LaunchAgents/homebrew.mxcl.mysql.plist",
			}, "\n"),
		}, nil)

		p := NewProviderWithOptions(mock, isolatedOptions(nil, "/Users/alice", nil, nil)...)
		snap, err := p.List(context.Background())
		if err != nil {
			t.Fatalf("List() unexpected error: %v", err)
		}
		if snap.BrewStatus != model.StatusAvailable {
			t.Fatalf("BrewStatus = %q, want available", snap.BrewStatus)
		}
		want := []model.BrewService{
			{Name: "postgresql@16", Status: "started", User: "alice", File: "~/Library/LaunchAgents/homebrew.mxcl.postgresql@16.plist"},
			{Name: "redis", Status: "none"},
			{Name: "nginx", Status: "error", User: "root", File: "/Library/LaunchDaemons/homebrew.mxcl.nginx.plist"},
			{Name: "mysql", Status: "stopped", File: "~/Library/LaunchAgents/homebrew.mxcl.mysql.plist"},
		}
		if !slices.Equal(snap.BrewServices, want) {
			t.Fatalf("BrewServices = %+v, want %+v", snap.BrewServices, want)
		}
	})

	t.Run("tabular fallback on malformed json", func(t *testing.T) {
		mock := execx.NewMockRunner()
		mock.StubPath("brew", "/opt/homebrew/bin/brew", nil)
		mock.Stub("brew", []string{"services", "info", "--all", "--json"}, execx.Result{Stdout: "not json"}, nil)
		mock.Stub("brew", []string{"services", "list"}, execx.Result{
			Stdout: "Name Status User File\nredis started alice ~/Library/LaunchAgents/redis.plist\n",
		}, nil)

		p := NewProviderWithOptions(mock, isolatedOptions(nil, "/Users/alice", nil, nil)...)
		snap, err := p.List(context.Background())
		if err != nil {
			t.Fatalf("List() unexpected error: %v", err)
		}
		if snap.BrewStatus != model.StatusAvailable || len(snap.BrewServices) != 1 || snap.BrewServices[0].Name != "redis" {
			t.Fatalf("unexpected brew fallback result: status=%q services=%+v", snap.BrewStatus, snap.BrewServices)
		}
	})

	t.Run("both json and tabular fail degrades gracefully", func(t *testing.T) {
		mock := execx.NewMockRunner()
		mock.StubPath("brew", "/opt/homebrew/bin/brew", nil)
		mock.Stub("brew", []string{"services", "info", "--all", "--json"},
			execx.Result{ExitCode: 1, Stderr: "Error: invalid option: --json"},
			&execx.ExecError{Name: "brew", ExitCode: 1, Err: errors.New("exit status 1")})
		mock.Stub("brew", []string{"services", "list"},
			execx.Result{ExitCode: 1, Stderr: "Error: launchctl failed"},
			&execx.ExecError{Name: "brew", ExitCode: 1, Err: errors.New("exit status 1")})

		p := NewProviderWithOptions(mock, isolatedOptions(nil, "/Users/alice", nil, nil)...)
		snap, err := p.List(context.Background())
		if err != nil {
			t.Fatalf("List() unexpected error: %v", err)
		}
		if snap.BrewStatus != model.StatusUnavailable {
			t.Fatalf("BrewStatus = %q, want unavailable", snap.BrewStatus)
		}
		if !strings.Contains(snap.BrewMessage, "launchctl failed") {
			t.Fatalf("BrewMessage = %q, want launchctl failed detail", snap.BrewMessage)
		}
		if snap.BrewServices == nil || len(snap.BrewServices) != 0 {
			t.Fatalf("BrewServices = %#v, want empty non-nil slice", snap.BrewServices)
		}
	})

	t.Run("brew timeout degrades gracefully without fallback", func(t *testing.T) {
		mock := execx.NewMockRunner()
		mock.StubPath("brew", "/opt/homebrew/bin/brew", nil)
		mock.Stub("brew", []string{"services", "info", "--all", "--json"},
			execx.Result{ExitCode: -1},
			&execx.ExecError{Name: "brew", ExitCode: -1, Err: execx.ErrTimeout})

		p := NewProviderWithOptions(mock, isolatedOptions(nil, "/Users/alice", nil, nil)...)
		snap, err := p.List(context.Background())
		if err != nil {
			t.Fatalf("List() unexpected error: %v", err)
		}
		if snap.BrewStatus != model.StatusUnavailable || snap.BrewMessage != "brew services timed out" {
			t.Fatalf("unexpected brew timeout snapshot: status=%q msg=%q", snap.BrewStatus, snap.BrewMessage)
		}
		if len(mock.Calls()) != 1 {
			t.Fatalf("expected no fallback call after timeout, got %v", mock.Calls())
		}
	})
}

func TestIndependentGracefulDegradationMatrix(t *testing.T) {
	containerLine := `{"ID":"123456","Names":"web","Image":"nginx:alpine","State":"running","Status":"Up 5 minutes","Ports":"8080->80/tcp"}`
	brewJSON := `[{"name":"redis","status":"started","user":"dev","pid":999}]`

	tests := []struct {
		name              string
		setup             func(m *execx.MockRunner)
		wantStatus        model.Availability
		wantDockerStatus  model.Availability
		wantDockerMsg     string
		wantBrewStatus    model.Availability
		wantBrewMsg       string
		wantContainersLen int
		wantBrewLen       int
	}{
		{
			name: "both available",
			setup: func(m *execx.MockRunner) {
				m.StubPath("docker", "/usr/local/bin/docker", nil)
				m.Stub("docker", []string{"context", "show"}, execx.Result{Stdout: "orbstack\n"}, nil)
				m.Stub("docker", []string{"ps", "-a", "--no-trunc", "--format", "{{json .}}"}, execx.Result{Stdout: containerLine + "\n"}, nil)
				m.StubPath("brew", "/opt/homebrew/bin/brew", nil)
				m.Stub("brew", []string{"services", "info", "--all", "--json"}, execx.Result{Stdout: brewJSON}, nil)
			},
			wantStatus:        model.StatusAvailable,
			wantDockerStatus:  model.StatusAvailable,
			wantBrewStatus:    model.StatusAvailable,
			wantContainersLen: 1,
			wantBrewLen:       1,
		},
		{
			name: "docker available, brew missing",
			setup: func(m *execx.MockRunner) {
				m.StubPath("docker", "/usr/local/bin/docker", nil)
				m.Stub("docker", []string{"context", "show"}, execx.Result{Stdout: "orbstack\n"}, nil)
				m.Stub("docker", []string{"ps", "-a", "--no-trunc", "--format", "{{json .}}"}, execx.Result{Stdout: containerLine + "\n"}, nil)
			},
			wantStatus:        model.StatusDegraded,
			wantDockerStatus:  model.StatusAvailable,
			wantBrewStatus:    model.StatusUnavailable,
			wantBrewMsg:       "homebrew not installed",
			wantContainersLen: 1,
			wantBrewLen:       0,
		},
		{
			name: "docker CLI missing, brew available",
			setup: func(m *execx.MockRunner) {
				m.StubPath("brew", "/opt/homebrew/bin/brew", nil)
				m.Stub("brew", []string{"services", "info", "--all", "--json"}, execx.Result{Stdout: brewJSON}, nil)
			},
			wantStatus:        model.StatusDegraded,
			wantDockerStatus:  model.StatusUnavailable,
			wantDockerMsg:     "docker CLI not installed",
			wantBrewStatus:    model.StatusAvailable,
			wantContainersLen: 0,
			wantBrewLen:       1,
		},
		{
			name: "docker daemon stopped, brew available",
			setup: func(m *execx.MockRunner) {
				m.StubPath("docker", "/usr/local/bin/docker", nil)
				m.Stub("docker", []string{"context", "show"}, execx.Result{Stdout: "colima\n"}, nil)
				m.Stub("docker", []string{"ps", "-a", "--no-trunc", "--format", "{{json .}}"},
					execx.Result{ExitCode: 1, Stderr: "Cannot connect to the Docker daemon at unix:///Users/dev/.colima/default/docker.sock. Is the docker daemon running?"},
					&execx.ExecError{Name: "docker", ExitCode: 1, Err: errors.New("exit status 1")})
				m.StubPath("brew", "/opt/homebrew/bin/brew", nil)
				m.Stub("brew", []string{"services", "info", "--all", "--json"}, execx.Result{Stdout: brewJSON}, nil)
			},
			wantStatus:        model.StatusDegraded,
			wantDockerStatus:  model.StatusUnavailable,
			wantDockerMsg:     "docker daemon is not running",
			wantBrewStatus:    model.StatusAvailable,
			wantContainersLen: 0,
			wantBrewLen:       1,
		},
		{
			name: "docker daemon timed out, brew available",
			setup: func(m *execx.MockRunner) {
				m.StubPath("docker", "/usr/local/bin/docker", nil)
				m.Stub("docker", []string{"context", "show"}, execx.Result{Stdout: "orbstack\n"}, nil)
				m.Stub("docker", []string{"ps", "-a", "--no-trunc", "--format", "{{json .}}"},
					execx.Result{ExitCode: -1},
					&execx.ExecError{Name: "docker", ExitCode: -1, Err: execx.ErrTimeout})
				m.StubPath("brew", "/opt/homebrew/bin/brew", nil)
				m.Stub("brew", []string{"services", "info", "--all", "--json"}, execx.Result{Stdout: brewJSON}, nil)
			},
			wantStatus:        model.StatusDegraded,
			wantDockerStatus:  model.StatusUnavailable,
			wantDockerMsg:     "docker daemon timed out",
			wantBrewStatus:    model.StatusAvailable,
			wantContainersLen: 0,
			wantBrewLen:       1,
		},
		{
			name:              "both missing",
			setup:             func(m *execx.MockRunner) {},
			wantStatus:        model.StatusUnavailable,
			wantDockerStatus:  model.StatusUnavailable,
			wantDockerMsg:     "docker CLI not installed",
			wantBrewStatus:    model.StatusUnavailable,
			wantBrewMsg:       "homebrew not installed",
			wantContainersLen: 0,
			wantBrewLen:       0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mock := execx.NewMockRunner()
			tc.setup(mock)
			p := NewProviderWithOptions(mock, isolatedOptions(nil, "/Users/dev", nil, nil)...)

			snap, err := p.List(context.Background())
			if err != nil {
				t.Fatalf("List() returned error %v, want nil for graceful degradation", err)
			}
			if snap.Status != tc.wantStatus {
				t.Errorf("Status = %q, want %q", snap.Status, tc.wantStatus)
			}
			if snap.DockerStatus != tc.wantDockerStatus {
				t.Errorf("DockerStatus = %q, want %q", snap.DockerStatus, tc.wantDockerStatus)
			}
			if tc.wantDockerMsg != "" && snap.DockerMessage != tc.wantDockerMsg {
				t.Errorf("DockerMessage = %q, want %q", snap.DockerMessage, tc.wantDockerMsg)
			}
			if snap.BrewStatus != tc.wantBrewStatus {
				t.Errorf("BrewStatus = %q, want %q", snap.BrewStatus, tc.wantBrewStatus)
			}
			if tc.wantBrewMsg != "" && snap.BrewMessage != tc.wantBrewMsg {
				t.Errorf("BrewMessage = %q, want %q", snap.BrewMessage, tc.wantBrewMsg)
			}
			if snap.Containers == nil {
				t.Errorf("Containers must be non-nil")
			}
			if snap.BrewServices == nil {
				t.Errorf("BrewServices must be non-nil")
			}
			if len(snap.Containers) != tc.wantContainersLen {
				t.Errorf("len(Containers) = %d, want %d", len(snap.Containers), tc.wantContainersLen)
			}
			if len(snap.BrewServices) != tc.wantBrewLen {
				t.Errorf("len(BrewServices) = %d, want %d", len(snap.BrewServices), tc.wantBrewLen)
			}

			// Ensure JSON output never serializes null for slices.
			data, err := json.Marshal(snap)
			if err != nil {
				t.Fatalf("json.Marshal failed: %v", err)
			}
			if strings.Contains(string(data), `"containers":null`) || strings.Contains(string(data), `"brew_services":null`) {
				t.Errorf("JSON snapshot contained null slice: %s", string(data))
			}
		})
	}
}

func TestListCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	mock := execx.NewMockRunner()
	p := NewProviderWithOptions(mock, isolatedOptions(nil, "/Users/dev", nil, nil)...)
	snap, err := p.List(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("List(canceled) err = %v, want context.Canceled", err)
	}
	if snap.Containers == nil || snap.BrewServices == nil {
		t.Fatalf("canceled snapshot should still have non-nil slices")
	}
}

func TestListDeadlineExceededPreservesHealthySubsystem(t *testing.T) {
	containerLine := `{"ID":"123456","Names":"web","Image":"nginx:alpine","State":"running","Status":"Up 5 minutes","Ports":"8080->80/tcp"}`

	mock := execx.NewMockRunner()
	mock.StubPath("docker", "/usr/local/bin/docker", nil)
	mock.Stub("docker", []string{"context", "show"}, execx.Result{Stdout: "orbstack\n"}, nil)
	mock.Stub("docker", []string{"ps", "-a", "--no-trunc", "--format", "{{json .}}"}, execx.Result{Stdout: containerLine + "\n"}, nil)
	mock.StubPath("brew", "/opt/homebrew/bin/brew", nil)
	mock.Handle("brew", func(ctx context.Context, cmd execx.Command) (execx.Result, error) {
		if !slices.Contains(cmd.Env, "HOMEBREW_NO_AUTO_UPDATE=1") || !slices.Contains(cmd.Env, "HOMEBREW_NO_ENV_HINTS=1") {
			t.Errorf("brew command missing no-auto-update env: %v", cmd.Env)
		}
		<-ctx.Done()
		return execx.Result{ExitCode: -1}, &execx.ExecError{
			Name:     cmd.Name,
			ExitCode: -1,
			Err:      execx.ErrTimeout,
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	p := NewProviderWithOptions(mock, isolatedOptions(nil, "/Users/dev", nil, nil)...)
	snap, err := p.List(ctx)
	if err != nil {
		t.Fatalf("List() returned error %v, want nil on DeadlineExceeded with healthy docker", err)
	}
	if snap.Status != model.StatusDegraded {
		t.Errorf("Status = %q, want %q", snap.Status, model.StatusDegraded)
	}
	if snap.Runtime != RuntimeOrbStack {
		t.Errorf("Runtime = %q, want %q", snap.Runtime, RuntimeOrbStack)
	}
	if snap.DockerStatus != model.StatusAvailable {
		t.Errorf("DockerStatus = %q, want %q", snap.DockerStatus, model.StatusAvailable)
	}
	if len(snap.Containers) != 1 || snap.Containers[0].Name != "web" {
		t.Errorf("Containers = %+v, want preserved web container", snap.Containers)
	}
	if snap.BrewStatus != model.StatusUnavailable {
		t.Errorf("BrewStatus = %q, want %q", snap.BrewStatus, model.StatusUnavailable)
	}
	if snap.BrewMessage != "brew services timed out" {
		t.Errorf("BrewMessage = %q, want %q", snap.BrewMessage, "brew services timed out")
	}
	if snap.BrewServices == nil || len(snap.BrewServices) != 0 {
		t.Errorf("BrewServices = %#v, want empty non-nil slice", snap.BrewServices)
	}
}

func TestContainerAction(t *testing.T) {
	t.Run("dry-run previews without invoking runner", func(t *testing.T) {
		mock := execx.NewMockRunner()
		p := NewProviderWithOptions(mock, isolatedOptions(nil, "/Users/dev", nil, nil)...)

		res, err := p.ContainerAction(context.Background(), "myapp-db-1", model.ActionRestart, true)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !res.DryRun || !res.Succeeded {
			t.Fatalf("expected DryRun=true Succeeded=true, got %+v", res)
		}
		wantCmd := []string{"docker", "restart", "myapp-db-1"}
		if !slices.Equal(res.CommandLine, wantCmd) {
			t.Fatalf("CommandLine = %v, want %v", res.CommandLine, wantCmd)
		}
		if len(mock.Calls()) != 0 {
			t.Fatalf("dry-run must not execute commands, got %v", mock.Calls())
		}
	})

	t.Run("executes start stop restart", func(t *testing.T) {
		for _, act := range []model.ServiceAction{model.ActionStart, model.ActionStop, model.ActionRestart} {
			mock := execx.NewMockRunner()
			mock.StubPath("docker", "/usr/local/bin/docker", nil)
			mock.Stub("docker", []string{string(act), "web"}, execx.Result{Stdout: "web\n"}, nil)
			p := NewProviderWithOptions(mock, isolatedOptions(nil, "/Users/dev", nil, nil)...)

			res, err := p.ContainerAction(context.Background(), "web", act, false)
			if err != nil {
				t.Fatalf("action %s unexpected error: %v", act, err)
			}
			if !res.Succeeded || res.DryRun {
				t.Fatalf("action %s unexpected result: %+v", act, res)
			}
			calls := mock.Calls()
			if len(calls) != 1 || calls[0].Name != "docker" || !slices.Equal(calls[0].Args, []string{string(act), "web"}) {
				t.Fatalf("action %s unexpected calls: %+v", act, calls)
			}
		}
	})

	t.Run("rejects option injection and invalid inputs", func(t *testing.T) {
		badTargets := []string{"", "   ", "-f", "--all", " -t", "web\nrm", "web\x00id", "web\x7f"}
		for _, target := range badTargets {
			mock := execx.NewMockRunner()
			p := NewProviderWithOptions(mock, isolatedOptions(nil, "/Users/dev", nil, nil)...)
			_, err := p.ContainerAction(context.Background(), target, model.ActionStop, false)
			if !errors.Is(err, model.ErrInvalidInput) {
				t.Errorf("target %q: err = %v, want ErrInvalidInput", target, err)
			}
			if len(mock.Calls()) != 0 {
				t.Errorf("target %q: executed commands %v", target, mock.Calls())
			}
		}

		mock := execx.NewMockRunner()
		p := NewProviderWithOptions(mock, isolatedOptions(nil, "/Users/dev", nil, nil)...)
		if _, err := p.ContainerAction(context.Background(), "web", model.ServiceAction("kill"), false); !errors.Is(err, model.ErrInvalidInput) {
			t.Errorf("invalid action err = %v, want ErrInvalidInput", err)
		}
		if len(mock.Calls()) != 0 {
			t.Errorf("invalid action executed commands %v", mock.Calls())
		}
	})

	t.Run("classifies docker errors", func(t *testing.T) {
		cases := []struct {
			name    string
			hasCLI  bool
			stderr  string
			runErr  error
			wantErr error
		}{
			{name: "missing CLI", hasCLI: false, wantErr: model.ErrNotAvailable},
			{
				name:    "no such container",
				hasCLI:  true,
				stderr:  "Error response from daemon: No such container: ghost",
				runErr:  &execx.ExecError{Name: "docker", ExitCode: 1, Err: errors.New("exit status 1")},
				wantErr: model.ErrNotFound,
			},
			{
				name:    "daemon stopped",
				hasCLI:  true,
				stderr:  "Cannot connect to the Docker daemon",
				runErr:  &execx.ExecError{Name: "docker", ExitCode: 1, Err: errors.New("exit status 1")},
				wantErr: model.ErrNotAvailable,
			},
			{
				name:    "permission denied",
				hasCLI:  true,
				stderr:  "permission denied while trying to connect to the Docker daemon socket",
				runErr:  &execx.ExecError{Name: "docker", ExitCode: 1, Err: errors.New("exit status 1")},
				wantErr: model.ErrPermissionDenied,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				mock := execx.NewMockRunner()
				if tc.hasCLI {
					mock.StubPath("docker", "/usr/local/bin/docker", nil)
					mock.Stub("docker", []string{"stop", "ghost"}, execx.Result{ExitCode: 1, Stderr: tc.stderr}, tc.runErr)
				}
				p := NewProviderWithOptions(mock, isolatedOptions(nil, "/Users/dev", nil, nil)...)
				res, err := p.ContainerAction(context.Background(), "ghost", model.ActionStop, false)
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				if res.Succeeded {
					t.Fatalf("expected Succeeded=false")
				}
			})
		}
	})
}

func TestContainerLogs(t *testing.T) {
	t.Run("tail default and clamping", func(t *testing.T) {
		cases := []struct {
			input int
			want  string
		}{
			{input: 0, want: "100"},
			{input: -10, want: "1"},
			{input: 1, want: "1"},
			{input: 42, want: "42"},
			{input: 1000, want: "1000"},
			{input: 5000, want: "1000"},
		}
		for _, tc := range cases {
			mock := execx.NewMockRunner()
			mock.StubPath("docker", "/usr/local/bin/docker", nil)
			mock.Stub("docker", []string{"logs", "--tail", tc.want, "api"}, execx.Result{Stdout: "line1\n"}, nil)

			p := NewProviderWithOptions(mock, isolatedOptions(nil, "/Users/dev", nil, nil)...)
			out, err := p.ContainerLogs(context.Background(), model.ContainerLogsOptions{Target: "api", Tail: tc.input})
			if err != nil {
				t.Fatalf("Tail=%d unexpected error: %v", tc.input, err)
			}
			if out != "line1\n" {
				t.Fatalf("Tail=%d out=%q, want line1\\n", tc.input, out)
			}
			calls := mock.Calls()
			if len(calls) != 1 || !slices.Equal(calls[0].Args, []string{"logs", "--tail", tc.want, "api"}) {
				t.Fatalf("Tail=%d calls=%+v", tc.input, calls)
			}
		}
	})

	t.Run("combines stdout and stderr log streams", func(t *testing.T) {
		mock := execx.NewMockRunner()
		mock.StubPath("docker", "/usr/local/bin/docker", nil)
		mock.Stub("docker", []string{"logs", "--tail", "100", "db"}, execx.Result{
			Stdout: "ready",
			Stderr: "LOG: listening on 5432\n",
		}, nil)
		p := NewProviderWithOptions(mock, isolatedOptions(nil, "/Users/dev", nil, nil)...)
		out, err := p.ContainerLogs(context.Background(), model.ContainerLogsOptions{Target: "db"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if out != "ready\nLOG: listening on 5432\n" {
			t.Fatalf("combined logs = %q", out)
		}
	})

	t.Run("rejects option injection and handles missing container", func(t *testing.T) {
		mock := execx.NewMockRunner()
		p := NewProviderWithOptions(mock, isolatedOptions(nil, "/Users/dev", nil, nil)...)
		if _, err := p.ContainerLogs(context.Background(), model.ContainerLogsOptions{Target: "--follow"}); !errors.Is(err, model.ErrInvalidInput) {
			t.Fatalf("err = %v, want ErrInvalidInput", err)
		}
		if len(mock.Calls()) != 0 {
			t.Fatalf("expected 0 calls, got %v", mock.Calls())
		}

		mock.StubPath("docker", "/usr/local/bin/docker", nil)
		mock.Stub("docker", []string{"logs", "--tail", "100", "missing"},
			execx.Result{ExitCode: 1, Stderr: "Error: No such container: missing"},
			&execx.ExecError{Name: "docker", ExitCode: 1, Err: errors.New("exit status 1")})
		if _, err := p.ContainerLogs(context.Background(), model.ContainerLogsOptions{Target: "missing"}); !errors.Is(err, model.ErrNotFound) {
			t.Fatalf("missing container err = %v, want ErrNotFound", err)
		}
	})
}

func TestBrewServiceAction(t *testing.T) {
	t.Run("dry-run previews without invoking runner", func(t *testing.T) {
		mock := execx.NewMockRunner()
		p := NewProviderWithOptions(mock, isolatedOptions(nil, "/Users/dev", nil, nil)...)

		res, err := p.BrewServiceAction(context.Background(), "postgresql@16", model.ActionStart, true)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !res.DryRun || !res.Succeeded {
			t.Fatalf("unexpected result: %+v", res)
		}
		wantCmd := []string{"brew", "services", "start", "postgresql@16"}
		if !slices.Equal(res.CommandLine, wantCmd) {
			t.Fatalf("CommandLine = %v, want %v", res.CommandLine, wantCmd)
		}
		if len(mock.Calls()) != 0 {
			t.Fatalf("dry-run executed commands: %v", mock.Calls())
		}
	})

	t.Run("executes start stop restart", func(t *testing.T) {
		for _, act := range []model.ServiceAction{model.ActionStart, model.ActionStop, model.ActionRestart} {
			mock := execx.NewMockRunner()
			mock.StubPath("brew", "/opt/homebrew/bin/brew", nil)
			mock.Stub("brew", []string{"services", string(act), "redis"}, execx.Result{Stdout: "Successfully ran"}, nil)
			p := NewProviderWithOptions(mock, isolatedOptions(nil, "/Users/dev", nil, nil)...)

			res, err := p.BrewServiceAction(context.Background(), "redis", act, false)
			if err != nil {
				t.Fatalf("action %s unexpected error: %v", act, err)
			}
			if !res.Succeeded || res.DryRun {
				t.Fatalf("action %s unexpected result: %+v", act, res)
			}
			calls := mock.Calls()
			if len(calls) != 1 || calls[0].Name != "brew" || !slices.Equal(calls[0].Args, []string{"services", string(act), "redis"}) {
				t.Fatalf("action %s unexpected calls: %+v", act, calls)
			}
			if !slices.Contains(calls[0].Env, "HOMEBREW_NO_AUTO_UPDATE=1") || !slices.Contains(calls[0].Env, "HOMEBREW_NO_ENV_HINTS=1") {
				t.Fatalf("action %s missing brew env: %v", act, calls[0].Env)
			}
		}
	})

	t.Run("rejects option injection and invalid actions", func(t *testing.T) {
		badNames := []string{"", "  ", "--all", "-v", "redis\nstop", "redis\x00"}
		for _, name := range badNames {
			mock := execx.NewMockRunner()
			p := NewProviderWithOptions(mock, isolatedOptions(nil, "/Users/dev", nil, nil)...)
			if _, err := p.BrewServiceAction(context.Background(), name, model.ActionRestart, false); !errors.Is(err, model.ErrInvalidInput) {
				t.Errorf("name %q: err = %v, want ErrInvalidInput", name, err)
			}
			if len(mock.Calls()) != 0 {
				t.Errorf("name %q: executed commands %v", name, mock.Calls())
			}
		}

		mock := execx.NewMockRunner()
		p := NewProviderWithOptions(mock, isolatedOptions(nil, "/Users/dev", nil, nil)...)
		if _, err := p.BrewServiceAction(context.Background(), "redis", model.ServiceAction("cleanup"), false); !errors.Is(err, model.ErrInvalidInput) {
			t.Errorf("invalid action err = %v, want ErrInvalidInput", err)
		}
	})

	t.Run("classifies brew errors", func(t *testing.T) {
		mock := execx.NewMockRunner()
		p := NewProviderWithOptions(mock, isolatedOptions(nil, "/Users/dev", nil, nil)...)
		if _, err := p.BrewServiceAction(context.Background(), "redis", model.ActionStart, false); !errors.Is(err, model.ErrNotAvailable) {
			t.Fatalf("missing brew err = %v, want ErrNotAvailable", err)
		}

		mock.StubPath("brew", "/opt/homebrew/bin/brew", nil)
		mock.Stub("brew", []string{"services", "start", "nope"},
			execx.Result{ExitCode: 1, Stderr: "Error: No available formula with the name \"nope\"."},
			&execx.ExecError{Name: "brew", ExitCode: 1, Err: errors.New("exit status 1")})
		if _, err := p.BrewServiceAction(context.Background(), "nope", model.ActionStart, false); !errors.Is(err, model.ErrNotFound) {
			t.Fatalf("missing formula err = %v, want ErrNotFound", err)
		}
	})
}

func TestInspectBrewFastPlistAndLaunchctl(t *testing.T) {
	prefix := t.TempDir()
	home := t.TempDir()

	// Create fake Homebrew prefix with canonical `redis`, duplicate versioned `redis@8.2`, `unbound`, and `postgresql@16`.
	for _, rel := range []string{
		"opt/redis/homebrew.mxcl.redis.plist",
		"opt/redis@8.2/homebrew.mxcl.redis.plist",
		"opt/unbound/homebrew.mxcl.unbound.plist",
		"opt/postgresql@16/homebrew.mxcl.postgresql@16.plist",
		"opt/nginx/homebrew.mxcl.nginx.plist",
	} {
		full := filepath.Join(prefix, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("<plist/>"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Register postgresql@16 in user LaunchAgents.
	agentPlist := filepath.Join(home, "Library", "LaunchAgents", "homebrew.mxcl.postgresql@16.plist")
	if err := os.MkdirAll(filepath.Dir(agentPlist), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agentPlist, []byte("<plist/>"), 0o644); err != nil {
		t.Fatal(err)
	}

	mock := execx.NewMockRunner()
	mock.StubPath("brew", filepath.Join(prefix, "bin", "brew"), nil)
	mock.Stub("launchctl", []string{"list"}, execx.Result{
		Stdout: strings.Join([]string{
			"PID\tStatus\tLabel",
			"-\t0\tcom.apple.Finder",
			"4321\t0\thomebrew.mxcl.postgresql@16",
			"-\t78\thomebrew.mxcl.nginx",
		}, "\n"),
	}, nil)

	p := NewProviderWithOptions(
		mock,
		WithEnvLookup(func(k string) string {
			if k == "HOMEBREW_PREFIX" {
				return prefix
			}
			return ""
		}),
		WithHomeDir(home),
		WithPathExists(func(path string) bool {
			_, err := os.Stat(path)
			return err == nil
		}),
		WithReadDir(func(path string) ([]os.DirEntry, error) {
			// Isolate from real host /Library/LaunchDaemons during unit test.
			if path == "/Library/LaunchDaemons" {
				return nil, os.ErrNotExist
			}
			return os.ReadDir(path)
		}),
		WithCurrentUser(func() string { return "alice" }),
	)

	snap, err := p.List(context.Background())
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if snap.BrewStatus != model.StatusAvailable {
		t.Fatalf("BrewStatus = %q, want available (msg=%q)", snap.BrewStatus, snap.BrewMessage)
	}

	// Must NOT have invoked slow `brew services` Ruby CLI at all.
	for _, c := range mock.Calls() {
		if c.Name == "brew" {
			t.Fatalf("fast path should not invoke brew CLI, got call: %+v", c)
		}
	}

	want := []model.BrewService{
		{Name: "nginx", Status: "error", User: "alice", File: filepath.Join(prefix, "opt/nginx/homebrew.mxcl.nginx.plist")},
		{Name: "postgresql@16", Status: "started", User: "alice", File: agentPlist, PID: 4321},
		{Name: "redis", Status: "none", File: filepath.Join(prefix, "opt/redis/homebrew.mxcl.redis.plist")},
		{Name: "unbound", Status: "none", File: filepath.Join(prefix, "opt/unbound/homebrew.mxcl.unbound.plist")},
	}
	if !slices.Equal(snap.BrewServices, want) {
		t.Fatalf("BrewServices mismatch:\n got: %+v\nwant: %+v", snap.BrewServices, want)
	}
}

func TestInspectBrewFastLaunchDaemonsCheckRealSystemState(t *testing.T) {
	prefix := t.TempDir()
	home := t.TempDir()
	daemonsDir := t.TempDir()

	// Create opt directory so fast path activates.
	if err := os.MkdirAll(filepath.Join(prefix, "opt"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Create four /Library/LaunchDaemons plists representing all real states.
	for _, plist := range []string{
		"homebrew.mxcl.nginx.plist",
		"homebrew.mxcl.dnsmasq.plist",
		"homebrew.mxcl.unbound.plist",
		"homebrew.mxcl.caddy.plist",
	} {
		if err := os.WriteFile(filepath.Join(daemonsDir, plist), []byte("<plist/>"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mock := execx.NewMockRunner()
	mock.StubPath("brew", filepath.Join(prefix, "bin", "brew"), nil)
	mock.Stub("launchctl", []string{"list"}, execx.Result{Stdout: "PID\tStatus\tLabel\n"}, nil)

	// 1. nginx: actively running in system domain with PID 9001 (nested block has misleading keys to test depth parsing).
	mock.Stub("launchctl", []string{"print", "system/homebrew.mxcl.nginx"}, execx.Result{
		Stdout: `system/homebrew.mxcl.nginx = {
	active count = 1
	type = LaunchDaemon
	state = running
	environment = {
		state => stopped
		pid => 99999
	}
	pid = 9001
	last exit code = 0
}
`,
	}, nil)

	// 2. dnsmasq: plist exists on disk, NOT loaded in system domain -> must be "stopped", NOT "started"!
	mock.Stub("launchctl", []string{"print", "system/homebrew.mxcl.dnsmasq"},
		execx.Result{ExitCode: 113, Stderr: `Could not find service "homebrew.mxcl.dnsmasq" in domain for system`},
		&execx.ExecError{Name: "launchctl", ExitCode: 113, Err: errors.New("exit status 113")})

	// 3. unbound: loaded in system domain, state = waiting, last exit code = 0 -> "stopped".
	mock.Stub("launchctl", []string{"print", "system/homebrew.mxcl.unbound"}, execx.Result{
		Stdout: `system/homebrew.mxcl.unbound = {
	active count = 0
	state = waiting
	last exit code = 0
}
`,
	}, nil)

	// 4. caddy: loaded in system domain, not running, last exit code = 78 -> "error".
	mock.Stub("launchctl", []string{"print", "system/homebrew.mxcl.caddy"}, execx.Result{
		Stdout: `system/homebrew.mxcl.caddy = {
	active count = 0
	state = not running
	last exit code = 78
}
`,
	}, nil)

	p := NewProviderWithOptions(
		mock,
		WithEnvLookup(func(k string) string {
			if k == "HOMEBREW_PREFIX" {
				return prefix
			}
			return ""
		}),
		WithHomeDir(home),
		WithPathExists(func(path string) bool {
			_, err := os.Stat(path)
			return err == nil
		}),
		WithReadDir(func(path string) ([]os.DirEntry, error) {
			if path == "/Library/LaunchDaemons" {
				return os.ReadDir(daemonsDir)
			}
			return os.ReadDir(path)
		}),
		WithCurrentUser(func() string { return "alice" }),
	)

	snap, err := p.List(context.Background())
	if err != nil {
		t.Fatalf("List() unexpected error: %v", err)
	}
	if snap.BrewStatus != model.StatusAvailable {
		t.Fatalf("BrewStatus = %q, want available", snap.BrewStatus)
	}

	want := []model.BrewService{
		{Name: "caddy", Status: "error", User: "root", File: "/Library/LaunchDaemons/homebrew.mxcl.caddy.plist", PID: 0},
		{Name: "dnsmasq", Status: "stopped", User: "root", File: "/Library/LaunchDaemons/homebrew.mxcl.dnsmasq.plist", PID: 0},
		{Name: "nginx", Status: "started", User: "root", File: "/Library/LaunchDaemons/homebrew.mxcl.nginx.plist", PID: 9001},
		{Name: "unbound", Status: "stopped", User: "root", File: "/Library/LaunchDaemons/homebrew.mxcl.unbound.plist", PID: 0},
	}
	if !slices.Equal(snap.BrewServices, want) {
		t.Fatalf("BrewServices mismatch:\n got: %+v\nwant: %+v", snap.BrewServices, want)
	}
}

func TestStreamContainerLogs(t *testing.T) {
	t.Run("streams lines and stops cleanly on context cancel", func(t *testing.T) {
		mock := execx.NewMockRunner()
		mock.StubPath("docker", "/usr/local/bin/docker", nil)
		mock.HandleStream("docker", func(ctx context.Context, cmd execx.Command, onLine func(string)) error {
			if !slices.Equal(cmd.Args, []string{"logs", "-f", "--tail", "50", "api"}) {
				t.Errorf("unexpected stream args: %v", cmd.Args)
			}
			onLine("booting")
			onLine("ready")
			<-ctx.Done()
			return &execx.ExecError{Name: "docker", ExitCode: -1, Err: execx.ErrCanceled}
		})

		p := NewProviderWithOptions(mock, isolatedOptions(nil, "/Users/dev", nil, nil)...)
		ctx, cancel := context.WithCancel(context.Background())
		var got []string
		err := p.StreamContainerLogs(ctx, model.ContainerLogsOptions{Target: "api", Tail: 50}, func(line string) {
			got = append(got, line)
			if len(got) == 2 {
				cancel()
			}
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		if !slices.Equal(got, []string{"booting", "ready"}) {
			t.Fatalf("streamed lines = %v, want [booting ready]", got)
		}
	})

	t.Run("rejects option injection and classifies not found", func(t *testing.T) {
		mock := execx.NewMockRunner()
		p := NewProviderWithOptions(mock, isolatedOptions(nil, "/Users/dev", nil, nil)...)
		if err := p.StreamContainerLogs(context.Background(), model.ContainerLogsOptions{Target: "--since=1h"}, nil); !errors.Is(err, model.ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput, got %v", err)
		}

		mock.StubPath("docker", "/usr/local/bin/docker", nil)
		mock.HandleStream("docker", func(_ context.Context, _ execx.Command, _ func(string)) error {
			return &execx.ExecError{
				Name:     "docker",
				ExitCode: 1,
				Stderr:   "Error response from daemon: No such container: ghost",
				Err:      errors.New("exit status 1"),
			}
		})
		if err := p.StreamContainerLogs(context.Background(), model.ContainerLogsOptions{Target: "ghost"}, nil); !errors.Is(err, model.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})
}
