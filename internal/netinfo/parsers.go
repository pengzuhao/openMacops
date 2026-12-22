package netinfo

import (
	"bufio"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/penghao/macops/internal/model"
)

var envProxyKeys = []string{
	"HTTP_PROXY",
	"HTTPS_PROXY",
	"ALL_PROXY",
	"NO_PROXY",
	"http_proxy",
	"https_proxy",
	"all_proxy",
	"no_proxy",
}

// parseNetworkServices parses `networksetup -listallnetworkservices` output.
// It skips the informational header line and marks `*`-prefixed entries as disabled.
func parseNetworkServices(out string) []model.NetworkService {
	services := make([]model.NetworkService, 0)
	for _, rawLine := range strings.Split(out, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "An asterisk (*)") {
			continue
		}
		disabled := false
		if strings.HasPrefix(line, "*") {
			disabled = true
			line = strings.TrimSpace(strings.TrimPrefix(line, "*"))
		}
		if line == "" {
			continue
		}
		services = append(services, model.NetworkService{
			Name:     line,
			Disabled: disabled,
		})
	}
	return services
}

// parseSystemProxy parses `scutil --proxy` dictionary output without ever exposing credentials.
func parseSystemProxy(out string) model.SystemProxy {
	var proxy model.SystemProxy
	inExceptions := false

	for _, rawLine := range strings.Split(out, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || line == "<dictionary> {" {
			continue
		}
		if line == "}" {
			if inExceptions {
				inExceptions = false
			}
			continue
		}

		if inExceptions {
			// Array elements look like: "0 : *.local"
			if idx := strings.Index(line, ":"); idx >= 0 {
				val := strings.TrimSpace(line[idx+1:])
				if val != "" {
					proxy.BypassList = append(proxy.BypassList, val)
				}
			}
			continue
		}

		idx := strings.Index(line, ":")
		if idx < 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])

		switch key {
		case "HTTPEnable":
			proxy.HTTP.Enabled = parseScutilBool(val)
		case "HTTPProxy":
			proxy.HTTP.Host = model.SanitizeProxyURL(val)
		case "HTTPPort":
			if port, err := strconv.Atoi(val); err == nil && model.ValidatePort(port) == nil {
				proxy.HTTP.Port = port
			}
		case "HTTPUser", "HTTPProxyAuthenticated":
			if val != "" && val != "0" {
				proxy.HTTP.Auth = true
			}

		case "HTTPSEnable":
			proxy.HTTPS.Enabled = parseScutilBool(val)
		case "HTTPSProxy":
			proxy.HTTPS.Host = model.SanitizeProxyURL(val)
		case "HTTPSPort":
			if port, err := strconv.Atoi(val); err == nil && model.ValidatePort(port) == nil {
				proxy.HTTPS.Port = port
			}
		case "HTTPSUser", "HTTPSProxyAuthenticated":
			if val != "" && val != "0" {
				proxy.HTTPS.Auth = true
			}

		case "SOCKSEnable":
			proxy.SOCKS.Enabled = parseScutilBool(val)
		case "SOCKSProxy":
			proxy.SOCKS.Host = model.SanitizeProxyURL(val)
		case "SOCKSPort":
			if port, err := strconv.Atoi(val); err == nil && model.ValidatePort(port) == nil {
				proxy.SOCKS.Port = port
			}
		case "SOCKSUser", "SOCKSProxyAuthenticated":
			if val != "" && val != "0" {
				proxy.SOCKS.Auth = true
			}

		case "ProxyAutoConfigEnable":
			proxy.PACEnabled = parseScutilBool(val)
		case "ProxyAutoConfigURLString":
			proxy.PACURL = model.SanitizeProxyURL(val)
		case "ProxyAutoDiscoveryEnable":
			proxy.AutoDiscover = parseScutilBool(val)

		case "ExceptionsList":
			if strings.Contains(val, "<array>") && strings.Contains(val, "{") {
				inExceptions = true
			}
		}
	}

	return proxy
}

func parseScutilBool(val string) bool {
	switch strings.ToLower(strings.TrimSpace(val)) {
	case "1", "true", "yes":
		return true
	default:
		return false
	}
}

// collectEnvProxies inspects standard proxy environment variables and redacts embedded credentials
// via model.SanitizeEnvValue.
func collectEnvProxies(lookup func(string) (string, bool)) []model.EnvProxy {
	out := make([]model.EnvProxy, 0)
	if lookup == nil {
		return out
	}
	for _, key := range envProxyKeys {
		val, ok := lookup(key)
		if !ok || strings.TrimSpace(val) == "" {
			continue
		}
		out = append(out, model.EnvProxy{
			Key:   key,
			Value: model.SanitizeEnvValue(key, val),
		})
	}
	return out
}

