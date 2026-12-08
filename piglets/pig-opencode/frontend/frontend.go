// Package frontend is pig-opencode's native OpenCode TUI frontend slot member (D91).
//
// It implements PiG's extensions/sdk/frontend.Frontend contract and renders
// the interactive session in OpenCode v2.4.4's visual language:
//   - Splash / Home screen with the 4-row `open code` block logo with shadow-glyph
//     substitution, centered cleanly above the OpenCode prompt box.
//   - Left-accented prompt box (`┃` in Secondary/Build, Accent/Plan, Primary/Shell)
//     over a BackgroundElement panel with bottom half-cell lip (`╹` + `▀`),
//     inside-prompt `[Build]`/`[Plan]` + model/provider footer, and below-prompt
//     keybind/status hint row.
//   - Side-by-side 38-col right sidebar on wide terminals (cols >= 120) showing
//     Session Title, Context usage, Todo list, Modified Files, and MCP status.
//   - OpenCode inline and block tool cards (`→ Read`, `✱ Glob`, `✱ Grep`,
//     `$ <cmd>`, `← Edit`, `# Wrote`, `← Patch`, `? Question`, `✓ Subagent`,
//     `→ Skill`, `% WebFetch`, `◈ WebSearch`, `⚡ CodeMode`, `# Todos`).
//   - PiG v0.9.0 D91 StructuredTranscriptSession (`AssistantTurn`, `Toast`, `FormCard`).
//   - Native interactive keybinds: `Ctrl+P` Command Palette, `Shift+Tab` / empty `Tab`
//     agent cycling, `Ctrl+X` leader chords, `Ctrl+B` sidebar toggle, `Ctrl+T` thinking.
//   - Differential DEC 2026 synchronized rendering with tall-transcript viewport
//     clamping so cursor movement and live typing never flicker.
package frontend

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	fe "github.com/MichaelKinsy/PiG/extensions/sdk/frontend"
	"github.com/MichaelKinsy/PiG/extensions/sdk/tui"
	ternfe "github.com/MichaelKinsy/pigpen/piglets/pig-tern/frontend"
)

const (
	appDisplayVersion = "0.2.0"
	sidebarMinCols    = 121
	sidebarWidth      = 42
)

// Frontend is the member's factory, the symbol the Piglet build registers.
func Frontend() fe.Frontend {
	return ternfe.Or(newOpencodeNativeFrontend(), &opencodeFrontend{})
}

type opencodeFrontend struct{}

func (f *opencodeFrontend) Open(env fe.Env) (fe.Session, error) {
	if env.Getenv != nil && env.Getenv("PIG_OPENCODE_STOCK_TUI") == "1" {
		return nil, nil
	}
	cols := env.Columns
	rows := 24
	_, isMemBuf := env.Out.(*bytes.Buffer)
	if !isMemBuf {
		if c, r, ok := queryTerminalSize(); ok {
			if cols <= 0 && c > 0 {
				cols = c
			}
			if r > 0 {
				rows = r
			}
		}
	}
	if cols <= 0 {
		cols = 80
	}
	themeName := "opencode"
	noColor := false
	if env.Getenv != nil {
		if v := strings.TrimSpace(env.Getenv("OPENCODE_THEME")); v != "" {
			themeName = v
		}
		noColor = env.Getenv("NO_COLOR") != ""
	} else {
		noColor = noColorEnabled()
	}
	// Discover custom themes from ~/.config/opencode/themes/*.json, ~/.opencode/themes/*.json,
	// and ./.opencode/themes/*.json so custom themes are selectable and applied at runtime.
	var themeDirs []string
	homeDir := ""
	if env.Getenv != nil {
		homeDir = strings.TrimSpace(env.Getenv("HOME"))
	}
	if homeDir == "" {
		homeDir, _ = os.UserHomeDir()
	}
	if homeDir != "" {
		xdg := ""
		if env.Getenv != nil {
			xdg = strings.TrimSpace(env.Getenv("XDG_CONFIG_HOME"))
		} else {
			xdg = strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME"))
		}
		if xdg != "" {
			themeDirs = append(themeDirs, filepath.Join(xdg, "opencode"))
		} else {
			themeDirs = append(themeDirs, filepath.Join(homeDir, ".config", "opencode"))
		}
		themeDirs = append(themeDirs, filepath.Join(homeDir, ".opencode"))
	}
	if cwd, err := os.Getwd(); err == nil && cwd != "" {
		themeDirs = append(themeDirs, filepath.Join(cwd, ".opencode"))
	}
	DiscoverCustomThemes(themeDirs)
	s := &session{
		env:                env,
		cols:               cols,
		rows:               rows,
		theme:              ResolveTheme(themeName),
		noColor:            noColor,
		mainNodes:          make([]treeNode, 0, 16),
		dockNodes:          make([]treeNode, 0, 6),
		overlays:           make([]treeNode, 0, 2),
		verbosity:          verbosityLow,
		groupExpanded:      make(map[string]bool),
		expandedToolIDs:    make(map[string]bool),
		jumpRow:            -1,
		queuedDockStartRow: -1,
		queuedDockEndRow:   -1,
	}
	s.enterAltScreenLocked()
	if !isMemBuf {
		s.stopResize = watchResize(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.closed || s.suspended {
				return
			}
			if c, r, ok := queryTerminalSize(); ok {
				changed := c != s.cols || r != s.rows
				s.cols = c
				s.rows = r
				if changed && len(s.prevLines) > 0 {
					s.prevLines = nil
					_ = s.paintLocked()
				}
			}
		})
	}
	return s, nil
}

type treeNode struct {
	id   string
	node fe.Node
}

type paletteItem struct {
	Category    string
	Title       string
	Command     string
	Shortcut    string
	Description string
}

// homePaletteItems matches upstream OpenCode v2.4.3 CommandPaletteDialog on the Home route
// (packages/tui/src/app.tsx + feature-plugins/system/{diff-viewer,stats,plugins}.tsx).
var homePaletteItems = []paletteItem{
	// Suggested
	{Category: "Suggested", Title: "Switch model", Command: "/models", Shortcut: "ctrl+x m", Description: "Switch model"},
	{Category: "Suggested", Title: "Connect an integration", Command: "/connect", Description: "Connect an integration"},
	{Category: "Suggested", Title: "Open settings", Command: "/settings", Description: "Open settings"},
	// VCS
	{Category: "VCS", Title: "Open diff viewer", Command: "__diff_viewer__", Description: "Open diff viewer"},
	// System
	{Category: "System", Title: "Usage statistics", Command: "/stats", Description: "Usage statistics"},
	{Category: "System", Title: "Plugins", Command: "/plugins", Description: "Plugins"},
	{Category: "System", Title: "Show release highlights", Command: "/highlights", Description: "Show release highlights"},
	{Category: "System", Title: "Open settings", Command: "/settings", Description: "Open settings"},
	{Category: "System", Title: "View status", Command: "/status", Shortcut: "ctrl+x s", Description: "View status"},
	{Category: "System", Title: "Pair device", Command: "/pair", Description: "Pair device"},
	{Category: "System", Title: "Reload configuration", Command: "/reload", Description: "Reload configuration"},
	{Category: "System", Title: "View debug info", Command: "/debug", Description: "View debug info"},
	{Category: "System", Title: "Switch theme", Command: "/themes", Description: "Switch theme"},
	{Category: "System", Title: "Help", Command: "/help", Description: "Help"},
	{Category: "System", Title: "Exit the app", Command: "/exit", Shortcut: "ctrl+c, ctrl+d, ctrl+x q", Description: "Exit the app"},
	// Session
	{Category: "Session", Title: "Switch session", Command: "/sessions", Shortcut: "ctrl+x l", Description: "Switch session"},
	{Category: "Session", Title: "New session", Command: "/new", Shortcut: "ctrl+x n", Description: "New session"},
	{Category: "Session", Title: "Clear session", Command: "/clear", Description: "Clear session"},
	{Category: "Session", Title: "Open session or project", Command: "/open", Description: "Open session or project"},
	{Category: "Session", Title: "Change working directory", Command: "/cd", Description: "Change working directory"},
	{Category: "Session", Title: "Manage workspaces", Command: "/worktrees", Description: "Manage workspaces"},
	// Agent
	{Category: "Agent", Title: "Switch model", Command: "/models", Shortcut: "ctrl+x m", Description: "Switch model"},
	{Category: "Agent", Title: "Switch agent", Command: "/agents", Shortcut: "ctrl+x a", Description: "Switch agent"},
	{Category: "Agent", Title: "View usage", Command: "/usage", Description: "View usage"},
	{Category: "Agent", Title: "MCP servers", Command: "/mcps", Description: "MCP servers"},
	{Category: "Agent", Title: "Switch model variant", Command: "/thinking", Shortcut: "ctrl+t", Description: "Switch model variant"},
	{Category: "Agent", Title: "Switch model speed", Command: "/speed", Description: "Switch model speed"},
	{Category: "Agent", Title: "Skills", Command: "/skills", Description: "Skills"},
	// Integration
	{Category: "Integration", Title: "Connect an integration", Command: "/connect", Description: "Connect an integration"},
	// Prompt
	{Category: "Prompt", Title: "Open editor", Command: "/editor", Shortcut: "ctrl+x e", Description: "Open editor"},
	{Category: "Prompt", Title: "Ask a side question", Command: "__btw_prefill__", Description: "Ask a one-shot side question (/btw)"},
	{Category: "Prompt", Title: "Stash prompt", Command: "/stash", Description: "Stash current prompt"},
	{Category: "Prompt", Title: "Pop stash", Command: "/stash pop", Description: "Pop most recent stashed prompt"},
	{Category: "Prompt", Title: "List stash", Command: "/stash list", Description: "Browse stashed prompts"},
}

