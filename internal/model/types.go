package model

import (
	"strings"
	"time"
)

// Availability describes the health/readiness of a domain snapshot or subsystem.
type Availability string

const (
	StatusAvailable   Availability = "available"
	StatusDegraded    Availability = "degraded"
	StatusUnavailable Availability = "unavailable"
)

// ActionResult is the standardized outcome of any mutating or --dry-run operation.
type ActionResult struct {
	Action       string   `json:"action"`
	Target       string   `json:"target"`
	DryRun       bool     `json:"dry_run"`
	Succeeded    bool     `json:"succeeded"`
	Summary      string   `json:"summary"`
	CommandLine  []string `json:"command_line,omitempty"`
	RequiresSudo bool     `json:"requires_sudo,omitempty"`
	Warnings     []string `json:"warnings,omitempty"`
}

// StatusReport aggregates snapshots from all four domains for `macops status` and the TUI Overview tab.
type StatusReport struct {
	GeneratedAt time.Time       `json:"generated_at"`
	Hostname    string          `json:"hostname,omitempty"`
	Ports       PortsSnapshot   `json:"ports"`
	Tunnels     TunnelsSnapshot `json:"tunnels"`
	Network     NetSnapshot     `json:"network"`
	Docker      DockerSnapshot  `json:"docker"`
}

// --- Domain (a): Ports ---

// PortEntry represents a listening socket and its enriched owning process metadata.
type PortEntry struct {
	Protocol      string `json:"protocol"`
	Address       string `json:"address"`
	Port          int    `json:"port"`
	PID           int    `json:"pid"`
	PPID          int    `json:"ppid,omitempty"`
	ProcessName   string `json:"process_name"`
	CommandLine   string `json:"command_line,omitempty"`
	User          string `json:"user,omitempty"`
	Elapsed       string `json:"elapsed,omitempty"`
	CWD           string `json:"cwd,omitempty"`
	Service       string `json:"service,omitempty"`
	Project       string `json:"project,omitempty"`
	GitRepo       string `json:"git_repo,omitempty"`
	ComposeFile   string `json:"compose_file,omitempty"`
	Protected     bool   `json:"protected"`
	ProtectReason string `json:"protect_reason,omitempty"`
}

// PortsSnapshot captures the point-in-time state of local listening ports.
type PortsSnapshot struct {
	Status      Availability `json:"status"`
	Message     string       `json:"message,omitempty"`
	Warnings    []string     `json:"warnings,omitempty"`
	CollectedAt time.Time    `json:"collected_at"`
	Entries     []PortEntry  `json:"entries"`
}

// KillOptions configures safe process termination.
type KillOptions struct {
	PID       int    `json:"pid"`
	Signal    Signal `json:"signal"`
	DryRun    bool   `json:"dry_run"`
	ForceKill bool   `json:"force_kill"`
}

// --- Domain (b): Tunnels ---

// ForwardType classifies SSH port-forwarding modes.
type ForwardType string

const (
	ForwardLocal   ForwardType = "local"
	ForwardRemote  ForwardType = "remote"
	ForwardDynamic ForwardType = "dynamic"
)

// ForwardSpec represents one SSH -L, -R, or -D port-forward specification.
type ForwardSpec struct {
	Type       ForwardType `json:"type"`
	BindAddr   string      `json:"bind_addr,omitempty"`
	BindPort   int         `json:"bind_port"`
	TargetHost string      `json:"target_host,omitempty"`
	TargetPort int         `json:"target_port,omitempty"`
	Raw        string      `json:"raw,omitempty"`
}

// SSHHostConfig stores non-secret metadata parsed from ~/.ssh/config.
// Private keys and secret contents MUST NEVER be read or stored here.
type SSHHostConfig struct {
	Alias           string        `json:"alias"`
	HostName        string        `json:"hostname,omitempty"`
	Port            int           `json:"port,omitempty"`
	User            string        `json:"user,omitempty"`
	ProxyJump       string        `json:"proxy_jump,omitempty"`
	HasIdentityFile bool          `json:"has_identity_file,omitempty"`
	Forwards        []ForwardSpec `json:"forwards,omitempty"`
	SourceFile      string        `json:"source_file,omitempty"`
}

// HasForwards reports whether c configures at least one LocalForward, RemoteForward, or DynamicForward.
func (c SSHHostConfig) HasForwards() bool {
	return len(c.Forwards) > 0
}

