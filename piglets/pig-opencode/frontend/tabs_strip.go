package frontend

import (
	"fmt"
	"strings"

	fe "github.com/MichaelKinsy/PiG/extensions/sdk/frontend"
)

// TabSpinnerKind selects the tab busy spinner animation style.
type TabSpinnerKind string

const (
	TabSpinnerDots      TabSpinnerKind = "dots"
	TabSpinnerArcs      TabSpinnerKind = "arcs"
	TabSpinnerQuadrants TabSpinnerKind = "quadrants"
	TabSpinnerLine      TabSpinnerKind = "line"
)

// TabSpinnerSpec holds frames and frame interval (ms) matching upstream TAB_SPINNERS.
type TabSpinnerSpec struct {
	Frames     []string
	IntervalMs int
}

// TabSpinners matches packages/tui/src/component/session-tabs.tsx:TAB_SPINNERS.
var TabSpinners = map[TabSpinnerKind]TabSpinnerSpec{
	TabSpinnerDots:      {Frames: []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}, IntervalMs: 80},
	TabSpinnerArcs:      {Frames: []string{"◜", "◝", "◞", "◟"}, IntervalMs: 120},
	TabSpinnerQuadrants: {Frames: []string{"◴", "◷", "◶", "◵"}, IntervalMs: 120},
	TabSpinnerLine:      {Frames: []string{"|", "/", "-", "\\"}, IntervalMs: 120},
}

// TabUnreadMarkerKind selects the unread badge glyph.
type TabUnreadMarkerKind string

const (
	TabUnreadSmallDot    TabUnreadMarkerKind = "small-dot"
	TabUnreadDot         TabUnreadMarkerKind = "dot"
	TabUnreadSquare      TabUnreadMarkerKind = "square"
	TabUnreadLargeSquare TabUnreadMarkerKind = "large-square"
)

// TabUnreadMarkers matches packages/tui/src/component/session-tabs.tsx:TAB_UNREAD_MARKERS.
var TabUnreadMarkers = map[TabUnreadMarkerKind]string{
	TabUnreadSmallDot:    "•",
	TabUnreadDot:         "●",
	TabUnreadSquare:      "▪",
	TabUnreadLargeSquare: "■",
}

// TabOrientation matches upstream horizontal strip vs vertical sidebar rail.
type TabOrientation string

const (
	TabOrientationHorizontal TabOrientation = "horizontal"
	TabOrientationVertical   TabOrientation = "vertical"
)

// SessionTabItem represents one open session tab in the strip.
type SessionTabItem struct {
	SessionID string
	Title     string
	Detail    string // project/branch/worktree
	Busy      bool
	Attention string // "permission" | "question" | ""
	Unread    string // "complete" | "error" | ""
}

// TabContextMenu represents an open right-click context menu on a tab or `+`.
type TabContextMenu struct {
	X         int
	Y         int
	SessionID string // empty when opened on `+` (shows recently closed tabs)
	Title     string
	Selected  int
}

// TabHitRange records the horizontal cell bounds [StartCol, EndCol) of a rendered tab or `+`.
type TabHitRange struct {
	SessionID string // "__add__" for `+` button
	StartCol  int
	EndCol    int
}

// tabBarState holds multi-session tab strip state, indicators, recently closed tabs, and context menu.
type tabBarState struct {
	Tabs           []SessionTabItem
	ActiveID       string
	RecentlyClosed []SessionTabItem // capped at 10
	Orientation    TabOrientation
	NumbersMode    bool
	SpinnerKind    TabSpinnerKind
	UnreadKind     TabUnreadMarkerKind
	HoveredID      string
	ContextMenu    *TabContextMenu
	HitRanges      []TabHitRange
	ScrollStart    int
}

func newTabBarState() *tabBarState {
	return &tabBarState{
		Orientation: TabOrientationHorizontal,
		SpinnerKind: TabSpinnerDots,
		UnreadKind:  TabUnreadSmallDot,
	}
}

func (s *session) ensureTabsLocked() *tabBarState {
	if s.tabs == nil {
		s.tabs = newTabBarState()
	}
	return s.tabs
}

