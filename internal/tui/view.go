package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/penghao/macops/internal/model"
)

// View renders the full-width minimalist engineering TUI.
func (m *Model) View() string {
	width := m.width
	if width < 40 {
		width = 40
	}
	height := m.height
	if height < 12 {
		height = 12
	}

	if m.showHelp {
		return m.renderHelpOverlay(width, height)
	}
	if m.showLogs {
		return m.renderLogsOverlay(width, height)
	}
	if m.showNetCheck {
		return m.renderNetCheckOverlay(width, height)
	}

	header := m.renderHeader(width)
	tabs := m.renderTabs(width)
	filterBar := m.renderFilterBar(width)
	footer := m.renderFooter(width)
	banner := m.renderBanner(width)

	// Calculate remaining vertical budget for body content so layout stays clean.
	usedLines := lipgloss.Height(header) + lipgloss.Height(tabs) + 2 + lipgloss.Height(footer)
	if filterBar != "" {
		usedLines += lipgloss.Height(filterBar)
	}
	if banner != "" {
		usedLines += lipgloss.Height(banner)
	}
	bodyHeight := height - usedLines
	if bodyHeight < 4 {
		bodyHeight = 4
	}

	var body string
	switch m.activeTab {
	case TabOverview:
		body = m.renderOverview(width, bodyHeight)
	case TabPorts:
		body = m.renderPorts(width, bodyHeight)
	case TabTunnels:
		body = m.renderTunnels(width, bodyHeight)
	case TabNetwork:
		body = m.renderNetwork(width, bodyHeight)
	case TabContainers:
		body = m.renderContainers(width, bodyHeight)
	}

	sections := []string{
		header,
		tabs,
		horizontalRule(width),
	}
	if filterBar != "" {
		sections = append(sections, filterBar)
	}
	sections = append(sections, body)
	if banner != "" {
		sections = append(sections, banner)
	}
	sections = append(sections, horizontalRule(width), footer)

	return strings.Join(sections, "\n")
}

func (m *Model) renderHeader(width int) string {
	left := styleBrand.Render("macops") + " " + styleMuted.Render(m.version+" · "+m.hostname)
	if m.dryRun {
		left += "  " + stylePillDryRun.Render("[DRY-RUN]")
	}

	rightParts := []string{}
	if m.autoRefreshPaused {
		rightParts = append(rightParts, stylePillWarn.Render("[PAUSED]"))
	} else {
		rightParts = append(rightParts, stylePillOK.Render("[auto "+formatRefreshInterval(m.refreshInterval)+"]"))
	}
	if m.isLoading() {
		rightParts = append(rightParts, stylePillWarn.Render("syncing…"))
	} else if !m.lastUpdated.IsZero() {
		rightParts = append(rightParts, styleMuted.Render("updated "+m.lastUpdated.Format("15:04:05")))
	}
	right := strings.Join(rightParts, " ")

	gap := width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		gap = 1
	}
	return left + strings.Repeat(" ", gap) + right
}

func (m *Model) renderTabs(width int) string {
	labels := []struct {
		tab Tab
		key string
	}{
		{TabOverview, "1"},
		{TabPorts, "2"},
		{TabTunnels, "3"},
		{TabNetwork, "4"},
		{TabContainers, "5"},
	}

	parts := make([]string, 0, len(labels))
	for _, l := range labels {
		text := fmt.Sprintf("%s %s", l.key, l.tab.Name())
		if l.tab == m.activeTab {
			parts = append(parts, styleTabActive.Render(text))
		} else {
			parts = append(parts, styleTabInactive.Render(text))
		}
	}
	line := strings.Join(parts, " ")
	if lipgloss.Width(line) > width {
		return truncateCell(strings.Join([]string{"1:Ovw", "2:Prt", "3:Tun", "4:Net", "5:Cnt"}, " "), width)
	}
	return line
}

func (m *Model) renderFilterBar(width int) string {
	if m.activeTab == TabOverview {
		return ""
	}
	q := m.filters[m.activeTab]
	if !m.filtering && q == "" {
		return ""
	}
	cursor := ""
	if m.filtering {
		cursor = "▌"
	}
	label := styleKey.Render("filter:") + " " + styleText.Render(q+cursor)
	hint := styleMuted.Render("  [enter] apply  [esc] clear")
	line := label + hint
	if lipgloss.Width(line) > width {
		return label
	}
	return line
}

func (m *Model) renderBanner(width int) string {
	boxWidth := width - 2
	if boxWidth < 20 {
		boxWidth = 20
	}
	if m.confirm != nil {
		style := styleConfirmBox.Width(boxWidth)
		if m.confirm.kind == confirmKillForce {
			style = styleDangerBox.Width(boxWidth)
		}
		return style.Render(m.confirm.prompt)
	}
	if m.notice.text == "" {
		return ""
	}
	// Reserve 2 display columns for the "✗ " / "! " / "• " prefix so the notice stays on 1 line.
	maxMsg := width - 2
	if maxMsg < 1 {
		maxMsg = 1
	}
	msg := truncatePlain(strings.TrimSpace(m.notice.text), maxMsg)
	switch m.notice.level {
	case noticeError:
		return styleNoticeErr.Render("✗ " + msg)
	case noticeWarn:
		return styleNoticeWarn.Render("! " + msg)
	default:
		return styleNoticeOK.Render("• " + msg)
	}
}