// parseDNSResolvers parses primary resolver blocks from `scutil --dns`.
// It stops at the scoped-queries section so resolver indices are not duplicated.
func parseDNSResolvers(out string) []model.DNSResolver {
	resolvers := make([]model.DNSResolver, 0)
	var current *model.DNSResolver

	flush := func() {
		if current != nil {
			resolvers = append(resolvers, *current)
			current = nil
		}
	}

	for _, rawLine := range strings.Split(out, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}

		lower := strings.ToLower(line)
		if strings.HasPrefix(lower, "dns configuration (for scoped queries)") {
			break
		}

		if strings.HasPrefix(lower, "resolver #") {
			flush()
			numStr := strings.TrimSpace(line[len("resolver #"):])
			idx, err := strconv.Atoi(numStr)
			if err != nil {
				continue
			}
			current = &model.DNSResolver{Index: idx}
			continue
		}

		if current == nil {
			continue
		}

		colon := strings.Index(line, ":")
		if colon < 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:colon]))
		val := strings.TrimSpace(line[colon+1:])
		if val == "" {
			continue
		}

		switch {
		case key == "domain":
			current.Domain = val
		case strings.HasPrefix(key, "search domain"):
			current.SearchDomains = append(current.SearchDomains, val)
		case strings.HasPrefix(key, "nameserver"):
			current.Nameservers = append(current.Nameservers, val)
		case key == "flags":
			current.Flags = val
		case key == "reach":
			lowerVal := strings.ToLower(val)
			current.Reachable = strings.Contains(lowerVal, "reachable") && !strings.Contains(lowerVal, "not reachable")
		}
	}

	flush()
	return resolvers
}

// parseHostsFile reads /etc/hosts and returns only custom developer entries
// (skipping comments, blank lines, and default macOS localhost/broadcasthost entries).
func parseHostsFile(path string) ([]model.HostEntry, error) {
	if strings.TrimSpace(path) == "" {
		return []model.HostEntry{}, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return []model.HostEntry{}, err
	}
	defer f.Close()

	entries := make([]model.HostEntry, 0)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		entry, ok := parseHostsLine(scanner.Text())
		if ok {
			entries = append(entries, entry)
		}
	}
	if err := scanner.Err(); err != nil {
		return entries, err
	}
	return entries, nil
}

func parseHostsLine(raw string) (model.HostEntry, bool) {
	line := strings.TrimSpace(raw)
	if line == "" || strings.HasPrefix(line, "#") {
		return model.HostEntry{}, false
	}

	comment := ""
	if hash := strings.Index(line, "#"); hash >= 0 {
		comment = strings.TrimSpace(line[hash+1:])
		line = strings.TrimSpace(line[:hash])
	}
	if line == "" {
		return model.HostEntry{}, false
	}

	fields := strings.Fields(line)
	if len(fields) < 2 {
		return model.HostEntry{}, false
	}

	ip := fields[0]
	customHosts := make([]string, 0, len(fields)-1)
	for _, host := range fields[1:] {
		if isDefaultMacOSHostMapping(ip, host) {
			continue
		}
		customHosts = append(customHosts, host)
	}
	if len(customHosts) == 0 {
		return model.HostEntry{}, false
	}

	return model.HostEntry{
		IP:        ip,
		Hostnames: customHosts,
		Comment:   comment,
	}, true
}

func isDefaultMacOSHostMapping(ip, host string) bool {
	lowerHost := strings.ToLower(strings.TrimSpace(host))
	parsedIP := net.ParseIP(strings.TrimSpace(ip))
	if parsedIP != nil {
		switch {
		case parsedIP.Equal(net.ParseIP("127.0.0.1")) && lowerHost == "localhost":
			return true
		case parsedIP.Equal(net.ParseIP("255.255.255.255")) && lowerHost == "broadcasthost":
			return true
		case parsedIP.Equal(net.ParseIP("::1")) && lowerHost == "localhost":
			return true
		}
	}
	// Fallback string match for non-standard forms.
	switch strings.TrimSpace(ip) {
	case "127.0.0.1", "::1":
		return lowerHost == "localhost"
	case "255.255.255.255":
		return lowerHost == "broadcasthost"
	}
	return false
}

// collectActiveInterfaces inspects active non-loopback network interfaces via Go stdlib
// net.Interfaces() without spawning any subprocesses. Interfaces with only link-local
// addresses or no addresses are skipped to keep output focused on usable LAN/Wi-Fi/VPN links.
func collectActiveInterfaces() ([]model.NetworkInterface, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return []model.NetworkInterface{}, err
	}

	out := make([]model.NetworkInterface, 0, len(ifaces))
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		var ipv4s, ipv6s []string
		for _, a := range addrs {
			ip := extractIP(a)
			if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
				continue
			}
			if ip4 := ip.To4(); ip4 != nil {
				ipv4s = append(ipv4s, ip4.String())
			} else {
				ipv6s = append(ipv6s, ip.String())
			}
		}
		if len(ipv4s) == 0 && len(ipv6s) == 0 {
			continue
		}
		kind, isVPN := classifyInterfaceKind(iface.Name)
		out = append(out, model.NetworkInterface{
			Name:  iface.Name,
			Kind:  kind,
			IPv4:  ipv4s,
			IPv6:  ipv6s,
			IsVPN: isVPN,
		})
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].IsVPN != out[j].IsVPN {
			return !out[i].IsVPN
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func extractIP(addr net.Addr) net.IP {
	switch v := addr.(type) {
	case *net.IPNet:
		return v.IP
	case *net.IPAddr:
		return v.IP
	default:
		return nil
	}
}

func classifyInterfaceKind(name string) (kind string, isVPN bool) {
	lower := strings.ToLower(strings.TrimSpace(name))
	switch {
	case strings.HasPrefix(lower, "utun") || strings.HasPrefix(lower, "tun") ||
		strings.HasPrefix(lower, "ppp") || strings.HasPrefix(lower, "ipsec") ||
		strings.HasPrefix(lower, "wg") || strings.HasPrefix(lower, "tailscale"):
		return "vpn", true
	case strings.HasPrefix(lower, "en"):
		return "en", false
	case strings.HasPrefix(lower, "bridge"):
		return "bridge", false
	default:
		return "other", false
	}
}
