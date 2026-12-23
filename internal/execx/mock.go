package execx

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
)

type stubEntry struct {
	name   string
	args   []string
	prefix bool
	res    Result
	err    error
}

type pathEntry struct {
	resolved string
	err      error
}

// MockRunner is a thread-safe test double for Runner and StreamRunner.
type MockRunner struct {
	mu             sync.Mutex
	stubs          []stubEntry
	handlers       map[string]func(ctx context.Context, cmd Command) (Result, error)
	streamHandlers map[string]func(ctx context.Context, cmd Command, onLine func(line string)) error
	paths          map[string]pathEntry
	calls          []Command
}

// NewMockRunner creates an empty MockRunner.
func NewMockRunner() *MockRunner {
	return &MockRunner{
		handlers:       make(map[string]func(ctx context.Context, cmd Command) (Result, error)),
		streamHandlers: make(map[string]func(ctx context.Context, cmd Command, onLine func(line string)) error),
		paths:          make(map[string]pathEntry),
	}
}

// Stub registers an exact match on binary name and argument vector.
func (m *MockRunner) Stub(name string, args []string, res Result, err error) *MockRunner {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stubs = append(m.stubs, stubEntry{
		name:   name,
		args:   slices.Clone(args),
		prefix: false,
		res:    res,
		err:    err,
	})
	return m
}

// StubPrefix registers a match on binary name and leading argument prefix.
func (m *MockRunner) StubPrefix(name string, argsPrefix []string, res Result, err error) *MockRunner {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stubs = append(m.stubs, stubEntry{
		name:   name,
		args:   slices.Clone(argsPrefix),
		prefix: true,
		res:    res,
		err:    err,
	})
	return m
}

// Handle registers a dynamic callback for any invocation of binary name.
func (m *MockRunner) Handle(name string, fn func(ctx context.Context, cmd Command) (Result, error)) *MockRunner {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.handlers[name] = fn
	return m
}

// HandleStream registers a dynamic streaming callback for any Stream invocation of binary name.
func (m *MockRunner) HandleStream(name string, fn func(ctx context.Context, cmd Command, onLine func(line string)) error) *MockRunner {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.streamHandlers[name] = fn
	return m
}

// StubPath registers a mock LookPath result for file.
func (m *MockRunner) StubPath(file, resolved string, err error) *MockRunner {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.paths[file] = pathEntry{resolved: resolved, err: err}
	return m
}

// Calls returns a deep copy of all Commands recorded by Run.
func (m *MockRunner) Calls() []Command {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Command, len(m.calls))
	for i, c := range m.calls {
		out[i] = cloneCommand(c)
	}
	return out
}

// Reset clears recorded calls while preserving stubs and handlers.
func (m *MockRunner) Reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = nil
}

// LookPath returns the stubbed path or ErrCommandNotFound if unregistered.
func (m *MockRunner) LookPath(file string) (string, error) {
	if strings.TrimSpace(file) == "" {
		return "", ErrEmptyCommand
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if entry, ok := m.paths[file]; ok {
		return entry.resolved, entry.err
	}
	return "", fmt.Errorf("%w: %s", ErrCommandNotFound, file)
}

// Run records cmd and dispatches to the matching exact stub, longest prefix stub, or handler.
func (m *MockRunner) Run(ctx context.Context, cmd Command) (Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(cmd.Name) == "" {
		return Result{ExitCode: -1}, ErrEmptyCommand
	}
	if err := ctx.Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return Result{ExitCode: -1}, &ExecError{Name: cmd.Name, ExitCode: -1, Err: ErrTimeout}
		}
		return Result{ExitCode: -1}, &ExecError{Name: cmd.Name, ExitCode: -1, Err: ErrCanceled}
	}

	m.mu.Lock()
	m.calls = append(m.calls, cloneCommand(cmd))

	// 1. Exact stub match (most recent wins).
	for i := len(m.stubs) - 1; i >= 0; i-- {
		s := m.stubs[i]
		if !s.prefix && s.name == cmd.Name && slices.Equal(s.args, cmd.Args) {
			m.mu.Unlock()
			return s.res, s.err
		}
	}

	// 2. Prefix stub match (longest prefix wins; ties broken by most recent).
	bestIdx := -1
	bestLen := -1
	for i, s := range m.stubs {
		if s.prefix && s.name == cmd.Name && len(cmd.Args) >= len(s.args) && slices.Equal(s.args, cmd.Args[:len(s.args)]) {
			if len(s.args) >= bestLen {
				bestLen = len(s.args)
				bestIdx = i
			}
		}
	}
	if bestIdx >= 0 {
		s := m.stubs[bestIdx]
		m.mu.Unlock()
		return s.res, s.err
	}

	// 3. Dynamic handler.
	fn, ok := m.handlers[cmd.Name]
	m.mu.Unlock()
	if ok {
		return fn(ctx, cloneCommand(cmd))
	}

	return Result{ExitCode: -1}, &ExecError{
		Name:     cmd.Name,
		ExitCode: -1,
		Err:      fmt.Errorf("%w: unexpected mock command %s %v", ErrCommandNotFound, cmd.Name, cmd.Args),
	}
}

// Stream dispatches to a registered HandleStream callback or falls back to Run and emits output lines.
func (m *MockRunner) Stream(ctx context.Context, cmd Command, onLine func(line string)) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(cmd.Name) == "" {
		return ErrEmptyCommand
	}
	if err := ctx.Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return &ExecError{Name: cmd.Name, ExitCode: -1, Err: ErrTimeout}
		}
		return &ExecError{Name: cmd.Name, ExitCode: -1, Err: ErrCanceled}
	}

	m.mu.Lock()
	fn, ok := m.streamHandlers[cmd.Name]
	if ok {
		m.calls = append(m.calls, cloneCommand(cmd))
	}
	m.mu.Unlock()

	if ok {
		return fn(ctx, cloneCommand(cmd), onLine)
	}

	res, err := m.Run(ctx, cmd)
	if onLine != nil {
		combined := res.Stdout
		if res.Stderr != "" {
			if combined != "" && !strings.HasSuffix(combined, "\n") {
				combined += "\n"
			}
			combined += res.Stderr
		}
		trimmed := strings.TrimRight(combined, "\n")
		if trimmed != "" {
			for _, line := range strings.Split(trimmed, "\n") {
				onLine(strings.TrimSuffix(line, "\r"))
			}
		}
	}
	return err
}

func cloneCommand(c Command) Command {
	return Command{
		Name:    c.Name,
		Args:    slices.Clone(c.Args),
		Dir:     c.Dir,
		Env:     slices.Clone(c.Env),
		Timeout: c.Timeout,
		Stdin:   slices.Clone(c.Stdin),
	}
}

var (
	_ Runner       = (*OSRunner)(nil)
	_ Runner       = (*MockRunner)(nil)
	_ StreamRunner = (*OSRunner)(nil)
	_ StreamRunner = (*MockRunner)(nil)
)
