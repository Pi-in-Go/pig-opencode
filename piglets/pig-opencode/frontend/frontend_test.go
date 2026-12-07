package frontend

import (
	"bytes"
	"strings"
	"sync"
	"testing"
	"time"

	fe "github.com/MichaelKinsy/PiG/extensions/sdk/frontend"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *syncBuffer) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf.Reset()
}

func TestStockTUIOptOut(t *testing.T) {
	f := Frontend()
	s, err := f.Open(fe.Env{
		Out:     &syncBuffer{},
		Columns: 100,
		Getenv: func(key string) string {
			if key == "PIG_OPENCODE_STOCK_TUI" {
				return "1"
			}
			return ""
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if s != nil {
		t.Fatalf("expected nil session when PIG_OPENCODE_STOCK_TUI=1")
	}
}

func TestSplashLogoAndBuildPromptBox(t *testing.T) {
	out := &syncBuffer{}
	s, err := Frontend().Open(fe.Env{
		Out:     out,
		Columns: 100,
		Getenv:  func(string) string { return "" },
	})
	if err != nil || s == nil {
		t.Fatalf("Open failed: s=%v err=%v", s, err)
	}
	defer func() { _ = s.Close() }()

	err = s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "editor", Index: 0, Node: fe.Editor{Sendable: true}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "footer", Index: 1, Node: fe.Footer{
				Cwd:       "~/proj",
				GitBranch: "main",
				Model:     "claude-sonnet-4",
				Provider:  "anthropic",
			}},
		},
	})
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	raw := out.String()
	plain := stripANSI(raw)

	// Verify 4-row `open code` block logo glyphs appear.
	if !strings.Contains(plain, "█▀▀█") || !strings.Contains(plain, "▀▀▀▀") {
		t.Fatalf("expected open code block logo in splash output, got:\n%s", plain)
	}
	// Verify Build prompt box (no brackets), left bar, bottom lip, and footer.
	if !strings.Contains(plain, "Build · claude-sonnet-4 Anthropic") {
		t.Fatalf("expected Build metadata row in prompt box, got:\n%s", plain)
	}
	if strings.Contains(plain, "[Build]") {
		t.Fatalf("expected Build without square brackets, got:\n%s", plain)
	}
	if !strings.Contains(plain, "┃") || !strings.Contains(plain, "╹") {
		t.Fatalf("expected ┃ bar and ╹ lip in prompt box, got:\n%s", plain)
	}
	if !strings.Contains(plain, "~/proj:main") || !strings.Contains(plain, appDisplayVersion) {
		t.Fatalf("expected home footer with cwd:branch and version, got:\n%s", plain)
	}
	// Default Build accent is secondary (#7699fe -> 118;153;254).
	if !strings.Contains(raw, "\x1b[38;2;118;153;254m") {
		t.Fatalf("expected Build secondary accent #7699fe in ANSI output")
	}
}

func TestPlanModeSwitchesAccentColor(t *testing.T) {
	out := &syncBuffer{}
	s, err := Frontend().Open(fe.Env{
		Out:     out,
		Columns: 100,
		Getenv:  func(string) string { return "" },
	})
	if err != nil || s == nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = s.Close() }()

	err = s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "editor", Index: 0, Node: fe.Editor{Text: "plan this", Cursor: 4, Sendable: true}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "footer", Index: 1, Node: fe.Footer{
				Model:             "claude-sonnet-4",
				ExtensionStatuses: []string{"opencode:agent=Plan"},
			}},
		},
	})
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	raw := out.String()
	plain := stripANSI(raw)
	if !strings.Contains(plain, "Plan · claude-sonnet-4") {
		t.Fatalf("expected Plan metadata row without brackets, got:\n%s", plain)
	}
	if strings.Contains(plain, "[Plan]") {
		t.Fatalf("expected Plan without square brackets, got:\n%s", plain)
	}
	// Plan accent is #a383e2 -> 163;131;226.
	if !strings.Contains(raw, "\x1b[38;2;163;131;226m") {
		t.Fatalf("expected Plan accent color #a383e2 (163;131;226) in ANSI output")
	}
}

func TestTranscriptAndToolCards(t *testing.T) {
	out := &syncBuffer{}
	s, err := Frontend().Open(fe.Env{
		Out:     out,
		Columns: 100,
		Getenv:  func(string) string { return "" },
	})
	if err != nil || s == nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = s.Close() }()

	err = s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "u1", Index: 0, Node: fe.MarkdownText{Role: fe.RoleUser, Text: "Fix bug"}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "t1", Index: 1, Node: fe.ToolCard{Name: "read", Arguments: map[string]any{"filePath": "main.go"}, Status: fe.ToolDone}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "t2", Index: 2, Node: fe.ToolCard{Name: "glob", Arguments: map[string]any{"pattern": "*.go"}, Status: fe.ToolDone}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "t3", Index: 3, Node: fe.ToolCard{Name: "grep", Arguments: map[string]any{"pattern": "TODO"}, Status: fe.ToolDone}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "t4", Index: 4, Node: fe.ToolCard{Name: "bash", Arguments: map[string]any{"command": "go test ./..."}, Output: "ok", Status: fe.ToolDone}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "t5", Index: 5, Node: fe.ToolCard{Name: "edit", Arguments: map[string]any{"filePath": "main.go"}, Diff: &fe.Diff{Path: "main.go", Text: "-old\n+new"}, Status: fe.ToolDone}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "a1", Index: 6, Node: fe.MarkdownText{Role: fe.RoleAssistant, Text: "Fixed it."}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "editor", Index: 0, Node: fe.Editor{Sendable: true}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "footer", Index: 1, Node: fe.Footer{Model: "claude-sonnet-4"}},
		},
	})
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	// Default collapsed state groups consecutive completed tools into a summary row.
	collapsedPlain := stripANSI(out.String())
	if !strings.Contains(collapsedPlain, "+ 1 command, 1 edit, 1 read, 2 tools") {
		t.Fatalf("expected collapsed tool group summary in transcript output, got:\n%s", collapsedPlain)
	}
	if !strings.Contains(collapsedPlain, "Build · claude-sonnet-4") {
		t.Fatalf("expected assistant badge in transcript output, got:\n%s", collapsedPlain)
	}
	// Ctrl+E is input.line.end upstream, not expand; it must pass through to the host editor.
	if s.HandleInput("\x05") {
		t.Fatalf("expected Ctrl+E to pass through to editor (input.line.end), not toggle expansion")
	}
	// Cycling verbosity via <leader>v twice (low -> medium -> high) expands all tool cards.
	out.Reset()
	s.HandleInput("\x18")
	s.HandleInput("v")
	s.HandleInput("\x18")
	s.HandleInput("v")
	plain := stripANSI(out.String())
	for _, want := range []string{
		"→ Read main.go",
		`✱ Glob "*.go"`,
		`✱ Grep "TODO"`,
		"$ go test ./...",
		"← Edit main.go",
		"Build · claude-sonnet-4",
	} {
		if !strings.Contains(plain, want) {
			t.Fatalf("expected %q in expanded transcript output, got:\n%s", want, plain)
		}
	}
}

