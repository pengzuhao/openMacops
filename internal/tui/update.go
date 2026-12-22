package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/penghao/macops/internal/model"
)

// Update processes terminal, async data, action, and keyboard messages.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if msg.Width > 0 {
			m.width = msg.Width
		}
		if msg.Height > 0 {
			m.height = msg.Height
		}
		return m, nil

	case portsLoadedMsg:
		m.loadingPorts = false
		if msg.err != nil {
			m.ports.Status = model.StatusUnavailable
			m.ports.Message = msg.err.Error()
		} else {
			m.ports = msg.snap
		}
		m.lastUpdated = time.Now()
		m.clampCursor(TabPorts)
		return m, nil

	case tunnelsLoadedMsg:
		m.loadingTunnels = false
		if msg.err != nil {
			m.tunnels.Status = model.StatusUnavailable
			m.tunnels.Message = msg.err.Error()
		} else {
			m.tunnels = msg.snap
		}
		m.lastUpdated = time.Now()
		m.clampCursor(TabTunnels)
		return m, nil

	case netLoadedMsg:
		m.loadingNet = false
		if msg.err != nil {
			m.net.Status = model.StatusUnavailable
			m.net.Message = msg.err.Error()
		} else {
			m.net = msg.snap
		}
		m.lastUpdated = time.Now()
		m.clampCursor(TabNetwork)
		return m, nil

	case dockerLoadedMsg:
		m.loadingDocker = false
		if msg.err != nil {
			m.docker.Status = model.StatusUnavailable
			m.docker.Message = msg.err.Error()
		} else {
			m.docker = msg.snap
		}
		m.lastUpdated = time.Now()
		m.clampCursor(TabContainers)
		return m, nil

	case actionDoneMsg:
		if msg.err != nil {
			m.notice = notice{level: noticeError, text: msg.err.Error()}
			return m, nil
		}
		text := formatActionNotice(msg.res)
		level := noticeInfo
		if msg.res.DryRun || msg.res.RequiresSudo || len(msg.res.Warnings) > 0 {
			level = noticeWarn
		}
		m.notice = notice{level: level, text: text}
		if !msg.res.DryRun {
			return m, m.refreshTabCmd(msg.tab)
		}
		return m, nil

	case logsLoadedMsg:
		if !m.showLogs || msg.target != m.logsTarget {
			return m, nil
		}
		m.logsLoading = false
		if msg.err != nil {
			m.logsErr = msg.err.Error()
			m.logsLines = nil
			m.logsScroll = 0
			return m, nil
		}
		m.logsErr = ""
		trimmed := strings.TrimRight(msg.logs, "\n")
		if trimmed == "" {
			m.logsLines = nil
			m.logsScroll = 0
		} else {
			m.logsLines = strings.Split(trimmed, "\n")
			maxScroll := len(m.logsLines) - m.logsViewportHeight()
			if maxScroll < 0 {
				maxScroll = 0
			}
			m.logsScroll = maxScroll
		}
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)
	}

	return m, nil
}

func (m *Model) switchTab(tab Tab) {
	if m.activeTab == tab {
		return
	}
	m.activeTab = tab
	m.notice = notice{}
	m.showDetail = false
	m.clampCursor(tab)
}

