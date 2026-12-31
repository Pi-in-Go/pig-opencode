package frontend

import (
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	fe "github.com/Pi-in-Go/PiG/extensions/sdk/frontend"
	"github.com/Pi-in-Go/PiG/extensions/sdk/tui"
)

// sessionModalKind identifies one of the session-view native modals.
type sessionModalKind int

const (
	sessionModalNone sessionModalKind = iota
	sessionModalTimeline
	sessionModalMessageActions
	sessionModalExecuteDetail
	sessionModalQueuedPrompts
)

// transcriptUserMessage records a user message entry and its rendered start line
// so Timeline, Message Actions, and message-boundary navigation can jump to it.
type transcriptUserMessage struct {
	nodeID    string
	text      string
	lineIdx   int
	turnNum   int
	createdAt time.Time
}

// transcriptHitTarget maps a rendered transcript line range to an interactive action
// (group disclosure toggle, tool expand, execute detail dialog, or message actions dialog).
type transcriptHitTarget struct {
	startLine int
	endLine   int    // exclusive
	kind      string // "group" | "tool" | "execute" | "user_message"
	id        string
}

// sessionModalState holds state for the active session modal (Timeline, Message Actions,
// Execute Detail, or Queued Prompts).
type sessionModalState struct {
	kind       sessionModalKind
	query      string
	idx        int
	scrollOff  int
	targetID   string // nodeID of selected user message or execute tool card
	targetText string // plain text of selected user message
	copiedKind string // "code" | "output" for DialogExecute feedback
}

// openTimelineModalLocked opens OpenCode v2.4.3's DialogTimeline listing user messages
// in reverse chronological order with live transcript scroll preview on move.
func (s *session) openTimelineModalLocked() {
	s.sessionModal = sessionModalState{
		kind: sessionModalTimeline,
	}
	s.previewTimelineSelectionLocked()
}

// openMessageActionsModalLocked opens OpenCode v2.4.3's DialogMessage ("Message Actions")
// for the given user message nodeID & text.
func (s *session) openMessageActionsModalLocked(nodeID, text string) {
	s.sessionModal = sessionModalState{
		kind:       sessionModalMessageActions,
		targetID:   nodeID,
		targetText: text,
	}
}

// openExecuteDetailModalLocked opens OpenCode v2.4.3's DialogExecute for the given execute ToolCard.
func (s *session) openExecuteDetailModalLocked(nodeID string) {
	s.sessionModal = sessionModalState{
		kind:     sessionModalExecuteDetail,
		targetID: nodeID,
	}
}

// openQueuedPromptsModalLocked opens OpenCode v2.4.3's Queued Prompts DialogSelect.
func (s *session) openQueuedPromptsModalLocked() {
	s.sessionModal = sessionModalState{
		kind: sessionModalQueuedPrompts,
	}
}

func (s *session) filteredTimelineMessagesLocked() []transcriptUserMessage {
	q := strings.ToLower(strings.TrimSpace(s.sessionModal.query))
	var out []transcriptUserMessage
	// Reverse chronological order (newest first), matching dialog-timeline.tsx.
	for i := len(s.userMessages) - 1; i >= 0; i-- {
		um := s.userMessages[i]
		if q == "" || strings.Contains(strings.ToLower(um.text), q) {
			out = append(out, um)
		}
	}
	return out
}

func (s *session) previewTimelineSelectionLocked() {
	if s.sessionModal.kind != sessionModalTimeline {
		return
	}
	items := s.filteredTimelineMessagesLocked()
	if len(items) == 0 {
		return
	}
	idx := s.sessionModal.idx
	if idx < 0 {
		idx = 0
	}
	if idx >= len(items) {
		idx = len(items) - 1
	}
	s.scrollToTranscriptLineLocked(items[idx].lineIdx)
}

// scrollToTranscriptLineLocked scrolls the transcript viewport so targetLine is visible near the top.
func (s *session) scrollToTranscriptLineLocked(targetLine int) {
	if s.lastTranscriptTotal <= s.lastTranscriptBudget || s.lastTranscriptBudget <= 0 {
		s.scrollOffset = 0
		return
	}
	maxStart := s.lastTranscriptTotal - s.lastTranscriptBudget
	start := targetLine
	if start < 0 {
		start = 0
	}
	if start > maxStart {
		start = maxStart
	}
	s.scrollOffset = maxStart - start
}

