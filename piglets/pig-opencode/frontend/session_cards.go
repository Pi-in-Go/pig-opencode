package frontend

import (
	"fmt"
	"strings"

	fe "github.com/MichaelKinsy/PiG/extensions/sdk/frontend"
	"github.com/MichaelKinsy/PiG/extensions/sdk/tui"
)

// permissionCardState tracks the inline PermissionPrompt card interaction state
// (mirroring OpenCode v2.4.3 packages/tui/src/routes/session/permission.tsx).
type permissionCardState struct {
	formID     string
	optionIdx  int    // 0=once, 1=always (if present), last=reject
	stage      string // "permission" | "reject"
	rejectText string
	fullscreen bool
}

// isPermissionFormCard reports whether a FormCard is an OpenCode PermissionPrompt
// emitted by the extension (Title == "Permission required" or section ID "opencode-permission").
func isPermissionFormCard(card fe.FormCard) bool {
	if strings.EqualFold(strings.TrimSpace(card.Title), "Permission required") {
		return true
	}
	if len(card.Sections) > 0 && card.Sections[0].ID == "opencode-permission" {
		return true
	}
	return false
}

// permissionOption describes one choice on the PermissionPrompt card.
type permissionOption struct {
	value       string // "once" | "always" | "reject"
	label       string // "Allow once" | "Allow always" | "Reject"
	description string // rule preview for "always"
}

func permissionCardOptions(card fe.FormCard) []permissionOption {
	for _, sec := range card.Sections {
		for _, f := range sec.Fields {
			if f.ID == "decision" && len(f.Options) > 0 {
				opts := make([]permissionOption, 0, len(f.Options))
				for _, o := range f.Options {
					lbl := o.Label
					if lbl == "" {
						switch o.Value {
						case "once":
							lbl = "Allow once"
						case "always":
							lbl = "Allow always"
						case "reject":
							lbl = "Reject"
						default:
							lbl = o.Value
						}
					}
					opts = append(opts, permissionOption{
						value:       o.Value,
						label:       lbl,
						description: o.Description,
					})
				}
				return opts
			}
		}
	}
	return []permissionOption{
		{value: "once", label: "Allow once"},
		{value: "always", label: "Allow always"},
		{value: "reject", label: "Reject"},
	}
}

func permissionCardActionAndPattern(card fe.FormCard) (action, pattern, icon string) {
	if len(card.Sections) > 0 {
		action = strings.TrimSpace(card.Sections[0].Title)
		pattern = strings.TrimSpace(card.Sections[0].Description)
	}
	switch strings.ToLower(action) {
	case "edit", "patch":
		icon = "←"
	case "write":
		icon = "#"
	case "shell", "bash":
		icon = "$"
	case "read":
		icon = "→"
	case "glob", "grep":
		icon = "✱"
	case "webfetch":
		icon = "%"
	case "websearch":
		icon = "◈"
	case "external_directory":
		icon = "📁"
	default:
		icon = "△"
	}
	return action, pattern, icon
}

func (s *session) ensurePermissionCardStateLocked(card fe.FormCard) {
	if s.permCard.formID != card.FormID {
		s.permCard = permissionCardState{
			formID: card.FormID,
			stage:  "permission",
		}
	}
	opts := permissionCardOptions(card)
	if s.permCard.optionIdx < 0 {
		s.permCard.optionIdx = 0
	}
	if s.permCard.optionIdx >= len(opts) {
		s.permCard.optionIdx = len(opts) - 1
	}
}