func (m *Model) renderFooter(width int) string {
	actionHint := "action"
	switch m.activeTab {
	case TabPorts:
		actionHint = "kill"
	case TabTunnels:
		actionHint = "start/stop"
	case TabNetwork:
		actionHint = "dns-flush"
	case TabContainers:
		actionHint = "start/stop"
	}

	items := []string{
		styleKey.Render("1-5/tab") + " " + styleMuted.Render("tabs"),
		styleKey.Render("j/k") + " " + styleMuted.Render("move"),
	}
	if m.activeTab != TabOverview {
		items = append(items,
			styleKey.Render("enter")+" "+styleMuted.Render("detail"),
			styleKey.Render("/")+" "+styleMuted.Render("filter"),
			styleKey.Render("x")+" "+styleMuted.Render(actionHint),
		)
	}
	switch m.activeTab {
	case TabPorts:
		items = append(items,
			styleKey.Render("o")+" "+styleMuted.Render("open"),
			styleKey.Render("c")+" "+styleMuted.Render("copy"),
		)
	case TabTunnels:
		label := "all hosts"
		if m.showAllHosts {
			label = "tunnels only"
		}
		items = append(items,
			styleKey.Render("o")+" "+styleMuted.Render("open"),
			styleKey.Render("c")+" "+styleMuted.Render("copy"),
			styleKey.Render("a")+" "+styleMuted.Render(label),
		)
	case TabNetwork:
		label := "all DNS"
		if m.showAllDNS {
			label = "primary DNS"
		}
		items = append(items,
			styleKey.Render("n")+" "+styleMuted.Render("net-check"),
			styleKey.Render("c")+" "+styleMuted.Render("copy"),
			styleKey.Render("a")+" "+styleMuted.Render(label),
		)
	case TabContainers:
		items = append(items,
			styleKey.Render("l/f")+" "+styleMuted.Render("logs/follow"),
			styleKey.Render("c")+" "+styleMuted.Render("copy"),
		)
	default:
		items = append(items, styleKey.Render("n")+" "+styleMuted.Render("net-check"))
	}
	pauseLabel := "pause"
	if m.autoRefreshPaused {
		pauseLabel = "resume"
	}
	items = append(items,
		styleKey.Render("p")+" "+styleMuted.Render(pauseLabel),
		styleKey.Render("r")+" "+styleMuted.Render("sync"),
		styleKey.Render("?")+" "+styleMuted.Render("help"),
		styleKey.Render("q")+" "+styleMuted.Render("quit"),
	)

	line := strings.Join(items, "  ")
	if lipgloss.Width(line) > width {
		compact := styleKey.Render("1-5") + " tabs " + styleKey.Render("j/k") + " mv " +
			styleKey.Render("/") + " flt " + styleKey.Render("x") + " act"
		switch m.activeTab {
		case TabPorts:
			compact += " " + styleKey.Render("o") + " open " + styleKey.Render("c") + " copy"
		case TabTunnels:
			compact += " " + styleKey.Render("o") + " open " + styleKey.Render("c") + " copy " + styleKey.Render("a") + " all"
		case TabNetwork:
			compact += " " + styleKey.Render("n") + " chk " + styleKey.Render("c") + " copy " + styleKey.Render("a") + " all"
		case TabContainers:
			compact += " " + styleKey.Render("l/f") + " logs " + styleKey.Render("c") + " copy"
		}
		compact += " " + styleKey.Render("p") + " " + pauseLabel + " " + styleKey.Render("?") + " help " + styleKey.Render("q") + " quit"
		if lipgloss.Width(compact) > width {
			return styleMuted.Render(truncatePlain("1-5 tabs | j/k | x | o/c/n | p | ? | q", width))
		}
		return compact
	}
	return line
}

func (m *Model) renderOverview(width, bodyHeight int) string {
	protectedCount := 0
	for _, e := range m.ports.Entries {
		if e.Protected {
			protectedCount++
		}
	}
	portsLine := fmt.Sprintf("%d listening %s", len(m.ports.Entries), pluralize(len(m.ports.Entries), "socket", "sockets"))
	if protectedCount > 0 {
		portsLine += fmt.Sprintf(" · %d protected", protectedCount)
	}
	if m.ports.Message != "" {
		portsLine += "\n" + styleMuted.Render(m.ports.Message)
	}

	tunnelConfigs, plainHosts := m.tunnels.SplitConfigs()
	tunnelsLine := fmt.Sprintf("%d active · %d configured %s",
		len(m.tunnels.Active), len(tunnelConfigs), pluralize(len(tunnelConfigs), "tunnel", "tunnels"))
	if len(plainHosts) > 0 {
		tunnelsLine += styleMuted.Render(fmt.Sprintf(" (%d plain %s)", len(plainHosts), pluralize(len(plainHosts), "host", "hosts")))
	}
	if len(m.tunnels.Conflicts) > 0 {
		tunnelsLine += " · " + styleNoticeWarn.Render(fmt.Sprintf("%d %s", len(m.tunnels.Conflicts), pluralize(len(m.tunnels.Conflicts), "conflict", "conflicts")))
	}
	if m.tunnels.Message != "" {
		tunnelsLine += "\n" + styleMuted.Render(m.tunnels.Message)
	}

	proxyEnabled := 0
	if m.net.SystemProxy.HTTP.Enabled {
		proxyEnabled++
	}
	if m.net.SystemProxy.HTTPS.Enabled {
		proxyEnabled++
	}
	if m.net.SystemProxy.SOCKS.Enabled {
		proxyEnabled++
	}
	if m.net.SystemProxy.PACEnabled {
		proxyEnabled++
	}
	primaryDNS, _ := m.net.PrimaryDNSResolvers()
	netFirstLine := summarizeOverviewInterfaces(m.net.Interfaces)
	if netFirstLine == "" {
		netFirstLine = fmt.Sprintf("%d %s", len(m.net.Services), pluralize(len(m.net.Services), "service", "services"))
	}
	netLine := fmt.Sprintf("%s · %d sys / %d env %s\n%d DNS %s · %d custom %s",
		netFirstLine, proxyEnabled, len(m.net.EnvProxies), pluralize(proxyEnabled+len(m.net.EnvProxies), "proxy", "proxies"),
		len(primaryDNS), pluralize(len(primaryDNS), "resolver", "resolvers"),
		len(m.net.CustomHosts), pluralize(len(m.net.CustomHosts), "host", "hosts"))
	if m.net.Message != "" {
		netLine += "\n" + styleMuted.Render(m.net.Message)
	}

	running := 0
	for _, c := range m.docker.Containers {
		if strings.EqualFold(c.State, "running") {
			running++
		}
	}
	startedBrew := 0
	for _, b := range m.docker.BrewServices {
		if strings.EqualFold(b.Status, "started") {
			startedBrew++
		}
	}
	runtime := m.docker.Runtime
	if runtime == "" {
		runtime = "none"
	}
	dockerLine := fmt.Sprintf("runtime: %s\n%d/%d containers running · %d/%d brew started",
		runtime, running, len(m.docker.Containers), startedBrew, len(m.docker.BrewServices))
	if m.docker.Message != "" {
		dockerLine += "\n" + styleMuted.Render(m.docker.Message)
	}

	// Two-column layout on wider screens, stacked on narrow terminals.
	if width >= 84 {
		cardW := (width - 6) / 2
		c1 := styleCard.Width(cardW).Render(fmt.Sprintf("%s  %s\n%s", styleText.Bold(true).Render("2 · Ports"), statusPill(m.ports.Status), portsLine))
		c2 := styleCard.Width(cardW).Render(fmt.Sprintf("%s  %s\n%s", styleText.Bold(true).Render("3 · Tunnels"), statusPill(m.tunnels.Status), tunnelsLine))
		c3 := styleCard.Width(cardW).Render(fmt.Sprintf("%s  %s\n%s", styleText.Bold(true).Render("4 · Network"), statusPill(m.net.Status), netLine))
		c4 := styleCard.Width(cardW).Render(fmt.Sprintf("%s  %s\n%s", styleText.Bold(true).Render("5 · Containers"), statusPill(m.docker.Status), dockerLine))
		row1 := lipgloss.JoinHorizontal(lipgloss.Top, c1, "  ", c2)
		row2 := lipgloss.JoinHorizontal(lipgloss.Top, c3, "  ", c4)
		out := row1 + "\n" + row2
		if warns := m.collectWarnings(); len(warns) > 0 && bodyHeight > 10 {
			out += "\n" + styleNoticeWarn.Render("Warnings: "+strings.Join(warns, " | "))
		}
		return out
	}

	cardW := width - 2
	cards := []string{
		styleCard.Width(cardW).Render(fmt.Sprintf("2 · Ports %s  %s", statusPill(m.ports.Status), truncatePlain(strings.ReplaceAll(portsLine, "\n", " · "), cardW-20))),
		styleCard.Width(cardW).Render(fmt.Sprintf("3 · Tunnels %s  %s", statusPill(m.tunnels.Status), truncatePlain(strings.ReplaceAll(tunnelsLine, "\n", " · "), cardW-22))),
		styleCard.Width(cardW).Render(fmt.Sprintf("4 · Network %s  %s", statusPill(m.net.Status), truncatePlain(strings.ReplaceAll(netLine, "\n", " · "), cardW-22))),
		styleCard.Width(cardW).Render(fmt.Sprintf("5 · Containers %s  %s", statusPill(m.docker.Status), truncatePlain(strings.ReplaceAll(dockerLine, "\n", " · "), cardW-25))),
	}
	return strings.Join(cards, "\n")
}