func (m *Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	// Always allow ctrl+c to exit cleanly and cancel in-flight contexts.
	if key == "ctrl+c" {
		m.Cancel()
		return m, tea.Quit
	}

	// Help overlay consumes keys until dismissed.
	if m.showHelp {
		switch key {
		case "?", "esc", "q":
			m.showHelp = false
			m.helpScroll = 0
		case "j", "down":
			m.helpScroll++
		case "k", "up":
			if m.helpScroll > 0 {
				m.helpScroll--
			}
		}
		return m, nil
	}

	// Container logs overlay consumes keys until dismissed.
	if m.showLogs {
		return m.handleLogsKey(key)
	}

	// Confirmation prompt consumes keys until confirmed or canceled.
	if m.confirm != nil {
		return m.handleConfirmKey(key)
	}

	// Filter input mode captures typing.
	if m.filtering {
		return m.handleFilterKey(msg)
	}

	switch key {
	case "q":
		m.Cancel()
		return m, tea.Quit

	case "?":
		m.showHelp = true
		m.helpScroll = 0
		return m, nil

	case "1":
		m.switchTab(TabOverview)
		return m, nil
	case "2":
		m.switchTab(TabPorts)
		return m, nil
	case "3":
		m.switchTab(TabTunnels)
		return m, nil
	case "4":
		m.switchTab(TabNetwork)
		return m, nil
	case "5":
		m.switchTab(TabContainers)
		return m, nil

	case "tab", "right":
		m.switchTab(Tab((int(m.activeTab) + 1) % tabCount))
		return m, nil

	case "l":
		if m.activeTab == TabContainers {
			return m.openContainerLogs()
		}
		m.switchTab(Tab((int(m.activeTab) + 1) % tabCount))
		return m, nil

	case "shift+tab", "h", "left":
		m.switchTab(Tab((int(m.activeTab) - 1 + tabCount) % tabCount))
		return m, nil

	case "j", "down":
		n := m.activeRowCount()
		if n > 0 && m.cursors[m.activeTab] < n-1 {
			m.cursors[m.activeTab]++
		}
		return m, nil

	case "k", "up":
		if m.cursors[m.activeTab] > 0 {
			m.cursors[m.activeTab]--
		}
		return m, nil

	case "enter":
		if m.activeTab != TabOverview && m.activeRowCount() > 0 {
			m.showDetail = !m.showDetail
		}
		return m, nil

	case "a":
		switch m.activeTab {
		case TabTunnels:
			m.showAllHosts = !m.showAllHosts
			m.clampCursor(TabTunnels)
		case TabNetwork:
			m.showAllDNS = !m.showAllDNS
			m.clampCursor(TabNetwork)
		}
		return m, nil

	case "/":
		if m.activeTab != TabOverview {
			m.filtering = true
		}
		return m, nil

	case "esc":
		if m.showDetail {
			m.showDetail = false
			return m, nil
		}
		if m.filters[m.activeTab] != "" {
			m.filters[m.activeTab] = ""
			m.clampCursor(m.activeTab)
		}
		m.notice = notice{}
		return m, nil

	case "r":
		m.notice = notice{level: noticeInfo, text: "Refreshing all domains..."}
		return m, m.refreshAllCmd()

	case "x":
		m.beginContextualAction()
		return m, nil
	}

	return m, nil
}

func (m *Model) openContainerLogs() (tea.Model, tea.Cmd) {
	rows := m.filteredContainers()
	if len(rows) == 0 {
		m.notice = notice{level: noticeWarn, text: "No container selected."}
		return m, nil
	}
	row := rows[clampInt(m.cursors[TabContainers], 0, len(rows)-1)]
	if row.isBrew {
		m.notice = notice{
			level: noticeInfo,
			text:  fmt.Sprintf("Log preview is available for Docker containers (selected brew service %q).", row.brew.Name),
		}
		return m, nil
	}
	m.showLogs = true
	m.logsTarget = row.container.Name
	m.logsLoading = true
	m.logsLines = nil
	m.logsErr = ""
	m.logsScroll = 0
	return m, m.fetchContainerLogsCmd(row.container.Name, 100)
}

func (m *Model) handleLogsKey(key string) (tea.Model, tea.Cmd) {
	maxScroll := len(m.logsLines) - m.logsViewportHeight()
	if maxScroll < 0 {
		maxScroll = 0
	}
	switch key {
	case "esc", "q", "l":
		m.showLogs = false
		m.logsLoading = false
		return m, nil
	case "r":
		if m.logsTarget != "" {
			m.logsLoading = true
			m.logsErr = ""
			return m, m.fetchContainerLogsCmd(m.logsTarget, 100)
		}
		return m, nil
	case "j", "down":
		if m.logsScroll < maxScroll {
			m.logsScroll++
		}
		return m, nil
	case "k", "up":
		if m.logsScroll > 0 {
			m.logsScroll--
		}
		return m, nil
	case "pgdown", "ctrl+d":
		m.logsScroll = clampInt(m.logsScroll+m.logsViewportHeight()/2+1, 0, maxScroll)
		return m, nil
	case "pgup", "ctrl+u":
		m.logsScroll = clampInt(m.logsScroll-(m.logsViewportHeight()/2+1), 0, maxScroll)
		return m, nil
	case "g":
		m.logsScroll = 0
		return m, nil
	case "G":
		m.logsScroll = maxScroll
		return m, nil
	}
	return m, nil
}

