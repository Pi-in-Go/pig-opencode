package frontend

import (
	"fmt"
	"strings"

	fe "github.com/MichaelKinsy/PiG/extensions/sdk/frontend"
)

// renderSidebarEnhancedLocked renders OpenCode v2.4.3's Session Sidebar with:
// - TitleShimmer header (animated shimmer highlight while title is pending rename)
// - Independent vertical scrolling with right-edge absolute scrollbar when content overflows
// - Collapsible Todo (>2 items, ▼/▶ toggle, `(N remaining)`) and MCP (>2 servers, ▼/▶ toggle)
// - Optional workspace Limit section, Modified Files, and Getting Started onboarding footer card
// - Interactive working directory:branch footer row
func (s *session) renderSidebarEnhancedLocked(width, height int, st opencodeStatus, footer fe.Footer, hasFooter bool) []string {
	aux := s.auxLocked()
	bg := s.theme.BackgroundPanel
	innerW := width - 4
	if innerW < 4 {
		innerW = 4
	}
	row := func(content string) string {
		return bgHex(bg) + "  " + ansiReset + padRightBg(content, bg, innerW) + bgHex(bg) + "  " + ansiReset
	}
	heading := func(title string) string {
		return row(ansiBold + fgHex(s.theme.Text) + bgHex(bg) + title + ansiReset)
	}

	// Track pending title shimmer when session has conversation but still has default title.
	title := "New Session"
	if hasFooter && strings.TrimSpace(footer.SessionName) != "" {
		title = strings.TrimSpace(footer.SessionName)
		aux.titlePending = false
		aux.lastSessionName = title
	} else if s.hasConversationLocked() {
		aux.titlePending = true
	}

	// Header section (fixed at top).
	var headerLines []string
	headerLines = append(headerLines, row(""))
	if aux.titlePending {
		headerLines = append(headerLines, row(s.renderTitleShimmerLocked(title, bg)))
	} else {
		headerLines = append(headerLines, heading(clipPlainToWidth(title, innerW)))
	}
	if st.goal != "" {
		headerLines = append(headerLines, row(fgHex(s.theme.Info)+bgHex(bg)+"◎ "+fgHex(s.theme.Text)+clipPlainToWidth(sanitizeSingleRow(st.goal), innerW-2)+ansiReset))
	}
	if st.autoAccept {
		headerLines = append(headerLines, row(fgHex(s.theme.Warning)+bgHex(bg)+"⚡ Auto-accept permissions"+ansiReset))
	}
	headerLines = append(headerLines, row(""))

	// Scrollable content section (`sidebar.content`).
	var bodyLines []string
	// Context
	bodyLines = append(bodyLines, heading("Context"))
	toks := 0
	pct := 0.0
	cost := 0.0
	if hasFooter {
		toks = footer.ContextUsage.Tokens
		pct = footer.ContextUsage.Percent
		cost = footer.UsageTotals.Cost
	}
	bodyLines = append(bodyLines, row(fgHex(s.theme.TextMuted)+bgHex(bg)+fmt.Sprintf("%s tokens", formatTokens(toks))+ansiReset))
	bodyLines = append(bodyLines, row(fgHex(s.theme.TextMuted)+bgHex(bg)+fmt.Sprintf("%.0f%% used", pct)+ansiReset))
	if cost >= 0.005 {
		bodyLines = append(bodyLines, row(fgHex(s.theme.TextMuted)+bgHex(bg)+fmt.Sprintf("$%.2f spent", cost)+ansiReset))
	}
	bodyLines = append(bodyLines, row(""))

	// Todo section (collapsible when > 2 items, hidden when empty per OpenCode sidebar/todo.tsx).
	if len(st.todos) > 0 {
		if !aux.sidebarTodoInit {
			aux.sidebarTodoOpen = len(st.todos) <= 2
			aux.sidebarTodoInit = true
		}
		if len(st.todos) > 2 {
			arrow := "▶"
			if aux.sidebarTodoOpen {
				arrow = "▼"
			}
			rem := countRemainingTodos(st.todos)
			hdr := ansiBold + fgHex(s.theme.Text) + bgHex(bg) + arrow + " Todo" + ansiReset
			if !aux.sidebarTodoOpen {
				hdr += fgHex(s.theme.TextMuted) + bgHex(bg) + fmt.Sprintf(" (%d remaining)", rem) + ansiReset
			}
			bodyLines = append(bodyLines, row(hdr))
		} else {
			bodyLines = append(bodyLines, heading("Todo"))
		}
		if len(st.todos) <= 2 || aux.sidebarTodoOpen {
			for _, td := range st.todos {
				bodyLines = append(bodyLines, row(fgHex(s.theme.Text)+bgHex(bg)+clipPlainToWidth(sanitizeSingleRow(td), innerW)+ansiReset))
			}
		}
		bodyLines = append(bodyLines, row(""))
	}
	// Modified Files (hidden when empty, matching upstream sidebar/files.tsx).
	if len(st.modified) > 0 {
		bodyLines = append(bodyLines, heading("Modified Files"))
		for _, mf := range st.modified {
			bodyLines = append(bodyLines, row(fgHex(s.theme.Text)+bgHex(bg)+clipPlainToWidth(sanitizeSingleRow(mf), innerW)+ansiReset))
		}
		bodyLines = append(bodyLines, row(""))
	}
	// MCP section (collapsible when > 2 servers, per-server status rows matching OpenCode sidebar/mcp.tsx).
	mcpServers := parseMcpSidebarServers(st.mcp)
	if len(mcpServers) > 2 {
		if !aux.sidebarMcpInit {
			aux.sidebarMcpOpen = false
			aux.sidebarMcpInit = true
		}
		arrow := "▶"
		if aux.sidebarMcpOpen {
			arrow = "▼"
		}
		hdr := ansiBold + fgHex(s.theme.Text) + bgHex(bg) + arrow + " MCP" + ansiReset
		if !aux.sidebarMcpOpen {
			hdr += fgHex(s.theme.TextMuted) + bgHex(bg) + fmt.Sprintf(" (%d active)", len(mcpServers)) + ansiReset
		}
		bodyLines = append(bodyLines, row(hdr))
		if aux.sidebarMcpOpen {
			for _, srv := range mcpServers {
				srv = s.applyFailedMcpStatusLocked(srv)
				bodyLines = append(bodyLines, row(renderMcpSidebarRow(s.theme, bg, srv, innerW)))
			}
		}
	} else if len(mcpServers) > 0 {
		bodyLines = append(bodyLines, heading("MCP"))
		for _, srv := range mcpServers {
			srv = s.applyFailedMcpStatusLocked(srv)
			bodyLines = append(bodyLines, row(renderMcpSidebarRow(s.theme, bg, srv, innerW)))
		}
	} else if st.mcp != "" {
		bodyLines = append(bodyLines, heading("MCP"))
		bodyLines = append(bodyLines, row(fgHex(s.theme.TextMuted)+bgHex(bg)+clipPlainToWidth(st.mcp, innerW)+ansiReset))
	}
	// Footer section (`sidebar.footer`: onboarding card if no model/provider & height >= 22, cwd:branch, version).
	var footerLines []string
	if hasFooter && footer.Provider == "" && strings.TrimSpace(footer.Model) == "" && !aux.onboardingDism && height >= 22 {
		footerLines = append(footerLines,
			row(fgHex(s.theme.Info)+bgHex(bg)+"⬖ "+ansiBold+fgHex(s.theme.Text)+"Getting started"+ansiReset),
			row(fgHex(s.theme.TextMuted)+bgHex(bg)+"Connect provider "+fgHex(s.theme.Text)+"/connect"+ansiReset),
			row(""),
		)
	}
	if hasFooter && footer.Cwd != "" {
		loc := abbreviateHomePath(footer.Cwd)
		if footer.GitBranch != "" {
			loc += ":" + footer.GitBranch
		}
		footerLines = append(footerLines, row(fgHex(s.theme.TextMuted)+bgHex(bg)+truncateFilePath(loc, innerW)+ansiReset))
	}
	footerLines = append(footerLines, row(""))

	// Compute vertical scroll window for bodyLines.
	avail := height - len(headerLines) - len(footerLines)
	if avail < 1 {
		avail = 1
	}
	aux.sidebarMaxScr = len(bodyLines) - avail
	if aux.sidebarMaxScr < 0 {
		aux.sidebarMaxScr = 0
	}
	if aux.sidebarScroll > aux.sidebarMaxScr {
		aux.sidebarScroll = aux.sidebarMaxScr
	}
	if aux.sidebarScroll < 0 {
		aux.sidebarScroll = 0
	}

	var visibleBody []string
	if len(bodyLines) <= avail {
		visibleBody = append(visibleBody, bodyLines...)
		for len(visibleBody) < avail {
			visibleBody = append(visibleBody, row(""))
		}
	} else {
		visibleBody = append(visibleBody, bodyLines[aux.sidebarScroll:aux.sidebarScroll+avail]...)
		// Overlay 1-cell absolute scrollbar on right edge of sidebar.
		thumbH := avail * avail / len(bodyLines)
		if thumbH < 1 {
			thumbH = 1
		}
		thumbTop := 0
		if aux.sidebarMaxScr > 0 {
			thumbTop = aux.sidebarScroll * (avail - thumbH) / aux.sidebarMaxScr
		}
		for i := range visibleBody {
			ch := fgHex(s.theme.BorderSubtle) + bgHex(bg) + "│" + ansiReset
			if i >= thumbTop && i < thumbTop+thumbH {
				ch = fgHex(s.theme.TextMuted) + bgHex(bg) + "┃" + ansiReset
			}
			visibleBody[i] = padRightBg(clipANSI(visibleBody[i], width-1), bg, width-1) + ch
		}
	}

	out := make([]string, 0, height)
	out = append(out, headerLines...)
	out = append(out, visibleBody...)
	out = append(out, footerLines...)
	return out
}