// sessionPaletteItems matches upstream OpenCode v2.4.3 CommandPaletteDialog inside an active Session
// (app.tsx + routes/session/index.tsx).
var sessionPaletteItems = []paletteItem{
	// Suggested
	{Category: "Suggested", Title: "New session", Command: "/new", Shortcut: "ctrl+x n", Description: "New session"},
	{Category: "Suggested", Title: "Switch model", Command: "/models", Shortcut: "ctrl+x m", Description: "Switch model"},
	{Category: "Suggested", Title: "Connect an integration", Command: "/connect", Description: "Connect an integration"},
	{Category: "Suggested", Title: "Open settings", Command: "/settings", Description: "Open settings"},
	// Session
	{Category: "Session", Title: "Rename session", Command: "/rename", Description: "Rename session"},
	{Category: "Session", Title: "Jump to message", Command: "/timeline", Shortcut: "ctrl+x g", Description: "Jump to message"},
	{Category: "Session", Title: "Find in session", Command: "/find", Shortcut: "ctrl+x f", Description: "Find in session"},
	{Category: "Session", Title: "Fork session", Command: "/fork", Description: "Fork session"},
	{Category: "Session", Title: "Compact session", Command: "/compact", Shortcut: "ctrl+x c", Description: "Compact session"},
	{Category: "Session", Title: "Undo previous message", Command: "/undo", Shortcut: "ctrl+x u", Description: "Undo previous message"},
	{Category: "Session", Title: "Redo", Command: "/redo", Shortcut: "ctrl+x r", Description: "Redo"},
	{Category: "Session", Title: "Cycle verbosity", Command: "__verbosity_cycle__", Shortcut: "ctrl+x v", Description: "Cycle transcript verbosity (low / medium / high)"},
	{Category: "Session", Title: "Copy last assistant message", Command: "/copy", Shortcut: "ctrl+x y", Description: "Copy last assistant message"},
	{Category: "Session", Title: "Export session transcript", Command: "/export", Shortcut: "ctrl+x x", Description: "Export session transcript"},
	{Category: "Session", Title: "View queued prompts", Command: "__queued_prompts__", Shortcut: "ctrl+x q", Description: "View queued prompts"},
	{Category: "Session", Title: "Jump to next user message", Command: "__jump_next_user__", Description: "Jump to next user message"},
	{Category: "Session", Title: "Jump to previous user message", Command: "__jump_prev_user__", Description: "Jump to previous user message"},
	{Category: "Session", Title: "Jump to last user message", Command: "__jump_last_user__", Shortcut: "alt+end", Description: "Jump to last user message"},
	{Category: "Session", Title: "Toggle scrollbar", Command: "__toggle_scrollbar__", Description: "Toggle transcript scrollbar"},
	{Category: "Session", Title: "Toggle turn tokens", Command: "__toggle_turn_tokens__", Description: "Toggle per-turn token display"},
	{Category: "Session", Title: "Toggle subagent picker", Command: "__toggle_composer_drawer__", Description: "Toggle subagent picker"},
	{Category: "Session", Title: "Switch session", Command: "/sessions", Shortcut: "ctrl+x l", Description: "Switch session"},
	{Category: "Session", Title: "New session", Command: "/new", Shortcut: "ctrl+x n", Description: "New session"},
	{Category: "Session", Title: "Clear session", Command: "/clear", Description: "Clear session"},
	{Category: "Session", Title: "Open session or project", Command: "/open", Description: "Open session or project"},
	{Category: "Session", Title: "Change working directory", Command: "/cd", Description: "Change working directory"},
	{Category: "Session", Title: "Manage workspaces", Command: "/worktrees", Description: "Manage workspaces"},
	// VCS
	{Category: "VCS", Title: "Open diff viewer", Command: "__diff_viewer__", Description: "Open diff viewer"},
	// System
	{Category: "System", Title: "Usage statistics", Command: "/stats", Description: "Usage statistics"},
	{Category: "System", Title: "Plugins", Command: "/plugins", Description: "Plugins"},
	{Category: "System", Title: "Show release highlights", Command: "/highlights", Description: "Show release highlights"},
	{Category: "System", Title: "Open settings", Command: "/settings", Description: "Open settings"},
	{Category: "System", Title: "View status", Command: "/status", Shortcut: "ctrl+x s", Description: "View status"},
	{Category: "System", Title: "Pair device", Command: "/pair", Description: "Pair device"},
	{Category: "System", Title: "Reload configuration", Command: "/reload", Description: "Reload configuration"},
	{Category: "System", Title: "View debug info", Command: "/debug", Description: "View debug info"},
	{Category: "System", Title: "Switch theme", Command: "/themes", Description: "Switch theme"},
	{Category: "System", Title: "Help", Command: "/help", Description: "Help"},
	{Category: "System", Title: "Exit the app", Command: "/exit", Shortcut: "ctrl+c, ctrl+d, ctrl+x q", Description: "Exit the app"},
	// Agent
	{Category: "Agent", Title: "Switch model", Command: "/models", Shortcut: "ctrl+x m", Description: "Switch model"},
	{Category: "Agent", Title: "Switch agent", Command: "/agents", Shortcut: "ctrl+x a", Description: "Switch agent"},
	{Category: "Agent", Title: "View usage", Command: "/usage", Description: "View usage"},
	{Category: "Agent", Title: "MCP servers", Command: "/mcps", Description: "MCP servers"},
	{Category: "Agent", Title: "Switch model variant", Command: "/thinking", Shortcut: "ctrl+t", Description: "Switch model variant"},
	{Category: "Agent", Title: "Switch model speed", Command: "/speed", Description: "Switch model speed"},
	{Category: "Agent", Title: "Skills", Command: "/skills", Description: "Skills"},
	// Integration
	{Category: "Integration", Title: "Connect an integration", Command: "/connect", Description: "Connect an integration"},
	// Prompt
	{Category: "Prompt", Title: "Open editor", Command: "/editor", Shortcut: "ctrl+x e", Description: "Open editor"},
	{Category: "Prompt", Title: "Ask a side question", Command: "__btw_prefill__", Description: "Ask a one-shot side question (/btw)"},
	{Category: "Prompt", Title: "Stash prompt", Command: "/stash", Description: "Stash current prompt"},
	{Category: "Prompt", Title: "Pop stash", Command: "/stash pop", Description: "Pop most recent stashed prompt"},
	{Category: "Prompt", Title: "List stash", Command: "/stash list", Description: "Browse stashed prompts"},
}

// defaultPaletteItems is kept as an alias to homePaletteItems for existing callers/tests.
var defaultPaletteItems = homePaletteItems

type formState struct {
	formID     string
	fieldIdx   int
	optIdx     int
	multiCheck map[string]map[string]bool // fieldID -> optionValue -> checked
	singlePick map[string]string          // fieldID -> optionValue
	otherText  map[string]string          // fieldID -> free-text / "Other" input
	otherFocus bool                       // true when typing into "Other" or a text field
}

type session struct {
	mu sync.Mutex

	env   fe.Env
	cols  int
	rows  int
	theme ThemePalette

	mainNodes []treeNode
	dockNodes []treeNode
	overlays  []treeNode

	// Fullscreen alternate-screen differential renderer state.
	prevLines   []string
	prevWidth   int
	prevHeight  int
	inAltScr    bool
	mouseActive bool
	noColor     bool
	suspended   bool
	closed      bool
	stopResize  func()
	spinFrame   int
	spinRunning bool
	spinCancel  chan struct{}

	// Interactive UX state.
	sidebarHidden   bool
	leaderPending   bool
	lastFrameTheme  string
	lastStatusTheme string
	detailsExpanded bool
	scrollOffset    int
	maxScroll       int

	paletteOpen       bool
	paletteQuery      string
	paletteIdx        int
	helpOpen          bool
	themeFilterNodeID string
	themeFilterQuery  string
	themeFilterIdx    int
	form              formState
	// Session-view parity state: verbosity, per-group/tool disclosure, permission card,
	// FindBar, session modals (Timeline/MessageActions/ExecuteDetail/QueuedPrompts),
	// scrollbar toggle, diff view mode, and mouse click hit-testing.
	verbosity            sessionVerbosity
	groupExpanded        map[string]bool
	expandedToolIDs      map[string]bool
	diffViewMode         string // "" (auto) | "unified" | "split"
	diffSinglePatch      bool
	scrollSpeed          float64 // 0 defaults to 3.00 (upstream dialog-config.tsx:243)
	scrollAcceleration   bool
	showScrollbar        bool
	showTranscriptImages bool
	permCard             permissionCardState
	find                 findState
	findNeedsCenter      bool
	sessionModal         sessionModalState
	userMessages         []transcriptUserMessage
	hitTargets           []transcriptHitTarget
	transcriptTopRow     int
	lastTranscriptStart  int
	lastTranscriptBudget int
	lastTranscriptTotal  int
	jumpRow              int
	queuedDockStartRow   int
	queuedDockEndRow     int
	// Live queued messages from PiG Frame.QueuedMessages (PiG >= 50547432fc).
	frameQueued []string
	toastTimer  *time.Timer
	// Text for which the empty slash-autocomplete popup ("No matching commands") was dismissed with Esc.
	emptyACDismissedText string
	dialogs              *dialogManager
	prompt               *promptState
	tabs                 *tabBarState

	// Hardware cursor state (0-based row, col) computed during composeFrameLocked.
	hwCursorRow int
	hwCursorCol int
	hwCursorOK  bool
	// Last terminal title written via OSC 0 (matching upstream app.tsx:657-681).
	lastTerminalTitle string

	// Tracks whether startup failed-plugins toast has already been surfaced for the current set.
	failedPluginsToastKey string
}

// Compile-time checks for D91 StructuredTranscriptSession, ScreenSession, and HardwareCursorSession.
var (
	_ fe.StructuredTranscriptSession = (*session)(nil)
	_ fe.ScreenSession               = (*session)(nil)
	_ fe.HardwareCursorSession       = (*session)(nil)
)

func (s *session) HardwareCursor() (row, col int, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.suspended || !s.hwCursorOK {
		return 0, 0, false
	}
	return s.hwCursorRow, s.hwCursorCol, true
}
func (s *session) Screen() (fe.Screen, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.suspended {
		return fe.Screen{}, false
	}
	cols, rows := s.cols, s.rows
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}
	return fe.Screen{Columns: cols, Rows: rows}, true
}

func (s *session) mouseDisabled() bool {
	return s.env.Getenv != nil && s.env.Getenv("PIG_OPENCODE_NO_MOUSE") == "1"
}

func (s *session) enterAltScreenLocked() {
	if s.inAltScr || s.env.Out == nil {
		return
	}
	seq := "\x1b[?1049h\x1b[2J\x1b[H"
	if !s.mouseDisabled() {
		seq += "\x1b[?1000h\x1b[?1006h"
		s.mouseActive = true
	}
	_, _ = io.WriteString(s.env.Out, seq)
	s.inAltScr = true
}

func (s *session) leaveAltScreenLocked() {
	if !s.inAltScr || s.env.Out == nil {
		return
	}
	var seq string
	if s.mouseActive {
		seq = "\x1b[?1006l\x1b[?1000l"
		s.mouseActive = false
	}
	seq += "\x1b[?25h\x1b[?1049l"
	_, _ = io.WriteString(s.env.Out, seq)
	s.inAltScr = false
}

func (s *session) StructuredTranscript() fe.StructuredTranscriptOptions {
	return fe.StructuredTranscriptOptions{
		Toasts:         true,
		AssistantTurns: true,
		FormCards:      true,
	}
}

func (s *session) InputReady() {}

func (s *session) Columns() (main, dock int) {
	// Return (0, 0) so PiG uses the live terminal width on every frame.
	return 0, 0
}

