package frontend

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	fe "github.com/MichaelKinsy/PiG/extensions/sdk/frontend"
	"github.com/MichaelKinsy/PiG/extensions/sdk/tui"
)

// sessionAuxState holds session-view runtime state owned by session_*.go and render.go
// without requiring edits to frontend.go's session struct.
type sessionAuxState struct {
	userMsgTimes    map[string]time.Time
	lastSwitchSeq   string
	switchNotices   []sessionSwitchNotice
	turnTokenExpand map[string]bool
	showTurnTokens  bool
	instrExpanded   bool
	btwLastRaw      string
	btwPendingQ     string
	btwModalOpen    bool
	btwQuestion     string
	btwAnswer       string
	btwScroll       int
	btwCopied       bool
	sidebarScroll   int
	sidebarMaxScr   int
	sidebarMcpOpen  bool
	sidebarTodoOpen bool
	sidebarMcpInit  bool
	sidebarTodoInit bool
	onboardingDism  bool
	titlePending    bool
	lastSessionName string
	// Composer drawer (Subagents / Shell / Scripts).
	drawerOpen   bool
	drawerTab    string // "subagents" | "shell" | "scripts"
	drawerIdx    int
	drawerActive bool // Ctrl+A active-only filter for subagents
	// Diff viewer side panel / fullscreen route.
	diffOpen       bool
	diffFullscreen bool
	diffSource     string // "all" | "committed" | "uncommitted" | "last_turn"
	diffTreeOpen   bool
	diffSingle     bool
	diffSplit      bool
	diffHelpOpen   bool
	diffScroll     int
	diffFileIdx    int
	diffReviewed   map[string]bool
	// Form prompt review tab & external URL ack state.
	formReviewTab bool
	formExtAck    map[string]bool
	formExtCopied string
	// History loading indicator state.
	loadingHistory bool
	// Notification dedup tracking.
	notifiedKeys map[string]bool
}

type sessionSwitchNotice struct {
	afterUserTurn int
	kind          string // "agent" | "model" | "location"
	from          string
	to            string
}

var (
	sessionAuxMu  sync.Mutex
	sessionAuxMap = map[*session]*sessionAuxState{}
)

func (s *session) auxLocked() *sessionAuxState {
	sessionAuxMu.Lock()
	defer sessionAuxMu.Unlock()
	st := sessionAuxMap[s]
	if st == nil {
		st = &sessionAuxState{
			userMsgTimes:    make(map[string]time.Time),
			turnTokenExpand: make(map[string]bool),
			diffReviewed:    make(map[string]bool),
			formExtAck:      make(map[string]bool),
			notifiedKeys:    make(map[string]bool),
			diffSource:      "uncommitted",
			diffTreeOpen:    true,
			drawerTab:       "subagents",
		}
		sessionAuxMap[s] = st
	}
	return st
}

// userMessageTimeLocked returns a stable local creation timestamp for a user message node ID.
func (s *session) userMessageTimeLocked(nodeID string) time.Time {
	aux := s.auxLocked()
	if ts, ok := aux.userMsgTimes[nodeID]; ok {
		return ts
	}
	now := time.Now()
	aux.userMsgTimes[nodeID] = now
	return now
}

// ingestSwitchStatusLocked records a new agent/model/location switch event from
// `opencode:switch=<seq>|<kind>|<from>|<to>` so it renders as a persistent transcript entry.
func (s *session) ingestSwitchStatusLocked(raw string, currentUserTurn int) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return
	}
	aux := s.auxLocked()
	if raw == aux.lastSwitchSeq {
		return
	}
	parts := strings.SplitN(raw, "|", 4)
	if len(parts) < 4 {
		return
	}
	aux.lastSwitchSeq = raw
	aux.switchNotices = append(aux.switchNotices, sessionSwitchNotice{
		afterUserTurn: currentUserTurn,
		kind:          strings.ToLower(strings.TrimSpace(parts[1])),
		from:          strings.TrimSpace(parts[2]),
		to:            strings.TrimSpace(parts[3]),
	})
}