func (m *Model) handleFilterKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		m.filtering = false
		m.filters[m.activeTab] = ""
		m.clampCursor(m.activeTab)
		return m, nil
	case tea.KeyEnter:
		m.filtering = false
		m.clampCursor(m.activeTab)
		return m, nil
	case tea.KeyBackspace, tea.KeyDelete:
		cur := []rune(m.filters[m.activeTab])
		if len(cur) > 0 {
			m.filters[m.activeTab] = string(cur[:len(cur)-1])
			m.clampCursor(m.activeTab)
		}
		return m, nil
	case tea.KeySpace:
		m.filters[m.activeTab] += " "
		m.clampCursor(m.activeTab)
		return m, nil
	case tea.KeyRunes:
		m.filters[m.activeTab] += string(msg.Runes)
		m.clampCursor(m.activeTab)
		return m, nil
	}
	return m, nil
}

func (m *Model) beginContextualAction() {
	prefix := ""
	if m.dryRun {
		prefix = "[DRY-RUN] "
	}

	switch m.activeTab {
	case TabOverview:
		m.notice = notice{level: noticeInfo, text: "Select Ports, Tunnels, Network, or Containers tab to run actions."}

	case TabPorts:
		rows := m.filteredPorts()
		if len(rows) == 0 {
			m.notice = notice{level: noticeWarn, text: "No listening port selected."}
			return
		}
		entry := rows[clampInt(m.cursors[TabPorts], 0, len(rows)-1)]
		// Block protected processes immediately before opening any confirmation.
		if entry.Protected {
			reason := entry.ProtectReason
			if reason == "" {
				reason = "protected system process"
			}
			m.notice = notice{
				level: noticeError,
				text:  fmt.Sprintf("Blocked: %s (pid %d) cannot be killed (%s)", entry.ProcessName, entry.PID, reason),
			}
			return
		}
		if err := model.CheckKillSafety(entry.PID, entry.ProcessName, entry.User); err != nil {
			m.notice = notice{
				level: noticeError,
				text:  fmt.Sprintf("Blocked: %v", err),
			}
			return
		}
		m.confirm = &pendingConfirm{
			kind:        confirmKillTerm,
			targetLabel: fmt.Sprintf("%s (pid %d, port %d)", entry.ProcessName, entry.PID, entry.Port),
			pid:         entry.PID,
			allowForce:  true,
			prompt: fmt.Sprintf("%sTerminate %s (pid %d, port %d) with SIGTERM?  [y] confirm  [f] force SIGKILL  [N/Enter/Esc] cancel",
				prefix, entry.ProcessName, entry.PID, entry.Port),
		}

	case TabTunnels:
		rows := m.filteredTunnels()
		if len(rows) == 0 {
			m.notice = notice{level: noticeWarn, text: "No tunnel selected."}
			return
		}
		row := rows[clampInt(m.cursors[TabTunnels], 0, len(rows)-1)]
		if row.isActive {
			label := row.active.HostAlias
			if label == "" {
				label = fmt.Sprintf("pid %d", row.active.PID)
			}
			m.confirm = &pendingConfirm{
				kind:        confirmTunnelStop,
				targetLabel: label,
				pid:         row.active.PID,
				alias:       row.active.HostAlias,
				prompt: fmt.Sprintf("%sStop active SSH tunnel %s (pid %d)?  [y] confirm  [N/Enter/Esc] cancel",
					prefix, label, row.active.PID),
			}
		} else {
			if !row.config.HasForwards() {
				m.notice = notice{
					level: noticeWarn,
					text:  fmt.Sprintf("Host %q is a plain SSH alias with no LocalForward/RemoteForward/DynamicForward configured.", row.config.Alias),
				}
				return
			}
			m.confirm = &pendingConfirm{
				kind:        confirmTunnelStart,
				targetLabel: row.config.Alias,
				alias:       row.config.Alias,
				prompt: fmt.Sprintf("%sStart SSH tunnel %q?  [y] confirm  [N/Enter/Esc] cancel",
					prefix, row.config.Alias),
			}
		}

	case TabNetwork:
		m.confirm = &pendingConfirm{
			kind:        confirmDNSFlush,
			targetLabel: "dns-cache",
			prompt: fmt.Sprintf("%sFlush macOS DNS cache (dscacheutil -flushcache; sudo mDNSResponder command shown)?  [y] confirm  [N/Enter/Esc] cancel",
				prefix),
		}

	case TabContainers:
		rows := m.filteredContainers()
		if len(rows) == 0 {
			m.notice = notice{level: noticeWarn, text: "No container or service selected."}
			return
		}
		row := rows[clampInt(m.cursors[TabContainers], 0, len(rows)-1)]
		if row.isBrew {
			running := strings.EqualFold(row.brew.Status, "started")
			act := model.ActionStart
			prompt := fmt.Sprintf("%sStart Homebrew service %q?  [y] start  [N/Enter/Esc] cancel", prefix, row.brew.Name)
			if running {
				act = model.ActionStop
				prompt = fmt.Sprintf("%sHomebrew service %q is started.  [y] stop  [r] restart  [N/Enter/Esc] cancel", prefix, row.brew.Name)
			}
			m.confirm = &pendingConfirm{
				kind:        confirmBrewAction,
				targetLabel: row.brew.Name,
				name:        row.brew.Name,
				action:      act,
				allowSecond: running,
				prompt:      prompt,
			}
		} else {
			running := strings.EqualFold(row.container.State, "running")
			act := model.ActionStart
			prompt := fmt.Sprintf("%sStart container %q?  [y] start  [N/Enter/Esc] cancel", prefix, row.container.Name)
			if running {
				act = model.ActionStop
				prompt = fmt.Sprintf("%sContainer %q is running.  [y] stop  [r] restart  [N/Enter/Esc] cancel", prefix, row.container.Name)
			}
			m.confirm = &pendingConfirm{
				kind:        confirmContainerAction,
				targetLabel: row.container.Name,
				name:        row.container.Name,
				action:      act,
				allowSecond: running,
				prompt:      prompt,
			}
		}
	}
}

