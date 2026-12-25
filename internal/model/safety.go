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
	for _, r := range val {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%w: value contains invalid control characters", ErrInvalidInput)
		}
	}
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return fmt.Errorf("%w: value must not be empty", ErrInvalidInput)
	}
	if strings.HasPrefix(trimmed, "-") {
		return fmt.Errorf("%w: value %q must not start with '-'", ErrInvalidInput, trimmed)
	}
	return nil
}

// SanitizeProxyURL redacts any embedded username/password credentials, secret query parameters,
// and sensitive fragments in a proxy or PAC URL.
func SanitizeProxyURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}

	if u, err := url.Parse(trimmed); err == nil && u.Scheme != "" && u.Host != "" {
		hadUser := u.User != nil
		if hadUser {
			u.User = nil
		}
		if q := u.Query(); len(q) > 0 {
			qChanged := false
			for k, vals := range q {
				if isSensitiveKeyName(k) {
					for i := range vals {
						vals[i] = "***"
					}
					q[k] = vals
					qChanged = true
				}
			}
			if qChanged {
				u.RawQuery = q.Encode()
			}
		}
		if u.Fragment != "" && hasSensitiveKeyValue(u.Fragment) {
			u.Fragment = "***"
		}
		rendered := u.String()
		if hadUser {
			return u.Scheme + "://***@" + strings.TrimPrefix(rendered, u.Scheme+"://")
		}
		return rendered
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

func isSensitiveKeyName(key string) bool {
	upper := strings.ToUpper(strings.TrimSpace(key))
	return strings.Contains(upper, "SECRET") ||
		strings.Contains(upper, "TOKEN") ||
		strings.Contains(upper, "PASSWORD") ||
		strings.Contains(upper, "PASSWD") ||
		strings.Contains(upper, "CREDENTIAL") ||
		strings.Contains(upper, "COOKIE") ||
		strings.Contains(upper, "AUTH") ||
		strings.Contains(upper, "BEARER") ||
		upper == "KEY" ||
		upper == "SIG" ||
		strings.HasSuffix(upper, "_KEY") ||
		strings.HasPrefix(upper, "KEY_")
}

func hasSensitiveKeyValue(s string) bool {
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == '&' || r == ';' }) {
		if k, _, ok := strings.Cut(part, "="); ok && isSensitiveKeyName(k) {
			return true
		}
	}
	return false
}

// SanitizeEnvValue redacts credentials from proxy URLs or secret-like environment variables.
func SanitizeEnvValue(key, val string) string {
	upper := strings.ToUpper(strings.TrimSpace(key))
	if isSensitiveKeyName(upper) {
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
