package execx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

const (
	// DefaultTimeout is applied whenever a Command does not specify a positive Timeout.
	DefaultTimeout = 5 * time.Second

	// DefaultMaxOutputBytes caps stdout and stderr individually to protect memory.
	DefaultMaxOutputBytes = 4 << 20 // 4 MiB

	defaultWaitDelay = 500 * time.Millisecond
)

var (
	// ErrEmptyCommand is returned when Command.Name is empty.
	ErrEmptyCommand = errors.New("execx: empty command name")
	// ErrCommandNotFound is returned when the requested binary cannot be located.
	ErrCommandNotFound = errors.New("execx: command not found")
	// ErrTimeout is returned when a command exceeds its timeout deadline.
	ErrTimeout = errors.New("execx: command timed out")
	// ErrCanceled is returned when the caller's context is canceled.
	ErrCanceled = errors.New("execx: command canceled")
)

// Command describes an external process invocation using explicit arguments (no shell).
type Command struct {
	Name    string
	Args    []string
	Dir     string
	Env     []string
	Timeout time.Duration
	Stdin   []byte
}

// Result holds captured output and timing from a completed command.
type Result struct {
	Stdout    string
	Stderr    string
	ExitCode  int
	Duration  time.Duration
	Truncated bool
}

// ExecError wraps a failed command execution with structured metadata.
type ExecError struct {
	Name     string
	ExitCode int
	Stderr   string
	Err      error
}

func (e *ExecError) Error() string {
	msg := strings.TrimSpace(e.Stderr)
	if len(msg) > 256 {
		msg = msg[:256] + "..."
	}
	if msg != "" {
		return fmt.Sprintf("command %q failed (exit=%d): %v: %s", e.Name, e.ExitCode, e.Err, msg)
	}
	return fmt.Sprintf("command %q failed (exit=%d): %v", e.Name, e.ExitCode, e.Err)
}

func (e *ExecError) Unwrap() error {
	return e.Err
}

// Runner executes external commands with enforced timeouts and supports mocking in tests.
type Runner interface {
	Run(ctx context.Context, cmd Command) (Result, error)
	LookPath(file string) (string, error)
}

// OSRunner is the production Runner backed by os/exec with process-group cleanup.
type OSRunner struct {
	DefaultTimeout time.Duration
	MaxOutputBytes int
}

// NewOSRunner creates an OSRunner with the provided default timeout (falls back to DefaultTimeout).
func NewOSRunner(defaultTimeout time.Duration) *OSRunner {
	if defaultTimeout <= 0 {
		defaultTimeout = DefaultTimeout
	}
	return &OSRunner{
		DefaultTimeout: defaultTimeout,
		MaxOutputBytes: DefaultMaxOutputBytes,
	}
}

// LookPath resolves a binary on PATH, returning ErrCommandNotFound when missing.
func (r *OSRunner) LookPath(file string) (string, error) {
	if strings.TrimSpace(file) == "" {
		return "", ErrEmptyCommand
	}
	path, err := exec.LookPath(file)
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("%w: %s", ErrCommandNotFound, file)
		}
		return "", err
	}
	return path, nil
}

// Run executes cmd with a guaranteed finite timeout and kills the entire process group on cancellation.
func (r *OSRunner) Run(ctx context.Context, cmd Command) (Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(cmd.Name) == "" {
		return Result{ExitCode: -1}, ErrEmptyCommand
	}

	maxBytes := r.MaxOutputBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxOutputBytes
	}

	var (
		runCtx context.Context
		cancel context.CancelFunc
	)
	if cmd.Timeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, cmd.Timeout)
	} else if _, hasDeadline := ctx.Deadline(); hasDeadline {
		runCtx, cancel = context.WithCancel(ctx)
	} else {
		timeout := r.DefaultTimeout
		if timeout <= 0 {
			timeout = DefaultTimeout
		}
		runCtx, cancel = context.WithTimeout(ctx, timeout)
	}
	defer cancel()

	ec := exec.CommandContext(runCtx, cmd.Name, cmd.Args...)
	ec.Dir = cmd.Dir
	if len(cmd.Env) > 0 {
		ec.Env = append(os.Environ(), cmd.Env...)
	}
	if len(cmd.Stdin) > 0 {
		ec.Stdin = bytes.NewReader(cmd.Stdin)
	}

	// Isolate the child in its own process group so timeouts terminate any child processes cleanly.
	ec.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	ec.Cancel = func() error {
		if ec.Process == nil || ec.Process.Pid <= 0 {
			return os.ErrProcessDone
		}
		err := syscall.Kill(-ec.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	ec.WaitDelay = defaultWaitDelay

	stdoutBuf := newLimitedBuffer(maxBytes)
	stderrBuf := newLimitedBuffer(maxBytes)
	ec.Stdout = stdoutBuf
	ec.Stderr = stderrBuf

	start := time.Now()
	err := ec.Run()
	elapsed := time.Since(start)

	res := Result{
		Stdout:    stdoutBuf.String(),
		Stderr:    stderrBuf.String(),
		ExitCode:  0,
		Duration:  elapsed,
		Truncated: stdoutBuf.truncated || stderrBuf.truncated,
	}

	if err == nil {
		return res, nil
	}

	if errors.Is(err, exec.ErrNotFound) || (ec.Process == nil && cmd.Dir == "" && errors.Is(err, os.ErrNotExist)) {
		res.ExitCode = -1
		return res, &ExecError{
			Name:     cmd.Name,
			ExitCode: -1,
			Stderr:   res.Stderr,
			Err:      ErrCommandNotFound,
		}
	}

	if errors.Is(ctx.Err(), context.Canceled) {
		res.ExitCode = -1
		return res, &ExecError{
			Name:     cmd.Name,
			ExitCode: -1,
			Stderr:   res.Stderr,
			Err:      ErrCanceled,
		}
	}

	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		res.ExitCode = -1
		return res, &ExecError{
			Name:     cmd.Name,
			ExitCode: -1,
			Stderr:   res.Stderr,
			Err:      ErrTimeout,
		}
	}

	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		res.ExitCode = exitErr.ExitCode()
		return res, &ExecError{
			Name:     cmd.Name,
			ExitCode: res.ExitCode,
			Stderr:   res.Stderr,
			Err:      err,
		}
	}

	res.ExitCode = -1
	return res, &ExecError{
		Name:     cmd.Name,
		ExitCode: -1,
		Stderr:   res.Stderr,
		Err:      err,
	}
}

type limitedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func newLimitedBuffer(limit int) *limitedBuffer {
	return &limitedBuffer{limit: limit}
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.limit <= 0 {
		return b.buf.Write(p)
	}
	remaining := b.limit - b.buf.Len()
	if remaining <= 0 {
		b.truncated = true
		return len(p), nil
	}
	if len(p) > remaining {
		_, _ = b.buf.Write(p[:remaining])
		b.truncated = true
		return len(p), nil
	}
	return b.buf.Write(p)
}

func (b *limitedBuffer) String() string {
	return b.buf.String()
}
