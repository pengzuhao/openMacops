package tunnels

import (
	"path/filepath"
	"strconv"
	"strings"

	"github.com/penghao/macops/internal/model"
)

// psProcess represents one parsed row from `ps -ww -axo pid=,user=,etime=,command=`.
type psProcess struct {
	PID     int
	User    string
	Elapsed string
	Command string
	Args    []string
}

// sshOptionsWithArg is the set of OpenSSH single-letter flags that take an argument.
var sshOptionsWithArg = map[byte]bool{
	'B': true, 'b': true, 'c': true, 'D': true, 'E': true, 'e': true,
	'F': true, 'I': true, 'i': true, 'J': true, 'L': true, 'l': true,
	'm': true, 'O': true, 'o': true, 'p': true, 'Q': true, 'R': true,
	'S': true, 'W': true, 'w': true,
}

// parsePSOutput parses lines from `ps -ww -axo pid=,user=,etime=,command=`.
func parsePSOutput(out string) []psProcess {
	var procs []psProcess
	for _, rawLine := range strings.Split(out, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		proc, ok := parsePSLine(line)
		if !ok {
			continue
		}
		procs = append(procs, proc)
	}
	return procs
}

func parsePSLine(line string) (psProcess, bool) {
	// Extract first 3 whitespace-separated fields: pid, user, etime; remainder is command.
	rest := strings.TrimSpace(line)
	fields := make([]string, 0, 3)
	for i := 0; i < 3; i++ {
		idx := strings.IndexAny(rest, " \t")
		if idx <= 0 {
			return psProcess{}, false
		}
		fields = append(fields, rest[:idx])
		rest = strings.TrimSpace(rest[idx+1:])
	}
	if rest == "" {
		return psProcess{}, false
	}

	pid, err := strconv.Atoi(fields[0])
	if err != nil || pid <= 0 {
		return psProcess{}, false
	}

	args := tokenizeCommandLine(rest)
	if len(args) == 0 {
		return psProcess{}, false
	}

	return psProcess{
		PID:     pid,
		User:    fields[1],
		Elapsed: fields[2],
		Command: rest,
		Args:    args,
	}, true
}

// parseActiveTunnels filters ps output for `ssh` client processes carrying -L, -R, or -D forwards.
// Strictly matches basename "ssh" (never "sshd" or other binaries).
func parseActiveTunnels(out string) []model.ActiveTunnel {
	procs := parsePSOutput(out)
	active := make([]model.ActiveTunnel, 0)
	for _, proc := range procs {
		tunnel, ok := parseSSHClientTunnel(proc)
		if !ok {
			continue
		}
		active = append(active, tunnel)
	}
	return active
}

func isSSHClientCommand(args []string) bool {
	if len(args) == 0 {
		return false
	}
	base := filepath.Base(strings.TrimSpace(args[0]))
	return base == "ssh"
}

func parseSSHClientTunnel(proc psProcess) (model.ActiveTunnel, bool) {
	if !isSSHClientCommand(proc.Args) {
		return model.ActiveTunnel{}, false
	}

	forwards := make([]model.ForwardSpec, 0)
	var destination string
	endOfOpts := false

	args := proc.Args[1:]
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if endOfOpts {
			if destination == "" {
				destination = arg
			}
			// Everything after the destination in OpenSSH CLI is the remote command, not SSH flags.
			break
		}
		if arg == "--" {
			endOfOpts = true
			continue
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			if destination == "" {
				destination = arg
			}
			// Once the destination host is seen, subsequent tokens belong to the remote command.
			break
		}

		// Parse single-dash short options, supporting attached values (-L8080:127.0.0.1:80),
		// space-separated values (-L 8080:127.0.0.1:80), and clustered flags (-fNL 8080:127.0.0.1:80).
		flags := arg[1:]
		for j := 0; j < len(flags); j++ {
			ch := flags[j]
			if !sshOptionsWithArg[ch] {
				continue
			}

			var optVal string
			if j+1 < len(flags) {
				optVal = flags[j+1:]
			} else if i+1 < len(args) {
				i++
				optVal = args[i]
			}

			switch ch {
			case 'L':
				if spec, err := parseCLISpec(model.ForwardLocal, optVal); err == nil {
					forwards = append(forwards, spec)
				}
			case 'R':
				if spec, err := parseCLISpec(model.ForwardRemote, optVal); err == nil {
					forwards = append(forwards, spec)
				}
			case 'D':
				if spec, err := parseCLISpec(model.ForwardDynamic, optVal); err == nil {
					forwards = append(forwards, spec)
				}
			}
			break
		}
	}

	if len(forwards) == 0 {
		return model.ActiveTunnel{}, false
	}

	return model.ActiveTunnel{
		PID:         proc.PID,
		User:        proc.User,
		Elapsed:     proc.Elapsed,
		HostAlias:   extractHostAlias(destination),
		Forwards:    forwards,
		CommandLine: proc.Command,
	}, true
}

func extractHostAlias(dest string) string {
	trimmed := strings.TrimSpace(dest)
	if trimmed == "" {
		return ""
	}
	if at := strings.LastIndex(trimmed, "@"); at >= 0 && at+1 < len(trimmed) {
		return trimmed[at+1:]
	}
	return trimmed
}

// tokenizeCommandLine splits a ps command string into arguments, preserving quoted tokens.
func tokenizeCommandLine(cmd string) []string {
	var tokens []string
	var cur strings.Builder
	var quote byte
	inToken := false

	for i := 0; i < len(cmd); i++ {
		ch := cmd[i]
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