// messageActionItem describes one action in DialogMessage.
type messageActionItem struct {
	id    string
	title string
	desc  string
}

var defaultMessageActions = []messageActionItem{
	{id: "message.jump", title: "Jump to", desc: "view message in session"},
	{id: "session.revert", title: "Revert", desc: "undo messages and file changes"},
	{id: "session.revert.keep-files", title: "Revert (keep files)", desc: "undo messages only"},
	{id: "message.copy", title: "Copy", desc: "message text to clipboard"},
	{id: "session.fork", title: "Fork", desc: "create a new session"},
}

func (s *session) filteredMessageActionsLocked() []messageActionItem {
	q := strings.ToLower(strings.TrimSpace(s.sessionModal.query))
	if q == "" {
		return defaultMessageActions
	}
	var out []messageActionItem
	for _, a := range defaultMessageActions {
		if strings.Contains(strings.ToLower(a.title), q) || strings.Contains(strings.ToLower(a.desc), q) {
			out = append(out, a)
		}
	}
	return out
}

// writeOSC52Clipboard writes text to the terminal clipboard via OSC 52.
func (s *session) writeOSC52ClipboardLocked(text string) {
	if s.env.Out == nil || text == "" {
		return
	}
	enc := base64.StdEncoding.EncodeToString([]byte(text))
	_, _ = fmt.Fprintf(s.env.Out, "\x1b]52;c;%s\x07", enc)
}

func (s *session) findToolCardByIDLocked(nodeID string) (fe.ToolCard, bool) {
	for _, tn := range s.mainNodes {
		if tn.id == nodeID {
			if tc, ok := tn.node.(fe.ToolCard); ok {
				return tc, true
			}
		}
	}
	return fe.ToolCard{}, false
}

