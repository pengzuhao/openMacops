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
	msg := truncateCell(m.notice.text, width)
	switch m.notice.level {
	case noticeError:
		return styleNoticeErr.Render("✗ " + strings.TrimSpace(msg))
	case noticeWarn:
		return styleNoticeWarn.Render("! " + strings.TrimSpace(msg))
	default:
		return styleNoticeOK.Render("• " + strings.TrimSpace(msg))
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
		styleKey.Render("1-5/tab/h/l") + " " + styleMuted.Render("tabs"),
		styleKey.Render("j/k") + " " + styleMuted.Render("move"),
		styleKey.Render("/") + " " + styleMuted.Render("filter"),
		styleKey.Render("r") + " " + styleMuted.Render("refresh"),
	}
	if m.activeTab != TabOverview {
		items = append(items, styleKey.Render("x")+" "+styleMuted.Render(actionHint))
	}
	items = append(items,
		styleKey.Render("?")+" "+styleMuted.Render("help"),
		styleKey.Render("q")+" "+styleMuted.Render("quit"),
	)

	line := strings.Join(items, "  ")
	if lipgloss.Width(line) > width {
		compact := styleKey.Render("1-5") + " tabs  " + styleKey.Render("j/k") + " move  " +
			styleKey.Render("/") + " filter  " + styleKey.Render("x") + " act  " +
			styleKey.Render("r") + " sync  " + styleKey.Render("?") + " help  " + styleKey.Render("q") + " quit"
		if lipgloss.Width(compact) > width {
			return styleMuted.Render(truncateCell("1-5 tabs | j/k | / filter | x act | ? help | q quit", width))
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
	portsLine := fmt.Sprintf("%d listening sockets", len(m.ports.Entries))
	if protectedCount > 0 {
		portsLine += fmt.Sprintf(" · %d protected", protectedCount)
	}
	if m.ports.Message != "" {
		portsLine += "\n" + styleMuted.Render(m.ports.Message)
	}

	tunnelsLine := fmt.Sprintf("%d active · %d configured", len(m.tunnels.Active), len(m.tunnels.Configs))
	if len(m.tunnels.Conflicts) > 0 {
		tunnelsLine += " · " + styleNoticeWarn.Render(fmt.Sprintf("%d conflict(s)", len(m.tunnels.Conflicts)))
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
	netLine := fmt.Sprintf("%d services · %d sys / %d env proxies\n%d DNS resolvers · %d custom hosts",
		len(m.net.Services), proxyEnabled, len(m.net.EnvProxies), len(m.net.DNSResolvers), len(m.net.CustomHosts))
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
		styleCard.Width(cardW).Render(fmt.Sprintf("2 · Ports %s  %s", statusPill(m.ports.Status), portsLine)),
		styleCard.Width(cardW).Render(fmt.Sprintf("3 · Tunnels %s  %s", statusPill(m.tunnels.Status), tunnelsLine)),
		styleCard.Width(cardW).Render(fmt.Sprintf("4 · Network %s  %s", statusPill(m.net.Status), netLine)),
		styleCard.Width(cardW).Render(fmt.Sprintf("5 · Containers %s  %s", statusPill(m.docker.Status), dockerLine)),
	}
	return strings.Join(cards, "\n")
}

func (m *Model) renderPorts(width, bodyHeight int) string {
	entries := m.filteredPorts()
	meta := fmt.Sprintf("Ports %s  %d/%d listening", statusPill(m.ports.Status), len(entries), len(m.ports.Entries))
	if m.ports.Message != "" {
		meta += "  " + styleMuted.Render(m.ports.Message)
	}
	if len(m.ports.Warnings) > 0 {
		meta += "  " + styleNoticeWarn.Render("WARN: "+m.ports.Warnings[0])
	}

	if len(entries) == 0 {
		return meta + "\n\n" + styleMuted.Render("  No matching listening ports.")
	}

	// Responsive column allocation: PORT(6) PID(7) PROCESS(flex) SERVICE(10) PROJECT(flex) FLAG(10)
	colPort := 6
	colPID := 7
	colFlag := 10
	colSvc := 10
	if width < 72 {
		colSvc = 0
	}
	fixed := 2 + colPort + 1 + colPID + 1 + colFlag + 3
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
	headerCells = append(headerCells, "  "+truncateCell("PORT", colPort), truncateCell("PID", colPID), truncateCell("PROCESS", colProc))
	if colSvc > 0 {
		headerCells = append(headerCells, truncateCell("SERVICE", colSvc))
	}
	headerCells = append(headerCells, truncateCell("PROJECT", colProj), truncateCell("FLAG", colFlag))
	lines := []string{meta, styleTableHeader.Render(strings.Join(headerCells, " "))}

	maxRows := bodyHeight - 2
	if maxRows < 1 {
		maxRows = 1
	}
	cursor := clampInt(m.cursors[TabPorts], 0, len(entries)-1)
	start, end := windowSlice(cursor, len(entries), maxRows)

	for i := start; i < end; i++ {
		e := entries[i]
		prefix := "  "
		if i == cursor {
			prefix = "▸ "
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

	return strings.Join(lines, "\n")
}

func (m *Model) renderTunnels(width, bodyHeight int) string {
	rows := m.filteredTunnels()
	meta := fmt.Sprintf("Tunnels %s  %d active · %d configured", statusPill(m.tunnels.Status), len(m.tunnels.Active), len(m.tunnels.Configs))
	if len(m.tunnels.Conflicts) > 0 {
		meta += "  " + styleNoticeWarn.Render(fmt.Sprintf("CONFLICTS: %d", len(m.tunnels.Conflicts)))
	}
	if m.tunnels.Message != "" {
		meta += "  " + styleMuted.Render(m.tunnels.Message)
	}

	lines := []string{meta}
	if len(m.tunnels.Conflicts) > 0 {
		c := m.tunnels.Conflicts[0]
		lines = append(lines, styleNoticeWarn.Render(truncateCell(
			fmt.Sprintf("Port conflict :%d (%s) — %s", c.Port, c.TunnelAlias, c.Reason), width)))
	}

	if len(rows) == 0 {
		lines = append(lines, "", styleMuted.Render("  No matching SSH tunnels or host configs."))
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

	maxRows := bodyHeight - len(lines)
	if maxRows < 1 {
		maxRows = 1
	}
	cursor := clampInt(m.cursors[TabTunnels], 0, len(rows)-1)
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
			kind = "CONFIG"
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
		} else {
			lines = append(lines, styleText.Render(rowStr))
		}
	}

	return strings.Join(lines, "\n")
}

func (m *Model) buildNetLines() []string {
	var out []string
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
	for _, dns := range m.net.DNSResolvers {
		dom := dns.Domain
		if dom == "" {
			dom = "default"
		}
		out = append(out, fmt.Sprintf("[DNS]   #%d %s -> %s", dns.Index, dom, strings.Join(dns.Nameservers, ", ")))
	}
	for _, h := range m.net.CustomHosts {
		out = append(out, fmt.Sprintf("[HOSTS] %s -> %s", h.IP, strings.Join(h.Hostnames, ", ")))
	}
	return out
}

func (m *Model) renderNetwork(width, bodyHeight int) string {
	meta := fmt.Sprintf("Network %s  %d services · %d DNS · %d custom hosts",
		statusPill(m.net.Status), len(m.net.Services), len(m.net.DNSResolvers), len(m.net.CustomHosts))
	if m.net.Message != "" {
		meta += "  " + styleMuted.Render(m.net.Message)
	}
	items := m.filteredNetLines()
	if len(items) == 0 {
		return meta + "\n\n" + styleMuted.Render("  No matching network items.")
	}

	lines := []string{meta}
	maxRows := bodyHeight - 1
	if maxRows < 1 {
		maxRows = 1
	}
	cursor := clampInt(m.cursors[TabNetwork], 0, len(items)-1)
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
	return strings.Join(lines, "\n")
}

func (m *Model) renderContainers(width, bodyHeight int) string {
	runtime := m.docker.Runtime
	if runtime == "" {
		runtime = "none"
	}
	meta := fmt.Sprintf("Containers %s  runtime=%s  docker=%s  brew=%s",
		statusPill(m.docker.Status), runtime, statusPill(m.docker.DockerStatus), statusPill(m.docker.BrewStatus))
	lines := []string{meta}
	if m.docker.DockerMessage != "" && m.docker.DockerStatus != model.StatusAvailable {
		lines = append(lines, styleMuted.Render("  docker: "+m.docker.DockerMessage))
	}
	if m.docker.BrewMessage != "" && m.docker.BrewStatus != model.StatusAvailable {
		lines = append(lines, styleMuted.Render("  brew: "+m.docker.BrewMessage))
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

	maxRows := bodyHeight - len(lines)
	if maxRows < 1 {
		maxRows = 1
	}
	cursor := clampInt(m.cursors[TabContainers], 0, len(rows)-1)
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

	return strings.Join(lines, "\n")
}

func (m *Model) renderHelpOverlay(width, height int) string {
	content := strings.Join([]string{
		styleBrand.Render("macops — Keyboard Shortcuts"),
		"",
		styleKey.Render("1 - 5") + "              Switch directly to Overview / Ports / Tunnels / Network / Containers",
		styleKey.Render("tab / shift+tab") + "    Cycle tabs forward / backward",
		styleKey.Render("h / l  (← / →)") + "     Previous / next tab",
		styleKey.Render("j / k  (↓ / ↑)") + "     Move cursor down / up",
		styleKey.Render("/") + "                  Live substring filter on active tab (Enter apply, Esc clear)",
		styleKey.Render("r") + "                  Refresh all domains asynchronously",
		styleKey.Render("x") + "                  Contextual safe action (inline confirmation, respects --dry-run):",
		"                     • Ports: SIGTERM kill (press f for two-step SIGKILL; protected blocked)",
		"                     • Tunnels: start configured tunnel or stop active tunnel",
		"                     • Network: flush/preview macOS DNS cache",
		"                     • Containers: start/stop/restart container or Homebrew service",
		styleKey.Render("?") + "                  Toggle this help overlay",
		styleKey.Render("q / ctrl+c") + "         Exit cleanly (cancels in-flight commands)",
		"",
		styleMuted.Render("Press ?, Esc, or q to close help."),
	}, "\n")

	boxW := width - 4
	if boxW > 92 {
		boxW = 92
	}
	if boxW < 36 {
		boxW = 36
	}
	box := styleHelpBox.Width(boxW).Render(content)
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, box)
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