func isTerminalQueryResponse(data string) bool {
	if data == "" {
		return false
	}
	// OSC 10 / 11 / 4 color query replies: \x1b]10;... \x1b]11;... \x1b]4;...
	if strings.HasPrefix(data, "\x1b]10;") || strings.HasPrefix(data, "\x1b]11;") || strings.HasPrefix(data, "\x1b]4;") {
		return true
	}
	// DA1 reply: \x1b[?...c
	if strings.HasPrefix(data, "\x1b[?") && strings.HasSuffix(data, "c") {
		return true
	}
	// Light/dark mode report: \x1b[?997;1n or \x1b[?997;2n
	if strings.HasPrefix(data, "\x1b[?997;") && strings.HasSuffix(data, "n") {
		return true
	}
	return false
}

func (s *session) HandleInput(data string) bool {
	if isTerminalQueryResponse(data) {
		return false
	}
	if tui.IsKeyRelease(data) {
		return false
	}
	s.mu.Lock()
	if s.closed || s.suspended {
		s.mu.Unlock()
		return false
	}

	// 0. Generic modal dialog stack (dialog_manager.go) — checked before host fe.Selector
	// when an upgraded dialog (e.g. DialogModel) is active on top of a host selector.
	if s.dialogs != nil && s.dialogs.Active() != nil {
		out := s.handleDialogInputLocked(data)
		if out.Handled {
			_ = s.paintLocked()
			s.mu.Unlock()
			if out.Act != nil && s.env.Act != nil {
				s.env.Act(*out.Act)
			}
			if out.Edit != nil && s.env.Edit != nil {
				s.env.Edit(*out.Edit)
			}
			if out.SendCmd != "" && s.env.Send != nil {
				s.env.Send(out.SendCmd)
			}
			return true
		}
	}

	// Never hijack active PiG Selector, Settings, or Overlay modals — except
	// searchable type-to-filter enhancement on the OpenCode theme picker.
	if selID, sel, ok := s.findSelectorWithIDLocked(); ok {
		s.leaderPending = false
		handled, act := s.handleSelectorDialogInputLocked(selID, sel, data)
		if handled {
			_ = s.paintLocked()
		}
		s.mu.Unlock()
		if act != nil && s.env.Act != nil {
			s.env.Act(*act)
		}
		return handled
	}
	if _, ok := s.findSettingsLocked(); ok {
		s.leaderPending = false
		s.mu.Unlock()
		return false
	}
	if len(s.overlays) > 0 {
		s.leaderPending = false
		s.mu.Unlock()
		return false
	}

	// 1. Help modal (/help or Ctrl+X h).
	if s.helpOpen {
		if tui.MatchesKey(data, tui.Key.Escape) || tui.MatchesKey(data, tui.Key.Enter) || data == "\n" || tui.MatchesKey(data, tui.Key.Ctrl("c")) {
			s.helpOpen = false
			_ = s.paintLocked()
		}
		s.mu.Unlock()
		return true
	}
	// 1a0. Session diff viewer, /btw modal, and composer subagent drawer (session_features.go).
	if s.handleDiffViewerInputLocked(data) || s.handleBtwModalInputLocked(data) {
		_ = s.paintLocked()
		s.mu.Unlock()
		return true
	}
	if handled, drawerCmd := s.handleComposerDrawerInputLocked(data); handled {
		_ = s.paintLocked()
		s.mu.Unlock()
		if drawerCmd != "" && s.env.Send != nil {
			s.env.Send(drawerCmd)
		}
		return true
	}
	// 1a. Session native modals (Timeline, Message Actions, Execute Detail, Queued Prompts).
	if s.sessionModal.kind != sessionModalNone {
		handled, sendCmd, editDraft := s.handleSessionModalInputLocked(data)
		var edLen int
		if editDraft != "" {
			if ed, hasEd := s.findEditorLocked(); hasEd {
				edLen = utf16Len(ed.Text)
			}
		}
		if handled {
			_ = s.paintLocked()
		}
		s.mu.Unlock()
		if sendCmd != "" && s.env.Send != nil {
			s.env.Send(sendCmd)
		}
		if editDraft != "" && s.env.Edit != nil {
			s.env.Edit(fe.Edit{From: 0, To: edLen, Text: editDraft, Cursor: utf16Len(editDraft), Len: edLen})
		}
		return handled
	}

	// 1b. Command Palette modal (Ctrl+P).
	if s.paletteOpen {
		handled, sendCmd := s.handlePaletteInputLocked(data)
		prefill := ""
		switch sendCmd {
		case "__verbosity_cycle__":
			s.verbosity = nextVerbosity(s.verbosity)
			s.detailsExpanded = s.verbosity == verbosityHigh
			sendCmd = ""
		case "__queued_prompts__":
			s.openQueuedPromptsModalLocked()
			sendCmd = ""
		case "__toggle_scrollbar__":
			s.ToggleScrollbarLocked()
			sendCmd = ""
		case "__toggle_turn_tokens__":
			s.ToggleTurnTokensLocked()
			sendCmd = ""
		case "__diff_viewer__":
			s.OpenDiffViewerLocked()
			sendCmd = ""
		case "__toggle_composer_drawer__":
			s.ToggleComposerDrawerLocked()
			sendCmd = ""
		case "__jump_next_user__":
			s.JumpNextUserMessageLocked()
			sendCmd = ""
		case "__jump_prev_user__":
			s.JumpPrevUserMessageLocked()
			sendCmd = ""
		case "__jump_last_user__":
			s.JumpLastUserMessageLocked()
			sendCmd = ""
		case "__btw_prefill__":
			prefill = "/btw "
			sendCmd = ""
		default:
			if sendCmd != "" {
				if intercepted, nextCmd := s.maybeInterceptSlashCommandLocked(sendCmd); intercepted {
					sendCmd = nextCmd
				}
			}
		}
		var edLen int
		if prefill != "" {
			if ed, hasEd := s.findEditorLocked(); hasEd {
				edLen = utf16Len(ed.Text)
			}
		}
		if handled {
			_ = s.paintLocked()
		}
		s.mu.Unlock()
		if prefill != "" && s.env.Edit != nil {
			s.env.Edit(fe.Edit{From: 0, To: edLen, Text: prefill, Cursor: utf16Len(prefill), Len: edLen})
		} else if sendCmd != "" && s.env.Send != nil {
			s.env.Send(sendCmd)
		}
		return handled
	}
	// 2. Active inline FormCard in RegionMain.
	if card, ok := s.findFormCardLocked(); ok {
		// Auto-close FindBar when a permission or form card arrives (matching find-view.tsx).
		s.find.open = false
		var handled bool
		var submit *fe.FormSubmit
		if isPermissionFormCard(card) {
			handled, submit = s.handlePermissionCardInputLocked(card, data)
		} else {
			handled, submit = s.handleFormCardInputLocked(card, data)
		}
		if handled {
			_ = s.paintLocked()
		}
		s.mu.Unlock()
		if submit != nil && s.env.SubmitForm != nil {
			s.env.SubmitForm(*submit)
		}
		return handled
	}

	// 2b. Inline FindBar (replaces prompt while open, preserving prompt draft).
	if s.find.open {
		if s.handleFindBarInputLocked(data) {
			_ = s.paintLocked()
			s.mu.Unlock()
			return true
		}
	}

	// 3. Leader chord second key (after Ctrl+X).
	if s.leaderPending {
		s.leaderPending = false
		leaderKey := data
		if decoded, ok := tui.DecodePrintableKey(data); ok && decoded != "" {
			leaderKey = decoded
		}
		var sendCmd string
		var prefill string
		repainted := false
		switch strings.ToLower(leaderKey) {
		case "b":
			s.sidebarHidden = !s.sidebarHidden
			_ = s.paintLocked()
			repainted = true
		case "n":
			sendCmd = "/new"
		case "u":
			sendCmd = "/undo"
		case "r":
			sendCmd = "/redo"
		case "y":
			sendCmd = "/copy"
		case "x":
			s.openExportOptionsDialogLocked()
			_ = s.paintLocked()
			repainted = true
		case "f":
			if s.parseStatusesLocked().sessionFind {
				if s.hasConversationLocked() {
					s.find.open = true
					s.findNeedsCenter = true
					_ = s.paintLocked()
					repainted = true
				} else {
					prefill = "/find "
				}
			} else {
				// Upstream gates <leader>f on experimental["session-find"] (off by default).
				_ = s.paintLocked()
				s.mu.Unlock()
				return true
			}
		case "c":
			sendCmd = "/compact"
		case "a":
			s.openAgentDialogLocked()
			_ = s.paintLocked()
			repainted = true
		case "e":
			sendCmd = "/editor"
		case "g":
			if s.hasConversationLocked() && len(s.userMessages) > 0 {
				s.openTimelineModalLocked()
				_ = s.paintLocked()
				repainted = true
			} else {
				sendCmd = "/timeline"
			}
		case "v":
			// Cycle verbosity: low -> medium -> high -> low.
			s.verbosity = nextVerbosity(s.verbosity)
			s.detailsExpanded = s.verbosity == verbosityHigh
			_ = s.paintLocked()
			repainted = true
		case "q":
			s.openQueuedPromptsModalLocked()
			_ = s.paintLocked()
			repainted = true
		case "i":
			if s.OpenImagePreviewDialogLocked() {
				_ = s.paintLocked()
				repainted = true
			}
		case "l":
			s.openSessionsDialogLocked()
			_ = s.paintLocked()
			repainted = true
		case "m":
			sendCmd = "/models"
		case "s":
			s.openStatusDialogLocked()
			_ = s.paintLocked()
			repainted = true
		default:
			// Unrecognized leader key: cancel leader cleanly and clear indicator.
			_ = s.paintLocked()
			s.mu.Unlock()
			return true
		}
		var edLen int
		if prefill != "" {
			if ed, hasEd := s.findEditorLocked(); hasEd {
				edLen = utf16Len(ed.Text)
			}
		}
		if !repainted {
			_ = s.paintLocked()
		}
		s.mu.Unlock()
		if sendCmd != "" && s.env.Send != nil {
			s.env.Send(sendCmd)
		} else if prefill != "" && s.env.Edit != nil {
			s.env.Edit(fe.Edit{From: 0, To: edLen, Text: prefill, Cursor: utf16Len(prefill), Len: edLen})
		}
		_ = repainted
		return true
	}

	// 4. Ctrl+P: open Command Palette.
	if tui.MatchesKey(data, tui.Key.Ctrl("p")) {
		s.paletteOpen = true
		s.paletteQuery = ""
		s.paletteIdx = 0
		_ = s.paintLocked()
		s.mu.Unlock()
		return true
	}
	// 4b. Ctrl+T: cycle thinking/reasoning variant when idle (handled natively so it
	// never conflicts with PiG's built-in ctrl+t binding).
	if tui.MatchesKey(data, tui.Key.Ctrl("t")) {
		if _, working := s.findWorkingLocked(); !working {
			s.mu.Unlock()
			if s.env.Send != nil {
				s.env.Send("/thinking")
			}
			return true
		}
		s.mu.Unlock()
		return false
	}

	// 4c0. Floating toast mouse click (dismiss or activate action such as `› Open plugins`).
	if s.dialogs != nil && s.dialogs.hasToastRect {
		if handled, toastCmd := s.handleToastMouseLocked(data); handled {
			_ = s.paintLocked()
			s.mu.Unlock()
			if toastCmd != "" {
				if s.env.Send != nil {
					s.env.Send(toastCmd)
				}
			}
			return true
		}
	}

	// 4c1. Tab strip mouse clicks/wheel on row 0 (tabs_strip.go).
	if s.tabs != nil {
		if handled, tabCmd := s.handleTabMouseLocked(data); handled {
			s.mu.Unlock()
			if tabCmd != "" && s.env.Send != nil {
				s.env.Send(tabCmd)
			}
			return true
		}
	}

	// 4c2. Mouse left-click on transcript items (groups, tools, execute detail, user messages, jump-to-latest, queued dock).
	if s.hasConversationLocked() && s.handleSessionMouseClickLocked(data) {
		_ = s.paintLocked()
		s.mu.Unlock()
		return true
	}

	// 4d. Transcript scrolling: PgUp/PgDn, Shift+Up/Shift+Down, Ctrl+U (empty editor),
	// End (when scrolled up + empty editor), and SGR/X10 mouse wheel events.
	if s.hasConversationLocked() {
		if delta, jumpBottom, ok := s.parseScrollInputLocked(data); ok {
			if jumpBottom {
				s.scrollOffset = 0
			} else {
				s.scrollOffset += delta
				if s.scrollOffset < 0 {
					s.scrollOffset = 0
				}
				if s.scrollOffset > s.maxScroll {
					s.scrollOffset = s.maxScroll
				}
			}
			_ = s.paintLocked()
			s.mu.Unlock()
			return true
		}
	}
	// 5. Ctrl+X: start leader chord and repaint footer indicator.
	if tui.MatchesKey(data, tui.Key.Ctrl("x")) {
		s.leaderPending = true
		_ = s.paintLocked()
		s.mu.Unlock()
		return true
	}
	// 6. Ctrl+B: background active tool when working, otherwise toggle sidebar visibility.
	if tui.MatchesKey(data, tui.Key.Ctrl("b")) {
		if _, working := s.findWorkingLocked(); working {
			s.mu.Unlock()
			if s.env.Send != nil {
				s.env.Send("/background")
			}
			return true
		}
		s.sidebarHidden = !s.sidebarHidden
		_ = s.paintLocked()
		s.mu.Unlock()
		return true
	}

	// 6b. Ctrl+O: open file/workspace picker.
	if tui.MatchesKey(data, tui.Key.Ctrl("o")) {
		s.mu.Unlock()
		if s.env.Send != nil {
			s.env.Send("/open")
		}
		return true
	}

	// 6c. F2: cycle recent model.
	if tui.MatchesKey(data, tui.Key.F2) || data == "\x1b[1;1Q" {
		s.mu.Unlock()
		if s.env.Send != nil {
			s.env.Send("/models --recent")
		}
		return true
	}

	// 6d. Prompt features (two-press Escape interrupt, bracketed paste chips, exit words, shell Ctrl+C).
	if pout := s.handlePromptInputLocked(data); pout.Handled {
		_ = s.paintLocked()
		s.mu.Unlock()
		if pout.Edit != nil && s.env.Edit != nil {
			s.env.Edit(*pout.Edit)
		}
		if pout.SendCmd != "" && s.env.Send != nil {
			s.env.Send(pout.SendCmd)
		}
		return true
	}

	// 7. Escape while in shell mode (editor starts with `!`): exit shell mode by clearing leading `!`.
	if tui.MatchesKey(data, tui.Key.Escape) {
		if ed, hasEd := s.findEditorLocked(); hasEd {
			if strings.HasPrefix(ed.Text, "!") {
				edLen := utf16Len(ed.Text)
				rest := ed.Text[1:]
				s.mu.Unlock()
				if s.env.Edit != nil {
					s.env.Edit(fe.Edit{From: 0, To: edLen, Text: rest, Cursor: utf16Len(rest), Len: edLen})
				}
				return true
			}
			if ed.Autocomplete != nil && len(ed.Autocomplete.Items) > 0 {
				// Remember the text so once PiG closes its autocomplete popup, the frontend
				// does not immediately re-open the fallback "No matching commands" popup.
				s.emptyACDismissedText = ed.Text
				s.mu.Unlock()
				return false
			}
			if s.isEmptySlashAutocompleteVisibleLocked(ed) {
				s.emptyACDismissedText = ed.Text
				_ = s.paintLocked()
				s.mu.Unlock()
				return true
			}
		}
		// Upstream routes/session/index.tsx: Escape only closes the sidebar overlay when
		// viewport is narrow (< sidebarMinCols = 120), never hiding the docked wide sidebar.
		if _, working := s.findWorkingLocked(); !working && !s.sidebarHidden && s.cols < sidebarMinCols && s.hasConversationLocked() {
			s.sidebarHidden = true
			_ = s.paintLocked()
			s.mu.Unlock()
			return true
		}
	}

	// 8. Enter / Tab when slash autocomplete popup is open, or Enter on native modal slash commands:
	// Matches upstream autocomplete.tsx:483-504, 624-635, 710-730:
	//   - Both Enter (`prompt.autocomplete.select`) and Tab (`prompt.autocomplete.complete`) invoke
	//     the highlighted option's `onSelect`: commands without required arguments run immediately
	//     (clearing the `/...` token), while commands that take arguments insert `/<name> `.
	//   - When no popup is open (or exact command typed), Enter on native modal commands opens
	//     the corresponding OpenCode dialog directly.
	if isEnter := tui.MatchesKey(data, tui.Key.Enter) || data == "\n"; isEnter || tui.MatchesKey(data, tui.Key.Tab) {
		if ed, hasEd := s.findEditorLocked(); hasEd {
			ac := ed.Autocomplete
			if ac != nil && ac.IsSlash && len(ac.Items) > 0 {
				idx := ac.Selected
				if idx < 0 || idx >= len(ac.Items) {
					idx = 0
				}
				item := ac.Items[idx]
				cmdName := strings.TrimSpace(item.Value)
				if cmdName == "" {
					cmdName = strings.TrimSpace(item.Label)
				}
				if cmdName != "" && !strings.HasPrefix(cmdName, "/") {
					cmdName = "/" + cmdName
				}
				edLen := utf16Len(ed.Text)
				if slashCommandRequiresArgs(cmdName) {
					nextText := cmdName + " "
					s.mu.Unlock()
					if s.env.Edit != nil {
						s.env.Edit(fe.Edit{From: 0, To: edLen, Text: nextText, Cursor: utf16Len(nextText), Len: edLen})
					}
					return true
				}
				if intercepted, nextCmd := s.maybeInterceptSlashCommandLocked(cmdName); intercepted {
					_ = s.paintLocked()
					s.mu.Unlock()
					if s.env.Edit != nil {
						s.env.Edit(fe.Edit{From: 0, To: edLen, Text: "", Cursor: 0, Len: edLen})
					}
					if nextCmd != "" && s.env.Send != nil {
						s.env.Send(nextCmd)
					}
					return true
				}
				// Non-modal slash command without required arguments: clear editor and run immediately.
				s.mu.Unlock()
				if s.env.Edit != nil {
					s.env.Edit(fe.Edit{From: 0, To: edLen, Text: "", Cursor: 0, Len: edLen})
				}
				if s.env.Send != nil {
					s.env.Send(cmdName)
				}
				return true
			}
			if isEnter && strings.HasPrefix(strings.TrimSpace(ed.Text), "/") {
				// Upstream prompt/index.tsx:1181: Enter is swallowed ONLY while autocomplete popup is visible.
				if s.isEmptySlashAutocompleteVisibleLocked(ed) {
					s.mu.Unlock()
					return true
				}
				// Upstream prompt/index.tsx:1197-1215 (`submitInner`):
				// With autocomplete popup closed:
				//   Case 1 (keymap command with `arguments: true`: /cd, /btw, /rename):
				//     `argumentSlash()` matches and runs immediately even without a connected model
				//     (prompt/index.tsx:175-185, 1197, 1206-1210).
				//   Case 2 (server command: /init, /review, /automation, or custom command):
				//     requires a connected model (prompt/index.tsx:1211-1227), then dispatches
				//     `client.api.session.command` (prompt/index.tsx:1376-1393).
				//   Case 3 (keymap command without `arguments: true`, e.g. /help, /themes) and
				//   Case 4 (unrecognized /word, e.g. /nosuch):
				//     `argumentSlash()` is undefined and `isCommand` is false, so both fall through
				//     to `promptModelWarning()` if no model is connected (prompt/index.tsx:1223-1227)
				//     or send the literal `/...` text as a normal user prompt (prompt/index.tsx:1394-1438).
				slashHead := parseSlashCommandName(ed.Text)
				if isKeymapArgumentSlash(slashHead) {
					if intercepted, nextCmd := s.maybeInterceptSlashCommandLocked(ed.Text); intercepted {
						edLen := utf16Len(ed.Text)
						_ = s.paintLocked()
						s.mu.Unlock()
						if s.env.Edit != nil {
							s.env.Edit(fe.Edit{From: 0, To: edLen, Text: "", Cursor: 0, Len: edLen})
						}
						if nextCmd != "" && s.env.Send != nil {
							s.env.Send(nextCmd)
						}
						return true
					}
					// Argument keymap slash command handled by extension (/cd, /btw, /rename <arg>):
					// clear editor and run via Send immediately without requiring a connected model.
					rawCmd := ed.Text
					edLen := utf16Len(ed.Text)
					s.mu.Unlock()
					if s.env.Edit != nil {
						s.env.Edit(fe.Edit{From: 0, To: edLen, Text: "", Cursor: 0, Len: edLen})
					}
					if s.env.Send != nil {
						s.env.Send(rawCmd)
					}
					return true
				}
				if !s.hasConnectedModelLocked() {
					s.ensureDialogsLocked().PushToast(ToastItem{
						Message:  "Connect an integration to send prompts",
						Variant:  ToastWarning,
						Duration: 3 * time.Second,
					})
					s.scheduleToastTimerLocked()
					s.openIntegrationsDialogLocked("")
					_ = s.paintLocked()
					s.mu.Unlock()
					return true
				}
				if !s.isServerOrCustomSlashCommandLocked(slashHead) {
					// Case 3 & 4 with a connected model: send literal `/word` text as a plain user
					// prompt rather than letting PiG's SlashRegistry execute it as a command.
					rawPrompt := ed.Text
					edLen := utf16Len(ed.Text)
					s.mu.Unlock()
					if s.env.Edit != nil {
						s.env.Edit(fe.Edit{From: 0, To: edLen, Text: "", Cursor: 0, Len: edLen})
					}
					if s.env.Send != nil {
						s.env.Send("/__opencode_literal_prompt " + rawPrompt)
					}
					return true
				}
				// Case 2 (server command with connected model): fall through to PiG's Enter
				// handler so the extension server command executes.
			}
			// Upstream component/prompt/index.tsx:1223-1227: when no model/provider is connected,
			// submitInner calls promptModelWarning() for normal prompts and `!` shell mode
			// (before the `usesModel` check at line 1228).
			if isEnter && !s.hasConnectedModelLocked() {
				trimmed := strings.TrimSpace(ed.Text)
				if trimmed != "" {
					s.ensureDialogsLocked().PushToast(ToastItem{
						Message:  "Connect an integration to send prompts",
						Variant:  ToastWarning,
						Duration: 3 * time.Second,
					})
					s.scheduleToastTimerLocked()
					s.openIntegrationsDialogLocked("")
					_ = s.paintLocked()
					s.mu.Unlock()
					return true
				}
			}
		}
	}
	// 9. Shift+Tab (always) or bare Tab (ONLY when editor is empty and no autocomplete dock is visible).
	isShiftTab := tui.MatchesKey(data, tui.Key.Shift(tui.Key.Tab))
	isBareTab := tui.MatchesKey(data, tui.Key.Tab)
	if isShiftTab || isBareTab {
		if isBareTab {
			ed, hasEd := s.findEditorLocked()
			if hasEd && ed.Text != "" {
				s.mu.Unlock()
				return false
			}
			if _, hasAC := s.findDockBelowLocked(); hasAC {
				s.mu.Unlock()
				return false
			}
		}
		st := s.parseStatusesLocked()
		cmd := "/plan"
		if strings.EqualFold(st.agent, "Plan") {
			cmd = "/build"
		}
		s.mu.Unlock()
		if s.env.Send != nil {
			s.env.Send(cmd)
		}
		return true
	}
	s.mu.Unlock()
	return false
}