// ActiveTunnel represents a live SSH client process carrying port-forward flags.
type ActiveTunnel struct {
	PID         int           `json:"pid"`
	User        string        `json:"user,omitempty"`
	Elapsed     string        `json:"elapsed,omitempty"`
	HostAlias   string        `json:"host_alias,omitempty"`
	Forwards    []ForwardSpec `json:"forwards"`
	CommandLine string        `json:"command_line"`
}

// PortConflict reports a local port already bound by another process.
type PortConflict struct {
	Port        int    `json:"port"`
	TunnelAlias string `json:"tunnel_alias,omitempty"`
	PID         int    `json:"pid,omitempty"`
	ProcessName string `json:"process_name,omitempty"`
	Reason      string `json:"reason"`
}

// TunnelsSnapshot captures configured SSH hosts, active tunnels, and detected local port conflicts.
type TunnelsSnapshot struct {
	Status      Availability    `json:"status"`
	Message     string          `json:"message,omitempty"`
	Warnings    []string        `json:"warnings,omitempty"`
	CollectedAt time.Time       `json:"collected_at"`
	Configs     []SSHHostConfig `json:"configs"`
	Active      []ActiveTunnel  `json:"active"`
	Conflicts   []PortConflict  `json:"conflicts,omitempty"`
}

// SplitConfigs partitions SSH configs into configured port-forwarding tunnels and plain SSH host aliases.
func (s TunnelsSnapshot) SplitConfigs() (tunnels []SSHHostConfig, plainHosts []SSHHostConfig) {
	tunnels = make([]SSHHostConfig, 0)
	plainHosts = make([]SSHHostConfig, 0)
	for _, c := range s.Configs {
		if c.HasForwards() {
			tunnels = append(tunnels, c)
		} else {
			plainHosts = append(plainHosts, c)
		}
	}
	return tunnels, plainHosts
}

// StartTunnelOptions configures starting an SSH port-forward tunnel.
type StartTunnelOptions struct {
	HostAlias string        `json:"host_alias"`
	Forwards  []ForwardSpec `json:"forwards,omitempty"`
	DryRun    bool          `json:"dry_run"`
}

// StopTunnelOptions configures stopping an active SSH tunnel by PID or host alias.
type StopTunnelOptions struct {
	PID    int    `json:"pid,omitempty"`
	Alias  string `json:"alias,omitempty"`
	DryRun bool   `json:"dry_run"`
}

// --- Domain (c): Network ---

// ProxyEndpoint describes one macOS system proxy protocol configuration.
type ProxyEndpoint struct {
	Enabled bool   `json:"enabled"`
	Host    string `json:"host,omitempty"`
	Port    int    `json:"port,omitempty"`
	Auth    bool   `json:"auth,omitempty"`
}

// SystemProxy captures macOS scutil --proxy settings.
type SystemProxy struct {
	HTTP         ProxyEndpoint `json:"http"`
	HTTPS        ProxyEndpoint `json:"https"`
	SOCKS        ProxyEndpoint `json:"socks"`
	PACURL       string        `json:"pac_url,omitempty"`
	PACEnabled   bool          `json:"pac_enabled"`
	AutoDiscover bool          `json:"auto_discover"`
	BypassList   []string      `json:"bypass_list,omitempty"`
}

// EnvProxy represents a sanitized proxy environment variable.
type EnvProxy struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// NetworkInterface describes an active non-loopback local network interface.
type NetworkInterface struct {
	Name  string   `json:"name"`
	Kind  string   `json:"kind,omitempty"`
	IPv4  []string `json:"ipv4,omitempty"`
	IPv6  []string `json:"ipv6,omitempty"`
	IsVPN bool     `json:"is_vpn,omitempty"`
}

// NetworkService represents an entry from `networksetup -listallnetworkservices`.
type NetworkService struct {
	Name     string `json:"name"`
	Disabled bool   `json:"disabled"`
}

// DNSResolver represents one resolver block from `scutil --dns`.
type DNSResolver struct {
	Index         int      `json:"index"`
	Domain        string   `json:"domain,omitempty"`
	SearchDomains []string `json:"search_domains,omitempty"`
	Nameservers   []string `json:"nameservers,omitempty"`
	Flags         string   `json:"flags,omitempty"`
	Reachable     bool     `json:"reachable"`
}