// handleSessionModalInputLocked handles keyboard input while a session modal is open.
// Returns (handled, sendCmd, editDraft).
func (s *session) handleSessionModalInputLocked(data string) (handled bool, sendCmd string, editDraft string) {
	if s.sessionModal.kind == sessionModalNone {
		return false, "", ""
	}
	if tui.MatchesKey(data, tui.Key.Escape) {
		s.sessionModal = sessionModalState{}
		return true, "", ""
	}

	switch s.sessionModal.kind {
	case sessionModalTimeline:
		items := s.filteredTimelineMessagesLocked()
		switch {
		case tui.MatchesKey(data, tui.Key.Up) || tui.MatchesKey(data, tui.Key.Ctrl("p")):
			if s.sessionModal.idx > 0 {
				s.sessionModal.idx--
				s.previewTimelineSelectionLocked()
			}
			return true, "", ""
		case tui.MatchesKey(data, tui.Key.Down) || tui.MatchesKey(data, tui.Key.Ctrl("n")):
			if s.sessionModal.idx < len(items)-1 {
				s.sessionModal.idx++
				s.previewTimelineSelectionLocked()
			}
			return true, "", ""
		case tui.MatchesKey(data, tui.Key.Enter) || data == "\n":
			if len(items) > 0 && s.sessionModal.idx < len(items) {
				sel := items[s.sessionModal.idx]
				s.scrollToTranscriptLineLocked(sel.lineIdx)
				s.openMessageActionsModalLocked(sel.nodeID, sel.text)
			} else {
				s.sessionModal = sessionModalState{}
			}
			return true, "", ""
		case tui.MatchesKey(data, tui.Key.Backspace) || data == "\x7f" || data == "\b":
			rs := []rune(s.sessionModal.query)
			if len(rs) > 0 {
				s.sessionModal.query = string(rs[:len(rs)-1])
				s.sessionModal.idx = 0
				s.previewTimelineSelectionLocked()
			}
			return true, "", ""
		default:
			if len(data) > 0 && !strings.HasPrefix(data, "\x1b") && data[0] >= 0x20 {
				s.sessionModal.query += data
				s.sessionModal.idx = 0
				s.previewTimelineSelectionLocked()
			}
			return true, "", ""
		}

	case sessionModalMessageActions:
		actions := s.filteredMessageActionsLocked()
		switch {
		case tui.MatchesKey(data, tui.Key.Up) || tui.MatchesKey(data, tui.Key.Ctrl("p")):
			if s.sessionModal.idx > 0 {
				s.sessionModal.idx--
			}
			return true, "", ""
		case tui.MatchesKey(data, tui.Key.Down) || tui.MatchesKey(data, tui.Key.Ctrl("n")):
			if s.sessionModal.idx < len(actions)-1 {
				s.sessionModal.idx++
			}
			return true, "", ""
		case tui.MatchesKey(data, tui.Key.Enter) || data == "\n":
			if len(actions) > 0 && s.sessionModal.idx < len(actions) {
				act := actions[s.sessionModal.idx]
				text := s.sessionModal.targetText
				s.sessionModal = sessionModalState{}
				switch act.id {
				case "message.jump":
					return true, "", ""
				case "session.revert":
					return true, "/undo", text
				case "session.revert.keep-files":
					if st := s.parseStatusesLocked(); st.revert != nil && len(st.revert.Files) > 0 {
						s.ensureDialogsLocked().PushToast(ToastItem{
							Message:  "Replacing the pending revert would restore files. Send a message or run /redo first.",
							Variant:  ToastWarning,
							Duration: 5 * time.Second,
						})
						s.scheduleToastTimerLocked()
						return true, "", ""
					}
					return true, "/undo --keep-files", text
				case "message.copy":
					s.writeOSC52ClipboardLocked(text)
					return true, "", ""
				case "session.fork":
					return true, "/fork", ""
				}
			}
			s.sessionModal = sessionModalState{}
			return true, "", ""
		case tui.MatchesKey(data, tui.Key.Backspace) || data == "\x7f" || data == "\b":
			rs := []rune(s.sessionModal.query)
			if len(rs) > 0 {
				s.sessionModal.query = string(rs[:len(rs)-1])
				s.sessionModal.idx = 0
			}
			return true, "", ""
		default:
			if len(data) > 0 && !strings.HasPrefix(data, "\x1b") && data[0] >= 0x20 {
				s.sessionModal.query += data
				s.sessionModal.idx = 0
			}
			return true, "", ""
		}

	case sessionModalExecuteDetail:
		tc, _ := s.findToolCardByIDLocked(s.sessionModal.targetID)
		code := ""
		if tc.Arguments != nil {
			if c, ok := tc.Arguments["code"].(string); ok {
				code = c
			}
		}
		switch {
		case tui.MatchesKey(data, tui.Key.Up) || data == "k":
			if s.sessionModal.scrollOff > 0 {
				s.sessionModal.scrollOff--
			}
			return true, "", ""
		case tui.MatchesKey(data, tui.Key.Down) || data == "j":
			s.sessionModal.scrollOff++
			return true, "", ""
		case tui.MatchesKey(data, tui.Key.PageUp):
			s.sessionModal.scrollOff -= 10
			if s.sessionModal.scrollOff < 0 {
				s.sessionModal.scrollOff = 0
			}
			return true, "", ""
		case tui.MatchesKey(data, tui.Key.PageDown):
			s.sessionModal.scrollOff += 10
			return true, "", ""
		case tui.MatchesKey(data, tui.Key.Home):
			s.sessionModal.scrollOff = 0
			return true, "", ""
		case tui.MatchesKey(data, tui.Key.End):
			s.sessionModal.scrollOff = 10000
			return true, "", ""
		case data == "c" || data == "C":
			if code != "" {
				s.writeOSC52ClipboardLocked(code)
				s.sessionModal.copiedKind = "code"
			}
			return true, "", ""
		case data == "o" || data == "O":
			if tc.Output != "" {
				s.writeOSC52ClipboardLocked(tc.Output)
				s.sessionModal.copiedKind = "output"
			}
			return true, "", ""
		}
		return true, "", ""

	case sessionModalQueuedPrompts:
		st := s.parseStatusesLocked()
		queued := st.queued
		switch {
		case tui.MatchesKey(data, tui.Key.Up):
			if s.sessionModal.idx > 0 {
				s.sessionModal.idx--
			}
			return true, "", ""
		case tui.MatchesKey(data, tui.Key.Down):
			if s.sessionModal.idx < len(queued)-1 {
				s.sessionModal.idx++
			}
			return true, "", ""
		case tui.MatchesKey(data, tui.Key.Enter) || data == "\n":
			// Steer with selected queued prompt via /queue steer <idx>.
			idx := s.sessionModal.idx
			if len(queued) > 0 && idx >= 0 && idx < len(queued) {
				s.sessionModal = sessionModalState{}
				return true, fmt.Sprintf("/queue steer %d", idx), ""
			}
			s.sessionModal = sessionModalState{}
			return true, "", ""
		case tui.MatchesKey(data, tui.Key.Ctrl("d")) || data == "d" || data == "D":
			// Delete selected queued prompt via /queue drop <idx>.
			idx := s.sessionModal.idx
			if len(queued) > 0 && idx >= 0 && idx < len(queued) {
				if s.sessionModal.idx > 0 && s.sessionModal.idx >= len(queued)-1 {
					s.sessionModal.idx--
				}
				return true, fmt.Sprintf("/queue drop %d", idx), ""
			}
			return true, "", ""
		case tui.MatchesKey(data, tui.Key.Ctrl("u")) || data == "u" || data == "U":
			// Undo: drop from queue and restore selected queued prompt back to composer draft.
			var chosen string
			idx := s.sessionModal.idx
			if len(queued) > 0 && idx >= 0 && idx < len(queued) {
				chosen = queued[idx]
			}
			s.sessionModal = sessionModalState{}
			if chosen != "" {
				return true, fmt.Sprintf("/queue drop %d", idx), chosen
			}
			return true, "", ""
		}
		return true, "", ""
	}
	return true, "", ""
}