// parseScrollInputLocked recognizes transcript scroll keys and mouse wheel events.
// Positive delta scrolls UP (into history); negative delta scrolls DOWN (toward latest).
func (s *session) parseScrollInputLocked(data string) (delta int, jumpBottom bool, ok bool) {
	halfPage := s.rows / 2
	if halfPage < 1 {
		halfPage = 1
	}
	editorEmpty := true
	if ed, hasEd := s.findEditorLocked(); hasEd && ed.Text != "" {
		editorEmpty = false
	}

	switch {
	case tui.MatchesKey(data, tui.Key.PageUp) || tui.MatchesKey(data, tui.Key.Shift(tui.Key.Up)):
		return halfPage, false, true
	case tui.MatchesKey(data, tui.Key.PageDown) || tui.MatchesKey(data, tui.Key.Shift(tui.Key.Down)):
		return -halfPage, false, true
	case tui.MatchesKey(data, tui.Key.Ctrl("u")):
		if editorEmpty && s.maxScroll > 0 {
			return halfPage, false, true
		}
		return 0, false, false
	case tui.MatchesKey(data, tui.Key.End):
		if editorEmpty && s.scrollOffset > 0 {
			return 0, true, true
		}
		return 0, false, false
	}

	wheelStep := 3
	if s.scrollSpeed > 0 {
		wheelStep = int(s.scrollSpeed + 0.5)
		if wheelStep < 1 {
			wheelStep = 1
		}
	}
	// SGR mouse wheel: \x1b[<64;x;yM (wheel up) / \x1b[<65;x;yM (wheel down).
	if strings.HasPrefix(data, "\x1b[<") && (strings.HasSuffix(data, "M") || strings.HasSuffix(data, "m")) {
		body := data[3 : len(data)-1]
		if semi := strings.IndexByte(body, ';'); semi > 0 {
			switch body[:semi] {
			case "64":
				return wheelStep, false, true
			case "65":
				return -wheelStep, false, true
			}
		}
	}

	// Legacy X10 mouse wheel: \x1b[M<cb><cx><cy> where cb=96 (wheel up) or 97 (wheel down).
	if len(data) == 6 && strings.HasPrefix(data, "\x1b[M") {
		switch data[3] {
		case 96:
			return wheelStep, false, true
		case 97:
			return -wheelStep, false, true
		}
	}
	return 0, false, false
}