func TestWideVsNarrowSidebar(t *testing.T) {
	// Wide terminal (cols=130) renders right sidebar with Context/Todo/Modified Files.
	wideOut := &syncBuffer{}
	ws, err := Frontend().Open(fe.Env{
		Out:     wideOut,
		Columns: 130,
		Getenv:  func(string) string { return "" },
	})
	if err != nil || ws == nil {
		t.Fatalf("Open wide failed: %v", err)
	}
	defer func() { _ = ws.Close() }()

	// Force cols=130 on session in case host TTY returned a different width.
	ws.(*session).cols = 150
	ws.(*session).rows = 40

	frame := fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "u1", Index: 0, Node: fe.MarkdownText{Role: fe.RoleUser, Text: "Hello"}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "editor", Index: 0, Node: fe.Editor{Sendable: true}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "footer", Index: 1, Node: fe.Footer{
				SessionName:  "Refactor Auth",
				Model:        "claude-sonnet-4",
				ContextUsage: fe.ContextUsage{Tokens: 4200, Percent: 12},
				UsageTotals:  fe.UsageTotals{Cost: 0.15},
				ExtensionStatuses: []string{
					"opencode:todos=[✓] Wire frontend|[•] Write tests",
					"opencode:modified=render.go +120/-10",
					"opencode:mcp=2 connected",
				},
			}},
		},
	}
	if err := ws.Apply(frame); err != nil {
		t.Fatalf("Apply wide failed: %v", err)
	}
	widePlain := stripANSI(wideOut.String())
	for _, want := range []string{"Refactor Auth", "Context", "4.2K tokens", "Todo", "Modified Files", "render.go +120/-10"} {
		if !strings.Contains(widePlain, want) {
			t.Fatalf("wide terminal missing sidebar content %q:\n%s", want, widePlain)
		}
	}

	// Narrow terminal (cols=80) omits sidebar.
	narrowOut := &syncBuffer{}
	ns, err := Frontend().Open(fe.Env{
		Out:     narrowOut,
		Columns: 80,
		Getenv:  func(string) string { return "" },
	})
	if err != nil || ns == nil {
		t.Fatalf("Open narrow failed: %v", err)
	}
	defer func() { _ = ns.Close() }()

	ns.(*session).cols = 80
	ns.(*session).rows = 40
	if err := ns.Apply(frame); err != nil {
		t.Fatalf("Apply narrow failed: %v", err)
	}
	narrowPlain := stripANSI(narrowOut.String())
	if strings.Contains(narrowPlain, "Modified Files") {
		t.Fatalf("narrow terminal should omit sidebar, got:\n%s", narrowPlain)
	}
}

func TestLifecycleSuspendResumeCloseRaceSafe(t *testing.T) {
	out := &syncBuffer{}
	s, err := Frontend().Open(fe.Env{
		Out:     out,
		Columns: 100,
		Getenv:  func(string) string { return "" },
	})
	if err != nil || s == nil {
		t.Fatalf("Open failed: %v", err)
	}

	if s.HandleInput("a") {
		t.Fatalf("HandleInput should return false")
	}
	s.InputReady()
	if m, d := s.Columns(); m != 0 || d != 0 {
		t.Fatalf("expected (0,0) from Columns(), got (%d,%d)", m, d)
	}

	// Start working spinner, suspend, resume, and close cleanly.
	_ = s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "working", Index: 0, Node: fe.Working{Kind: fe.WorkingAgent, Message: "Thinking", Interval: 80 * time.Millisecond}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "editor", Index: 1, Node: fe.Editor{Sendable: true}},
		},
	})
	time.Sleep(100 * time.Millisecond)
	s.Suspend()
	s.Resume()
	if err := s.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	// Idempotent second Close.
	if err := s.Close(); err != nil {
		t.Fatalf("second Close failed: %v", err)
	}
}

func TestAll47OpenCodeV243ThemesResolve(t *testing.T) {
	expected := []string{
		"opencode", "oc-2", "opencode-classic", "opencode-light",
		"alabaster", "amoled", "aura", "ayu", "carbonfox",
		"catppuccin", "catppuccin-frappe", "catppuccin-macchiato",
		"cobalt2", "cursor", "cyberdream", "dracula", "dune", "eink",
		"espresso", "everforest", "flexoki", "github", "gruvbox",
		"kanagawa", "lucent-orng", "material", "matrix", "mercury",
		"modus", "monokai", "nightowl", "nord", "one-dark", "onedark",
		"onedarkpro", "orng", "osaka-jade", "oxocarbon", "palenight",
		"poimandres", "rosepine", "sakura", "shadesofpurple", "solarized",
		"synthwave84", "tokyonight", "vercel", "vesper", "vscode",
		"witchhazel", "zenburn",
	}
	for _, name := range expected {
		p := ResolveTheme(name)
		if p.Name != name {
			t.Fatalf("ResolveTheme(%q) fell back to %q", name, p.Name)
		}
		if p.Primary == "" || p.Secondary == "" || p.Accent == "" || p.Background == "" || p.Text == "" {
			t.Fatalf("theme %q has empty required color tokens: %+v", name, p)
		}
	}
	// Unknown falls back to default opencode.
	if fallback := ResolveTheme("does-not-exist"); fallback.Name != "opencode" {
		t.Fatalf("expected fallback to opencode, got %q", fallback.Name)
	}
}

func TestAgentCyclingKeybinds(t *testing.T) {
	var sent []string
	out := &syncBuffer{}
	s, err := Frontend().Open(fe.Env{
		Out:     out,
		Columns: 100,
		Getenv:  func(string) string { return "" },
		Send:    func(text string) { sent = append(sent, text) },
	})
	if err != nil || s == nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = s.Close() }()

	// Empty editor, Build mode -> Shift+Tab sends /plan.
	_ = s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "editor", Index: 0, Node: fe.Editor{Text: "", Sendable: true}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "footer", Index: 1, Node: fe.Footer{ExtensionStatuses: []string{"opencode:agent=Build"}}},
		},
	})
	if !s.HandleInput("\x1b[Z") {
		t.Fatalf("expected Shift+Tab to be handled")
	}
	if len(sent) != 1 || sent[0] != "/plan" {
		t.Fatalf("expected /plan, got %v", sent)
	}

	// Empty editor, Plan mode -> bare Tab sends /build.
	_ = s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Update, Region: fe.RegionDock, ID: "footer", Node: fe.Footer{ExtensionStatuses: []string{"opencode:agent=Plan"}}},
		},
	})
	if !s.HandleInput("\t") {
		t.Fatalf("expected bare Tab on empty editor to be handled")
	}
	if len(sent) != 2 || sent[1] != "/build" {
		t.Fatalf("expected /build, got %v", sent)
	}

	// Non-empty editor -> bare Tab returns false (lets PiG autocomplete handle it).
	_ = s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Update, Region: fe.RegionDock, ID: "editor", Node: fe.Editor{Text: "/st", Cursor: 3, Sendable: true}},
		},
	})
	if s.HandleInput("\t") {
		t.Fatalf("expected bare Tab on non-empty editor to return false")
	}
	// Shift+Tab still works with non-empty editor.
	if !s.HandleInput("\x1b[9;2u") {
		t.Fatalf("expected CSI-u Shift+Tab to be handled")
	}

	// Terminal query replies must never be hijacked.
	for _, reply := range []string{
		"\x1b]10;rgb:ffff/ffff/ffff\x07",
		"\x1b]11;rgb:0000/0000/0000\x1b\\",
		"\x1b[?62;1;2c",
		"\x1b[?997;1n",
	} {
		if s.HandleInput(reply) {
			t.Fatalf("terminal query reply %q must return false", reply)
		}
	}
}

func TestCommandPaletteModalAndExecution(t *testing.T) {
	var sent []string
	out := &syncBuffer{}
	s, err := Frontend().Open(fe.Env{
		Out:     out,
		Columns: 100,
		Getenv:  func(string) string { return "" },
		Send:    func(text string) { sent = append(sent, text) },
	})
	if err != nil || s == nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = s.Close() }()

	_ = s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "editor", Index: 0, Node: fe.Editor{Sendable: true}},
		},
	})
	out.Reset()

	// Ctrl+P opens command palette.
	if !s.HandleInput("\x10") {
		t.Fatalf("expected Ctrl+P to open command palette")
	}
	if !strings.Contains(stripANSI(out.String()), "Search commands") {
		t.Fatalf("expected Search commands modal rendered after Ctrl+P")
	}

	// Type "status" to filter and press Enter -> opens native DialogStatus modal.
	for _, ch := range "status" {
		if !s.HandleInput(string(ch)) {
			t.Fatalf("expected palette to consume %q", string(ch))
		}
	}
	if !s.HandleInput("\r") {
		t.Fatalf("expected Enter in palette to be handled")
	}
	if top := s.(*session).dialogs.Active(); top == nil || top.ID != "dialog-status" {
		t.Fatalf("expected dialog-status modal open after selecting Status, got %+v (sent=%v)", top, sent)
	}
	// Dismiss DialogStatus before testing CSI-u Ctrl+P.
	s.HandleInput("\x1b")
	if !s.HandleInput("\x1b[112;5u") {
		t.Fatalf("expected CSI-u Ctrl+P to open palette")
	}
	if !s.HandleInput("\x1b") {
		t.Fatalf("expected Esc to close palette")
	}
	if s.(*session).paletteOpen {
		t.Fatalf("expected paletteOpen=false after Esc")
	}
}

