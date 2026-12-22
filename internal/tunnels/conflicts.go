package tunnels

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/penghao/macops/internal/model"
)

type tcpListener struct {
	PID         int
	ProcessName string
	Address     string
	Port        int
}

// parseLSOFListeners parses `lsof -nP -iTCP -sTCP:LISTEN -F pcn` output.
// Note that lsof always emits `f<fd>` records before `n<name>` even when only `-F pcn` is requested.
func parseLSOFListeners(out string) map[int][]tcpListener {
	listeners := make(map[int][]tcpListener)
	seen := make(map[string]struct{})

	var curPID int
	var curComm string

	for _, rawLine := range strings.Split(out, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if len(line) < 2 {
			continue
		}
		tag := line[0]
		val := line[1:]

		switch tag {
		case 'p':
			pid, err := strconv.Atoi(strings.TrimSpace(val))
			if err == nil && pid > 0 {
				curPID = pid
				curComm = ""
			} else {
				curPID = 0
				curComm = ""
			}
		case 'c':
			curComm = strings.TrimSpace(val)
		case 'n':
			if curPID <= 0 {
				continue
			}
			addr, port, ok := parseLSOFNameEndpoint(val)
			if !ok {
				continue
			}
			dedupKey := fmt.Sprintf("%d:%d", port, curPID)
			if _, exists := seen[dedupKey]; exists {
				continue
			}
			seen[dedupKey] = struct{}{}
			listeners[port] = append(listeners[port], tcpListener{
				PID:         curPID,
				ProcessName: curComm,
				Address:     addr,
				Port:        port,
			})
		}
	}

	return listeners
}

// parseLSOFNameEndpoint extracts host and TCP port from an lsof `n` field like
// "*:8080", "127.0.0.1:5432", "[::1]:8080", or "[::]:8080".
func parseLSOFNameEndpoint(raw string) (string, int, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", 0, false
	}
	// Strip any trailing " (LISTEN)" suffix if present.
	if idx := strings.Index(trimmed, " "); idx > 0 {
		trimmed = trimmed[:idx]
	}
	// If there is a connection arrow (should not happen for LISTEN), take local side.
	if idx := strings.Index(trimmed, "->"); idx > 0 {
		trimmed = trimmed[:idx]
	}

	host, portStr, err := net.SplitHostPort(trimmed)
	if err != nil {
		// Fallback: split on last colon (handles weird lsof forms).
		lastColon := strings.LastIndex(trimmed, ":")
		if lastColon < 0 || lastColon+1 >= len(trimmed) {
			return "", 0, false
		}
		host = trimmed[:lastColon]
		portStr = trimmed[lastColon+1:]
	}

	port, err := strconv.Atoi(portStr)
	if err != nil || model.ValidatePort(port) != nil {
		return "", 0, false
	}
	return host, port, true
}

// detectPortConflicts checks local (-L) and dynamic (-D) forward bind ports across active tunnels
// and configured SSH hosts against currently listening TCP sockets.
func detectPortConflicts(
	configs []model.SSHHostConfig,
	active []model.ActiveTunnel,
	listeners map[int][]tcpListener,
) []model.PortConflict {
	if len(listeners) == 0 {
		return []model.PortConflict{}
	}

	// Track active SSH tunnel PIDs by alias so a running tunnel is not reported as conflicting with its own config.
	activeAliasPIDs := make(map[string]map[int]struct{})
	for _, t := range active {
		if t.HostAlias == "" {
			continue
		}
		if activeAliasPIDs[t.HostAlias] == nil {
			activeAliasPIDs[t.HostAlias] = make(map[int]struct{})
		}
		activeAliasPIDs[t.HostAlias][t.PID] = struct{}{}
	}

	conflicts := make([]model.PortConflict, 0)
	seen := make(map[string]struct{})
	addConflict := func(c model.PortConflict) {
		key := fmt.Sprintf("%d:%s:%d", c.Port, c.TunnelAlias, c.PID)
		if _, exists := seen[key]; exists {
			return
		}
		seen[key] = struct{}{}
		conflicts = append(conflicts, c)
	}

	// 1. Check active tunnels: any other PID listening on a local/dynamic bind port is a conflict.
	for _, t := range active {
		for _, fwd := range t.Forwards {
			if !isLocalBindForward(fwd.Type) {
				continue
			}
			for _, l := range listeners[fwd.BindPort] {
				if l.PID == t.PID {
					continue
				}
				addConflict(model.PortConflict{
					Port:        fwd.BindPort,
					TunnelAlias: t.HostAlias,
					PID:         l.PID,
					ProcessName: l.ProcessName,
					Reason:      fmt.Sprintf("local port %d is bound by %s (pid %d)", fwd.BindPort, l.ProcessName, l.PID),
				})
			}
		}
	}

	// 2. Check configured hosts: any listener not belonging to an active tunnel for this same alias is a conflict.
	for _, cfg := range configs {
		ownPIDs := activeAliasPIDs[cfg.Alias]
		for _, fwd := range cfg.Forwards {
			if !isLocalBindForward(fwd.Type) {
				continue
			}
			for _, l := range listeners[fwd.BindPort] {
				if _, isOwn := ownPIDs[l.PID]; isOwn {
					continue
				}
				addConflict(model.PortConflict{
					Port:        fwd.BindPort,
					TunnelAlias: cfg.Alias,
					PID:         l.PID,
					ProcessName: l.ProcessName,
					Reason:      fmt.Sprintf("configured local port %d is already in use by %s (pid %d)", fwd.BindPort, l.ProcessName, l.PID),
				})
			}
		}
	}

	return conflicts
}

func isLocalBindForward(t model.ForwardType) bool {
	return t == model.ForwardLocal || t == model.ForwardDynamic
}
