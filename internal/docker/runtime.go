package docker

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/penghao/macops/internal/execx"
)

// Known container runtime identifiers returned in model.DockerSnapshot.Runtime.
const (
	RuntimeOrbStack       = "orbstack"
	RuntimeColima         = "colima"
	RuntimeDockerDesktop  = "docker-desktop"
	RuntimeRancherDesktop = "rancher-desktop"
	RuntimeDocker         = "docker"
	RuntimeNone           = "none"
)

const defaultDockerSock = "/var/run/docker.sock"

// detectRuntime classifies the active local container runtime using:
//  1. DOCKER_HOST environment variable
//  2. `docker context show` output (when docker CLI is available)
//  3. Local runtime socket hints (~/.orbstack, ~/.colima, ~/.rd, ~/.docker, /var/run/docker.sock)
//
// Returns RuntimeNone when no runtime hints are found.
func (p *Provider) detectRuntime(ctx context.Context, dockerInstalled bool) string {
	// 1. DOCKER_HOST takes highest precedence in the Docker CLI.
	if host := strings.TrimSpace(p.envLookup("DOCKER_HOST")); host != "" {
		if rt := classifyHint(host); rt != "" {
			return rt
		}
		if sockPath, ok := strings.CutPrefix(host, "unix://"); ok {
			if rt := p.classifySocketTarget(sockPath); rt != "" {
				return rt
			}
		}
		return RuntimeDocker
	}

	// 2. Active Docker context (best-effort; errors are non-fatal).
	if dockerInstalled {
		res, err := p.runner.Run(ctx, execx.Command{
			Name: "docker",
			Args: []string{"context", "show"},
		})
		if err == nil {
			ctxName := strings.TrimSpace(res.Stdout)
			if ctxName != "" {
				if rt := classifyHint(ctxName); rt != "" {
					return rt
				}
				if !strings.EqualFold(ctxName, "default") {
					return RuntimeDocker
				}
			}
		}
	}

	// 3. Socket hints on the local machine.
	// If /var/run/docker.sock is a symlink to a specific runtime socket, trust it first.
	if p.pathExists(defaultDockerSock) {
		if rt := p.classifySocketTarget(defaultDockerSock); rt != "" {
			return rt
		}
	}

	if home, err := p.homeDir(); err == nil && strings.TrimSpace(home) != "" {
		socketHints := []struct {
			path    string
			runtime string
		}{
			{filepath.Join(home, ".orbstack", "run", "docker.sock"), RuntimeOrbStack},
			{filepath.Join(home, ".colima", "default", "docker.sock"), RuntimeColima},
			{filepath.Join(home, ".rd", "docker.sock"), RuntimeRancherDesktop},
			{filepath.Join(home, ".docker", "run", "docker.sock"), RuntimeDockerDesktop},
		}
		for _, hint := range socketHints {
			if p.pathExists(hint.path) {
				return hint.runtime
			}
		}
	}

	if p.pathExists(defaultDockerSock) {
		return RuntimeDocker
	}

	return RuntimeNone
}

func (p *Provider) classifySocketTarget(path string) string {
	if p.evalSymlinks == nil {
		return ""
	}
	resolved, err := p.evalSymlinks(path)
	if err != nil || strings.TrimSpace(resolved) == "" {
		return ""
	}
	return classifyHint(resolved)
}

// classifyHint maps a context name, DOCKER_HOST value, or socket path to a known runtime.
func classifyHint(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	switch {
	case strings.Contains(s, "orbstack"):
		return RuntimeOrbStack
	case strings.Contains(s, "colima"):
		return RuntimeColima
	case strings.Contains(s, "rancher") || strings.Contains(s, "/.rd/") || strings.HasPrefix(s, ".rd/"):
		return RuntimeRancherDesktop
	case strings.Contains(s, "desktop") || strings.Contains(s, ".docker/run/docker.sock"):
		return RuntimeDockerDesktop
	default:
		return ""
	}
}