// UpsertTab adds or updates a session tab and optionally marks it active.
func (t *tabBarState) UpsertTab(item SessionTabItem, activate bool) {
	for i := range t.Tabs {
		if t.Tabs[i].SessionID == item.SessionID {
			t.Tabs[i] = item
			if activate {
				t.ActiveID = item.SessionID
				t.Tabs[i].Unread = ""
			}
			return
		}
	}
	t.Tabs = append(t.Tabs, item)
	if activate {
		t.ActiveID = item.SessionID
	}
}

// CloseTab removes sessionID and pushes it onto RecentlyClosed (max 10).
func (t *tabBarState) CloseTab(sessionID string) bool {
	idx := -1
	for i, tab := range t.Tabs {
		if tab.SessionID == sessionID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false
	}
	closed := t.Tabs[idx]
	t.Tabs = append(t.Tabs[:idx], t.Tabs[idx+1:]...)
	// Prepend to RecentlyClosed (deduplicated, max 10).
	nextClosed := []SessionTabItem{closed}
	for _, rc := range t.RecentlyClosed {
		if rc.SessionID != closed.SessionID && len(nextClosed) < 10 {
			nextClosed = append(nextClosed, rc)
		}
	}
	t.RecentlyClosed = nextClosed
	if t.ActiveID == sessionID {
		if len(t.Tabs) == 0 {
			t.ActiveID = ""
		} else if idx >= len(t.Tabs) {
			t.ActiveID = t.Tabs[len(t.Tabs)-1].SessionID
		} else {
			t.ActiveID = t.Tabs[idx].SessionID
		}
	}
	return true
}

// ReopenTab restores a recently closed tab and activates it.
func (t *tabBarState) ReopenTab(sessionID string) bool {
	for i, rc := range t.RecentlyClosed {
		if rc.SessionID == sessionID {
			t.RecentlyClosed = append(t.RecentlyClosed[:i], t.RecentlyClosed[i+1:]...)
			t.UpsertTab(rc, true)
			return true
		}
	}
	return false
}

// MoveTab reorders sessionID to targetIndex.
func (t *tabBarState) MoveTab(sessionID string, targetIndex int) {
	from := -1
	for i, tab := range t.Tabs {
		if tab.SessionID == sessionID {
			from = i
			break
		}
	}
	if from < 0 || len(t.Tabs) <= 1 {
		return
	}
	if targetIndex < 0 {
		targetIndex = 0
	}
	if targetIndex >= len(t.Tabs) {
		targetIndex = len(t.Tabs) - 1
	}
	if from == targetIndex {
		return
	}
	item := t.Tabs[from]
	rest := append(t.Tabs[:from], t.Tabs[from+1:]...)
	out := make([]SessionTabItem, 0, len(rest)+1)
	out = append(out, rest[:targetIndex]...)
	out = append(out, item)
	out = append(out, rest[targetIndex:]...)
	t.Tabs = out
}

// TabIndicatorGlyph returns the status glyph and color for a tab (matching upstream TabIndicator).
func TabIndicatorGlyph(tab SessionTabItem, index1Based int, active bool, numbers bool, spinKind TabSpinnerKind, unreadKind TabUnreadMarkerKind, spinFrame int, th ThemePalette) (glyph, color string) {
	if tab.Attention == "permission" {
		return "!", th.Accent
	}
	if tab.Attention == "question" {
		return "?", th.Accent
	}
	if tab.Busy {
		spec, ok := TabSpinners[spinKind]
		if !ok || len(spec.Frames) == 0 {
			spec = TabSpinners[TabSpinnerDots]
		}
		if numbers {
			return fmt.Sprintf("%d", index1Based), th.Secondary
		}
		return spec.Frames[spinFrame%len(spec.Frames)], th.Primary
	}
	if tab.Unread != "" && !active {
		marker := TabUnreadMarkers[unreadKind]
		if marker == "" {
			marker = "•"
		}
		col := th.Accent
		if tab.Unread == "error" {
			col = th.Error
		}
		if numbers {
			return fmt.Sprintf("%d", index1Based), col
		}
		return marker, col
	}
	if numbers {
		if active {
			return fmt.Sprintf("%d", index1Based), th.Secondary
		}
		return fmt.Sprintf("%d", index1Based), th.TextMuted
	}
	return "", ""
}