func (m *Model) renderPorts(width, bodyHeight int) string {
	entries := m.filteredPorts()
	metaPrefix := fmt.Sprintf("Ports %s  %d/%d listening", statusPill(m.ports.Status), len(entries), len(m.ports.Entries))
	warnText := ""
	if len(m.ports.Warnings) > 0 {
		warnText = "WARN: " + m.ports.Warnings[0]
	}
	meta := renderMetaLine(metaPrefix, m.ports.Message, warnText, width)

	if len(entries) == 0 {
		return meta + "\n\n" + styleMuted.Render("  No matching listening ports.")
	}

	// Responsive column allocation: PORT(6) PROTO(5) PID(7) PROCESS(flex) SERVICE(10) PROJECT(flex) FLAG(10)
	colPort := 6
	colProto := 5
	colPID := 7
	colFlag := 10
	colSvc := 10
	if width < 76 {
		colSvc = 0
	}
	fixed := 2 + colPort + 1 + colProto + 1 + colPID + 1 + colFlag + 3
	if colSvc > 0 {
		fixed += colSvc + 1
	}
	rem := width - fixed
	if rem < 16 {
		rem = 16
	}
	colProc := rem / 2
	colProj := rem - colProc

	var headerCells []string
	headerCells = append(headerCells,
		"  "+truncateCell("PORT", colPort),
		truncateCell("PROTO", colProto),
		truncateCell("PID", colPID),
		truncateCell("PROCESS", colProc),
	)
	if colSvc > 0 {
		headerCells = append(headerCells, truncateCell("SERVICE", colSvc))
	}
	headerCells = append(headerCells, truncateCell("PROJECT", colProj), truncateCell("FLAG", colFlag))
	lines := []string{meta, styleTableHeader.Render(strings.Join(headerCells, " "))}

	cursor := clampInt(m.cursors[TabPorts], 0, len(entries)-1)
	drawer := ""
	drawerHeight := 0
	if m.showDetail {
		drawer = renderPortDetailDrawer(entries[cursor], width)
		drawerHeight = lipgloss.Height(drawer)
	}

	maxRows := bodyHeight - len(lines) - drawerHeight
	if maxRows < 1 {
		maxRows = 1
	}
	start, end := windowSlice(cursor, len(entries), maxRows)

	for i := start; i < end; i++ {
		e := entries[i]
		prefix := "  "
		if i == cursor {
			prefix = "▸ "
		}
		proto := strings.ToUpper(strings.TrimSpace(e.Protocol))
		if proto == "" {
			proto = "TCP"
		}
		proj := e.GitRepo
		if proj == "" {
			proj = e.Project
		}
		if proj == "" {
			proj = "-"
		}
		svc := e.Service
		if svc == "" {
			svc = "-"
		}
		flagText := "-"
		if e.Protected {
			flagText = "PROTECTED"
		}

		cells := []string{
			prefix + truncateCell(fmt.Sprintf("%d", e.Port), colPort),
			truncateCell(proto, colProto),
			truncateCell(fmt.Sprintf("%d", e.PID), colPID),
			truncateCell(e.ProcessName, colProc),
		}
		if colSvc > 0 {
			cells = append(cells, truncateCell(svc, colSvc))
		}
		cells = append(cells, truncateCell(proj, colProj))

		rowStr := strings.Join(cells, " ") + " "
		if i == cursor {
			lines = append(lines, styleCursorRow.Render(rowStr+truncateCell(flagText, colFlag)))
		} else {
			flagCell := truncateCell(flagText, colFlag)
			if e.Protected {
				flagCell = stylePillProtected.Render(flagCell)
			} else {
				flagCell = styleMuted.Render(flagCell)
			}
			lines = append(lines, styleText.Render(rowStr)+flagCell)
		}
	}

	if drawer != "" {
		lines = append(lines, drawer)
	}
	return strings.Join(lines, "\n")
}