// renderSwitchNoticeLocked renders OpenCode v2.4.3's SessionSwitchMessageV2
// (agent-switched, model-switched, location-switched).
func (s *session) renderSwitchNoticeLocked(n sessionSwitchNotice, width int) string {
	switch n.kind {
	case "location":
		line := styleFg(s.theme.TextMuted, "↳ Moved to ") + styleFg(s.theme.Info, sanitizeSingleRow(n.to))
		return clipANSI("   "+line, width)
	case "agent":
		to := titleCaseWord(n.to)
		var text string
		if n.from != "" && !strings.EqualFold(n.from, n.to) {
			text = fmt.Sprintf("Switched agent from %s to %s", titleCaseWord(n.from), to)
		} else {
			text = fmt.Sprintf("Switched agent to %s", to)
		}
		return clipANSI("   "+styleFg(s.theme.TextMuted, text), width)
	case "model":
		var text string
		if n.from != "" && n.from != n.to {
			text = fmt.Sprintf("Switched model from %s to %s", n.from, n.to)
		} else {
			text = fmt.Sprintf("Switched model to %s", n.to)
		}
		return clipANSI("   "+styleFg(s.theme.TextMuted, text), width)
	default:
		return ""
	}
}

func titleCaseWord(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// renderInstructionsGroupLocked renders OpenCode v2.4.3's InstructionsGroup:
// `◈ Instructions: N file(s)` with click toggle expanding individual loaded paths.
func (s *session) renderInstructionsGroupLocked(paths []string, expanded bool, width int) []string {
	if len(paths) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(paths))
	unique := make([]string, 0, len(paths))
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		unique = append(unique, p)
	}
	if len(unique) == 0 {
		return nil
	}
	unit := "files"
	if len(unique) == 1 {
		unit = "file"
	}
	header := fmt.Sprintf("◈ Instructions: %d %s", len(unique), unit)
	out := []string{clipANSI("   "+styleFg(s.theme.TextMuted, header), width)}
	if expanded {
		for _, p := range unique {
			out = append(out, clipANSI("      "+styleFg(s.theme.TextMuted, "↳ "+sanitizeSingleRow(p)), width))
		}
	}
	return out
}

// renderFreeLimitNoticeLocked renders OpenCode v2.4.3's FreeLimitNotice banner when
// an assistant turn fails with a provider free-limit error.
func (s *session) renderFreeLimitNoticeLocked(errText string, width int) []string {
	lower := strings.ToLower(errText)
	if !strings.Contains(lower, "free-limit") && !strings.Contains(lower, "free limit") && !strings.Contains(lower, "free messages") {
		return nil
	}
	line1 := styleFg(s.theme.TextMuted, "You've used today's free messages.")
	line2 := styleFg(s.theme.TextMuted, "Upgrade to OpenCode Go → ") +
		styleFg(s.theme.Text, "/connect") +
		styleFg(s.theme.TextMuted, " · Switch model → ") +
		styleFg(s.theme.Text, "/models")
	return []string{
		clipANSI(line1, width),
		clipANSI(line2, width),
	}
}

// renderTurnTokenUsageLocked renders OpenCode v2.4.3's collapsible TurnTokenUsage debug row
// (`+/- Tokens: N steps · latest: X new · Y cached · Z total`) with per-step table on expand.
func (s *session) renderTurnTokenUsageLocked(turnID string, turn fe.AssistantTurn, width int) []string {
	aux := s.auxLocked()
	if !aux.showTurnTokens || turn.TurnUsage == nil {
		return nil
	}
	u := turn.TurnUsage
	total := u.Input + u.Output + u.CacheRead + u.CacheWrite
	if total == 0 {
		return nil
	}
	newTok := total - u.CacheRead
	expanded := aux.turnTokenExpand[turnID]
	prefix := "+ "
	if expanded {
		prefix = "- "
	}
	summary := styleFg(s.theme.TextMuted, prefix) +
		styleFgBold(s.theme.TextMuted, "Tokens") +
		styleFg(s.theme.TextMuted, fmt.Sprintf(": 1 step · latest: %s new · %s cached · %s total",
			formatCommaInt(newTok), formatCommaInt(u.CacheRead), formatCommaInt(total)))
	out := []string{clipANSI(summary, width)}
	if expanded {
		hdr := fmt.Sprintf("  %-10s  %10s  %10s  %10s", "Step", "New", "Cached", "Total")
		row := fmt.Sprintf("  %-10s  %10s  %10s  %10s", "stop", formatCommaInt(newTok), formatCommaInt(u.CacheRead), formatCommaInt(total))
		out = append(out,
			clipANSI(styleFg(s.theme.TextMuted, ansiItalic+hdr), width),
			clipANSI(styleFg(s.theme.TextMuted, row), width),
		)
	}
	return out
}

