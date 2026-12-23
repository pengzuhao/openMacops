package ports

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/penghao/macops/internal/execx"
	"github.com/penghao/macops/internal/model"
)

func newTestProvider(runner execx.Runner, euid, pid int, home string) *Provider {
	p := NewProvider(runner)
	p.geteuid = func() int { return euid }
	p.getpid = func() int { return pid }
	p.homeDir = func() string { return home }
	p.now = func() time.Time { return time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC) }
	return p
}

func TestParseLsofListen(t *testing.T) {
	raw := strings.Join([]string{
		"p1021",
		"cnode",
		"u502",
		"Lalice",
		"f12",
		"PTCP",
		"n*:3000",
		"TST=LISTEN",
		"TQR=0",
		"TQS=0",
		"f14",
		"PTCP",
		"n*:3000", // duplicate wildcard IPv4/IPv6 FD -> deduplicated
		"TST=LISTEN",
		"f15",
		"PTCP",
		"n[::1]:3000", // distinct IPv6 loopback -> kept
		"TST=LISTEN",
		"f16",
		"PTCP",
		"n127.0.0.1:3000->127.0.0.1:51234", // established connection -> skipped
		"TST=ESTABLISHED",
		"p2048",
		"cCode\\x20Helper",
		"u502",
		"Lalice",
		"f8",
		"PTCP",
		"n127.0.0.1:5432",
		"TST=LISTEN",
		"p3000",
		"cpostgres",
		"u502",
		"Lalice",
		"f9",
		"PTCP",
		"n[::]:5432",
		"TST=LISTEN",
		"f10",
		"PTCP",
		"n*:*", // invalid port -> skipped
		"TST=LISTEN",
		"p4000",
		"cclosedsock",
		"u502",
		"Lalice",
		"f4",
		"PTCP",
		"n127.0.0.1:9999",
		"TST=CLOSE_WAIT", // non-LISTEN -> skipped
	}, "\n")

	sockets := parseLsofListen(raw)
	if len(sockets) != 4 {
		t.Fatalf("expected 4 parsed sockets, got %d: %+v", len(sockets), sockets)
	}

	if sockets[0].PID != 1021 || sockets[0].Command != "node" || sockets[0].Address != "*" || sockets[0].Port != 3000 || sockets[0].Protocol != "tcp" {
		t.Errorf("unexpected socket[0]: %+v", sockets[0])
	}
	if sockets[1].PID != 1021 || sockets[1].Address != "::1" || sockets[1].Port != 3000 {
		t.Errorf("unexpected socket[1]: %+v", sockets[1])
	}
	if sockets[2].PID != 2048 || sockets[2].Command != "Code Helper" || sockets[2].Address != "127.0.0.1" || sockets[2].Port != 5432 {
		t.Errorf("unexpected socket[2]: %+v", sockets[2])
	}
	if sockets[3].PID != 3000 || sockets[3].Command != "postgres" || sockets[3].Address != "::" || sockets[3].Port != 5432 {
		t.Errorf("unexpected socket[3]: %+v", sockets[3])
	}
}

func TestParseLsofListen_NoFDRecords(t *testing.T) {
	// Simplified lsof output without `f` lines should still flush consecutive `n` records.
	raw := "p500\ncnginx\nLroot\nPTCP\nn0.0.0.0:80\nn[::]:443\n"
	sockets := parseLsofListen(raw)
	if len(sockets) != 2 {
		t.Fatalf("expected 2 sockets, got %d: %+v", len(sockets), sockets)
	}
	if sockets[0].Port != 80 || sockets[0].Address != "0.0.0.0" {
		t.Errorf("unexpected socket[0]: %+v", sockets[0])
	}
	if sockets[1].Port != 443 || sockets[1].Address != "::" {
		t.Errorf("unexpected socket[1]: %+v", sockets[1])
	}
}

func TestParsePSDetailsAndCWD(t *testing.T) {
	psOut := strings.Join([]string{
		"  1021   100 alice   02:15:30 /usr/local/bin/node /Users/alice/my app/server.js --port 3000",
		"  2048     1 root  3-04:12:01 /opt/homebrew/opt/postgresql@16/bin/postgres -D /opt/homebrew/var/postgresql@16",
		"badline",
		"",
	}, "\n")

	details := parsePSDetails(psOut)
	if len(details) != 2 {
		t.Fatalf("expected 2 ps details, got %d: %+v", len(details), details)
	}
	d1 := details[1021]
	if d1.PPID != 100 || d1.User != "alice" || d1.Elapsed != "02:15:30" ||
		d1.CommandLine != "/usr/local/bin/node /Users/alice/my app/server.js --port 3000" {
		t.Errorf("unexpected detail[1021]: %+v", d1)
	}
	d2 := details[2048]
	if d2.PPID != 1 || d2.User != "root" || d2.Elapsed != "3-04:12:01" {
		t.Errorf("unexpected detail[2048]: %+v", d2)
	}

	cwdOut := "p1021\nfcwd\nn/Users/alice/my\\x20app\np2048\nfcwd\nn/opt/homebrew/var/postgresql@16\n"
	cwds := parseLsofCWD(cwdOut)
	if cwds[1021] != "/Users/alice/my app" {
		t.Errorf("expected unescaped cwd for 1021, got %q", cwds[1021])
	}
	if cwds[2048] != "/opt/homebrew/var/postgresql@16" {
		t.Errorf("unexpected cwd for 2048: %q", cwds[2048])
	}
}

