package tunnels

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/penghao/macops/internal/model"
)

const (
	maxIncludeDepth       = 3
	maxSSHConfigFileBytes = 2 << 20 // 2 MiB safety cap per parsed ssh config file
)

var keyLikeExtensions = map[string]struct{}{
	".pem":  {},
	".key":  {},
	".pub":  {},
	".crt":  {},
	".cer":  {},
	".p12":  {},
	".pfx":  {},
	".ppk":  {},
	".der":  {},
	".csr":  {},
	".jks":  {},
	".kdbx": {},
	".gpg":  {},
	".asc":  {},
}

var keyLikeExactNames = map[string]struct{}{
	"known_hosts":      {},
	"known_hosts.old":  {},
	"authorized_keys":  {},
	"authorized_keys2": {},
	"identity":         {},
	"privkey":          {},
	"private_key":      {},
	".env":             {},
	".netrc":           {},
	"credentials":      {},
}

// isKeyLikeFile returns true when path looks like a private/public key, certificate,
// known_hosts, or other secret-bearing file that must NEVER be opened or read.
func isKeyLikeFile(path string) bool {
	base := strings.ToLower(filepath.Base(strings.TrimSpace(path)))
	if base == "" || base == "." || base == string(filepath.Separator) {
		return true
	}
	if _, ok := keyLikeExactNames[base]; ok {
		return true
	}
	if strings.HasPrefix(base, "id_") ||
		strings.HasPrefix(base, "known_hosts") ||
		strings.HasPrefix(base, "authorized_keys") {
		return true
	}
	ext := strings.ToLower(filepath.Ext(base))
	if _, ok := keyLikeExtensions[ext]; ok {
		return true
	}
	return false
}

type configParserState struct {
	sshDir    string
	homeDir   string
	visited   map[string]struct{}
	hostOrder []string
	hosts     map[string]*model.SSHHostConfig
	warnings  []string
}

func parseSSHConfigFile(configPath, sshDir, homeDir string) ([]model.SSHHostConfig, []string, error) {
	if strings.TrimSpace(configPath) == "" {
		return []model.SSHHostConfig{}, nil, nil
	}
	if isKeyLikeFile(configPath) {
		return []model.SSHHostConfig{}, []string{fmt.Sprintf("skipped key-like file %q", filepath.Base(configPath))}, nil
	}
	if sshDir == "" {
		sshDir = filepath.Dir(configPath)
	}

	state := &configParserState{
		sshDir:  sshDir,
		homeDir: homeDir,
		visited: make(map[string]struct{}),
		hosts:   make(map[string]*model.SSHHostConfig),
	}

	if err := state.parseFile(configPath, 0, true); err != nil {
		return []model.SSHHostConfig{}, state.warnings, err
	}

	out := make([]model.SSHHostConfig, 0, len(state.hostOrder))
	for _, alias := range state.hostOrder {
		cfg := *state.hosts[alias]
		out = append(out, cfg)
	}
	return out, state.warnings, nil
}

