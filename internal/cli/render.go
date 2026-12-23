package cli

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/penghao/macops/internal/model"
)

func newTabWriter(w io.Writer) *tabwriter.Writer {
	return tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
}

func renderStatusReport(w io.Writer, r model.StatusReport) {
	host := r.Hostname
	if host == "" {
		host = "localhost"
	}
	fmt.Fprintf(w, "macops status  (%s)\n\n", host)

	tw := newTabWriter(w)
	fmt.Fprintln(tw, "DOMAIN\tSTATUS\tSUMMARY")

	// Ports summary
	protectedCount := 0
	for _, e := range r.Ports.Entries {
		if e.Protected {
			protectedCount++
		}
	}
	portsSummary := fmt.Sprintf("%d listening", len(r.Ports.Entries))
	if protectedCount > 0 {
		portsSummary += fmt.Sprintf(" (%d protected)", protectedCount)
	}
	if r.Ports.Message != "" {
		portsSummary += " — " + r.Ports.Message
	}
	fmt.Fprintf(tw, "Ports\t%s\t%s\n", statusLabel(r.Ports.Status), portsSummary)

	// Tunnels summary
	tunnelConfigs, plainHosts := r.Tunnels.SplitConfigs()
	tunnelsSummary := fmt.Sprintf("%d active, %d configured %s",
		len(r.Tunnels.Active), len(tunnelConfigs), pluralize(len(tunnelConfigs), "tunnel", "tunnels"))
	if len(plainHosts) > 0 {
		tunnelsSummary += fmt.Sprintf(" (%d plain SSH %s)", len(plainHosts), pluralize(len(plainHosts), "host", "hosts"))
	}
	if len(r.Tunnels.Conflicts) > 0 {
		tunnelsSummary += fmt.Sprintf(", %d %s", len(r.Tunnels.Conflicts), pluralize(len(r.Tunnels.Conflicts), "conflict", "conflicts"))
	}
	if r.Tunnels.Message != "" {
		tunnelsSummary += " — " + r.Tunnels.Message
	}
	fmt.Fprintf(tw, "Tunnels\t%s\t%s\n", statusLabel(r.Tunnels.Status), tunnelsSummary)

	// Network summary
	proxyCount := countEnabledProxies(r.Network.SystemProxy) + len(r.Network.EnvProxies)
	primaryDNS, _ := r.Network.PrimaryDNSResolvers()
	var netParts []string
	if ifaceSummary := summarizeActiveInterfaces(r.Network.Interfaces); ifaceSummary != "" {
		netParts = append(netParts, ifaceSummary)
	} else {
		netParts = append(netParts, fmt.Sprintf("%d %s", len(r.Network.Services), pluralize(len(r.Network.Services), "service", "services")))
	}
	netParts = append(netParts,
		fmt.Sprintf("%d %s", proxyCount, pluralize(proxyCount, "proxy", "proxies")),
		fmt.Sprintf("%d DNS %s", len(primaryDNS), pluralize(len(primaryDNS), "resolver", "resolvers")),
		fmt.Sprintf("%d custom %s", len(r.Network.CustomHosts), pluralize(len(r.Network.CustomHosts), "host", "hosts")),
	)
	netSummary := strings.Join(netParts, ", ")
	if r.Network.Message != "" {
		netSummary += " — " + r.Network.Message
	}
	fmt.Fprintf(tw, "Network\t%s\t%s\n", statusLabel(r.Network.Status), netSummary)

	// Docker & Brew summary
	runningContainers := 0
	for _, c := range r.Docker.Containers {
		if strings.EqualFold(c.State, "running") {
			runningContainers++
		}
	}
	startedBrew := 0
	for _, b := range r.Docker.BrewServices {
		if strings.EqualFold(b.Status, "started") {
			startedBrew++
		}
	}
	runtime := r.Docker.Runtime
	if runtime == "" {
		runtime = "none"
	}
	dockerSummary := fmt.Sprintf("runtime=%s, %d/%d containers running, %d/%d brew started",
		runtime, runningContainers, len(r.Docker.Containers), startedBrew, len(r.Docker.BrewServices))
	if r.Docker.Message != "" {
		dockerSummary += " — " + r.Docker.Message
	}
	fmt.Fprintf(tw, "Containers\t%s\t%s\n", statusLabel(r.Docker.Status), dockerSummary)

	_ = tw.Flush()

	var warnings []string
	warnings = append(warnings, r.Ports.Warnings...)
	warnings = append(warnings, r.Tunnels.Warnings...)
	warnings = append(warnings, r.Network.Warnings...)
	warnings = append(warnings, r.Docker.Warnings...)
	if len(warnings) > 0 {
		fmt.Fprintln(w)
		for _, warn := range warnings {
			fmt.Fprintf(w, "WARN: %s\n", warn)
		}
	}
}