func (s *session) handlePermissionCardInputLocked(card fe.FormCard, data string) (bool, *fe.FormSubmit) {
	s.ensurePermissionCardStateLocked(card)
	opts := permissionCardOptions(card)

	// RejectPrompt sub-stage: free-text feedback before rejecting.
	if s.permCard.stage == "reject" {
		if tui.MatchesKey(data, tui.Key.Escape) {
			s.permCard.stage = "permission"
			s.permCard.rejectText = ""
			return true, nil
		}
		if tui.MatchesKey(data, tui.Key.Ctrl("c")) {
			if s.permCard.rejectText != "" {
				s.permCard.rejectText = ""
				return true, nil
			}
			s.permCard.stage = "permission"
			return true, nil
		}
		if tui.MatchesKey(data, tui.Key.Enter) || data == "\n" {
			reason := strings.TrimSpace(s.permCard.rejectText)
			s.permCard = permissionCardState{}
			vals := map[string]any{"decision": "reject"}
			if reason != "" {
				vals["reason"] = reason
			}
			return true, &fe.FormSubmit{
				FormID:    card.FormID,
				Submitted: true,
				Values:    vals,
			}
		}
		if tui.MatchesKey(data, tui.Key.Backspace) || data == "\x7f" || data == "\b" {
			rs := []rune(s.permCard.rejectText)
			if len(rs) > 0 {
				s.permCard.rejectText = string(rs[:len(rs)-1])
			}
			return true, nil
		}
		if len(data) > 0 && !strings.HasPrefix(data, "\x1b") && data[0] >= 0x20 {
			s.permCard.rejectText += data
			return true, nil
		}
		return true, nil
	}

	// Permission stage navigation: h/l/left/right/tab/shift+tab, f fullscreen, Enter confirm, Esc reject, r reject-with-reason.
	switch {
	case tui.MatchesKey(data, tui.Key.Left) || data == "h" || tui.MatchesKey(data, tui.Key.Shift(tui.Key.Tab)):
		if s.permCard.optionIdx > 0 {
			s.permCard.optionIdx--
		} else {
			s.permCard.optionIdx = len(opts) - 1
		}
		return true, nil
	case tui.MatchesKey(data, tui.Key.Right) || data == "l" || tui.MatchesKey(data, tui.Key.Tab):
		s.permCard.optionIdx = (s.permCard.optionIdx + 1) % len(opts)
		return true, nil
	case data == "f" || data == "F":
		s.permCard.fullscreen = !s.permCard.fullscreen
		return true, nil
	case data == "r" || data == "R":
		// Open RejectPrompt sub-stage to type feedback for the model.
		s.permCard.stage = "reject"
		return true, nil
	case tui.MatchesKey(data, tui.Key.Escape):
		s.permCard = permissionCardState{}
		return true, &fe.FormSubmit{
			FormID:    card.FormID,
			Submitted: true,
			Values:    map[string]any{"decision": "reject"},
		}
	case tui.MatchesKey(data, tui.Key.Enter) || data == "\n":
		choice := opts[s.permCard.optionIdx].value
		s.permCard = permissionCardState{}
		return true, &fe.FormSubmit{
			FormID:    card.FormID,
			Submitted: true,
			Values:    map[string]any{"decision": choice},
		}
	case len(data) == 1 && data[0] >= '1' && data[0] <= '9':
		idx := int(data[0] - '1')
		if idx < len(opts) {
			choice := opts[idx].value
			s.permCard = permissionCardState{}
			return true, &fe.FormSubmit{
				FormID:    card.FormID,
				Submitted: true,
				Values:    map[string]any{"decision": choice},
			}
		}
		return true, nil
	}
	return true, nil
}

