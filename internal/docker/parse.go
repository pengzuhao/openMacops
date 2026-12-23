package docker

import (
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/penghao/macops/internal/model"
)

type dockerPSRow struct {
	ID        string `json:"ID"`
	Names     string `json:"Names"`
	Image     string `json:"Image"`
	State     string `json:"State"`
	Status    string `json:"Status"`
	Ports     string `json:"Ports"`
	Labels    string `json:"Labels"`
	CreatedAt string `json:"CreatedAt"`
}

// parseContainersNDJSON decodes NDJSON lines from `docker ps -a --no-trunc --format '{{json .}}'`.
// Malformed lines are reported as warnings without aborting the remaining rows.
func parseContainersNDJSON(raw string) ([]model.Container, []string) {
	containers := []model.Container{}
	var warnings []string

	lines := strings.Split(raw, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		var row dockerPSRow
		if err := json.Unmarshal([]byte(trimmed), &row); err != nil {
			warnings = append(warnings, fmt.Sprintf("docker ps line %d: %v", i+1, err))
			continue
		}
		name := strings.TrimPrefix(strings.TrimSpace(row.Names), "/")
		state := strings.ToLower(strings.TrimSpace(row.State))
		status := strings.TrimSpace(row.Status)
		if state == "" {
			state = inferContainerState(status)
		}
		containers = append(containers, model.Container{
			ID:             strings.TrimSpace(row.ID),
			Name:           name,
			Image:          strings.TrimSpace(row.Image),
			State:          state,
			Status:         status,
			ComposeProject: extractComposeProject(row.Labels),
			Ports:          parsePortMappings(row.Ports),
			CreatedAt:      strings.TrimSpace(row.CreatedAt),
		})
	}
	return containers, warnings
}

func inferContainerState(status string) string {
	lower := strings.ToLower(strings.TrimSpace(status))
	switch {
	case strings.HasPrefix(lower, "up "):
		if strings.Contains(lower, "(paused)") {
			return "paused"
		}
		return "running"
	case strings.HasPrefix(lower, "exited"):
		return "exited"
	case strings.HasPrefix(lower, "restarting"):
		return "restarting"
	case strings.HasPrefix(lower, "created"):
		return "created"
	case strings.HasPrefix(lower, "dead"):
		return "dead"
	default:
		return ""
	}
}

// extractComposeProject extracts the value of com.docker.compose.project from a Docker Labels string.
func extractComposeProject(labels string) string {
	if strings.TrimSpace(labels) == "" {
		return ""
	}
	for _, entry := range strings.Split(labels, ",") {
		k, v, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		if strings.TrimSpace(k) == "com.docker.compose.project" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// parsePortMappings parses Docker `Ports` strings such as:
//   - "0.0.0.0:5432->5432/tcp, :::5432->5432/tcp"
//   - "[::]:8080->80/tcp, 443/tcp"
//   - "127.0.0.1:8000-8002->8000-8002/tcp"
//   - "53/udp"
func parsePortMappings(raw string) []model.PortMapping {
	mappings := []model.PortMapping{}
	if strings.TrimSpace(raw) == "" {
		return mappings
	}
	for _, token := range strings.Split(raw, ",") {
		part := strings.TrimSpace(token)
		if part == "" {
			continue
		}
		pm, ok := parseSinglePortMapping(part)
		if ok {
			mappings = append(mappings, pm)
		}
	}
	return mappings
}

func parseSinglePortMapping(raw string) (model.PortMapping, bool) {
	pm := model.PortMapping{Raw: raw}

	containerPart := raw
	if hostPart, right, hasArrow := strings.Cut(raw, "->"); hasArrow {
		containerPart = strings.TrimSpace(right)
		hostIP, hostPort := splitHostAndPort(strings.TrimSpace(hostPart))
		pm.HostIP = hostIP
		pm.HostPort = hostPort
	}

	portSpec, proto, hasProto := strings.Cut(containerPart, "/")
	if hasProto && strings.TrimSpace(proto) != "" {
		pm.Protocol = strings.ToLower(strings.TrimSpace(proto))
	} else {
		pm.Protocol = "tcp"
	}

	cPort, ok := parseLeadingPort(portSpec)
	if !ok {
		return model.PortMapping{}, false
	}
	pm.ContainerPort = cPort
	return pm, true
}

func splitHostAndPort(hostPart string) (string, int) {
	if hostPart == "" {
		return "", 0
	}
	if host, portStr, err := net.SplitHostPort(hostPart); err == nil {
		p, _ := parseLeadingPort(portStr)
		return host, p
	}
	if idx := strings.LastIndex(hostPart, ":"); idx >= 0 {
		host := strings.Trim(hostPart[:idx], "[]")
		p, _ := parseLeadingPort(hostPart[idx+1:])
		return host, p
	}
	// Bare port without host IP (e.g. "8080->80/tcp").
	if p, ok := parseLeadingPort(hostPart); ok {
		return "", p
	}
	return hostPart, 0
}

// parseLeadingPort parses a single port ("5432") or the start of a port range ("8000-8002").
func parseLeadingPort(s string) (int, bool) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return 0, false
	}
	if start, _, isRange := strings.Cut(trimmed, "-"); isRange {
		trimmed = strings.TrimSpace(start)
	}
	n, err := strconv.Atoi(trimmed)
	if err != nil || n < 1 || n > 65535 {
		return 0, false
	}
	return n, true
}

type brewServiceJSONRow struct {
	Name    string `json:"name"`
	Status  string `json:"status"`
	Running bool   `json:"running"`
	User    string `json:"user"`
	File    string `json:"file"`
	PID     int    `json:"pid"`
}