func (s *configParserState) parseFile(path string, depth int, isRoot bool) error {
	if isKeyLikeFile(path) {
		return nil
	}

	cleanPath := filepath.Clean(path)
	visitKey := cleanPath
	if resolved, err := filepath.EvalSymlinks(cleanPath); err == nil {
		visitKey = resolved
		if isKeyLikeFile(resolved) {
			return nil
		}
	}

	if _, seen := s.visited[visitKey]; seen {
		return nil
	}

	info, err := os.Stat(cleanPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		if isRoot {
			return err
		}
		s.warnings = append(s.warnings, fmt.Sprintf("unable to access included ssh config %q: %v", filepath.Base(cleanPath), err))
		return nil
	}
	if info.IsDir() {
		return nil
	}
	if !info.Mode().IsRegular() {
		s.warnings = append(s.warnings, fmt.Sprintf("skipped non-regular ssh config %q", filepath.Base(cleanPath)))
		return nil
	}
	if info.Size() > maxSSHConfigFileBytes {
		s.warnings = append(s.warnings, fmt.Sprintf("skipped oversized ssh config %q (%d bytes)", filepath.Base(cleanPath), info.Size()))
		return nil
	}

	s.visited[visitKey] = struct{}{}

	f, err := os.Open(cleanPath)
	if err != nil {
		if isRoot {
			return err
		}
		s.warnings = append(s.warnings, fmt.Sprintf("unable to read included ssh config %q: %v", filepath.Base(cleanPath), err))
		return nil
	}
	defer f.Close()

	var current []*model.SSHHostConfig

	scanner := bufio.NewScanner(io.LimitReader(f, maxSSHConfigFileBytes))
	// Allow long lines without failing on typical ssh configs.
	scanner.Buffer(make([]byte, 0, 64*1024), 512*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		key, rawVal, ok := splitSSHDirective(line)
		if !ok {
			continue
		}
		lowerKey := strings.ToLower(key)

		switch lowerKey {
		case "host":
			patterns := tokenizeSSHArgs(rawVal)
			current = current[:0]
			for _, pat := range patterns {
				if isSkippedHostPattern(pat) {
					continue
				}
				entry := s.getOrCreateHost(pat, cleanPath)
				current = append(current, entry)
			}

		case "match":
			// Match blocks end the active Host block; we do not apply Match directives to previous Host entries.
			current = current[:0]

		case "include":
			if depth >= maxIncludeDepth {
				s.warnings = append(s.warnings, fmt.Sprintf("ssh config Include depth limit (%d) reached; skipping %q", maxIncludeDepth, rawVal))
				continue
			}
			patterns := tokenizeSSHArgs(rawVal)
			for _, pat := range patterns {
				s.processIncludePattern(pat, depth+1)
			}

		case "hostname":
			val := firstSSHArg(rawVal)
			if val == "" {
				continue
			}
			for _, h := range current {
				if h.HostName == "" {
					h.HostName = val
				}
			}

		case "port":
			val := firstSSHArg(rawVal)
			port, err := strconv.Atoi(val)
			if err != nil || model.ValidatePort(port) != nil {
				continue
			}
			for _, h := range current {
				if h.Port == 0 {
					h.Port = port
				}
			}

		case "user":
			val := firstSSHArg(rawVal)
			if val == "" {
				continue
			}
			for _, h := range current {
				if h.User == "" {
					h.User = val
				}
			}

		case "proxyjump":
			val := firstSSHArg(rawVal)
			if val == "" {
				continue
			}
			for _, h := range current {
				if h.ProxyJump == "" {
					h.ProxyJump = val
				}
			}

		case "identityfile":
			// HARD RULE: record presence boolean ONLY; never store, open, stat, or print key paths/contents.
			if strings.TrimSpace(rawVal) == "" {
				continue
			}
			for _, h := range current {
				h.HasIdentityFile = true
			}

		case "localforward":
			spec, err := parseConfigForward(model.ForwardLocal, rawVal)
			if err != nil {
				continue
			}
			for _, h := range current {
				h.Forwards = append(h.Forwards, spec)
			}

		case "remoteforward":
			spec, err := parseConfigForward(model.ForwardRemote, rawVal)
			if err != nil {
				continue
			}
			for _, h := range current {
				h.Forwards = append(h.Forwards, spec)
			}

		case "dynamicforward":
			spec, err := parseConfigForward(model.ForwardDynamic, rawVal)
			if err != nil {
				continue
			}
			for _, h := range current {
				h.Forwards = append(h.Forwards, spec)
			}
		}
	}

	if err := scanner.Err(); err != nil {
		if isRoot {
			return err
		}
		s.warnings = append(s.warnings, fmt.Sprintf("error reading included ssh config %q: %v", filepath.Base(cleanPath), err))
	}

	return nil
}

func (s *configParserState) processIncludePattern(pattern string, nextDepth int) {
	pat := strings.TrimSpace(pattern)
	if pat == "" {
		return
	}
	if strings.HasPrefix(pat, "~/") {
		if s.homeDir != "" {
			pat = filepath.Join(s.homeDir, pat[2:])
		}
	} else if !filepath.IsAbs(pat) {
		pat = filepath.Join(s.sshDir, pat)
	}

	matches, err := filepath.Glob(pat)
	if err != nil {
		s.warnings = append(s.warnings, fmt.Sprintf("invalid ssh config Include pattern %q", pattern))
		return
	}
	for _, m := range matches {
		if isKeyLikeFile(m) {
			continue
		}
		_ = s.parseFile(m, nextDepth, false)
	}
}