func TestList_EmptyListenersExitCode1(t *testing.T) {
	mock := execx.NewMockRunner()
	mock.Stub("lsof", []string{"-nP", "-iTCP", "-sTCP:LISTEN", "-iUDP", "-F", "pcuLnPT"},
		execx.Result{Stdout: "", Stderr: "", ExitCode: 1},
		&execx.ExecError{Name: "lsof", ExitCode: 1, Err: errors.New("exit status 1")},
	)

	// Root user -> StatusAvailable, no warnings.
	pRoot := newTestProvider(mock, 0, 9999, "/Users/alice")
	snap, err := pRoot.List(context.Background())
	if err != nil {
		t.Fatalf("expected nil error on exit code 1 + empty stdout, got %v", err)
	}
	if snap.Status != model.StatusAvailable {
		t.Errorf("expected StatusAvailable for root, got %q", snap.Status)
	}
	if snap.Entries == nil || len(snap.Entries) != 0 {
		t.Errorf("expected non-nil empty Entries slice, got %#v", snap.Entries)
	}
	if len(snap.Warnings) != 0 {
		t.Errorf("expected 0 warnings for root, got %v", snap.Warnings)
	}

	// Verify JSON marshals entries as [] (not null).
	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	if !strings.Contains(string(data), `"entries":[]`) {
		t.Errorf("expected JSON to contain `\"entries\":[]`, got %s", string(data))
	}

	// Non-root user -> calm StatusAvailable with informational note (no false WARN).
	pUser := newTestProvider(mock, 502, 9999, "/Users/alice")
	snap2, err := pUser.List(context.Background())
	if err != nil {
		t.Fatalf("expected nil error for non-root empty listeners, got %v", err)
	}
	if snap2.Status != model.StatusAvailable {
		t.Errorf("expected StatusAvailable for non-root, got %q", snap2.Status)
	}
	if snap2.Message != nonRootMessage {
		t.Errorf("expected informational message %q, got %q", nonRootMessage, snap2.Message)
	}
	if len(snap2.Warnings) != 0 {
		t.Errorf("expected 0 warnings for calm non-root mode, got %v", snap2.Warnings)
	}
}