func isThemeSelector(sel fe.Selector) bool {
	title := strings.ToLower(strings.TrimSpace(sel.Title))
	if !strings.Contains(title, "theme") {
		return false
	}
	for _, it := range sel.Items {
		if _, ok := LookupTheme(it.Label); ok {
			return true
		}
	}
	return false
}

func filterThemeSelectorItems(items []fe.SelectorItem, query string) []fe.SelectorItem {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return items
	}
	out := make([]fe.SelectorItem, 0, len(items))
	for _, it := range items {
		if strings.Contains(strings.ToLower(it.Label), q) || strings.Contains(strings.ToLower(it.Detail), q) {
			out = append(out, it)
		}
	}
	return out
}

func (s *session) handleThemeSelectorInputLocked(selID string, sel fe.Selector, data string) (handled bool, act *fe.Action) {
	if s.themeFilterNodeID != selID {
		s.themeFilterNodeID = selID
		s.themeFilterQuery = ""
		s.themeFilterIdx = 0
		matchedCurrent := false
		for i, it := range sel.Items {
			if strings.EqualFold(strings.TrimSpace(it.Label), s.theme.Name) {
				s.themeFilterIdx = i
				matchedCurrent = true
				break
			}
		}
		if !matchedCurrent {
			for i, it := range sel.Items {
				if it.ID == sel.Selected {
					s.themeFilterIdx = i
					break
				}
			}
		}
	}
	items := filterThemeSelectorItems(sel.Items, s.themeFilterQuery)
	switch {
	case tui.MatchesKey(data, tui.Key.Escape) || tui.MatchesKey(data, tui.Key.Ctrl("c")):
		if s.themeFilterQuery != "" {
			s.themeFilterQuery = ""
			s.themeFilterIdx = 0
			return true, nil
		}
		s.themeFilterNodeID = ""
		s.themeFilterQuery = ""
		s.themeFilterIdx = 0
		return true, &fe.Action{Node: selID, Kind: fe.Dismiss}
	case tui.MatchesKey(data, tui.Key.Up):
		if len(items) > 0 {
			s.themeFilterIdx--
			if s.themeFilterIdx < 0 {
				s.themeFilterIdx = len(items) - 1
			}
			return true, &fe.Action{Node: selID, Kind: fe.Highlight, Item: items[s.themeFilterIdx].ID}
		}
		return true, nil
	case tui.MatchesKey(data, tui.Key.Down):
		if len(items) > 0 {
			s.themeFilterIdx = (s.themeFilterIdx + 1) % len(items)
			return true, &fe.Action{Node: selID, Kind: fe.Highlight, Item: items[s.themeFilterIdx].ID}
		}
		return true, nil
	case tui.MatchesKey(data, tui.Key.Enter) || data == "\n":
		if len(items) == 0 {
			return true, nil
		}
		idx := s.themeFilterIdx
		if idx < 0 || idx >= len(items) {
			idx = 0
		}
		chosenID := items[idx].ID
		s.themeFilterNodeID = ""
		s.themeFilterQuery = ""
		s.themeFilterIdx = 0
		return true, &fe.Action{Node: selID, Kind: fe.Choose, Item: chosenID}
	case tui.MatchesKey(data, tui.Key.Backspace) || data == "\b":
		if len(s.themeFilterQuery) > 0 {
			rs := []rune(s.themeFilterQuery)
			s.themeFilterQuery = string(rs[:len(rs)-1])
			s.themeFilterIdx = 0
		}
		return true, nil
	default:
		if decoded, ok := tui.DecodePrintableKey(data); ok && decoded != "" {
			s.themeFilterQuery += decoded
			s.themeFilterIdx = 0
			return true, nil
		}
		if len(data) > 0 && data[0] >= 0x20 && data[0] != 0x7f && !strings.HasPrefix(data, "\x1b") {
			s.themeFilterQuery += data
			s.themeFilterIdx = 0
			return true, nil
		}
		return false, nil
	}
}

// extractSessionJumpID recognizes a session ID or OpenCode session deep link
// pasted/typed into the Command Palette (v2.4.4):
//   - `opencode://session/<id>`
//   - `ses_<alnum/dash/underscore>`
//   - UUID (`8-4-4-4-12` hex)
//   - Hex/alphanumeric session prefix (len >= 8, contains at least one hex digit,
//     no spaces, not starting with `/`)
func extractSessionJumpID(raw string) (string, bool) {
	q := strings.TrimSpace(raw)
	if q == "" || strings.HasPrefix(q, "/") || strings.ContainsAny(q, " \t\r\n") {
		return "", false
	}
	if strings.HasPrefix(strings.ToLower(q), "opencode://session/") {
		id := strings.Trim(strings.TrimSpace(q[len("opencode://session/"):]), "/")
		if id != "" && !strings.ContainsAny(id, " \t\r\n") {
			return id, true
		}
		return "", false
	}
	if strings.HasPrefix(q, "ses_") && len(q) >= 8 {
		for _, r := range q[4:] {
			if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
				return "", false
			}
		}
		return q, true
	}
	// Standard 36-char UUID: xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx
	if len(q) == 36 && q[8] == '-' && q[13] == '-' && q[18] == '-' && q[23] == '-' {
		for i, r := range q {
			if i == 8 || i == 13 || i == 18 || i == 23 {
				continue
			}
			if !isHexDigit(r) {
				return "", false
			}
		}
		return q, true
	}
	// Session ID hex/timestamp prefix (e.g. 8+ hex/digit chars like "20261203" or "a1b2c3d4").
	if len(q) >= 8 {
		hasDigit := false
		allValid := true
		for _, r := range q {
			if r >= '0' && r <= '9' {
				hasDigit = true
				continue
			}
			if (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F') || r == '-' || r == '_' {
				continue
			}
			allValid = false
			break
		}
		if allValid && hasDigit {
			return q, true
		}
	}
	return "", false
}