// renderSessionModalLocked renders the active session modal (Timeline, Message Actions,
// Execute Detail, or Queued Prompts) in OpenCode v2.4.3's borderless modal geometry.
func (s *session) renderSessionModalLocked(cols, rows int) []string {
	switch s.sessionModal.kind {
	case sessionModalTimeline:
		return s.renderTimelineModalLocked(cols)
	case sessionModalMessageActions:
		return s.renderMessageActionsModalLocked(cols)
	case sessionModalExecuteDetail:
		return s.renderExecuteDetailModalLocked(cols, rows)
	case sessionModalQueuedPrompts:
		return s.renderQueuedPromptsModalLocked(cols)
	default:
		return nil
	}
}

func (s *session) renderTimelineModalLocked(cols int) []string {
	// Upstream DialogTimeline calls dialog.setSize("large") -> width 88 (cols 16..103 on 120-col screen),
	// searchInTitle=true with titlePlaceholder="Search timeline", and Locale.time(created) right-aligned footer.
	_, inset, innerW := dialogDimensions(cols, 88)
	bg := s.theme.popupBg()
	items := s.filteredTimelineMessagesLocked()
	if s.sessionModal.idx >= len(items) && len(items) > 0 {
		s.sessionModal.idx = len(items) - 1
	}

	var out []string
	out = append(out, s.dialogRow("", inset, innerW))
	var headerLeft string
	if s.sessionModal.query != "" {
		headerLeft = fgHex(s.theme.Text) + bgHex(bg) + sanitizeSingleRow(s.sessionModal.query) + ansiReset
	} else {
		headerLeft = fgHex(s.theme.TextMuted) + bgHex(bg) + "Search timeline" + ansiReset
	}
	headerRight := fgHex(s.theme.TextMuted) + bgHex(bg) + "esc" + ansiReset
	headerGap := innerW - visibleWidth(headerLeft) - visibleWidth(headerRight)
	if headerGap < 1 {
		headerGap = 1
	}
	out = append(out, s.dialogRow(headerLeft+bgHex(bg)+strings.Repeat(" ", headerGap)+ansiReset+headerRight, inset, innerW))
	out = append(out, s.dialogRow("", inset, innerW))

	if len(items) == 0 {
		out = append(out, s.dialogRow(fgHex(s.theme.TextMuted)+bgHex(bg)+"No user messages in session"+ansiReset, inset, innerW))
	} else {
		start, end := modalWindowBounds(len(items), s.sessionModal.idx, 12)
		for i := start; i < end; i++ {
			um := items[i]
			preview := sanitizeSingleRow(strings.ReplaceAll(um.text, "\n", " "))
			ts := um.createdAt
			if ts.IsZero() {
				ts = time.Now()
			}
			timeTag := ts.Local().Format("3:04 PM")
			maxL := innerW - len(timeTag) - 2
			if maxL < 8 {
				maxL = 8
			}
			left := clipPlainToWidth(preview, maxL)
			gap := innerW - visibleWidth(left) - len(timeTag)
			if gap < 1 {
				gap = 1
			}
			if i == s.sessionModal.idx {
				selBg := s.theme.selectionBg()
				content := fgHex(s.theme.Text) + bgHex(selBg) + left +
					strings.Repeat(" ", gap) + fgHex(s.theme.TextMuted) + bgHex(selBg) + timeTag + ansiReset
				out = append(out, s.dialogSelectedRow(content, inset, innerW))
			} else {
				content := fgHex(s.theme.Text) + bgHex(bg) + left +
					strings.Repeat(" ", gap) + fgHex(s.theme.TextMuted) + bgHex(bg) + timeTag + ansiReset
				out = append(out, s.dialogRow(content, inset, innerW))
			}
		}
	}
	out = append(out, s.dialogRow("", inset, innerW))
	return out
}