func renderPortsSnapshot(w io.Writer, s model.PortsSnapshot, filterQuery string) {
	q := strings.TrimSpace(filterQuery)
	if q != "" {
		fmt.Fprintf(w, "Ports [%s] (%d listening, filter: %q)\n", statusLabel(s.Status), len(s.Entries), q)
	} else {
		fmt.Fprintf(w, "Ports [%s] (%d listening)\n", statusLabel(s.Status), len(s.Entries))
	}
	if s.Message != "" {
		fmt.Fprintf(w, "Note: %s\n", s.Message)
	}
	for _, warn := range s.Warnings {
		fmt.Fprintf(w, "WARN: %s\n", warn)
	}
	if len(s.Entries) == 0 {
		if q != "" {
			fmt.Fprintf(w, "No listening ports matching %q.\n", q)
		} else {
			fmt.Fprintln(w, "No listening ports found.")
		}
		return
	}
	fmt.Fprintln(w)
	tw := newTabWriter(w)
	fmt.Fprintln(tw, "PORT\tPROTO\tADDR\tPID\tPROCESS\tSERVICE\tPROJECT\tUSER\tFLAGS")
	for _, e := range s.Entries {
		proto := strings.ToUpper(strings.TrimSpace(e.Protocol))
		if proto == "" {
			proto = "TCP"
		}
		project := e.GitRepo
		if project == "" {
			project = e.Project
		}
		if project == "" {
			project = "-"
		}
		svc := fallbackDash(e.Service)
		flags := "-"
		if e.Protected {
			flags = "PROTECTED"
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\t%d\t%s\t%s\t%s\t%s\t%s\n",
			e.Port, proto, fallbackDash(e.Address), e.PID, fallbackDash(e.ProcessName),
			svc, project, fallbackDash(e.User), flags)
	}
	_ = tw.Flush()
}

func renderTunnelsSnapshot(w io.Writer, s model.TunnelsSnapshot, showAll bool) {
	tunnelConfigs, plainHosts := s.SplitConfigs()
	fmt.Fprintf(w, "Tunnels [%s] (%d active, %d configured %s)\n",
		statusLabel(s.Status), len(s.Active), len(tunnelConfigs), pluralize(len(tunnelConfigs), "tunnel", "tunnels"))
	if s.Message != "" {
		fmt.Fprintf(w, "Note: %s\n", s.Message)
	}
	for _, warn := range s.Warnings {
		fmt.Fprintf(w, "WARN: %s\n", warn)
	}

	fmt.Fprintln(w, "\nActive Tunnels:")
	if len(s.Active) == 0 {
		fmt.Fprintln(w, "  (none)")
	} else {
		tw := newTabWriter(w)
		fmt.Fprintln(tw, "PID\tALIAS\tFORWARDS\tUSER\tELAPSED")
		for _, t := range s.Active {
			fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\n",
				t.PID, fallbackDash(t.HostAlias), formatForwards(t.Forwards),
				fallbackDash(t.User), fallbackDash(t.Elapsed))
		}
		_ = tw.Flush()
	}

	fmt.Fprintln(w, "\nConfigured Tunnels:")
	if len(tunnelConfigs) == 0 {
		fmt.Fprintln(w, "  (none)")
	} else {
		tw := newTabWriter(w)
		fmt.Fprintln(tw, "ALIAS\tHOSTNAME\tUSER\tPROXYJUMP\tFORWARDS")
		for _, c := range tunnelConfigs {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n",
				c.Alias, fallbackDash(c.HostName), fallbackDash(c.User),
				fallbackDash(c.ProxyJump), formatForwards(c.Forwards))
		}
		_ = tw.Flush()
	}

	if len(plainHosts) > 0 {
		if showAll {
			fmt.Fprintln(w, "\nPlain SSH Hosts (no port forwards):")
			tw := newTabWriter(w)
			fmt.Fprintln(tw, "ALIAS\tHOSTNAME\tUSER\tPROXYJUMP")
			for _, c := range plainHosts {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n",
					c.Alias, fallbackDash(c.HostName), fallbackDash(c.User), fallbackDash(c.ProxyJump))
			}
			_ = tw.Flush()
		} else {
			fmt.Fprintf(w, "\nNote: %d plain SSH %s without port forwards hidden (use --all to show).\n",
				len(plainHosts), pluralize(len(plainHosts), "host", "hosts"))
		}
	}

	if len(s.Conflicts) > 0 {
		fmt.Fprintln(w, "\nPort Conflicts:")
		tw := newTabWriter(w)
		fmt.Fprintln(tw, "PORT\tTUNNEL\tPID\tPROCESS\tREASON")
		for _, c := range s.Conflicts {
			fmt.Fprintf(tw, "%d\t%s\t%d\t%s\t%s\n",
				c.Port, fallbackDash(c.TunnelAlias), c.PID, fallbackDash(c.ProcessName), c.Reason)
		}
		_ = tw.Flush()
	}
}