func TestLeaderChordSidebarToggleAndShellMode(t *testing.T) {
	var sent []string
	out := &syncBuffer{}
	s, err := Frontend().Open(fe.Env{
		Out:     out,
		Columns: 130,
		Getenv:  func(string) string { return "" },
		Send:    func(text string) { sent = append(sent, text) },
	})
	if err != nil || s == nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = s.Close() }()
	s.(*session).cols = 150
	s.(*session).rows = 40

	_ = s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "u1", Index: 0, Node: fe.MarkdownText{Role: fe.RoleUser, Text: "Hello"}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "editor", Index: 0, Node: fe.Editor{Text: "!ls -la", Cursor: 7, Sendable: true}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "footer", Index: 1, Node: fe.Footer{SessionName: "Demo", Model: "claude-sonnet-4"}},
		},
	})
	plain := stripANSI(out.String())
	if !strings.Contains(plain, "┃  Shell") || !strings.Contains(plain, "esc exit shell mode") {
		t.Fatalf("expected Shell indicator and exit shell mode hint when editor starts with !, got:\n%s", plain)
	}
	if !strings.Contains(plain, "Modified Files") {
		t.Fatalf("expected sidebar visible initially on wide terminal")
	}

	// Ctrl+X b toggles sidebar off.
	out.Reset()
	if !s.HandleInput("\x18") || !s.HandleInput("b") {
		t.Fatalf("expected Ctrl+X b to be handled")
	}
	if !s.(*session).sidebarHidden {
		t.Fatalf("expected sidebarHidden=true after Ctrl+X b")
	}

	// Ctrl+T cycles thinking when idle.
	if !s.HandleInput("\x14") {
		t.Fatalf("expected Ctrl+T to be handled")
	}
	if len(sent) != 1 || sent[0] != "/thinking" {
		t.Fatalf("expected /thinking sent on Ctrl+T, got %v", sent)
	}
}

func TestStructuredTranscriptNodesAndFormSubmit(t *testing.T) {
	var submitted []fe.FormSubmit
	out := &syncBuffer{}
	s, err := Frontend().Open(fe.Env{
		Out:        out,
		Columns:    110,
		Getenv:     func(string) string { return "" },
		SubmitForm: func(sub fe.FormSubmit) { submitted = append(submitted, sub) },
	})
	if err != nil || s == nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = s.Close() }()
	s.(*session).cols = 110
	s.(*session).rows = 60

	// Verify StructuredTranscriptSession opt-in.
	sts, ok := s.(fe.StructuredTranscriptSession)
	if !ok {
		t.Fatalf("session must implement fe.StructuredTranscriptSession")
	}
	opts := sts.StructuredTranscript()
	if !opts.Toasts || !opts.AssistantTurns || !opts.FormCards {
		t.Fatalf("expected all structured transcript options true, got %+v", opts)
	}

	err = s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "toast1", Index: 0, Node: fe.Toast{
				Level: fe.ToastWarning,
				Text:  "Rate limit approaching",
			}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "turn1", Index: 1, Node: fe.AssistantTurn{
				MessageID: "m1",
				Parts: []fe.AssistantPart{
					{ID: "p1", Thinking: &fe.Thinking{Text: "Checking config"}},
					{ID: "p2", Markdown: &fe.MarkdownText{Role: fe.RoleAssistant, Text: "All checks passed."}},
				},
				TurnUsage: &fe.TurnUsage{Input: 1200, Output: 300, Cost: 0.0125, Duration: 1500 * time.Millisecond},
			}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "tc1", Index: 2, Node: fe.ToolCard{
				Name:      "shell",
				Arguments: map[string]any{"command": "echo hi"},
				Output:    "hi",
				Status:    fe.ToolDone,
			}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "tc2", Index: 3, Node: fe.ToolCard{
				Name:      "subagent",
				Arguments: map[string]any{"subagent_type": "explore", "description": "Find handlers"},
				Status:    fe.ToolDone,
			}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "tc3", Index: 4, Node: fe.ToolCard{
				Name:      "question",
				Arguments: map[string]any{"question": "Pick database"},
				Status:    fe.ToolDone,
			}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "tc4", Index: 5, Node: fe.ToolCard{
				Name:      "execute",
				Arguments: map[string]any{"description": "batch lookup"},
				Output:    "done",
				Status:    fe.ToolDone,
			}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "tc5", Index: 6, Node: fe.ToolCard{
				Name:   "patch",
				Diff:   &fe.Diff{Text: "@@ -1,1 +1,1 @@\n-old\n+new"},
				Status: fe.ToolDone,
			}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "tc6", Index: 7, Node: fe.ToolCard{
				Name:      "websearch",
				Arguments: map[string]any{"query": "opencode v2.4.3"},
				Status:    fe.ToolDone,
			}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "form1", Index: 8, Node: fe.FormCard{
				FormID: "f-db",
				Title:  "Choose database",
				Sections: []fe.FormSection{{
					ID: "s1",
					Fields: []fe.FormField{{
						ID:    "db",
						Kind:  "radio",
						Label: "Storage engine",
						Options: []fe.FormOption{
							{Value: "sqlite", Label: "SQLite"},
							{Value: "postgres", Label: "Postgres"},
						},
					}},
				}},
			}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "editor", Index: 0, Node: fe.Editor{Sendable: true}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "footer", Index: 1, Node: fe.Footer{Model: "claude-sonnet-4"}},
		},
	})
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	// Default collapsed state shows Thought (1 line) and + 1 command, 5 tools.
	collapsedPlain := stripANSI(out.String())
	for _, want := range []string{
		"⚠ Rate limit approaching",
		"Thought (1 line)",
		"All checks passed.",
		"1.5s",
		"tok/s",
		"+ 1 command, 1 edit, 4 tools",
		"Choose database",
		"▸ ◉ 1. SQLite",
	} {
		if !strings.Contains(collapsedPlain, want) {
			t.Fatalf("expected %q in collapsed output, got:\n%s", want, collapsedPlain)
		}
	}

	// Expand details to verify individual tool cards and thinking text.
	s.(*session).detailsExpanded = true
	out.Reset()
	if err := s.Apply(fe.Frame{}); err != nil {
		t.Fatalf("re-Apply failed: %v", err)
	}
	plain := stripANSI(out.String())
	for _, want := range []string{
		"Checking config",
		"$ echo hi",
		"Explore Subagent — Find handlers",
		"→ Asked 1 question",
		"✓ execute",
		"← Patch",
		`◈ Web Search "opencode v2.4.3"`,
	} {
		if !strings.Contains(plain, want) {
			t.Fatalf("expected %q in expanded rendered output, got:\n%s", want, plain)
		}
	}
	// Down selects second option ("postgres"), Enter submits FormCard via Env.SubmitForm.
	if !s.HandleInput("\x1b[B") {
		t.Fatalf("expected Down arrow on FormCard to be handled")
	}
	if !s.HandleInput("\r") {
		t.Fatalf("expected Enter on FormCard to be handled")
	}
	if len(submitted) != 1 || !submitted[0].Submitted || submitted[0].FormID != "f-db" {
		t.Fatalf("unexpected form submission: %+v", submitted)
	}
	if got := submitted[0].Values["db"]; got != "postgres" {
		t.Fatalf("expected db=postgres, got %v", got)
	}
}

func TestSidebarCleanParsingNoRawJSONLeak(t *testing.T) {
	out := &syncBuffer{}
	s, err := Frontend().Open(fe.Env{
		Out:     out,
		Columns: 130,
		Getenv:  func(string) string { return "" },
	})
	if err != nil || s == nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = s.Close() }()
	s.(*session).cols = 150
	s.(*session).rows = 40

	err = s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "u1", Index: 0, Node: fe.MarkdownText{Role: fe.RoleUser, Text: "Hi"}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "editor", Index: 0, Node: fe.Editor{Sendable: true}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "footer", Index: 1, Node: fe.Footer{
				ExtensionStatuses: []string{
					`opencode:todos=["[✓] Ship v2.4.3","[ ] Tag release"]`,
					`opencode:modified=["frontend.go","render.go"]`,
					`opencode:mcp=["github","linear"]`,
				},
			}},
		},
	})
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	plain := stripANSI(out.String())
	for _, want := range []string{"[✓] Ship v2.4.3", "[ ] Tag release", "frontend.go", "render.go", "github", "linear", "Connected"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("expected %q in sidebar, got:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, `["`) || strings.Contains(plain, `"]`) {
		t.Fatalf("raw JSON brackets leaked into sidebar:\n%s", plain)
	}
}