// renderTitleShimmerLocked renders an animated shimmer sweep across a pending session title.
func (s *session) renderTitleShimmerLocked(title, bg string) string {
	runes := []rune(title)
	if len(runes) == 0 {
		return ""
	}
	pos := s.spinFrame % (len(runes) + 4)
	var b strings.Builder
	b.WriteString(ansiBold)
	for i, r := range runes {
		dist := i - pos
		if dist < 0 {
			dist = -dist
		}
		col := s.theme.TextMuted
		if dist == 0 {
			col = s.theme.Text
		} else if dist == 1 {
			col = tint(s.theme.TextMuted, s.theme.Text, 0.5)
		}
		b.WriteString(fgHex(col) + bgHex(bg) + string(r))
	}
	b.WriteString(ansiReset)
	return b.String()
}

func countRemainingTodos(todos []string) int {
	rem := 0
	for _, t := range todos {
		if !strings.HasPrefix(strings.TrimSpace(t), "[✓]") && !strings.HasPrefix(strings.TrimSpace(t), "[x]") {
			rem++
		}
	}
	return rem
}

func parseMcpSidebarServers(mcp string) []string {
	mcp = strings.TrimSpace(mcp)
	if mcp == "" {
		return nil
	}
	l := strings.IndexByte(mcp, '(')
	r := strings.LastIndexByte(mcp, ')')
	if l >= 0 && r > l+1 {
		parts := strings.Split(mcp[l+1:r], ",")
		var out []string
		for _, p := range parts {
			if t := strings.TrimSpace(p); t != "" {
				out = append(out, t)
			}
		}
		return out
	}
	return nil
}