func (m *Model) handleConfirmKey(key string) (tea.Model, tea.Cmd) {
	c := m.confirm
	switch key {
	case "n", "N", "esc", "enter":
		m.confirm = nil
		m.notice = notice{level: noticeInfo, text: "Action canceled."}
		return m, nil

	case "f", "F":
		// Two-step confirmation for SIGKILL escalation.
		if c.kind == confirmKillTerm && c.allowForce {
			prefix := ""
			if m.dryRun {
				prefix = "[DRY-RUN] "
			}
			m.confirm = &pendingConfirm{
				kind:        confirmKillForce,
				targetLabel: c.targetLabel,
				pid:         c.pid,
				prompt: fmt.Sprintf("%sCONFIRM FORCE KILL: send SIGKILL to %s? Unsaved data may be lost.  [y] force kill  [N/Enter/Esc] cancel",
					prefix, c.targetLabel),
			}
			return m, nil
		}
		return m, nil

	case "r", "R":
		if c.allowSecond && (c.kind == confirmContainerAction || c.kind == confirmBrewAction) {
			c.action = model.ActionRestart
			m.confirm = nil
			return m, m.executeConfirmCmd(c)
		}
		return m, nil

	case "y", "Y":
		m.confirm = nil
		return m, m.executeConfirmCmd(c)
	}
	return m, nil
}