func (s *configParserState) getOrCreateHost(alias, sourceFile string) *model.SSHHostConfig {
	if existing, ok := s.hosts[alias]; ok {
		return existing
	}
	entry := &model.SSHHostConfig{
		Alias:      alias,
		SourceFile: sourceFile,
	}
	s.hosts[alias] = entry
	s.hostOrder = append(s.hostOrder, alias)
	return entry
}

// isSkippedHostPattern returns true for wildcard-only patterns like "*" or negated patterns like "!bastion".
func isSkippedHostPattern(pat string) bool {
	trimmed := strings.TrimSpace(pat)
	if trimmed == "" {
		return true
	}
	if strings.HasPrefix(trimmed, "!") {
		return true
	}
	// Skip pure wildcard patterns such as "*", "**", "?".
	if strings.Trim(trimmed, "*?") == "" {
		return true
	}
	return false
}

// splitSSHDirective splits an OpenSSH config line into keyword and argument remainder.
// OpenSSH accepts both `Key Value` and `Key=Value` (with optional whitespace around `=`).
func splitSSHDirective(line string) (string, string, bool) {
	line = strings.TrimSpace(line)
	if line == "" {
		return "", "", false
	}

	i := 0
	for i < len(line) && line[i] != ' ' && line[i] != '\t' && line[i] != '=' {
		i++
	}
	if i == 0 {
		return "", "", false
	}
	key := line[:i]
	rest := strings.TrimSpace(line[i:])
	if strings.HasPrefix(rest, "=") {
		rest = strings.TrimSpace(rest[1:])
	}
	if rest == "" {
		return key, "", false
	}
	return key, rest, true
}

func firstSSHArg(raw string) string {
	args := tokenizeSSHArgs(raw)
	if len(args) == 0 {
		return ""
	}
	return args[0]
}

// tokenizeSSHArgs splits a directive value into tokens respecting double/single quotes.
func tokenizeSSHArgs(raw string) []string {
	var tokens []string
	var cur strings.Builder
	var quote byte
	inToken := false

	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if quote != 0 {
			if ch == quote {
				quote = 0
			} else {
				cur.WriteByte(ch)
			}
			continue
		}
		switch ch {
		case '"', '\'':
			quote = ch
			inToken = true
		case ' ', '\t':
			if inToken {
				tokens = append(tokens, cur.String())
				cur.Reset()
				inToken = false
			}
		default:
			cur.WriteByte(ch)
			inToken = true
		}
	}
	if inToken {
		tokens = append(tokens, cur.String())
	}
	return tokens
}

// parseConfigForward parses LocalForward, RemoteForward, or DynamicForward values from ssh_config.
func parseConfigForward(fwdType model.ForwardType, raw string) (model.ForwardSpec, error) {
	args := tokenizeSSHArgs(raw)
	switch fwdType {
	case model.ForwardDynamic:
		if len(args) < 1 {
			return model.ForwardSpec{}, fmt.Errorf("%w: missing DynamicForward address", model.ErrInvalidInput)
		}
		bindAddr, bindPort, err := parseBindSpec(args[0])
		if err != nil {
			return model.ForwardSpec{}, err
		}
		return model.ForwardSpec{
			Type:     model.ForwardDynamic,
			BindAddr: bindAddr,
			BindPort: bindPort,
			Raw:      strings.TrimSpace(raw),
		}, nil

	case model.ForwardLocal, model.ForwardRemote:
		if len(args) < 2 {
			return model.ForwardSpec{}, fmt.Errorf("%w: forward directive requires bind and target", model.ErrInvalidInput)
		}
		bindAddr, bindPort, err := parseBindSpec(args[0])
		if err != nil {
			return model.ForwardSpec{}, err
		}
		targetHost, targetPort, err := parseHostPort(args[1])
		if err != nil {
			return model.ForwardSpec{}, err
		}
		return model.ForwardSpec{
			Type:       fwdType,
			BindAddr:   bindAddr,
			BindPort:   bindPort,
			TargetHost: targetHost,
			TargetPort: targetPort,
			Raw:        strings.TrimSpace(raw),
		}, nil

	default:
		return model.ForwardSpec{}, fmt.Errorf("%w: unsupported forward type %q", model.ErrInvalidInput, fwdType)
	}
}