func (s *session) renderMessageActionsModalLocked(cols int) []string {
	_, inset, innerW := dialogDimensions(cols, 60)
	bg := s.theme.popupBg()
	actions := s.filteredMessageActionsLocked()
	if s.sessionModal.idx >= len(actions) && len(actions) > 0 {
		s.sessionModal.idx = len(actions) - 1
	}

	var out []string
	out = append(out, s.dialogRow("", inset, innerW))
	title := "Message Actions"
	if s.sessionModal.query != "" {
		title = s.sessionModal.query
	}
	out = append(out, s.dialogHeaderRow(title, inset, innerW))
	out = append(out, s.dialogRow("", inset, innerW))

	for i, act := range actions {
		if i == s.sessionModal.idx {
			selBg := s.theme.selectionBg()
			content := ansiBold + fgHex(s.theme.Text) + bgHex(selBg) + act.title +
				fgHex(s.theme.TextMuted) + "  " + act.desc + ansiReset
			out = append(out, s.dialogSelectedRow(content, inset, innerW))
		} else {
			content := fgHex(s.theme.Text) + bgHex(bg) + act.title +
				fgHex(s.theme.TextMuted) + "  " + act.desc + ansiReset
			out = append(out, s.dialogRow(content, inset, innerW))
		}
	}
	out = append(out, s.dialogRow("", inset, innerW))
	return out
}

