package ports

import (
	"net"
	"strconv"
	"strings"
)

// lsofSocket holds raw socket fields extracted from `lsof -nP -iTCP -sTCP:LISTEN -iUDP -F pcuLnPT`.
type lsofSocket struct {
	PID      int
	Command  string
	UID      string
	User     string
	Protocol string
	Address  string
	Port     int
	TCPState string
}

// psDetail holds process metadata parsed from `ps -ww -o pid=,ppid=,user=,etime=,args= -p ...`.
type psDetail struct {
	PID         int
	PPID        int
	User        string
	Elapsed     string
	CommandLine string
}

// psProc holds lightweight live process metadata from `ps -ww -o pid=,user=,comm= -p <pid>`.
type psProc struct {
	PID  int
	User string
	Comm string
}

// parseLsofListen parses machine-readable `lsof -nP -iTCP -sTCP:LISTEN -iUDP -F pcuLnPT` output.
// It keeps TCP LISTEN sockets and bound (unconnected) UDP sockets, deduplicating identical
// (pid, protocol, address, port) sockets while preserving order.
func parseLsofListen(stdout string) []lsofSocket {
	if strings.TrimSpace(stdout) == "" {
		return nil
	}

	type socketKey struct {
		pid      int
		protocol string
		address  string
		port     int
	}

	type curFileState struct {
		protocol string
		name     string
		tcpState string
	}

	var (
		results []lsofSocket
		seen    = make(map[socketKey]struct{})

		curPID  int
		curCmd  string
		curUID  string
		curUser string
		curFile curFileState
	)

	flushFile := func() {
		defer func() {
			curFile = curFileState{}
		}()
		if curPID <= 0 || curFile.name == "" {
			return
		}
		if curFile.tcpState != "" && !strings.EqualFold(curFile.tcpState, "LISTEN") {
			return
		}
		addr, port, ok := parseLsofAddrPort(curFile.name)
		if !ok {
			return
		}
		proto := strings.ToLower(strings.TrimSpace(curFile.protocol))
		if proto == "" {
			proto = "tcp"
		}
		key := socketKey{
			pid:      curPID,
			protocol: proto,
			address:  addr,
			port:     port,
		}
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		results = append(results, lsofSocket{
			PID:      curPID,
			Command:  curCmd,
			UID:      curUID,
			User:     curUser,
			Protocol: proto,
			Address:  addr,
			Port:     port,
			TCPState: curFile.tcpState,
		})
	}

	lines := strings.Split(stdout, "\n")
	for _, rawLine := range lines {
		line := strings.TrimSuffix(rawLine, "\r")
		if len(line) < 2 {
			continue
		}
		tag := line[0]
		val := line[1:]

		switch tag {
		case 'p':
			flushFile()
			curCmd = ""
			curUID = ""
			curUser = ""
			pid, err := strconv.Atoi(strings.TrimSpace(val))
			if err != nil || pid <= 0 {
				curPID = 0
				continue
			}
			curPID = pid
		case 'c':
			curCmd = unescapeLsofField(val)
		case 'u':
			curUID = strings.TrimSpace(val)
		case 'L':
			curUser = strings.TrimSpace(val)
		case 'f':
			flushFile()
		case 'P':
			curFile.protocol = strings.TrimSpace(val)
		case 'n':
			if curFile.name != "" {
				// Defensive flush if a stream omitted `f` records between sockets.
				prevProto := curFile.protocol
				flushFile()
				curFile.protocol = prevProto
			}
			curFile.name = strings.TrimSpace(val)
		case 'T':
			if strings.HasPrefix(val, "ST=") {
				curFile.tcpState = strings.TrimSpace(strings.TrimPrefix(val, "ST="))
			}
		}
	}
	flushFile()

	return results
}

// parseLsofAddrPort parses lsof `n` network endpoints such as `*:8080`, `127.0.0.1:5432`,
// `[::1]:3000`, or `[::]:8080`. Connected sockets containing `->` are rejected.
func parseLsofAddrPort(raw string) (string, int, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.Contains(s, "->") {
		return "", 0, false
	}

	host, portStr, err := net.SplitHostPort(s)
	if err != nil {
		return "", 0, false
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return "", 0, false
	}
	if host == "" {
		host = "*"
	}
	return host, port, true
}

// parsePSDetails parses `ps -ww -o pid=,ppid=,user=,etime=,args= -p ...`.
func parsePSDetails(stdout string) map[int]psDetail {
	details := make(map[int]psDetail)
	for _, rawLine := range strings.Split(stdout, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		fields, rest := splitLeadingFields(line, 4)
		if len(fields) < 4 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 0 {
			continue
		}
		ppid, err := strconv.Atoi(fields[1])
		if err != nil || ppid < 0 {
			ppid = 0
		}
		details[pid] = psDetail{
			PID:         pid,
			PPID:        ppid,
			User:        fields[2],
			Elapsed:     fields[3],
			CommandLine: strings.TrimSpace(rest),
		}
	}
	return details
}

// parsePSLookup parses `ps -ww -o pid=,user=,comm= -p <pid>`.
func parsePSLookup(stdout string) (psProc, bool) {
	for _, rawLine := range strings.Split(stdout, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		fields, rest := splitLeadingFields(line, 2)
		if len(fields) < 2 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 0 {
			continue
		}
		comm := strings.TrimSpace(rest)
		if comm == "" {
			continue
		}
		return psProc{
			PID:  pid,
			User: fields[1],
			Comm: comm,
		}, true
	}
	return psProc{}, false
}

// parseLsofCWD parses `lsof -a -d cwd -F pn -p ...` into a PID -> CWD map.
func parseLsofCWD(stdout string) map[int]string {
	cwds := make(map[int]string)
	var (
		curPID int
		curFD  string
	)
	for _, rawLine := range strings.Split(stdout, "\n") {
		line := strings.TrimSuffix(rawLine, "\r")
		if len(line) < 2 {
			continue
		}
		tag := line[0]
		val := line[1:]
		switch tag {
		case 'p':
			pid, err := strconv.Atoi(strings.TrimSpace(val))
			if err != nil || pid <= 0 {
				curPID = 0
			} else {
				curPID = pid
			}
			curFD = ""
		case 'f':
			curFD = strings.TrimSpace(val)
		case 'n':
			if curPID <= 0 {
				continue
			}
			if curFD != "" && curFD != "cwd" {
				continue
			}
			path := strings.TrimSpace(unescapeLsofField(val))
			if path != "" {
				cwds[curPID] = path
			}
		}
	}
	return cwds
}

// splitLeadingFields extracts up to n whitespace-delimited fields from s and returns
// both the fields and the remaining untokenized tail of s.
func splitLeadingFields(s string, n int) ([]string, string) {
	fields := make([]string, 0, n)
	i := 0
	length := len(s)
	for len(fields) < n {
		for i < length && isASCIIWhitespace(s[i]) {
			i++
		}
		if i >= length {
			break
		}
		start := i
		for i < length && !isASCIIWhitespace(s[i]) {
			i++
		}
		fields = append(fields, s[start:i])
	}
	for i < length && isASCIIWhitespace(s[i]) {
		i++
	}
	return fields, s[i:]
}

func isASCIIWhitespace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n'
}

// unescapeLsofField decodes `\xHH` escape sequences emitted by lsof for spaces/control characters.
func unescapeLsofField(s string) string {
	if !strings.Contains(s, `\x`) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if i+3 < len(s) && s[i] == '\\' && s[i+1] == 'x' {
			if v, err := strconv.ParseUint(s[i+2:i+4], 16, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