func isHexDigit(r rune) bool {
	return (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')
}

func (s *session) paletteCatalogLocked() []paletteItem {
	// Upstream app.tsx:788,797,926,1064,1089 & command-palette.tsx:51-60:
	// Suggested items appear in command registration order:
	//   1. Switch session (when sessions exist)
	//   2. New session (when on session route)
	//   3. Switch model (always)
	//   4. Connect an integration (when not connected to a real user provider)
	//   5. Open settings (always)
	inSession := s.hasConversationLocked()
	base := homePaletteItems
	if inSession {
		base = sessionPaletteItems
	}
	var suggested []paletteItem
	cwd := s.effectiveCwdLocked()
	if len(s.discoverLocalSessionsLocked(cwd, filepath.Base(cwd))) > 0 {
		suggested = append(suggested, paletteItem{Category: "Suggested", Title: "Switch session", Command: "/sessions", Shortcut: "ctrl+x l", Description: "Switch session"})
	}
	if inSession {
		suggested = append(suggested, paletteItem{Category: "Suggested", Title: "New session", Command: "/new", Shortcut: "ctrl+x n", Description: "New session"})
	}
	suggested = append(suggested, paletteItem{Category: "Suggested", Title: "Switch model", Command: "/models", Shortcut: "ctrl+x m", Description: "Switch model"})
	suggested = append(suggested, paletteItem{Category: "Suggested", Title: "Connect an integration", Command: "/connect", Description: "Connect an integration"})
	suggested = append(suggested, paletteItem{Category: "Suggested", Title: "Open settings", Command: "/settings", Description: "Open settings"})

	out := make([]paletteItem, 0, len(suggested)+len(base))
	out = append(out, suggested...)
	for _, it := range base {
		if it.Category == "Suggested" {
			continue
		}
		out = append(out, it)
	}
	return out
}
func (s *session) filteredPaletteItemsLocked() []paletteItem {
	catalog := s.paletteCatalogLocked()
	raw := strings.TrimSpace(s.paletteQuery)
	q := strings.ToLower(raw)
	if q == "" {
		return catalog
	}
	// Upstream command-palette.tsx:37-50: when searching, include both commands (deduped, without Suggested)
	// and Settings items (with SearchFooter "Settings · <Category>"), scored via fuzzysort with threshold 0.7.
	type candidate struct {
		item       paletteItem
		searchText string
	}
	var cands []candidate
	var jumpItems []paletteItem
	if sessID, ok := extractSessionJumpID(raw); ok {
		jumpItems = append(jumpItems, paletteItem{
			Category:    "Session",
			Title:       "Jump to session " + sessID,
			Command:     "/resume " + sessID,
			Description: "Jump to session " + sessID,
		})
	}
	seen := make(map[string]bool)
	for _, it := range catalog {
		if it.Category == "Suggested" {
			continue
		}
		key := it.Title + "|" + it.Command
		if seen[key] {
			continue
		}
		seen[key] = true
		// Upstream command-palette.tsx:25: searchText is [command.id, command.description].
		st := ""
		if it.Command == "/themes" {
			st = "theme.switch"
		} else if it.Description != "" && it.Description != it.Title {
			st = it.Description
		}
		cands = append(cands, candidate{item: it, searchText: st})
	}
	// Add upstream settings items (dialog-config.tsx / command-palette.tsx:37-46).
	paletteSettings := []struct {
		title, cat, keywords string
	}{
		{"Theme", "Appearance", "color scheme colors"},
		{"Color mode", "Appearance", "dark mode light mode system theme"},
		{"Animations", "Appearance", "motion effects"},
		{"Sidebar", "Session", "side panel"},
		{"Scrollbar", "Session", "scroll bar"},
		{"Scroll on send", "Session", "submit scroll position jump to latest follow"},
		{"Thinking", "Session", "reasoning chain of thought"},
		{"Markdown", "Session", "syntax concealment rendering"},
		{"Tool grouping", "Session", "transcript messages reads searches"},
		{"Verbosity", "Session", "detail activity summary transcript"},
		{"Transcript images", "Session", "images inline"},
		{"TPS", "Session", "tokens per second speed"},
		{"New session location", "Session", "launch directory workspace"},
		{"Permissions", "Session", "auto accept approval"},
		{"Mode", "Tabs", ""},
		{"Scope", "Tabs", ""},
		{"Layout", "Tabs", "sidebar orientation left"},
		{"Indicators", "Tabs", "tab numbers number mode status icons"},
		{"Layout", "Diffs", "diff layout split diff unified diff"},
		{"Wrapping", "Diffs", "diff wrap word wrap line wrap"},
		{"File tree", "Diffs", "diff files"},
		{"Single patch", "Diffs", "one file selected file"},
		{"Scroll speed", "Input", "scrolling"},
		{"Acceleration", "Input", "scroll acceleration"},
		{"Mouse", "Input", "mouse capture"},
		{"Image previews", "Input", "attachments clipboard images prompt"},
		{"Window title", "Terminal", "terminal title tab title"},
		{"Copy behavior", "Terminal", "selection clipboard"},
		{"Developer tools", "Debug", "debug bar developer tools"},
	}
	for _, ps := range paletteSettings {
		cands = append(cands, candidate{
			item: paletteItem{
				Category:    "Settings · " + ps.cat,
				Title:       ps.title,
				Command:     "/settings",
				Description: ps.title,
			},
			searchText: ps.keywords,
		})
	}
	var hits []fuzzysortHeapItem[paletteItem]
	for _, c := range cands {
		ts, tok := fuzzysortSingle(raw, c.item.Title)
		cat := c.item.Category
		if strings.HasPrefix(cat, "Settings · ") {
			cat = strings.TrimPrefix(cat, "Settings · ")
		}
		cs, cok := fuzzysortSingle(raw, cat)
		ss, sok := fuzzysortSingle(raw, c.searchText)
		if !tok && !cok && !sok {
			continue
		}
		total := ts*2.0 + cs + ss
		if total < 0.7 {
			continue
		}
		// Upstream dialog-select.tsx:230-231: scoreFn returns r[0].score*2 + r[1].score + r[2].score.
		hits = append(hits, fuzzysortHeapItem[paletteItem]{
			item:  c.item,
			score: fuzzysortDenormalize(total),
		})
	}
	ranked := fuzzysortRank(hits, 0)
	out := make([]paletteItem, 0, len(jumpItems)+len(ranked))
	out = append(out, jumpItems...)
	out = append(out, ranked...)
	return out
}

func (s *session) handlePaletteInputLocked(data string) (handled bool, sendCmd string) {
	items := s.filteredPaletteItemsLocked()
	switch {
	case tui.MatchesKey(data, tui.Key.Escape) || tui.MatchesKey(data, tui.Key.Ctrl("p")) || tui.MatchesKey(data, tui.Key.Ctrl("c")):
		s.paletteOpen = false
		s.paletteQuery = ""
		s.paletteIdx = 0
		return true, ""
	case tui.MatchesKey(data, tui.Key.Up) || data == "\x10p":
		if len(items) > 0 {
			s.paletteIdx--
			if s.paletteIdx < 0 {
				s.paletteIdx = len(items) - 1
			}
		}
		return true, ""
	case tui.MatchesKey(data, tui.Key.Down):
		if len(items) > 0 {
			s.paletteIdx = (s.paletteIdx + 1) % len(items)
		}
		return true, ""
	case tui.MatchesKey(data, tui.Key.Enter) || data == "\n":
		if len(items) > 0 {
			idx := s.paletteIdx
			if idx < 0 || idx >= len(items) {
				idx = 0
			}
			sendCmd = items[idx].Command
		}
		s.paletteOpen = false
		s.paletteQuery = ""
		s.paletteIdx = 0
		return true, sendCmd
	case tui.MatchesKey(data, tui.Key.Backspace) || data == "\b":
		if len(s.paletteQuery) > 0 {
			rs := []rune(s.paletteQuery)
			s.paletteQuery = string(rs[:len(rs)-1])
			s.paletteIdx = 0
		}
		return true, ""
	default:
		if decoded, ok := tui.DecodePrintableKey(data); ok && decoded != "" {
			s.paletteQuery += decoded
			s.paletteIdx = 0
			return true, ""
		}
		// Printable single/multi-char text appends to filter query.
		if len(data) > 0 && data[0] >= 0x20 && data[0] != 0x7f && !strings.HasPrefix(data, "\x1b") {
			s.paletteQuery += data
			s.paletteIdx = 0
			return true, ""
		}
		return true, ""
	}
}

func flattenFormFields(card fe.FormCard) []fe.FormField {
	var fields []fe.FormField
	for _, sec := range card.Sections {
		fields = append(fields, sec.Fields...)
	}
	return fields
}

func isTextFormField(f fe.FormField) bool {
	switch strings.ToLower(strings.TrimSpace(f.Kind)) {
	case "text", "textarea", "number":
		return true
	default:
		return len(f.Options) == 0 && f.AllowOther
	}
}

func formFieldSlotCount(f fe.FormField) int {
	if isTextFormField(f) {
		return 0
	}
	n := len(f.Options)
	if f.AllowOther {
		n++
	}
	return n
}

func (s *session) ensureFormStateLocked(card fe.FormCard) {
	if s.form.formID == card.FormID {
		return
	}
	s.form = formState{
		formID:     card.FormID,
		fieldIdx:   0,
		optIdx:     0,
		multiCheck: make(map[string]map[string]bool),
		singlePick: make(map[string]string),
		otherText:  make(map[string]string),
	}
	fields := flattenFormFields(card)
	for _, f := range fields {
		switch strings.ToLower(f.Kind) {
		case "checkbox":
			m := make(map[string]bool)
			switch def := f.Default.(type) {
			case []string:
				for _, v := range def {
					m[v] = true
				}
			case []any:
				for _, v := range def {
					if str, ok := v.(string); ok {
						m[str] = true
					}
				}
			}
			s.form.multiCheck[f.ID] = m
		case "text", "textarea", "number":
			if str, ok := f.Default.(string); ok && str != "" {
				s.form.otherText[f.ID] = str
			}
		default:
			if str, ok := f.Default.(string); ok && str != "" {
				s.form.singlePick[f.ID] = str
			} else if len(f.Options) > 0 {
				s.form.singlePick[f.ID] = f.Options[0].Value
			}
		}
	}
	if len(fields) > 0 {
		s.syncFormFieldFocusLocked(fields[0])
	}
}

func (s *session) syncFormFieldFocusLocked(f fe.FormField) {
	if isTextFormField(f) {
		s.form.optIdx = 0
		s.form.otherFocus = true
		return
	}
	s.form.otherFocus = false
	if !strings.EqualFold(f.Kind, "checkbox") {
		picked := s.form.singlePick[f.ID]
		for i, opt := range f.Options {
			if opt.Value == picked {
				s.form.optIdx = i
				return
			}
		}
		if f.AllowOther && s.form.otherText[f.ID] != "" && picked == s.form.otherText[f.ID] {
			s.form.optIdx = len(f.Options)
			s.form.otherFocus = true
			return
		}
	}
	s.form.optIdx = 0
}

func (s *session) buildFormSubmitLocked(card fe.FormCard, fields []fe.FormField) *fe.FormSubmit {
	values := make(map[string]any, len(fields))
	for _, fld := range fields {
		switch {
		case isTextFormField(fld):
			values[fld.ID] = s.form.otherText[fld.ID]
		case strings.EqualFold(fld.Kind, "checkbox"):
			var picked []string
			m := s.form.multiCheck[fld.ID]
			for _, opt := range fld.Options {
				if m[opt.Value] {
					picked = append(picked, opt.Value)
				}
			}
			if fld.AllowOther {
				if custom := strings.TrimSpace(s.form.otherText[fld.ID]); custom != "" {
					picked = append(picked, custom)
				}
			}
			values[fld.ID] = picked
		default:
			if fld.AllowOther && strings.TrimSpace(s.form.otherText[fld.ID]) != "" &&
				(s.form.singlePick[fld.ID] == "" || s.form.singlePick[fld.ID] == s.form.otherText[fld.ID]) {
				values[fld.ID] = s.form.otherText[fld.ID]
			} else {
				values[fld.ID] = s.form.singlePick[fld.ID]
			}
		}
	}
	return &fe.FormSubmit{FormID: card.FormID, Submitted: true, Values: values}
}

func (s *session) handleFormCardInputLocked(card fe.FormCard, data string) (bool, *fe.FormSubmit) {
	s.ensureFormStateLocked(card)
	fields := flattenFormFields(card)
	if len(fields) == 0 {
		switch {
		case tui.MatchesKey(data, tui.Key.Enter) || data == "\n":
			return true, &fe.FormSubmit{FormID: card.FormID, Submitted: true, Values: map[string]any{}}
		case tui.MatchesKey(data, tui.Key.Escape):
			return true, &fe.FormSubmit{FormID: card.FormID, Submitted: false}
		default:
			return false, nil
		}
	}
	if s.form.fieldIdx < 0 || s.form.fieldIdx >= len(fields) {
		s.form.fieldIdx = 0
	}
	f := fields[s.form.fieldIdx]
	isText := isTextFormField(f)
	isMulti := strings.EqualFold(f.Kind, "checkbox")
	optCount := len(f.Options)
	slotCount := formFieldSlotCount(f)
	onOtherSlot := isText || (f.AllowOther && s.form.optIdx == optCount)

	switch {
	case tui.MatchesKey(data, tui.Key.Escape):
		return true, &fe.FormSubmit{FormID: card.FormID, Submitted: false}
	case tui.MatchesKey(data, tui.Key.Shift(tui.Key.Tab)):
		if len(fields) > 1 {
			s.form.fieldIdx--
			if s.form.fieldIdx < 0 {
				s.form.fieldIdx = len(fields) - 1
			}
			s.syncFormFieldFocusLocked(fields[s.form.fieldIdx])
		}
		return true, nil
	case tui.MatchesKey(data, tui.Key.Tab):
		if len(fields) > 1 {
			s.form.fieldIdx = (s.form.fieldIdx + 1) % len(fields)
			s.syncFormFieldFocusLocked(fields[s.form.fieldIdx])
		}
		return true, nil
	case tui.MatchesKey(data, tui.Key.Up):
		if slotCount > 0 {
			s.form.optIdx--
			if s.form.optIdx < 0 {
				s.form.optIdx = slotCount - 1
			}
			s.form.otherFocus = f.AllowOther && s.form.optIdx == optCount
			if !isMulti {
				if s.form.otherFocus {
					s.form.singlePick[f.ID] = s.form.otherText[f.ID]
				} else {
					s.form.singlePick[f.ID] = f.Options[s.form.optIdx].Value
				}
			}
		} else if len(fields) > 1 {
			s.form.fieldIdx--
			if s.form.fieldIdx < 0 {
				s.form.fieldIdx = len(fields) - 1
			}
			s.syncFormFieldFocusLocked(fields[s.form.fieldIdx])
		}
		return true, nil
	case tui.MatchesKey(data, tui.Key.Down):
		if slotCount > 0 {
			s.form.optIdx = (s.form.optIdx + 1) % slotCount
			s.form.otherFocus = f.AllowOther && s.form.optIdx == optCount
			if !isMulti {
				if s.form.otherFocus {
					s.form.singlePick[f.ID] = s.form.otherText[f.ID]
				} else {
					s.form.singlePick[f.ID] = f.Options[s.form.optIdx].Value
				}
			}
		} else if len(fields) > 1 {
			s.form.fieldIdx = (s.form.fieldIdx + 1) % len(fields)
			s.syncFormFieldFocusLocked(fields[s.form.fieldIdx])
		}
		return true, nil
	case tui.MatchesKey(data, tui.Key.Ctrl("s")):
		// Explicit submit from any field.
		return true, s.buildFormSubmitLocked(card, fields)
	case tui.MatchesKey(data, tui.Key.Enter) || data == "\n":
		if !isText && !isMulti {
			if onOtherSlot {
				s.form.singlePick[f.ID] = s.form.otherText[f.ID]
			} else if s.form.optIdx >= 0 && s.form.optIdx < optCount {
				s.form.singlePick[f.ID] = f.Options[s.form.optIdx].Value
			}
		}
		// Multi-question forms advance to the next field on Enter and submit on the last field.
		if s.form.fieldIdx < len(fields)-1 {
			s.form.fieldIdx++
			s.syncFormFieldFocusLocked(fields[s.form.fieldIdx])
			return true, nil
		}
		return true, s.buildFormSubmitLocked(card, fields)
	case tui.MatchesKey(data, tui.Key.Backspace) || data == "\b":
		if onOtherSlot {
			cur := s.form.otherText[f.ID]
			if len(cur) > 0 {
				rs := []rune(cur)
				s.form.otherText[f.ID] = string(rs[:len(rs)-1])
				if !isText && !isMulti {
					s.form.singlePick[f.ID] = s.form.otherText[f.ID]
				}
			}
			return true, nil
		}
		return false, nil
	case data == " " || tui.MatchesKey(data, tui.Key.Space):
		if onOtherSlot {
			s.form.otherText[f.ID] += " "
			if !isText && !isMulti {
				s.form.singlePick[f.ID] = s.form.otherText[f.ID]
			}
			return true, nil
		}
		if optCount > 0 {
			idx := s.form.optIdx
			if idx < 0 || idx >= optCount {
				idx = 0
			}
			val := f.Options[idx].Value
			if isMulti {
				if s.form.multiCheck[f.ID] == nil {
					s.form.multiCheck[f.ID] = make(map[string]bool)
				}
				s.form.multiCheck[f.ID][val] = !s.form.multiCheck[f.ID][val]
			} else {
				s.form.singlePick[f.ID] = val
			}
		}
		return true, nil
	default:
		// Decode printable text (plain or Kitty CSI-u / modifyOtherKeys).
		printable := ""
		if decoded, ok := tui.DecodePrintableKey(data); ok && decoded != "" {
			printable = decoded
		} else if len(data) > 0 && data[0] >= 0x20 && data[0] != 0x7f && !strings.HasPrefix(data, "\x1b") {
			printable = data
		}
		if onOtherSlot && printable != "" {
			s.form.otherText[f.ID] += printable
			if !isText && !isMulti {
				s.form.singlePick[f.ID] = s.form.otherText[f.ID]
			}
			return true, nil
		}
		// Digit 1-9 quick-pick option when not typing in a free-text/Other slot.
		if len(printable) == 1 && printable[0] >= '1' && printable[0] <= '9' && slotCount > 0 {
			idx := int(printable[0] - '1')
			if idx < slotCount {
				s.form.optIdx = idx
				if f.AllowOther && idx == optCount {
					s.form.otherFocus = true
					if !isMulti {
						s.form.singlePick[f.ID] = s.form.otherText[f.ID]
					}
				} else {
					s.form.otherFocus = false
					val := f.Options[idx].Value
					if isMulti {
						if s.form.multiCheck[f.ID] == nil {
							s.form.multiCheck[f.ID] = make(map[string]bool)
						}
						s.form.multiCheck[f.ID][val] = !s.form.multiCheck[f.ID][val]
					} else {
						s.form.singlePick[f.ID] = val
					}
				}
				return true, nil
			}
		}
		return false, nil
	}
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}
func (s *session) Suspend() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopSpinnerLocked()
	s.suspended = true
	s.leaveAltScreenLocked()
	s.prevLines = nil
}