func (s *session) renderExecuteDetailModalLocked(cols, rows int) []string {
	maxW := cols - 6
	if maxW > 100 {
		maxW = 100
	}
	if maxW < 40 {
		maxW = 40
	}
	_, inset, innerW := dialogDimensions(cols, maxW)
	bg := s.theme.popupBg()
	tc, ok := s.findToolCardByIDLocked(s.sessionModal.targetID)

	status := "Completed"
	statusColor := s.theme.TextMuted
	if ok {
		switch tc.Status {
		case fe.ToolPending:
			status = "Receiving code…"
		case fe.ToolRunning:
			status = "Running"
		case fe.ToolError:
			status = "Failed"
			statusColor = s.theme.Error
		}
		if tc.Elapsed > 0 {
			status += " · " + formatDurationShort(tc.Elapsed)
		}
	}

	var bodyLines []string
	code := ""
	if ok && tc.Arguments != nil {
		if c, ok := tc.Arguments["code"].(string); ok {
			code = c
		}
	}
	bodyLines = append(bodyLines, fgHex(s.theme.TextMuted)+bgHex(bg)+"Code"+ansiReset)
	if code == "" {
		bodyLines = append(bodyLines, fgHex(s.theme.TextMuted)+bgHex(bg)+"  (no code)"+ansiReset)
	} else {
		codeLines := strings.Split(strings.TrimRight(strings.ReplaceAll(code, "\r\n", "\n"), "\n"), "\n")
		for i, cl := range codeLines {
			gutter := fgHex(s.theme.TextMuted) + bgHex(bg) + fmt.Sprintf("%3d ", i+1) + ansiReset
			hl := s.highlightCodeLineLocked(clipPlainToWidth(sanitizeTerminalLine(cl), innerW-5), "ts", bg)
			bodyLines = append(bodyLines, gutter+hl)
		}
	}
	bodyLines = append(bodyLines, "")
	bodyLines = append(bodyLines, fgHex(s.theme.TextMuted)+bgHex(bg)+"Output"+ansiReset)
	if !ok || strings.TrimSpace(tc.Output) == "" {
		bodyLines = append(bodyLines, fgHex(s.theme.TextMuted)+bgHex(bg)+"  (no output)"+ansiReset)
	} else {
		outLines := strings.Split(strings.TrimRight(strings.ReplaceAll(tc.Output, "\r\n", "\n"), "\n"), "\n")
		for _, ol := range outLines {
			fg := s.theme.Text
			if tc.Status == fe.ToolError {
				fg = s.theme.Error
			}
			bodyLines = append(bodyLines, fgHex(fg)+bgHex(bg)+clipPlainToWidth(sanitizeTerminalLine(ol), innerW)+ansiReset)
		}
	}

	maxBody := rows*7/10 - 6
	if maxBody < 5 {
		maxBody = 5
	}
	maxOff := len(bodyLines) - maxBody
	if maxOff < 0 {
		maxOff = 0
	}
	if s.sessionModal.scrollOff > maxOff {
		s.sessionModal.scrollOff = maxOff
	}
	if s.sessionModal.scrollOff < 0 {
		s.sessionModal.scrollOff = 0
	}
	end := s.sessionModal.scrollOff + maxBody
	if end > len(bodyLines) {
		end = len(bodyLines)
	}

	var out []string
	out = append(out, s.dialogRow("", inset, innerW))
	hdrGap := innerW - len("execute") - visibleWidth(status)
	if hdrGap < 1 {
		hdrGap = 1
	}
	hdr := ansiBold + fgHex(s.theme.Text) + bgHex(bg) + "execute" + ansiReset +
		bgHex(bg) + strings.Repeat(" ", hdrGap) + fgHex(statusColor) + status + ansiReset
	out = append(out, s.dialogRow(hdr, inset, innerW))
	out = append(out, s.dialogRow("", inset, innerW))
	for _, bl := range bodyLines[s.sessionModal.scrollOff:end] {
		out = append(out, s.dialogRow(bl, inset, innerW))
	}
	out = append(out, s.dialogRow("", inset, innerW))

	codeAct := fgHex(s.theme.Text) + bgHex(bg) + "c " + fgHex(s.theme.TextMuted) + "copy code" + ansiReset
	if s.sessionModal.copiedKind == "code" {
		codeAct = fgHex(s.theme.Success) + bgHex(bg) + "✓ copied" + ansiReset
	}
	outAct := fgHex(s.theme.Text) + bgHex(bg) + "o " + fgHex(s.theme.TextMuted) + "copy output" + ansiReset
	if s.sessionModal.copiedKind == "output" {
		outAct = fgHex(s.theme.Success) + bgHex(bg) + "✓ copied" + ansiReset
	}
	escAct := fgHex(s.theme.Text) + bgHex(bg) + "esc " + fgHex(s.theme.TextMuted) + "close" + ansiReset
	out = append(out, s.dialogRow(codeAct+bgHex(bg)+"  "+outAct+bgHex(bg)+"  "+escAct, inset, innerW))
	out = append(out, s.dialogRow("", inset, innerW))
	return out
}