// parseCLISpec parses an SSH CLI -L, -R, or -D argument string.
// Supported forms:
//   - Dynamic (-D): port | bind_addr:port | [ipv6]:port | *:port
//   - Local/Remote (-L/-R): [bind_addr:]port:host:hostport | [ipv6]:port:[ipv6]:hostport
func parseCLISpec(fwdType model.ForwardType, raw string) (model.ForwardSpec, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return model.ForwardSpec{}, fmt.Errorf("%w: empty forward spec", model.ErrInvalidInput)
	}

	if fwdType == model.ForwardDynamic {
		bindAddr, bindPort, err := parseBindSpec(trimmed)
		if err != nil {
			return model.ForwardSpec{}, err
		}
		return model.ForwardSpec{
			Type:     model.ForwardDynamic,
			BindAddr: bindAddr,
			BindPort: bindPort,
			Raw:      trimmed,
		}, nil
	}

	parts, err := splitSSHColonFields(trimmed)
	if err != nil {
		return model.ForwardSpec{}, err
	}

	var bindAddr, bindPortStr, targetHost, targetPortStr string
	switch len(parts) {
	case 3:
		bindPortStr, targetHost, targetPortStr = parts[0], parts[1], parts[2]
	case 4:
		bindAddr, bindPortStr, targetHost, targetPortStr = parts[0], parts[1], parts[2], parts[3]
	default:
		return model.ForwardSpec{}, fmt.Errorf("%w: invalid forward spec %q", model.ErrInvalidInput, raw)
	}

	bindPort, err := strconv.Atoi(bindPortStr)
	if err != nil || model.ValidatePort(bindPort) != nil {
		return model.ForwardSpec{}, fmt.Errorf("%w: invalid bind port in %q", model.ErrInvalidInput, raw)
	}
	targetPort, err := strconv.Atoi(targetPortStr)
	if err != nil || model.ValidatePort(targetPort) != nil {
		return model.ForwardSpec{}, fmt.Errorf("%w: invalid target port in %q", model.ErrInvalidInput, raw)
	}
	targetHost = strings.TrimSpace(targetHost)
	if targetHost == "" {
		return model.ForwardSpec{}, fmt.Errorf("%w: empty target host in %q", model.ErrInvalidInput, raw)
	}

	return model.ForwardSpec{
		Type:       fwdType,
		BindAddr:   strings.TrimSpace(bindAddr),
		BindPort:   bindPort,
		TargetHost: targetHost,
		TargetPort: targetPort,
		Raw:        trimmed,
	}, nil
}

