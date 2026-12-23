package execx

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestOSRunnerSuccessAndExitCode(t *testing.T) {
	r := NewOSRunner(2 * time.Second)

	res, err := r.Run(context.Background(), Command{
		Name: "/bin/echo",
		Args: []string{"hello", "macops"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := strings.TrimSpace(res.Stdout); got != "hello macops" {
		t.Fatalf("stdout = %q, want %q", got, "hello macops")
	}
	if res.ExitCode != 0 {
		t.Fatalf("exit code = %d, want 0", res.ExitCode)
	}

	// Non-zero exit code should populate Result and return *ExecError.
	res, err = r.Run(context.Background(), Command{
		Name: "/usr/bin/false",
	})
	if err == nil {
		t.Fatal("expected error for false command, got nil")
	}
	var execErr *ExecError
	if !errors.As(err, &execErr) {
		t.Fatalf("expected *ExecError, got %T", err)
	}
	if res.ExitCode == 0 || execErr.ExitCode == 0 {
		t.Fatalf("expected non-zero exit code, got res=%d err=%d", res.ExitCode, execErr.ExitCode)
	}
}

func TestOSRunnerTimeoutEnforced(t *testing.T) {
	r := NewOSRunner(2 * time.Second)

	start := time.Now()
	_, err := r.Run(context.Background(), Command{
		Name:    "/bin/sleep",
		Args:    []string{"5"},
		Timeout: 120 * time.Millisecond,
	})
	elapsed := time.Since(start)

	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("expected ErrTimeout, got %v", err)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("timeout took too long: %v", elapsed)
	}
}

func TestOSRunnerHonorsLongerCallerDeadlineAndEnforcesDefaultWithoutDeadline(t *testing.T) {
	// DefaultTimeout is intentionally shorter than the command duration (200ms).
	r := NewOSRunner(80 * time.Millisecond)

	// 1. Caller context WITH a longer deadline (1s) must be honored when cmd.Timeout <= 0.
	ctxLong, cancelLong := context.WithTimeout(context.Background(), 1*time.Second)
	defer cancelLong()

	res, err := r.Run(ctxLong, Command{
		Name: "/bin/sleep",
		Args: []string{"0.2"},
	})
	if err != nil {
		t.Fatalf("expected longer caller deadline to succeed, got error: %v", err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("exit code = %d, want 0", res.ExitCode)
	}

	// 2. Caller context WITHOUT a deadline must still enforce r.DefaultTimeout (80ms).
	_, err = r.Run(context.Background(), Command{
		Name: "/bin/sleep",
		Args: []string{"1"},
	})
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("expected ErrTimeout when ctx has no deadline, got %v", err)
	}
}

func TestOSRunnerCanceledContext(t *testing.T) {
	r := NewOSRunner(2 * time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(80 * time.Millisecond)
		cancel()
	}()

	_, err := r.Run(ctx, Command{
		Name:    "/bin/sleep",
		Args:    []string{"5"},
		Timeout: 2 * time.Second,
	})
	if !errors.Is(err, ErrCanceled) {
		t.Fatalf("expected ErrCanceled, got %v", err)
	}
}

func TestOSRunnerCommandNotFoundAndEmpty(t *testing.T) {
	r := NewOSRunner(time.Second)

	if _, err := r.Run(context.Background(), Command{}); !errors.Is(err, ErrEmptyCommand) {
		t.Fatalf("expected ErrEmptyCommand, got %v", err)
	}
	if _, err := r.LookPath(""); !errors.Is(err, ErrEmptyCommand) {
		t.Fatalf("expected ErrEmptyCommand from LookPath, got %v", err)
	}
	if _, err := r.Run(context.Background(), Command{Name: "macops_definitely_nonexistent_bin_xyz"}); !errors.Is(err, ErrCommandNotFound) {
		t.Fatalf("expected ErrCommandNotFound, got %v", err)
	}
	if _, err := r.LookPath("macops_definitely_nonexistent_bin_xyz"); !errors.Is(err, ErrCommandNotFound) {
		t.Fatalf("expected ErrCommandNotFound from LookPath, got %v", err)
	}
	if _, err := r.Run(context.Background(), Command{Name: "/nonexistent/macops_missing_bin"}); !errors.Is(err, ErrCommandNotFound) {
		t.Fatalf("expected ErrCommandNotFound for missing absolute path, got %v", err)
	}
	if _, err := r.LookPath("/nonexistent/macops_missing_bin"); !errors.Is(err, ErrCommandNotFound) {
		t.Fatalf("expected ErrCommandNotFound from LookPath for missing absolute path, got %v", err)
	}
}

func TestOSRunnerOutputTruncation(t *testing.T) {
	r := NewOSRunner(2 * time.Second)
	r.MaxOutputBytes = 16

	res, err := r.Run(context.Background(), Command{
		Name: "/bin/echo",
		Args: []string{"0123456789abcdefghijklmnopqrstuvwxyz"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.Truncated {
		t.Fatal("expected Truncated=true")
	}
	if len(res.Stdout) != 16 {
		t.Fatalf("stdout len = %d, want 16", len(res.Stdout))
	}
}

func TestMockRunnerConcurrentAndPrecedence(t *testing.T) {
	m := NewMockRunner().
		StubPath("lsof", "/usr/sbin/lsof", nil).
		StubPrefix("lsof", []string{"-nP"}, Result{Stdout: "prefix"}, nil).
		Stub("lsof", []string{"-nP", "-iTCP"}, Result{Stdout: "exact"}, nil).
		Handle("ps", func(_ context.Context, cmd Command) (Result, error) {
			return Result{Stdout: strings.Join(cmd.Args, ",")}, nil
		})

	if p, err := m.LookPath("lsof"); err != nil || p != "/usr/sbin/lsof" {
		t.Fatalf("LookPath = (%q, %v)", p, err)
	}
	if _, err := m.LookPath("missing"); !errors.Is(err, ErrCommandNotFound) {
		t.Fatalf("expected ErrCommandNotFound, got %v", err)
	}

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := m.Run(context.Background(), Command{Name: "lsof", Args: []string{"-nP", "-iTCP"}})
			if err != nil || res.Stdout != "exact" {
				t.Errorf("exact match failed: res=%+v err=%v", res, err)
			}
			res, err = m.Run(context.Background(), Command{Name: "lsof", Args: []string{"-nP", "-a"}})
			if err != nil || res.Stdout != "prefix" {
				t.Errorf("prefix match failed: res=%+v err=%v", res, err)
			}
			res, err = m.Run(context.Background(), Command{Name: "ps", Args: []string{"-p", "123"}})
			if err != nil || res.Stdout != "-p,123" {
				t.Errorf("handler failed: res=%+v err=%v", res, err)
			}
		}()
	}
	wg.Wait()

	if got := len(m.Calls()); got != 24 {
		t.Fatalf("calls count = %d, want 24", got)
	}
}

func TestOSRunnerStreamLinesAndCancel(t *testing.T) {
	r := NewOSRunner(2 * time.Second)

	t.Run("streams merged stdout and stderr lines", func(t *testing.T) {
		var lines []string
		err := r.Stream(context.Background(), Command{
			Name: "/bin/sh",
			Args: []string{"-c", "echo alpha; echo beta >&2; echo gamma"},
		}, func(line string) {
			lines = append(lines, line)
		})
		if err != nil {
			t.Fatalf("Stream failed: %v", err)
		}
		if len(lines) != 3 {
			t.Fatalf("expected 3 streamed lines, got %d: %v", len(lines), lines)
		}
		joined := strings.Join(lines, ",")
		for _, want := range []string{"alpha", "beta", "gamma"} {
			if !strings.Contains(joined, want) {
				t.Fatalf("missing line %q in %v", want, lines)
			}
		}
	})

	t.Run("canceling context terminates process group promptly", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		ready := make(chan struct{})
		var once sync.Once
		start := time.Now()
		err := r.Stream(ctx, Command{
			Name: "/bin/sh",
			Args: []string{"-c", "echo ready; sleep 30"},
		}, func(line string) {
			if line == "ready" {
				once.Do(func() {
					close(ready)
					cancel()
				})
			}
		})
		elapsed := time.Since(start)

		select {
		case <-ready:
		default:
			t.Fatal("expected ready line before cancellation")
		}
		if !errors.Is(err, ErrCanceled) {
			t.Fatalf("expected ErrCanceled, got %v", err)
		}
		if elapsed > 2*time.Second {
			t.Fatalf("Stream cancel took too long: %v", elapsed)
		}
	})

	t.Run("empty and nonexistent commands", func(t *testing.T) {
		if err := r.Stream(context.Background(), Command{}, nil); !errors.Is(err, ErrEmptyCommand) {
			t.Fatalf("expected ErrEmptyCommand, got %v", err)
		}
		if err := r.Stream(context.Background(), Command{Name: "macops_missing_stream_bin_xyz"}, nil); !errors.Is(err, ErrCommandNotFound) {
			t.Fatalf("expected ErrCommandNotFound, got %v", err)
		}
	})
}

func TestMockRunnerStream(t *testing.T) {
	m := NewMockRunner().
		Stub("docker", []string{"logs", "-f", "--tail", "10", "web"}, Result{Stdout: "a\nb\n", Stderr: "c\n"}, nil).
		HandleStream("custom", func(_ context.Context, _ Command, onLine func(string)) error {
			onLine("stream-1")
			onLine("stream-2")
			return nil
		})

	var fallbackLines []string
	if err := m.Stream(context.Background(), Command{Name: "docker", Args: []string{"logs", "-f", "--tail", "10", "web"}}, func(l string) {
		fallbackLines = append(fallbackLines, l)
	}); err != nil {
		t.Fatalf("fallback Stream error: %v", err)
	}
	if strings.Join(fallbackLines, ",") != "a,b,c" {
		t.Fatalf("fallbackLines = %v, want [a b c]", fallbackLines)
	}

	var customLines []string
	if err := m.Stream(context.Background(), Command{Name: "custom"}, func(l string) {
		customLines = append(customLines, l)
	}); err != nil {
		t.Fatalf("custom Stream error: %v", err)
	}
	if strings.Join(customLines, ",") != "stream-1,stream-2" {
		t.Fatalf("customLines = %v, want [stream-1 stream-2]", customLines)
	}
}