func TestDefaultOpenCodeThemeAndFullScreenBackground(t *testing.T) {
	th := ResolveTheme("opencode")
	if th.Background != "#080808" {
		t.Fatalf("expected opencode Background #080808, got %q", th.Background)
	}
	if th.selectionBg() != "#23344b" {
		t.Fatalf("expected opencode SelectionBg #23344b, got %q", th.selectionBg())
	}
	if th.selectionBorder() != "#7699fe" {
		t.Fatalf("expected opencode SelectionBorder #7699fe, got %q", th.selectionBorder())
	}
	oc2 := ResolveTheme("oc-2")
	if oc2.Background != "#080808" || oc2.selectionBg() != "#23344b" {
		t.Fatalf("expected oc-2 to match opencode v2.4.3 palette, got bg=%q sel=%q", oc2.Background, oc2.selectionBg())
	}
	// Fallback theme without explicit SelectionBg still computes a tinted selection bg.
	nord := ResolveTheme("nord")
	if nord.selectionBg() == "" || nord.selectionBorder() != nord.Secondary {
		t.Fatalf("expected fallback selection helpers for nord, got bg=%q border=%q", nord.selectionBg(), nord.selectionBorder())
	}

	out := &syncBuffer{}
	s, err := Frontend().Open(fe.Env{
		Out:     out,
		Columns: 100,
		Getenv:  func(string) string { return "" },
	})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = s.Close() }()
	s.(*session).cols = 100
	s.(*session).rows = 28

	if err := s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "editor", Index: 0, Node: fe.Editor{Sendable: true}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "footer", Index: 1, Node: fe.Footer{
				Model:             "claude-sonnet-4",
				Provider:          "anthropic",
				ThinkingLevel:     "high",
				ExtensionStatuses: []string{"opencode:mcp=2 connected"},
			}},
		},
	}); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	raw := out.String()
	if !strings.Contains(raw, "\x1b[48;2;8;8;8m") {
		t.Fatalf("expected #080808 full-screen background (48;2;8;8;8) in painted output")
	}
	// Every painted row in prevLines should span full cols with #080808 bg.
	sess := s.(*session)
	if len(sess.prevLines) != 28 {
		t.Fatalf("expected 28 painted rows, got %d", len(sess.prevLines))
	}
	for i, row := range sess.prevLines {
		if !strings.Contains(row, "\x1b[48;2;8;8;8m") {
			t.Fatalf("row %d missing #080808 background paint", i)
		}
		if got := visibleWidth(row); got != 100 {
			t.Fatalf("row %d visibleWidth=%d, want 100", i, got)
		}
	}

	// Verify home footer shows MCP status on left and version on right (row rows-1 with 1-row bottom margin).
	footerPlain := stripANSI(sess.prevLines[len(sess.prevLines)-2])
	if !strings.Contains(footerPlain, "⊙ 2 MCP /mcps") || !strings.Contains(footerPlain, appDisplayVersion) {
		t.Fatalf("expected home footer with MCP status and version, got %q", footerPlain)
	}
}

func TestPromptBoxGeometryAndPadding(t *testing.T) {
	out := &syncBuffer{}
	s, err := Frontend().Open(fe.Env{
		Out:     out,
		Columns: 120,
		Getenv:  func(string) string { return "" },
	})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = s.Close() }()
	sess := s.(*session)
	sess.cols = 120
	sess.rows = 30

	if err := s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "editor", Index: 0, Node: fe.Editor{Sendable: true}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "footer", Index: 1, Node: fe.Footer{
				Model:         "claude-sonnet-4",
				Provider:      "anthropic",
				ThinkingLevel: "medium",
			}},
		},
	}); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	// Find prompt box rows by looking for ┃ and ╹.
	var barRows []string
	var lipRow string
	for _, line := range sess.prevLines {
		p := stripANSI(line)
		if strings.Contains(p, "┃") {
			barRows = append(barRows, p)
		}
		if strings.Contains(p, "╹") {
			lipRow = p
		}
	}
	// 4 tinted rows: top padding, editor placeholder, blank separator, metadata row.
	if len(barRows) != 4 {
		t.Fatalf("expected 4 tinted composer rows (top pad, editor, blank sep, meta), got %d:\n%s", len(barRows), strings.Join(barRows, "\n"))
	}
	if strings.TrimSpace(strings.ReplaceAll(barRows[0], "┃", "")) != "" {
		t.Fatalf("expected blank top padding row, got %q", barRows[0])
	}
	if !strings.Contains(barRows[1], "Ask anything") {
		t.Fatalf("expected placeholder on row 1, got %q", barRows[1])
	}
	if strings.TrimSpace(strings.ReplaceAll(barRows[2], "┃", "")) != "" {
		t.Fatalf("expected blank separator row before metadata, got %q", barRows[2])
	}
	if !strings.Contains(barRows[3], "Build · claude-sonnet-4 Anthropic · medium") {
		t.Fatalf("expected metadata row without brackets, got %q", barRows[3])
	}
	// Max width on splash is 75 (1 `╹` + 74 `▀`).
	lipTrimmed := strings.TrimSpace(lipRow)
	if visibleWidth(lipTrimmed) != 75 {
		t.Fatalf("expected splash prompt max width 75, got %d (%q)", visibleWidth(lipTrimmed), lipTrimmed)
	}
}

func TestAutocompleteRendersAbovePromptWithoutShifting(t *testing.T) {
	out := &syncBuffer{}
	s, err := Frontend().Open(fe.Env{
		Out:     out,
		Columns: 100,
		Getenv:  func(string) string { return "" },
	})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = s.Close() }()
	sess := s.(*session)
	sess.cols = 100
	sess.rows = 30

	// First render splash without autocomplete and record prompt lip row index.
	if err := s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "editor", Index: 0, Node: fe.Editor{Text: "/", Cursor: 1, Sendable: true}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "footer", Index: 1, Node: fe.Footer{Model: "claude-sonnet-4"}},
		},
	}); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	findRow := func(substr string) int {
		for i, line := range sess.prevLines {
			if strings.Contains(stripANSI(line), substr) {
				return i
			}
		}
		return -1
	}
	lipBefore := findRow("╹")
	if lipBefore < 0 {
		t.Fatalf("expected prompt lip row before autocomplete")
	}

	// Now attach a 12-item SelectList autocomplete dock.
	items := make([]fe.ViewItem, 12)
	for i := range items {
		items[i] = fe.ViewItem{
			Value:       "cmd" + string(rune('a'+i)),
			Label:       "cmd" + string(rune('a'+i)),
			Description: "Description for command",
		}
	}
	items[0] = fe.ViewItem{Value: "agents", Label: "agents", Description: "Switch or inspect active agent"}
	items[1] = fe.ViewItem{Value: "btw", Label: "btw", Description: "Ask a side question"}

	if err := s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "dock.below", Index: 2, Node: fe.Lines{
				View: &fe.View{
					Root: fe.ViewNode{
						Kind:       fe.ViewKindSelectList,
						Items:      items,
						Selected:   1,
						MaxVisible: 10,
					},
				},
			}},
		},
	}); err != nil {
		t.Fatalf("Apply with autocomplete failed: %v", err)
	}

	lipAfter := findRow("╹")
	if lipAfter != lipBefore {
		t.Fatalf("prompt box shifted vertically when autocomplete opened: before=%d after=%d", lipBefore, lipAfter)
	}

	// Prompt top padding row is lipAfter - 4; autocomplete must sit directly above it.
	promptTopRow := lipAfter - 4
	acFirstRow := findRow("/agents")
	acSelectedRow := findRow("/btw")
	if acFirstRow < 0 || acSelectedRow < 0 {
		t.Fatalf("expected /-prefixed autocomplete items /agents and /btw")
	}
	if acFirstRow >= promptTopRow || acSelectedRow >= promptTopRow {
		t.Fatalf("expected autocomplete rows (%d, %d) ABOVE promptTopRow (%d)", acFirstRow, acSelectedRow, promptTopRow)
	}
	// Selected row uses #23344b (35;52;75) bg and #7699fe (118;153;254) left rail.
	selLine := sess.prevLines[acSelectedRow]
	if !strings.Contains(selLine, "\x1b[48;2;35;52;75m") {
		t.Fatalf("expected selected autocomplete row bg #23344b (35;52;75), got %q", selLine)
	}
	if !strings.Contains(selLine, "\x1b[38;2;118;153;254m") {
		t.Fatalf("expected selected autocomplete rail #7699fe (118;153;254), got %q", selLine)
	}
	// Up to 10 items visible (item 10 /cmdk should not be shown while selected=1).
	if findRow("/cmdk") >= 0 {
		t.Fatalf("expected at most 10 autocomplete rows visible")
	}
	// Item 9 (/cmdj) should be visible.
	if findRow("/cmdj") < 0 {
		t.Fatalf("expected 10th autocomplete row /cmdj to be visible")
	}
}