// renderPermissionCardLocked draws OpenCode v2.4.3's inline PermissionPrompt card
// (or RejectPrompt sub-stage when rejecting with feedback).
func (s *session) renderPermissionCardLocked(card fe.FormCard, width int) []string {
	s.ensurePermissionCardStateLocked(card)
	if width < 20 {
		width = 20
	}
	bg := s.theme.BackgroundPanel
	innerW := width - 2
	if innerW < 10 {
		innerW = 10
	}

	// RejectPrompt sub-stage: red-bordered card with feedback textarea.
	if s.permCard.stage == "reject" {
		bd := s.theme.Error
		bar := fgHex(bd) + bgHex(bg) + "┃" + ansiReset
		row := func(content string) string {
			return bar + bgHex(bg) + " " + ansiReset + padRightBg(content, bg, innerW)
		}
		placeholder := "Tell OpenCode what to do differently"
		val := sanitizeSingleRow(s.permCard.rejectText)
		cursor := fgHex("#080808") + bgHex(s.theme.Primary) + " " + ansiReset
		inputLine := fgHex(s.theme.Text) + bgHex(s.theme.BackgroundElement) + " " + val + cursor
		if val == "" {
			inputLine = fgHex(s.theme.TextMuted) + bgHex(s.theme.BackgroundElement) + " " + placeholder + " " + cursor
		}
		return []string{
			row(ansiBold + fgHex(s.theme.Error) + bgHex(bg) + "✗ Reject permission" + ansiReset),
			bar + bgHex(s.theme.BackgroundElement) + " " + ansiReset + padRightBg(inputLine, s.theme.BackgroundElement, innerW),
			row(fgHex(s.theme.Text) + bgHex(bg) + "enter " + fgHex(s.theme.TextMuted) + "confirm  " +
				fgHex(s.theme.Text) + "esc " + fgHex(s.theme.TextMuted) + "cancel" + ansiReset),
		}
	}

	opts := permissionCardOptions(card)
	action, pattern, icon := permissionCardActionAndPattern(card)
	bd := s.theme.Secondary
	bar := fgHex(bd) + bgHex(bg) + "┃" + ansiReset
	// Upstream permission.tsx:525 outer box has paddingLeft=1, inner header/body have paddingLeft=1 => 2 spaces after ┃.
	row := func(content string) string {
		return bar + bgHex(bg) + "  " + ansiReset + padRightBg(content, bg, innerW-1)
	}
	rowWithBg := func(lineBg string) string {
		return fgHex(bd) + bgHex(lineBg) + "┃" + ansiReset + bgHex(lineBg) + "  " + ansiReset
	}

	var out []string
	// Top padding row inside card (upstream permission.tsx:525 paddingTop={1}).
	out = append(out, row(""))
	// Header: `△ Permission required` (upstream permission.tsx:206 hides the action subtitle for shell).
	out = append(out, row(fgHex(s.theme.Warning)+bgHex(bg)+"△ "+fgHex(s.theme.Text)+"Permission required"+ansiReset))
	if action != "" && !strings.EqualFold(action, "shell") && !strings.EqualFold(action, "bash") {
		sub := "  " + fgHex(s.theme.TextMuted) + bgHex(bg) + icon + " " + fgHex(s.theme.Text) + sanitizeSingleRow(action) + ansiReset
		out = append(out, row(sub))
	}
	// Gap between header and body (upstream permission.tsx:525 gap={1}).
	out = append(out, row(""))
	// Body: when focused on "always", show permissionAlwaysLines rule preview;
	// otherwise show EditBody diff preview (if diff present) or pattern lines.
	selectedOpt := opts[s.permCard.optionIdx]
	if selectedOpt.value == "always" {
		out = append(out, row(fgHex(s.theme.TextMuted)+bgHex(bg)+"This will always allow the following patterns for this project."+ansiReset))
		rulePreview := selectedOpt.description
		if rulePreview == "" {
			rulePreview = pattern
		}
		if rulePreview == "" {
			rulePreview = action + " *"
		}
		for _, rp := range strings.Split(rulePreview, ",") {
			rp = strings.TrimSpace(rp)
			if rp == "" {
				continue
			}
			out = append(out, row(""))
			out = append(out, row(fgHex(s.theme.Text)+bgHex(bg)+"- "+sanitizeSingleRow(rp)+ansiReset))
		}
	} else if pattern != "" {
		if strings.Contains(pattern, "@@") || strings.Contains(pattern, "\n+") || strings.Contains(pattern, "\n-") {
			useSplit := s.diffViewMode == "split" || (s.diffViewMode != "unified" && s.cols > 120)
			out = append(out, s.renderPatchDiffLocked(pattern, "", innerW-1, useSplit, s.permCard.fullscreen, rowWithBg)...)
		} else if strings.EqualFold(action, "external_directory") {
			out = append(out, row(fgHex(s.theme.TextMuted)+bgHex(bg)+"Patterns"+ansiReset))
			for _, pl := range strings.Split(strings.ReplaceAll(pattern, "\r\n", "\n"), "\n") {
				if strings.TrimSpace(pl) != "" {
					out = append(out, row(fgHex(s.theme.Text)+bgHex(bg)+sanitizeSingleRow(pl)+ansiReset))
				}
			}
		} else {
			for _, pl := range strings.Split(strings.ReplaceAll(pattern, "\r\n", "\n"), "\n") {
				if strings.TrimSpace(pl) != "" {
					prefix := ""
					if strings.EqualFold(action, "shell") || strings.EqualFold(action, "bash") {
						prefix = "$ "
					}
					out = append(out, row(fgHex(s.theme.Text)+bgHex(bg)+prefix+sanitizeSingleRow(pl)+ansiReset))
				}
			}
		}
	}

	// Bottom padding of body (paddingBottom=1) + top padding of footer bar (paddingTop=1)
	// (upstream permission.tsx:525,545).
	out = append(out, row(""))
	footerBg := bg
	out = append(out, rowWithBg(footerBg)+padRightBg("", footerBg, innerW-1))

	// Horizontal option pills + right-aligned hints on one row when wide (upstream permission.tsx:541-613).
	var pillParts []string
	for i, opt := range opts {
		lbl := opt.label
		if opt.value == "always" && strings.EqualFold(lbl, "Allow always") {
			lbl = "Always allow"
		}
		if i == s.permCard.optionIdx {
			pillBg := s.theme.Secondary
			if opt.value == "reject" {
				pillBg = s.theme.Error
			} else if opt.value == "always" {
				pillBg = s.theme.Warning
			}
			pillParts = append(pillParts, fgHex("#080808")+bgHex(pillBg)+ansiBold+" "+lbl+" "+ansiReset)
		} else {
			pillParts = append(pillParts, fgHex(s.theme.TextMuted)+bgHex(s.theme.BackgroundElement)+" "+lbl+" "+ansiReset)
		}
	}
	pills := strings.Join(pillParts, bgHex(footerBg)+" ")
	hints := fgHex(s.theme.Text) + bgHex(footerBg) + "ctrl+f " + fgHex(s.theme.TextMuted) + "fullscreen  " +
		fgHex(s.theme.Text) + "⇆ " + fgHex(s.theme.TextMuted) + "select  " +
		fgHex(s.theme.Text) + "enter " + fgHex(s.theme.TextMuted) + "confirm" + ansiReset
	if s.cols > 0 && s.cols < 80 {
		out = append(out, rowWithBg(footerBg)+padRightBg(pills, footerBg, innerW-1))
		out = append(out, rowWithBg(footerBg)+padRightBg(hints, footerBg, innerW-1))
	} else {
		pw := visibleWidth(pills)
		hw := visibleWidth(hints)
		gap := (innerW - 1) - pw - hw
		if gap < 2 {
			gap = 2
		}
		// Upstream permission.tsx:546 paddingLeft={2} puts pills at col 3 (┃ + 2 spaces + pill's leading space).
		combined := pills + bgHex(footerBg) + strings.Repeat(" ", gap) + hints
		out = append(out, rowWithBg(footerBg)+padRightBg(clipANSI(combined, innerW+1), footerBg, innerW-1))
	}
	// Bottom padding of footer bar (upstream permission.tsx:548 paddingBottom={1}).
	out = append(out, rowWithBg(footerBg)+padRightBg("", footerBg, innerW-1))
	return out
}

