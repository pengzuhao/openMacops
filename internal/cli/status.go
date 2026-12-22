package cli

import (
	"context"
	"os"
	"sync"
	"time"

	"github.com/penghao/macops/internal/model"
)

// CollectStatus concurrently fetches all four operational domain snapshots using ctx.
// All spawned goroutines exit promptly when providers return or ctx is canceled,
// preventing goroutine leaks, and all output slices are normalized to non-nil for JSON.
func CollectStatus(ctx context.Context, providers model.Providers) model.StatusReport {
	if ctx == nil {
		ctx = context.Background()
	}

	now := time.Now().UTC()
	hostname, _ := os.Hostname()

	var (
		portsSnap   model.PortsSnapshot
		tunnelsSnap model.TunnelsSnapshot
		netSnap     model.NetSnapshot
		dockerSnap  model.DockerSnapshot
		wg          sync.WaitGroup
	)

	wg.Add(4)

	go func() {
		defer wg.Done()
		if providers.Ports == nil {
			portsSnap = normalizePortsSnapshot(model.PortsSnapshot{
				Status:      model.StatusUnavailable,
				Message:     "ports provider not configured",
				CollectedAt: time.Now().UTC(),
			})
			return
		}
		snap, err := providers.Ports.List(ctx)
		if err != nil {
			portsSnap = normalizePortsSnapshot(model.PortsSnapshot{
				Status:      model.StatusUnavailable,
				Message:     err.Error(),
				CollectedAt: time.Now().UTC(),
			})
			return
		}
		portsSnap = normalizePortsSnapshot(snap)
	}()

	go func() {
		defer wg.Done()
		if providers.Tunnels == nil {
			tunnelsSnap = normalizeTunnelsSnapshot(model.TunnelsSnapshot{
				Status:      model.StatusUnavailable,
				Message:     "tunnels provider not configured",
				CollectedAt: time.Now().UTC(),
			})
			return
		}
		snap, err := providers.Tunnels.List(ctx)
		if err != nil {
			tunnelsSnap = normalizeTunnelsSnapshot(model.TunnelsSnapshot{
				Status:      model.StatusUnavailable,
				Message:     err.Error(),
				CollectedAt: time.Now().UTC(),
			})
			return
		}
		tunnelsSnap = normalizeTunnelsSnapshot(snap)
	}()

	go func() {
		defer wg.Done()
		if providers.Net == nil {
			netSnap = normalizeNetSnapshot(model.NetSnapshot{
				Status:      model.StatusUnavailable,
				Message:     "network provider not configured",
				CollectedAt: time.Now().UTC(),
			})
			return
		}
		snap, err := providers.Net.Inspect(ctx)
		if err != nil {
			netSnap = normalizeNetSnapshot(model.NetSnapshot{
				Status:      model.StatusUnavailable,
				Message:     err.Error(),
				CollectedAt: time.Now().UTC(),
			})
			return
		}
		netSnap = normalizeNetSnapshot(snap)
	}()

	go func() {
		defer wg.Done()
		if providers.Docker == nil {
			dockerSnap = normalizeDockerSnapshot(model.DockerSnapshot{
				Status:       model.StatusUnavailable,
				DockerStatus: model.StatusUnavailable,
				BrewStatus:   model.StatusUnavailable,
				Message:      "docker provider not configured",
				CollectedAt:  time.Now().UTC(),
			})
			return
		}
		snap, err := providers.Docker.List(ctx)
		if err != nil {
			dockerSnap = normalizeDockerSnapshot(model.DockerSnapshot{
				Status:       model.StatusUnavailable,
				DockerStatus: model.StatusUnavailable,
				BrewStatus:   model.StatusUnavailable,
				Message:      err.Error(),
				CollectedAt:  time.Now().UTC(),
			})
			return
		}
		dockerSnap = normalizeDockerSnapshot(snap)
	}()

	wg.Wait()

	return model.StatusReport{
		GeneratedAt: now,
		Hostname:    hostname,
		Ports:       portsSnap,
		Tunnels:     tunnelsSnap,
		Network:     netSnap,
		Docker:      dockerSnap,
	}
}

func normalizePortsSnapshot(s model.PortsSnapshot) model.PortsSnapshot {
	if s.Entries == nil {
		s.Entries = []model.PortEntry{}
	}
	if s.Status == "" {
		s.Status = model.StatusAvailable
	}
	return s
}

func normalizeTunnelsSnapshot(s model.TunnelsSnapshot) model.TunnelsSnapshot {
	if s.Configs == nil {
		s.Configs = []model.SSHHostConfig{}
	}
	if s.Active == nil {
		s.Active = []model.ActiveTunnel{}
	}
	for i := range s.Active {
		if s.Active[i].Forwards == nil {
			s.Active[i].Forwards = []model.ForwardSpec{}
		}
	}
	if s.Status == "" {
		s.Status = model.StatusAvailable
	}
	return s
}

func normalizeNetSnapshot(s model.NetSnapshot) model.NetSnapshot {
	if s.Interfaces == nil {
		s.Interfaces = []model.NetworkInterface{}
	}
	if s.Services == nil {
		s.Services = []model.NetworkService{}
	}
	if s.EnvProxies == nil {
		s.EnvProxies = []model.EnvProxy{}
	}
	if s.DNSResolvers == nil {
		s.DNSResolvers = []model.DNSResolver{}
	}
	if s.CustomHosts == nil {
		s.CustomHosts = []model.HostEntry{}
	}
	for i := range s.CustomHosts {
		if s.CustomHosts[i].Hostnames == nil {
			s.CustomHosts[i].Hostnames = []string{}
		}
	}
	if s.Status == "" {
		s.Status = model.StatusAvailable
	}
	return s
}

func normalizeDockerSnapshot(s model.DockerSnapshot) model.DockerSnapshot {
	if s.Containers == nil {
		s.Containers = []model.Container{}
	}
	if s.BrewServices == nil {
		s.BrewServices = []model.BrewService{}
	}
	if s.Status == "" {
		s.Status = model.StatusAvailable
	}
	return s
}