func (s *session) Resume() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.suspended = false
	s.prevLines = nil
	s.enterAltScreenLocked()
	_ = s.paintLocked()
}

func (s *session) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.stopResize != nil {
		s.stopResize()
		s.stopResize = nil
	}
	s.stopSpinnerLocked()
	s.leaveAltScreenLocked()
	s.prevLines = nil
	return nil
}
func (s *session) Apply(frame fe.Frame) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	frameThemeChanged := false
	var frameThemePalette ThemePalette
	if frame.Theme != nil {
		key := fmt.Sprintf("%s:%v", strings.ToLower(strings.TrimSpace(frame.Theme.Name)), frame.Theme.Dark)
		if key != s.lastFrameTheme {
			s.lastFrameTheme = key
			if t, ok := builtinThemes[strings.ToLower(strings.TrimSpace(frame.Theme.Name))]; ok {
				frameThemePalette = t
				frameThemeChanged = true
			} else if !frame.Theme.Dark {
				frameThemePalette = ResolveTheme("opencode-light")
				frameThemeChanged = true
			} else if strings.EqualFold(strings.TrimSpace(frame.Theme.Name), "dark") {
				frameThemePalette = ResolveTheme("opencode")
				frameThemeChanged = true
			}
		}
	}
	for _, op := range frame.Ops {
		s.applyOpLocked(op)
	}
	if frame.QueuedMessages != nil {
		var combined []string
		for _, q := range frame.QueuedMessages.Steering {
			if t := strings.TrimSpace(q); t != "" {
				combined = append(combined, t)
			}
		}
		for _, q := range frame.QueuedMessages.FollowUps {
			if t := strings.TrimSpace(q); t != "" {
				combined = append(combined, t)
			}
		}
		s.frameQueued = combined
	}
	// Check if extension status specifies a theme override (opencode:theme=<name>).
	// When PiG's host theme changes via `/settings -> Theme`, let that take effect
	// immediately unless opencode:theme also changed on the same frame.
	st := s.parseStatusesLocked()
	statusThemeChanged := st.theme != "" && st.theme != s.lastStatusTheme
	if statusThemeChanged {
		s.lastStatusTheme = st.theme
		s.theme = ResolveTheme(st.theme)
	} else if frameThemeChanged {
		s.theme = frameThemePalette
	}
	// Surface failed-plugins startup toast once per distinct failure set
	// (matching upstream packages/tui/src/plugin/context.tsx:554-560).
	if st.pluginsFailed > 0 {
		key := fmt.Sprintf("%d:%s", st.pluginsFailed, strings.Join(st.pluginsFailedPaths, ","))
		if key != s.failedPluginsToastKey {
			s.failedPluginsToastKey = key
			var title, msg string
			if st.pluginsFailed == 1 {
				first := "plugin"
				if len(st.pluginsFailedPaths) > 0 {
					first = st.pluginsFailedPaths[0]
				}
				title = "Plugin failed: " + first
				msg = "Run /plugins to view details."
			} else {
				title = fmt.Sprintf("%d plugins failed", st.pluginsFailed)
				if len(st.pluginsFailedPaths) > 0 {
					msg = strings.Join(st.pluginsFailedPaths, ", ") + "\nRun /plugins to view details."
				} else {
					msg = "Run /plugins to view details."
				}
			}
			s.ensureDialogsLocked().PushToast(ToastItem{
				Title:       title,
				Message:     msg,
				Variant:     ToastError,
				Duration:    5 * time.Second,
				ActionLabel: "Open plugins",
				ActionCmd:   "/plugins",
			})
			s.scheduleToastTimerLocked()
		}
	}
	// Sync Knight Rider sliding-bar spinner ticker with Working node presence
	// (matching OpenCode v2.4.4 prompt/index.tsx interval={40}ms).
	if _, ok := s.findWorkingLocked(); ok {
		s.startSpinnerLocked(40 * time.Millisecond)
	} else {
		s.stopSpinnerLocked()
	}
	s.scheduleToastTimerLocked()

	if s.suspended {
		return nil
	}
	return s.paintLocked()
}