// findMatch locates one case-insensitive match inside the rendered transcript.
type findMatch struct {
	lineIdx int // index in transcriptLines
	colByte int // byte offset in plain stripped line
	length  int // byte length of match in plain line
}

// findState holds the incremental Find-in-session state (mirroring OpenCode find-view.tsx).
type findState struct {
	open    bool
	query   string
	matches []findMatch
	current int // 0-based index into matches
}

// recomputeFindMatchesLocked scans plain transcript lines for case-insensitive occurrences
// of s.find.query and clamps s.find.current.
func (s *session) recomputeFindMatchesLocked(transcriptLines []string) {
	q := strings.ToLower(s.find.query)
	if !s.find.open || q == "" {
		s.find.matches = nil
		s.find.current = 0
		return
	}
	var matches []findMatch
	qLen := len(q)
	for li, raw := range transcriptLines {
		plain := strings.ToLower(stripANSI(raw))
		off := 0
		for {
			idx := strings.Index(plain[off:], q)
			if idx < 0 {
				break
			}
			matches = append(matches, findMatch{
				lineIdx: li,
				colByte: off + idx,
				length:  qLen,
			})
			off += idx + qLen
		}
	}
	s.find.matches = matches
	if len(matches) == 0 {
		s.find.current = 0
	} else if s.find.current >= len(matches) {
		s.find.current = 0
	} else if s.find.current < 0 {
		s.find.current = len(matches) - 1
	}
}