// splitSSHColonFields splits an SSH -L/-R spec by ':' while keeping bracketed IPv6 addresses intact.
func splitSSHColonFields(s string) ([]string, error) {
	var fields []string
	var cur strings.Builder
	inBracket := false

	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch ch {
		case '[':
			if inBracket {
				return nil, fmt.Errorf("%w: nested '[' in forward spec %q", model.ErrInvalidInput, s)
			}
			inBracket = true
		case ']':
			if !inBracket {
				return nil, fmt.Errorf("%w: unmatched ']' in forward spec %q", model.ErrInvalidInput, s)
			}
			inBracket = false
		case ':':
			if inBracket {
				cur.WriteByte(ch)
			} else {
				fields = append(fields, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteByte(ch)
		}
	}
	if inBracket {
		return nil, fmt.Errorf("%w: unclosed '[' in forward spec %q", model.ErrInvalidInput, s)
	}
	fields = append(fields, cur.String())
	return fields, nil
}

// parseBindSpec parses [bind_addr:]port (including IPv6 [::1]:8080, *:8080, :8080, or 8080).
func parseBindSpec(raw string) (string, int, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", 0, fmt.Errorf("%w: empty bind spec", model.ErrInvalidInput)
	}

	// Plain port number.
	if !strings.Contains(trimmed, ":") {
		port, err := strconv.Atoi(trimmed)
		if err != nil || model.ValidatePort(port) != nil {
			return "", 0, fmt.Errorf("%w: invalid bind port %q", model.ErrInvalidInput, raw)
		}
		return "", port, nil
	}

	host, portStr, err := net.SplitHostPort(trimmed)
	if err != nil {
		return "", 0, fmt.Errorf("%w: invalid bind spec %q", model.ErrInvalidInput, raw)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || model.ValidatePort(port) != nil {
		return "", 0, fmt.Errorf("%w: invalid bind port %q", model.ErrInvalidInput, raw)
	}
	return strings.TrimSpace(host), port, nil
}

// parseHostPort parses host:port (including [::1]:8080).
func parseHostPort(raw string) (string, int, error) {
	trimmed := strings.TrimSpace(raw)
	host, portStr, err := net.SplitHostPort(trimmed)
	if err != nil {
		return "", 0, fmt.Errorf("%w: invalid host:port %q", model.ErrInvalidInput, raw)
	}
	host = strings.TrimSpace(host)
	if host == "" {
		return "", 0, fmt.Errorf("%w: empty target host in %q", model.ErrInvalidInput, raw)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || model.ValidatePort(port) != nil {
		return "", 0, fmt.Errorf("%w: invalid port in %q", model.ErrInvalidInput, raw)
	}
	return host, port, nil
}

// formatForwardFlag validates spec and converts it into SSH CLI arguments (e.g. "-L", "127.0.0.1:8080:db:5432").
func formatForwardFlag(spec model.ForwardSpec) (string, string, error) {
	if err := model.ValidatePort(spec.BindPort); err != nil {
		return "", "", err
	}
	bindAddr := strings.TrimSpace(spec.BindAddr)
	if bindAddr != "" {
		if err := validateForwardHost(bindAddr, true); err != nil {
			return "", "", err
		}
	}

	formatHost := func(h string) string {
		if strings.Contains(h, ":") && !strings.HasPrefix(h, "[") {
			return "[" + h + "]"
		}
		return h
	}

	bindPart := strconv.Itoa(spec.BindPort)
	if bindAddr != "" {
		bindPart = formatHost(bindAddr) + ":" + bindPart
	}

	switch spec.Type {
	case model.ForwardDynamic:
		return "-D", bindPart, nil

	case model.ForwardLocal, model.ForwardRemote:
		if err := model.ValidatePort(spec.TargetPort); err != nil {
			return "", "", err
		}
		targetHost := strings.TrimSpace(spec.TargetHost)
		if err := validateForwardHost(targetHost, false); err != nil {
			return "", "", err
		}
		flag := "-L"
		if spec.Type == model.ForwardRemote {
			flag = "-R"
		}
		return flag, fmt.Sprintf("%s:%s:%d", bindPart, formatHost(targetHost), spec.TargetPort), nil

	default:
		return "", "", fmt.Errorf("%w: unsupported forward type %q", model.ErrInvalidInput, spec.Type)
	}
}

func validateHostToken(val string) error {
	if err := model.ValidateArgToken(val); err != nil {
		return err
	}
	if strings.ContainsAny(val, " \t\r\n") {
		return fmt.Errorf("%w: value %q must not contain whitespace", model.ErrInvalidInput, val)
	}
	return nil
}

// validateForwardHost validates a bind or target host in an SSH port-forward spec,
// preventing Unix domain socket paths ('/') and malformed colon/bracket injection.
func validateForwardHost(val string, allowWildcard bool) error {
	if err := validateHostToken(val); err != nil {
		return err
	}
	if allowWildcard && val == "*" {
		return nil
	}
	if strings.ContainsAny(val, "/\\") {
		return fmt.Errorf("%w: forward host %q must not contain path separators", model.ErrInvalidInput, val)
	}
	unwrapped := val
	if strings.HasPrefix(val, "[") || strings.HasSuffix(val, "]") {
		if !strings.HasPrefix(val, "[") || !strings.HasSuffix(val, "]") || len(val) < 3 {
			return fmt.Errorf("%w: malformed bracketed host %q", model.ErrInvalidInput, val)
		}
		unwrapped = val[1 : len(val)-1]
	}
	if strings.ContainsAny(unwrapped, "[]") {
		return fmt.Errorf("%w: malformed brackets in host %q", model.ErrInvalidInput, val)
	}
	if strings.Contains(unwrapped, ":") {
		// Colons are only valid for IPv6 literals (with optional zone ID).
		ipPart := unwrapped
		if pct := strings.IndexByte(ipPart, '%'); pct >= 0 {
			ipPart = ipPart[:pct]
		}
		if ip := net.ParseIP(ipPart); ip == nil {
			return fmt.Errorf("%w: invalid IPv6 host %q", model.ErrInvalidInput, val)
		}
	}
	return nil
}