func formatCommaInt(n int) string {
	s := fmt.Sprintf("%d", n)
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	rem := len(s) % 3
	if rem > 0 {
		b.WriteString(s[:rem])
		if len(s) > rem {
			b.WriteByte(',')
		}
	}
	for i := rem; i < len(s); i += 3 {
		if i > rem {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

// renderLocationMissingCardLocked renders OpenCode v2.4.3's SessionLocationMissing recovery card
// when the active session's working directory no longer exists.
func (s *session) renderLocationMissingCardLocked(dir string, width int) []string {
	if strings.TrimSpace(dir) == "" || width < 20 {
		return nil
	}
	bg := s.theme.BackgroundPanel
	bd := s.theme.Warning
	innerW := width - 3
	if innerW < 10 {
		innerW = 10
	}
	bar := fgHex(bd) + bgHex(bg) + "┃" + ansiReset
	row := func(content string) string {
		return bar + bgHex(bg) + "  " + ansiReset + padRightBg(content, bg, innerW)
	}
	return []string{
		row(""),
		row(ansiBold + fgHex(s.theme.Warning) + bgHex(bg) + "△ Session location unavailable" + ansiReset),
		row(fgHex(s.theme.TextMuted) + bgHex(bg) + clipPlainToWidth(sanitizeSingleRow(dir), innerW) + ansiReset),
		row(""),
		row(fgHex(s.theme.Text) + bgHex(bg) + "Choose directory" + fgHex(s.theme.TextMuted) + "  /cd <path> to move session" + ansiReset),
		row(""),
	}
}

// renderSessionImagesStripLocked renders OpenCode v2.4.3's SessionImages inline badge strip
// (up to 3 image chips + `+N more`) when tool output or user message references images.
func (s *session) renderSessionImagesStripLocked(images []string, width int) []string {
	if len(images) == 0 || width < 16 {
		return nil
	}
	bg := s.theme.BackgroundElement
	shown := images
	extra := 0
	if len(shown) > 3 {
		extra = len(shown) - 3
		shown = shown[:3]
	}
	var chips []string
	for _, img := range shown {
		label := clipPlainToWidth(sanitizeSingleRow(img), 24)
		chips = append(chips, fgHex(s.theme.Info)+bgHex(bg)+" 🖼 "+fgHex(s.theme.Text)+label+" "+ansiReset)
	}
	if extra > 0 {
		chips = append(chips, styleFg(s.theme.TextMuted, fmt.Sprintf("+%d more", extra)))
	}
	return []string{clipANSI("   "+strings.Join(chips, " "), width)}
}

// applyScrollbarToTranscriptLocked overlays a 1-column vertical scrollbar on the right edge
// of the visible transcript lines when config.session.scrollbar is enabled (`s.showScrollbar`).
func (s *session) applyScrollbarToTranscriptLocked(lines []string, cols, startIdx, total int) []string {
	if !s.showScrollbar || total <= len(lines) || len(lines) == 0 || cols < 10 {
		return lines
	}
	h := len(lines)
	thumbH := h * h / total
	if thumbH < 1 {
		thumbH = 1
	}
	if thumbH > h {
		thumbH = h
	}
	maxStart := total - h
	thumbTop := 0
	if maxStart > 0 {
		thumbTop = startIdx * (h - thumbH) / maxStart
	}
	out := make([]string, len(lines))
	trackCh := styleFg(s.theme.BorderSubtle, "│")
	thumbCh := styleFg(s.theme.TextMuted, "┃")
	for i, l := range lines {
		base := padRightANSI(clipANSI(l, cols-1), cols-1)
		if i >= thumbTop && i < thumbTop+thumbH {
			out[i] = base + thumbCh
		} else {
			out[i] = base + trackCh
		}
	}
	return out
}

// --- Message boundary navigation (tui-routes:session:message-boundary-navigation) ---

// JumpNextUserMessageLocked jumps the transcript viewport to the next user message boundary.
func (s *session) JumpNextUserMessageLocked() bool {
	if len(s.userMessages) == 0 {
		return false
	}
	curTop := s.lastTranscriptStart
	for _, um := range s.userMessages {
		if um.lineIdx > curTop {
			s.scrollToTranscriptLineLocked(um.lineIdx)
			return true
		}
	}
	s.scrollOffset = 0
	return true
}

// JumpPrevUserMessageLocked jumps the transcript viewport to the previous user message boundary.
func (s *session) JumpPrevUserMessageLocked() bool {
	if len(s.userMessages) == 0 {
		return false
	}
	curTop := s.lastTranscriptStart
	for i := len(s.userMessages) - 1; i >= 0; i-- {
		if s.userMessages[i].lineIdx < curTop {
			s.scrollToTranscriptLineLocked(s.userMessages[i].lineIdx)
			return true
		}
	}
	s.scrollToTranscriptLineLocked(s.userMessages[0].lineIdx)
	return true
}

// JumpLastUserMessageLocked jumps to the most recent user message (alt+end / session.messages_last_user).
func (s *session) JumpLastUserMessageLocked() bool {
	if len(s.userMessages) == 0 {
		return false
	}
	s.scrollToTranscriptLineLocked(s.userMessages[len(s.userMessages)-1].lineIdx)
	return true
}

// ToggleScrollbarLocked toggles the vertical transcript scrollbar (session.toggle.scrollbar).
func (s *session) ToggleScrollbarLocked() {
	s.showScrollbar = !s.showScrollbar
}

// ToggleTurnTokensLocked toggles the collapsible TurnTokenUsage debug row.
func (s *session) ToggleTurnTokensLocked() {
	aux := s.auxLocked()
	aux.showTurnTokens = !aux.showTurnTokens
}

// --- /btw pending spinner & Answer modal dialog (btw:pending-spinner, btw:answer-dialog) ---

func (s *session) syncBtwStatusLocked(raw string) {
	aux := s.auxLocked()
	raw = strings.TrimSpace(raw)
	if raw == "" {
		aux.btwPendingQ = ""
		aux.btwLastRaw = ""
		return
	}
	if strings.HasPrefix(raw, "pending|") {
		aux.btwPendingQ = strings.TrimSpace(strings.TrimPrefix(raw, "pending|"))
		aux.btwLastRaw = raw
		return
	}
	if strings.HasPrefix(raw, "answer|") {
		aux.btwPendingQ = ""
		if raw != aux.btwLastRaw {
			aux.btwLastRaw = raw
			rest := strings.TrimPrefix(raw, "answer|")
			parts := strings.SplitN(rest, "|", 2)
			aux.btwQuestion = strings.TrimSpace(parts[0])
			if len(parts) > 1 {
				aux.btwAnswer = strings.TrimSpace(parts[1])
			} else {
				aux.btwAnswer = ""
			}
			aux.btwScroll = 0
			aux.btwCopied = false
			aux.btwModalOpen = true
		}
	}
}

// handleBtwModalInputLocked handles scrolling, copy (`c`), and close (`esc`/`q`) for the /btw Answer modal.
func (s *session) handleBtwModalInputLocked(data string) bool {
	aux := s.auxLocked()
	if !aux.btwModalOpen {
		return false
	}
	switch {
	case tui.MatchesKey(data, tui.Key.Escape) || data == "q":
		aux.btwModalOpen = false
		return true
	case tui.MatchesKey(data, tui.Key.Up) || data == "k":
		if aux.btwScroll > 0 {
			aux.btwScroll--
		}
		return true
	case tui.MatchesKey(data, tui.Key.Down) || data == "j":
		aux.btwScroll++
		return true
	case tui.MatchesKey(data, tui.Key.PageUp):
		aux.btwScroll -= 10
		if aux.btwScroll < 0 {
			aux.btwScroll = 0
		}
		return true
	case tui.MatchesKey(data, tui.Key.PageDown):
		aux.btwScroll += 10
		return true
	case tui.MatchesKey(data, tui.Key.Home):
		aux.btwScroll = 0
		return true
	case tui.MatchesKey(data, tui.Key.End):
		aux.btwScroll = 10000
		return true
	case data == "c" || data == "C":
		if aux.btwAnswer != "" {
			s.writeOSC52ClipboardLocked(aux.btwAnswer)
			aux.btwCopied = true
		}
		return true
	}
	return true
}

// renderBtwAnswerModalLocked renders OpenCode v2.4.3's large centered /btw Answer dialog
// with question header, scrollable markdown body, and `c copy` (`✓ copied`) / `esc close` footer.
func (s *session) renderBtwAnswerModalLocked(cols, rows int) []string {
	aux := s.auxLocked()
	_, inset, innerW := dialogDimensions(cols, 88)
	bg := s.theme.popupBg()

	bodyLines := s.renderMarkdownBodyLocked(aux.btwAnswer, innerW)
	if len(bodyLines) == 0 {
		bodyLines = []string{fgHex(s.theme.TextMuted) + bgHex(bg) + "(no answer)" + ansiReset}
	}
	maxBody := rows*6/10 - 6
	if maxBody < 5 {
		maxBody = 5
	}
	maxOff := len(bodyLines) - maxBody
	if maxOff < 0 {
		maxOff = 0
	}
	if aux.btwScroll > maxOff {
		aux.btwScroll = maxOff
	}
	if aux.btwScroll < 0 {
		aux.btwScroll = 0
	}
	end := aux.btwScroll + maxBody
	if end > len(bodyLines) {
		end = len(bodyLines)
	}

	var out []string
	out = append(out, s.dialogRow("", inset, innerW))
	out = append(out, s.dialogHeaderRow("Answer", inset, innerW))
	if aux.btwQuestion != "" {
		q := clipPlainToWidth(sanitizeSingleRow(aux.btwQuestion), innerW)
		out = append(out, s.dialogRow(fgHex(s.theme.TextMuted)+bgHex(bg)+q+ansiReset, inset, innerW))
	}
	out = append(out, s.dialogRow("", inset, innerW))
	for _, bl := range bodyLines[aux.btwScroll:end] {
		out = append(out, s.dialogRow(bl, inset, innerW))
	}
	out = append(out, s.dialogRow("", inset, innerW))
	copyAct := fgHex(s.theme.Text) + bgHex(bg) + "c " + fgHex(s.theme.TextMuted) + "copy" + ansiReset
	if aux.btwCopied {
		copyAct = fgHex(s.theme.Success) + bgHex(bg) + "✓ copied" + ansiReset
	}
	escAct := fgHex(s.theme.Text) + bgHex(bg) + "esc " + fgHex(s.theme.TextMuted) + "close" + ansiReset
	out = append(out, s.dialogRow(copyAct+bgHex(bg)+"  "+escAct, inset, innerW))
	out = append(out, s.dialogRow("", inset, innerW))
	return out
}

// --- Composer Drawer (Subagents / Shell / Scripts tabs) ---

// OpenComposerDrawerLocked opens the composer drawer replacing the prompt area.
func (s *session) OpenComposerDrawerLocked(tab string) {
	aux := s.auxLocked()
	if tab != "" {
		aux.drawerTab = tab
	} else if aux.drawerTab == "" {
		aux.drawerTab = "subagents"
	}
	aux.drawerOpen = true
	aux.drawerIdx = 0
}

// ToggleComposerDrawerLocked toggles the composer drawer (session.child.first).
func (s *session) ToggleComposerDrawerLocked() {
	aux := s.auxLocked()
	aux.drawerOpen = !aux.drawerOpen
	if aux.drawerOpen && aux.drawerTab == "" {
		aux.drawerTab = "subagents"
	}
	aux.drawerIdx = 0
}

func (s *session) handleComposerDrawerInputLocked(data string) (handled bool, sendCmd string) {
	aux := s.auxLocked()
	if !aux.drawerOpen {
		return false, ""
	}
	tabs := []string{"subagents", "shell", "scripts"}
	switch {
	case tui.MatchesKey(data, tui.Key.Escape) || tui.MatchesKey(data, tui.Key.Ctrl("c")):
		aux.drawerOpen = false
		return true, ""
	case tui.MatchesKey(data, tui.Key.Left):
		for i, t := range tabs {
			if t == aux.drawerTab {
				aux.drawerTab = tabs[(i-1+len(tabs))%len(tabs)]
				aux.drawerIdx = 0
				break
			}
		}
		return true, ""
	case tui.MatchesKey(data, tui.Key.Right) || tui.MatchesKey(data, tui.Key.Tab):
		for i, t := range tabs {
			if t == aux.drawerTab {
				aux.drawerTab = tabs[(i+1)%len(tabs)]
				aux.drawerIdx = 0
				break
			}
		}
		return true, ""
	case tui.MatchesKey(data, tui.Key.Up):
		if aux.drawerIdx > 0 {
			aux.drawerIdx--
		}
		return true, ""
	case tui.MatchesKey(data, tui.Key.Down):
		aux.drawerIdx++
		return true, ""
	case tui.MatchesKey(data, tui.Key.Ctrl("a")):
		if aux.drawerTab == "subagents" {
			aux.drawerActive = !aux.drawerActive
			aux.drawerIdx = 0
		}
		return true, ""
	}
	return true, ""
}

// renderComposerDrawerLocked renders OpenCode v2.4.3's Composer Drawer replacing the prompt area.
func (s *session) renderComposerDrawerLocked(width int) []string {
	aux := s.auxLocked()
	bg := s.theme.BackgroundElement
	bd := s.theme.Border
	innerW := width - 4
	if innerW < 12 {
		innerW = 12
	}
	bar := fgHex(bd) + bgHex(bg) + "┃" + ansiReset
	padRow := func(content string) string {
		return bar + bgHex(bg) + "  " + ansiReset + padRightBg(content, bg, innerW) + bgHex(bg) + "  " + ansiReset
	}

	tabNames := []struct {
		id    string
		label string
	}{
		{"subagents", "Subagents"},
		{"shell", "Shell"},
		{"scripts", "Scripts"},
	}
	var tabParts []string
	for _, tn := range tabNames {
		if tn.id == aux.drawerTab {
			tabParts = append(tabParts, ansiBold+fgHex(s.theme.Text)+bgHex(s.theme.selectionBg())+" "+tn.label+" "+ansiReset)
		} else {
			tabParts = append(tabParts, fgHex(s.theme.TextMuted)+bgHex(bg)+" "+tn.label+" "+ansiReset)
		}
	}
	var out []string
	out = append(out, padRow(strings.Join(tabParts, bgHex(bg)+" ")))
	out = append(out, padRow(""))
	switch aux.drawerTab {
	case "subagents":
		filterTag := "all"
		if aux.drawerActive {
			filterTag = "active only"
		}
		out = append(out, padRow(fgHex(s.theme.TextMuted)+bgHex(bg)+"No subagents ("+filterTag+")"+ansiReset))
	case "shell":
		out = append(out, padRow(fgHex(s.theme.TextMuted)+bgHex(bg)+"No running background shells"+ansiReset))
	case "scripts":
		out = append(out, padRow(fgHex(s.theme.TextMuted)+bgHex(bg)+"No running scripts"+ansiReset))
	}
	out = append(out, padRow(""))
	pageBg := bgHex(s.theme.Background)
	out = append(out, fgHex(bd)+pageBg+"╹"+ansiReset+fgHex(bg)+pageBg+strings.Repeat("▀", width-1)+ansiReset)
	hint := styleFg(s.theme.Text, "←/→") + " " + styleFg(s.theme.TextMuted, "tabs") + "  " +
		styleFg(s.theme.Text, "ctrl+a") + " " + styleFg(s.theme.TextMuted, "filter") + "  " +
		styleFg(s.theme.Text, "esc") + " " + styleFg(s.theme.TextMuted, "close")
	hw := visibleWidth(hint)
	pad := width - hw
	if pad < 0 {
		pad = 0
	}
	out = append(out, strings.Repeat(" ", pad)+hint)
	return out
}

// --- Diff Viewer panel / fullscreen route (diff-viewer:*) ---

// OpenDiffViewerLocked opens the interactive DiffViewer panel.
func (s *session) OpenDiffViewerLocked() {
	aux := s.auxLocked()
	aux.diffOpen = true
	aux.diffScroll = 0
	aux.diffHelpOpen = false
}

// ToggleDiffViewerLocked toggles the interactive DiffViewer panel.
func (s *session) ToggleDiffViewerLocked() {
	aux := s.auxLocked()
	aux.diffOpen = !aux.diffOpen
	aux.diffHelpOpen = false
}

func (s *session) collectSessionDiffFilesLocked() []parsedPatchFile {
	var files []parsedPatchFile
	for _, tn := range s.mainNodes {
		tc, ok := tn.node.(fe.ToolCard)
		if !ok {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(tc.Name))
		if name != "edit" && name != "patch" && name != "apply_patch" && name != "write" {
			continue
		}
		diffText := ""
		if tc.Diff != nil && tc.Diff.Text != "" {
			diffText = tc.Diff.Text
		} else if tc.Output != "" && strings.Contains(tc.Output, "@@") {
			diffText = tc.Output
		}
		if diffText == "" {
			continue
		}
		parsed := splitMultiFilePatch(diffText)
		if len(parsed) > 0 {
			files = append(files, parsed...)
		} else {
			p := ""
			if tc.Diff != nil {
				p = tc.Diff.Path
			}
			if p == "" && tc.Arguments != nil {
				if v, ok := tc.Arguments["path"].(string); ok {
					p = v
				} else if v, ok := tc.Arguments["file_path"].(string); ok {
					p = v
				}
			}
			if p != "" {
				files = append(files, parsedPatchFile{
					kind:  "update",
					path:  p,
					patch: diffText,
				})
			}
		}
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].path < files[j].path })
	return files
}

func (s *session) handleDiffViewerInputLocked(data string) bool {
	aux := s.auxLocked()
	if !aux.diffOpen {
		return false
	}
	if aux.diffHelpOpen {
		if tui.MatchesKey(data, tui.Key.Escape) || data == "?" || data == "q" {
			aux.diffHelpOpen = false
		}
		return true
	}
	files := s.collectSessionDiffFilesLocked()
	switch {
	case tui.MatchesKey(data, tui.Key.Escape) || data == "q":
		aux.diffOpen = false
		return true
	case data == "?":
		aux.diffHelpOpen = true
		return true
	case data == "b":
		aux.diffTreeOpen = !aux.diffTreeOpen
		return true
	case data == "s":
		aux.diffSingle = !aux.diffSingle
		aux.diffScroll = 0
		return true
	case data == "v":
		aux.diffSplit = !aux.diffSplit
		return true
	case data == "f":
		aux.diffFullscreen = !aux.diffFullscreen
		return true
	case data == "d":
		sources := []string{"all", "committed", "uncommitted", "last_turn"}
		for i, src := range sources {
			if src == aux.diffSource {
				aux.diffSource = sources[(i+1)%len(sources)]
				break
			}
		}
		return true
	case data == "m":
		if len(files) > 0 && aux.diffFileIdx < len(files) {
			p := files[aux.diffFileIdx].path
			aux.diffReviewed[p] = !aux.diffReviewed[p]
		}
		return true
	case data == "n" || data == "]":
		if len(files) > 0 && aux.diffFileIdx < len(files)-1 {
			aux.diffFileIdx++
			aux.diffScroll = 0
		}
		return true
	case data == "p" || data == "[":
		if aux.diffFileIdx > 0 {
			aux.diffFileIdx--
			aux.diffScroll = 0
		}
		return true
	case tui.MatchesKey(data, tui.Key.Down) || data == "j":
		aux.diffScroll++
		return true
	case tui.MatchesKey(data, tui.Key.Up) || data == "k":
		if aux.diffScroll > 0 {
			aux.diffScroll--
		}
		return true
	case tui.MatchesKey(data, tui.Key.PageDown) || tui.MatchesKey(data, tui.Key.Ctrl("f")):
		aux.diffScroll += 15
		return true
	case tui.MatchesKey(data, tui.Key.PageUp) || tui.MatchesKey(data, tui.Key.Ctrl("b")):
		aux.diffScroll -= 15
		if aux.diffScroll < 0 {
			aux.diffScroll = 0
		}
		return true
	case tui.MatchesKey(data, tui.Key.Home) || data == "g":
		aux.diffScroll = 0
		return true
	case tui.MatchesKey(data, tui.Key.End) || data == "G":
		aux.diffScroll = 10000
		return true
	}
	return true
}

// renderDiffViewerOverlayLocked renders OpenCode v2.4.3's DiffViewer (with file tree,
// source switcher, unified/split patch view, reviewed markers, and help dialog).
func (s *session) renderDiffViewerOverlayLocked(cols, rows int) []string {
	aux := s.auxLocked()
	bg := s.theme.BackgroundPanel
	files := s.collectSessionDiffFilesLocked()
	if aux.diffFileIdx >= len(files) && len(files) > 0 {
		aux.diffFileIdx = len(files) - 1
	}
	reviewedCount := 0
	for _, f := range files {
		if aux.diffReviewed[f.path] {
			reviewedCount++
		}
	}

	viewLabel := "unified"
	if aux.diffSplit && cols >= 100 {
		viewLabel = "split"
	}
	srcLabel := map[string]string{
		"all":         "All",
		"committed":   "Committed",
		"uncommitted": "Uncommitted",
		"last_turn":   "Last turn",
	}[aux.diffSource]
	if srcLabel == "" {
		srcLabel = "Uncommitted"
	}

	hdrLeft := ansiBold + fgHex(s.theme.Text) + bgHex(bg) + "Diffs" + ansiReset +
		fgHex(s.theme.TextMuted) + bgHex(bg) + fmt.Sprintf(" · %s · %d/%d reviewed · %s", srcLabel, reviewedCount, len(files), viewLabel) + ansiReset
	hdrRight := fgHex(s.theme.TextMuted) + bgHex(bg) + "? help  esc close" + ansiReset
	gap := cols - 4 - visibleWidth(hdrLeft) - visibleWidth(hdrRight)
	if gap < 1 {
		gap = 1
	}
	header := bgHex(bg) + "  " + hdrLeft + bgHex(bg) + strings.Repeat(" ", gap) + hdrRight + "  " + ansiReset

	bodyH := rows - 3
	if bodyH < 5 {
		bodyH = 5
	}

	var out []string
	out = append(out, padRightBg(header, bg, cols))
	out = append(out, styleFg(s.theme.BorderSubtle, strings.Repeat("─", cols)))

	if aux.diffHelpOpen {
		helpLines := []string{
			"",
			"  Diff Viewer Shortcuts",
			"",
			"  Review:  m mark reviewed   n/p next/prev file   ]/[ next/prev hunk",
			"  Scroll:  j/k line   PgUp/PgDn page   g/G top/bottom",
			"  View:    b file tree   v split/unified   s single patch   d source   f fullscreen   q/esc close",
		}
		for len(out) < rows {
			idx := len(out) - 2
			line := ""
			if idx >= 0 && idx < len(helpLines) {
				line = fgHex(s.theme.Text) + bgHex(bg) + helpLines[idx] + ansiReset
			}
			out = append(out, padRightBg(line, bg, cols))
		}
		return out[:rows]
	}

	treeW := 0
	if aux.diffTreeOpen && cols >= 70 {
		treeW = 28
	}
	patchW := cols - treeW
	if treeW > 0 {
		patchW-- // divider
	}

	// Build patch content lines.
	var patchLines []string
	if len(files) == 0 {
		patchLines = append(patchLines, "", fgHex(s.theme.TextMuted)+bgHex(bg)+"  No diffs in session"+ansiReset)
	} else {
		rowPrefix := func(lineBg string) string {
			return fgHex(s.theme.Border) + bgHex(bg) + "┃" + ansiReset + bgHex(bg) + " " + ansiReset
		}
		startF, endF := 0, len(files)
		if aux.diffSingle {
			startF = aux.diffFileIdx
			endF = aux.diffFileIdx + 1
		}
		for fi := startF; fi < endF; fi++ {
			f := files[fi]
			mark := " "
			if aux.diffReviewed[f.path] {
				mark = "✓"
			}
			patchLines = append(patchLines, fgHex(s.theme.Secondary)+bgHex(bg)+"  "+mark+" "+f.path+ansiReset)
			if !aux.diffReviewed[f.path] || aux.diffSingle {
				patchLines = append(patchLines, s.renderPatchDiffLocked(f.patch, f.path, patchW-4, aux.diffSplit && cols >= 100, true, rowPrefix)...)
			}
			patchLines = append(patchLines, "")
		}
	}

	maxScr := len(patchLines) - bodyH
	if maxScr < 0 {
		maxScr = 0
	}
	if aux.diffScroll > maxScr {
		aux.diffScroll = maxScr
	}
	if aux.diffScroll < 0 {
		aux.diffScroll = 0
	}

	// Build file tree lines.
	var treeLines []string
	if treeW > 0 {
		treeLines = append(treeLines, fgHex(s.theme.TextMuted)+bgHex(bg)+fmt.Sprintf(" Files (%d/%d)", reviewedCount, len(files))+ansiReset)
		for i, f := range files {
			statusCh := "M"
			if f.kind == "add" {
				statusCh = "A"
			} else if f.kind == "delete" {
				statusCh = "D"
			}
			if aux.diffReviewed[f.path] {
				statusCh = "✓"
			}
			name := clipPlainToWidth(f.path, treeW-5)
			if i == aux.diffFileIdx {
				treeLines = append(treeLines, fgHex(s.theme.Text)+bgHex(s.theme.selectionBg())+" "+statusCh+" "+name+ansiReset)
			} else {
				treeLines = append(treeLines, fgHex(s.theme.TextMuted)+bgHex(bg)+" "+statusCh+" "+name+ansiReset)
			}
		}
	}

	div := styleFg(s.theme.BorderSubtle, "│")
	for r := 0; r < bodyH; r++ {
		pl := ""
		if aux.diffScroll+r < len(patchLines) {
			pl = patchLines[aux.diffScroll+r]
		}
		if treeW > 0 {
			tl := ""
			if r < len(treeLines) {
				tl = treeLines[r]
			}
			out = append(out, padRightBg(tl, bg, treeW)+div+padRightBg(pl, bg, patchW))
		} else {
			out = append(out, padRightBg(pl, bg, cols))
		}
	}
	footer := bgHex(bg) + "  " + fgHex(s.theme.Text) + "b" + fgHex(s.theme.TextMuted) + " tree  " +
		fgHex(s.theme.Text) + "v" + fgHex(s.theme.TextMuted) + " view  " +
		fgHex(s.theme.Text) + "s" + fgHex(s.theme.TextMuted) + " single  " +
		fgHex(s.theme.Text) + "d" + fgHex(s.theme.TextMuted) + " source  " +
		fgHex(s.theme.Text) + "m" + fgHex(s.theme.TextMuted) + " reviewed  " +
		fgHex(s.theme.Text) + "n/p" + fgHex(s.theme.TextMuted) + " file" + ansiReset
	out = append(out, padRightBg(footer, bg, cols))
	return out[:rows]
}