// centerScrollOnCurrentFindMatchLocked adjusts s.scrollOffset so the current match line
// is centered inside the transcript viewport of height effectiveBudget.
func (s *session) centerScrollOnCurrentFindMatchLocked(totalLines, effectiveBudget int) {
	if !s.find.open || len(s.find.matches) == 0 || effectiveBudget <= 0 || totalLines <= effectiveBudget {
		return
	}
	m := s.find.matches[s.find.current]
	targetStart := m.lineIdx - effectiveBudget/2
	if targetStart < 0 {
		targetStart = 0
	}
	maxStart := totalLines - effectiveBudget
	if targetStart > maxStart {
		targetStart = maxStart
	}
	// scrollOffset is measured from the bottom: start = totalLines - scrollOffset - effectiveBudget.
	s.scrollOffset = maxStart - targetStart
}

// applyFindHighlightToLineLocked highlights all case-insensitive occurrences of query on a
// rendered transcript line, using find-current highlight for the active match and find-match
// highlight for other occurrences.
func (s *session) applyFindHighlightToLineLocked(line string, lineIdx int) string {
	if !s.find.open || s.find.query == "" || len(s.find.matches) == 0 {
		return line
	}
	// Collect matches on this line.
	var onLine []struct {
		start   int
		end     int
		current bool
	}
	for i, m := range s.find.matches {
		if m.lineIdx == lineIdx {
			onLine = append(onLine, struct {
				start   int
				end     int
				current bool
			}{
				start:   m.colByte,
				end:     m.colByte + m.length,
				current: i == s.find.current,
			})
		}
	}
	if len(onLine) == 0 {
		return line
	}

	v2 := s.theme.ExpandV2Tokens()
	matchBg := bgHex(v2.FindBgMatch)
	curBg := bgHex(v2.FindBgCurrent)
	curFg := fgHex(v2.FindTextCurrent)

	// Walk raw ANSI string tracking byte index into plain text.
	var b strings.Builder
	plainPos := 0
	mi := 0
	inHighlight := false
	for i := 0; i < len(line); {
		// Copy ANSI CSI escape sequences verbatim without advancing plainPos.
		if line[i] == '\x1b' && i+1 < len(line) && line[i+1] == '[' {
			j := i + 2
			for j < len(line) && !((line[j] >= 'A' && line[j] <= 'Z') || (line[j] >= 'a' && line[j] <= 'z')) {
				j++
			}
			if j < len(line) {
				j++
			}
			b.WriteString(line[i:j])
			// Re-apply active highlight if an ANSI reset occurred inside a match.
			if inHighlight && mi < len(onLine) {
				if onLine[mi].current {
					b.WriteString(curFg + curBg)
				} else {
					b.WriteString(matchBg)
				}
			}
			i = j
			continue
		}
		for mi < len(onLine) && plainPos >= onLine[mi].end {
			if inHighlight {
				b.WriteString(ansiReset + fgHex(s.theme.Text))
				inHighlight = false
			}
			mi++
		}
		if mi < len(onLine) && plainPos == onLine[mi].start && !inHighlight {
			if onLine[mi].current {
				b.WriteString(curFg + curBg)
			} else {
				b.WriteString(matchBg)
			}
			inHighlight = true
		}
		b.WriteByte(line[i])
		plainPos++
		i++
		if inHighlight && mi < len(onLine) && plainPos >= onLine[mi].end {
			b.WriteString(ansiReset + fgHex(s.theme.Text))
			inHighlight = false
			mi++
		}
	}
	if inHighlight {
		b.WriteString(ansiReset)
	}
	return b.String()
}