func TestNewLeaderChordsCtrlOAndF2(t *testing.T) {
	var sent []string
	out := &syncBuffer{}
	s, err := Frontend().Open(fe.Env{
		Out:     out,
		Columns: 100,
		Getenv:  func(string) string { return "" },
		Send:    func(text string) { sent = append(sent, text) },
	})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = s.Close() }()

	// Ctrl+X l opens the native Sessions modal directly; Escape closes it before the next chord.
	if !s.HandleInput("\x18") || !s.HandleInput("l") {
		t.Fatalf("expected Ctrl+X l to open native sessions dialog")
	}
	if !strings.Contains(stripANSI(out.String()), "Search sessions") {
		t.Fatalf("expected Ctrl+X l to render native sessions dialog, got:\n%s", stripANSI(out.String()))
	}
	if !s.HandleInput("\x1b") {
		t.Fatalf("expected Escape to close sessions dialog")
	}

	chords := []struct {
		key  string
		want string
	}{
		{"e", "/editor"},
		{"g", "/timeline"},
		{"m", "/models"},
		{"t", "/themes"},
	}
	for _, tc := range chords {
		if !s.HandleInput("\x18") || !s.HandleInput(tc.key) {
			t.Fatalf("expected Ctrl+X %s to be handled", tc.key)
		}
	}
	if !s.HandleInput("\x0f") {
		t.Fatalf("expected Ctrl+O to be handled")
	}
	if !s.HandleInput("\x1bOQ") {
		t.Fatalf("expected F2 to be handled")
	}

	want := []string{"/editor", "/timeline", "/models", "/themes", "/open", "/models --recent"}
	if len(sent) != len(want) {
		t.Fatalf("sent commands mismatch: got %v, want %v", sent, want)
	}
	for i := range want {
		if sent[i] != want[i] {
			t.Fatalf("sent[%d]=%q, want %q (all=%v)", i, sent[i], want[i], sent)
		}
	}
}

func TestRuntimeSessionBannerSuppressionTabBarAndKnightRiderSpinner(t *testing.T) {
	var sent []string
	out := &syncBuffer{}
	s, err := Frontend().Open(fe.Env{
		Out:     out,
		Columns: 100,
		Getenv:  func(string) string { return "" },
		Send:    func(text string) { sent = append(sent, text) },
	})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = s.Close() }()
	sess := s.(*session)
	sess.cols = 100
	sess.rows = 30

	// 1. Apply PiG startup banner + hid-tools toast before any conversation: must STAY on splash!
	err = s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "header", Index: 0, Node: fe.Lines{Lines: []string{"PIG-OPENCODE", "Unofficial OpenCode v2.4.3 homage, forged in Go on PiG"}}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "toast-hid", Index: 1, Node: fe.Toast{Text: "Piglet pig-opencode hid 4 tools from the registry:\n- built-in tools: bash, powershell, find, ls"}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "editor", Index: 0, Node: fe.Editor{Sendable: true}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "footer", Index: 1, Node: fe.Footer{
				SessionName:  "Greeting",
				Model:        "gpt-6.1-sol",
				Provider:     "github-copilot",
				ContextUsage: fe.ContextUsage{Tokens: 5700, Percent: 3},
			}},
		},
	})
	if err != nil {
		t.Fatalf("Apply splash failed: %v", err)
	}
	splashPlain := stripANSI(strings.Join(sess.prevLines, "\n"))
	if strings.Contains(splashPlain, "hid 4 tools from the registry") {
		t.Fatalf("expected PiG tool-strip startup toast suppressed on splash, got:\n%s", splashPlain)
	}
	if !strings.Contains(splashPlain, "█▀▀█") {
		t.Fatalf("expected splash logo to stay active when only startup noise exists")
	}

	// 2. Add a real user message + active Working node (streaming): verify clean session view,
	// top tab bar ("Greeting"), NO startup banner dump, padded user bubble, and 8-cell Knight Rider
	// sliding bar spinner (`■` / `⬝`) on the LEFT with `esc interrupt` and `5.7k (3%)` on the RIGHT.
	err = s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "u1", Index: 2, Node: fe.MarkdownText{Role: fe.RoleUser, Text: "hi"}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "working", Index: 2, Node: fe.Working{Kind: fe.WorkingAgent, Message: "Working"}},
		},
	})
	if err != nil {
		t.Fatalf("Apply session failed: %v", err)
	}
	sessionPlain := stripANSI(strings.Join(sess.prevLines, "\n"))
	for _, forbidden := range []string{"PIG-OPENCODE", "forged in Go on PiG", "hid 4 tools from the registry"} {
		if strings.Contains(sessionPlain, forbidden) {
			t.Fatalf("expected startup noise %q suppressed in session view, got:\n%s", forbidden, sessionPlain)
		}
	}
	if !strings.Contains(stripANSI(sess.prevLines[0]), "Greeting") || !strings.Contains(stripANSI(sess.prevLines[0]), "+") {
		t.Fatalf("expected top session tab bar on row 0 with 'Greeting' and '+', got %q", stripANSI(sess.prevLines[0]))
	}
	lastRow := stripANSI(sess.prevLines[len(sess.prevLines)-2])
	if (!strings.Contains(lastRow, "■") && !strings.Contains(lastRow, "⬝")) || !strings.Contains(lastRow, "esc interrupt") {
		t.Fatalf("expected Knight Rider sliding-bar spinner + 'esc interrupt' on left of status row, got %q", lastRow)
	}
	if !strings.Contains(lastRow, "5.7K (3%)") || !strings.Contains(lastRow, "ctrl+p commands") {
		t.Fatalf("expected '5.7K (3%%)  ctrl+p commands' on right of status row, got %q", lastRow)
	}
	// Verify spinner sits to the LEFT of "esc interrupt" and "5.7K (3%)" sits to the RIGHT.
	escIdx := strings.Index(lastRow, "esc interrupt")
	tokIdx := strings.Index(lastRow, "5.7K (3%)")
	if escIdx < 0 || tokIdx < 0 || escIdx >= tokIdx {
		t.Fatalf("expected sliding-bar spinner + esc interrupt on left and token%% on right, got %q", lastRow)
	}

	// 3. Remove working node (session idle), then verify native Ctrl+T dispatches /thinking.
	if err := s.Apply(fe.Frame{
		Ops: []fe.Op{{Kind: fe.Remove, Region: fe.RegionDock, ID: "working"}},
	}); err != nil {
		t.Fatalf("Apply remove working failed: %v", err)
	}
	if !s.HandleInput("\x14") {
		t.Fatalf("expected Ctrl+T to be handled natively when idle")
	}
	if len(sent) != 1 || sent[0] != "/thinking" {
		t.Fatalf("expected Ctrl+T to send /thinking, got %v", sent)
	}
}