func renderNetSnapshot(w io.Writer, s model.NetSnapshot, showAll bool) {
	fmt.Fprintf(w, "Network [%s]\n", statusLabel(s.Status))
	if s.Message != "" {
		fmt.Fprintf(w, "Note: %s\n", s.Message)
	}
	for _, warn := range s.Warnings {
		fmt.Fprintf(w, "WARN: %s\n", warn)
	}

	if len(s.Interfaces) > 0 {
		fmt.Fprintln(w, "\nActive Interfaces:")
		tw := newTabWriter(w)
		fmt.Fprintln(tw, "INTERFACE\tKIND\tIPV4\tIPV6")
		for _, iface := range s.Interfaces {
			kind := fallbackDash(iface.Kind)
			if iface.IsVPN {
				kind = "vpn"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n",
				iface.Name, kind, fallbackDash(strings.Join(iface.IPv4, ", ")), fallbackDash(strings.Join(iface.IPv6, ", ")))
		}
		_ = tw.Flush()
	}

	fmt.Fprintln(w, "\nNetwork Services:")
	if len(s.Services) == 0 {
		fmt.Fprintln(w, "  (none)")
	} else {
		tw := newTabWriter(w)
		fmt.Fprintln(tw, "SERVICE\tSTATE")
		for _, svc := range s.Services {
			state := "enabled"
			if svc.Disabled {
				state = "disabled"
			}
			fmt.Fprintf(tw, "%s\t%s\n", svc.Name, state)
		}
		_ = tw.Flush()
	}

	fmt.Fprintln(w, "\nSystem Proxy:")
	tw := newTabWriter(w)
	fmt.Fprintln(tw, "PROTOCOL\tENABLED\tENDPOINT")
	fmt.Fprintf(tw, "HTTP\t%t\t%s\n", s.SystemProxy.HTTP.Enabled, formatProxyEndpoint(s.SystemProxy.HTTP))
	fmt.Fprintf(tw, "HTTPS\t%t\t%s\n", s.SystemProxy.HTTPS.Enabled, formatProxyEndpoint(s.SystemProxy.HTTPS))
	fmt.Fprintf(tw, "SOCKS\t%t\t%s\n", s.SystemProxy.SOCKS.Enabled, formatProxyEndpoint(s.SystemProxy.SOCKS))
	if s.SystemProxy.PACEnabled {
		fmt.Fprintf(tw, "PAC\ttrue\t%s\n", fallbackDash(s.SystemProxy.PACURL))
	}
	_ = tw.Flush()

	if len(s.EnvProxies) > 0 {
		fmt.Fprintln(w, "\nEnvironment Proxies:")
		tw = newTabWriter(w)
		fmt.Fprintln(tw, "VARIABLE\tVALUE")
		for _, ep := range s.EnvProxies {
			fmt.Fprintf(tw, "%s\t%s\n", ep.Key, ep.Value)
		}
		_ = tw.Flush()
	}

	resolvers := s.DNSResolvers
	hiddenDNS := 0
	if !showAll {
		resolvers, hiddenDNS = s.PrimaryDNSResolvers()
	}

	fmt.Fprintln(w, "\nDNS Resolvers:")
	if len(resolvers) == 0 {
		fmt.Fprintln(w, "  (none)")
	} else {
		tw = newTabWriter(w)
		fmt.Fprintln(tw, "#\tDOMAIN\tNAMESERVERS\tREACHABLE")
		for _, d := range resolvers {
			ns := strings.Join(d.Nameservers, ", ")
			fmt.Fprintf(tw, "%d\t%s\t%s\t%t\n", d.Index, fallbackDash(d.Domain), fallbackDash(ns), d.Reachable)
		}
		_ = tw.Flush()
	}
	if hiddenDNS > 0 {
		fmt.Fprintf(w, "Note: %d system mDNS/ARPA %s hidden (use --all to show).\n",
			hiddenDNS, pluralize(hiddenDNS, "resolver", "resolvers"))
	}

	if len(s.CustomHosts) > 0 {
		fmt.Fprintln(w, "\nCustom /etc/hosts:")
		tw = newTabWriter(w)
		fmt.Fprintln(tw, "IP\tHOSTNAMES\tCOMMENT")
		for _, h := range s.CustomHosts {
			fmt.Fprintf(tw, "%s\t%s\t%s\n", h.IP, strings.Join(h.Hostnames, ", "), fallbackDash(h.Comment))
		}
		_ = tw.Flush()
	}
}

