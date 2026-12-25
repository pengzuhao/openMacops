package tui

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/penghao/macops/internal/execx"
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

	case startAutoRefreshMsg:
		return m, m.scheduleTickCmd()

	case autoRefreshTickMsg:
		if m.autoRefreshPaused || msg.seq != m.tickSeq {
			return m, nil
		}
		nextTick := m.scheduleTickCmd()
		// Never disrupt active modals, confirmations, filter input, inline net check, or live logs.
		if m.confirm != nil || m.showLogs || m.showHelp || m.filtering || m.showNetCheck || m.isLoading() {
			return m, nextTick
		}
		return m, tea.Batch(m.refreshAllCmd(), nextTick)

	case logsLoadedMsg:
		if !m.showLogs || msg.target != m.logsTarget || m.logsFollowing {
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

	case logsStreamChunkMsg:
		if !m.showLogs || !m.logsFollowing || msg.sessionID != m.logsSessionID {
			return m, nil
		}
		m.logsLoading = false
		m.logsErr = ""
		m.logsLines = append(m.logsLines, msg.lines...)
		if len(m.logsLines) > maxLogBufferLines {
			excess := len(m.logsLines) - maxLogBufferLines
			m.logsLines = append([]string(nil), m.logsLines[excess:]...)
			if m.logsScroll > excess {
				m.logsScroll -= excess
			} else {
				m.logsScroll = 0
			}
		}
		if m.logsAutoScroll {
			maxScroll := len(m.logsLines) - m.logsViewportHeight()
			if maxScroll < 0 {
				maxScroll = 0
			}
			m.logsScroll = maxScroll
		}
		return m, waitForLogStreamCmd(msg.sessionID, msg.ch, msg.errCh)

	case logsStreamEndedMsg:
		if msg.sessionID != m.logsSessionID {
			return m, nil
		}
		m.logsLoading = false
		m.logsFollowing = false
		if m.logsCancel != nil {
			m.logsCancel()
			m.logsCancel = nil
		}
		if msg.err != nil && !errors.Is(msg.err, context.Canceled) && !errors.Is(msg.err, execx.ErrCanceled) {
			m.logsErr = msg.err.Error()
		}
		return m, nil

	case quickActionDoneMsg:
		if msg.err != nil {
			m.notice = notice{level: noticeError, text: msg.err.Error()}
			return m, nil
		}
		lvl := msg.level
		if lvl == noticeNone {
			lvl = noticeInfo
		}
		m.notice = notice{level: lvl, text: msg.text}
		return m, nil

	case netCheckDoneMsg:
		m.netCheckLoading = false
		if msg.err != nil {
			m.netCheckErr = msg.err.Error()
			return m, nil
		}
		m.netCheckErr = ""
		rec := netCheckRecord{
			target: msg.target,
			res:    msg.res,
		}
		m.netCheckResults = append([]netCheckRecord{rec}, m.netCheckResults...)
		if len(m.netCheckResults) > 6 {
			m.netCheckResults = m.netCheckResults[:6]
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
			maxScroll := m.maxHelpScroll()
			if m.helpScroll < maxScroll {
				m.helpScroll++
			}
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

	// Inline net check overlay consumes keys until dismissed.
	if m.showNetCheck {
		return m.handleNetCheckKey(msg)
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
			return m.openContainerLogs(false)
		}
		m.switchTab(Tab((int(m.activeTab) + 1) % tabCount))
		return m, nil

	case "f":
		if m.activeTab == TabContainers {
			return m.openContainerLogs(true)
		}
		return m, nil

	case "p":
		m.autoRefreshPaused = !m.autoRefreshPaused
		m.tickSeq++
		if m.autoRefreshPaused {
			m.notice = notice{level: noticeInfo, text: "Auto-refresh paused (press p to resume)"}
			return m, nil
		}
		m.notice = notice{level: noticeInfo, text: fmt.Sprintf("Auto-refresh resumed (every %s)", formatRefreshInterval(m.refreshInterval))}
		return m, m.scheduleTickCmd()

	case "o":
		return m.openInBrowser()

	case "c":
		return m.copyContextualToClipboard()

	case "n":
		m.openNetCheck()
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

func (m *Model) openContainerLogs(follow bool) (tea.Model, tea.Cmd) {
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
	target := strings.TrimSpace(row.container.Name)
	if target == "" {
		target = strings.TrimSpace(row.container.ID)
	}
	m.showLogs = true
	m.logsTarget = target
	m.logsErr = ""
	m.logsScroll = 0
	if follow {
		return m, m.startLogStreamCmd(target, 100)
	}
	m.stopLogStream()
	m.logsLoading = true
	m.logsLines = nil
	m.logsAutoScroll = true
	return m, m.fetchContainerLogsCmd(target, 100)
}

func (m *Model) handleLogsKey(key string) (tea.Model, tea.Cmd) {
	maxScroll := len(m.logsLines) - m.logsViewportHeight()
	if maxScroll < 0 {
		maxScroll = 0
	}
	switch key {
	case "esc", "q", "l":
		m.stopLogStream()
		m.showLogs = false
		m.logsLoading = false
		return m, nil
	case "f":
		if m.logsFollowing {
			m.stopLogStream()
			m.logsLoading = false
			return m, nil
		}
		if m.logsTarget != "" {
			return m, m.startLogStreamCmd(m.logsTarget, 100)
		}
		return m, nil
	case "r":
		if m.logsTarget != "" {
			if m.logsFollowing {
				return m, m.startLogStreamCmd(m.logsTarget, 100)
			}
			m.logsLoading = true
			m.logsErr = ""
			return m, m.fetchContainerLogsCmd(m.logsTarget, 100)
		}
		return m, nil
	case "j", "down":
		if m.logsScroll < maxScroll {
			m.logsScroll++
		}
		m.logsAutoScroll = m.logsScroll >= maxScroll
		return m, nil
	case "k", "up":
		if m.logsScroll > 0 {
			m.logsScroll--
		}
		m.logsAutoScroll = false
		return m, nil
	case "pgdown", "ctrl+d":
		m.logsScroll = clampInt(m.logsScroll+m.logsViewportHeight()/2+1, 0, maxScroll)
		m.logsAutoScroll = m.logsScroll >= maxScroll
		return m, nil
	case "pgup", "ctrl+u":
		m.logsScroll = clampInt(m.logsScroll-(m.logsViewportHeight()/2+1), 0, maxScroll)
		m.logsAutoScroll = false
		return m, nil
	case "g":
		m.logsScroll = 0
		m.logsAutoScroll = false
		return m, nil
	case "G":
		m.logsScroll = maxScroll
		m.logsAutoScroll = true
		return m, nil
	}
	return m, nil
}

func (m *Model) openInBrowser() (tea.Model, tea.Cmd) {
	var port int
	switch m.activeTab {
	case TabPorts:
		rows := m.filteredPorts()
		if len(rows) == 0 {
			m.notice = notice{level: noticeWarn, text: "No listening port selected."}
			return m, nil
		}
		entry := rows[clampInt(m.cursors[TabPorts], 0, len(rows)-1)]
		port = entry.Port

	case TabTunnels:
		rows := m.filteredTunnels()
		if len(rows) == 0 {
			m.notice = notice{level: noticeWarn, text: "No tunnel selected."}
			return m, nil
		}
		row := rows[clampInt(m.cursors[TabTunnels], 0, len(rows)-1)]
		p, ok := tunnelLocalBindPort(row)
		if !ok {
			m.notice = notice{level: noticeWarn, text: "Selected tunnel has no local port to open."}
			return m, nil
		}
		port = p

	default:
		m.notice = notice{level: noticeInfo, text: "Press o on Ports or Tunnels tab to open http://localhost:<port>."}
		return m, nil
	}

	url := fmt.Sprintf("http://localhost:%d", port)
	if m.dryRun {
		m.notice = notice{level: noticeWarn, text: fmt.Sprintf("[DRY-RUN] Would open %s", url)}
		return m, nil
	}

	runner := m.runner
	baseCtx := m.ctx
	timeout := m.timeout
	return m, func() tea.Msg {
		ctx, cancel := context.WithTimeout(baseCtx, timeout)
		defer cancel()
		_, err := runner.Run(ctx, execx.Command{
			Name: "open",
			Args: []string{url},
		})
		if err != nil {
			return quickActionDoneMsg{err: fmt.Errorf("failed to open %s: %w", url, err)}
		}
		return quickActionDoneMsg{text: fmt.Sprintf("Opened %s in browser", url), level: noticeInfo}
	}
}

func (m *Model) copyContextualToClipboard() (tea.Model, tea.Cmd) {
	var payload, label string

	switch m.activeTab {
	case TabPorts:
		rows := m.filteredPorts()
		if len(rows) == 0 {
			m.notice = notice{level: noticeWarn, text: "No listening port selected."}
			return m, nil
		}
		entry := rows[clampInt(m.cursors[TabPorts], 0, len(rows)-1)]
		payload = fmt.Sprintf("http://localhost:%d", entry.Port)
		label = fmt.Sprintf("Copied %s (pid %d, port %d)", payload, entry.PID, entry.Port)

	case TabTunnels:
		rows := m.filteredTunnels()
		if len(rows) == 0 {
			m.notice = notice{level: noticeWarn, text: "No tunnel selected."}
			return m, nil
		}
		row := rows[clampInt(m.cursors[TabTunnels], 0, len(rows)-1)]
		if port, ok := tunnelLocalBindPort(row); ok {
			payload = fmt.Sprintf("http://localhost:%d", port)
			alias := row.config.Alias
			if row.isActive {
				alias = row.active.HostAlias
			}
			if alias != "" {
				label = fmt.Sprintf("Copied %s (%s)", payload, alias)
			} else {
				label = fmt.Sprintf("Copied %s", payload)
			}
		} else if row.isActive {
			payload = strconv.Itoa(row.active.PID)
			label = fmt.Sprintf("Copied PID %s", payload)
		} else {
			payload = row.config.Alias
			label = fmt.Sprintf("Copied host alias %s", payload)
		}

	case TabNetwork:
		payload = dnsFlushClipboardCmd
		label = "Copied DNS flush command: " + dnsFlushClipboardCmd

	case TabContainers:
		rows := m.filteredContainers()
		if len(rows) == 0 {
			m.notice = notice{level: noticeWarn, text: "No container or service selected."}
			return m, nil
		}
		row := rows[clampInt(m.cursors[TabContainers], 0, len(rows)-1)]
		if row.isBrew {
			payload = row.brew.Name
			label = fmt.Sprintf("Copied brew service %s", payload)
		} else {
			payload = row.container.Name
			if payload == "" {
				payload = row.container.ID
			}
			shortID := row.container.ID
			if len(shortID) > 12 {
				shortID = shortID[:12]
			}
			if shortID != "" && shortID != payload {
				label = fmt.Sprintf("Copied container %s (%s)", payload, shortID)
			} else {
				label = fmt.Sprintf("Copied container %s", payload)
			}
		}

	default:
		m.notice = notice{level: noticeInfo, text: "Select Ports, Tunnels, Network, or Containers tab to copy."}
		return m, nil
	}

	runner := m.runner
	baseCtx := m.ctx
	timeout := m.timeout
	return m, func() tea.Msg {
		ctx, cancel := context.WithTimeout(baseCtx, timeout)
		defer cancel()
		_, err := runner.Run(ctx, execx.Command{
			Name:  "pbcopy",
			Stdin: []byte(payload),
		})
		if err != nil {
			return quickActionDoneMsg{err: fmt.Errorf("clipboard copy failed: %w", err)}
		}
		return quickActionDoneMsg{text: label, level: noticeInfo}
	}
}

func (m *Model) openNetCheck() {
	m.showNetCheck = true
	m.netCheckErr = ""
	// Smart pre-fill from selected Port or Tunnel row when available.
	switch m.activeTab {
	case TabPorts:
		rows := m.filteredPorts()
		if len(rows) > 0 {
			entry := rows[clampInt(m.cursors[TabPorts], 0, len(rows)-1)]
			m.netCheckInput = fmt.Sprintf("127.0.0.1:%d", entry.Port)
			return
		}
	case TabTunnels:
		rows := m.filteredTunnels()
		if len(rows) > 0 {
			row := rows[clampInt(m.cursors[TabTunnels], 0, len(rows)-1)]
			if port, ok := tunnelLocalBindPort(row); ok {
				m.netCheckInput = fmt.Sprintf("127.0.0.1:%d", port)
				return
			}
		}
	}
	if strings.TrimSpace(m.netCheckInput) == "" {
		m.netCheckInput = ""
	}
}

func (m *Model) handleNetCheckKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		m.showNetCheck = false
		m.netCheckLoading = false
		m.netCheckErr = ""
		return m, nil
	case tea.KeyEnter:
		if m.netCheckLoading {
			return m, nil
		}
		raw := strings.TrimSpace(m.netCheckInput)
		if raw == "" {
			raw = defaultNetCheckTarget
			m.netCheckInput = raw
		}
		host, portStr, err := net.SplitHostPort(raw)
		if err != nil || strings.TrimSpace(host) == "" {
			m.netCheckErr = fmt.Sprintf("target %q must be in host:port format", raw)
			return m, nil
		}
		port, err := strconv.Atoi(portStr)
		if err != nil {
			m.netCheckErr = fmt.Sprintf("invalid port %q", portStr)
			return m, nil
		}
		if err := model.ValidatePort(port); err != nil {
			m.netCheckErr = err.Error()
			return m, nil
		}
		m.netCheckErr = ""
		m.netCheckLoading = true
		p := m.providers.Net
		baseCtx := m.ctx
		timeout := m.timeout
		target := raw
		return m, func() tea.Msg {
			if p == nil {
				return netCheckDoneMsg{target: target, err: fmt.Errorf("%w: network provider not configured", model.ErrNotAvailable)}
			}
			ctx, cancel := context.WithTimeout(baseCtx, timeout)
			defer cancel()
			res, err := p.CheckPort(ctx, host, port)
			return netCheckDoneMsg{target: target, res: res, err: err}
		}
	case tea.KeyBackspace, tea.KeyDelete:
		cur := []rune(m.netCheckInput)
		if len(cur) > 0 {
			m.netCheckInput = string(cur[:len(cur)-1])
		}
		return m, nil
	case tea.KeyRunes:
		m.netCheckInput += string(msg.Runes)
		return m, nil
	}
	return m, nil
}

func formatRefreshInterval(d time.Duration) string {
	if d >= time.Second && d%time.Second == 0 {
		return fmt.Sprintf("%ds", int(d/time.Second))
	}
	return d.String()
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
			target := strings.TrimSpace(row.container.Name)
			if target == "" {
				target = strings.TrimSpace(row.container.ID)
			}
			running := strings.EqualFold(row.container.State, "running")
			act := model.ActionStart
			prompt := fmt.Sprintf("%sStart container %q?  [y] start  [N/Enter/Esc] cancel", prefix, target)
			if running {
				act = model.ActionStop
				prompt = fmt.Sprintf("%sContainer %q is running.  [y] stop  [r] restart  [N/Enter/Esc] cancel", prefix, target)
			}
			m.confirm = &pendingConfirm{
				kind:        confirmContainerAction,
				targetLabel: target,
				name:        target,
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