func (m *Model) renderTunnels(width, bodyHeight int) string {
	rows := m.filteredTunnels()
	tunnelConfigs, plainHosts := m.tunnels.SplitConfigs()
	metaPrefix := fmt.Sprintf("Tunnels %s  %d active · %d configured %s",
		statusPill(m.tunnels.Status), len(m.tunnels.Active), len(tunnelConfigs), pluralize(len(tunnelConfigs), "tunnel", "tunnels"))
	noteText := m.tunnels.Message
	if len(plainHosts) > 0 {
		plainNote := fmt.Sprintf("%d plain SSH %s hidden (press a)", len(plainHosts), pluralize(len(plainHosts), "host", "hosts"))
		if m.showAllHosts {
			plainNote = fmt.Sprintf("showing %d plain SSH %s (press a)", len(plainHosts), pluralize(len(plainHosts), "host", "hosts"))
		}
		if noteText != "" {
			noteText += " · " + plainNote
		} else {
			noteText = plainNote
		}
	}
	warnText := ""
	if len(m.tunnels.Conflicts) > 0 {
		warnText = fmt.Sprintf("CONFLICTS: %d", len(m.tunnels.Conflicts))
	}
	meta := renderMetaLine(metaPrefix, noteText, warnText, width)

	lines := []string{meta}
	if len(m.tunnels.Conflicts) > 0 {
		c := m.tunnels.Conflicts[0]
		lines = append(lines, styleNoticeWarn.Render(truncatePlain(
			fmt.Sprintf("Port conflict :%d (%s) — %s", c.Port, c.TunnelAlias, c.Reason), width)))
	}

	if len(rows) == 0 {
		emptyMsg := "  No active or configured SSH port-forwarding tunnels."
		if len(plainHosts) > 0 && !m.showAllHosts {
			emptyMsg += fmt.Sprintf(" (%d plain SSH %s hidden; press 'a' to show)", len(plainHosts), pluralize(len(plainHosts), "host", "hosts"))
		}
		lines = append(lines, "", styleMuted.Render(truncatePlain(emptyMsg, width)))
		return strings.Join(lines, "\n")
	}

	colKind := 8
	colPID := 7
	rem := width - (2 + colKind + 1 + colPID + 4)
	if rem < 18 {
		rem = 18
	}
	colAlias := rem / 3
	colDetail := rem - colAlias

	header := "  " + strings.Join([]string{
		truncateCell("KIND", colKind),
		truncateCell("PID", colPID),
		truncateCell("ALIAS", colAlias),
		truncateCell("FORWARDS / TARGET", colDetail),
	}, " ")
	lines = append(lines, styleTableHeader.Render(header))

	cursor := clampInt(m.cursors[TabTunnels], 0, len(rows)-1)
	drawer := ""
	drawerHeight := 0
	if m.showDetail {
		drawer = renderTunnelDetailDrawer(rows[cursor], width)
		drawerHeight = lipgloss.Height(drawer)
	}

	maxRows := bodyHeight - len(lines) - drawerHeight
	if maxRows < 1 {
		maxRows = 1
	}
	start, end := windowSlice(cursor, len(rows), maxRows)

	for i := start; i < end; i++ {
		r := rows[i]
		prefix := "  "
		if i == cursor {
			prefix = "▸ "
		}
		var kind, pidStr, alias, detail string
		if r.isActive {
			kind = "ACTIVE"
			pidStr = fmt.Sprintf("%d", r.active.PID)
			alias = r.active.HostAlias
			if alias == "" {
				alias = "-"
			}
			detail = summarizeForwards(r.active.Forwards)
		} else {
			if r.config.HasForwards() {
				kind = "TUNNEL"
			} else {
				kind = "HOST"
			}
			pidStr = "-"
			alias = r.config.Alias
			detail = r.config.HostName
			if fwds := summarizeForwards(r.config.Forwards); fwds != "-" {
				if detail != "" {
					detail += " (" + fwds + ")"
				} else {
					detail = fwds
				}
			}
			if detail == "" {
				detail = "-"
			}
		}

		rowStr := prefix + strings.Join([]string{
			truncateCell(kind, colKind),
			truncateCell(pidStr, colPID),
			truncateCell(alias, colAlias),
			truncateCell(detail, colDetail),
		}, " ")
		if i == cursor {
			lines = append(lines, styleCursorRow.Render(rowStr))
		} else if !r.isActive && !r.config.HasForwards() {
			lines = append(lines, styleMuted.Render(rowStr))
		} else {
			lines = append(lines, styleText.Render(rowStr))
		}
	}

	if drawer != "" {
		lines = append(lines, drawer)
	}
	return strings.Join(lines, "\n")
}

func (m *Model) buildNetLines() []string {
	var out []string
	for _, iface := range m.net.Interfaces {
		tag := "[IFACE]"
		if iface.IsVPN {
			tag = "[VPN]  "
		}
		var addrs []string
		addrs = append(addrs, iface.IPv4...)
		addrs = append(addrs, iface.IPv6...)
		out = append(out, fmt.Sprintf("%s %s -> %s", tag, iface.Name, strings.Join(addrs, ", ")))
	}

	out = append(out, fmt.Sprintf("[PROXY] HTTP=%s  HTTPS=%s  SOCKS=%s  PAC=%t",
		proxyLabel(m.net.SystemProxy.HTTP),
		proxyLabel(m.net.SystemProxy.HTTPS),
		proxyLabel(m.net.SystemProxy.SOCKS),
		m.net.SystemProxy.PACEnabled))

	for _, ep := range m.net.EnvProxies {
		out = append(out, fmt.Sprintf("[ENV]   %s=%s", ep.Key, ep.Value))
	}
	for _, svc := range m.net.Services {
		state := "enabled"
		if svc.Disabled {
			state = "disabled"
		}
		out = append(out, fmt.Sprintf("[SVC]   %s (%s)", svc.Name, state))
	}

	resolvers := m.net.DNSResolvers
	if !m.showAllDNS {
		resolvers, _ = m.net.PrimaryDNSResolvers()
	}
	for _, dns := range resolvers {
		dom := dns.Domain
		if dom == "" {
			dom = "default"
		}
		ns := strings.Join(dns.Nameservers, ", ")
		if ns == "" {
			ns = "-"
		}
		out = append(out, fmt.Sprintf("[DNS]   #%d %s -> %s", dns.Index, dom, ns))
	}
	for _, h := range m.net.CustomHosts {
		out = append(out, fmt.Sprintf("[HOSTS] %s -> %s", h.IP, strings.Join(h.Hostnames, ", ")))
	}
	return out
}