// slashCommandRequiresArgs reports whether a slash command takes arguments and therefore
// inserts `/<name> ` instead of executing immediately on autocomplete accept
// (matching upstream packages/tui/src/component/prompt/autocomplete.tsx:490).
func slashCommandRequiresArgs(cmd string) bool {
	return isKeymapArgumentSlash(cmd) || isServerSlashCommand(cmd)
}

// parseSlashCommandName extracts the leading `/name` token (lowercase, with leading `/`)
// matching upstream `parseSlashHead(input, /\s/)` (packages/tui/src/prompt/parse.ts:17-25).
func parseSlashCommandName(raw string) string {
	if !strings.HasPrefix(raw, "/") {
		return ""
	}
	end := strings.IndexAny(raw[1:], " \t\r\n")
	if end < 0 {
		return strings.ToLower(raw)
	}
	return strings.ToLower(raw[:end+1])
}

// isKeymapArgumentSlash reports whether cmd is a TUI keymap command declaring `slash.arguments: true`
// (upstream packages/tui/src/component/prompt/index.tsx:175-185, 273; btw.tsx:58; routes/session/index.tsx:1177).
func isKeymapArgumentSlash(cmd string) bool {
	switch strings.ToLower(strings.TrimSpace(cmd)) {
	case "/cd", "/btw", "/rename":
		return true
	default:
		return false
	}
}

// isServerSlashCommand reports whether cmd is a built-in server command from
// `data.location.command.list` (upstream packages/core/src/plugin/command.ts:29-54,
// packages/core/src/tool/plugin/automation.ts:161).
func isServerSlashCommand(cmd string) bool {
	switch strings.ToLower(strings.TrimSpace(cmd)) {
	case "/init", "/review", "/automation", "/goal":
		return true
	default:
		return false
	}
}

func (s *session) isServerOrCustomSlashCommandLocked(cmd string) bool {
	if isServerSlashCommand(cmd) {
		return true
	}
	name := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(cmd)), "/")
	if name == "" {
		return false
	}
	for _, c := range s.parseStatusesLocked().customCommands {
		if strings.EqualFold(strings.TrimSpace(c), name) {
			return true
		}
	}
	return false
}

// handleToastMouseLocked handles mouse hover and click activation on the floating top-right toast
// (matching upstream packages/tui/src/ui/toast.tsx:65-70).
func (s *session) handleToastMouseLocked(data string) (handled bool, sendCmd string) {
	if s.dialogs == nil || !s.dialogs.hasToastRect {
		return false, ""
	}
	// Parse SGR mouse: \x1b[<btn;col;rowM or m
	if !strings.HasPrefix(data, "\x1b[<") {
		return false, ""
	}
	term := data[len(data)-1]
	if term != 'M' && term != 'm' {
		return false, ""
	}
	parts := strings.Split(data[3:len(data)-1], ";")
	if len(parts) != 3 {
		return false, ""
	}
	btn, err1 := strconv.Atoi(parts[0])
	col1, err2 := strconv.Atoi(parts[1])
	row1, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return false, ""
	}
	col := col1 - 1
	row := row1 - 1
	rect := s.dialogs.lastToastRect
	inside := row >= rect.StartRow && row <= rect.EndRow && col >= rect.StartCol && col <= rect.EndCol
	motion := (btn & 32) != 0
	if motion {
		s.dialogs.toasts.SetHovered(inside, time.Now())
		return false, ""
	}
	if !inside {
		return false, ""
	}
	// Left-click release (or press if release not delivered) activates toast action & dismisses.
	if term == 'm' && (btn&3) == 0 {
		cur, _ := s.dialogs.toasts.Current(time.Now())
		var cmd string
		if cur != nil {
			cmd = cur.ActionCmd
		}
		s.dialogs.toasts.Dismiss()
		s.dialogs.hasToastRect = false
		if cmd != "" {
			if intercepted, nextCmd := s.maybeInterceptSlashCommandLocked(cmd); intercepted {
				return true, nextCmd
			}
			return true, cmd
		}
		return true, ""
	}
	if term == 'M' && (btn&3) == 0 {
		return true, ""
	}
	return false, ""
}

func (s *session) regionSlicePtr(region fe.Region) *[]treeNode {
	switch region {
	case fe.RegionMain:
		return &s.mainNodes
	case fe.RegionDock:
		return &s.dockNodes
	case fe.RegionOverlay:
		return &s.overlays
	default:
		return nil
	}
}

func (s *session) applyOpLocked(op fe.Op) {
	listPtr := s.regionSlicePtr(op.Region)
	if listPtr == nil {
		return
	}
	list := *listPtr
	switch op.Kind {
	case fe.Insert:
		idx := op.Index
		if idx < 0 {
			idx = 0
		}
		if idx > len(list) {
			idx = len(list)
		}
		list = append(list, treeNode{})
		copy(list[idx+1:], list[idx:])
		list[idx] = treeNode{id: op.ID, node: op.Node}
		*listPtr = list
		if op.Region == fe.RegionMain {
			if md, ok := op.Node.(fe.MarkdownText); ok && md.Role == fe.RoleUser {
				s.scrollOffset = 0
			}
			if toast, ok := op.Node.(fe.Toast); ok {
				s.enqueueHostToastLocked(toast)
			}
		}
		if op.Region == fe.RegionDock || op.Region == fe.RegionOverlay {
			if sel, ok := op.Node.(fe.Selector); ok {
				s.maybeUpgradeHostSelectorLocked(op.ID, sel)
			}
		}
	case fe.Update:
		for i := range list {
			if list[i].id == op.ID {
				list[i].node = op.Node
				return
			}
		}
		// Fallback: insert if not found.
		*listPtr = append(list, treeNode{id: op.ID, node: op.Node})
	case fe.Remove:
		for i := range list {
			if list[i].id == op.ID {
				list = append(list[:i], list[i+1:]...)
				*listPtr = list
				return
			}
		}
	}
}

func (s *session) findWorkingLocked() (fe.Working, bool) {
	for _, n := range s.dockNodes {
		if w, ok := n.node.(fe.Working); ok {
			return w, true
		}
	}
	return fe.Working{}, false
}

func (s *session) startSpinnerLocked(interval time.Duration) {
	if s.spinRunning {
		return
	}
	s.spinRunning = true
	cancel := make(chan struct{})
	s.spinCancel = cancel
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-cancel:
				return
			case <-ticker.C:
				s.mu.Lock()
				if s.closed || s.suspended || !s.spinRunning {
					s.mu.Unlock()
					return
				}
				s.spinFrame++
				_ = s.paintLocked()
				s.mu.Unlock()
			}
		}
	}()
}

func (s *session) stopSpinnerLocked() {
	if !s.spinRunning {
		return
	}
	s.spinRunning = false
	if s.spinCancel != nil {
		close(s.spinCancel)
		s.spinCancel = nil
	}
}

// paintLocked renders the current tree to the full alternate-screen viewport
// using DEC 2026 synchronized updates and row-level differential painting.
func (s *session) paintLocked() error {
	if s.env.Out == nil {
		return nil
	}
	cols := s.cols
	if cols <= 0 {
		cols = 80
	}
	rows := s.rows
	if rows <= 0 {
		rows = 24
	}

	s.enterAltScreenLocked()

	lines := s.composeFrameLocked(cols, rows)
	if len(lines) > rows {
		lines = lines[len(lines)-rows:]
	}
	for len(lines) < rows {
		lines = append(lines, "")
	}
	painted := make([]string, rows)
	for i, line := range lines {
		if s.noColor {
			painted[i] = padRightANSI(stripColorANSI(line), cols)
		} else {
			painted[i] = paintRowOnBg(line, s.theme.Background, cols)
		}
	}

	var b strings.Builder
	// DEC 2026 synchronized update begin + disable autowrap + hide cursor during paint.
	b.WriteString("\x1b[?2026h\x1b[?7l\x1b[?25l")

	fullRedraw := len(s.prevLines) != rows || s.prevWidth != cols || s.prevHeight != rows
	if fullRedraw {
		b.WriteString("\x1b[2J\x1b[H")
		for i, line := range painted {
			if i > 0 {
				b.WriteString("\r\n")
			}
			b.WriteString(line)
		}
	} else {
		for i, line := range painted {
			if s.prevLines[i] == line {
				continue
			}
			fmt.Fprintf(&b, "\x1b[%d;1H", i+1)
			b.WriteString(line)
		}
	}
	// Re-enable autowrap and end DEC 2026 synchronized update.
	// Hardware cursor placement is performed by PiG via HardwareCursorSession after Apply,
	// and also emitted inline here for standalone paints (e.g. HandleInput modal updates).
	if s.hwCursorOK {
		fmt.Fprintf(&b, "\x1b[%d;%dH\x1b[?7h\x1b[?25h\x1b[?2026l", s.hwCursorRow+1, s.hwCursorCol+1)
	} else {
		b.WriteString("\x1b[?7h\x1b[?25l\x1b[?2026l")
	}
	if title := s.desiredTerminalTitleLocked(); title != "" && title != s.lastTerminalTitle {
		s.lastTerminalTitle = title
		b.WriteString("\x1b]0;" + sanitizeTerminalTitle(title) + "\x07")
	}
	s.prevLines = append(s.prevLines[:0], painted...)
	s.prevWidth = cols
	s.prevHeight = rows

	_, err := io.WriteString(s.env.Out, b.String())
	return err
}

func sanitizeTerminalTitle(title string) string {
	var b strings.Builder
	b.Grow(len(title))
	for _, r := range title {
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) {
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// desiredTerminalTitleLocked mirrors upstream packages/tui/src/app.tsx:657-681:
// - Home route (or session with empty/fallback title): "OpenCode"
// - Session route with a real title: "OC | <title>" truncated to 40 runes (37 + "…").
func (s *session) desiredTerminalTitleLocked() string {
	if !s.hasConversationLocked() {
		return "OpenCode"
	}
	footer, hasFooter := s.findFooterLocked()
	if !hasFooter {
		return "OpenCode"
	}
	title := strings.TrimSpace(footer.SessionName)
	if title == "" || strings.EqualFold(title, "New session") {
		return "OpenCode"
	}
	rs := []rune(title)
	if len(rs) > 40 {
		title = string(rs[:37]) + "…"
	}
	return "OC | " + title
}
