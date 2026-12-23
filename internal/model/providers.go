package model

import "context"

// PortsProvider inspects listening ports/processes and performs safe process termination.
type PortsProvider interface {
	List(ctx context.Context) (PortsSnapshot, error)
	Kill(ctx context.Context, opts KillOptions) (ActionResult, error)
}

// TunnelsProvider inspects ~/.ssh/config metadata, active SSH port-forwards, and manages tunnel lifecycle.
type TunnelsProvider interface {
	List(ctx context.Context) (TunnelsSnapshot, error)
	Start(ctx context.Context, opts StartTunnelOptions) (ActionResult, error)
	Stop(ctx context.Context, opts StopTunnelOptions) (ActionResult, error)
}

// NetProvider inspects macOS network services, proxies, DNS, /etc/hosts, and runs network diagnostics.
type NetProvider interface {
	Inspect(ctx context.Context) (NetSnapshot, error)
	CheckPort(ctx context.Context, host string, port int) (ConnectivityCheck, error)
	FlushDNS(ctx context.Context, dryRun bool) (ActionResult, error)
}

// DockerProvider inspects Docker/OrbStack/Colima containers and Homebrew services and runs lifecycle actions.
type DockerProvider interface {
	List(ctx context.Context) (DockerSnapshot, error)
	ContainerAction(ctx context.Context, target string, action ServiceAction, dryRun bool) (ActionResult, error)
	ContainerLogs(ctx context.Context, opts ContainerLogsOptions) (string, error)
	BrewServiceAction(ctx context.Context, name string, action ServiceAction, dryRun bool) (ActionResult, error)
}

// ContainerLogStreamer is an optional capability on DockerProvider supporting
// live `docker logs -f --tail ...` streaming until ctx is canceled.
type ContainerLogStreamer interface {
	StreamContainerLogs(ctx context.Context, opts ContainerLogsOptions, onLine func(line string)) error
}

// Providers groups all four domain providers injected into the CLI and TUI layers.
type Providers struct {
	Ports   PortsProvider
	Tunnels TunnelsProvider
	Net     NetProvider
	Docker  DockerProvider
}