// applyFailedMcpStatusLocked overlays real failed MCP server status captured from PiG's
// startup "MCP servers need attention:" toast onto a sidebar server entry so failed servers
// display "• <name>   Error" instead of defaulting to "Connected".
func (s *session) applyFailedMcpStatusLocked(srv string) string {
	if len(s.mcpFailed) == 0 {
		return srv
	}
	name := srv
	if idx := strings.IndexByte(srv, ':'); idx > 0 {
		name = strings.TrimSpace(srv[:idx])
	}
	if _, failed := s.mcpFailed[name]; failed {
		return name + ":error"
	}
	return srv
}

func renderMcpSidebarRow(theme ThemePalette, bg, srv string, width int) string {
	name := srv
	statusLabel := "Connected"
	dotColor := theme.Success
	statusColor := theme.TextMuted
	if idx := strings.IndexByte(srv, ':'); idx > 0 {
		name = strings.TrimSpace(srv[:idx])
		rawSt := strings.ToLower(strings.TrimSpace(srv[idx+1:]))
		switch rawSt {
		case "failed", "error":
			statusLabel = "Error"
			dotColor = theme.Error
			statusColor = theme.Error
		case "pending", "connecting":
			statusLabel = "Connecting"
			dotColor = theme.TextMuted
		case "disabled":
			statusLabel = "Disabled"
			dotColor = theme.TextMuted
		case "needs_auth", "auth":
			statusLabel = "Sign in"
			dotColor = theme.Warning
		}
	}
	left := fgHex(dotColor) + bgHex(bg) + "• " + ansiBold + fgHex(theme.Text) + name + ansiReset
	right := fgHex(statusColor) + bgHex(bg) + statusLabel + ansiReset
	gap := width - visibleWidth(left) - visibleWidth(right)
	if gap < 1 {
		maxName := width - 2 - visibleWidth(statusLabel) - 1
		if maxName < 3 {
			return clipANSI(left, width)
		}
		left = fgHex(dotColor) + bgHex(bg) + "• " + ansiBold + fgHex(theme.Text) + clipPlainToWidth(name, maxName) + ansiReset
		gap = width - visibleWidth(left) - visibleWidth(right)
		if gap < 1 {
			gap = 1
		}
	}
	return left + bgHex(bg) + strings.Repeat(" ", gap) + right
}

// ScrollSidebarLocked adjusts the independent sidebar scroll offset.
func (s *session) ScrollSidebarLocked(delta int) {
	aux := s.auxLocked()
	aux.sidebarScroll += delta
	if aux.sidebarScroll < 0 {
		aux.sidebarScroll = 0
	}
	if aux.sidebarScroll > aux.sidebarMaxScr {
		aux.sidebarScroll = aux.sidebarMaxScr
	}
}

// ToggleSidebarTodoCollapseLocked toggles the collapsible Todo section in the sidebar.
func (s *session) ToggleSidebarTodoCollapseLocked() {
	aux := s.auxLocked()
	aux.sidebarTodoInit = true
	aux.sidebarTodoOpen = !aux.sidebarTodoOpen
}

// ToggleSidebarMcpCollapseLocked toggles the collapsible MCP section in the sidebar.
func (s *session) ToggleSidebarMcpCollapseLocked() {
	aux := s.auxLocked()
	aux.sidebarMcpInit = true
	aux.sidebarMcpOpen = !aux.sidebarMcpOpen
}