func TestTranscriptScrollingAndJumpToLatest(t *testing.T) {
	out := &syncBuffer{}
	s, err := Frontend().Open(fe.Env{
		Out:     out,
		Columns: 80,
		Getenv:  func(string) string { return "" },
	})
	if err != nil || s == nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = s.Close() }()
	sess := s.(*session)
	sess.cols = 80
	sess.rows = 18

	ops := []fe.Op{
		{Kind: fe.Insert, Region: fe.RegionDock, ID: "editor", Index: 0, Node: fe.Editor{Sendable: true}},
		{Kind: fe.Insert, Region: fe.RegionDock, ID: "footer", Index: 1, Node: fe.Footer{Model: "claude-sonnet-4"}},
	}
	for i := range 20 {
		ops = append(ops, fe.Op{
			Kind:   fe.Insert,
			Region: fe.RegionMain,
			ID:     "m" + string(rune('a'+i)),
			Index:  i,
			Node:   fe.MarkdownText{Role: fe.RoleUser, Text: "Message line " + string(rune('A'+i))},
		})
	}
	if err := s.Apply(fe.Frame{Ops: ops}); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	if sess.maxScroll <= 0 {
		t.Fatalf("expected positive maxScroll for tall transcript, got %d", sess.maxScroll)
	}

	// PgUp scrolls up and shows "Jump to latest ↓".
	out.Reset()
	if !s.HandleInput("\x1b[5~") {
		t.Fatalf("expected PgUp to be handled")
	}
	if sess.scrollOffset <= 0 {
		t.Fatalf("expected scrollOffset > 0 after PgUp, got %d", sess.scrollOffset)
	}
	if !strings.Contains(stripANSI(out.String()), "Jump to latest ↓") {
		t.Fatalf("expected Jump to latest indicator when scrolled up")
	}

	// SGR wheel down moves back toward bottom.
	prev := sess.scrollOffset
	if !s.HandleInput("\x1b[<65;10;10M") {
		t.Fatalf("expected SGR wheel down to be handled")
	}
	if sess.scrollOffset >= prev {
		t.Fatalf("expected scrollOffset to decrease after wheel down: prev=%d now=%d", prev, sess.scrollOffset)
	}

	// End jumps straight back to bottom.
	if !s.HandleInput("\x1b[F") {
		t.Fatalf("expected End to jump to latest")
	}
	if sess.scrollOffset != 0 {
		t.Fatalf("expected scrollOffset=0 after End, got %d", sess.scrollOffset)
	}
}

func TestMarkdownAndCodeBlockRendering(t *testing.T) {
	out := &syncBuffer{}
	s, err := Frontend().Open(fe.Env{
		Out:     out,
		Columns: 90,
		Getenv:  func(string) string { return "" },
	})
	if err != nil || s == nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = s.Close() }()
	sess := s.(*session)
	sess.cols = 90
	sess.rows = 36

	md := "# Title\n## Subtitle\n- Item with **bold** and `inline`\n> Quoted line\n---\n```go\nfunc main() {\n\treturn\n}\n```"
	if err := s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "a1", Index: 0, Node: fe.MarkdownText{Role: fe.RoleAssistant, Text: md}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "editor", Index: 0, Node: fe.Editor{Sendable: true}},
		},
	}); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	raw := out.String()
	plain := stripANSI(raw)
	for _, want := range []string{"Title", "Subtitle", "• Item with bold and inline", "┃ Quoted line", "───", "go", "func main()"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("expected %q in rendered markdown, got:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "# Title") || strings.Contains(plain, "**bold**") || strings.Contains(plain, "```go") {
		t.Fatalf("raw markdown syntax should be stripped, got:\n%s", plain)
	}
}

func TestBorderlessModalsAndSoftWrappedComposer(t *testing.T) {
	out := &syncBuffer{}
	s, err := Frontend().Open(fe.Env{
		Out:     out,
		Columns: 80,
		Getenv:  func(string) string { return "" },
	})
	if err != nil || s == nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = s.Close() }()
	sess := s.(*session)
	sess.cols = 80
	sess.rows = 30

	longText := strings.Repeat("word ", 25)
	if err := s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "editor", Index: 0, Node: fe.Editor{Text: longText, Cursor: len(longText), Sendable: true}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "footer", Index: 1, Node: fe.Footer{Model: "claude-sonnet-4"}},
		},
	}); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	// Verify soft-wrapped composer renders multiple editor lines without clipping.
	edLines := renderEditorWithCursor(longText, len(longText), 40, 6, sess.theme.Text, sess.theme.BackgroundElement, "#080808", sess.theme.Primary)
	if len(edLines) < 3 {
		t.Fatalf("expected soft-wrapped editor to span >=3 lines at width 40, got %d", len(edLines))
	}

	// Open Command Palette: verify borderless style (no ┌──┐ boxes, has ┃ selection bar and esc header).
	out.Reset()
	if !s.HandleInput("\x10") {
		t.Fatalf("expected Ctrl+P to open command palette")
	}
	modalPlain := stripANSI(out.String())
	if strings.Contains(modalPlain, "┌") || strings.Contains(modalPlain, "└") {
		t.Fatalf("expected borderless modal without box-drawing corners, got:\n%s", modalPlain)
	}
	if !strings.Contains(modalPlain, "Search commands") || !strings.Contains(modalPlain, "esc") || !strings.Contains(modalPlain, "┃") {
		t.Fatalf("expected borderless modal header + ┃ selection indicator, got:\n%s", modalPlain)
	}
}

func TestRenderSanitizesTabsAndControlBytes(t *testing.T) {
	out := &syncBuffer{}
	s, err := Frontend().Open(fe.Env{
		Out:     out,
		Columns: 60,
		Getenv:  func(string) string { return "" },
	})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = s.Close() }()
	sess := s.(*session)
	sess.mu.Lock()
	sess.cols = 60
	sess.rows = 30
	sess.mu.Unlock()

	if err := s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "t1", Index: 0, Node: fe.ToolCard{
				Name: "shell", Header: "$ echo", Status: fe.ToolDone, Expanded: true,
				Output: "\tindented\t\x1b[31mINJECTED\x1b[0m\r\n",
			}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "t2", Index: 1, Node: fe.ToolCard{
				Name: "edit", Header: "edit a.go", Status: fe.ToolDone,
				Diff: &fe.Diff{Path: "a.go", Text: "+\treturn\t\x1b[2Jbad\r\n"},
			}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "m1", Index: 2, Node: fe.MarkdownText{
				Role: fe.RoleAssistant,
				Text: "```go\n\tfunc f() { _ = \"\x1b[31mred\" }\n```",
			}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "ed", Index: 0, Node: fe.Editor{
				Text: "hello\t\x1bworld", Cursor: 5,
			}},
		},
	}); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	sess.mu.Lock()
	lines := sess.composeFrameLocked(60, 30)
	sess.mu.Unlock()
	for i, ln := range lines {
		if strings.ContainsRune(ln, '\t') {
			t.Fatalf("row %d contains raw tab: %q", i, ln)
		}
		if w := visibleWidth(ln); w > 60 {
			t.Fatalf("row %d width = %d > 60: %q", i, w, stripANSI(ln))
		}
	}
	joined := stripANSI(strings.Join(lines, "\n"))
	if !strings.Contains(joined, "\\x1b") {
		t.Fatalf("expected escaped \\x1b control byte in rendered output:\n%s", joined)
	}
}

func TestStartupSkipsQueryForBytesBufferAndWrapSafety(t *testing.T) {
	var buf bytes.Buffer
	s, err := Frontend().Open(fe.Env{
		Out:     &buf,
		Columns: 100,
		Getenv:  func(string) string { return "" },
	})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = s.Close() }()
	sess := s.(*session)
	if sess.rows != 24 {
		t.Fatalf("expected default 24 rows for *bytes.Buffer test sink, got %d", sess.rows)
	}
	if sess.stopResize != nil {
		t.Fatalf("expected watchResize skipped for *bytes.Buffer test sink")
	}
	if err := s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "ed", Index: 0, Node: fe.Editor{Sendable: true}},
		},
	}); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	raw := buf.String()
	if !strings.Contains(raw, "\x1b[?7l") || !strings.Contains(raw, "\x1b[?7h") {
		t.Fatalf("expected DEC autowrap disable/restore sequences (?7l/?7h) in painted frame")
	}
}