func renderConnectivityCheck(w io.Writer, c model.ConnectivityCheck) {
	status := "REACHABLE"
	if !c.Reachable {
		status = "UNREACHABLE"
	}
	fmt.Fprintf(w, "%s  %s  (%dms)\n", status, c.Target, c.LatencyMs)
	if c.Error != "" {
		fmt.Fprintf(w, "detail: %s\n", c.Error)
	}
}

func renderDockerSnapshot(w io.Writer, s model.DockerSnapshot) {
	runtime := s.Runtime
	if runtime == "" {
		runtime = "none"
	}
	fmt.Fprintf(w, "Containers & Services [%s] (runtime: %s)\n", statusLabel(s.Status), runtime)
	if s.Message != "" {
		fmt.Fprintf(w, "Note: %s\n", s.Message)
	}
	for _, warn := range s.Warnings {
		fmt.Fprintf(w, "WARN: %s\n", warn)
	}

	fmt.Fprintf(w, "\nContainers [%s]:", statusLabel(s.DockerStatus))
	if s.DockerMessage != "" {
		fmt.Fprintf(w, " %s", s.DockerMessage)
	}
	fmt.Fprintln(w)
	if len(s.Containers) == 0 {
		fmt.Fprintln(w, "  (none)")
	} else {
		tw := newTabWriter(w)
		fmt.Fprintln(tw, "NAME\tIMAGE\tSTATE\tSTATUS\tPORTS\tPROJECT")
		for _, c := range s.Containers {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n",
				c.Name, fallbackDash(c.Image), fallbackDash(c.State),
				fallbackDash(c.Status), formatPortMappings(c.Ports), fallbackDash(c.ComposeProject))
		}
		_ = tw.Flush()
	}

	fmt.Fprintf(w, "\nHomebrew Services [%s]:", statusLabel(s.BrewStatus))
	if s.BrewMessage != "" {
		fmt.Fprintf(w, " %s", s.BrewMessage)
	}
	fmt.Fprintln(w)
	if len(s.BrewServices) == 0 {
		fmt.Fprintln(w, "  (none)")
	} else {
		tw := newTabWriter(w)
		fmt.Fprintln(tw, "NAME\tSTATUS\tPID\tUSER")
		for _, b := range s.BrewServices {
			pid := "-"
			if b.PID > 0 {
				pid = fmt.Sprintf("%d", b.PID)
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n",
				b.Name, fallbackDash(b.Status), pid, fallbackDash(b.User))
		}
		_ = tw.Flush()
	}
}