func (m *Model) renderNetwork(width, bodyHeight int) string {
	primaryDNS, hiddenDNS := m.net.PrimaryDNSResolvers()
	dnsCount := len(primaryDNS)
	if m.showAllDNS {
		dnsCount = len(m.net.DNSResolvers)
	}
	metaPrefix := fmt.Sprintf("Network %s  %d %s · %d DNS · %d custom %s",
		statusPill(m.net.Status),
		len(m.net.Services), pluralize(len(m.net.Services), "svc", "svcs"),
		dnsCount,
		len(m.net.CustomHosts), pluralize(len(m.net.CustomHosts), "host", "hosts"))
	noteText := m.net.Message
	if hiddenDNS > 0 {
		dnsNote := fmt.Sprintf("%d mDNS/ARPA hidden (press a)", hiddenDNS)
		if m.showAllDNS {
			dnsNote = fmt.Sprintf("showing %d mDNS/ARPA (press a)", hiddenDNS)
		}
		if noteText != "" {
			noteText += " · " + dnsNote
		} else {
			noteText = dnsNote
		}
	}
	meta := renderMetaLine(metaPrefix, noteText, "", width)

	items := m.filteredNetLines()
	if len(items) == 0 {
		return meta + "\n\n" + styleMuted.Render("  No matching network items.")
	}

	lines := []string{meta}
	cursor := clampInt(m.cursors[TabNetwork], 0, len(items)-1)
	drawer := ""
	drawerHeight := 0
	if m.showDetail {
		drawer = renderTextDetailDrawer("Network Entry", items[cursor], width)
		drawerHeight = lipgloss.Height(drawer)
	}

	maxRows := bodyHeight - len(lines) - drawerHeight
	if maxRows < 1 {
		maxRows = 1
	}
	start, end := windowSlice(cursor, len(items), maxRows)

	for i := start; i < end; i++ {
		prefix := "  "
		if i == cursor {
			prefix = "▸ "
		}
		line := prefix + truncateCell(items[i], width-2)
		if i == cursor {
			lines = append(lines, styleCursorRow.Render(line))
		} else {
			lines = append(lines, styleText.Render(line))
		}
	}
	if drawer != "" {
		lines = append(lines, drawer)
	}
	return strings.Join(lines, "\n")
}

func (m *Model) renderContainers(width, bodyHeight int) string {
	runtime := m.docker.Runtime
	if runtime == "" {
		runtime = "none"
	}
	metaPrefix := fmt.Sprintf("Containers %s  runtime=%s  docker=%s  brew=%s",
		statusPill(m.docker.Status), runtime, statusPill(m.docker.DockerStatus), statusPill(m.docker.BrewStatus))
	meta := renderMetaLine(metaPrefix, "", "", width)
	lines := []string{meta}
	if m.docker.DockerMessage != "" && m.docker.DockerStatus != model.StatusAvailable {
		lines = append(lines, styleMuted.Render(truncatePlain("  docker: "+m.docker.DockerMessage, width)))
	}
	if m.docker.BrewMessage != "" && m.docker.BrewStatus != model.StatusAvailable {
		lines = append(lines, styleMuted.Render(truncatePlain("  brew: "+m.docker.BrewMessage, width)))
	}

	rows := m.filteredContainers()
	if len(rows) == 0 {
		lines = append(lines, "", styleMuted.Render("  No matching containers or Homebrew services."))
		return strings.Join(lines, "\n")
	}

	colKind := 6
	colState := 10
	rem := width - (2 + colKind + 1 + colState + 4)
	if rem < 18 {
		rem = 18
	}
	colName := rem / 2
	colDetail := rem - colName

	header := "  " + strings.Join([]string{
		truncateCell("KIND", colKind),
		truncateCell("NAME", colName),
		truncateCell("STATE", colState),
		truncateCell("IMAGE / DETAILS", colDetail),
	}, " ")
	lines = append(lines, styleTableHeader.Render(header))

	cursor := clampInt(m.cursors[TabContainers], 0, len(rows)-1)
	drawer := ""
	drawerHeight := 0
	if m.showDetail {
		drawer = renderContainerDetailDrawer(rows[cursor], width)
		drawerHeight = lipgloss.Height(drawer)
	}

	maxRows := bodyHeight - len(lines) - drawerHeight
	if maxRows < 1 {
		maxRows = 1
	}
	start, end := windowSlice(cursor, len(rows), maxRows)

	for i := start; i < end; i++ {
		r := rows[i]
		prefix := "  "
		if i == cursor {
			prefix = "▸ "
		}
		var kind, name, state, detail string
		if r.isBrew {
			kind = "BREW"
			name = r.brew.Name
			state = r.brew.Status
			if r.brew.PID > 0 {
				detail = fmt.Sprintf("pid=%d user=%s", r.brew.PID, r.brew.User)
			} else if r.brew.User != "" {
				detail = "user=" + r.brew.User
			} else {
				detail = "-"
			}
		} else {
			kind = "DOCKER"
			name = r.container.Name
			state = r.container.State
			detail = r.container.Image
			if r.container.ComposeProject != "" {
				detail += " [" + r.container.ComposeProject + "]"
			}
		}
		rowStr := prefix + strings.Join([]string{
			truncateCell(kind, colKind),
			truncateCell(name, colName),
			truncateCell(state, colState),
			truncateCell(detail, colDetail),
		}, " ")
		if i == cursor {
			lines = append(lines, styleCursorRow.Render(rowStr))
		} else {
			lines = append(lines, styleText.Render(rowStr))
		}
	}

	if drawer != "" {
		lines = append(lines, drawer)
	}
	return strings.Join(lines, "\n")
}