func TestToolCardMultiLineSanitizationAndWideRuneWidth(t *testing.T) {
	// P1 #3: wide BMP emoji + zero-width combining/VS16/ZWJ width checks.
	for _, r := range []rune{'⚡', '✅', '❌', '⭐', '✨'} {
		if got := runeWidth(r); got != 2 {
			t.Fatalf("runeWidth(%q) = %d, want 2", r, got)
		}
	}
	for _, r := range []rune{0x200d, 0xfe0f, 0x0301} {
		if got := runeWidth(r); got != 0 {
			t.Fatalf("runeWidth(U+%04X) = %d, want 0", r, got)
		}
	}

	out := &syncBuffer{}
	s, err := Frontend().Open(fe.Env{Out: out, Columns: 80, Getenv: func(string) string { return "" }})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = s.Close() }()
	sess := s.(*session)
	sess.mu.Lock()
	sess.cols = 80
	sess.rows = 30
	sess.mu.Unlock()

	if err := s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "sh", Index: 0, Node: fe.ToolCard{
				Name:      "shell",
				Arguments: map[string]any{"command": "echo line1\n\techo line2\r\n\x1b[31mboom"},
				Status:    fe.ToolDone,
			}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "sub", Index: 1, Node: fe.ToolCard{
				Name:      "subagent",
				Arguments: map[string]any{"subagent_type": "explore", "prompt": "step 1\nstep 2\t\x1b[2J"},
				Status:    fe.ToolDone,
			}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "ed", Index: 0, Node: fe.Editor{Sendable: true}},
		},
	}); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	sess.mu.Lock()
	lines := sess.composeFrameLocked(80, 30)
	sess.mu.Unlock()
	for i, ln := range lines {
		if strings.ContainsAny(ln, "\r\n\t") {
			t.Fatalf("row %d contains raw newline/tab: %q", i, ln)
		}
		if w := visibleWidth(ln); w > 80 {
			t.Fatalf("row %d width = %d > 80: %q", i, w, stripANSI(ln))
		}
	}
}

func TestMultiQuestionFormCardAndAllowOther(t *testing.T) {
	out := &syncBuffer{}
	var submitted fe.FormSubmit
	gotSubmit := false
	s, err := Frontend().Open(fe.Env{
		Out:     out,
		Columns: 100,
		Getenv:  func(string) string { return "" },
		SubmitForm: func(sub fe.FormSubmit) {
			submitted = sub
			gotSubmit = true
		},
	})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = s.Close() }()

	card := fe.FormCard{
		FormID: "f-multi",
		Title:  "Questions",
		Sections: []fe.FormSection{
			{
				ID: "s0",
				Fields: []fe.FormField{
					{
						ID:         "q_0",
						Kind:       "radio",
						Label:      "Pick language",
						AllowOther: true,
						Options: []fe.FormOption{
							{Value: "Go", Label: "Go"},
							{Value: "Rust", Label: "Rust"},
						},
					},
				},
			},
			{
				ID: "s1",
				Fields: []fe.FormField{
					{
						ID:         "q_1",
						Kind:       "radio",
						Label:      "Pick DB",
						AllowOther: true,
						Options: []fe.FormOption{
							{Value: "SQLite", Label: "SQLite"},
						},
					},
				},
			},
		},
	}
	if err := s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "form", Index: 0, Node: card},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "ed", Index: 0, Node: fe.Editor{Sendable: true}},
		},
	}); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	// Pick second option ("Rust") on q_0, press Enter -> advances to q_1 without submitting.
	s.HandleInput("\x1b[B")
	s.HandleInput("\r")
	if gotSubmit {
		t.Fatalf("expected Enter on q_0 to advance to q_1, not submit early")
	}

	// On q_1, move down to the AllowOther slot (index 1), type "Postgres", press Enter -> submits both!
	s.HandleInput("\x1b[B")
	for _, ch := range "Postgres" {
		s.HandleInput(string(ch))
	}
	s.HandleInput("\r")
	if !gotSubmit || !submitted.Submitted {
		t.Fatalf("expected form to submit after final question, got %+v", submitted)
	}
	if submitted.Values["q_0"] != "Rust" || submitted.Values["q_1"] != "Postgres" {
		t.Fatalf("unexpected form values: %#v", submitted.Values)
	}
}

func TestSelectorModalWindowingAndMetadata(t *testing.T) {
	out := &syncBuffer{}
	s, err := Frontend().Open(fe.Env{Out: out, Columns: 100, Getenv: func(string) string { return "" }})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = s.Close() }()
	sess := s.(*session)
	sess.mu.Lock()
	sess.cols = 100
	sess.rows = 30
	sess.mu.Unlock()

	items := make([]fe.SelectorItem, 47)
	for i := range items {
		items[i] = fe.SelectorItem{ID: strings.Repeat("t", 1) + string(rune('a'+(i%26))) + "-" + string(rune('0'+(i/10))), Label: "theme-" + string(rune('0'+(i/10))) + string(rune('0'+(i%10)))}
	}
	targetID := items[35].ID

	if err := s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "selector.1", Index: 0, Node: fe.Selector{
				Title:       "Allow shell?",
				Description: "Agent requests shell on rm -rf /tmp/demo",
				Confirm:     "Proceed with command?",
				Status:      "47 items",
				Searchable:  true,
				Query:       "theme",
				Tabs:        []fe.SelectorTab{{ID: "all", Label: "All"}, {ID: "fav", Label: "Favorites"}},
				Tab:         "all",
				Items:       items,
				Selected:    targetID,
			}},
		},
	}); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	plain := stripANSI(out.String())
	for _, want := range []string{
		"Agent requests shell on rm -rf /tmp/demo",
		"Proceed with command?",
		"47 items",
		"[All]",
		"theme-35",
		"↑ ",
		"↓ ",
	} {
		if !strings.Contains(plain, want) {
			t.Fatalf("expected %q in rendered selector modal, got:\n%s", want, plain)
		}
	}
}

func TestKittyKeyReleaseIgnoredAndLeaderChordWorks(t *testing.T) {
	out := &syncBuffer{}
	var sent []string
	s, err := Frontend().Open(fe.Env{
		Out:     out,
		Columns: 100,
		Getenv:  func(string) string { return "" },
		Send:    func(cmd string) { sent = append(sent, cmd) },
	})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = s.Close() }()

	if err := s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "ed", Index: 0, Node: fe.Editor{Sendable: true}},
		},
	}); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	// Kitty key-release events must be ignored (must not cancel leader or trigger shortcuts).
	if s.HandleInput("\x1b[120;5:3u") {
		t.Fatalf("expected Kitty key-release for Ctrl+X to be ignored")
	}

	// Ctrl+X press (CSI-u with CapsLock bit 64+5=69), followed by Ctrl+X release, followed by Kitty 't' press -> /themes.
	if !s.HandleInput("\x1b[120;69u") {
		t.Fatalf("expected Kitty Ctrl+X with lock bit to start leader")
	}
	if s.HandleInput("\x1b[120;5:3u") {
		t.Fatalf("expected Ctrl+X release event to be ignored while leaderPending")
	}
	if !s.HandleInput("\x1b[116;1u") {
		t.Fatalf("expected Kitty CSI-u 't' to complete leader chord")
	}
	if len(sent) != 1 || sent[0] != "/themes" {
		t.Fatalf("expected [/themes], got %v", sent)
	}

	// Open palette with Kitty Ctrl+P, close with Kitty Esc (\x1b[27u).
	if !s.HandleInput("\x1b[112;5u") {
		t.Fatalf("expected Kitty Ctrl+P to open palette")
	}
	sess := s.(*session)
	if !sess.paletteOpen {
		t.Fatalf("expected paletteOpen=true")
	}
	if !s.HandleInput("\x1b[27u") {
		t.Fatalf("expected Kitty Esc to close palette")
	}
	if sess.paletteOpen {
		t.Fatalf("expected paletteOpen=false after Kitty Esc")
	}
}