// handleFindBarInputLocked handles keyboard input while the inline FindBar is open.
func (s *session) handleFindBarInputLocked(data string) bool {
	if !s.find.open {
		return false
	}
	switch {
	case tui.MatchesKey(data, tui.Key.Escape):
		s.find.open = false
		return true
	case tui.MatchesKey(data, tui.Key.Shift(tui.Key.Enter)) || tui.MatchesKey(data, tui.Key.Up):
		if len(s.find.matches) > 0 {
			s.find.current--
			if s.find.current < 0 {
				s.find.current = len(s.find.matches) - 1
			}
			s.findNeedsCenter = true
		}
		return true
	case tui.MatchesKey(data, tui.Key.Enter) || data == "\n" || tui.MatchesKey(data, tui.Key.Down):
		if len(s.find.matches) > 0 {
			s.find.current = (s.find.current + 1) % len(s.find.matches)
			s.findNeedsCenter = true
		}
		return true
	case tui.MatchesKey(data, tui.Key.Backspace) || data == "\x7f" || data == "\b":
		rs := []rune(s.find.query)
		if len(rs) > 0 {
			s.find.query = string(rs[:len(rs)-1])
			s.find.current = 0
			s.findNeedsCenter = true
		}
		return true
	case tui.MatchesKey(data, tui.Key.Ctrl("u")):
		s.find.query = ""
		s.find.current = 0
		return true
	default:
		if len(data) > 0 && !strings.HasPrefix(data, "\x1b") && data[0] >= 0x20 {
			s.find.query += data
			s.find.current = 0
			s.findNeedsCenter = true
			return true
		}
	}
	return true
}

// renderFindBarWithCursorLocked draws OpenCode v2.4.3's inline FindBar in the prompt box's
// exact shape: left border `┃`, BackgroundElement fill, query input, `Find · <idx> of <count>`
// (or `No matches`), bottom lip `╹▀`, and right-aligned `enter next  shift+enter previous  esc close`.
func (s *session) renderFindBarWithCursorLocked(width int) ([]string, int, int) {
	if width < 16 {
		width = 16
	}
	padX := 2
	if width < 44 {
		padX = 1
	}
	innerW := width - 1 - padX*2
	if innerW < 4 {
		innerW = 4
	}
	bg := s.theme.BackgroundElement
	bd := s.theme.Border
	bar := fgHex(bd) + bgHex(bg) + "┃" + ansiReset
	padStr := bgHex(bg) + strings.Repeat(" ", padX) + ansiReset
	boxRow := func(content string) string {
		return bar + padStr + padRightBg(content, bg, innerW) + padStr
	}

	topRow := boxRow("")
	var inputRow string
	curCol := 1 + padX
	if s.find.query == "" {
		inputRow = boxRow(fgHex(s.theme.TextMuted) + bgHex(bg) + "Find in session..." + ansiReset)
	} else {
		q := sanitizeSingleRow(s.find.query)
		inputRow = boxRow(fgHex(s.theme.Text) + bgHex(bg) + q + ansiReset)
		curCol = 1 + padX + visibleWidth(q)
		if curCol > width-padX-1 {
			curCol = width - padX - 1
		}
	}

	metaText := fgHex(s.theme.Text) + bgHex(bg) + "Find" + ansiReset
	if s.find.query != "" {
		status := "No matches"
		if len(s.find.matches) > 0 {
			status = fmt.Sprintf("%d of %d", s.find.current+1, len(s.find.matches))
		}
		metaText += fgHex(s.theme.TextMuted) + bgHex(bg) + " · " + status + ansiReset
	}
	metaRow := boxRow(metaText)

	lipRow := fgHex(bd) + bgHex(s.theme.Background) + "╹" +
		fgHex(bg) + bgHex(s.theme.Background) + strings.Repeat("▀", width-1) + ansiReset

	var hints string
	if width >= 50 {
		hints = styleFg(s.theme.Text, "enter ") + styleFg(s.theme.TextMuted, "next  ") +
			styleFg(s.theme.Text, "shift+enter ") + styleFg(s.theme.TextMuted, "previous  ") +
			styleFg(s.theme.Text, "esc ") + styleFg(s.theme.TextMuted, "close")
	} else {
		hints = styleFg(s.theme.Text, "esc ") + styleFg(s.theme.TextMuted, "close")
	}
	hw := visibleWidth(hints)
	hPad := width - hw
	if hPad < 0 {
		hPad = 0
	}
	footerRow := strings.Repeat(" ", hPad) + hints

	lines := []string{
		topRow,
		inputRow,
		boxRow(""),
		metaRow,
		lipRow,
		footerRow,
	}
	return lines, 1, curCol
}