func renderActionResult(w io.Writer, res model.ActionResult) {
	prefix := "OK"
	if !res.Succeeded {
		prefix = "FAILED"
	}
	if res.DryRun {
		prefix = "[DRY-RUN]"
	}
	summary := res.Summary
	if summary == "" {
		summary = fmt.Sprintf("%s %s", res.Action, res.Target)
	}
	fmt.Fprintf(w, "%s %s\n", prefix, summary)
	if len(res.CommandLine) > 0 {
		fmt.Fprintf(w, "command: %s\n", formatCommandLine(res.CommandLine))
	}
	if res.RequiresSudo {
		fmt.Fprintln(w, "note: requires sudo for full effect")
	}
	for _, warn := range res.Warnings {
		fmt.Fprintf(w, "WARN: %s\n", warn)
	}
}

func statusLabel(a model.Availability) string {
	switch a {
	case model.StatusAvailable:
		return "OK"
	case model.StatusDegraded:
		return "WARN"
	case model.StatusUnavailable:
		return "OFF"
	default:
		return "UNKNOWN"
	}
}

func fallbackDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

func formatForwards(fwds []model.ForwardSpec) string {
	if len(fwds) == 0 {
		return "-"
	}
	parts := make([]string, 0, len(fwds))
	for _, f := range fwds {
		if f.Raw != "" {
			parts = append(parts, f.Raw)
			continue
		}
		switch f.Type {
		case model.ForwardDynamic:
			parts = append(parts, fmt.Sprintf("D:%d", f.BindPort))
		case model.ForwardRemote:
			parts = append(parts, fmt.Sprintf("R:%d->%s:%d", f.BindPort, f.TargetHost, f.TargetPort))
		default:
			parts = append(parts, fmt.Sprintf("L:%d->%s:%d", f.BindPort, f.TargetHost, f.TargetPort))
		}
	}
	return strings.Join(parts, ", ")
}

func pluralize(n int, singular, plural string) string {
	if n == 1 {
		return singular
	}
	return plural
}

func formatCommandLine(parts []string) string {
	if len(parts) == 0 {
		return ""
	}
	hasCompound := false
	hasJoiner := false
	for _, p := range parts {
		if p == "&&" || p == ";" {
			hasJoiner = true
		}
		if strings.Contains(strings.TrimSpace(p), " ") {
			hasCompound = true
		}
	}
	if hasCompound && !hasJoiner && len(parts) > 1 {
		return strings.Join(parts, " && ")
	}
	return strings.Join(parts, " ")
}

func summarizeActiveInterfaces(ifaces []model.NetworkInterface) string {
	if len(ifaces) == 0 {
		return ""
	}
	var parts []string
	for _, iface := range ifaces {
		addr := ""
		if len(iface.IPv4) > 0 {
			addr = iface.IPv4[0]
		} else if len(iface.IPv6) > 0 {
			addr = iface.IPv6[0]
		}
		if iface.IsVPN {
			if addr != "" {
				parts = append(parts, fmt.Sprintf("VPN %s (%s)", iface.Name, addr))
			} else {
				parts = append(parts, fmt.Sprintf("VPN %s", iface.Name))
			}
		} else if addr != "" {
			parts = append(parts, fmt.Sprintf("%s %s", iface.Name, addr))
		}
		if len(parts) >= 2 {
			break
		}
	}
	return strings.Join(parts, ", ")
}

func formatProxyEndpoint(ep model.ProxyEndpoint) string {
	if !ep.Enabled || ep.Host == "" {
		return "-"
	}
	if ep.Port > 0 {
		return fmt.Sprintf("%s:%d", ep.Host, ep.Port)
	}
	return ep.Host
}

func countEnabledProxies(sp model.SystemProxy) int {
	n := 0
	if sp.HTTP.Enabled {
		n++
	}
	if sp.HTTPS.Enabled {
		n++
	}
	if sp.SOCKS.Enabled {
		n++
	}
	if sp.PACEnabled {
		n++
	}
	return n
}

func formatPortMappings(ports []model.PortMapping) string {
	if len(ports) == 0 {
		return "-"
	}
	parts := make([]string, 0, len(ports))
	for _, p := range ports {
		if p.HostPort > 0 {
			parts = append(parts, fmt.Sprintf("%d->%d/%s", p.HostPort, p.ContainerPort, p.Protocol))
		} else if p.ContainerPort > 0 {
			parts = append(parts, fmt.Sprintf("%d/%s", p.ContainerPort, p.Protocol))
		} else if p.Raw != "" {
			parts = append(parts, p.Raw)
		}
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, ", ")
}