const helpEntryCount = 19

func (m *Model) maxHelpScroll() int {
	h := m.height
	if h < 12 {
		h = 12
	}
	maxVisible := h - 4
	if maxVisible < 3 {
		maxVisible = 3
	}
	maxScroll := helpEntryCount - maxVisible
	if maxScroll < 0 {
		return 0
	}
	return maxScroll
}

func (m *Model) renderHelpOverlay(width, height int) string {
	boxW := width - 4
	if boxW > 84 {
		boxW = 84
	}
	if boxW < 36 {
		boxW = 36
	}
	// Border (2) + Padding(0,1) (2) = 4 columns of horizontal chrome.
	innerW := boxW - 4
	if innerW < 24 {
		innerW = 24
	}

	type helpEntry struct {
		key  string
		desc string
	}
	entries := []helpEntry{
		{"1 - 5", "Jump to Overview / Ports / Tunnels / Network / Containers"},
		{"tab / shift+tab", "Cycle tabs forward / backward (also h / ← / →)"},
		{"j / k  (↓ / ↑)", "Move cursor down / up"},
		{"enter", "Toggle detail drawer (argv, CWD, PPID, forwards, ports)"},
		{"/", "Live substring filter (Enter apply, Esc clear)"},
		{"a", "Toggle plain SSH hosts (Tunnels) or mDNS/ARPA (Network)"},
		{"o", "Open http://localhost:<port> in browser (Ports / Tunnels)"},
		{"c", "Copy URL/PID, DNS flush cmd, or container/service to clipboard"},
		{"n", "Inline net check (TCP host:port reachability & latency probe)"},
		{"l / f", "Container logs preview (l) or live follow `docker logs -f` (f)"},
		{"p", "Pause / resume 3s auto-refresh ticker"},
		{"r", "Refresh all domains asynchronously"},
		{"x", "Contextual safe action ([y] confirm, [N/Enter/Esc] cancel):"},
		{"  Ports", "SIGTERM kill (press f for two-step SIGKILL; protected blocked)"},
		{"  Tunnels", "Start configured tunnel or stop active tunnel"},
		{"  Network", "Flush/preview macOS DNS cache"},
		{"  Containers", "Start/stop/restart container or Homebrew service"},
		{"?", "Toggle this help overlay"},
		{"q / ctrl+c", "Exit cleanly (cancels in-flight commands & log streams)"},
	}

	keyCol := 16
	descCol := innerW - keyCol - 1
	if descCol < 12 {
		descCol = 12
	}

	rows := make([]string, 0, len(entries))
	for _, e := range entries {
		k := styleKey.Render(truncateCell(e.key, keyCol))
		d := styleText.Render(truncatePlain(e.desc, descCol))
		rows = append(rows, k+" "+d)
	}

	// Box vertical chrome: top border (1) + title (1) + footer (1) + bottom border (1) = 4 lines.
	maxVisible := height - 4
	if maxVisible < 3 {
		maxVisible = 3
	}
	maxScroll := len(rows) - maxVisible
	if maxScroll < 0 {
		maxScroll = 0
	}
	scroll := clampInt(m.helpScroll, 0, maxScroll)
	end := scroll + maxVisible
	if end > len(rows) {
		end = len(rows)
	}

	footerText := "Press ?, Esc, or q to close."
	if maxScroll > 0 {
		footerText = fmt.Sprintf("j/k scroll (%d-%d/%d) · ?, Esc, or q to close", scroll+1, end, len(rows))
	}

	var out []string
	out = append(out, styleBrand.Render(truncatePlain("macops — Keyboard Shortcuts", innerW)))
	out = append(out, rows[scroll:end]...)
	out = append(out, styleMuted.Render(truncatePlain(footerText, innerW)))

	box := styleHelpBox.Width(boxW).Render(strings.Join(out, "\n"))
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, box)
}

func (m *Model) logsViewportHeight() int {
	h := m.height
	if h < 12 {
		h = 12
	}
	// Header (1) + rule (1) + rule (1) + footer (1) = 4 chrome lines.
	vp := h - 4
	if vp < 4 {
		vp = 4
	}
	return vp
}