func TestLeaderChordHelpAndFooterIndicatorAndHostThemeSync(t *testing.T) {
	out := &syncBuffer{}
	var sent []string
	s, err := Frontend().Open(fe.Env{
		Out:     out,
		Columns: 100,
		Send:    func(text string) { sent = append(sent, text) },
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()

	if err := s.Apply(fe.Frame{
		Theme: &fe.Theme{Name: "dark", Dark: true},
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "editor", Index: 0, Node: fe.Editor{Text: "", Cursor: 0, Sendable: true}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "footer", Index: 1, Node: fe.Footer{
				Model:             "gpt-5",
				Cwd:               "/tmp/demo",
				ExtensionStatuses: []string{"opencode:theme=opencode"},
			}},
		},
	}); err != nil {
		t.Fatalf("Apply initial: %v", err)
	}

	// Ctrl+X sets leaderPending and shows "^X …" in footer.
	if !s.HandleInput("\x18") {
		t.Fatalf("expected Ctrl+X to be handled")
	}
	sess := s.(*session)
	sess.mu.Lock()
	leaderFrame := stripANSI(strings.Join(sess.composeFrameLocked(100, 24), "\n"))
	sess.mu.Unlock()
	if !strings.Contains(leaderFrame, "^X …") {
		t.Fatalf("expected ^X … leader indicator in footer while leaderPending, got:\n%s", leaderFrame)
	}

	// 'h' completes Ctrl+X h -> opens native Help modal and clears leader indicator.
	if !s.HandleInput("h") {
		t.Fatalf("expected Ctrl+X h to be handled")
	}
	sess.mu.Lock()
	afterFrame := stripANSI(strings.Join(sess.composeFrameLocked(100, 24), "\n"))
	sess.mu.Unlock()
	if strings.Contains(afterFrame, "^X …") {
		t.Fatalf("expected ^X … indicator to clear after chord completes")
	}
	if !strings.Contains(afterFrame, "Help") || !strings.Contains(afterFrame, "Press ctrl+p to see all available actions and commands") {
		t.Fatalf("expected native Help modal after Ctrl+X h, got:\n%s", afterFrame)
	}
	// Dismiss help modal with Escape.
	if !s.HandleInput("\x1b") {
		t.Fatalf("expected Escape to dismiss Help modal")
	}

	// Switching host theme via /settings -> Theme (e.g. light) updates palette even when
	// opencode:theme status has not changed yet.
	if err := s.Apply(fe.Frame{
		Theme: &fe.Theme{Name: "light", Dark: false},
	}); err != nil {
		t.Fatalf("Apply light theme: %v", err)
	}
	sess.mu.Lock()
	lightBg := sess.theme.Background
	sess.mu.Unlock()
	if lightBg != ResolveTheme("opencode-light").Background {
		t.Fatalf("expected opencode-light palette after host light theme change, got bg=%s", lightBg)
	}
}

func TestSearchableThemesPickerSwatchesAndNoColor(t *testing.T) {
	var actions []fe.Action
	out := &syncBuffer{}
	s, err := Frontend().Open(fe.Env{
		Out:     out,
		Columns: 100,
		Getenv:  func(string) string { return "" },
		Act:     func(a fe.Action) { actions = append(actions, a) },
	})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = s.Close() }()
	sess := s.(*session)
	sess.mu.Lock()
	sess.cols = 100
	sess.rows = 30
	sess.mu.Unlock()

	themeItems := []fe.SelectorItem{
		{ID: "0", Label: "opencode"},
		{ID: "1", Label: "dracula"},
		{ID: "2", Label: "cyberdream"},
		{ID: "3", Label: "tokyonight"},
	}
	if err := s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "selector.themes", Index: 0, Node: fe.Selector{
				Title:    "Select OpenCode theme",
				Items:    themeItems,
				Selected: "0",
			}},
		},
	}); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	raw := out.String()
	plain := stripANSI(raw)
	if !strings.Contains(plain, "Search themes") {
		t.Fatalf("expected Search themes header in theme selector, got:\n%s", plain)
	}
	if !strings.Contains(plain, "▪ opencode") {
		t.Fatalf("expected current-theme ▪ marker in theme selector, got:\n%s", plain)
	}

	// Type "cyber" to filter down to cyberdream and press Enter -> fe.Choose item "2".
	out.Reset()
	for _, ch := range "cyber" {
		if !s.HandleInput(string(ch)) {
			t.Fatalf("expected theme selector to consume %q", string(ch))
		}
	}
	filteredPlain := stripANSI(out.String())
	if !strings.Contains(filteredPlain, "cyber") || !strings.Contains(filteredPlain, "cyberdream") {
		t.Fatalf("expected filtered theme picker showing cyberdream, got:\n%s", filteredPlain)
	}
	if strings.Contains(filteredPlain, "dracula") {
		t.Fatalf("expected dracula to be filtered out when query is 'cyber', got:\n%s", filteredPlain)
	}
	if !s.HandleInput("\r") {
		t.Fatalf("expected Enter in theme selector to be handled")
	}
	if len(actions) != 1 || actions[0].Kind != fe.Choose || actions[0].Node != "selector.themes" || actions[0].Item != "2" {
		t.Fatalf("expected Choose action for cyberdream (id=2), got %+v", actions)
	}

	// Verify NO_COLOR suppresses swatches and ANSI color sequences.
	noColorOut := &syncBuffer{}
	ncSess, err := Frontend().Open(fe.Env{
		Out:     noColorOut,
		Columns: 100,
		Getenv: func(k string) string {
			if k == "NO_COLOR" {
				return "1"
			}
			return ""
		},
	})
	if err != nil {
		t.Fatalf("Open NO_COLOR failed: %v", err)
	}
	defer func() { _ = ncSess.Close() }()
	if err := ncSess.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "selector.themes", Index: 0, Node: fe.Selector{
				Title:    "Select OpenCode theme",
				Items:    themeItems,
				Selected: "0",
			}},
		},
	}); err != nil {
		t.Fatalf("Apply NO_COLOR failed: %v", err)
	}
	ncPlain := stripANSI(noColorOut.String())
	if strings.Contains(ncPlain, "█████") {
		t.Fatalf("expected NO_COLOR to omit color swatch blocks, got:\n%s", ncPlain)
	}
	if !strings.Contains(ncPlain, "cyberdream") {
		t.Fatalf("expected theme names still rendered under NO_COLOR, got:\n%s", ncPlain)
	}
}

func TestCommandPaletteSessionIDJump(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{name: "ses_id", input: "ses_01J9XYZABC1234", want: "/resume ses_01J9XYZABC1234"},
		{name: "uuid", input: "550e8400-e29b-41d4-a716-446655440000", want: "/resume 550e8400-e29b-41d4-a716-446655440000"},
		{name: "deep_link", input: "opencode://session/ses_deep999", want: "/resume ses_deep999"},
		{name: "hex_prefix", input: "a1b2c3d4", want: "/resume a1b2c3d4"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var sent []string
			out := &syncBuffer{}
			s, err := Frontend().Open(fe.Env{
				Out:     out,
				Columns: 110,
				Getenv:  func(string) string { return "" },
				Send:    func(text string) { sent = append(sent, text) },
			})
			if err != nil {
				t.Fatalf("Open failed: %v", err)
			}
			defer func() { _ = s.Close() }()
			_ = s.Apply(fe.Frame{
				Ops: []fe.Op{
					{Kind: fe.Insert, Region: fe.RegionDock, ID: "editor", Index: 0, Node: fe.Editor{Sendable: true}},
				},
			})
			if !s.HandleInput("\x10") {
				t.Fatalf("expected Ctrl+P to open palette")
			}
			out.Reset()
			if !s.HandleInput(tc.input) {
				t.Fatalf("expected palette to consume pasted session id %q", tc.input)
			}
			plain := stripANSI(out.String())
			if !strings.Contains(plain, "Jump to session ") {
				t.Fatalf("expected palette to offer session jump, got:\n%s", plain)
			}
			if !s.HandleInput("\r") {
				t.Fatalf("expected Enter to execute session jump")
			}
			if len(sent) != 1 || sent[0] != tc.want {
				t.Fatalf("expected sent [%q], got %v", tc.want, sent)
			}
		})
	}

	// Non-session-ID plain command words should not trigger /resume jump.
	if id, ok := extractSessionJumpID("themes"); ok {
		t.Fatalf("expected 'themes' not to match session ID, got %q", id)
	}
	if id, ok := extractSessionJumpID("/status"); ok {
		t.Fatalf("expected '/status' not to match session ID, got %q", id)
	}
}