// ContextMenuActions returns the menu items for an open TabContextMenu.
func (t *tabBarState) ContextMenuActions() []string {
	if t.ContextMenu == nil {
		return nil
	}
	if t.ContextMenu.SessionID != "" {
		return []string{"New session", "Rename", "Copy session ID", "Close"}
	}
	actions := []string{"Recently closed tabs"}
	if len(t.RecentlyClosed) == 0 {
		actions = append(actions, "No recently closed tabs")
	} else {
		for _, rc := range t.RecentlyClosed {
			title := rc.Title
			if strings.TrimSpace(title) == "" {
				title = "Untitled session"
			}
			actions = append(actions, title)
		}
	}
	return actions
}

// renderTabsStripLocked renders the 1-row adaptive horizontal multi-session tab strip
// with overflow counters (`‹N` / `N›`), active elevation, indicators, and `+` button.
func (s *session) renderTabsStripLocked(width int, footer fe.Footer, hasFooter bool) string {
	tb := s.tabs
	if tb == nil || len(tb.Tabs) == 0 {
		// Fall back to existing single-session tab bar rendering.
		return s.renderSessionTabBarLocked(width, footer, hasFooter)
	}
	bg := s.theme.BackgroundPanel
	activeBg := s.theme.BackgroundElement
	const addWidth = 3 // " + "
	avail := width - addWidth
	if avail < 10 {
		avail = width
	}

	// Determine visible slice around active tab.
	activeIdx := 0
	for i, tab := range tb.Tabs {
		if tab.SessionID == tb.ActiveID {
			activeIdx = i
			break
		}
	}
	const minTabW = 14
	const maxTabW = 30
	maxVisible := avail / minTabW
	if maxVisible < 1 {
		maxVisible = 1
	}
	start := tb.ScrollStart
	if start > activeIdx {
		start = activeIdx
	}
	if activeIdx >= start+maxVisible {
		start = activeIdx - maxVisible + 1
	}
	if start < 0 {
		start = 0
	}
	end := start + maxVisible
	if end > len(tb.Tabs) {
		end = len(tb.Tabs)
	}
	tb.ScrollStart = start

	leftOverflow := start
	rightOverflow := len(tb.Tabs) - end

	var b strings.Builder
	tb.HitRanges = tb.HitRanges[:0]
	col := 0

	if leftOverflow > 0 {
		tok := fmt.Sprintf(" ‹%d ", leftOverflow)
		b.WriteString(fgHex(s.theme.TextMuted) + bgHex(bg) + tok + ansiReset)
		col += visibleWidth(tok)
	}

	remW := avail - col
	if rightOverflow > 0 {
		remW -= visibleWidth(fmt.Sprintf(" %d› ", rightOverflow))
	}
	visCount := end - start
	tabW := remW
	if visCount > 0 {
		tabW = remW / visCount
	}
	if tabW > maxTabW {
		tabW = maxTabW
	}
	if tabW < 8 {
		tabW = 8
	}

	for i := start; i < end; i++ {
		tab := tb.Tabs[i]
		active := tab.SessionID == tb.ActiveID
		tBg := bg
		tFg := s.theme.TextMuted
		bold := ""
		if active {
			tBg = activeBg
			tFg = s.theme.Text
			bold = ansiBold
		} else if tb.HoveredID == tab.SessionID {
			tBg = tint(bg, s.theme.Text, 0.06)
			tFg = s.theme.Text
		}
		glyph, glyphCol := TabIndicatorGlyph(tab, i+1, active, tb.NumbersMode, tb.SpinnerKind, tb.UnreadKind, s.spinFrame, s.theme)
		title := sanitizeSingleRow(tab.Title)
		if title == "" {
			title = "Untitled"
		}
		prefix := " "
		if glyph != "" {
			prefix = " " + fgHex(glyphCol) + bgHex(tBg) + glyph + ansiReset + bgHex(tBg) + " " + ansiReset
		}
		suffix := " "
		if tb.HoveredID == tab.SessionID && tabW >= 12 {
			suffix = " " + fgHex(s.theme.TextMuted) + bgHex(tBg) + "✕ " + ansiReset
		}
		innerCap := tabW - visibleWidth(prefix) - visibleWidth(suffix)
		if innerCap < 3 {
			innerCap = 3
		}
		clipped := clipANSI(title, innerCap)
		cell := bgHex(tBg) + prefix + bold + fgHex(tFg) + bgHex(tBg) + clipped + ansiReset + suffix
		cell = padRightBg(cell, tBg, tabW)
		b.WriteString(cell)
		tb.HitRanges = append(tb.HitRanges, TabHitRange{
			SessionID: tab.SessionID,
			StartCol:  col,
			EndCol:    col + tabW,
		})
		col += tabW
	}

	if rightOverflow > 0 {
		tok := fmt.Sprintf(" %d› ", rightOverflow)
		b.WriteString(fgHex(s.theme.TextMuted) + bgHex(bg) + tok + ansiReset)
		col += visibleWidth(tok)
	}

	// Right-side `+` add-tab button.
	addCol := width - addWidth
	if addCol > col {
		b.WriteString(bgHex(bg) + strings.Repeat(" ", addCol-col) + ansiReset)
		col = addCol
	}
	b.WriteString(fgHex(s.theme.TextMuted) + bgHex(bg) + " + " + ansiReset)
	tb.HitRanges = append(tb.HitRanges, TabHitRange{
		SessionID: "__add__",
		StartCol:  col,
		EndCol:    col + addWidth,
	})
	return paintRowOnBg(b.String(), bg, width)
}