func (m *Model) renderLogsOverlay(width, height int) string {
	modeLabel := "(tail 100)"
	if m.logsFollowing {
		modeLabel = "(follow -f)"
	}
	title := styleBrand.Render("Container Logs") + " " + styleText.Bold(true).Render(m.logsTarget) + " " + styleMuted.Render(modeLabel)
	var statusParts []string
	if m.logsFollowing {
		statusParts = append(statusParts, stylePillOK.Render("● LIVE"))
	}
	if m.logsLoading && len(m.logsLines) == 0 {
		statusParts = append(statusParts, stylePillWarn.Render("loading…"))
	} else if len(m.logsLines) > 0 {
		statusParts = append(statusParts, styleMuted.Render(fmt.Sprintf("%d lines", len(m.logsLines))))
	}
	status := strings.Join(statusParts, " ")
	gap := width - lipgloss.Width(title) - lipgloss.Width(status)
	if gap < 1 {
		gap = 1
	}
	header := title + strings.Repeat(" ", gap) + status

	vpHeight := height - 4
	if vpHeight < 4 {
		vpHeight = 4
	}

	var bodyLines []string
	switch {
	case m.logsLoading && len(m.logsLines) == 0:
		if m.logsFollowing {
			bodyLines = []string{styleMuted.Render(fmt.Sprintf("  Streaming live logs for container %q…", m.logsTarget))}
		} else {
			bodyLines = []string{styleMuted.Render(fmt.Sprintf("  Fetching logs for container %q…", m.logsTarget))}
		}
	case m.logsErr != "":
		bodyLines = []string{styleNoticeErr.Render("  " + truncatePlain(m.logsErr, width-2))}
	case len(m.logsLines) == 0:
		bodyLines = []string{styleMuted.Render("  (no log output)")}
	default:
		maxScroll := len(m.logsLines) - vpHeight
		if maxScroll < 0 {
			maxScroll = 0
		}
		scroll := clampInt(m.logsScroll, 0, maxScroll)
		end := scroll + vpHeight
		if end > len(m.logsLines) {
			end = len(m.logsLines)
		}
		for i := scroll; i < end; i++ {
			bodyLines = append(bodyLines, styleText.Render(truncatePlain(m.logsLines[i], width)))
		}
	}

	for len(bodyLines) < vpHeight {
		bodyLines = append(bodyLines, "")
	}

	followHint := "follow"
	if m.logsFollowing {
		followHint = "stop follow"
	}
	footer := styleKey.Render("f") + " " + styleMuted.Render(followHint) + "  " +
		styleKey.Render("j/k") + " " + styleMuted.Render("scroll") + "  " +
		styleKey.Render("g/G") + " " + styleMuted.Render("top/bottom") + "  " +
		styleKey.Render("r") + " " + styleMuted.Render("refresh") + "  " +
		styleKey.Render("esc/q/l") + " " + styleMuted.Render("close")
	if lipgloss.Width(footer) > width {
		footer = styleMuted.Render(truncatePlain("f "+followHint+" | j/k scroll | g/G | r | esc/q close", width))
	}

	return strings.Join([]string{
		header,
		horizontalRule(width),
		strings.Join(bodyLines, "\n"),
		horizontalRule(width),
		footer,
	}, "\n")
}

func (m *Model) renderNetCheckOverlay(width, height int) string {
	boxW := width - 4
	if boxW > 78 {
		boxW = 78
	}
	if boxW < 36 {
		boxW = 36
	}
	innerW := boxW - 4
	if innerW < 24 {
		innerW = 24
	}

	inputDisplay := m.netCheckInput + "▌"
	if m.netCheckInput == "" {
		inputDisplay = "▌ " + styleMuted.Render("("+defaultNetCheckTarget+")")
	}

	rows := []string{
		styleBrand.Render(truncatePlain("macops — Inline Net Check (TCP Probe)", innerW)),
		styleKey.Render("Target:") + " " + styleText.Render(inputDisplay),
	}

	if m.netCheckLoading {
		rows = append(rows, stylePillWarn.Render(truncatePlain("Probing "+m.netCheckInput+"…", innerW)))
	} else if m.netCheckErr != "" {
		rows = append(rows, styleNoticeErr.Render(truncatePlain("✗ "+m.netCheckErr, innerW)))
	} else {
		rows = append(rows, styleMuted.Render(truncatePlain("Type host:port and press Enter to probe.", innerW)))
	}

	rows = append(rows, horizontalRule(innerW))

	maxResults := height - 10
	if maxResults < 2 {
		maxResults = 2
	}
	if len(m.netCheckResults) == 0 {
		rows = append(rows, styleMuted.Render("  No checks run yet."))
	} else {
		limit := len(m.netCheckResults)
		if limit > maxResults {
			limit = maxResults
		}
		for i := 0; i < limit; i++ {
			rec := m.netCheckResults[i]
			if rec.res.Reachable {
				rows = append(rows, stylePillOK.Render("[REACHABLE]  ")+" "+
					styleText.Render(truncatePlain(fmt.Sprintf("%s (%dms)", rec.res.Target, rec.res.LatencyMs), innerW-15)))
			} else {
				detail := fmt.Sprintf("%s (%dms)", rec.res.Target, rec.res.LatencyMs)
				if rec.res.Error != "" {
					detail += " — " + rec.res.Error
				}
				rows = append(rows, styleNoticeErr.Render("[UNREACHABLE]")+" "+
					styleText.Render(truncatePlain(detail, innerW-15)))
			}
		}
	}

	rows = append(rows, styleMuted.Render(truncatePlain("[enter] probe  [backspace] edit  [esc] close", innerW)))

	box := styleHelpBox.Width(boxW).Render(strings.Join(rows, "\n"))
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, box)
}

func renderMetaLine(prefix, note, warn string, width int) string {
	prefixW := lipgloss.Width(prefix)
	rem := width - prefixW
	if rem <= 4 {
		return prefix
	}
	if warn != "" {
		return prefix + "  " + styleNoticeWarn.Render(truncatePlain(warn, rem-2))
	}
	if note != "" {
		return prefix + "  " + styleMuted.Render(truncatePlain(note, rem-2))
	}
	return prefix
}

func renderPortDetailDrawer(e model.PortEntry, width int) string {
	boxW := width - 2
	if boxW < 24 {
		boxW = 24
	}
	innerW := boxW - 4
	if innerW < 20 {
		innerW = 20
	}

	ppid := "-"
	if e.PPID > 0 {
		ppid = fmt.Sprintf("%d", e.PPID)
	}
	elapsed := fallbackDashTUI(e.Elapsed)
	user := fallbackDashTUI(e.User)
	svc := fallbackDashTUI(e.Service)
	proj := e.GitRepo
	if proj == "" {
		proj = e.Project
	}
	proj = fallbackDashTUI(proj)
	cwd := fallbackDashTUI(e.CWD)
	cmd := fallbackDashTUI(e.CommandLine)

	line1 := fmt.Sprintf("Detail: %s  pid=%d  ppid=%s  user=%s  elapsed=%s",
		e.ProcessName, e.PID, ppid, user, elapsed)
	line2 := fmt.Sprintf("Listen: %s://%s:%d  service=%s  project=%s",
		e.Protocol, e.Address, e.Port, svc, proj)
	line3 := "CWD: " + cwd
	line4 := "Cmd: " + cmd

	rows := []string{
		styleKey.Render(truncatePlain(line1, innerW)),
		styleText.Render(truncatePlain(line2, innerW)),
		styleMuted.Render(truncatePlain(line3, innerW)),
		styleText.Render(truncatePlain(line4, innerW)),
	}
	if e.Protected && e.ProtectReason != "" {
		rows = append(rows, stylePillProtected.Render(truncatePlain("Protected: "+e.ProtectReason, innerW)))
	}
	return styleDetailBox.Width(boxW).Render(strings.Join(rows, "\n"))
}

