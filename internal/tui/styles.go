package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/penghao/macops/internal/model"
)

// Minimalist full-width engineering palette inspired by tw93/mole.
var (
	colorFg        = lipgloss.AdaptiveColor{Light: "#18181B", Dark: "#E4E4E7"}
	colorMuted     = lipgloss.AdaptiveColor{Light: "#71717A", Dark: "#8E8E93"}
	colorSubtle    = lipgloss.AdaptiveColor{Light: "#D4D4D8", Dark: "#3F3F46"}
	colorAccent    = lipgloss.AdaptiveColor{Light: "#0F766E", Dark: "#2DD4BF"}
	colorAccentBg  = lipgloss.AdaptiveColor{Light: "#CCFBF1", Dark: "#134E4A"}
	colorCursorBg  = lipgloss.AdaptiveColor{Light: "#E4E4E7", Dark: "#27272A"}
	colorOK        = lipgloss.AdaptiveColor{Light: "#15803D", Dark: "#4ADE80"}
	colorWarn      = lipgloss.AdaptiveColor{Light: "#B45309", Dark: "#FBBF24"}
	colorDanger    = lipgloss.AdaptiveColor{Light: "#B91C1C", Dark: "#F87171"}
	colorProtected = lipgloss.AdaptiveColor{Light: "#6D28D9", Dark: "#C084FC"}

	styleBrand = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorAccent)

	styleMuted = lipgloss.NewStyle().
			Foreground(colorMuted)

	styleText = lipgloss.NewStyle().
			Foreground(colorFg)

	styleRule = lipgloss.NewStyle().
			Foreground(colorSubtle)

	styleTabActive = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorAccent).
			Background(colorAccentBg).
			Padding(0, 1)

	styleTabInactive = lipgloss.NewStyle().
				Foreground(colorMuted).
				Padding(0, 1)

	styleTableHeader = lipgloss.NewStyle().
				Bold(true).
				Foreground(colorMuted)

	styleCursorRow = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorFg).
			Background(colorCursorBg)

	styleCard = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorSubtle).
			Padding(0, 1)

	styleConfirmBox = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorWarn).
			Padding(0, 1)

	styleDangerBox = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorDanger).
			Padding(0, 1)

	styleNoticeOK = lipgloss.NewStyle().
			Foreground(colorOK).
			Bold(true)

	styleNoticeWarn = lipgloss.NewStyle().
			Foreground(colorWarn).
			Bold(true)

	styleNoticeErr = lipgloss.NewStyle().
			Foreground(colorDanger).
			Bold(true)

	styleKey = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorAccent)

	stylePillOK = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorOK)

	stylePillWarn = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorWarn)

	stylePillOff = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorMuted)

	stylePillProtected = lipgloss.NewStyle().
				Bold(true).
				Foreground(colorProtected)

	stylePillDryRun = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorWarn)

	styleHelpBox = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorAccent).
			Padding(0, 1)

	styleDetailBox = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorSubtle).
			Padding(0, 1)
)

func statusPill(a model.Availability) string {
	switch a {
	case model.StatusAvailable:
		return stylePillOK.Render("[OK]")
	case model.StatusDegraded:
		return stylePillWarn.Render("[WARN]")
	case model.StatusUnavailable:
		return stylePillOff.Render("[OFF]")
	default:
		return stylePillOff.Render("[...]")
	}
}

func horizontalRule(width int) string {
	if width < 1 {
		width = 1
	}
	return styleRule.Render(strings.Repeat("─", width))
}

// truncateCell trims s to at most width display columns (ellipsis-capped) and pads with spaces.
func truncateCell(s string, width int) string {
	if width <= 0 {
		return ""
	}
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\t", " ")
	w := lipgloss.Width(s)
	if w > width {
		trimmed := truncatePlain(s, width)
		tw := lipgloss.Width(trimmed)
		if tw < width {
			return trimmed + strings.Repeat(" ", width-tw)
		}
		return trimmed
	}
	if w < width {
		return s + strings.Repeat(" ", width-w)
	}
	return s
}

// truncatePlain trims s to at most width display columns without adding trailing spaces.
func truncatePlain(s string, width int) string {
	if width <= 0 {
		return ""
	}
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\t", " ")
	if lipgloss.Width(s) <= width {
		return s
	}
	if width <= 1 {
		return "…"
	}
	var b strings.Builder
	curW := 0
	limit := width - 1
	for _, r := range s {
		rw := lipgloss.Width(string(r))
		if curW+rw > limit {
			break
		}
		b.WriteRune(r)
		curW += rw
	}
	b.WriteRune('…')
	return b.String()
}

func clampInt(v, minV, maxV int) int {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}