// parseBrewServicesJSON parses the JSON array from `brew services info --all --json`.
func parseBrewServicesJSON(raw string) ([]model.BrewService, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return []model.BrewService{}, nil
	}
	var rows []brewServiceJSONRow
	if err := json.Unmarshal([]byte(trimmed), &rows); err != nil {
		return nil, fmt.Errorf("parse brew services json: %w", err)
	}
	services := make([]model.BrewService, 0, len(rows))
	for _, r := range rows {
		name := strings.TrimSpace(r.Name)
		if name == "" {
			continue
		}
		status := strings.ToLower(strings.TrimSpace(r.Status))
		if status == "" {
			if r.Running {
				status = "started"
			} else {
				status = "stopped"
			}
		}
		pid := r.PID
		if pid < 0 {
			pid = 0
		}
		services = append(services, model.BrewService{
			Name:   name,
			Status: status,
			User:   strings.TrimSpace(r.User),
			File:   strings.TrimSpace(r.File),
			PID:    pid,
		})
	}
	return services, nil
}

// parseBrewServicesTable parses tabular output from `brew services list` as a fallback
// for older Homebrew versions without `brew services info --all --json`.
func parseBrewServicesTable(raw string) []model.BrewService {
	services := []model.BrewService{}
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) < 2 {
			continue
		}
		if strings.EqualFold(fields[0], "Name") && strings.EqualFold(fields[1], "Status") {
			continue
		}

		name := fields[0]
		status := strings.ToLower(fields[1])
		rest := fields[2:]

		// Handle `error <exit_code>` format (e.g. "nginx error  256 root ~/Library/...").
		if status == "error" && len(rest) > 0 && isDigits(rest[0]) {
			rest = rest[1:]
		}

		var user, file string
		switch len(rest) {
		case 0:
		case 1:
			if looksLikePath(rest[0]) {
				file = rest[0]
			} else {
				user = rest[0]
			}
		default:
			user = rest[0]
			file = strings.Join(rest[1:], " ")
		}

		services = append(services, model.BrewService{
			Name:   name,
			Status: status,
			User:   user,
			File:   file,
		})
	}
	return services
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func looksLikePath(s string) bool {
	return strings.HasPrefix(s, "/") || strings.HasPrefix(s, "~")
}

type launchctlEntry struct {
	PID      int
	ExitCode int
	Label    string
}

// parseBrewPlistServiceName extracts the Homebrew service name from a plist filename
// such as "homebrew.mxcl.redis.plist" or "homebrew.cask.syncthing.plist".
func parseBrewPlistServiceName(filename string) (string, bool) {
	base := strings.TrimSpace(filename)
	if !strings.HasSuffix(base, ".plist") {
		return "", false
	}
	label := strings.TrimSuffix(base, ".plist")
	return parseBrewLabelServiceName(label)
}

func parseBrewLabelServiceName(label string) (string, bool) {
	for _, prefix := range []string{"homebrew.mxcl.", "homebrew.cask.", "sh.brew."} {
		if strings.HasPrefix(label, prefix) {
			name := strings.TrimPrefix(label, prefix)
			if name != "" {
				return name, true
			}
		}
	}
	return "", false
}

// parseLaunchctlList parses `launchctl list` tabular output and returns only Homebrew service entries
// keyed by Homebrew service name (e.g. "redis", "postgresql@16").
func parseLaunchctlList(raw string) map[string]launchctlEntry {
	out := make(map[string]launchctlEntry)
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) < 3 {
			continue
		}
		if strings.EqualFold(fields[0], "PID") && strings.EqualFold(fields[2], "Label") {
			continue
		}
		label := fields[2]
		svcName, ok := parseBrewLabelServiceName(label)
		if !ok {
			continue
		}
		pid := 0
		if fields[0] != "-" {
			if parsed, err := strconv.Atoi(fields[0]); err == nil && parsed > 0 {
				pid = parsed
			}
		}
		exitCode := 0
		if fields[1] != "-" {
			if parsed, err := strconv.Atoi(fields[1]); err == nil {
				exitCode = parsed
			}
		}
		out[svcName] = launchctlEntry{
			PID:      pid,
			ExitCode: exitCode,
			Label:    label,
		}
	}
	return out
}

type launchctlPrintInfo struct {
	State        string
	PID          int
	LastExitCode int
	HasLastExit  bool
}

// parseLaunchctlPrint extracts top-level state, pid, and last exit code fields
// from `launchctl print system/<label>` output, ignoring nested blocks such as
// `environment = { ... }` or `arguments = { ... }`.
func parseLaunchctlPrint(raw string) launchctlPrintInfo {
	var info launchctlPrintInfo
	depth := 0
	for _, rawLine := range strings.Split(raw, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if depth == 1 && !strings.HasSuffix(line, "{") && line != "}" {
			if k, v, ok := strings.Cut(line, "="); ok {
				key := strings.ToLower(strings.TrimSpace(k))
				val := strings.TrimSpace(v)
				switch key {
				case "state":
					info.State = strings.ToLower(val)
				case "pid":
					if pid, err := strconv.Atoi(val); err == nil && pid > 0 {
						info.PID = pid
					}
				case "last exit code":
					if code, err := strconv.Atoi(val); err == nil {
						info.LastExitCode = code
						info.HasLastExit = true
					}
				}
			}
		}
		depth += strings.Count(line, "{")
		depth -= strings.Count(line, "}")
		if depth < 0 {
			depth = 0
		}
	}
	return info
}