func renderTunnelDetailDrawer(r tunnelRow, width int) string {
	boxW := width - 2
	if boxW < 24 {
		boxW = 24
	}
	innerW := boxW - 4
	if innerW < 20 {
		innerW = 20
	}

	var rows []string
	if r.isActive {
		rows = []string{
			styleKey.Render(truncatePlain(fmt.Sprintf("Active Tunnel: %s  pid=%d  user=%s  elapsed=%s",
				fallbackDashTUI(r.active.HostAlias), r.active.PID, fallbackDashTUI(r.active.User), fallbackDashTUI(r.active.Elapsed)), innerW)),
			styleText.Render(truncatePlain("Forwards: "+summarizeForwards(r.active.Forwards), innerW)),
			styleMuted.Render(truncatePlain("Cmd: "+fallbackDashTUI(r.active.CommandLine), innerW)),
		}
	} else {
		kind := "Configured Tunnel"
		if !r.config.HasForwards() {
			kind = "Plain SSH Host (no port forwards)"
		}
		portStr := "22"
		if r.config.Port > 0 {
			portStr = fmt.Sprintf("%d", r.config.Port)
		}
		rows = []string{
			styleKey.Render(truncatePlain(fmt.Sprintf("%s: %s  host=%s:%s  user=%s",
				kind, r.config.Alias, fallbackDashTUI(r.config.HostName), portStr, fallbackDashTUI(r.config.User)), innerW)),
			styleText.Render(truncatePlain(fmt.Sprintf("Forwards: %s  ProxyJump: %s",
				summarizeForwards(r.config.Forwards), fallbackDashTUI(r.config.ProxyJump)), innerW)),
			styleMuted.Render(truncatePlain("Source: "+fallbackDashTUI(r.config.SourceFile), innerW)),
		}
	}
	return styleDetailBox.Width(boxW).Render(strings.Join(rows, "\n"))
}

func renderContainerDetailDrawer(r containerRow, width int) string {
	boxW := width - 2
	if boxW < 24 {
		boxW = 24
	}
	innerW := boxW - 4
	if innerW < 20 {
		innerW = 20
	}

	var rows []string
	if r.isBrew {
		pid := "-"
		if r.brew.PID > 0 {
			pid = fmt.Sprintf("%d", r.brew.PID)
		}
		rows = []string{
			styleKey.Render(truncatePlain(fmt.Sprintf("Brew Service: %s  status=%s  pid=%s  user=%s",
				r.brew.Name, fallbackDashTUI(r.brew.Status), pid, fallbackDashTUI(r.brew.User)), innerW)),
			styleMuted.Render(truncatePlain("Plist: "+fallbackDashTUI(r.brew.File), innerW)),
		}
	} else {
		shortID := r.container.ID
		if len(shortID) > 12 {
			shortID = shortID[:12]
		}
		ports := make([]string, 0, len(r.container.Ports))
		for _, p := range r.container.Ports {
			if p.HostPort > 0 {
				ports = append(ports, fmt.Sprintf("%d->%d/%s", p.HostPort, p.ContainerPort, p.Protocol))
			} else if p.ContainerPort > 0 {
				ports = append(ports, fmt.Sprintf("%d/%s", p.ContainerPort, p.Protocol))
			}
		}
		portStr := "-"
		if len(ports) > 0 {
			portStr = strings.Join(ports, ", ")
		}
		rows = []string{
			styleKey.Render(truncatePlain(fmt.Sprintf("Container: %s (%s)  state=%s  %s",
				r.container.Name, fallbackDashTUI(shortID), fallbackDashTUI(r.container.State), r.container.Status), innerW)),
			styleText.Render(truncatePlain(fmt.Sprintf("Image: %s  project=%s",
				fallbackDashTUI(r.container.Image), fallbackDashTUI(r.container.ComposeProject)), innerW)),
			styleMuted.Render(truncatePlain(fmt.Sprintf("Ports: %s  (press l for logs)", portStr), innerW)),
		}
	}
	return styleDetailBox.Width(boxW).Render(strings.Join(rows, "\n"))
}

func renderTextDetailDrawer(title, text string, width int) string {
	boxW := width - 2
	if boxW < 24 {
		boxW = 24
	}
	innerW := boxW - 4
	if innerW < 20 {
		innerW = 20
	}
	rows := []string{
		styleKey.Render(truncatePlain(title, innerW)),
		styleText.Render(truncatePlain(text, innerW)),
	}
	return styleDetailBox.Width(boxW).Render(strings.Join(rows, "\n"))
}

func fallbackDashTUI(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

func pluralize(n int, singular, plural string) string {
	if n == 1 {
		return singular
	}
	return plural
}

func summarizeOverviewInterfaces(ifaces []model.NetworkInterface) string {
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
			parts = append(parts, "VPN "+iface.Name)
		} else if addr != "" {
			parts = append(parts, iface.Name+" "+addr)
		}
		if len(parts) >= 2 {
			break
		}
	}
	return strings.Join(parts, " · ")
}

func (m *Model) collectWarnings() []string {
	var out []string
	out = append(out, m.ports.Warnings...)
	out = append(out, m.tunnels.Warnings...)
	out = append(out, m.net.Warnings...)
	out = append(out, m.docker.Warnings...)
	return out
}

func windowSlice(cursor, total, maxRows int) (int, int) {
	if total <= maxRows {
		return 0, total
	}
	start := cursor - maxRows/2
	if start < 0 {
		start = 0
	}
	end := start + maxRows
	if end > total {
		end = total
		start = end - maxRows
	}
	return start, end
}

func summarizeForwards(fwds []model.ForwardSpec) string {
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

func proxyLabel(ep model.ProxyEndpoint) string {
	if !ep.Enabled || ep.Host == "" {
		return "off"
	}
	if ep.Port > 0 {
		return fmt.Sprintf("%s:%d", ep.Host, ep.Port)
	}
	return ep.Host
}