// handleTabMouseLocked handles left-click select, middle-click close, right-click context menu,
// and `+` click on row 0 of the tab strip.
func (s *session) handleTabMouseLocked(data string) (handled bool, sendCmd string) {
	tb := s.tabs
	if tb == nil {
		return false, ""
	}
	btn, row, col, pressed, release, motion, ok := parseSGRMouse(data)
	if !ok || row != 0 {
		return false, ""
	}
	hitID := ""
	for _, hr := range tb.HitRanges {
		if col >= hr.StartCol && col < hr.EndCol {
			hitID = hr.SessionID
			break
		}
	}
	if motion {
		tb.HoveredID = hitID
		return true, ""
	}
	if hitID == "" {
		return false, ""
	}
	if !release && !pressed {
		return false, ""
	}
	if !release {
		return true, ""
	}
	switch btn {
	case 0: // left click
		if hitID == "__add__" {
			s.saveActiveTabDraftLocked()
			return true, "/new"
		}
		if hitID != tb.ActiveID {
			s.saveActiveTabDraftLocked()
			tb.ActiveID = hitID
			s.restoreTabDraftLocked(hitID)
		}
		for i := range tb.Tabs {
			if tb.Tabs[i].SessionID == hitID {
				tb.Tabs[i].Unread = ""
			}
		}
		return true, "/resume " + hitID
	case 1: // middle click closes tab
		if hitID != "__add__" {
			tb.CloseTab(hitID)
			return true, ""
		}
	case 2: // right click opens context menu
		if hitID == "__add__" {
			tb.ContextMenu = &TabContextMenu{X: col, Y: 0}
		} else {
			title := ""
			for _, tab := range tb.Tabs {
				if tab.SessionID == hitID {
					title = tab.Title
					break
				}
			}
			tb.ContextMenu = &TabContextMenu{X: col, Y: 0, SessionID: hitID, Title: title}
		}
		return true, ""
	}
	return false, ""
}

// saveActiveTabDraftLocked stashes the current editor text under the active tab ID
// (tui-prompt:draft-stash:tab-persistence).
func (s *session) saveActiveTabDraftLocked() {
	tb := s.tabs
	if tb == nil || tb.ActiveID == "" {
		return
	}
	ed, hasEd := s.findEditorLocked()
	if !hasEd {
		return
	}
	ps := s.ensurePromptLocked()
	mode := "normal"
	text := ed.Text
	if strings.HasPrefix(text, "!") {
		mode = "shell"
	}
	ps.SaveDraft(tb.ActiveID, DraftEntry{
		Text:   text,
		Cursor: ed.Cursor,
		Mode:   mode,
		Chips:  append([]PromptChip(nil), ps.Chips...),
	})
}

// restoreTabDraftLocked restores any stashed draft for tabID into the editor.
func (s *session) restoreTabDraftLocked(tabID string) {
	ps := s.ensurePromptLocked()
	draft, ok := ps.TakeDraft(tabID)
	if !ok {
		return
	}
	ps.Chips = append([]PromptChip(nil), draft.Chips...)
	if ed, hasEd := s.findEditorLocked(); hasEd && s.env.Edit != nil {
		edLen := utf16Len(ed.Text)
		s.env.Edit(fe.Edit{From: 0, To: edLen, Text: draft.Text, Cursor: draft.Cursor, Len: edLen})
	}
}