// renderRevertMessageCardLocked renders OpenCode v2.4.3's RevertMessage card
// (packages/tui/src/routes/session/index.tsx:2432-2513):
//
//	┃
//	┃  1 message reverted
//	┃  ctrl+x r or /redo to restore
//	┃
func (s *session) renderRevertMessageCardLocked(rev *opencodeRevertState, width int) []string {
	if rev == nil || rev.Count <= 0 || width < 10 {
		return nil
	}
	bg := s.theme.BackgroundPanel
	bd := s.theme.BackgroundPanel
	innerW := width - 5
	if innerW < 4 {
		innerW = 4
	}
	boxRow := func(content string) string {
		clipped := clipANSI(content, innerW)
		vis := visibleWidth(clipped)
		pad := innerW - vis
		if pad < 0 {
			pad = 0
		}
		return fgHex(bd) + bgHex(bg) + "┃" + ansiReset +
			bgHex(bg) + "  " + clipped + bgHex(bg) + strings.Repeat(" ", pad+2) + ansiReset
	}

	noun := "messages"
	if rev.Count == 1 {
		noun = "message"
	}
	header := fgHex(s.theme.TextMuted) + bgHex(bg) + fmt.Sprintf("%d %s reverted", rev.Count, noun) + ansiReset
	hint := fgHex(s.theme.Text) + bgHex(bg) + "ctrl+x r" + ansiReset +
		fgHex(s.theme.TextMuted) + bgHex(bg) + " or /redo to restore" + ansiReset

	lines := []string{
		boxRow(""),
		boxRow(header),
	}
	if len(rev.Files) > 0 {
		lines = append(lines, boxRow(""))
		for _, f := range rev.Files {
			stLabel := f.Status
			if stLabel == "" {
				stLabel = "modified"
			}
			row := fgHex(s.theme.TextMuted) + bgHex(bg) + stLabel + " " + ansiReset +
				fgHex(s.theme.Text) + bgHex(bg) + sanitizeSingleRow(f.File) + ansiReset
			if f.Additions > 0 {
				row += fgHex(s.theme.DiffAdded) + bgHex(bg) + fmt.Sprintf(" +%d", f.Additions) + ansiReset
			}
			if f.Deletions > 0 {
				row += fgHex(s.theme.DiffRemoved) + bgHex(bg) + fmt.Sprintf(" -%d", f.Deletions) + ansiReset
			}
			lines = append(lines, boxRow(row))
		}
		lines = append(lines, boxRow(""))
	}
	lines = append(lines, boxRow(hint), boxRow(""))
	return lines
}