func (s *session) renderQueuedPromptsModalLocked(cols int) []string {
	_, inset, innerW := dialogDimensions(cols, 64)
	bg := s.theme.popupBg()
	st := s.parseStatusesLocked()
	queued := st.queued
	if s.sessionModal.idx >= len(queued) && len(queued) > 0 {
		s.sessionModal.idx = len(queued) - 1
	}

	var out []string
	out = append(out, s.dialogRow("", inset, innerW))
	out = append(out, s.dialogHeaderRow("Queued Prompts", inset, innerW))
	out = append(out, s.dialogRow("", inset, innerW))
	if len(queued) == 0 {
		out = append(out, s.dialogRow(fgHex(s.theme.TextMuted)+bgHex(bg)+"No queued prompts"+ansiReset, inset, innerW))
	} else {
		for i, qp := range queued {
			preview := clipPlainToWidth(sanitizeSingleRow(strings.ReplaceAll(qp, "\n", " ")), innerW-2)
			if i == s.sessionModal.idx {
				selBg := s.theme.selectionBg()
				out = append(out, s.dialogSelectedRow(ansiBold+fgHex(s.theme.Text)+bgHex(selBg)+preview+ansiReset, inset, innerW))
			} else {
				out = append(out, s.dialogRow(fgHex(s.theme.Text)+bgHex(bg)+preview+ansiReset, inset, innerW))
			}
		}
	}
	out = append(out, s.dialogRow("", inset, innerW))
	hints := fgHex(s.theme.Text) + bgHex(bg) + "enter " + fgHex(s.theme.TextMuted) + "steer  " +
		fgHex(s.theme.Text) + "ctrl+d " + fgHex(s.theme.TextMuted) + "delete  " +
		fgHex(s.theme.Text) + "ctrl+u " + fgHex(s.theme.TextMuted) + "undo  " +
		fgHex(s.theme.Text) + "esc " + fgHex(s.theme.TextMuted) + "close" + ansiReset
	out = append(out, s.dialogRow(hints, inset, innerW))
	out = append(out, s.dialogRow("", inset, innerW))
	return out
}

// handleSessionMouseClickLocked handles SGR mouse left-button release (`\x1b[<0;col;rowm`)
// on the session transcript: Jump to latest, QueuedPromptDock, group disclosure headers,
// tool cards (expand or Execute detail modal), and user messages (Message Actions modal).
func (s *session) handleSessionMouseClickLocked(data string) bool {
	if !strings.HasPrefix(data, "\x1b[<") || !strings.HasSuffix(data, "m") {
		return false
	}
	body := data[3 : len(data)-1]
	parts := strings.Split(body, ";")
	if len(parts) != 3 {
		return false
	}
	if parts[0] != "0" {
		return false
	}
	var col, row int
	_, err1 := fmt.Sscanf(parts[1], "%d", &col)
	_, err2 := fmt.Sscanf(parts[2], "%d", &row)
	if err1 != nil || err2 != nil {
		return false
	}
	// Convert 1-based terminal row to 0-based frame row.
	frameRow := row - 1

	// Click on "Jump to latest ↓" row.
	if s.jumpRow >= 0 && frameRow == s.jumpRow {
		s.scrollOffset = 0
		return true
	}

	// Click on QueuedPromptDock row(s).
	if s.queuedDockStartRow >= 0 && frameRow >= s.queuedDockStartRow && frameRow < s.queuedDockEndRow {
		s.openQueuedPromptsModalLocked()
		return true
	}

	// Map frameRow to transcriptLines index.
	if frameRow < s.transcriptTopRow || frameRow >= s.transcriptTopRow+s.lastTranscriptBudget {
		return false
	}
	lineIdx := s.lastTranscriptStart + (frameRow - s.transcriptTopRow)
	for _, ht := range s.hitTargets {
		if lineIdx >= ht.startLine && lineIdx < ht.endLine {
			switch ht.kind {
			case "group":
				s.groupExpanded[ht.id] = !s.groupExpanded[ht.id]
				return true
			case "instructions":
				aux := s.auxLocked()
				aux.instrExpanded = !aux.instrExpanded
				return true
			case "turn_tokens":
				aux := s.auxLocked()
				aux.turnTokenExpand[ht.id] = !aux.turnTokenExpand[ht.id]
				return true
			case "execute":
				s.openExecuteDetailModalLocked(ht.id)
				return true
			case "tool":
				s.expandedToolIDs[ht.id] = !s.expandedToolIDs[ht.id]
				return true
			case "user_message":
				for _, um := range s.userMessages {
					if um.nodeID == ht.id {
						s.openMessageActionsModalLocked(um.nodeID, um.text)
						return true
					}
				}
			}
		}
	}
	return false
}
