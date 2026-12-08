package frontend

import (
	"encoding/json"
	"fmt"
	fe "github.com/MichaelKinsy/PiG/extensions/sdk/frontend"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

// 4-row PiG homage block wordmark (`pig` in PiG emerald + `opencode` in OpenCode
// two-tone shadow-glyph style) plus a tiny pixel pig head emblem so pig-opencode
// is unmistakably a PiG Piglet and never confused with upstream OpenCode's login.
var (
	logoPig = [4]string{
		`              `,
		`█▀▀█ ▀█▀ █▀▀▀ `,
		`█__█ _█_ █_▀█ `,
		`█▀▀▀ ▀▀▀ ▀▀▀▀ `,
	}
	logoOpen = [4]string{
		`                   `,
		`█▀▀█ █▀▀█ █▀▀█ █▀▀▄`,
		`█__█ █__█ █^^^ █__█`,
		`▀▀▀▀ █▀▀▀ ▀▀▀▀ ▀~~▀`,
	}
	logoCode = [4]string{
		`             ▄     `,
		`█▀▀▀ █▀▀█ █▀▀█ █▀▀█`,
		`█___ █__█ █__█ █^^^`,
		`▀▀▀▀ ▀▀▀▀ ▀▀▀▀ ▀▀▀▀`,
	}
)

const (
	pigEmeraldHex  = "#48A381"
	pigEmeraldLite = "#64BE9E"
	pigSnoutHex    = "#32775E"
	pigBrandTag    = "PiG · pig-opencode (unofficial OpenCode v2.4.4 homage)"
)

// knightRiderWidth is OpenCode v2.4.3's 8-cell sliding-block spinner width
// (packages/tui/src/ui/spinner.ts createFrames default width=8, style="blocks").
const knightRiderWidth = 8

// Upstream packages/tui/src/component/spinner-frames.ts:1 (80ms interval, spinner.tsx:34).
// The session ticker runs at 40ms for Knight Rider, so brailleSpinnerGlyph divides spinFrame by 2.
var blockSpinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func brailleSpinnerGlyph(spinFrame int) string {
	return blockSpinnerFrames[(spinFrame/2)%len(blockSpinnerFrames)]
}

// renderKnightRiderSpinner renders OpenCode v2.4.3's exact 8-cell bidirectional
// sliding-block progress bar (`■` active trail fading via accent -> bg, `⬝` inactive).
func renderKnightRiderSpinner(frameIdx int, accent, bg string) string {
	const (
		width       = knightRiderWidth
		trailLength = 6
		holdStart   = 12
		holdEnd     = 6
	)
	totalFrames := width + holdEnd + (width - 1) + holdStart
	f := frameIdx % totalFrames
	if f < 0 {
		f += totalFrames
	}

	var activePos int
	var isHolding bool
	var holdProg int
	var movingFwd bool

	forwardFrames := width
	backwardFrames := width - 1
	switch {
	case f < forwardFrames:
		activePos = f
		movingFwd = true
	case f < forwardFrames+holdEnd:
		activePos = width - 1
		isHolding = true
		holdProg = f - forwardFrames
		movingFwd = true
	case f < forwardFrames+holdEnd+backwardFrames:
		backIdx := f - forwardFrames - holdEnd
		activePos = width - 2 - backIdx
		movingFwd = false
	default:
		activePos = 0
		isHolding = true
		holdProg = f - forwardFrames - holdEnd - backwardFrames
		movingFwd = false
	}

	trailAlphas := [trailLength]float64{1.0, 0.88, 0.65, 0.45, 0.30, 0.18}
	inactiveColor := tint(bg, accent, 0.28)

	var b strings.Builder
	for c := range width {
		var dist int
		if movingFwd {
			dist = activePos - c
		} else {
			dist = c - activePos
		}
		idx := -1
		if isHolding {
			if dist >= 0 {
				idx = dist + holdProg
			}
		} else if dist >= 0 && dist < trailLength {
			idx = dist
		}
		if idx >= 0 && idx < trailLength {
			col := tint(bg, accent, trailAlphas[idx])
			b.WriteString(fgHex(col) + "■" + ansiReset)
		} else {
			b.WriteString(fgHex(inactiveColor) + "⬝" + ansiReset)
		}
	}
	return b.String()
}

type opencodeRevertFile struct {
	File      string `json:"file"`
	Status    string `json:"status"`
	Additions int    `json:"additions,omitempty"`
	Deletions int    `json:"deletions,omitempty"`
}

type opencodeRevertState struct {
	Count int                  `json:"count"`
	Files []opencodeRevertFile `json:"files,omitempty"`
}

type opencodeAgentEntry struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type opencodeStatus struct {
	agent              string // "Build", "Plan", or "Shell"
	agents             []opencodeAgentEntry
	customCommands     []string
	cwd                string
	modelName          string
	theme              string
	todos              []string
	modified           []string
	mcp                string
	pluginsFailed      int
	pluginsFailedPaths []string
	goal               string
	queued             []string
	autoAccept         bool
	switchEvent        string   // "<seq>|<kind>|<from>|<to>"
	instructions       []string // loaded instruction file paths
	btwState           string   // "pending|<q>" or "answer|<q>|<a>"
	locationLost       string   // non-empty directory path when session location is missing
	sessionFind        bool     // true when experimental["session-find"] is enabled
	subagents          []composerSubagentItem
	shells             []composerShellItem
	revert             *opencodeRevertState
}

func (s *session) parseStatusesLocked() opencodeStatus {
	st := opencodeStatus{agent: "Build"}
	footer, ok := s.findFooterLocked()
	if !ok {
		return st
	}
	for _, raw := range footer.ExtensionStatuses {
		line := strings.TrimSpace(stripANSI(raw))
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		switch {
		case strings.HasPrefix(lower, "opencode:agent="):
			v := strings.TrimSpace(line[len("opencode:agent="):])
			st.agent = normalizeAgentName(v)
		case strings.HasPrefix(lower, "opencode:agents="):
			rest := strings.TrimSpace(line[len("opencode:agents="):])
			var entries []opencodeAgentEntry
			if json.Unmarshal([]byte(rest), &entries) == nil {
				st.agents = entries
			}
		case strings.HasPrefix(lower, "opencode:custom_commands="):
			rest := strings.TrimSpace(line[len("opencode:custom_commands="):])
			var cmds []string
			if json.Unmarshal([]byte(rest), &cmds) == nil {
				st.customCommands = cmds
			}
		case strings.HasPrefix(lower, "opencode:cwd="):
			st.cwd = strings.TrimSpace(line[len("opencode:cwd="):])
		case strings.HasPrefix(lower, "agent:"):
			v := strings.TrimSpace(line[len("agent:"):])
			st.agent = normalizeAgentName(v)
		case lower == "plan" || lower == "[plan]" || strings.Contains(lower, "mode: plan"):
			st.agent = "Plan"
		case lower == "shell" || lower == "[shell]" || strings.Contains(lower, "mode: shell"):
			st.agent = "Shell"
		case strings.HasPrefix(lower, "opencode:theme="):
			st.theme = strings.TrimSpace(line[len("opencode:theme="):])
		case strings.HasPrefix(lower, "opencode:model_name="):
			st.modelName = strings.TrimSpace(line[len("opencode:model_name="):])
		case strings.HasPrefix(lower, "opencode:todos="):
			rest := strings.TrimSpace(line[len("opencode:todos="):])
			st.todos = append(st.todos, parseStatusList(rest)...)
		case strings.HasPrefix(lower, "opencode:modified="):
			rest := strings.TrimSpace(line[len("opencode:modified="):])
			st.modified = append(st.modified, parseStatusList(rest)...)
		case strings.HasPrefix(lower, "opencode:mcp="):
			rest := strings.TrimSpace(line[len("opencode:mcp="):])
			if strings.HasPrefix(rest, "[") && strings.HasSuffix(rest, "]") {
				items := parseStatusList(rest)
				if len(items) == 0 {
					st.mcp = "0 configured"
				} else {
					st.mcp = fmt.Sprintf("%d configured (%s)", len(items), strings.Join(items, ", "))
				}
			} else {
				st.mcp = rest
			}
		case strings.HasPrefix(lower, "opencode:goal="):
			st.goal = strings.TrimSpace(line[len("opencode:goal="):])
		case strings.HasPrefix(lower, "opencode:queued="):
			st.queued = parseQueuedStatus(line[len("opencode:queued="):])
		case strings.HasPrefix(lower, "opencode:autoaccept="):
			v := strings.ToLower(strings.TrimSpace(line[len("opencode:autoaccept="):]))
			st.autoAccept = v == "on" || v == "true" || v == "1"
		case strings.HasPrefix(lower, "opencode:switch="):
			st.switchEvent = strings.TrimSpace(line[len("opencode:switch="):])
		case strings.HasPrefix(lower, "opencode:instructions="):
			st.instructions = parseStatusList(strings.TrimSpace(line[len("opencode:instructions="):]))
		case strings.HasPrefix(lower, "opencode:btw="):
			st.btwState = strings.TrimSpace(line[len("opencode:btw="):])
		case strings.HasPrefix(lower, "opencode:location_missing="):
			st.locationLost = strings.TrimSpace(line[len("opencode:location_missing="):])
		case strings.HasPrefix(lower, "opencode:session_find="):
			v := strings.ToLower(strings.TrimSpace(line[len("opencode:session_find="):]))
			st.sessionFind = v == "true" || v == "1" || v == "on"
		case strings.HasPrefix(lower, "opencode:plugins_failed="):
			if n, err := strconv.Atoi(strings.TrimSpace(line[len("opencode:plugins_failed="):])); err == nil && n > 0 {
				st.pluginsFailed = n
			}
		case strings.HasPrefix(lower, "opencode:plugins_failed_paths="):
			rest := strings.TrimSpace(line[len("opencode:plugins_failed_paths="):])
			st.pluginsFailedPaths = parseStatusList(rest)
		case strings.HasPrefix(lower, "opencode:subagents="):
			rest := strings.TrimSpace(line[len("opencode:subagents="):])
			var subs []composerSubagentItem
			if json.Unmarshal([]byte(rest), &subs) == nil {
				st.subagents = subs
			}
		case strings.HasPrefix(lower, "opencode:shells="):
			rest := strings.TrimSpace(line[len("opencode:shells="):])
			var shells []composerShellItem
			if json.Unmarshal([]byte(rest), &shells) == nil {
				st.shells = shells
			}
		case strings.HasPrefix(lower, "opencode:revert="):
			rest := strings.TrimSpace(line[len("opencode:revert="):])
			var rev opencodeRevertState
			if json.Unmarshal([]byte(rest), &rev) == nil && rev.Count > 0 {
				st.revert = &rev
			}
		}
	}
	return st
}

// parseStatusList parses either pipe-delimited items (`a|b`) or a JSON array
// (`["a","b"]` or `[{"content":"a","status":"completed"}]`) so raw JSON never
// leaks into the sidebar.
func parseStatusList(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if strings.HasPrefix(raw, "[") && strings.HasSuffix(raw, "]") {
		var strSlice []string
		if err := json.Unmarshal([]byte(raw), &strSlice); err == nil {
			out := make([]string, 0, len(strSlice))
			for _, item := range strSlice {
				if t := strings.TrimSpace(item); t != "" {
					out = append(out, t)
				}
			}
			return out
		}
		var objSlice []map[string]any
		if err := json.Unmarshal([]byte(raw), &objSlice); err == nil {
			out := make([]string, 0, len(objSlice))
			for _, obj := range objSlice {
				text, _ := obj["content"].(string)
				if text == "" {
					text, _ = obj["title"].(string)
				}
				if text == "" {
					text, _ = obj["name"].(string)
				}
				if text == "" {
					text, _ = obj["path"].(string)
				}
				if text == "" {
					continue
				}
				status, _ := obj["status"].(string)
				switch strings.ToLower(status) {
				case "completed", "done":
					out = append(out, "[✓] "+text)
				case "in_progress":
					out = append(out, "[•] "+text)
				case "pending":
					out = append(out, "[ ] "+text)
				default:
					out = append(out, text)
				}
			}
			return out
		}
	}
	var out []string
	for _, item := range strings.Split(raw, "|") {
		if t := strings.TrimSpace(item); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func normalizeAgentName(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "plan":
		return "Plan"
	case "shell":
		return "Shell"
	case "build", "":
		return "Build"
	default:
		if len(v) > 0 {
			return strings.ToUpper(v[:1]) + v[1:]
		}
		return "Build"
	}
}

func (s *session) agentColorLocked(agent string) string {
	switch strings.ToLower(agent) {
	case "plan", "shell":
		return s.theme.Accent
	default:
		return s.theme.Secondary
	}
}

func (s *session) findFooterLocked() (fe.Footer, bool) {
	for _, n := range s.dockNodes {
		if f, ok := n.node.(fe.Footer); ok {
			return f, true
		}
	}
	return fe.Footer{}, false
}

func (s *session) findEditorLocked() (fe.Editor, bool) {
	for _, n := range s.dockNodes {
		if e, ok := n.node.(fe.Editor); ok {
			return e, true
		}
	}
	return fe.Editor{}, false
}

func (s *session) findSelectorWithIDLocked() (string, fe.Selector, bool) {
	for _, n := range s.dockNodes {
		if sel, ok := n.node.(fe.Selector); ok {
			return n.id, sel, true
		}
	}
	return "", fe.Selector{}, false
}

func (s *session) findSelectorLocked() (fe.Selector, bool) {
	_, sel, ok := s.findSelectorWithIDLocked()
	return sel, ok
}

func (s *session) findSettingsLocked() (fe.Settings, bool) {
	for _, n := range s.dockNodes {
		if set, ok := n.node.(fe.Settings); ok {
			return set, true
		}
	}
	return fe.Settings{}, false
}

func (s *session) findDockBelowLocked() (fe.Lines, bool) {
	for _, n := range s.dockNodes {
		if n.id == "dock.below" {
			if l, ok := n.node.(fe.Lines); ok {
				return l, true
			}
		}
	}
	return fe.Lines{}, false
}
func (s *session) findFormCardLocked() (fe.FormCard, bool) {
	for i := len(s.mainNodes) - 1; i >= 0; i-- {
		if fc, ok := s.mainNodes[i].node.(fe.FormCard); ok {
			return fc, true
		}
	}
	return fe.FormCard{}, false
}

func (s *session) isPiGStartupNoiseToast(toast fe.Toast) bool {
	text := strings.TrimSpace(toast.Text)
	if text == "" && len(toast.Lines) > 0 {
		text = strings.TrimSpace(stripANSI(strings.Join(toast.Lines, "\n")))
	}
	if strings.HasPrefix(text, "Piglet pig-opencode hid ") && strings.Contains(text, "from the registry") {
		return true
	}
	if strings.Contains(text, "MCP tools are only reachable from the codemode or tool_search tool") {
		return true
	}
	if strings.HasPrefix(text, "MCP servers need attention:") {
		return true
	}
	if strings.HasPrefix(text, "No models available. Use /login") {
		return true
	}
	if text == "Navigated to selected point" {
		return true
	}
	return false
}

func (s *session) isPiGStartupBannerLines(lines []string) bool {
	joined := stripANSI(strings.Join(lines, "\n"))
	if strings.Contains(joined, "PIG-OPENCODE") ||
		strings.Contains(joined, "Unofficial OpenCode v2.4.4 homage, forged in Go on PiG") ||
		strings.Contains(joined, "Unofficial OpenCode v2.4.3 homage, forged in Go on PiG") ||
		strings.Contains(joined, "escape interrupt · ctrl+c/ctrl+d") {
		return true
	}
	// PiG emits startup resource inventory blocks and bare horizontal rule dividers
	// as standalone fe.Lines nodes. Suppress those so OpenCode's session view starts
	// cleanly with the user's message.
	allRulesOrBlank := true
	for _, raw := range lines {
		t := strings.TrimSpace(stripANSI(raw))
		if t == "" {
			continue
		}
		if strings.Trim(t, "─") == "" {
			continue
		}
		allRulesOrBlank = false
		switch t {
		case "[Context]", "[Skills]", "[Prompts]", "[Extensions]", "[Themes]", "[Extension issues]", "Extension issues":
			return true
		}
		break
	}
	return allRulesOrBlank
}

func (s *session) hasRealTranscriptNodesLocked() bool {
	for _, n := range s.mainNodes {
		switch n.node.(type) {
		case fe.MarkdownText, fe.Thinking, fe.ToolCard, fe.AssistantTurn, fe.FormCard:
			return true
		}
	}
	return false
}

func (s *session) hasConversationLocked() bool {
	if s.hasRealTranscriptNodesLocked() {
		return true
	}
	if st := s.parseStatusesLocked(); st.revert != nil && st.revert.Count > 0 {
		return true
	}
	return false
}
func (s *session) composeFrameLocked(cols, rows int) []string {
	st := s.parseStatusesLocked()
	footer, hasFooter := s.findFooterLocked()
	s.syncBtwStatusLocked(st.btwState)
	s.hwCursorOK = false

	aux := s.auxLocked()
	if aux.diffOpen && (aux.diffFullscreen || cols < 108 || !s.hasConversationLocked()) {
		lines := s.renderDiffViewerOverlayLocked(cols, rows)
		return s.renderToastOverlayLocked(lines, cols, rows)
	}
	var lines []string
	if !s.hasConversationLocked() {
		lines = s.renderSplashLocked(cols, rows, st, footer, hasFooter)
	} else {
		lines = s.renderSessionLocked(cols, rows, st, footer, hasFooter)
	}

	// Render /btw Answer modal if open.
	if aux.btwModalOpen {
		modal := s.renderBtwAnswerModalLocked(cols, rows)
		if len(modal) > 0 {
			lines = overlayDialogDimmed(lines, modal, cols, true)
			s.hwCursorOK = false
		}
		return s.renderToastOverlayLocked(lines, cols, rows)
	}
	if s.dialogs != nil && s.dialogs.Active() != nil {
		modal := s.renderActiveDialogLocked(cols, rows)
		if len(modal) > 0 {
			lines = overlayDialogDimmed(lines, modal, cols, s.dialogs.Active().Centered)
			s.updateActiveDialogCursorLocked(cols, rows, modal)
		}
	} else if s.helpOpen {
		modal := s.renderHelpModalLocked(cols)
		lines = overlayDialogDimmed(lines, modal, cols, false)
		s.hwCursorOK = false
	} else if s.sessionModal.kind != sessionModalNone {
		modal := s.renderSessionModalLocked(cols, rows)
		if len(modal) > 0 {
			startR, padL := overlayCenteredPos(len(lines), modal, cols)
			lines = overlayDialogDimmed(lines, modal, cols, false)
			if s.sessionModal.kind == sessionModalTimeline || s.sessionModal.kind == sessionModalMessageActions {
				s.hwCursorRow = startR + 1
				s.hwCursorCol = padL + 4 + visibleWidth(sanitizeSingleRow(s.sessionModal.query))
				s.hwCursorOK = true
			} else {
				s.hwCursorOK = false
			}
		}
	} else if s.paletteOpen {
		modal := s.renderCommandPaletteModalLocked(cols)
		startR, padL := overlayCenteredPos(len(lines), modal, cols)
		lines = overlayDialogDimmed(lines, modal, cols, false)
		s.hwCursorRow = startR + 1
		s.hwCursorCol = padL + 4 + visibleWidth(sanitizeSingleRow(s.paletteQuery))
		s.hwCursorOK = true
	} else if selID, sel, ok := s.findSelectorWithIDLocked(); ok {
		modal := s.renderSelectorModalLocked(selID, sel, cols)
		startR, padL := overlayCenteredPos(len(lines), modal, cols)
		if sel.Backdrop == fe.OverlayBackdropNone || sel.Backdrop == fe.OverlayBackdropDim {
			lines = overlayDialogDimmed(lines, modal, cols, false)
		} else {
			lines = overlayCentered(lines, modal, cols)
		}
		if isThemeSelector(sel) {
			q := sel.Query
			if !sel.Searchable && s.themeFilterNodeID == selID {
				q = s.themeFilterQuery
			}
			s.hwCursorRow = startR + 1
			s.hwCursorCol = padL + 4 + visibleWidth(sanitizeSingleRow(q))
			s.hwCursorOK = true
		} else {
			s.hwCursorOK = false
		}
	} else if set, ok := s.findSettingsLocked(); ok {
		modal := s.renderSettingsModalLocked(set, cols)
		lines = overlayDialogDimmed(lines, modal, cols, false)
		s.hwCursorOK = false
	} else if len(s.overlays) > 0 {
		if ov, ok := s.overlays[len(s.overlays)-1].node.(fe.Overlay); ok {
			modal := s.renderOverlayModalLocked(ov, cols)
			if ov.Backdrop == fe.OverlayBackdropDim {
				lines = overlayDialogDimmed(lines, modal, cols, false)
			} else {
				lines = overlayCentered(lines, modal, cols)
			}
			s.hwCursorOK = false
		}
	}
	lines = s.renderToastOverlayLocked(lines, cols, rows)

	return lines
}

// renderLogoLine renders one row of the `open code` logo using OpenCode's
// shadow-glyph substitution (`_` -> shadow bg space, `^` -> `▀` fg+shadow bg,
// `~` -> `▀` shadow fg).
func renderLogoHalf(row, fg, bg string, bold bool) string {
	shadow := tint(bg, fg, 0.25)
	bgSeq := bgHex(bg)
	var b strings.Builder
	if bold {
		b.WriteString(ansiBold)
	}
	for _, r := range row {
		switch r {
		case '_':
			b.WriteString(bgHex(shadow) + " " + ansiReset)
			if bold {
				b.WriteString(ansiBold)
			}
		case '^':
			b.WriteString(fgHex(fg) + bgHex(shadow) + "▀" + ansiReset)
			if bold {
				b.WriteString(ansiBold)
			}
		case '~':
			b.WriteString(fgHex(shadow) + bgSeq + "▀" + ansiReset)
			if bold {
				b.WriteString(ansiBold)
			}
		case ' ':
			b.WriteString(bgSeq + " " + ansiReset)
			if bold {
				b.WriteString(ansiBold)
			}
		default:
			b.WriteString(fgHex(fg) + bgSeq)
			b.WriteRune(r)
			b.WriteString(ansiReset)
			if bold {
				b.WriteString(ansiBold)
			}
		}
	}
	b.WriteString(ansiReset)
	return b.String()
}

func (s *session) renderLogoLocked(cols int) []string {
	out := make([]string, 0, 6)
	useFull := cols >= 66
	for i := range 4 {
		var combined string
		if useFull {
			pigPart := renderLogoHalf(logoPig[i], pigEmeraldHex, s.theme.Background, true)
			dot := "  "
			if i == 2 {
				dot = styleFg(pigEmeraldLite, "· ")
			}
			openPart := renderLogoHalf(logoOpen[i], s.theme.TextMuted, s.theme.Background, false)
			codePart := renderLogoHalf(logoCode[i], s.theme.Text, s.theme.Background, true)
			combined = pigPart + dot + openPart + " " + codePart
		} else {
			openPart := renderLogoHalf(logoOpen[i], s.theme.TextMuted, s.theme.Background, false)
			codePart := renderLogoHalf(logoCode[i], s.theme.Text, s.theme.Background, true)
			combined = openPart + " " + codePart
		}
		w := visibleWidth(combined)
		pad := 0
		if cols > w {
			pad = (cols - w) / 2
		}
		out = append(out, strings.Repeat(" ", pad)+combined)
	}
	badge := styleFgBold(pigEmeraldHex, "PiG") + styleFg(s.theme.TextMuted, " · pig-opencode · unofficial OpenCode v2.4.4 homage")
	if bw := visibleWidth(badge); bw <= cols {
		pad := (cols - bw) / 2
		out = append(out, "", strings.Repeat(" ", pad)+badge)
	}
	return out
}
func (s *session) renderSplashLocked(cols, rows int, st opencodeStatus, footer fe.Footer, hasFooter bool) []string {
	var promptWidth int
	if cols >= 44 {
		promptWidth = cols - 4
		if promptWidth > 75 {
			promptWidth = 75
		}
	} else {
		promptWidth = cols - 2
		if promptWidth < 10 {
			promptWidth = cols
		}
	}
	promptPad := 0
	if cols > promptWidth {
		promptPad = (cols - promptWidth + 1) / 2
	}

	logoLines := s.renderLogoLocked(cols)
	promptLines, curRowOff, curColOff := s.renderPromptBoxWithCursorLocked(promptWidth, st, footer, hasFooter)
	prefix := strings.Repeat(" ", promptPad)

	// Fixed vertical layout for [logo, "", promptBox] so opening/shrinking
	// the autocomplete popup never shifts the logo or prompt box.
	var center []string
	center = append(center, logoLines...)
	center = append(center, "")
	promptOffsetInCenter := len(center)
	for _, pl := range promptLines {
		center = append(center, prefix+pl)
	}

	// Home footer pinned to bottom row (matching OpenCode v2.4.3 home/footer.tsx).
	// Responsive thresholds: hidden when rows < 14 or cols < 44; hides /mcps and version when cols < 64.
	showHomeFooter := rows >= 14 && cols >= 44
	showMcpCmd := cols >= 64
	showPluginCmd := cols >= 80
	showVersion := cols >= 64
	rightStr := ""
	if showVersion {
		rightStr = appDisplayVersion
	}
	margin := 2
	if cols < 44 {
		margin = 1
	}
	availCols := cols - margin*2
	if availCols < 10 {
		availCols = cols
		margin = 0
	}
	leftBudget := availCols - visibleWidth(rightStr) - 2
	var leftParts []string
	if showHomeFooter {
		// Upstream feature-plugins/home/footer.tsx:23: <Show when={list().length}> — hide when 0 MCP servers.
		if st.mcp != "" && !strings.HasPrefix(strings.TrimSpace(st.mcp), "0 ") {
			mcpLabel := formatHomeMCPStatus(st.mcp)
			mcpDotColor := s.theme.TextMuted
			if strings.Contains(strings.ToLower(mcpLabel), "failed") || strings.Contains(strings.ToLower(mcpLabel), "error") {
				mcpDotColor = s.theme.Error
			} else if strings.Contains(strings.ToLower(st.mcp), "connected") && !strings.HasPrefix(mcpLabel, "0 ") {
				mcpDotColor = s.theme.Success
			}
			seg := styleFg(mcpDotColor, "⊙") + " " + styleFg(s.theme.Text, mcpLabel)
			if showMcpCmd {
				seg += " " + styleFg(s.theme.TextMuted, "/mcps")
			}
			leftParts = append(leftParts, seg)
		}
		if st.pluginsFailed > 0 {
			noun := "plugins"
			if st.pluginsFailed == 1 {
				noun = "plugin"
			}
			seg := styleFg(s.theme.Error, "⊙") + " " + styleFg(s.theme.Text, fmt.Sprintf("%d %s failed", st.pluginsFailed, noun))
			if showPluginCmd {
				seg += " " + styleFg(s.theme.TextMuted, "/plugins")
			}
			leftParts = append(leftParts, seg)
		}
	}
	leftStyled := strings.Join(leftParts, "  ")
	if leftBudget > 4 && visibleWidth(leftStyled) > leftBudget {
		leftStyled = clipANSI(leftStyled, leftBudget)
	}
	rightStyled := ""
	if rightStr != "" {
		rightStyled = styleFg(s.theme.TextMuted, rightStr)
	}
	gap := availCols - visibleWidth(leftStyled) - visibleWidth(rightStyled)
	if gap < 1 {
		gap = 1
	}
	marginPad := strings.Repeat(" ", margin)
	footerLine := ""
	if showHomeFooter {
		footerLine = marginPad + leftStyled + strings.Repeat(" ", gap) + rightStyled + marginPad
	}
	// Fill full terminal height: center the block vertically matching upstream OpenCode
	// (rows 15-27 on a 40-row terminal -> prompt box at rows 22-27, footer on row 39).
	bottomMargin := 1
	if rows < len(center)+3 {
		bottomMargin = 0
	}
	bodyBudget := rows - 1 - bottomMargin
	if bodyBudget < len(center) {
		bodyBudget = len(center)
	}
	topPad := (bodyBudget-len(center))/2 + 2
	if topPad+len(center) > bodyBudget {
		topPad = bodyBudget - len(center)
	}
	if topPad < 1 {
		topPad = 1
	}
	bottomPad := bodyBudget - topPad - len(center)
	if bottomPad < 0 {
		bottomPad = 0
	}

	lines := make([]string, 0, rows)
	for range topPad {
		lines = append(lines, "")
	}
	lines = append(lines, center...)
	for range bottomPad {
		lines = append(lines, "")
	}
	lines = append(lines, footerLine)
	for range bottomMargin {
		lines = append(lines, "")
	}
	// Upstream app.tsx:1482-1484 + session-tabs.tsx: when /new navigates to home while
	// keeping existing session tab(s) open, row 0 shows the session tab bar with `+ New session`.
	if tb := s.tabs; tb != nil && len(tb.Tabs) > 0 && len(lines) > 0 {
		lines[0] = s.renderHomeTabsBarLocked(cols)
	}

	promptStartRow := topPad + promptOffsetInCenter
	s.hwCursorRow = promptStartRow + curRowOff
	s.hwCursorCol = promptPad + curColOff
	s.hwCursorOK = true

	// Composite autocomplete popup flush ABOVE the prompt box (OpenCode v2.4.3
	// autocomplete.tsx: position="absolute" top={anchor.y - height}).
	if ac := s.renderActiveAutocompleteLocked(promptWidth); len(ac) > 0 {
		startRow := promptStartRow - len(ac)
		if startRow < 0 {
			ac = ac[-startRow:]
			startRow = 0
		}
		for i, al := range ac {
			r := startRow + i
			if r >= 0 && r < promptStartRow && r < len(lines) {
				lines[r] = prefix + al
			}
		}
	}

	return lines
}

// resolveProviderDisplayNameLocked resolves a provider ID (e.g. "github-copilot")
// to its human display name ("GitHub Copilot") using the models.dev services catalog
// or built-in popular provider names, matching upstream local.tsx:467.
func (s *session) resolveProviderDisplayNameLocked(providerID string) string {
	id := strings.TrimSpace(providerID)
	if id == "" {
		return ""
	}
	lower := strings.ToLower(id)
	switch lower {
	case "opencode":
		return "OpenCode"
	case "openai":
		return "OpenAI"
	case "anthropic":
		return "Anthropic"
	case "claude-agent":
		return "Claude Agent"
	case "github-copilot":
		return "GitHub Copilot"
	case "google":
		return "Google"
	case "amazon-bedrock":
		return "Amazon Bedrock"
	case "azure":
		return "Azure OpenAI"
	case "google-vertex":
		return "Google Vertex"
	case "deepseek":
		return "DeepSeek"
	case "mistral":
		return "Mistral"
	case "groq":
		return "Groq"
	case "ollama":
		return "Ollama"
	case "openrouter":
		return "OpenRouter"
	case "xai":
		return "xAI"
	}
	for _, svc := range s.loadModelsDevServicesLocked() {
		if strings.EqualFold(svc.ID, id) && strings.TrimSpace(svc.Name) != "" {
			return strings.TrimSpace(svc.Name)
		}
	}
	return id
}
func formatHomeMCPStatus(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	fields := strings.Fields(trimmed)
	if len(fields) > 0 {
		if _, err := strconv.Atoi(fields[0]); err == nil {
			return fields[0] + " MCP"
		}
	}
	return trimmed
}

func (s *session) renderSessionLocked(cols, rows int, st opencodeStatus, footer fe.Footer, hasFooter bool) []string {
	aux := s.auxLocked()
	dockedDiff := aux.diffOpen && !aux.diffFullscreen && cols >= 108
	showSidebar := !dockedDiff && cols >= sidebarMinCols && !s.sidebarHidden
	diffPanelWidth := 0
	mainCols := cols
	if dockedDiff {
		diffPanelWidth = cols / 2
		mainCols = cols - diffPanelWidth
	} else if showSidebar {
		mainCols = cols - sidebarWidth
	}
	// Horizontal outer margins matching OpenCode v2.4.3 routes/session/index.tsx (paddingLeft/Right=2, or 1 if <44).
	hMargin := 2
	if mainCols < 44 {
		hMargin = 1
	}
	contentCols := mainCols - hMargin*2
	if contentCols < 12 {
		hMargin = 0
		contentCols = mainCols
	}
	mPad := strings.Repeat(" ", hMargin)

	// Top session tab bar (matching OpenCode v2.4.3 session-tabs.tsx).
	// When a right panel is docked, the tab bar spans the full terminal width (rows 1).
	tabBarWidth := mainCols
	if dockedDiff {
		tabBarWidth = cols
	}
	tabBar := s.renderSessionTabBarLocked(tabBarWidth, footer, hasFooter)
	// Reset per-frame interactive hit targets and user message index.
	s.userMessages = s.userMessages[:0]
	s.hitTargets = s.hitTargets[:0]
	s.jumpRow = -1
	s.queuedDockStartRow = -1
	s.queuedDockEndRow = -1
	turnNum := 0
	effectiveVerbosity := s.verbosity
	if s.detailsExpanded {
		effectiveVerbosity = verbosityHigh
	} else if effectiveVerbosity == "" {
		effectiveVerbosity = verbosityLow
	}
	var transcriptLines []string
	if len(st.instructions) > 0 {
		instrStart := len(transcriptLines)
		for _, il := range s.renderInstructionsGroupLocked(st.instructions, aux.instrExpanded, contentCols) {
			transcriptLines = append(transcriptLines, mPad+il)
		}
		if len(transcriptLines) > instrStart {
			s.hitTargets = append(s.hitTargets, transcriptHitTarget{
				startLine: instrStart,
				endLine:   instrStart + 1,
				kind:      "instructions",
				id:        "instructions",
			})
			transcriptLines = append(transcriptLines, "")
		}
	}
	if st.locationLost != "" {
		for _, ll := range s.renderLocationMissingCardLocked(st.locationLost, contentCols) {
			transcriptLines = append(transcriptLines, mPad+ll)
		}
		transcriptLines = append(transcriptLines, "")
	}
	for i := 0; i < len(s.mainNodes); i++ {
		tn := s.mainNodes[i]

		// Low verbosity: ActivityGroup collapses consecutive tools, thoughts, and empty tool turns,
		// with per-group click disclosure (`+`/`−`).
		if effectiveVerbosity == verbosityLow && isActivityGroupNode(tn.node) {
			// Upstream routes/session/rows.ts:75 + grouping/session.ts:163: when a permission
			// prompt is open, running shell tools stand alone outside the ActivityGroup.
			// Also upstream grouping/session.ts:86: Questions always stand alone.
			hasActivePerm := false
			if af, ok := s.findFormCardLocked(); ok && isPermissionFormCard(af) {
				hasActivePerm = true
			}
			if tc, isTC := tn.node.(fe.ToolCard); isTC && (strings.EqualFold(strings.TrimSpace(tc.Name), "question") || (hasActivePerm && (tc.Status == fe.ToolRunning || tc.Status == fe.ToolPending))) {
				goto renderStandaloneNode
			}
			runEnd := i + 1
			for runEnd < len(s.mainNodes) && (isActivityGroupNode(s.mainNodes[runEnd].node) || isEmptyToolTurnNode(s.mainNodes[runEnd].node)) {
				if tc, isTC := s.mainNodes[runEnd].node.(fe.ToolCard); isTC && (strings.EqualFold(strings.TrimSpace(tc.Name), "question") || (hasActivePerm && (tc.Status == fe.ToolRunning || tc.Status == fe.ToolPending))) {
					break
				}
				runEnd++
			}
			groupID := "act:" + tn.id
			expanded := s.groupExpanded[groupID]
			header := s.renderActivityGroupHeaderLocked(groupID, s.mainNodes[i:runEnd], expanded, contentCols-3)
			if header != "" {
				startLine := len(transcriptLines)
				transcriptLines = append(transcriptLines, mPad+"   "+header)
				s.hitTargets = append(s.hitTargets, transcriptHitTarget{
					startLine: startLine,
					endLine:   startLine + 1,
					kind:      "group",
					id:        groupID,
				})
				if expanded {
					transcriptLines = append(transcriptLines, "")
					for _, child := range s.mainNodes[i:runEnd] {
						switch cn := child.node.(type) {
						case fe.Thinking:
							for _, l := range s.renderThinkingNodeLocked(cn, contentCols-3) {
								transcriptLines = append(transcriptLines, mPad+"   "+l)
							}
						case fe.ToolCard:
							tStart := len(transcriptLines)
							for _, l := range s.renderEnhancedToolCardLocked(child.id, cn, contentCols) {
								transcriptLines = append(transcriptLines, mPad+l)
							}
							tKind := "tool"
							if strings.EqualFold(strings.TrimSpace(cn.Name), "execute") {
								tKind = "execute"
							}
							s.hitTargets = append(s.hitTargets, transcriptHitTarget{
								startLine: tStart,
								endLine:   len(transcriptLines),
								kind:      tKind,
								id:        child.id,
							})
						}
					}
				}
				transcriptLines = append(transcriptLines, "")
			}
			// Upstream routes/session/index.tsx:2278-2306 emits a completion row for finished subagents:
			// `↳ <Agent> finished · <description>` (or `! <Agent> failed · <description>`).
			for _, child := range s.mainNodes[i:runEnd] {
				if tc, ok := child.node.(fe.ToolCard); ok && strings.EqualFold(strings.TrimSpace(tc.Name), "subagent") && (tc.Status == fe.ToolDone || tc.Status == fe.ToolError) {
					agent := "Subagent"
					desc := ""
					if tc.Arguments != nil {
						if a, ok := tc.Arguments["agent"].(string); ok && strings.TrimSpace(a) != "" {
							a = strings.TrimSpace(a)
							agent = strings.ToUpper(a[:1]) + a[1:]
						}
						if d, ok := tc.Arguments["description"].(string); ok && strings.TrimSpace(d) != "" {
							desc = sanitizeSingleRow(strings.TrimSpace(d))
						}
					}
					icon := "↳"
					statusWord := "finished"
					col := s.theme.Info
					if tc.Status == fe.ToolError {
						icon = "!"
						statusWord = "failed"
						col = s.theme.Error
					}
					line := styleFg(col, icon+" "+agent+" "+statusWord)
					if desc != "" {
						line += styleFg(s.theme.TextMuted, " · "+desc)
					}
					transcriptLines = append(transcriptLines, mPad+"   "+clipANSI(line, contentCols-3), "")
				}
			}
			i = runEnd - 1
			continue
		}

		// Medium verbosity: ReasoningGroup for adjacent Thinking nodes, ExplorationGroup for adjacent exploration tools.
		if effectiveVerbosity == verbosityMedium {
			if _, isThink := tn.node.(fe.Thinking); isThink {
				runEnd := i + 1
				for runEnd < len(s.mainNodes) {
					if _, ok := s.mainNodes[runEnd].node.(fe.Thinking); !ok {
						break
					}
					runEnd++
				}
				var thinks []fe.Thinking
				for _, ch := range s.mainNodes[i:runEnd] {
					thinks = append(thinks, ch.node.(fe.Thinking))
				}
				groupID := "reason:" + tn.id
				expanded := s.groupExpanded[groupID]
				startLine := len(transcriptLines)
				for _, l := range s.renderReasoningGroupLocked(thinks, expanded, contentCols-3) {
					transcriptLines = append(transcriptLines, mPad+"   "+l)
				}
				if len(transcriptLines) > startLine {
					s.hitTargets = append(s.hitTargets, transcriptHitTarget{
						startLine: startLine,
						endLine:   startLine + 1,
						kind:      "group",
						id:        groupID,
					})
					transcriptLines = append(transcriptLines, "")
				}
				i = runEnd - 1
				continue
			}
			if tc, isTC := tn.node.(fe.ToolCard); isTC && !tc.Expanded && tc.Status != fe.ToolError && isExplorationTool(tc.Name) {
				runEnd := i + 1
				for runEnd < len(s.mainNodes) {
					ntc, ok := s.mainNodes[runEnd].node.(fe.ToolCard)
					if !ok || ntc.Expanded || ntc.Status == fe.ToolError || !isExplorationTool(ntc.Name) {
						break
					}
					runEnd++
				}
				groupID := "explore:" + tn.id
				expanded := s.groupExpanded[groupID]
				header := s.renderExplorationGroupHeaderLocked(s.mainNodes[i:runEnd], expanded, contentCols-3)
				if header != "" {
					startLine := len(transcriptLines)
					transcriptLines = append(transcriptLines, mPad+"   "+header)
					s.hitTargets = append(s.hitTargets, transcriptHitTarget{
						startLine: startLine,
						endLine:   startLine + 1,
						kind:      "group",
						id:        groupID,
					})
					if expanded {
						for _, ch := range s.mainNodes[i:runEnd] {
							for _, l := range s.renderEnhancedToolCardLocked(ch.id, ch.node.(fe.ToolCard), contentCols) {
								transcriptLines = append(transcriptLines, mPad+l)
							}
						}
					}
					transcriptLines = append(transcriptLines, "")
				}
				i = runEnd - 1
				continue
			}
		}
	renderStandaloneNode:
		switch node := tn.node.(type) {
		case fe.MarkdownText:
			if node.Role == fe.RoleUser {
				turnNum++
				startLine := len(transcriptLines)
				for _, l := range s.renderMarkdownNodeLocked(node, contentCols, st, footer, hasFooter) {
					transcriptLines = append(transcriptLines, mPad+l)
				}
				s.userMessages = append(s.userMessages, transcriptUserMessage{
					nodeID:    tn.id,
					text:      node.Text,
					lineIdx:   startLine,
					turnNum:   turnNum,
					createdAt: s.userMessageTimeLocked(tn.id),
				})
				s.hitTargets = append(s.hitTargets, transcriptHitTarget{
					startLine: startLine,
					endLine:   len(transcriptLines),
					kind:      "user_message",
					id:        tn.id,
				})
			} else {
				for _, l := range s.renderMarkdownNodeLocked(node, contentCols-3, st, footer, hasFooter) {
					transcriptLines = append(transcriptLines, mPad+"   "+l)
				}
			}
			transcriptLines = append(transcriptLines, "")
		case fe.Thinking:
			groupID := "think:" + tn.id
			startLine := len(transcriptLines)
			for _, l := range s.renderReasoningGroupLocked([]fe.Thinking{node}, effectiveVerbosity == verbosityHigh || s.groupExpanded[groupID], contentCols-3) {
				transcriptLines = append(transcriptLines, mPad+"   "+l)
			}
			if len(transcriptLines) > startLine {
				s.hitTargets = append(s.hitTargets, transcriptHitTarget{
					startLine: startLine,
					endLine:   startLine + 1,
					kind:      "group",
					id:        groupID,
				})
				transcriptLines = append(transcriptLines, "")
			}
		case fe.AssistantTurn:
			if isEmptyToolTurnNode(node) && i+1 < len(s.mainNodes) && isActivityGroupNode(s.mainNodes[i+1].node) {
				continue
			}
			turnSt := st
			if aux.turnAgents == nil {
				aux.turnAgents = make(map[string]string)
			}
			if a, ok := aux.turnAgents[tn.id]; ok && a != "" {
				turnSt.agent = a
			} else if st.agent != "" {
				aux.turnAgents[tn.id] = st.agent
				turnSt.agent = st.agent
			}
			for _, l := range s.renderAssistantTurnLocked(node, contentCols-3, turnSt, footer, hasFooter) {
				transcriptLines = append(transcriptLines, mPad+"   "+l)
			}
			if tokLines := s.renderTurnTokenUsageLocked(tn.id, node, contentCols-3); len(tokLines) > 0 {
				tokStart := len(transcriptLines)
				for _, tl := range tokLines {
					transcriptLines = append(transcriptLines, mPad+"   "+tl)
				}
				s.hitTargets = append(s.hitTargets, transcriptHitTarget{
					startLine: tokStart,
					endLine:   tokStart + 1,
					kind:      "turn_tokens",
					id:        tn.id,
				})
			}
			transcriptLines = append(transcriptLines, "")
		case fe.Toast:
			if s.isPiGStartupNoiseToast(node) {
				continue
			}
			if isComp, isQueued, isRun := isCompactionToast(node); isComp {
				if isQueued {
					transcriptLines = append(transcriptLines, mPad+s.renderCompactionQueuedLocked(contentCols), "")
				} else {
					for _, l := range s.renderCompactionDividerLocked("Compaction", "", "", isRun, node.Level == fe.ToastError, false, contentCols) {
						transcriptLines = append(transcriptLines, mPad+l)
					}
					transcriptLines = append(transcriptLines, "")
				}
				continue
			}
			for _, l := range s.renderToastLocked(node, contentCols) {
				transcriptLines = append(transcriptLines, mPad+l)
			}
			transcriptLines = append(transcriptLines, "")
		case fe.FormCard:
			// Active Permission / Question FormCards render in the bottom prompt slot
			// (matching upstream routes/session/index.tsx:2660-2690) rather than inline
			// above the prompt box.
			continue
		case fe.ToolCard:
			tStart := len(transcriptLines)
			for _, l := range s.renderEnhancedToolCardLocked(tn.id, node, contentCols) {
				transcriptLines = append(transcriptLines, mPad+l)
			}
			tKind := "tool"
			if strings.EqualFold(strings.TrimSpace(node.Name), "execute") {
				tKind = "execute"
			}
			s.hitTargets = append(s.hitTargets, transcriptHitTarget{
				startLine: tStart,
				endLine:   len(transcriptLines),
				kind:      tKind,
				id:        tn.id,
			})
			// Upstream routes/session/index.tsx:2087 BackgroundToolHint for running shell tool.
			if (strings.EqualFold(strings.TrimSpace(node.Name), "shell") || strings.EqualFold(strings.TrimSpace(node.Name), "bash")) && (node.Status == fe.ToolRunning || node.Status == fe.ToolPending) {
				transcriptLines = append(transcriptLines, "", mPad+"   "+fgHex(s.theme.TextMuted)+"Press "+fgHex(s.theme.Text)+"ctrl+b"+fgHex(s.theme.TextMuted)+" to move running work to the background"+ansiReset)
			} else if strings.EqualFold(strings.TrimSpace(node.Name), "question") {
				transcriptLines = append(transcriptLines, "")
			}
		case fe.Lines:
			if tn.id == "header" || tn.id == "banner" || s.isPiGStartupBannerLines(node.Lines) {
				continue
			}
			renderedGoalNotice := false
			for _, l := range node.Lines {
				clean := strings.TrimSpace(stripANSI(l))
				if clean == "" {
					continue
				}
				if clean == "[opencode-goal-notice]" {
					continue
				}
				if strings.HasPrefix(clean, "◎ Goal:") {
					transcriptLines = append(transcriptLines, mPad+"   "+clipANSI(styleFg(s.theme.TextMuted, clean), contentCols-3))
					renderedGoalNotice = true
					continue
				}
				transcriptLines = append(transcriptLines, mPad+clipANSI(l, contentCols))
			}
			if renderedGoalNotice {
				transcriptLines = append(transcriptLines, "")
			}
		}
	}

	// Record any new agent/model/location switch event and render persistent switch notices.
	s.ingestSwitchStatusLocked(st.switchEvent, turnNum)
	for _, sw := range aux.switchNotices {
		if line := s.renderSwitchNoticeLocked(sw, contentCols); line != "" {
			transcriptLines = append(transcriptLines, mPad+line, "")
		}
	}
	if st.revert != nil && st.revert.Count > 0 {
		for _, rl := range s.renderRevertMessageCardLocked(st.revert, contentCols) {
			transcriptLines = append(transcriptLines, mPad+rl)
		}
		transcriptLines = append(transcriptLines, "")
	}

	// Render WorkingRetry or WorkingCompaction live transcript banners when active.
	if w, ok := s.findWorkingLocked(); ok {
		if w.Kind == fe.WorkingRetry && strings.TrimSpace(w.Message) != "" {
			if retryLine := s.renderAssistantRetryLocked(w.Message, contentCols); retryLine != "" {
				transcriptLines = append(transcriptLines, mPad+retryLine, "")
			}
		} else if w.Kind == fe.WorkingCompaction {
			for _, l := range s.renderCompactionDividerLocked("Compaction", "", "", true, false, false, contentCols) {
				transcriptLines = append(transcriptLines, mPad+l)
			}
			transcriptLines = append(transcriptLines, "")
		}
	}
	// Recompute Find matches and highlight matching transcript lines when FindBar is open.
	if s.find.open {
		s.recomputeFindMatchesLocked(transcriptLines)
	}

	// Optional QueuedPromptDock card above the prompt box (prefer PiG Frame.QueuedMessages, fallback to opencode:queued).
	var queuedDockLines []string
	queuedList := s.frameQueued
	if len(queuedList) == 0 {
		queuedList = st.queued
	}
	if len(queuedList) > 0 {
		for _, ql := range s.renderQueuedPromptDockLocked(queuedList, contentCols) {
			queuedDockLines = append(queuedDockLines, mPad+ql)
		}
	}

	// Bottom-docked ComposerDrawer, FindBar, or prompt box (inset by hMargin on left/right).
	var rawPromptLines []string
	var curRowOff, curColOff int
	hideCursor := false
	activeForm, hasActiveForm := s.findFormCardLocked()
	if aux.drawerOpen {
		rawPromptLines = s.renderComposerDrawerLocked(contentCols, st)
		hideCursor = true
	} else if s.find.open {
		rawPromptLines, curRowOff, curColOff = s.renderFindBarWithCursorLocked(contentCols)
	} else if hasActiveForm {
		if isPermissionFormCard(activeForm) {
			rawPromptLines = s.renderPermissionCardLocked(activeForm, contentCols)
		} else {
			rawPromptLines = s.renderFormCardLocked(activeForm, contentCols)
		}
		hideCursor = true
	} else {
		rawPromptLines, curRowOff, curColOff = s.renderPromptBoxWithCursorLocked(contentCols, st, footer, hasFooter)
	}
	promptLines := make([]string, len(rawPromptLines))
	for i, pl := range rawPromptLines {
		promptLines[i] = mPad + pl
	}

	// Upstream routes/session/index.tsx:1675-1727: scrollbox starts directly below tabBar (row 1)
	// with 1-row top padding inside the scroll content (only visible when not scrolled past top).
	// When content fits without scrolling, a leading blank row separates tabBar from row 0.
	headerRows := 1
	bottomMargin := 1
	if rows < headerRows+len(promptLines)+len(queuedDockLines)+2 {
		bottomMargin = 0
	}
	viewRows := rows - bottomMargin
	if viewRows < headerRows+len(promptLines)+len(queuedDockLines)+1 {
		viewRows = headerRows + len(promptLines) + len(queuedDockLines) + 1
	}
	transcriptBudget := viewRows - headerRows - len(promptLines) - len(queuedDockLines)
	if transcriptBudget < 0 {
		transcriptBudget = 0
	}
	// Prepend 1-row top spacer to transcriptLines so it scrolls off when content overflows
	// (matching upstream scrollbox starting at row 1).
	if len(transcriptLines) > 0 {
		transcriptLines = append([]string{""}, transcriptLines...)
	}
	s.maxScroll = len(transcriptLines) - transcriptBudget
	if s.maxScroll < 0 {
		s.maxScroll = 0
	}
	if s.find.open && s.findNeedsCenter {
		s.centerScrollOnCurrentFindMatchLocked(len(transcriptLines), transcriptBudget)
		s.findNeedsCenter = false
	}
	if s.scrollOffset > s.maxScroll {
		s.scrollOffset = s.maxScroll
	}
	if s.scrollOffset < 0 {
		s.scrollOffset = 0
	}

	showJump := s.scrollOffset > 0 && transcriptBudget >= 2
	effectiveBudget := transcriptBudget
	if showJump {
		effectiveBudget = transcriptBudget - 1
	}

	s.transcriptTopRow = headerRows
	s.lastTranscriptBudget = effectiveBudget
	s.lastTranscriptTotal = len(transcriptLines)

	var visibleTranscript []string
	startIdx := 0
	if len(transcriptLines) > effectiveBudget {
		end := len(transcriptLines) - s.scrollOffset
		if end > len(transcriptLines) {
			end = len(transcriptLines)
		}
		start := end - effectiveBudget
		if start < 0 {
			start = 0
			end = effectiveBudget
			if end > len(transcriptLines) {
				end = len(transcriptLines)
			}
		}
		startIdx = start
		visibleTranscript = make([]string, end-start)
		for idx := range visibleTranscript {
			line := transcriptLines[start+idx]
			if s.find.open && s.find.query != "" {
				line = s.applyFindHighlightToLineLocked(line, start+idx)
			}
			visibleTranscript[idx] = line
		}
	} else {
		visibleTranscript = make([]string, len(transcriptLines))
		for idx := range visibleTranscript {
			line := transcriptLines[idx]
			if s.find.open && s.find.query != "" {
				line = s.applyFindHighlightToLineLocked(line, idx)
			}
			visibleTranscript[idx] = line
		}
	}
	s.lastTranscriptStart = startIdx
	if s.showScrollbar {
		// Upstream routes/session/index.tsx:1728: 1-row footer spacer box sits between
		// the scrollbox and the prompt composer, so the scrollbar stops 1 row above the prompt.
		scrollH := effectiveBudget - 1
		if scrollH < 1 {
			scrollH = effectiveBudget
		}
		if len(visibleTranscript) > scrollH {
			visibleTranscript = visibleTranscript[:scrollH]
		}
		for len(visibleTranscript) < scrollH {
			visibleTranscript = append(visibleTranscript, "")
		}
		visibleTranscript = s.applyScrollbarToTranscriptLocked(visibleTranscript, mainCols, startIdx, len(transcriptLines))
		if scrollH < effectiveBudget {
			visibleTranscript = append(visibleTranscript, "")
		}
	}

	mainLines := make([]string, 0, viewRows)
	mainLines = append(mainLines, tabBar)
	mainLines = append(mainLines, visibleTranscript...)
	for len(mainLines) < headerRows+effectiveBudget {
		mainLines = append(mainLines, "")
	}
	if showJump {
		s.jumpRow = len(mainLines)
		jumpLabel := styleFg(s.theme.Info, "Jump to latest ↓")
		jw := visibleWidth(jumpLabel)
		pad := contentCols - jw
		if pad < 0 {
			pad = 0
		}
		mainLines = append(mainLines, mPad+strings.Repeat(" ", pad)+jumpLabel)
	}
	if len(queuedDockLines) > 0 {
		s.queuedDockStartRow = len(mainLines)
		mainLines = append(mainLines, queuedDockLines...)
		s.queuedDockEndRow = len(mainLines)
	}
	promptStartRow := len(mainLines)
	if !hideCursor {
		s.hwCursorRow = promptStartRow + curRowOff
		s.hwCursorCol = hMargin + curColOff
		s.hwCursorOK = true
	}
	mainLines = append(mainLines, promptLines...)
	for range bottomMargin {
		mainLines = append(mainLines, "")
	}
	// Composite autocomplete popup flush ABOVE the prompt box, overlaying the
	// bottom rows of the transcript viewport rather than shifting the prompt.
	if !s.find.open {
		if ac := s.renderActiveAutocompleteLocked(contentCols); len(ac) > 0 {
			startRow := promptStartRow - len(ac)
			if startRow < headerRows {
				trim := headerRows - startRow
				if trim < len(ac) {
					ac = ac[trim:]
					startRow = headerRows
				} else {
					ac = nil
				}
			}
			for i, al := range ac {
				r := startRow + i
				if r >= headerRows && r < promptStartRow && r < len(mainLines) {
					mainLines[r] = mPad + al
				}
			}
		}
	}
	if dockedDiff {
		diffLines := s.renderDiffViewerDockedLocked(diffPanelWidth, len(mainLines)-1, st, footer, hasFooter)
		totalRows := len(mainLines)
		merged := make([]string, 0, totalRows)
		// Row 0 is the full-width session tab bar.
		if totalRows > 0 {
			merged = append(merged, mainLines[0])
		}
		for i := 1; i < totalRows; i++ {
			left := mainLines[i]
			right := padRightBg("", s.theme.Background, diffPanelWidth)
			if i-1 < len(diffLines) {
				right = diffLines[i-1]
			}
			merged = append(merged, padRightANSI(left, mainCols)+right)
		}
		s.hwCursorOK = false
		return merged
	}
	if !showSidebar {
		return mainLines
	}

	// Full-height side-by-side right sidebar (38 cols, BackgroundPanel) with TitleShimmer, scroll & collapse.
	sideLines := s.renderSidebarEnhancedLocked(sidebarWidth, len(mainLines), st, footer, hasFooter)
	totalRows := len(mainLines)
	if len(sideLines) > totalRows {
		totalRows = len(sideLines)
	}
	merged := make([]string, 0, totalRows)
	for i := range totalRows {
		left := ""
		if i < len(mainLines) {
			left = mainLines[i]
		}
		right := padRightBg("", s.theme.BackgroundPanel, sidebarWidth)
		if i < len(sideLines) {
			right = sideLines[i]
		}
		merged = append(merged, padRightANSI(left, mainCols)+right)
	}
	return merged
}

// renderSessionTabBarLocked draws OpenCode v2.4.3's compact top session tab strip
// (`⋮ Session Title   +` on BackgroundPanel).
func (s *session) renderSessionTabBarLocked(width int, footer fe.Footer, hasFooter bool) string {
	title := "New session"
	if hasFooter && strings.TrimSpace(footer.SessionName) != "" {
		title = strings.TrimSpace(footer.SessionName)
	}
	_, working := s.findWorkingLocked()
	attention := ""
	if af, ok := s.findFormCardLocked(); ok {
		if isPermissionFormCard(af) {
			attention = "permission"
		} else {
			attention = "question"
		}
	}
	tb := s.ensureTabsLocked()
	activeID := tb.ActiveID
	if activeID == "" {
		activeID = "session-current"
	}
	tb.UpsertTab(SessionTabItem{
		SessionID: activeID,
		Title:     title,
		Busy:      working,
		Attention: attention,
	}, true)
	if len(tb.Tabs) > 1 {
		return s.renderTabsStripLocked(width, footer, hasFooter)
	}
	if len([]rune(title)) > 36 {
		title = string([]rune(title)[:35]) + "…"
	}
	tabBg := s.theme.BackgroundElement
	barBg := s.theme.Background
	var tabText string
	// Upstream component/session-tabs.tsx:175-177: attention badge (! / ?) takes precedence over busy spinner.
	if attention == "permission" {
		tabText = " " + fgHex(s.theme.Warning) + bgHex(tabBg) + "!" + " " + ansiBold + fgHex(s.theme.Text) + title + ansiReset
	} else if attention == "question" {
		tabText = " " + fgHex(s.theme.Secondary) + bgHex(tabBg) + "?" + " " + ansiBold + fgHex(s.theme.Text) + title + ansiReset
	} else if working {
		indicator := blockSpinnerFrames[s.spinFrame%len(blockSpinnerFrames)]
		tabText = " " + fgHex(s.theme.Secondary) + bgHex(tabBg) + indicator + " " + ansiBold + fgHex(s.theme.Text) + title + ansiReset
	} else {
		tabText = "   " + ansiBold + fgHex(s.theme.Text) + bgHex(tabBg) + title + ansiReset
	}
	// Upstream session-tabs-model.ts: single tab uses maxTabWidth (32), capped at width-4.
	tabW := 32
	if tabW > width-4 {
		tabW = width - 4
	}
	if tabW < 4 {
		return padRightBg("", barBg, width)
	}
	tab := padRightBg(tabText, tabBg, tabW)
	plus := fgHex(s.theme.TextMuted) + bgHex(barBg) + " + " + ansiReset
	return clipANSI(tab+plus, width)
}

// renderHomeTabsBarLocked renders the top tab strip on the Home screen when /new keeps
// existing session tab(s) open alongside the active "+ New session" tab
// (upstream app.tsx:1482-1484, session-tabs-model.ts:8).
func (s *session) renderHomeTabsBarLocked(width int) string {
	tb := s.tabs
	if tb == nil || len(tb.Tabs) == 0 {
		return ""
	}
	barBg := s.theme.Background
	inactiveBg := s.theme.BackgroundPanel
	activeBg := s.theme.BackgroundElement
	tabW := 32
	if tabW > width-16 {
		tabW = width - 16
	}
	if tabW < 8 {
		return padRightBg("", barBg, width)
	}
	title := tb.Tabs[0].Title
	if strings.TrimSpace(title) == "" {
		title = "New session"
	}
	if len([]rune(title)) > tabW-4 {
		title = string([]rune(title)[:tabW-5]) + "…"
	}
	tabText := "   " + fgHex(s.theme.TextMuted) + bgHex(inactiveBg) + title + ansiReset
	tab := padRightBg(tabText, inactiveBg, tabW)
	newTab := fgHex(s.theme.Text) + bgHex(activeBg) + ansiBold + " + New session " + ansiReset
	return clipANSI(tab+newTab, width)
}

// renderPromptBoxLocked draws OpenCode v2.4.3's prompt box:
// - Top padding row inside tinted BackgroundElement box
// - Left vertical accent bar `┃` in agent accent color
// - Inner padding (2 spaces when width >= 44, else 1) with placeholder or cursor
// - Blank separator row before metadata
// - Inside-prompt metadata row: `Build` / `Plan` / `Shell` + `· <model> <provider>` + thinking
// - Bottom half-cell lip `╹` + `▀`
// - Below-prompt hint row: workspace/spinner on left, keybinds/tokens on right
func (s *session) renderPromptBoxLocked(width int, st opencodeStatus, footer fe.Footer, hasFooter bool) []string {
	lines, _, _ := s.renderPromptBoxWithCursorLocked(width, st, footer, hasFooter)
	return lines
}

func (s *session) renderPromptBoxWithCursorLocked(width int, st opencodeStatus, footer fe.Footer, hasFooter bool) ([]string, int, int) {
	if width < 10 {
		width = 10
	}
	ed, hasEd := s.findEditorLocked()
	displayAgent := st.agent
	if hasEd && strings.HasPrefix(ed.Text, "!") {
		displayAgent = "Shell"
	}
	accent := s.agentColorLocked(displayAgent)
	bg := s.theme.BackgroundElement
	hPad := 2
	if width < 44 {
		hPad = 1
	}
	// Layout: "┃" (1) + leftPad (hPad) + content (innerW) + rightPad (hPad)
	innerW := width - 1 - hPad*2
	if innerW < 4 {
		hPad = 1
		innerW = width - 3
		if innerW < 4 {
			innerW = 4
		}
	}
	sidePad := strings.Repeat(" ", hPad)

	bar := fgHex(accent) + bgHex(bg) + "┃" + ansiReset
	padRow := func(content string) string {
		return bar + bgHex(bg) + sidePad + ansiReset + padRightBg(content, bg, innerW) + bgHex(bg) + sidePad + ansiReset
	}

	var lines []string
	// 1. Top padding row (paddingTop={1}).
	lines = append(lines, padRow(""))

	// 2. Editor text line(s) or placeholder.
	// Cursor starts at row offset 1, col offset 1+hPad (right after `┃  `).
	curRowOff := 1
	curColOff := 1 + hPad
	displayText := ""
	displayCursor := 0
	if hasEd {
		displayText = ed.Text
		displayCursor = ed.Cursor
		if displayAgent == "Shell" && strings.HasPrefix(displayText, "!") {
			displayText = displayText[1:]
			if displayCursor > 0 {
				displayCursor--
			}
		}
	}
	if !hasEd || displayText == "" {
		if s.hasConversationLocked() && displayAgent != "Shell" {
			lines = append(lines, padRow(""))
		} else {
			placeholder := `Ask anything… "Fix a TODO in the codebase"`
			if displayAgent == "Shell" {
				placeholder = `Run a command… "ls -la"`
			} else if hasEd && ed.Placeholder != "" {
				placeholder = ed.Placeholder
			}
			ph := fgHex(s.theme.TextMuted) + bgHex(bg) + clipANSI(placeholder, innerW) + ansiReset
			lines = append(lines, padRow(ph))
		}
	} else {
		maxComposerRows := s.rows / 3
		if maxComposerRows < 6 {
			maxComposerRows = 6
		}
		edLines, edCurRow, edCurCol := renderEditorLinesAndCursor(displayText, displayCursor, innerW, maxComposerRows, s.theme.Text, bg)
		curRowOff = 1 + edCurRow
		curColOff = 1 + hPad + edCurCol
		for _, el := range edLines {
			lines = append(lines, padRow(el))
		}
	}
	lines = append(lines, padRow(""))

	// 4. Inside-prompt metadata row (no square brackets):
	// Shell mode shows only `Shell`; Build/Plan degrade responsively via ComputePromptMetadataLayout.
	mode := "normal"
	if displayAgent == "Shell" {
		mode = "shell"
	}
	var modelName, providerName, variantName string
	if hasFooter {
		modelName = footer.Model
		if st.modelName != "" {
			modelName = st.modelName
		}
		providerName = s.resolveProviderDisplayNameLocked(footer.Provider)
		if footer.ThinkingLevel != "" && footer.ThinkingLevel != "off" && footer.ThinkingLevel != "default" {
			variantName = footer.ThinkingLevel
		}
	}
	metaLayout := ComputePromptMetadataLayout(PromptMetadataInput{
		Width:         innerW,
		TerminalWidth: s.cols,
		Mode:          mode,
		Agent:         displayAgent,
		Auto:          st.autoAccept,
		Model:         modelName,
		Provider:      providerName,
		Variant:       variantName,
	})
	var metaParts strings.Builder
	if metaLayout.Agent != "" {
		metaParts.WriteString(ansiBold + fgHex(accent) + bgHex(bg) + metaLayout.Agent + ansiReset)
	}
	if metaLayout.Auto {
		if metaParts.Len() > 0 {
			metaParts.WriteString(bgHex(bg) + " " + ansiReset)
		}
		metaParts.WriteString(fgHex(s.theme.Warning) + bgHex(bg) + "auto" + ansiReset)
	}
	if displayAgent != "Shell" && metaLayout.Model != "" {
		if metaParts.Len() > 0 {
			metaParts.WriteString(fgHex(s.theme.TextMuted) + bgHex(bg) + " · " + ansiReset)
		}
		metaParts.WriteString(fgHex(s.theme.Text) + bgHex(bg) + metaLayout.Model + ansiReset)
		if metaLayout.Provider != "" {
			metaParts.WriteString(fgHex(s.theme.TextMuted) + bgHex(bg) + " " + metaLayout.Provider + ansiReset)
		}
		if metaLayout.Variant != "" {
			metaParts.WriteString(fgHex(s.theme.TextMuted) + bgHex(bg) + " · " + ansiReset +
				ansiBold + fgHex(s.theme.Warning) + bgHex(bg) + metaLayout.Variant + ansiReset)
		}
	}
	lines = append(lines, padRow(metaParts.String()))
	pageBg := bgHex(s.theme.Background)
	lip := fgHex(accent) + pageBg + "╹" + ansiReset + fgHex(bg) + pageBg + strings.Repeat("▀", width-1) + ansiReset
	lines = append(lines, lip)

	// 6. Below-prompt hint row (matching OpenCode v2.4.3 prompt/index.tsx:1963-2047).
	var leftHint, rightHint string
	_, working := s.findWorkingLocked()
	aux := s.auxLocked()
	if s.leaderPending {
		leftHint = styleFgBold(s.theme.Primary, "^X …") + " " + styleFg(s.theme.TextMuted, "leader")
	} else if aux.loadingHistory {
		spin := blockSpinnerFrames[s.spinFrame%len(blockSpinnerFrames)]
		leftHint = styleFg(s.theme.TextMuted, spin+" Loading session history…")
	} else if aux.btwPendingQ != "" {
		spin := blockSpinnerFrames[s.spinFrame%len(blockSpinnerFrames)]
		leftHint = styleFg(s.theme.Info, spin+" /btw ") + styleFg(s.theme.TextMuted, clipPlainToWidth(aux.btwPendingQ, 32))
	} else if working {
		barSpinner := renderKnightRiderSpinner(s.spinFrame, accent, s.theme.Background)
		leftHint = " " + barSpinner + "  " + styleFg(s.theme.Text, "esc") + " " + styleFg(s.theme.TextMuted, "interrupt")
	} else if effCwd := s.effectiveCwdLocked(); effCwd != "" {
		cwd := abbreviateHomePath(effCwd)
		if hasFooter && footer.GitBranch != "" && (st.cwd == "" || st.cwd == footer.Cwd) {
			cwd += ":" + footer.GitBranch
		}
		leftHint = styleFg(s.theme.TextMuted, cwd)
	}
	if displayAgent == "Shell" {
		if width < 44 {
			rightHint = styleFg(s.theme.Text, "esc") + " " + styleFg(s.theme.TextMuted, "shell")
		} else {
			rightHint = styleFg(s.theme.Text, "esc") + " " + styleFg(s.theme.TextMuted, "exit shell mode")
		}
	} else if hasFooter && footer.ContextUsage.Tokens > 0 && !s.hasOnlyInterruptedAssistantLocked() && !(st.revert != nil && st.revert.Count > 0 && !s.hasRealTranscriptNodesLocked()) {
		tokStr := formatTokens(footer.ContextUsage.Tokens)
		var ctxMeta string
		if footer.ContextUsage.Percent > 0 {
			ctxMeta = fmt.Sprintf("%s (%.0f%%)", tokStr, footer.ContextUsage.Percent)
		} else {
			ctxMeta = tokStr
		}
		if footer.UsageTotals.Cost >= 0.005 {
			ctxMeta += fmt.Sprintf(" · $%.2f", footer.UsageTotals.Cost)
		}
		goalBadge := ""
		if st.goal != "" {
			if strings.HasPrefix(st.goal, "paused:") {
				goalBadge = styleFg(s.theme.Warning, "◎ goal paused")
			} else {
				goalBadge = styleFg(s.theme.Info, "◎ goal")
			}
		}
		usagePlain := ctxMeta
		if goalBadge != "" {
			usagePlain = stripANSI(goalBadge) + " · " + ctxMeta
		}
		showUsage, showShortcuts := promptFooterLayout(width, usagePlain, "ctrl+p commands")
		var parts []string
		if showUsage {
			if goalBadge != "" {
				parts = append(parts, goalBadge+styleFg(s.theme.TextMuted, " · "+ctxMeta))
			} else {
				parts = append(parts, styleFg(s.theme.TextMuted, ctxMeta))
			}
		}
		if showShortcuts {
			if aux.diffOpen && !aux.diffFullscreen {
				parts = append(parts, ansiDim+styleFg(s.theme.TextMuted, "ctrl+p commands")+ansiReset)
			} else {
				parts = append(parts, styleFg(s.theme.Text, "ctrl+p")+" "+styleFg(s.theme.TextMuted, "commands"))
			}
		}
		rightHint = strings.Join(parts, "  ")
	} else if width >= 44 {
		if aux.diffOpen && !aux.diffFullscreen {
			rightHint = ansiDim + styleFg(s.theme.TextMuted, "shift+tab agents  ctrl+p commands") + ansiReset
		} else {
			rightHint = styleFg(s.theme.Text, "shift+tab") + " " + styleFg(s.theme.TextMuted, "agents") + "  " +
				styleFg(s.theme.Text, "ctrl+p") + " " + styleFg(s.theme.TextMuted, "commands")
		}
	}

	rightW := visibleWidth(rightHint)
	leftBudget := width - rightW - 2
	if leftBudget < 0 {
		leftBudget = 0
	}
	if visibleWidth(leftHint) > leftBudget {
		if !working && !s.leaderPending && !aux.loadingHistory && aux.btwPendingQ == "" {
			if effCwd := s.effectiveCwdLocked(); effCwd != "" {
				cwd := abbreviateHomePath(effCwd)
				if hasFooter && footer.GitBranch != "" && (st.cwd == "" || st.cwd == footer.Cwd) {
					cwd += ":" + footer.GitBranch
				}
				leftHint = styleFg(s.theme.TextMuted, truncateFilePath(cwd, leftBudget))
			} else {
				leftHint = clipANSI(leftHint, leftBudget)
			}
		} else {
			leftHint = clipANSI(leftHint, leftBudget)
		}
	}
	gap := width - visibleWidth(leftHint) - rightW
	if gap < 1 {
		gap = 1
	}
	lines = append(lines, clipANSI(leftHint+strings.Repeat(" ", gap)+rightHint, width))
	return lines, curRowOff, curColOff
}

// promptFooterLayout ports OpenCode v2.4.3 prompt/footer.tsx:promptFooterLayout
// to decide whether usage and shortcut hints fit in the below-prompt status bar.
func promptFooterLayout(width int, usage, shortcuts string) (showUsage, showShortcuts bool) {
	avail := width - min(28, width/2)
	if avail < 0 {
		avail = 0
	}
	if usage != "" && shortcuts != "" && visibleWidth(usage+"  "+shortcuts) <= avail {
		return true, true
	}
	if usage != "" && visibleWidth(usage) <= avail {
		return true, false
	}
	if usage == "" && shortcuts != "" && visibleWidth(shortcuts) <= avail {
		return false, true
	}
	return false, false
}

// renderEditorWithCursor soft-wraps multiline text to width, places a subtle accent
// cursor at exact UTF-16 offset, and caps visible height to maxRows (keeping the
// cursor line in view).
func renderEditorWithCursor(text string, cursorUTF16, width, maxRows int, fg, bg, cursorFg, cursorBg string) []string {
	lines, _, _ := renderEditorLinesAndCursor(text, cursorUTF16, width, maxRows, fg, bg)
	return lines
}

// renderEditorLinesAndCursor soft-wraps multiline text to width, computes the
// visible 0-based (row, col) cursor cell within the wrapped lines, and caps
// visible height to maxRows (keeping the cursor line in view).
func renderEditorLinesAndCursor(text string, cursorUTF16, width, maxRows int, fg, bg string) ([]string, int, int) {
	if width < 1 {
		width = 1
	}
	if maxRows < 1 {
		maxRows = 6
	}
	byteOff := utf16OffsetToByteOffset(text, cursorUTF16)

	type cell struct {
		ch string
		w  int
	}
	var lines [][]cell
	curLine := make([]cell, 0, width)
	curW := 0
	cursorRow := 0
	cursorCol := 0
	placedCursor := false

	flush := func() {
		lines = append(lines, curLine)
		curLine = make([]cell, 0, width)
		curW = 0
	}

	for i := 0; i < len(text); {
		r, sz := utf8.DecodeRuneInString(text[i:])
		isCur := i == byteOff
		if r == '\n' {
			if isCur {
				cursorRow = len(lines)
				cursorCol = curW
				placedCursor = true
			}
			flush()
			i += sz
			continue
		}
		if r == '\r' {
			i += sz
			continue
		}
		disp := string(r)
		if r == '\t' {
			disp = "    "
		} else if r < 0x20 || (r >= 0x7f && r <= 0x9f) {
			disp = fmt.Sprintf("\\x%02x", r)
		}
		rw := visibleWidth(disp)
		if rw <= 0 {
			rw = 1
		}
		if curW+rw > width && curW > 0 {
			flush()
		}
		if isCur {
			cursorRow = len(lines)
			cursorCol = curW
			placedCursor = true
		}
		curLine = append(curLine, cell{ch: disp, w: rw})
		curW += rw
		i += sz
	}
	if !placedCursor {
		cursorRow = len(lines)
		cursorCol = curW
	}
	lines = append(lines, curLine)

	start := 0
	if len(lines) > maxRows {
		start = cursorRow - maxRows + 1
		if start < 0 {
			start = 0
		}
		if start+maxRows > len(lines) {
			start = len(lines) - maxRows
		}
		lines = lines[start : start+maxRows]
	}
	visCursorRow := cursorRow - start
	if visCursorRow < 0 {
		visCursorRow = 0
	}
	if cursorCol >= width {
		cursorCol = width - 1
	}

	baseStyle := fgHex(fg) + bgHex(bg)
	out := make([]string, 0, len(lines))
	for _, rowCells := range lines {
		var b strings.Builder
		b.WriteString(baseStyle)
		for _, c := range rowCells {
			b.WriteString(c.ch)
		}
		b.WriteString(ansiReset)
		out = append(out, b.String())
	}
	if len(out) == 0 {
		out = append(out, "")
	}
	return out, visCursorRow, cursorCol
}
func utf16OffsetToByteOffset(s string, u16 int) int {
	if u16 <= 0 {
		return 0
	}
	units := 0
	for i, r := range s {
		if units >= u16 {
			return i
		}
		if r > 0xFFFF {
			units += 2
		} else {
			units++
		}
	}
	return len(s)
}

// isEmptySlashAutocompleteVisibleLocked reports whether the 1-row "No matching commands"
// popup is currently visible for an unmatched bare `/word` query (not dismissed via Esc).
func (s *session) isEmptySlashAutocompleteVisibleLocked(ed fe.Editor) bool {
	if ed.Autocomplete != nil && len(ed.Autocomplete.Items) > 0 {
		return false
	}
	if !strings.HasPrefix(ed.Text, "/") || len(ed.Text) <= 1 || strings.ContainsAny(ed.Text, " \t\n") {
		return false
	}
	if s.emptyACDismissedText != "" && s.emptyACDismissedText == ed.Text {
		return false
	}
	return true
}

func (s *session) renderActiveAutocompleteLocked(width int) []string {
	if ed, hasEd := s.findEditorLocked(); hasEd {
		if ed.Text != s.emptyACDismissedText {
			s.emptyACDismissedText = ""
		}
		if ed.Autocomplete != nil && len(ed.Autocomplete.Items) > 0 {
			return s.renderStructuredAutocompleteLocked(ed.Autocomplete, width)
		}
		if s.isEmptySlashAutocompleteVisibleLocked(ed) {
			return s.renderEmptyAutocompleteLocked("No matching commands", width)
		}
	}
	if below, ok := s.findDockBelowLocked(); ok {
		return s.renderAutocompleteLocked(below, width)
	}
	return nil
}

func (s *session) renderEmptyAutocompleteLocked(msg string, width int) []string {
	if width < 8 {
		width = 8
	}
	innerW := width - 2
	pageBg := bgHex(s.theme.Background)
	popupBg := s.theme.popupBg()
	rail := fgHex(s.theme.Border) + pageBg + "┃" + ansiReset
	body := fgHex(s.theme.TextMuted) + bgHex(popupBg) + " " + clipPlainToWidth(msg, innerW-2) + ansiReset
	return []string{rail + padRightBg(body, popupBg, innerW) + rail}
}

func (s *session) renderStructuredAutocompleteLocked(ac *fe.Autocomplete, width int) []string {
	if ac == nil || len(ac.Items) == 0 {
		return nil
	}
	maxShow := ac.MaxVisible
	if maxShow <= 0 {
		maxShow = 10
	}
	start := ac.FirstVisible
	if start < 0 {
		start = 0
	}
	end := start + maxShow
	if end > len(ac.Items) {
		end = len(ac.Items)
	}
	// Upstream computes longest name across the FULL list (not just the visible 10-row window).
	maxCmdW := 0
	for _, item := range ac.Items {
		name := item.Label
		if name == "" {
			name = item.Value
		}
		if ac.IsSlash && name != "" && !strings.HasPrefix(name, "/") {
			name = "/" + name
		}
		if w := visibleWidth(name); w > maxCmdW {
			maxCmdW = w
		}
	}
	type acRow struct {
		name     string
		desc     string
		tag      string
		selected bool
	}
	extractMentionTag := func(desc string) (cleanDesc, tag string) {
		// Extension encodes mention kind as trailing "\x1fskill", "\x1fagent", or "\x1freference".
		if idx := strings.LastIndexByte(desc, '\x1f'); idx >= 0 {
			tag = strings.TrimSpace(desc[idx+1:])
			cleanDesc = strings.TrimSpace(desc[:idx])
			return cleanDesc, tag
		}
		return desc, ""
	}
	rows := make([]acRow, 0, end-start)
	for i := start; i < end; i++ {
		item := ac.Items[i]
		name := item.Label
		if name == "" {
			name = item.Value
		}
		if ac.IsSlash && name != "" && !strings.HasPrefix(name, "/") {
			name = "/" + name
		}
		desc, tag := extractMentionTag(item.Description)
		desc = stripProvenanceTag(strings.TrimSpace(desc))
		if !ac.IsSlash && (desc == name || (strings.Contains(name, "#") && desc == strings.SplitN(name, "#", 2)[0])) {
			desc = ""
		}
		rows = append(rows, acRow{
			name:     name,
			desc:     desc,
			tag:      tag,
			selected: i == ac.Selected,
		})
	}
	if width < 8 {
		width = 8
	}
	innerW := width - 2
	pageBg := bgHex(s.theme.Background)
	popupBg := s.theme.popupBg()
	selBg := s.theme.selectionBg()
	selBorder := s.theme.selectionBorder()
	rightRail := fgHex(s.theme.Border) + pageBg + "┃" + ansiReset
	// Upstream autocomplete.tsx:507-512 pads every slash command display to
	// max(allRegisteredCommands)+2 (where longest built-in command `/worktrees` / `/automation` is 11 -> 13).
	if ac.IsSlash && maxCmdW < 11 {
		maxCmdW = 11
	}
	if maxCmdW > 22 {
		maxCmdW = 22
	}
	cmdColW := maxCmdW + 2
	bodyAvail := innerW - 2
	if bodyAvail < 4 {
		bodyAvail = 4
	}
	if cmdColW > bodyAvail {
		cmdColW = bodyAvail
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		rowBg := popupBg
		leftColor := s.theme.Border
		nameFg := s.theme.Text
		descFg := s.theme.TextMuted
		if r.selected {
			rowBg = selBg
			leftColor = selBorder
			descFg = s.theme.Text
		}
		leftRail := fgHex(leftColor) + pageBg + "┃" + ansiReset
		var body string
		if !ac.IsSlash && (ac.IsMention || r.tag != "") {
			// Upstream autocomplete.tsx:907-980: `@mention` rows do not pad the name column;
			// layout is ` <name> <desc>  <tag> ` where <tag> is right-aligned with minWidth=2 gap.
			tagW := visibleWidth(r.tag)
			contentW := bodyAvail
			if tagW > 0 {
				contentW = bodyAvail - tagW - 2
				if contentW < 4 {
					contentW = 4
				}
			}
			nameDisp := clipANSI(r.name, contentW)
			nameW := visibleWidth(nameDisp)
			leftSeg := fgHex(nameFg) + bgHex(rowBg) + " " + nameDisp + ansiReset
			usedW := nameW
			if r.desc != "" && contentW > nameW+1 {
				desc := clipANSI(strings.Join(strings.Fields(r.desc), " "), contentW-nameW-1)
				leftSeg += fgHex(descFg) + bgHex(rowBg) + " " + desc + ansiReset
				usedW += 1 + visibleWidth(desc)
			}
			if tagW > 0 {
				gap := bodyAvail - usedW - tagW
				if gap < 2 {
					gap = 2
				}
				body = leftSeg + bgHex(rowBg) + strings.Repeat(" ", gap) + fgHex(descFg) + r.tag + ansiReset
			} else {
				body = leftSeg
			}
		} else {
			nameDisp := clipANSI(r.name, cmdColW)
			padCols := cmdColW - visibleWidth(nameDisp)
			if padCols < 0 {
				padCols = 0
			}
			if r.desc != "" && bodyAvail > cmdColW+1 {
				desc := clipANSI(r.desc, bodyAvail-cmdColW-1)
				body = fgHex(nameFg) + bgHex(rowBg) + " " + nameDisp + strings.Repeat(" ", padCols) + ansiReset +
					fgHex(descFg) + bgHex(rowBg) + " " + desc + ansiReset
			} else {
				body = fgHex(nameFg) + bgHex(rowBg) + " " + nameDisp + ansiReset
			}
		}
		out = append(out, leftRail+padRightBg(body, rowBg, innerW)+rightRail)
	}
	return out
}

func (s *session) renderAutocompleteLocked(below fe.Lines, width int) []string {
	if width < 8 {
		width = 8
	}
	innerW := width - 2 // left rail (1) + inner body + right border (1)
	pageBg := bgHex(s.theme.Background)
	popupBg := s.theme.popupBg()
	selBg := s.theme.selectionBg()
	selBorder := s.theme.selectionBorder()
	rightRail := fgHex(s.theme.Border) + pageBg + "┃" + ansiReset

	isSlash := false
	if ed, hasEd := s.findEditorLocked(); hasEd && strings.HasPrefix(strings.TrimLeft(ed.Text, " "), "/") {
		isSlash = true
	}

	type acRow struct {
		name     string
		desc     string
		selected bool
	}

	var rows []acRow
	if below.View != nil {
		if list := findSelectList(&below.View.Root); list != nil && len(list.Items) > 0 {
			maxShow := 10
			total := len(list.Items)
			start := 0
			if list.Selected >= maxShow {
				start = list.Selected - maxShow + 1
			}
			if start+maxShow > total {
				start = total - maxShow
				if start < 0 {
					start = 0
				}
			}
			end := start + maxShow
			if end > total {
				end = total
			}
			for i, item := range list.Items[start:end] {
				name := item.Label
				if name == "" {
					name = item.Value
				}
				if isSlash && name != "" && !strings.HasPrefix(name, "/") {
					name = "/" + name
				}
				desc := stripProvenanceTag(strings.TrimSpace(item.Description))
				if !isSlash && desc == name {
					desc = ""
				}
				rows = append(rows, acRow{
					name:     name,
					desc:     desc,
					selected: start+i == list.Selected,
				})
			}
		}
	}
	if len(rows) == 0 {
		for _, l := range below.Lines {
			trimmed := strings.TrimSpace(stripANSI(l))
			if trimmed == "" {
				continue
			}
			// Skip PiG's "(1/54)" counter footer lines if present.
			if strings.HasPrefix(trimmed, "(") && strings.HasSuffix(trimmed, ")") && strings.Contains(trimmed, "/") {
				continue
			}
			if len(rows) >= 10 {
				break
			}
			selected := strings.HasPrefix(trimmed, "→") || strings.HasPrefix(trimmed, "▸") || strings.HasPrefix(trimmed, ">") || strings.HasPrefix(trimmed, "❯")
			clean := strings.TrimSpace(strings.TrimLeft(trimmed, "→▸>❯"))
			name, desc := splitAutocompletePlainLine(clean)
			if isSlash && name != "" && !strings.HasPrefix(name, "/") {
				name = "/" + name
			}
			desc = stripProvenanceTag(desc)
			if !isSlash && desc == name {
				desc = ""
			}
			rows = append(rows, acRow{name: name, desc: desc, selected: selected})
		}
	}

	if len(rows) == 0 {
		return nil
	}

	maxCmdW := 0
	for _, r := range rows {
		if w := visibleWidth(r.name); w > maxCmdW {
			maxCmdW = w
		}
	}
	if maxCmdW > 22 {
		maxCmdW = 22
	}
	cmdColW := maxCmdW + 2
	bodyAvail := innerW - 2 // 1 space left + 1 space right padding
	if bodyAvail < 4 {
		bodyAvail = 4
	}
	if cmdColW > bodyAvail {
		cmdColW = bodyAvail
	}

	out := make([]string, 0, len(rows))
	for _, r := range rows {
		rowBg := popupBg
		leftColor := s.theme.Border
		nameFg := s.theme.Text
		descFg := s.theme.TextMuted
		if r.selected {
			rowBg = selBg
			leftColor = selBorder
			nameFg = s.theme.Text
			descFg = s.theme.Text
		}
		leftRail := fgHex(leftColor) + pageBg + "┃" + ansiReset

		nameDisp := clipANSI(r.name, cmdColW)
		nameW := visibleWidth(nameDisp)
		padCols := cmdColW - nameW
		if padCols < 0 {
			padCols = 0
		}

		var body string
		if r.desc != "" && bodyAvail > cmdColW+1 {
			descMax := bodyAvail - cmdColW - 1
			desc := clipANSI(r.desc, descMax)
			body = fgHex(nameFg) + bgHex(rowBg) + " " + nameDisp + strings.Repeat(" ", padCols+1) + ansiReset +
				fgHex(descFg) + bgHex(rowBg) + desc + ansiReset
		} else {
			body = fgHex(nameFg) + bgHex(rowBg) + " " + nameDisp + ansiReset
		}
		out = append(out, leftRail+padRightBg(body, rowBg, innerW)+rightRail)
	}
	return out
}

// stripProvenanceTag removes PiG's leading provenance tag ("[t] ", "[u] ", "[p] ", "[u:...] ")
// from slash command descriptions so the popup matches OpenCode v2.4.3's clean description text.
func stripProvenanceTag(desc string) string {
	if strings.HasPrefix(desc, "[") {
		if closeIdx := strings.IndexByte(desc, ']'); closeIdx > 1 && closeIdx < 24 {
			rest := strings.TrimSpace(desc[closeIdx+1:])
			if rest != "" {
				return rest
			}
		}
	}
	return desc
}

// splitAutocompletePlainLine splits a PiG SelectList fallback row ("cmd   description text")
// into (name, description) on a run of 2+ spaces (or single space if first token is a command).
func splitAutocompletePlainLine(s string) (name, desc string) {
	if idx := strings.Index(s, "  "); idx > 0 {
		return strings.TrimSpace(s[:idx]), strings.TrimSpace(s[idx:])
	}
	if idx := strings.IndexByte(s, ' '); idx > 0 {
		return strings.TrimSpace(s[:idx]), strings.TrimSpace(s[idx+1:])
	}
	return s, ""
}
func findSelectList(node *fe.ViewNode) *fe.ViewNode {
	if node == nil {
		return nil
	}
	if node.Kind == fe.ViewKindSelectList {
		return node
	}
	for i := range node.Children {
		if found := findSelectList(&node.Children[i]); found != nil {
			return found
		}
	}
	return nil
}

func (s *session) renderMarkdownNodeLocked(node fe.MarkdownText, width int, st opencodeStatus, footer fe.Footer, hasFooter bool) []string {
	accent := s.agentColorLocked(st.agent)
	if node.Role == fe.RoleUser {
		// Match OpenCode v2.4.3 UserMessage (routes/session/index.tsx:2564-2612):
		// left ┃ accent bar, BackgroundPanel fill, paddingTop=1, paddingBottom=1, paddingLeft/Right=2.
		bg := s.theme.BackgroundPanel
		// Upstream routes/session/index.tsx:2564-2612: left border (1) + paddingLeft(2) + paddingRight(2),
		// and `width` is mainCols - 4; wrap at innerW = width - 4 (border + left pad 2 + right pad 1)
		// matching OpenTUI's UserMessage text width.
		hPad := 2
		if width < 44 {
			hPad = 1
		}
		innerW := width - 1 - hPad*2
		if innerW < 4 {
			hPad = 1
			innerW = width - 3
			if innerW < 4 {
				innerW = 4
			}
		}
		sidePad := strings.Repeat(" ", hPad)
		wrapped := wrapPlainUser(node.Text, innerW+1)
		out := make([]string, 0, len(wrapped)+2)
		bar := fgHex(accent) + bgHex(bg) + "┃" + ansiReset
		padRow := func(content string) string {
			return bar + bgHex(bg) + sidePad + ansiReset + padRightBg(content, bg, innerW+1) + bgHex(bg) + strings.Repeat(" ", max(0, hPad-1)) + ansiReset
		}
		out = append(out, padRow(""))
		for _, wl := range wrapped {
			out = append(out, padRow(fgHex(s.theme.Text)+bgHex(bg)+wl+ansiReset))
		}
		out = append(out, padRow(""))
		return out
	}

	// Assistant message: rendered Markdown + footer `Build · <model>`
	out := s.renderMarkdownBodyLocked(node.Text, width)
	if !node.Streaming {
		model := ""
		if hasFooter && footer.Model != "" {
			model = " · " + footer.Model
		}
		badge := styleFg(accent, st.agent) + styleFg(s.theme.TextMuted, model)
		out = append(out, "", badge)
	}
	return out
}

// isEmptyToolTurnNode reports whether an AssistantTurn has no visible markdown text
// (only thinking and/or usage metadata before a tool call).
func isEmptyToolTurnNode(n fe.Node) bool {
	turn, ok := n.(fe.AssistantTurn)
	if !ok || turn.Streaming || len(turn.TerminalError) > 0 {
		return false
	}
	for _, p := range turn.Parts {
		if p.Markdown != nil && strings.TrimSpace(p.Markdown.Text) != "" {
			return false
		}
	}
	return true
}

// isCollapsibleNode reports whether a transcript node can be collapsed into an
// OpenCode v2.4.3 summary group when detailsExpanded is false. Active/running,
// errored, or explicitly expanded tool cards are never collapsed.
func isCollapsibleNode(n fe.Node) bool {
	switch node := n.(type) {
	case fe.Thinking:
		return !node.Streaming
	case fe.ToolCard:
		if node.Expanded || node.Status == fe.ToolRunning || node.Status == fe.ToolError {
			return false
		}
		return true
	default:
		return false
	}
}

func (s *session) renderCollapsedGroupSummaryLocked(nodes []treeNode, width int) string {
	var edits, commands, thoughts, reads, searches, tools int
	for _, tn := range nodes {
		switch n := tn.node.(type) {
		case fe.Thinking:
			thoughts++
		case fe.AssistantTurn:
			for _, p := range n.Parts {
				if p.Thinking != nil {
					thoughts++
				}
			}
		case fe.ToolCard:
			name := strings.ToLower(strings.TrimSpace(n.Name))
			switch name {
			case "edit", "patch", "write":
				edits++
			case "bash", "shell", "execute":
				commands++
			case "read":
				reads++
			case "glob", "grep", "websearch", "webfetch":
				searches++
			default:
				tools++
			}
		}
	}
	plural := func(n int, sg, pl string) string {
		if n == 1 {
			return "1 " + sg
		}
		return fmt.Sprintf("%d %s", n, pl)
	}
	var parts []string
	if edits > 0 {
		parts = append(parts, plural(edits, "edit", "edits"))
	}
	if commands > 0 {
		parts = append(parts, plural(commands, "command", "commands"))
	}
	if thoughts > 0 {
		parts = append(parts, plural(thoughts, "thought", "thoughts"))
	}
	if reads > 0 {
		parts = append(parts, plural(reads, "read", "reads"))
	}
	if searches > 0 {
		parts = append(parts, plural(searches, "search", "searches"))
	}
	if tools > 0 {
		parts = append(parts, plural(tools, "tool", "tools"))
	}
	if len(parts) == 0 {
		return ""
	}
	label := "+ " + strings.Join(parts, ", ")
	return clipANSI(styleFg(s.theme.TextMuted, label), width)
}

// renderMarkdownBodyLocked renders assistant Markdown with fenced code blocks,
// ATX headings, lists, blockquotes, horizontal rules, and inline formatting.
func (s *session) renderMarkdownBodyLocked(text string, width int) []string {
	if width < 4 {
		width = 4
	}
	rawLines := strings.Split(text, "\n")
	out := make([]string, 0, len(rawLines))
	inFence := false
	fenceLang := ""
	var codeBuf []string

	flushCode := func() {
		bg := s.theme.Background
		for _, cl := range codeBuf {
			styled := s.highlightCodeLineLocked(sanitizeTerminalLine(cl), fenceLang, bg)
			out = append(out, styled)
		}
		codeBuf = codeBuf[:0]
	}
	for idx := 0; idx < len(rawLines); idx++ {
		raw := rawLines[idx]
		trimmed := strings.TrimSpace(raw)
		// GFM pipe tables (`| h1 | h2 |` + `|---|---|`) rendered with box-drawing borders.
		if !inFence && strings.HasPrefix(trimmed, "|") && strings.HasSuffix(trimmed, "|") && idx+1 < len(rawLines) && isMarkdownTableSep(rawLines[idx+1]) {
			var tableRows [][]string
			tableRows = append(tableRows, parseMarkdownTableRow(trimmed))
			idx += 2
			for idx < len(rawLines) {
				rt := strings.TrimSpace(rawLines[idx])
				if !strings.HasPrefix(rt, "|") || !strings.HasSuffix(rt, "|") {
					idx--
					break
				}
				tableRows = append(tableRows, parseMarkdownTableRow(rt))
				idx++
			}
			out = append(out, s.renderMarkdownTableLocked(tableRows, width)...)
			continue
		}
		if strings.HasPrefix(trimmed, "```") {
			if !inFence {
				inFence = true
				fenceLang = strings.TrimSpace(strings.TrimPrefix(trimmed, "```"))
				codeBuf = codeBuf[:0]
			} else {
				flushCode()
				inFence = false
				fenceLang = ""
			}
			continue
		}
		if inFence {
			codeBuf = append(codeBuf, raw)
			continue
		}
		if trimmed == "" {
			out = append(out, "")
			continue
		}
		// Horizontal rules.
		if trimmed == "---" || trimmed == "***" || trimmed == "___" {
			ruleW := width
			if ruleW > 60 {
				ruleW = 60
			}
			out = append(out, styleFg(s.theme.BorderSubtle, strings.Repeat("─", ruleW)))
			continue
		}
		// ATX headings.
		if strings.HasPrefix(trimmed, "### ") {
			h := strings.TrimSpace(strings.TrimPrefix(trimmed, "### "))
			for _, wl := range wrapPlain(h, width) {
				out = append(out, styleFgBold(s.theme.Text, wl))
			}
			continue
		}
		if strings.HasPrefix(trimmed, "## ") {
			h := strings.TrimSpace(strings.TrimPrefix(trimmed, "## "))
			for _, wl := range wrapPlain(h, width) {
				out = append(out, styleFgBold(s.theme.Secondary, wl))
			}
			continue
		}
		if strings.HasPrefix(trimmed, "# ") {
			h := strings.TrimSpace(strings.TrimPrefix(trimmed, "# "))
			for _, wl := range wrapPlain(h, width) {
				out = append(out, styleFgBold(s.theme.Primary, wl))
			}
			continue
		}
		// Blockquotes.
		if strings.HasPrefix(trimmed, "> ") || trimmed == ">" {
			q := strings.TrimSpace(strings.TrimPrefix(trimmed, ">"))
			for _, wl := range wrapPlain(q, width-2) {
				out = append(out, styleFg(s.theme.Border, "┃")+" "+fgHex(s.theme.TextMuted)+ansiItalic+wl+ansiReset)
			}
			continue
		}
		// Unordered bullet lists (upstream renders `- `).
		if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") {
			indent := len(raw) - len(strings.TrimLeft(raw, " "))
			if indent > 8 {
				indent = 8
			}
			lead := strings.Repeat(" ", indent)
			body := trimmed[2:]
			avail := width - indent - 2
			if avail < 4 {
				avail = 4
			}
			wrapped := wrapPlain(body, avail)
			for i, wl := range wrapped {
				if i == 0 {
					out = append(out, lead+styleFg(s.theme.TextMuted, "-")+" "+s.renderInlineMarkdownLocked(wl))
				} else {
					out = append(out, lead+"  "+s.renderInlineMarkdownLocked(wl))
				}
			}
			continue
		}
		// Ordered lists (`1. item`).
		if dot := strings.Index(trimmed, ". "); dot > 0 && dot <= 3 {
			allDigits := true
			for _, r := range trimmed[:dot] {
				if r < '0' || r > '9' {
					allDigits = false
					break
				}
			}
			if allDigits {
				numPrefix := trimmed[:dot+2]
				body := trimmed[dot+2:]
				avail := width - len(numPrefix)
				if avail < 4 {
					avail = 4
				}
				pad := strings.Repeat(" ", len(numPrefix))
				for i, wl := range wrapPlain(body, avail) {
					if i == 0 {
						out = append(out, styleFg(s.theme.TextMuted, numPrefix)+s.renderInlineMarkdownLocked(wl))
					} else {
						out = append(out, pad+s.renderInlineMarkdownLocked(wl))
					}
				}
				continue
			}
		}
		// Normal paragraph text with inline formatting.
		for _, wl := range wrapPlain(raw, width) {
			out = append(out, s.renderInlineMarkdownLocked(wl))
		}
	}
	if inFence && len(codeBuf) > 0 {
		flushCode()
	}
	return out
}

func isMarkdownTableSep(line string) bool {
	t := strings.TrimSpace(line)
	if !strings.HasPrefix(t, "|") || !strings.HasSuffix(t, "|") {
		return false
	}
	inner := strings.Trim(t, "|")
	if inner == "" {
		return false
	}
	hasDash := false
	for _, r := range inner {
		switch r {
		case '-', ':', '|', ' ', '\t':
			if r == '-' {
				hasDash = true
			}
		default:
			return false
		}
	}
	return hasDash
}

func parseMarkdownTableRow(line string) []string {
	inner := strings.TrimPrefix(strings.TrimSuffix(strings.TrimSpace(line), "|"), "|")
	parts := strings.Split(inner, "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

func (s *session) renderMarkdownTableLocked(rows [][]string, width int) []string {
	if len(rows) == 0 {
		return nil
	}
	cols := 0
	for _, r := range rows {
		if len(r) > cols {
			cols = len(r)
		}
	}
	if cols == 0 {
		return nil
	}
	avail := width - (cols + 1) - cols*2
	if avail < cols*2 {
		avail = cols * 2
	}
	colW := make([]int, cols)
	base := avail / cols
	rem := avail % cols
	for c := range cols {
		colW[c] = base
		if c < rem {
			colW[c]++
		}
	}
	borderFg := s.theme.BorderSubtle
	makeBorder := func(left, mid, right string) string {
		var b strings.Builder
		b.WriteString(left)
		for c, w := range colW {
			if c > 0 {
				b.WriteString(mid)
			}
			b.WriteString(strings.Repeat("─", w+2))
		}
		b.WriteString(right)
		return styleFg(borderFg, b.String())
	}
	out := make([]string, 0, len(rows)*2+1)
	out = append(out, makeBorder("┌", "┬", "┐"))
	for ri, r := range rows {
		var b strings.Builder
		b.WriteString(styleFg(borderFg, "│"))
		for c, w := range colW {
			cell := ""
			if c < len(r) {
				cell = r[c]
			}
			clipped := clipPlainToWidth(cell, w)
			pad := w - visibleWidth(clipped)
			if pad < 0 {
				pad = 0
			}
			if ri == 0 {
				b.WriteString(" " + styleFgBold(s.theme.Text, clipped) + strings.Repeat(" ", pad) + " ")
			} else {
				b.WriteString(" " + styleFg(s.theme.Text, clipped) + strings.Repeat(" ", pad) + " ")
			}
			b.WriteString(styleFg(borderFg, "│"))
		}
		out = append(out, b.String())
		if ri < len(rows)-1 {
			out = append(out, makeBorder("├", "┼", "┤"))
		}
	}
	out = append(out, makeBorder("└", "┴", "┘"))
	return out
}

func (s *session) highlightCodeLineLocked(line, lang, bg string) string {
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "--") {
		return fgHex(s.theme.TextMuted) + bgHex(bg) + ansiItalic + line + ansiReset
	}
	// Lightweight keyword tinting for common languages.
	var b strings.Builder
	b.WriteString(fgHex(s.theme.Text) + bgHex(bg))
	i := 0
	for i < len(line) {
		ch := line[i]
		if ch == '"' || ch == '\'' || ch == '`' {
			quote := ch
			j := i + 1
			for j < len(line) {
				if line[j] == '\\' && j+1 < len(line) {
					j += 2
					continue
				}
				if line[j] == quote {
					j++
					break
				}
				j++
			}
			b.WriteString(fgHex(s.theme.Success) + bgHex(bg) + line[i:j] + fgHex(s.theme.Text) + bgHex(bg))
			i = j
			continue
		}
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '_' {
			j := i + 1
			for j < len(line) && ((line[j] >= 'a' && line[j] <= 'z') || (line[j] >= 'A' && line[j] <= 'Z') || (line[j] >= '0' && line[j] <= '9') || line[j] == '_') {
				j++
			}
			word := line[i:j]
			if isCodeKeyword(word) {
				b.WriteString(fgHex(s.theme.Accent) + bgHex(bg) + word + fgHex(s.theme.Text) + bgHex(bg))
			} else {
				b.WriteString(word)
			}
			i = j
			continue
		}
		b.WriteByte(ch)
		i++
	}
	b.WriteString(ansiReset)
	return b.String()
}

func isCodeKeyword(w string) bool {
	switch w {
	case "func", "return", "if", "else", "for", "range", "switch", "case", "type", "struct", "interface", "package", "import", "var", "const", "defer", "go", "select",
		"function", "let", "async", "await", "export", "from", "class", "new", "try", "catch", "throw",
		"def", "elif", "while", "with", "as", "in", "not", "and", "or", "True", "False", "None",
		"true", "false", "null", "nil":
		return true
	default:
		return false
	}
}

func (s *session) renderInlineMarkdownLocked(line string) string {
	var b strings.Builder
	baseFg := fgHex(s.theme.Text)
	b.WriteString(baseFg)
	for i := 0; i < len(line); {
		// Inline code: `code`
		if line[i] == '`' {
			if end := strings.IndexByte(line[i+1:], '`'); end >= 0 {
				code := line[i+1 : i+1+end]
				b.WriteString(fgHex(s.theme.Secondary) + bgHex(s.theme.BackgroundElement) + code + ansiReset + baseFg)
				i += end + 2
				continue
			}
		}
		// Bold: **text**
		if i+1 < len(line) && line[i] == '*' && line[i+1] == '*' {
			if end := strings.Index(line[i+2:], "**"); end >= 0 {
				b.WriteString(ansiBold + line[i+2:i+2+end] + ansiReset + baseFg)
				i += end + 4
				continue
			}
		}
		// Italic: *text*
		if line[i] == '*' && (i+1 >= len(line) || line[i+1] != '*') {
			if end := strings.IndexByte(line[i+1:], '*'); end > 0 {
				b.WriteString(ansiItalic + line[i+1:i+1+end] + ansiReset + baseFg)
				i += end + 2
				continue
			}
		}
		// Link: [label](url)
		if line[i] == '[' {
			if closeBracket := strings.IndexByte(line[i+1:], ']'); closeBracket > 0 {
				after := i + 1 + closeBracket + 1
				if after < len(line) && line[after] == '(' {
					if closeParen := strings.IndexByte(line[after+1:], ')'); closeParen > 0 {
						label := line[i+1 : i+1+closeBracket]
						url := line[after+1 : after+1+closeParen]
						b.WriteString(ansiUnderline + fgHex(s.theme.Info) + label + ansiReset + fgHex(s.theme.TextMuted) + " (" + url + ")" + ansiReset + baseFg)
						i = after + 1 + closeParen + 1
						continue
					}
				}
			}
		}
		b.WriteByte(line[i])
		i++
	}
	b.WriteString(ansiReset)
	return b.String()
}

func (s *session) renderThinkingNodeLocked(node fe.Thinking, width int) []string {
	if node.Hidden || strings.TrimSpace(node.Text) == "" {
		label := "Thought"
		if node.Streaming {
			label = "Thinking…"
		}
		return []string{styleFg(s.theme.Warning, ansiItalic+label)}
	}
	if !s.detailsExpanded && !node.Streaming {
		lineCount := len(strings.Split(strings.TrimSpace(node.Text), "\n"))
		label := fmt.Sprintf("Thought (%d lines)", lineCount)
		if lineCount == 1 {
			label = "Thought (1 line)"
		}
		return []string{styleFg(s.theme.TextMuted, ansiItalic+label)}
	}
	header := "Thought"
	if node.Streaming {
		header = "Thinking…"
	}
	out := []string{styleFg(s.theme.Warning, header)}
	for _, wl := range wrapPlain(node.Text, width-2) {
		out = append(out, "  "+styleFg(s.theme.TextMuted, wl))
	}
	return out
}
func (s *session) renderAssistantTurnLocked(turn fe.AssistantTurn, width int, st opencodeStatus, footer fe.Footer, hasFooter bool) []string {
	var out []string
	effectiveVerbosity := s.verbosity
	if s.detailsExpanded {
		effectiveVerbosity = verbosityHigh
	} else if effectiveVerbosity == "" {
		effectiveVerbosity = verbosityLow
	}
	for _, part := range turn.Parts {
		if part.Thinking != nil {
			if effectiveVerbosity == verbosityLow {
				if !part.Thinking.Streaming && strings.TrimSpace(strings.ReplaceAll(part.Thinking.Text, "[REDACTED]", "")) != "" {
					out = append(out, clipANSI(styleFg(s.theme.TextMuted, "+ 1 thought"), width), "")
				} else if part.Thinking.Streaming {
					spin := blockSpinnerFrames[s.spinFrame%len(blockSpinnerFrames)]
					out = append(out, clipANSI(styleFg(s.theme.TextMuted, spin+" Thinking…"), width), "")
				}
			} else {
				out = append(out, s.renderThinkingNodeLocked(*part.Thinking, width)...)
			}
		}
		if part.Markdown != nil {
			out = append(out, s.renderMarkdownBodyLocked(part.Markdown.Text, width)...)
		}
	}
	footerLines := s.renderAssistantFooterResponsiveLocked(turn, width, st, footer, hasFooter)
	if len(footerLines) > 0 {
		if len(out) > 0 {
			out = append(out, "")
		}
		out = append(out, footerLines...)
	}
	return out
}

func formatDurationShort(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	return fmt.Sprintf("%.1fs", d.Seconds())
}

func (s *session) renderToastLocked(toast fe.Toast, width int) []string {
	if width < 8 {
		width = 8
	}
	bg := s.theme.BackgroundPanel
	accent := s.theme.Info
	icon := "ℹ"
	switch toast.Level {
	case fe.ToastWarning:
		accent = s.theme.Warning
		icon = "⚠"
	case fe.ToastError:
		accent = s.theme.Error
		icon = "✖"
	}
	innerW := width - 2
	if innerW < 4 {
		innerW = 4
	}
	bar := fgHex(accent) + bgHex(bg) + "┃" + ansiReset
	row := func(content string) string {
		return bar + bgHex(bg) + " " + ansiReset + padRightBg(content, bg, innerW)
	}

	text := strings.TrimSpace(toast.Text)
	if text == "" && len(toast.Lines) > 0 {
		var clean []string
		for _, l := range toast.Lines {
			if s := strings.TrimSpace(stripANSI(l)); s != "" {
				clean = append(clean, s)
			}
		}
		text = strings.Join(clean, "\n")
	}
	wrapped := wrapPlain(text, innerW-2)
	out := make([]string, 0, len(wrapped))
	for i, wl := range wrapped {
		if i == 0 {
			out = append(out, row(fgHex(accent)+bgHex(bg)+icon+" "+fgHex(s.theme.Text)+wl+ansiReset))
		} else {
			out = append(out, row(fgHex(s.theme.Text)+bgHex(bg)+"  "+wl+ansiReset))
		}
	}
	return out
}

func (s *session) renderFormCardLocked(card fe.FormCard, width int) []string {
	s.ensureFormStateLocked(card)
	if width < 16 {
		width = 16
	}
	bg := s.theme.BackgroundPanel
	bd := s.theme.Secondary
	innerW := width - 3
	if innerW < 8 {
		innerW = 8
	}
	bar := fgHex(bd) + bgHex(bg) + "┃" + ansiReset
	// Upstream routes/session/form.tsx:776-778: outer paddingLeft=1 + inner paddingLeft=1 => 2 spaces after ┃.
	row := func(content string) string {
		return bar + bgHex(bg) + "  " + ansiReset + padRightBg(content, bg, innerW)
	}

	title := card.Title
	if title == "" {
		title = "Questions"
	}
	out := []string{
		row(""),
		row(fgHex(s.theme.TextMuted) + bgHex(bg) + title + ansiReset),
	}

	fields := flattenFormFields(card)
	for fi, f := range fields {
		activeField := fi == s.form.fieldIdx
		if len(fields) > 1 && !activeField {
			continue
		}
		if f.Label != "" {
			out = append(out, row(""))
			lbl := sanitizeSingleRow(f.Label)
			if len(fields) > 1 {
				prefix := fmt.Sprintf("Field %d of %d · ", fi+1, len(fields))
				out = append(out, row(fgHex(s.theme.TextMuted)+bgHex(bg)+prefix+fgHex(s.theme.Text)+lbl+ansiReset))
			} else {
				out = append(out, row(fgHex(s.theme.Text)+bgHex(bg)+lbl+ansiReset))
			}
		}
		if f.Description != "" {
			out = append(out, row(fgHex(s.theme.TextMuted)+bgHex(bg)+sanitizeSingleRow(f.Description)+ansiReset))
		}
		out = append(out, row(""))
		if isTextFormField(f) {
			val := sanitizeSingleRow(s.form.otherText[f.ID])
			placeholder := sanitizeSingleRow(f.Placeholder)
			if placeholder == "" {
				placeholder = "Type your own answer"
			}
			if activeField {
				cursor := fgHex("#080808") + bgHex(s.theme.Primary) + " " + ansiReset
				body := fgHex(s.theme.Text) + bgHex(s.theme.BackgroundElement) + " " + val + cursor
				if val == "" {
					body = fgHex(s.theme.TextMuted) + bgHex(s.theme.BackgroundElement) + " " + placeholder + " " + cursor
				}
				out = append(out, bar+bgHex(s.theme.BackgroundElement)+"  "+ansiReset+padRightBg(body, s.theme.BackgroundElement, innerW))
			} else {
				if val == "" {
					out = append(out, row(fgHex(s.theme.TextMuted)+bgHex(bg)+placeholder+ansiReset))
				} else {
					out = append(out, row(fgHex(s.theme.Text)+bgHex(bg)+val+ansiReset))
				}
			}
			continue
		}
		isMulti := strings.EqualFold(f.Kind, "checkbox")
		for oi, opt := range f.Options {
			focused := activeField && oi == s.form.optIdx
			label := opt.Label
			if label == "" {
				label = opt.Value
			}
			label = sanitizeSingleRow(label)
			numPrefix := fmt.Sprintf("%d. ", oi+1)
			numColor := s.theme.TextMuted
			labelColor := s.theme.Text
			if focused {
				numColor = s.theme.Secondary
				labelColor = s.theme.Secondary
			}
			var checkPrefix string
			if isMulti {
				if s.form.multiCheck[f.ID][opt.Value] {
					checkPrefix = "[✓] "
				} else {
					checkPrefix = "[ ] "
				}
			}
			pickedMark := ""
			if !isMulti && s.form.singlePick[f.ID] == opt.Value && s.form.optIdx != oi {
				pickedMark = " ✓"
			}
			line := fgHex(numColor) + bgHex(bg) + numPrefix + fgHex(labelColor) + checkPrefix + label + fgHex(s.theme.Success) + pickedMark + ansiReset
			out = append(out, row(line))
			if opt.Description != "" {
				descIndent := "   "
				if isMulti {
					descIndent = "       "
				}
				out = append(out, row(fgHex(s.theme.TextMuted)+bgHex(bg)+descIndent+sanitizeSingleRow(opt.Description)+ansiReset))
			}
		}
		if f.AllowOther {
			otherIdx := len(f.Options)
			focused := activeField && s.form.optIdx == otherIdx
			otherVal := sanitizeSingleRow(s.form.otherText[f.ID])
			numPrefix := fmt.Sprintf("%d. ", otherIdx+1)
			numColor := s.theme.TextMuted
			labelColor := s.theme.Text
			if focused {
				numColor = s.theme.Secondary
				labelColor = s.theme.Secondary
			}
			var checkPrefix string
			if isMulti {
				if strings.TrimSpace(otherVal) != "" {
					checkPrefix = "[✓] "
				} else {
					checkPrefix = "[ ] "
				}
			}
			textPart := otherVal
			if textPart == "" {
				textPart = "Type your own answer"
			}
			line := fgHex(numColor) + bgHex(bg) + numPrefix + fgHex(labelColor) + checkPrefix + textPart + ansiReset
			out = append(out, row(line))
		}
	}

	// Upstream routes/session/form.tsx:1126-1174: paddingBottom=1 on body, then footer hints row, then paddingBottom=1.
	out = append(out, row(""))
	var hint string
	if len(fields) > 1 {
		hint = fgHex(s.theme.Text) + bgHex(bg) + "⇆ " + fgHex(s.theme.TextMuted) + "tab  " +
			fgHex(s.theme.Text) + "↑↓ " + fgHex(s.theme.TextMuted) + "select  " +
			fgHex(s.theme.Text) + "enter " + fgHex(s.theme.TextMuted) + "submit  " +
			fgHex(s.theme.Text) + "esc " + fgHex(s.theme.TextMuted) + "dismiss" + ansiReset
	} else {
		hint = fgHex(s.theme.Text) + bgHex(bg) + "↑↓ " + fgHex(s.theme.TextMuted) + "select  " +
			fgHex(s.theme.Text) + "enter " + fgHex(s.theme.TextMuted) + "submit  " +
			fgHex(s.theme.Text) + "esc " + fgHex(s.theme.TextMuted) + "dismiss" + ansiReset
	}
	out = append(out, row(hint))
	out = append(out, row(""))
	return out
}

func (s *session) renderToolCardLocked(card fe.ToolCard, width int) []string {
	return s.renderEnhancedToolCardLocked("", card, width)
}

func (s *session) renderSidebarLocked(width int, st opencodeStatus, footer fe.Footer, hasFooter bool) []string {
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

	var out []string
	// Top padding row (paddingTop=1).
	out = append(out, row(""))
	// Session Title
	title := "New Session"
	if hasFooter && footer.SessionName != "" {
		title = footer.SessionName
	}
	out = append(out, heading(title))
	if st.goal != "" {
		out = append(out, row(fgHex(s.theme.Info)+bgHex(bg)+"◎ "+fgHex(s.theme.Text)+sanitizeSingleRow(st.goal)+ansiReset))
	}
	if st.autoAccept {
		out = append(out, row(fgHex(s.theme.Warning)+bgHex(bg)+"⚡ Auto-accept permissions"+ansiReset))
	}
	out = append(out, row(""))
	// Context
	out = append(out, heading("Context"))
	toks := 0
	pct := 0.0
	cost := 0.0
	if hasFooter {
		toks = footer.ContextUsage.Tokens
		pct = footer.ContextUsage.Percent
		cost = footer.UsageTotals.Cost
	}
	out = append(out, row(fgHex(s.theme.TextMuted)+bgHex(bg)+fmt.Sprintf("%s tokens", formatTokens(toks))+ansiReset))
	out = append(out, row(fgHex(s.theme.TextMuted)+bgHex(bg)+fmt.Sprintf("%.0f%% used", pct)+ansiReset))
	out = append(out, row(fgHex(s.theme.TextMuted)+bgHex(bg)+fmt.Sprintf("$%.2f spent", cost)+ansiReset))
	out = append(out, row(""))

	// Todo
	out = append(out, heading("Todo"))
	if len(st.todos) == 0 {
		out = append(out, row(fgHex(s.theme.TextMuted)+bgHex(bg)+"No todos"+ansiReset))
	} else {
		for _, td := range st.todos {
			out = append(out, row(fgHex(s.theme.Text)+bgHex(bg)+td+ansiReset))
		}
	}
	out = append(out, row(""))

	// Modified Files
	out = append(out, heading("Modified Files"))
	if len(st.modified) == 0 {
		out = append(out, row(fgHex(s.theme.TextMuted)+bgHex(bg)+"None"+ansiReset))
	} else {
		for _, mf := range st.modified {
			out = append(out, row(fgHex(s.theme.Text)+bgHex(bg)+mf+ansiReset))
		}
	}
	out = append(out, row(""))

	// MCP
	out = append(out, heading("MCP"))
	mcpText := "0 connected"
	if st.mcp != "" {
		mcpText = st.mcp
	}
	out = append(out, row(fgHex(s.theme.TextMuted)+bgHex(bg)+mcpText+ansiReset))
	out = append(out, row(""))

	// Bottom version + bottom padding row (paddingBottom=1).
	out = append(out, row(fgHex(s.theme.Success)+bgHex(bg)+"• "+fgHex(s.theme.TextMuted)+appDisplayVersion+ansiReset))
	out = append(out, row(""))

	return out
}

// dialogDimensions computes OpenCode v2.4.3 borderless dialog width & inset.
// Upstream dialog is 60 cols centered at col 31..90 with 4-col content inset
// (title, category headings, and items all start at col 35; `┃` at col 31).
func dialogDimensions(cols, maxW int) (w, inset, innerW int) {
	w = cols - 2
	if w > maxW {
		w = maxW
	}
	if w < 14 {
		w = 14
	}
	inset = 4
	if w < 24 {
		inset = 1
	}
	innerW = w - inset*2
	if innerW < 6 {
		innerW = 6
	}
	return w, inset, innerW
}

func (s *session) dialogRow(content string, inset, innerW int) string {
	bg := s.theme.BackgroundPanel
	pad := strings.Repeat(" ", inset)
	return bgHex(bg) + pad + ansiReset + padRightBg(content, bg, innerW) + bgHex(bg) + pad + ansiReset
}

// dialogSelectedRow draws an OpenCode v2.4.3 selected dialog row:
// `┃` at column 0 of the dialog (col 31 on 120-col screen), followed by
// `selBg` fill across the rest of the dialog with content aligned at `inset` (col 35).
func (s *session) dialogSelectedRow(content string, inset, innerW int) string {
	bg := s.theme.BackgroundPanel
	selBg := s.theme.selectionBg()
	selBar := fgHex(s.theme.selectionBorder()) + bgHex(bg) + "┃" + ansiReset
	leftInner := ""
	if inset > 1 {
		leftInner = bgHex(selBg) + strings.Repeat(" ", inset-1) + ansiReset
	}
	rightInner := bgHex(selBg) + strings.Repeat(" ", inset) + ansiReset
	return selBar + leftInner + padRightBg(content, selBg, innerW) + rightInner
}

// dialogSelectedRowWithPrefix allows a 2-col marker (such as `▪ `) in the left inset before col 35.
func (s *session) dialogSelectedRowWithPrefix(prefix, content string, inset, innerW int) string {
	bg := s.theme.BackgroundPanel
	selBg := s.theme.selectionBg()
	selBar := fgHex(s.theme.selectionBorder()) + bgHex(bg) + "┃" + ansiReset
	padBefore := inset - 1 - visibleWidth(prefix)
	if padBefore < 0 {
		padBefore = 0
	}
	leftInner := bgHex(selBg) + strings.Repeat(" ", padBefore) + ansiReset + prefix
	rightInner := bgHex(selBg) + strings.Repeat(" ", inset) + ansiReset
	return selBar + leftInner + padRightBg(content, selBg, innerW) + rightInner
}
func (s *session) dialogHeaderRow(title string, inset, innerW int) string {
	bg := s.theme.BackgroundPanel
	left := ansiBold + fgHex(s.theme.Text) + bgHex(bg) + title + ansiReset
	right := fgHex(s.theme.TextMuted) + bgHex(bg) + "esc" + ansiReset
	gap := innerW - visibleWidth(left) - visibleWidth(right)
	if gap < 1 {
		gap = 1
	}
	return s.dialogRow(left+bgHex(bg)+strings.Repeat(" ", gap)+ansiReset+right, inset, innerW)
}

func modalWindowBounds(total, selIdx, visible int) (start, end int) {
	if total <= visible || visible <= 0 {
		return 0, total
	}
	if selIdx < 0 {
		selIdx = 0
	}
	if selIdx >= total {
		selIdx = total - 1
	}
	start = selIdx - visible/2
	if start < 0 {
		start = 0
	}
	if start+visible > total {
		start = total - visible
	}
	return start, start + visible
}

func (s *session) renderSelectorModalLocked(selID string, sel fe.Selector, cols int) []string {
	maxW := 60
	if !isThemeSelector(sel) {
		maxW = 64
	}
	_, inset, innerW := dialogDimensions(cols, maxW)
	bg := s.theme.BackgroundPanel
	selBg := s.theme.selectionBg()

	themePicker := isThemeSelector(sel)
	searchable := sel.Searchable || themePicker
	query := sel.Query
	items := sel.Items
	selectedID := sel.Selected
	if themePicker && !sel.Searchable {
		if s.themeFilterNodeID != selID {
			// Default highlight to the currently active theme so the list opens scrolled to it (row 21).
			for _, it := range items {
				if strings.EqualFold(strings.TrimSpace(it.Label), s.theme.Name) {
					selectedID = it.ID
					break
				}
			}
		} else {
			query = s.themeFilterQuery
			items = filterThemeSelectorItems(sel.Items, query)
			if len(items) > 0 {
				idx := s.themeFilterIdx
				if idx < 0 || idx >= len(items) {
					idx = 0
				}
				selectedID = items[idx].ID
			}
		}
	} else if s.dialogs != nil && s.dialogs.selectorNodeID == selID && s.dialogs.selectorDialog != nil {
		d := s.dialogs.selectorDialog
		query = d.Filter
		if d.Filter != "" {
			searchable = true
		}
		filtered := d.Filtered()
		items = make([]fe.SelectorItem, len(filtered))
		for i, o := range filtered {
			items[i] = fe.SelectorItem{ID: o.Value, Label: o.Title, Detail: o.Description}
		}
		if opt := d.SelectedOption(); opt != nil {
			selectedID = opt.Value
		}
	}
	title := sel.Title
	if title == "" {
		title = "Select"
	}
	var out []string
	out = append(out, s.dialogRow("", inset, innerW))
	if themePicker {
		q := sanitizeSingleRow(query)
		left := fgHex(s.theme.TextMuted) + bgHex(bg) + "Search themes" + ansiReset
		if q != "" {
			left = fgHex(s.theme.Text) + bgHex(bg) + q + fgHex("#080808") + bgHex(s.theme.Primary) + " " + ansiReset
		}
		right := fgHex(s.theme.TextMuted) + bgHex(bg) + "esc" + ansiReset
		gap := innerW - visibleWidth(left) - visibleWidth(right)
		if gap < 1 {
			gap = 1
		}
		out = append(out, s.dialogRow(left+bgHex(bg)+strings.Repeat(" ", gap)+ansiReset+right, inset, innerW))
	} else {
		out = append(out, s.dialogHeaderRow(sanitizeSingleRow(title), inset, innerW))
		if len(sel.Tabs) > 0 {
			var tb strings.Builder
			for i, tab := range sel.Tabs {
				if i > 0 {
					tb.WriteString(fgHex(s.theme.TextMuted) + bgHex(bg) + "  " + ansiReset)
				}
				lbl := sanitizeSingleRow(tab.Label)
				if tab.ID == sel.Tab {
					tb.WriteString(ansiBold + fgHex(s.theme.Primary) + bgHex(bg) + "[" + lbl + "]" + ansiReset)
				} else {
					tb.WriteString(fgHex(s.theme.TextMuted) + bgHex(bg) + lbl + ansiReset)
				}
			}
			out = append(out, s.dialogRow(tb.String(), inset, innerW))
		}
		if strings.TrimSpace(sel.Description) != "" {
			for _, dl := range wrapPlain(strings.ReplaceAll(sel.Description, "\r\n", "\n"), innerW) {
				out = append(out, s.dialogRow(fgHex(s.theme.Text)+bgHex(bg)+sanitizeTerminalLine(dl)+ansiReset, inset, innerW))
			}
		}
		if searchable {
			q := sanitizeSingleRow(query)
			if q == "" {
				out = append(out, s.dialogRow(fgHex(s.theme.TextMuted)+bgHex(bg)+"Type to filter…"+ansiReset, inset, innerW))
			} else {
				out = append(out, s.dialogRow(fgHex(s.theme.Text)+bgHex(bg)+"> "+q+fgHex("#080808")+bgHex(s.theme.Primary)+" "+ansiReset, inset, innerW))
			}
		}
	}
	if strings.TrimSpace(sel.Confirm) != "" {
		for _, cl := range wrapPlain(strings.ReplaceAll(sel.Confirm, "\r\n", "\n"), innerW) {
			out = append(out, s.dialogRow(ansiBold+fgHex(s.theme.Warning)+bgHex(bg)+sanitizeTerminalLine(cl)+ansiReset, inset, innerW))
		}
	}
	if strings.TrimSpace(sel.Status) != "" {
		out = append(out, s.dialogRow(fgHex(s.theme.Info)+bgHex(bg)+sanitizeSingleRow(sel.Status)+ansiReset, inset, innerW))
	}
	out = append(out, s.dialogRow("", inset, innerW))

	if sel.Loading {
		out = append(out, s.dialogRow(fgHex(s.theme.TextMuted)+bgHex(bg)+"Loading…"+ansiReset, inset, innerW))
	} else if len(items) == 0 && strings.TrimSpace(sel.Confirm) == "" {
		out = append(out, s.dialogRow(fgHex(s.theme.TextMuted)+bgHex(bg)+"No items"+ansiReset, inset, innerW))
	} else if len(items) > 0 {
		maxItems := 14
		if !themePicker {
			maxItems = 10
		}
		selIdx := 0
		for i, item := range items {
			if item.ID == selectedID {
				selIdx = i
				break
			}
		}
		start, end := modalWindowBounds(len(items), selIdx, maxItems)
		if !themePicker && start > 0 {
			out = append(out, s.dialogRow(fgHex(s.theme.TextMuted)+bgHex(bg)+fmt.Sprintf("↑ %d more", start)+ansiReset, inset, innerW))
		}
		for i := start; i < end; i++ {
			item := items[i]
			indent := ""
			if item.Depth > 0 {
				d := item.Depth
				if d > 6 {
					d = 6
				}
				indent = strings.Repeat("  ", d)
			}
			mark := ""
			if item.Checked {
				mark = "✓ "
			}
			label := sanitizeSingleRow(item.Label)
			detail := sanitizeSingleRow(item.Detail)
			isSelected := item.ID == selectedID
			if themePicker {
				isCurrent := strings.EqualFold(label, s.theme.Name)
				if isSelected {
					if isCurrent {
						marker := fgHex(s.theme.Secondary) + bgHex(selBg) + "▪" + fgHex(s.theme.Text) + " " + ansiReset
						line := fgHex(s.theme.Text) + bgHex(selBg) + label + ansiReset
						out = append(out, s.dialogSelectedRowWithPrefix(marker, line, inset, innerW))
					} else {
						line := fgHex(s.theme.Text) + bgHex(selBg) + label + ansiReset
						out = append(out, s.dialogSelectedRow(line, inset, innerW))
					}
				} else {
					if isCurrent {
						marker := bgHex(bg) + strings.Repeat(" ", max(0, inset-2)) + fgHex(s.theme.Secondary) + "▪" + fgHex(s.theme.Text) + " " + ansiReset
						out = append(out, marker+padRightBg(fgHex(s.theme.Text)+bgHex(bg)+label+ansiReset, bg, innerW)+bgHex(bg)+strings.Repeat(" ", inset)+ansiReset)
					} else {
						line := fgHex(s.theme.Text) + bgHex(bg) + label + ansiReset
						out = append(out, s.dialogRow(line, inset, innerW))
					}
				}
				continue
			}
			if isSelected {
				line := " " + fgHex(s.theme.Text) + bgHex(selBg) + ansiBold + indent + mark + label + ansiReset
				if detail != "" {
					line += fgHex(s.theme.TextMuted) + bgHex(selBg) + "  " + detail + ansiReset
				}
				out = append(out, s.dialogSelectedRow(line, inset, innerW))
			} else {
				line := " " + fgHex(s.theme.Text) + bgHex(bg) + indent + mark + label + ansiReset
				if detail != "" {
					line += fgHex(s.theme.TextMuted) + bgHex(bg) + "  " + detail + ansiReset
				}
				out = append(out, s.dialogRow(line, inset, innerW))
			}
		}
		if !themePicker && end < len(items) {
			out = append(out, s.dialogRow(fgHex(s.theme.TextMuted)+bgHex(bg)+fmt.Sprintf("↓ %d more", len(items)-end)+ansiReset, inset, innerW))
		}
	}
	out = append(out, s.dialogRow("", inset, innerW))
	if !themePicker {
		hint := "enter select · esc close"
		if strings.TrimSpace(sel.Confirm) != "" {
			hint = "enter confirm · esc cancel"
		} else if len(sel.Tabs) > 0 {
			hint = "tab switch · enter select · esc close"
		}
		out = append(out, s.dialogRow(fgHex(s.theme.TextMuted)+bgHex(bg)+hint+ansiReset, inset, innerW))
		out = append(out, s.dialogRow("", inset, innerW))
	}
	return out
}

func (s *session) renderSettingsModalLocked(set fe.Settings, cols int) []string {
	_, inset, innerW := dialogDimensions(cols, 64)
	bg := s.theme.BackgroundPanel
	selBg := s.theme.selectionBg()

	var out []string
	out = append(out, s.dialogRow("", inset, innerW))
	out = append(out, s.dialogHeaderRow("Settings", inset, innerW))
	if set.Searchable {
		q := sanitizeSingleRow(set.Query)
		if q == "" {
			out = append(out, s.dialogRow(fgHex(s.theme.TextMuted)+bgHex(bg)+"Type to filter…"+ansiReset, inset, innerW))
		} else {
			out = append(out, s.dialogRow(fgHex(s.theme.Text)+bgHex(bg)+"> "+q+fgHex("#080808")+bgHex(s.theme.Primary)+" "+ansiReset, inset, innerW))
		}
	}
	out = append(out, s.dialogRow("", inset, innerW))

	maxItems := 12
	selIdx := 0
	var selectedDesc string
	for i, item := range set.Items {
		if item.ID == set.Selected {
			selIdx = i
			selectedDesc = item.Description
			break
		}
	}
	start, end := modalWindowBounds(len(set.Items), selIdx, maxItems)
	if start > 0 {
		out = append(out, s.dialogRow(fgHex(s.theme.TextMuted)+bgHex(bg)+fmt.Sprintf("↑ %d more", start)+ansiReset, inset, innerW))
	}
	for i := start; i < end; i++ {
		item := set.Items[i]
		val := sanitizeSingleRow(item.Value)
		if item.Submenu {
			val = "›"
		}
		label := sanitizeSingleRow(item.Label)
		if item.ID == set.Selected {
			line := " " + fgHex(s.theme.Text) + bgHex(selBg) + ansiBold + label + ansiReset +
				fgHex(s.theme.TextMuted) + bgHex(selBg) + "  " + val + ansiReset
			out = append(out, s.dialogSelectedRow(line, inset, innerW))
		} else {
			line := " " + fgHex(s.theme.Text) + bgHex(bg) + label + "  " + fgHex(s.theme.TextMuted) + val + ansiReset
			out = append(out, s.dialogRow(line, inset, innerW))
		}
	}
	if end < len(set.Items) {
		out = append(out, s.dialogRow(fgHex(s.theme.TextMuted)+bgHex(bg)+fmt.Sprintf("↓ %d more", len(set.Items)-end)+ansiReset, inset, innerW))
	}
	if strings.TrimSpace(selectedDesc) != "" {
		out = append(out, s.dialogRow("", inset, innerW))
		for _, dl := range wrapPlain(strings.ReplaceAll(selectedDesc, "\r\n", "\n"), innerW) {
			out = append(out, s.dialogRow(fgHex(s.theme.TextMuted)+bgHex(bg)+sanitizeTerminalLine(dl)+ansiReset, inset, innerW))
		}
	}
	out = append(out, s.dialogRow("", inset, innerW))
	out = append(out, s.dialogRow(fgHex(s.theme.TextMuted)+bgHex(bg)+"enter toggle · esc close"+ansiReset, inset, innerW))
	out = append(out, s.dialogRow("", inset, innerW))
	return out
}

func (s *session) renderOverlayModalLocked(ov fe.Overlay, cols int) []string {
	maxW := ov.Width + 6
	if maxW < 40 {
		maxW = 40
	}
	_, inset, innerW := dialogDimensions(cols, maxW)
	out := make([]string, 0, len(ov.Lines)+2)
	out = append(out, s.dialogRow("", inset, innerW))
	for _, l := range ov.Lines {
		out = append(out, s.dialogRow(l, inset, innerW))
	}
	out = append(out, s.dialogRow("", inset, innerW))
	return out
}

func (s *session) renderCommandPaletteModalLocked(cols int) []string {
	_, inset, innerW := dialogDimensions(cols, 60)
	bg := s.theme.BackgroundPanel
	selBg := s.theme.selectionBg()

	items := s.filteredPaletteItemsLocked()
	var out []string
	out = append(out, s.dialogRow("", inset, innerW))

	// Header: Search commands (or typed query) on left, `esc` on right.
	left := fgHex(s.theme.TextMuted) + bgHex(bg) + "Search commands" + ansiReset
	if s.paletteQuery != "" {
		left = fgHex(s.theme.Text) + bgHex(bg) + sanitizeSingleRow(s.paletteQuery) + fgHex("#080808") + bgHex(s.theme.Primary) + " " + ansiReset
	}
	right := fgHex(s.theme.TextMuted) + bgHex(bg) + "esc" + ansiReset
	gap := innerW - visibleWidth(left) - visibleWidth(right)
	if gap < 1 {
		gap = 1
	}
	out = append(out, s.dialogRow(left+bgHex(bg)+strings.Repeat(" ", gap)+ansiReset+right, inset, innerW))
	out = append(out, s.dialogRow("", inset, innerW))

	maxRows := s.rows/2 - 6
	if maxRows < 5 {
		maxRows = 5
	}
	if maxRows > 14 {
		maxRows = 14
	}
	if len(items) == 0 {
		out = append(out, s.dialogRow(fgHex(s.theme.TextMuted)+bgHex(bg)+"No matching commands"+ansiReset, inset, innerW))
	} else {
		selIdx := s.paletteIdx
		if selIdx < 0 || selIdx >= len(items) {
			selIdx = 0
		}
		type palRow struct {
			line   string
			isItem bool
			idx    int
		}
		var allRows []palRow
		selRow := 0
		lastCat := ""
		for i, it := range items {
			if s.paletteQuery == "" && it.Category != "" && it.Category != lastCat {
				if len(allRows) > 0 {
					allRows = append(allRows, palRow{line: s.dialogRow("", inset, innerW)})
				}
				allRows = append(allRows, palRow{line: s.dialogRow(ansiBold+fgHex(s.theme.TextMuted)+bgHex(bg)+it.Category+ansiReset, inset, innerW)})
				lastCat = it.Category
			}
			title := it.Title
			if title == "" {
				title = it.Command
			}
			rowBg := bg
			keyFg := s.theme.TextMuted
			if i == selIdx {
				rowBg = selBg
				keyFg = "#93a2b7"
				selRow = len(allRows)
			}
			titlePart := fgHex(s.theme.Text) + bgHex(rowBg) + title + ansiReset
			var line string
			rightText := it.Shortcut
			if s.paletteQuery != "" {
				if it.Category != "" && it.Shortcut != "" {
					rightText = it.Category + " · " + it.Shortcut
				} else if it.Category != "" {
					rightText = it.Category
				}
			}
			if rightText != "" {
				keyPart := fgHex(keyFg) + bgHex(rowBg) + rightText + ansiReset
				pad := innerW - visibleWidth(titlePart) - visibleWidth(keyPart)
				if pad < 1 {
					pad = 1
				}
				line = titlePart + bgHex(rowBg) + strings.Repeat(" ", pad) + ansiReset + keyPart
			} else {
				line = titlePart
			}
			rendered := s.dialogRow(line, inset, innerW)
			if i == selIdx {
				rendered = s.dialogSelectedRow(line, inset, innerW)
			}
			allRows = append(allRows, palRow{line: rendered, isItem: true, idx: i})
		}
		startRow := 0
		if len(allRows) > maxRows {
			startRow = selRow - maxRows/2
			if startRow < 0 {
				startRow = 0
			}
			if startRow+maxRows > len(allRows) {
				startRow = len(allRows) - maxRows
			}
		}
		endRow := startRow + maxRows
		if endRow > len(allRows) {
			endRow = len(allRows)
		}
		for r := startRow; r < endRow; r++ {
			out = append(out, allRows[r].line)
		}
	}

	out = append(out, s.dialogRow("", inset, innerW))
	return out
}

func (s *session) renderHelpModalLocked(cols int) []string {
	w := 60
	if cols-4 < w {
		w = cols - 4
	}
	if w < 24 {
		w = 24
	}
	inset := 3
	innerW := w - inset*2
	if innerW < 12 {
		inset = 1
		innerW = w - 2
	}
	bg := s.theme.BackgroundPanel
	var out []string
	out = append(out, s.dialogRow("", inset, innerW))
	left := ansiBold + fgHex(s.theme.Text) + bgHex(bg) + "Help" + ansiReset
	right := fgHex(s.theme.TextMuted) + bgHex(bg) + "esc/enter" + ansiReset
	gap := innerW - visibleWidth(left) - visibleWidth(right)
	if gap < 1 {
		gap = 1
	}
	out = append(out, s.dialogRow(left+bgHex(bg)+strings.Repeat(" ", gap)+ansiReset+right, inset, innerW))
	out = append(out, s.dialogRow("", inset, innerW))
	out = append(out, s.dialogRow(fgHex(s.theme.TextMuted)+bgHex(bg)+"Press ctrl+p to see all available actions and commands"+ansiReset, inset, innerW))
	out = append(out, s.dialogRow(fgHex(s.theme.TextMuted)+bgHex(bg)+"in any context."+ansiReset, inset, innerW))
	out = append(out, s.dialogRow("", inset, innerW))
	out = append(out, s.dialogRow("", inset, innerW))
	okBtn := fgHex(s.theme.Text) + bgHex(bg) + "ok " + fgHex(s.theme.TextMuted) + "enter" + ansiReset
	okPad := innerW - visibleWidth(okBtn)
	if okPad < 0 {
		okPad = 0
	}
	out = append(out, s.dialogRow(bgHex(bg)+strings.Repeat(" ", okPad)+ansiReset+okBtn, inset, innerW))
	out = append(out, s.dialogRow("", inset, innerW))
	return out
}

func overlayCenteredPos(totalRows int, modal []string, cols int) (startR, padL int) {
	if len(modal) == 0 {
		return 0, 0
	}
	outLen := totalRows
	if outLen < len(modal) {
		outLen = len(modal)
	}
	// Position at top = rows/4 (matching OpenCode dialog.tsx:67) when it fits, else center.
	startR = (outLen + 2) / 4
	if startR+len(modal) > outLen {
		startR = (outLen - len(modal)) / 2
	}
	if startR < 0 {
		startR = 0
	}
	modalW := visibleWidth(modal[0])
	if cols > modalW {
		padL = (cols - modalW) / 2
	}
	return startR, padL
}

func overlayCentered(base, modal []string, cols int) []string {
	if len(modal) == 0 {
		return base
	}
	out := make([]string, len(base))
	copy(out, base)
	for len(out) < len(modal) {
		out = append(out, "")
	}
	startR, padL := overlayCenteredPos(len(out), modal, cols)
	prefix := strings.Repeat(" ", padL)
	for i, ml := range modal {
		r := startR + i
		if r < len(out) {
			out[r] = prefix + ml
		}
	}
	return out
}

func formatTokens(n int) string {
	if n >= 1_000_000 {
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	}
	if n >= 1_000 {
		return fmt.Sprintf("%.1fK", float64(n)/1_000)
	}
	return fmt.Sprintf("%d", n)
}

func truncateLeft(s string, maxCols int) string {
	if maxCols <= 0 {
		return ""
	}
	rs := []rune(s)
	if len(rs) <= maxCols {
		return s
	}
	if maxCols == 1 {
		return "…"
	}
	return "…" + string(rs[len(rs)-(maxCols-1):])
}

// abbreviateHomePath replaces a leading user home directory with `~`
// matching OpenCode v2.4.3 util/path-format.ts:abbreviateHome.
func abbreviateHomePath(p string) string {
	if p == "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	home = filepath.Clean(home)
	clean := filepath.Clean(p)
	if clean == home {
		return "~"
	}
	if strings.HasPrefix(clean, home+string(filepath.Separator)) {
		rel := strings.TrimPrefix(clean, home+string(filepath.Separator))
		return "~/" + filepath.ToSlash(rel)
	}
	return p
}

// truncateFilePath ports OpenCode v2.4.3 packages/tui/src/ui/file-path.tsx:truncateFilePath.
// It preserves the root (`/`), prepends `…/`, keeps as many trailing path segments as fit,
// and abbreviates the next partially-fitting parent segment with `<prefix>…`.
func truncateFilePath(value string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	if visibleWidth(value) <= maxWidth {
		return value
	}
	sep := "/"
	root := ""
	if strings.HasPrefix(value, "/") {
		root = "/"
	} else if len(value) >= 3 && ((value[0] >= 'A' && value[0] <= 'Z') || (value[0] >= 'a' && value[0] <= 'z')) && value[1] == ':' && (value[2] == '\\' || value[2] == '/') {
		sep = string(value[2])
		root = value[:3]
	}
	source := value[len(root):]
	rawParts := strings.Split(source, sep)
	segments := make([]string, 0, len(rawParts))
	for _, seg := range rawParts {
		if seg != "" {
			segments = append(segments, seg)
		}
	}
	if len(segments) < 2 {
		basename := value
		if len(segments) == 1 {
			basename = segments[0]
		}
		rootW := visibleWidth(root)
		if rootW >= maxWidth {
			return takeRunesStart(root, maxWidth)
		}
		return root + truncateBasename(basename, maxWidth-rootW)
	}

	basename := segments[len(segments)-1]
	prefix := root + "…" + sep
	basenameBudget := maxWidth - visibleWidth(prefix)
	if basenameBudget <= 0 {
		return takeRunesStart(prefix, maxWidth)
	}
	compact := truncateBasename(basename, basenameBudget)
	if compact != basename {
		return prefix + compact
	}

	selected := []string{basename}
	sepW := visibleWidth(sep)
	w := visibleWidth(prefix + basename)
	for i := len(segments) - 2; i >= 0; i-- {
		seg := segments[i]
		next := visibleWidth(seg) + sepW
		if w+next > maxWidth {
			avail := maxWidth - w - sepW
			if avail > 1 {
				selected = append([]string{takeRunesStart(seg, avail-1) + "…"}, selected...)
			}
			break
		}
		selected = append([]string{seg}, selected...)
		w += next
	}
	return prefix + strings.Join(selected, sep)
}

func truncateBasename(value string, maxWidth int) string {
	if visibleWidth(value) <= maxWidth {
		return value
	}
	if maxWidth <= 1 {
		return takeRunesStart("…", maxWidth)
	}
	dot := strings.LastIndex(value, ".")
	ext := ""
	if dot > 0 {
		ext = value[dot:]
	}
	extW := visibleWidth(ext)
	if extW >= maxWidth {
		return "…" + takeRunesEnd(ext, maxWidth-1)
	}
	stem := value
	if ext != "" {
		stem = value[:dot]
	}
	return takeRunesStart(stem, maxWidth-extW-1) + "…" + ext
}

func takeRunesStart(value string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	var b strings.Builder
	w := 0
	for _, r := range value {
		rw := runeWidth(r)
		if w+rw > maxWidth {
			break
		}
		b.WriteRune(r)
		w += rw
	}
	return b.String()
}

func takeRunesEnd(value string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	rs := []rune(value)
	var kept []rune
	w := 0
	for i := len(rs) - 1; i >= 0; i-- {
		rw := runeWidth(rs[i])
		if w+rw > maxWidth {
			break
		}
		kept = append(kept, rs[i])
		w += rw
	}
	for i, j := 0, len(kept)-1; i < j; i, j = i+1, j-1 {
		kept[i], kept[j] = kept[j], kept[i]
	}
	return string(kept)
}

// Keep utf16 import used for UTF-16 helpers if needed by tests.
var _ = utf16.Encode

// sanitizeTerminalLine replaces tabs with 4 spaces, drops CR, and escapes C0/C1
// control bytes (including ESC) so untrusted tool output, diffs, and code blocks
// cannot inject escape sequences or corrupt frame width.
func sanitizeTerminalLine(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\t':
			b.WriteString("    ")
		case r == '\r':
			continue
		case r < 0x20 || (r >= 0x7f && r <= 0x9f):
			fmt.Fprintf(&b, "\\x%02x", r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// sanitizeSingleRow collapses newlines/carriage returns to spaces, tabs to two spaces,
// and escapes C0/C1 control characters so single-row headers/commands/prompts never
// inject raw newlines or escape sequences into a frame row.
func sanitizeSingleRow(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	prevSpace := false
	for _, r := range s {
		switch {
		case r == '\r' || r == '\n':
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
		case r == '\t':
			b.WriteString("  ")
			prevSpace = true
		case r < 0x20 || (r >= 0x7f && r <= 0x9f):
			fmt.Fprintf(&b, "\\x%02x", r)
			prevSpace = false
		default:
			b.WriteRune(r)
			prevSpace = r == ' '
		}
	}
	return strings.TrimSpace(b.String())
}
