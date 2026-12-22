package model

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// Signal represents a supported termination signal for process management.
type Signal string

const (
	SignalTerm Signal = "SIGTERM"
	SignalKill Signal = "SIGKILL"
)

// IsValid reports whether s is a supported termination signal.
func (s Signal) IsValid() bool {
	return s == SignalTerm || s == SignalKill
}

// protectedProcessNames is the canonical denylist of critical macOS system processes.
// Stored lowercase for case-insensitive basename matching.
var protectedProcessNames = map[string]struct{}{
	"kernel_task":       {},
	"launchd":           {},
	"windowserver":      {},
	"loginwindow":       {},
	"syslogd":           {},
	"notifyd":           {},
	"configd":           {},
	"mdnsresponder":     {},
	"opendirectoryd":    {},
	"securityd":         {},
	"trustd":            {},
	"usereventagent":    {},
	"powerd":            {},
	"fseventsd":         {},
	"diskarbitrationd":  {},
	"coreaudiod":        {},
	"bluetoothd":        {},
	"airportd":          {},
	"systemuiserver":    {},
	"dock":              {},
	"finder":            {},
	"controlcenter":     {},
	"cfprefsd":          {},
	"distnoted":         {},
	"lsd":               {},
	"runningboardd":     {},
	"containermanagerd": {},
	"sshd":              {},
}

// IsProtectedProcessName reports whether a process name or path belongs to the protected system denylist.
func IsProtectedProcessName(name string) bool {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return false
	}
	base := strings.ToLower(filepath.Base(trimmed))
	_, protected := protectedProcessNames[base]
	return protected
}

// CheckKillSafety enforces mandatory guardrails before sending any signal to a PID.
// It refuses invalid PIDs, PID 1 (launchd), the current macops process, and protected system processes.
func CheckKillSafety(pid int, processName string, user string) error {
	if pid <= 0 {
		return fmt.Errorf("%w: pid must be > 0 (got %d)", ErrInvalidInput, pid)
	}
	if pid == 1 {
		return fmt.Errorf("%w: pid 1 (launchd) cannot be terminated", ErrProtectedProcess)
	}
	if pid == os.Getpid() {
		return fmt.Errorf("%w: refusing to terminate current macops process (pid %d)", ErrProtectedProcess, pid)
	}
	if IsProtectedProcessName(processName) {
		return fmt.Errorf("%w: process %q (pid %d) is on the macOS system denylist", ErrProtectedProcess, filepath.Base(strings.TrimSpace(processName)), pid)
	}
	_ = user // reserved for future root-ownership policy checks
	return nil
}

// ValidatePort ensures port is within the valid TCP/UDP range [1, 65535].
func ValidatePort(port int) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("%w: port %d out of range [1, 65535]", ErrInvalidInput, port)
	}
	return nil
}

// ValidateArgToken rejects empty values, leading dashes (CLI option injection), and control characters.
func ValidateArgToken(val string) error {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return fmt.Errorf("%w: value must not be empty", ErrInvalidInput)
	}
	if strings.HasPrefix(trimmed, "-") {
		return fmt.Errorf("%w: value %q must not start with '-'", ErrInvalidInput, trimmed)
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%w: value contains invalid control characters", ErrInvalidInput)
		}
	}
	return nil
}

// SanitizeProxyURL redacts any embedded username/password credentials in a proxy URL.
func SanitizeProxyURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}

	if u, err := url.Parse(trimmed); err == nil && u.Scheme != "" && u.Host != "" {
		if u.User != nil {
			u.User = nil
			return u.Scheme + "://***@" + strings.TrimPrefix(u.String(), u.Scheme+"://")
		}
		return u.String()
	}

	// Fallback for schemeless or unparseable URLs (e.g. "user:p@ss@proxy:8080/path").
	schemePrefix := ""
	rest := trimmed
	if idx := strings.Index(trimmed, "://"); idx >= 0 {
		schemePrefix = trimmed[:idx+3]
		rest = trimmed[idx+3:]
	}
	authority := rest
	suffix := ""
	if slash := strings.Index(rest, "/"); slash >= 0 {
		authority = rest[:slash]
		suffix = rest[slash:]
	}
	if at := strings.LastIndex(authority, "@"); at >= 0 {
		return schemePrefix + "***@" + authority[at+1:] + suffix
	}
	return trimmed
}

// SanitizeEnvValue redacts credentials from proxy URLs or secret-like environment variables.
func SanitizeEnvValue(key, val string) string {
	upper := strings.ToUpper(strings.TrimSpace(key))
	if strings.Contains(upper, "SECRET") ||
		strings.Contains(upper, "TOKEN") ||
		strings.Contains(upper, "PASSWORD") ||
		strings.Contains(upper, "PASSWD") ||
		strings.HasSuffix(upper, "_KEY") {
		if strings.TrimSpace(val) == "" {
			return ""
		}
		return "***"
	}
	if strings.Contains(upper, "PROXY") && upper != "NO_PROXY" {
		return SanitizeProxyURL(val)
	}
	return val
}