func TestList_FullEnrichmentAndHeuristics(t *testing.T) {
	homeDir := t.TempDir()
	repoDir := filepath.Join(homeDir, "work", "api-server")
	subDir := filepath.Join(repoDir, "cmd", "api")
	if err := os.MkdirAll(filepath.Join(repoDir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	composePath := filepath.Join(repoDir, "compose.yaml")
	if err := os.WriteFile(composePath, []byte("services: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Make .git/config unreadable (0000) to prove detectGitRepo never reads it.
	gitConfigPath := filepath.Join(repoDir, ".git", "config")
	if err := os.WriteFile(gitConfigPath, []byte("[remote \"origin\"]\n\turl = https://secret@example.com/repo.git\n"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(gitConfigPath, 0o644) })

	mock := execx.NewMockRunner()
	mock.Stub("lsof", []string{"-nP", "-iTCP", "-sTCP:LISTEN", "-iUDP", "-F", "pcuLnPT"}, execx.Result{
		Stdout: strings.Join([]string{
			"p1106",
			"cControlCenter",
			"u502",
			"Lalice",
			"f9",
			"PTCP",
			"n*:7000",
			"TST=LISTEN",
			"p4200",
			"cnode",
			"u502",
			"Lalice",
			"f20",
			"PTCP",
			"n127.0.0.1:3000",
			"TST=LISTEN",
			"p5100",
			"cpostgres",
			"u502",
			"Lalice",
			"f5",
			"PTCP",
			"n127.0.0.1:5432",
			"TST=LISTEN",
		}, "\n"),
	}, nil)

	mock.Stub("ps", []string{"-ww", "-o", "pid=,ppid=,user=,etime=,args=", "-p", "1106,4200,5100"}, execx.Result{
		Stdout: strings.Join([]string{
			"1106    1 alice 10:00 /System/Library/CoreServices/ControlCenter.app/Contents/MacOS/ControlCenter",
			"4200  900 alice 01:23 /opt/homebrew/bin/node server.js --port 3000",
			"5100    1 alice 05:00 /opt/homebrew/opt/postgresql@16/bin/postgres -D /opt/homebrew/var/postgresql@16",
		}, "\n"),
	}, nil)

	mock.Stub("lsof", []string{"-a", "-d", "cwd", "-F", "pn", "-p", "1106,4200,5100"}, execx.Result{
		Stdout: strings.Join([]string{
			"p1106",
			"fcwd",
			"n/",
			"p4200",
			"fcwd",
			"n" + subDir,
			"p5100",
			"fcwd",
			"n" + homeDir,
		}, "\n"),
	}, nil)

	p := newTestProvider(mock, 502, 99999, homeDir)
	snap, err := p.List(context.Background())
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	if snap.Status != model.StatusAvailable {
		t.Errorf("expected calm StatusAvailable for non-root, got %q", snap.Status)
	}
	if snap.Message != nonRootMessage {
		t.Errorf("expected message %q, got %q", nonRootMessage, snap.Message)
	}
	if len(snap.Entries) != 3 {
		t.Fatalf("expected 3 entries, got %d", len(snap.Entries))
	}

	// Sorted by port ascending: 3000, 5432, 7000.
	e0 := snap.Entries[0]
	if e0.Port != 3000 || e0.PID != 4200 || e0.PPID != 900 || e0.Service != "node" {
		t.Errorf("unexpected entry[0]: %+v", e0)
	}
	if e0.GitRepo != "api-server" || e0.Project != "api-server" {
		t.Errorf("expected GitRepo/Project=api-server, got repo=%q project=%q", e0.GitRepo, e0.Project)
	}
	if e0.ComposeFile != composePath {
		t.Errorf("expected ComposeFile=%q, got %q", composePath, e0.ComposeFile)
	}
	if e0.Protected {
		t.Errorf("node process should not be protected: %+v", e0)
	}

	e1 := snap.Entries[1]
	if e1.Port != 5432 || e1.Service != "postgres" || e1.GitRepo != "" || e1.ComposeFile != "" {
		t.Errorf("unexpected entry[1]: %+v", e1)
	}

	e2 := snap.Entries[2]
	if e2.Port != 7000 || e2.ProcessName != "ControlCenter" || !e2.Protected || e2.ProtectReason == "" {
		t.Errorf("expected ControlCenter to be marked protected: %+v", e2)
	}
}

func TestList_LsofErrors(t *testing.T) {
	t.Run("lsof not found", func(t *testing.T) {
		mock := execx.NewMockRunner()
		mock.Stub("lsof", []string{"-nP", "-iTCP", "-sTCP:LISTEN", "-iUDP", "-F", "pcuLnPT"},
			execx.Result{ExitCode: -1},
			&execx.ExecError{Name: "lsof", ExitCode: -1, Err: execx.ErrCommandNotFound},
		)
		p := newTestProvider(mock, 0, 9999, "/Users/alice")
		snap, err := p.List(context.Background())
		if !errors.Is(err, model.ErrNotAvailable) {
			t.Fatalf("expected ErrNotAvailable, got %v", err)
		}
		if snap.Status != model.StatusUnavailable {
			t.Errorf("expected StatusUnavailable, got %q", snap.Status)
		}
		if snap.Entries == nil {
			t.Errorf("expected non-nil Entries slice even on error")
		}
	})

	t.Run("lsof timeout", func(t *testing.T) {
		mock := execx.NewMockRunner()
		mock.Stub("lsof", []string{"-nP", "-iTCP", "-sTCP:LISTEN", "-iUDP", "-F", "pcuLnPT"},
			execx.Result{ExitCode: -1},
			&execx.ExecError{Name: "lsof", ExitCode: -1, Err: execx.ErrTimeout},
		)
		p := newTestProvider(mock, 0, 9999, "/Users/alice")
		snap, err := p.List(context.Background())
		if !errors.Is(err, execx.ErrTimeout) {
			t.Fatalf("expected ErrTimeout, got %v", err)
		}
		if snap.Status != model.StatusUnavailable {
			t.Errorf("expected StatusUnavailable, got %q", snap.Status)
		}
	})

	t.Run("ps enrichment failure degrades gracefully", func(t *testing.T) {
		mock := execx.NewMockRunner()
		mock.Stub("lsof", []string{"-nP", "-iTCP", "-sTCP:LISTEN", "-iUDP", "-F", "pcuLnPT"}, execx.Result{
			Stdout: "p1234\ncnode\nLalice\nf5\nPTCP\nn127.0.0.1:8080\nTST=LISTEN\n",
		}, nil)
		mock.Stub("ps", []string{"-ww", "-o", "pid=,ppid=,user=,etime=,args=", "-p", "1234"},
			execx.Result{ExitCode: 1},
			&execx.ExecError{Name: "ps", ExitCode: 1, Err: errors.New("exit status 1")},
		)
		mock.Stub("lsof", []string{"-a", "-d", "cwd", "-F", "pn", "-p", "1234"},
			execx.Result{ExitCode: 1},
			&execx.ExecError{Name: "lsof", ExitCode: 1, Err: errors.New("exit status 1")},
		)
		p := newTestProvider(mock, 0, 9999, "/Users/alice")
		snap, err := p.List(context.Background())
		if err != nil {
			t.Fatalf("expected graceful degradation without error, got %v", err)
		}
		if snap.Status != model.StatusDegraded {
			t.Errorf("expected StatusDegraded, got %q", snap.Status)
		}
		if len(snap.Entries) != 1 || snap.Entries[0].User != "alice" || snap.Entries[0].Port != 8080 {
			t.Errorf("unexpected entry: %+v", snap.Entries)
		}
	})
}

func TestDetectGitRepo_BoundariesAndWorktree(t *testing.T) {
	home := t.TempDir()

	// Put a .git in $HOME itself — detection MUST stop at $HOME and NOT report $HOME as a repo.
	if err := os.MkdirAll(filepath.Join(home, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	plainDir := filepath.Join(home, "scratch", "notes")
	if err := os.MkdirAll(plainDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if name, root := detectGitRepo(plainDir, home, os.Stat); name != "" || root != "" {
		t.Errorf("expected empty repo when only $HOME/.git exists, got name=%q root=%q", name, root)
	}

	// Worktree with `.git` FILE (not directory) should be detected.
	wtDir := filepath.Join(home, "wt-repo")
	if err := os.MkdirAll(wtDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtDir, ".git"), []byte("gitdir: /somewhere/else\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if name, root := detectGitRepo(wtDir, home, os.Stat); name != "wt-repo" || root != wtDir {
		t.Errorf("expected worktree detection (wt-repo, %s), got (%q, %q)", wtDir, name, root)
	}

	// Depth bound: 12 levels deep succeeds; 13 levels deep stops before reaching .git.
	deepRepo := filepath.Join(home, "deep-repo")
	if err := os.MkdirAll(filepath.Join(deepRepo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	cur := deepRepo
	for i := 1; i <= 12; i++ {
		cur = filepath.Join(cur, "d")
	}
	if err := os.MkdirAll(cur, 0o755); err != nil {
		t.Fatal(err)
	}
	if name, _ := detectGitRepo(cur, home, os.Stat); name != "deep-repo" {
		t.Errorf("expected repo at 12 levels upward, got %q", name)
	}

	level13 := filepath.Join(cur, "d")
	if err := os.MkdirAll(level13, 0o755); err != nil {
		t.Fatal(err)
	}
	if name, _ := detectGitRepo(level13, home, os.Stat); name != "" {
		t.Errorf("expected empty repo beyond 12 levels upward, got %q", name)
	}
}

func TestDetectComposeFile_PriorityAndFallback(t *testing.T) {
	home := t.TempDir()
	repoRoot := filepath.Join(home, "myproj")
	subDir := filepath.Join(repoRoot, "services", "web")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Directory named compose.yaml must be ignored.
	if err := os.MkdirAll(filepath.Join(subDir, "compose.yaml"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Fallback to repoRoot docker-compose.yml when cwd has no valid compose file.
	rootCompose := filepath.Join(repoRoot, "docker-compose.yml")
	if err := os.WriteFile(rootCompose, []byte("services: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := detectComposeFile(subDir, repoRoot, home, os.Stat); got != rootCompose {
		t.Errorf("expected fallback to %q, got %q", rootCompose, got)
	}

	// When cwd has compose.yml, cwd wins over repoRoot.
	cwdCompose := filepath.Join(subDir, "compose.yml")
	if err := os.WriteFile(cwdCompose, []byte("services: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := detectComposeFile(subDir, repoRoot, home, os.Stat); got != cwdCompose {
		t.Errorf("expected cwd compose %q, got %q", cwdCompose, got)
	}
}

func TestClassifyService(t *testing.T) {
	cases := []struct {
		name    string
		proc    string
		cmdLine string
		port    int
		want    string
	}{
		{name: "postgres process", proc: "postgres", port: 5432, want: "postgres"},
		{name: "postgres port fallback", proc: "custom-proxy", port: 5432, want: "postgres"},
		{name: "redis process", proc: "redis-server", port: 6379, want: "redis"},
		{name: "redis port fallback", proc: "custom-proxy", port: 6379, want: "redis"},
		{name: "node process", proc: "node", cmdLine: "node server.js", port: 3000, want: "node"},
		{name: "nextjs next-server cmdline", proc: "MainThread", cmdLine: "/usr/bin/env next-server", port: 3000, want: "nextjs"},
		{name: "nextjs next dev", proc: "node", cmdLine: "node /app/node_modules/.bin/next dev -p 3000", port: 3000, want: "nextjs"},
		{name: "vite dev server", proc: "node", cmdLine: "node /app/node_modules/vite/bin/vite.js --port 5173", port: 5173, want: "vite"},
		{name: "go process", proc: "go", cmdLine: "go run .", port: 8080, want: "go"},
		{name: "go run temp binary", proc: "server", cmdLine: "/var/folders/ab/cd/T/go-build12345/b001/exe/server", port: 8080, want: "go"},
		{name: "python uppercase macOS", proc: "Python", cmdLine: "/Library/Frameworks/Python.framework/Versions/3.12/Resources/Python.app/Contents/MacOS/Python -m http.server", port: 8000, want: "python"},
		{name: "python uvicorn", proc: "uvicorn", cmdLine: "uvicorn app:app --reload", port: 8000, want: "python"},
		{name: "nginx", proc: "nginx", cmdLine: "nginx: master process /opt/homebrew/bin/nginx", port: 8080, want: "nginx"},
		{name: "mysql", proc: "mysqld", port: 3306, want: "mysql"},
		{name: "mysql port fallback", proc: "custom-proxy", port: 3306, want: "mysql"},
		{name: "mongo", proc: "mongod", port: 27017, want: "mongo"},
		{name: "mongo port fallback", proc: "custom-proxy", port: 27017, want: "mongo"},
		{name: "docker backend truncated", proc: "com.docker.back", cmdLine: "/Applications/Docker.app/Contents/MacOS/com.docker.backend", port: 8080, want: "docker"},
		{name: "orbstack", proc: "orbstack-helper", port: 5432, want: "docker"},
		{name: "caddy", proc: "caddy", cmdLine: "caddy run --config Caddyfile", port: 2019, want: "caddy"},
		{name: "java jar", proc: "app", cmdLine: "/usr/bin/java -jar /opt/app/service.jar", port: 8080, want: "java"},
		{name: "ruby puma", proc: "puma", cmdLine: "puma 6.4.0 (tcp://0.0.0.0:3000)", port: 3000, want: "ruby"},
		{name: "ControlCenter AirPlay truncated", proc: "ControlCe", cmdLine: "/System/Library/CoreServices/ControlCenter.app/Contents/MacOS/ControlCenter", port: 7000, want: "airplay"},
		{name: "Chrome DevTools", proc: "Google", cmdLine: "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome --remote-debugging-port=9222", port: 9222, want: "chrome-devtools"},
		{name: "Clash Verge truncated", proc: "clash-ver", cmdLine: "/Applications/Clash Verge.app/Contents/MacOS/clash-verge", port: 7890, want: "clash"},
		{name: "mihomo", proc: "mihomo", cmdLine: "/opt/homebrew/bin/mihomo", port: 7890, want: "clash"},
		{name: "Raycast", proc: "Raycast", cmdLine: "/Applications/Raycast.app/Contents/MacOS/Raycast", port: 7265, want: "raycast"},
		{name: "Antigravity IDE Electron", proc: "Electron", cmdLine: "/Applications/Antigravity IDE.app/Contents/MacOS/Electron", port: 55718, want: "antigravity"},
		{name: "agy CLI hub", proc: "agy", cmdLine: "/Users/dev/.gemini/bin/agy --hub --hub-port=52392", port: 52392, want: "antigravity"},
		{name: "Cursor IDE", proc: "Cursor", cmdLine: "/Applications/Cursor.app/Contents/MacOS/Cursor", port: 5001, want: "cursor"},
		{name: "WeChat", proc: "WeChat", cmdLine: "/Applications/WeChat.app/Contents/MacOS/WeChat", port: 14013, want: "wechat"},
		{name: "Feishu Lark", proc: "Feishu", cmdLine: "/Applications/Lark.app/Contents/MacOS/Feishu", port: 50755, want: "feishu"},
		{name: "generic Electron", proc: "Electron", cmdLine: "/Applications/MyCustomApp.app/Contents/MacOS/Electron", port: 9123, want: "electron"},
		{name: "rapportd", proc: "rapportd", cmdLine: "/usr/libexec/rapportd", port: 52042, want: "rapport"},
		{name: "no false positive on username gordon", proc: "mybinary", cmdLine: "/Users/gordon/bin/mybinary --port 9000", port: 9000, want: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyService(tc.proc, tc.cmdLine, tc.port)
			if got != tc.want {
				t.Errorf("classifyService(%q, %q, %d) = %q, want %q", tc.proc, tc.cmdLine, tc.port, got, tc.want)
			}
		})
	}
}

func TestExtractProjectFromCWD(t *testing.T) {
	home := "/Users/alice"
	cases := []struct {
		cwd  string
		want string
	}{
		{"/Users/alice/projects/my-demo", "my-demo"},
		{"/Users/alice/Desktop/devops/macops", "macops"},
		{"/", ""},
		{"/Users/alice", ""},
		{"/Users/alice/Library/Application Support/Foo", ""},
		{"/Users/alice/.gemini/antigravity", ""},
		{"/System/Library/CoreServices", ""},
		{"/Applications/Raycast.app/Contents/MacOS", ""},
		{"/opt/homebrew/var", ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := extractProjectFromCWD(tc.cwd, home); got != tc.want {
			t.Errorf("extractProjectFromCWD(%q, %q) = %q, want %q", tc.cwd, home, got, tc.want)
		}
	}
}

func TestKill_SafetyAndValidation(t *testing.T) {
	t.Run("invalid pid rejected before commands", func(t *testing.T) {
		mock := execx.NewMockRunner()
		p := newTestProvider(mock, 502, 5000, "/Users/alice")
		_, err := p.Kill(context.Background(), model.KillOptions{PID: 0})
		if !errors.Is(err, model.ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput, got %v", err)
		}
		if len(mock.Calls()) != 0 {
			t.Errorf("expected zero external commands, got %d", len(mock.Calls()))
		}
	})

	t.Run("invalid signal rejected", func(t *testing.T) {
		mock := execx.NewMockRunner()
		p := newTestProvider(mock, 502, 5000, "/Users/alice")
		_, err := p.Kill(context.Background(), model.KillOptions{PID: 1234, Signal: "SIGFOO"})
		if !errors.Is(err, model.ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput, got %v", err)
		}
		if len(mock.Calls()) != 0 {
			t.Errorf("expected zero external commands, got %d", len(mock.Calls()))
		}
	})

	t.Run("pid 1 refused", func(t *testing.T) {
		mock := execx.NewMockRunner()
		p := newTestProvider(mock, 502, 5000, "/Users/alice")
		_, err := p.Kill(context.Background(), model.KillOptions{PID: 1, DryRun: true})
		if !errors.Is(err, model.ErrProtectedProcess) {
			t.Fatalf("expected ErrProtectedProcess for PID 1, got %v", err)
		}
		if len(mock.Calls()) != 0 {
			t.Errorf("expected zero external commands for PID 1, got %d", len(mock.Calls()))
		}
	})

	t.Run("self pid refused", func(t *testing.T) {
		mock := execx.NewMockRunner()
		p := newTestProvider(mock, 502, 5000, "/Users/alice")
		_, err := p.Kill(context.Background(), model.KillOptions{PID: 5000, DryRun: true})
		if !errors.Is(err, model.ErrProtectedProcess) {
			t.Fatalf("expected ErrProtectedProcess for self PID, got %v", err)
		}
		if len(mock.Calls()) != 0 {
			t.Errorf("expected zero external commands for self PID, got %d", len(mock.Calls()))
		}
	})

	t.Run("protected process refused even on dry-run", func(t *testing.T) {
		for _, proc := range []struct {
			pid  int
			user string
			comm string
		}{
			{pid: 200, user: "_windowserver", comm: "/System/Library/PrivateFrameworks/SkyLight.framework/Resources/WindowServer"},
			{pid: 201, user: "_mdnsresponder", comm: "/usr/sbin/mDNSResponder"},
			{pid: 202, user: "root", comm: "/usr/sbin/sshd"},
		} {
			mock := execx.NewMockRunner()
			mock.Stub("ps", []string{"-ww", "-o", "pid=,user=,comm=", "-p", strconv.Itoa(proc.pid)}, execx.Result{
				Stdout: strconv.Itoa(proc.pid) + " " + proc.user + " " + proc.comm + "\n",
			}, nil)
			p := newTestProvider(mock, 502, 5000, "/Users/alice")

			_, err := p.Kill(context.Background(), model.KillOptions{
				PID:       proc.pid,
				DryRun:    true,
				ForceKill: true,
			})
			if !errors.Is(err, model.ErrProtectedProcess) {
				t.Errorf("pid %d (%s): expected ErrProtectedProcess, got %v", proc.pid, proc.comm, err)
			}
			// Must only have called ps, NEVER kill.
			if len(mock.Calls()) != 1 || mock.Calls()[0].Name != "ps" {
				t.Errorf("pid %d: expected only ps call, got %+v", proc.pid, mock.Calls())
			}
		}
	})

	t.Run("nonexistent pid returns ErrNotFound", func(t *testing.T) {
		mock := execx.NewMockRunner()
		mock.Stub("ps", []string{"-ww", "-o", "pid=,user=,comm=", "-p", "43210"},
			execx.Result{ExitCode: 1, Stdout: "", Stderr: ""},
			&execx.ExecError{Name: "ps", ExitCode: 1, Err: errors.New("exit status 1")},
		)
		p := newTestProvider(mock, 502, 5000, "/Users/alice")
		_, err := p.Kill(context.Background(), model.KillOptions{PID: 43210})
		if !errors.Is(err, model.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})
}

func TestKill_SignalsAndDryRun(t *testing.T) {
	t.Run("default SIGTERM executes kill -TERM", func(t *testing.T) {
		mock := execx.NewMockRunner()
		mock.Stub("ps", []string{"-ww", "-o", "pid=,user=,comm=", "-p", "4242"}, execx.Result{
			Stdout: " 4242 alice /opt/homebrew/bin/node\n",
		}, nil)
		mock.Stub("kill", []string{"-TERM", "4242"}, execx.Result{ExitCode: 0}, nil)

		p := newTestProvider(mock, 502, 5000, "/Users/alice")
		res, err := p.Kill(context.Background(), model.KillOptions{PID: 4242})
		if err != nil {
			t.Fatalf("Kill failed: %v", err)
		}
		if !res.Succeeded || res.DryRun || res.Action != "kill" || res.Target != "4242" {
			t.Errorf("unexpected ActionResult: %+v", res)
		}
		if !slices.Equal(res.CommandLine, []string{"kill", "-TERM", "4242"}) {
			t.Errorf("unexpected CommandLine: %v", res.CommandLine)
		}
		calls := mock.Calls()
		if len(calls) != 2 || calls[1].Name != "kill" || !slices.Equal(calls[1].Args, []string{"-TERM", "4242"}) {
			t.Errorf("expected kill -TERM 4242 call, got %+v", calls)
		}
	})

	t.Run("SIGKILL without ForceKill returns ErrConfirmationRequired", func(t *testing.T) {
		mock := execx.NewMockRunner()
		mock.Stub("ps", []string{"-ww", "-o", "pid=,user=,comm=", "-p", "4242"}, execx.Result{
			Stdout: " 4242 alice /opt/homebrew/bin/node\n",
		}, nil)

		p := newTestProvider(mock, 502, 5000, "/Users/alice")
		_, err := p.Kill(context.Background(), model.KillOptions{
			PID:       4242,
			Signal:    model.SignalKill,
			ForceKill: false,
		})
		if !errors.Is(err, model.ErrConfirmationRequired) {
			t.Fatalf("expected ErrConfirmationRequired, got %v", err)
		}
		if len(mock.Calls()) != 1 {
			t.Errorf("expected no kill call, got %+v", mock.Calls())
		}
	})

	t.Run("ForceKill executes kill -KILL", func(t *testing.T) {
		mock := execx.NewMockRunner()
		mock.Stub("ps", []string{"-ww", "-o", "pid=,user=,comm=", "-p", "4242"}, execx.Result{
			Stdout: " 4242 alice /opt/homebrew/bin/node\n",
		}, nil)
		mock.Stub("kill", []string{"-KILL", "4242"}, execx.Result{ExitCode: 0}, nil)

		p := newTestProvider(mock, 502, 5000, "/Users/alice")
		res, err := p.Kill(context.Background(), model.KillOptions{
			PID:       4242,
			ForceKill: true,
		})
		if err != nil {
			t.Fatalf("Kill with ForceKill failed: %v", err)
		}
		if !res.Succeeded || !slices.Equal(res.CommandLine, []string{"kill", "-KILL", "4242"}) {
			t.Errorf("unexpected ActionResult: %+v", res)
		}
		calls := mock.Calls()
		if len(calls) != 2 || calls[1].Name != "kill" || !slices.Equal(calls[1].Args, []string{"-KILL", "4242"}) {
			t.Errorf("expected kill -KILL 4242 call, got %+v", calls)
		}
	})

	t.Run("dry-run previews without calling kill", func(t *testing.T) {
		mock := execx.NewMockRunner()
		mock.Stub("ps", []string{"-ww", "-o", "pid=,user=,comm=", "-p", "4242"}, execx.Result{
			Stdout: " 4242 alice /opt/homebrew/bin/node\n",
		}, nil)

		p := newTestProvider(mock, 502, 5000, "/Users/alice")
		res, err := p.Kill(context.Background(), model.KillOptions{
			PID:    4242,
			DryRun: true,
		})
		if err != nil {
			t.Fatalf("dry-run Kill failed: %v", err)
		}
		if !res.DryRun || !res.Succeeded || !slices.Equal(res.CommandLine, []string{"kill", "-TERM", "4242"}) {
			t.Errorf("unexpected dry-run ActionResult: %+v", res)
		}
		if len(mock.Calls()) != 1 || mock.Calls()[0].Name != "ps" {
			t.Errorf("dry-run must NOT call kill, got calls: %+v", mock.Calls())
		}
	})

	t.Run("kill permission denied maps to ErrPermissionDenied", func(t *testing.T) {
		mock := execx.NewMockRunner()
		mock.Stub("ps", []string{"-ww", "-o", "pid=,user=,comm=", "-p", "4242"}, execx.Result{
			Stdout: " 4242 root /opt/homebrew/bin/nginx\n",
		}, nil)
		mock.Stub("kill", []string{"-TERM", "4242"},
			execx.Result{ExitCode: 1, Stderr: "kill: 4242: Operation not permitted\n"},
			&execx.ExecError{Name: "kill", ExitCode: 1, Stderr: "kill: 4242: Operation not permitted", Err: errors.New("exit status 1")},
		)

		p := newTestProvider(mock, 502, 5000, "/Users/alice")
		res, err := p.Kill(context.Background(), model.KillOptions{PID: 4242})
		if !errors.Is(err, model.ErrPermissionDenied) {
			t.Fatalf("expected ErrPermissionDenied, got %v", err)
		}
		if res.Succeeded {
			t.Errorf("expected Succeeded=false on error")
		}
	})

	t.Run("kill no such process maps to ErrNotFound", func(t *testing.T) {
		mock := execx.NewMockRunner()
		mock.Stub("ps", []string{"-ww", "-o", "pid=,user=,comm=", "-p", "4242"}, execx.Result{
			Stdout: " 4242 alice /opt/homebrew/bin/node\n",
		}, nil)
		mock.Stub("kill", []string{"-TERM", "4242"},
			execx.Result{ExitCode: 1, Stderr: "kill: 4242: No such process\n"},
			&execx.ExecError{Name: "kill", ExitCode: 1, Stderr: "kill: 4242: No such process", Err: errors.New("exit status 1")},
		)

		p := newTestProvider(mock, 502, 5000, "/Users/alice")
		_, err := p.Kill(context.Background(), model.KillOptions{PID: 4242})
		if !errors.Is(err, model.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})
}

func TestParseLsofListen_TCPAndUDP(t *testing.T) {
	raw := strings.Join([]string{
		"p500",
		"cdnsmasq",
		"u0",
		"Lroot",
		"f4",
		"PTCP",
		"n127.0.0.1:53",
		"TST=LISTEN",
		"f5",
		"PUDP",
		"n127.0.0.1:53", // same port as TCP -> kept because protocol differs
		"f6",
		"PUDP",
		"n127.0.0.1:53", // duplicate UDP socket -> deduplicated
		"f7",
		"PUDP",
		"n*:*", // unbound UDP -> skipped
		"f8",
		"PUDP",
		"n198.18.0.1:52132->198.18.1.47:443", // connected UDP -> skipped
		"p700",
		"cmDNSResponder",
		"u65",
		"L_mdnsresponder",
		"f10",
		"PUDP",
		"n*:5353",
		"f11",
		"PUDP",
		"n[::]:5353",
		"p800",
		"cnode",
		"u502",
		"Lalice",
		"f20",
		"PTCP",
		"n127.0.0.1:3000",
		"TST=ESTABLISHED", // non-LISTEN TCP -> skipped
	}, "\n")

	sockets := parseLsofListen(raw)
	if len(sockets) != 4 {
		t.Fatalf("expected 4 sockets (1 TCP + 3 UDP), got %d: %+v", len(sockets), sockets)
	}
	if sockets[0].Protocol != "tcp" || sockets[0].Port != 53 {
		t.Errorf("sockets[0] = %+v, want tcp:53", sockets[0])
	}
	if sockets[1].Protocol != "udp" || sockets[1].Port != 53 {
		t.Errorf("sockets[1] = %+v, want udp:53", sockets[1])
	}
	if sockets[2].Protocol != "udp" || sockets[2].Address != "*" || sockets[2].Port != 5353 {
		t.Errorf("sockets[2] = %+v, want udp *:5353", sockets[2])
	}
	if sockets[3].Protocol != "udp" || sockets[3].Address != "::" || sockets[3].Port != 5353 {
		t.Errorf("sockets[3] = %+v, want udp [::]:5353", sockets[3])
	}
}

func TestList_TCPAndUDPProtocolsAndJSON(t *testing.T) {
	mock := execx.NewMockRunner()
	mock.Stub("lsof", []string{"-nP", "-iTCP", "-sTCP:LISTEN", "-iUDP", "-F", "pcuLnPT"}, execx.Result{
		Stdout: strings.Join([]string{
			"p1001",
			"cdnsmasq",
			"Lalice",
			"f4",
			"PUDP",
			"n127.0.0.1:5353",
			"f5",
			"PTCP",
			"n127.0.0.1:5353",
			"TST=LISTEN",
		}, "\n"),
	}, nil)
	mock.Stub("ps", []string{"-ww", "-o", "pid=,ppid=,user=,etime=,args=", "-p", "1001"}, execx.Result{
		Stdout: "1001 1 alice 00:10 /opt/homebrew/sbin/dnsmasq\n",
	}, nil)
	mock.Stub("lsof", []string{"-a", "-d", "cwd", "-F", "pn", "-p", "1001"}, execx.Result{Stdout: ""}, nil)

	p := newTestProvider(mock, 502, 9999, "/Users/alice")
	snap, err := p.List(context.Background())
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	if len(snap.Entries) != 2 {
		t.Fatalf("expected 2 entries (TCP + UDP on 5353), got %d: %+v", len(snap.Entries), snap.Entries)
	}
	if snap.Entries[0].Protocol != "tcp" || snap.Entries[1].Protocol != "udp" {
		t.Fatalf("expected sorted tcp then udp, got %q and %q", snap.Entries[0].Protocol, snap.Entries[1].Protocol)
	}
	rawJSON, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if !strings.Contains(string(rawJSON), `"protocol":"tcp"`) || !strings.Contains(string(rawJSON), `"protocol":"udp"`) {
		t.Fatalf("JSON missing tcp/udp protocol fields: %s", string(rawJSON))
	}
}