// IsNoise reports whether r is an Apple built-in mDNS or reverse-ARPA placeholder resolver
// without any configured nameservers.
func (r DNSResolver) IsNoise() bool {
	if len(r.Nameservers) > 0 {
		return false
	}
	dom := strings.ToLower(strings.TrimSpace(r.Domain))
	return dom == "local" || strings.HasSuffix(dom, ".in-addr.arpa") || strings.HasSuffix(dom, ".ip6.arpa")
}

// HostEntry represents a custom mapping parsed from /etc/hosts.
type HostEntry struct {
	IP        string   `json:"ip"`
	Hostnames []string `json:"hostnames"`
	Comment   string   `json:"comment,omitempty"`
}

// ConnectivityCheck reports the result of a TCP port reachability probe.
type ConnectivityCheck struct {
	Target    string `json:"target"`
	Reachable bool   `json:"reachable"`
	LatencyMs int64  `json:"latency_ms"`
	Error     string `json:"error,omitempty"`
}

// NetSnapshot captures local macOS network, proxy, DNS, and custom hosts status.
type NetSnapshot struct {
	Status       Availability       `json:"status"`
	Message      string             `json:"message,omitempty"`
	Warnings     []string           `json:"warnings,omitempty"`
	CollectedAt  time.Time          `json:"collected_at"`
	Interfaces   []NetworkInterface `json:"interfaces"`
	Services     []NetworkService   `json:"services"`
	SystemProxy  SystemProxy        `json:"system_proxy"`
	EnvProxies   []EnvProxy         `json:"env_proxies"`
	DNSResolvers []DNSResolver      `json:"dns_resolvers"`
	CustomHosts  []HostEntry        `json:"custom_hosts"`
}

// PrimaryDNSResolvers returns non-noise DNS resolvers and the number of hidden mDNS/ARPA resolvers.
func (s NetSnapshot) PrimaryDNSResolvers() ([]DNSResolver, int) {
	primary := make([]DNSResolver, 0, len(s.DNSResolvers))
	hidden := 0
	for _, r := range s.DNSResolvers {
		if r.IsNoise() {
			hidden++
			continue
		}
		primary = append(primary, r)
	}
	return primary, hidden
}

// --- Domain (d): Docker & Homebrew Services ---

// ServiceAction specifies a lifecycle action for a container or Homebrew service.
type ServiceAction string

const (
	ActionStart   ServiceAction = "start"
	ActionStop    ServiceAction = "stop"
	ActionRestart ServiceAction = "restart"
)

// IsValid reports whether a is a supported service lifecycle action.
func (a ServiceAction) IsValid() bool {
	return a == ActionStart || a == ActionStop || a == ActionRestart
}

// PortMapping describes one container port exposure or host binding.
type PortMapping struct {
	HostIP        string `json:"host_ip,omitempty"`
	HostPort      int    `json:"host_port,omitempty"`
	ContainerPort int    `json:"container_port"`
	Protocol      string `json:"protocol"`
	Raw           string `json:"raw,omitempty"`
}

// Container represents a Docker / OrbStack / Colima container.
type Container struct {
	ID             string        `json:"id"`
	Name           string        `json:"name"`
	Image          string        `json:"image"`
	State          string        `json:"state"`
	Status         string        `json:"status"`
	ComposeProject string        `json:"compose_project,omitempty"`
	Ports          []PortMapping `json:"ports,omitempty"`
	CreatedAt      string        `json:"created_at,omitempty"`
}

// BrewService represents a Homebrew background service entry.
type BrewService struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	User   string `json:"user,omitempty"`
	File   string `json:"file,omitempty"`
	PID    int    `json:"pid,omitempty"`
}

// ContainerLogsOptions configures bounded container log retrieval.
type ContainerLogsOptions struct {
	Target string `json:"target"`
	Tail   int    `json:"tail"`
}

// DockerSnapshot captures container runtime and Homebrew service state with independent degradation.
type DockerSnapshot struct {
	Status        Availability  `json:"status"`
	Message       string        `json:"message,omitempty"`
	Warnings      []string      `json:"warnings,omitempty"`
	CollectedAt   time.Time     `json:"collected_at"`
	Runtime       string        `json:"runtime"`
	DockerStatus  Availability  `json:"docker_status"`
	DockerMessage string        `json:"docker_message,omitempty"`
	Containers    []Container   `json:"containers"`
	BrewStatus    Availability  `json:"brew_status"`
	BrewMessage   string        `json:"brew_message,omitempty"`
	BrewServices  []BrewService `json:"brew_services"`
}