func (m *Model) executeConfirmCmd(c *pendingConfirm) tea.Cmd {
	baseCtx := m.ctx
	timeout := m.timeout
	dryRun := m.dryRun

	switch c.kind {
	case confirmKillTerm, confirmKillForce:
		p := m.providers.Ports
		pid := c.pid
		force := c.kind == confirmKillForce
		sig := model.SignalTerm
		if force {
			sig = model.SignalKill
		}
		return func() tea.Msg {
			if p == nil {
				return actionDoneMsg{tab: TabPorts, err: fmt.Errorf("%w: ports provider not configured", model.ErrNotAvailable)}
			}
			ctx, cancel := context.WithTimeout(baseCtx, timeout)
			defer cancel()
			res, err := p.Kill(ctx, model.KillOptions{
				PID:       pid,
				Signal:    sig,
				DryRun:    dryRun,
				ForceKill: force,
			})
			return actionDoneMsg{tab: TabPorts, res: res, err: err}
		}

	case confirmTunnelStart:
		p := m.providers.Tunnels
		alias := c.alias
		return func() tea.Msg {
			if p == nil {
				return actionDoneMsg{tab: TabTunnels, err: fmt.Errorf("%w: tunnels provider not configured", model.ErrNotAvailable)}
			}
			ctx, cancel := context.WithTimeout(baseCtx, timeout)
			defer cancel()
			res, err := p.Start(ctx, model.StartTunnelOptions{
				HostAlias: alias,
				DryRun:    dryRun,
			})
			return actionDoneMsg{tab: TabTunnels, res: res, err: err}
		}

	case confirmTunnelStop:
		p := m.providers.Tunnels
		pid := c.pid
		alias := c.alias
		return func() tea.Msg {
			if p == nil {
				return actionDoneMsg{tab: TabTunnels, err: fmt.Errorf("%w: tunnels provider not configured", model.ErrNotAvailable)}
			}
			ctx, cancel := context.WithTimeout(baseCtx, timeout)
			defer cancel()
			res, err := p.Stop(ctx, model.StopTunnelOptions{
				PID:    pid,
				Alias:  alias,
				DryRun: dryRun,
			})
			return actionDoneMsg{tab: TabTunnels, res: res, err: err}
		}

	case confirmDNSFlush:
		p := m.providers.Net
		return func() tea.Msg {
			if p == nil {
				return actionDoneMsg{tab: TabNetwork, err: fmt.Errorf("%w: network provider not configured", model.ErrNotAvailable)}
			}
			ctx, cancel := context.WithTimeout(baseCtx, timeout)
			defer cancel()
			res, err := p.FlushDNS(ctx, dryRun)
			return actionDoneMsg{tab: TabNetwork, res: res, err: err}
		}

	case confirmContainerAction:
		p := m.providers.Docker
		name := c.name
		act := c.action
		return func() tea.Msg {
			if p == nil {
				return actionDoneMsg{tab: TabContainers, err: fmt.Errorf("%w: docker provider not configured", model.ErrNotAvailable)}
			}
			ctx, cancel := context.WithTimeout(baseCtx, timeout)
			defer cancel()
			res, err := p.ContainerAction(ctx, name, act, dryRun)
			return actionDoneMsg{tab: TabContainers, res: res, err: err}
		}

	case confirmBrewAction:
		p := m.providers.Docker
		name := c.name
		act := c.action
		return func() tea.Msg {
			if p == nil {
				return actionDoneMsg{tab: TabContainers, err: fmt.Errorf("%w: docker provider not configured", model.ErrNotAvailable)}
			}
			ctx, cancel := context.WithTimeout(baseCtx, timeout)
			defer cancel()
			res, err := p.BrewServiceAction(ctx, name, act, dryRun)
			return actionDoneMsg{tab: TabContainers, res: res, err: err}
		}
	}

	return nil
}

func formatActionNotice(res model.ActionResult) string {
	var parts []string
	if res.DryRun {
		parts = append(parts, "[DRY-RUN]")
	}
	if res.Summary != "" {
		parts = append(parts, res.Summary)
	} else {
		parts = append(parts, fmt.Sprintf("%s %s", res.Action, res.Target))
	}
	if len(res.CommandLine) > 0 {
		parts = append(parts, "cmd: "+formatCommandLine(res.CommandLine))
	}
	if len(res.Warnings) > 0 {
		parts = append(parts, strings.Join(res.Warnings, "; "))
	}
	return strings.Join(parts, " | ")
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
