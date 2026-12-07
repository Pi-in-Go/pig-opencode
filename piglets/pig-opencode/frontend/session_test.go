package frontend

import (
	"fmt"
	"strings"
	"testing"
	"time"

	fe "github.com/MichaelKinsy/PiG/extensions/sdk/frontend"
)

func openTestSession(t *testing.T, cols, rows int) (*session, *syncBuffer) {
	t.Helper()
	out := &syncBuffer{}
	raw, err := Frontend().Open(fe.Env{
		Out:     out,
		Columns: cols,
		Getenv:  func(string) string { return "" },
	})
	if err != nil || raw == nil {
		t.Fatalf("Open failed: s=%v err=%v", raw, err)
	}
	s := raw.(*session)
	s.cols = cols
	s.rows = rows
	t.Cleanup(func() { _ = s.Close() })
	return s, out
}

func TestSessionToolRenderersSplitDiffWriteExecuteDiagnostics(t *testing.T) {
	s, out := openTestSession(t, 140, 45)
	s.detailsExpanded = true

	diffText := "@@ -10,3 +10,3 @@\n line10\n-oldVal := 1\n+newVal := 2\n line12"
	patchText := "*** Add File: added.go\n+package main\n*** Update File: main.go\n@@ -1,2 +1,2 @@\n-a\n+b\n*** Delete File: dead.go\n-gone\n*** End Patch"

	err := s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "u1", Index: 0, Node: fe.MarkdownText{Role: fe.RoleUser, Text: "Do work"}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "t-edit", Index: 1, Node: fe.ToolCard{
				Name:      "edit",
				Arguments: map[string]any{"filePath": "app.go"},
				Diff:      &fe.Diff{Path: "app.go", Text: diffText},
				Output:    "Error [11:4] undefined: newVal",
				Status:    fe.ToolDone,
			}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "t-write", Index: 2, Node: fe.ToolCard{
				Name:      "write",
				Arguments: map[string]any{"filePath": "hello.go", "content": "package main\nfunc main() {}"},
				Status:    fe.ToolDone,
			}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "t-exec", Index: 3, Node: fe.ToolCard{
				Name: "execute",
				Arguments: map[string]any{
					"code": "const x = await read({path: 'a.go'})",
					"toolCalls": []any{
						map[string]any{"tool": "read", "status": "completed", "input": map[string]any{"path": "a.go"}},
						map[string]any{"tool": "grep", "status": "error", "input": map[string]any{"pattern": "bad"}},
					},
				},
				Output: "line1\nline2",
				Status: fe.ToolDone,
			}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "t-read", Index: 4, Node: fe.ToolCard{
				Name:      "read",
				Arguments: map[string]any{"filePath": "notes.txt", "offset": 10, "limit": 20, "loaded": []any{"AGENTS.md"}},
				Status:    fe.ToolDone,
			}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "t-glob", Index: 5, Node: fe.ToolCard{
				Name:      "glob",
				Arguments: map[string]any{"pattern": "*.go", "path": "src", "count": 3},
				Status:    fe.ToolDone,
			}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "t-grep", Index: 6, Node: fe.ToolCard{
				Name:      "grep",
				Arguments: map[string]any{"pattern": "TODO", "path": "pkg", "matches": 1},
				Status:    fe.ToolDone,
			}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "t-patch", Index: 7, Node: fe.ToolCard{
				Name:      "patch",
				Arguments: map[string]any{"patchText": patchText},
				Status:    fe.ToolDone,
			}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "t-todo", Index: 8, Node: fe.ToolCard{
				Name:   "todowrite",
				Output: "",
				Status: fe.ToolDone,
			}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "t-denied", Index: 9, Node: fe.ToolCard{
				Name:      "read",
				Arguments: map[string]any{"filePath": "secret.txt"},
				Output:    "permission denied by user",
				Status:    fe.ToolError,
			}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "editor", Index: 0, Node: fe.Editor{Sendable: true}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "footer", Index: 1, Node: fe.Footer{Model: "claude-sonnet-4"}},
		},
	})
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	raw := out.String()
	plain := stripANSI(raw)
	for _, want := range []string{
		"← Edit app.go",
		"11 - oldVal := 1",
		"11 + newVal := 2",
		"│", // split diff divider at cols=140 (>120)
		"Error [11:4] undefined: newVal",
		"# Wrote hello.go",
		"  1 package main",
		"  2 func main() {}",
		"✓ execute",
		`› read path="a.go"`,
		`✗ grep pattern="bad"`,
		"→ Read notes.txt:10-29",
		"↳ Loaded AGENTS.md",
		`✱ Glob "*.go" in src (3 matches)`,
		`✱ Grep "TODO" in pkg (1 match)`,
		"# Created added.go",
		"← Edit main.go",
		"# Deleted dead.go",
		"⚙ Cleared todos",
	} {
		if !strings.Contains(plain, want) {
			t.Fatalf("expected %q in rendered tool cards, got:\n%s", want, plain)
		}
	}
	// Denied inline tool uses ANSI strikethrough (\x1b[9m).
	if !strings.Contains(raw, "\x1b[9m") {
		t.Fatalf("expected ANSI strikethrough for denied inline tool")
	}
}

func TestSessionInlinePermissionCardAndRejectReason(t *testing.T) {
	var submitted *fe.FormSubmit
	out := &syncBuffer{}
	raw, err := Frontend().Open(fe.Env{
		Out:     out,
		Columns: 120,
		Getenv:  func(string) string { return "" },
		SubmitForm: func(sub fe.FormSubmit) {
			cp := sub
			submitted = &cp
		},
	})
	if err != nil || raw == nil {
		t.Fatalf("Open failed: %v", err)
	}
	s := raw.(*session)
	s.cols = 120
	s.rows = 40
	defer func() { _ = s.Close() }()

	permCard := fe.FormCard{
		FormID: "perm-1",
		Title:  "Permission required",
		Sections: []fe.FormSection{{
			ID:          "opencode-permission",
			Title:       "edit",
			Description: "@@ -1,1 +1,1 @@\n-old\n+new",
			Fields: []fe.FormField{{
				ID:   "decision",
				Kind: "radio",
				Options: []fe.FormOption{
					{Value: "once", Label: "Allow once"},
					{Value: "always", Label: "Allow always", Description: "edit *.go"},
					{Value: "reject", Label: "Reject"},
				},
			}},
		}},
	}
	if err := s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "u1", Index: 0, Node: fe.MarkdownText{Role: fe.RoleUser, Text: "edit file"}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "f1", Index: 1, Node: permCard},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "editor", Index: 0, Node: fe.Editor{Sendable: true}},
		},
	}); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	plain := stripANSI(out.String())
	for _, want := range []string{"△ Permission required", "← edit", "Allow once", "Always allow", "Reject", "1 - old", "1 + new"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("expected %q in permission card, got:\n%s", want, plain)
		}
	}

	// Move right ('l') to focus "Allow always" and verify rule preview appears.
	out.Reset()
	if !s.HandleInput("l") {
		t.Fatalf("expected 'l' to move selection on permission card")
	}
	alwaysPlain := stripANSI(out.String())
	if !strings.Contains(alwaysPlain, "edit *.go") {
		t.Fatalf("expected Always rule preview 'edit *.go', got:\n%s", alwaysPlain)
	}

	// Press 'r' to enter RejectPrompt sub-stage, type reason, and press Enter.
	out.Reset()
	if !s.HandleInput("r") {
		t.Fatalf("expected 'r' to open RejectPrompt")
	}
	rejectPlain := stripANSI(out.String())
	if !strings.Contains(rejectPlain, "Reject permission") || !strings.Contains(rejectPlain, "Tell OpenCode what to do differently") {
		t.Fatalf("expected RejectPrompt card, got:\n%s", rejectPlain)
	}
	s.HandleInput("use tests instead")
	s.HandleInput("\r")
	if submitted == nil || !submitted.Submitted || submitted.Values["decision"] != "reject" || submitted.Values["reason"] != "use tests instead" {
		t.Fatalf("unexpected reject FormSubmit: %+v", submitted)
	}
}

func TestSessionGroupsVerbosityCompactionAndQueuedDock(t *testing.T) {
	s, out := openTestSession(t, 120, 40)

	err := s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "u1", Index: 0, Node: fe.MarkdownText{Role: fe.RoleUser, Text: "Investigate"}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "th1", Index: 1, Node: fe.Thinking{Text: "**Inspecting auth**\n\n[REDACTED] Checking tokens"}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "r1", Index: 2, Node: fe.ToolCard{Name: "read", Arguments: map[string]any{"filePath": "auth.go"}, Status: fe.ToolDone}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "g1", Index: 3, Node: fe.ToolCard{Name: "grep", Arguments: map[string]any{"pattern": "token"}, Status: fe.ToolDone}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "c1", Index: 4, Node: fe.Toast{Level: fe.ToastInfo, Text: "Compaction queued"}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "c2", Index: 5, Node: fe.Toast{Level: fe.ToastInfo, Text: "Compacting session context..."}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "a1", Index: 6, Node: fe.AssistantTurn{
				Parts:         []fe.AssistantPart{{Markdown: &fe.MarkdownText{Role: fe.RoleAssistant, Text: "Done."}}},
				TerminalError: []string{"Step interrupted"},
				TurnUsage:     &fe.TurnUsage{Output: 50, Duration: 500 * time.Millisecond},
			}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "editor", Index: 0, Node: fe.Editor{Sendable: true}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "footer", Index: 1, Node: fe.Footer{
				Model: "claude-sonnet-4",
				ExtensionStatuses: []string{
					`opencode:queued=["follow up 1","follow up 2"]`,
					`opencode:goal=Ship parity`,
				},
			}},
		},
	})
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	plain := stripANSI(out.String())
	for _, want := range []string{
		"+ 1 thought, 1 read, 1 tool",
		"◇ Compaction queued",
		"Compaction",
		"interrupted",
		"2 queued · follow up 1",
	} {
		if !strings.Contains(plain, want) {
			t.Fatalf("expected %q in low verbosity output, got:\n%s", want, plain)
		}
	}

	// Cycle verbosity via Ctrl+X v to medium: should show ReasoningGroup + ExplorationGroup.
	out.Reset()
	s.HandleInput("\x18") // Ctrl+X
	s.HandleInput("v")
	medPlain := stripANSI(out.String())
	if !strings.Contains(medPlain, "+ Thought: Inspecting auth") {
		t.Fatalf("expected ReasoningGroup header in medium verbosity, got:\n%s", medPlain)
	}
	if !strings.Contains(medPlain, "→ Explored: 1 read, 1 search") {
		t.Fatalf("expected ExplorationGroup header in medium verbosity, got:\n%s", medPlain)
	}
	if strings.Contains(medPlain, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] to be stripped from reasoning")
	}

	// Click the ExplorationGroup header row to toggle per-group disclosure.
	var exploreLine int = -1
	for _, ht := range s.hitTargets {
		if ht.kind == "group" && strings.HasPrefix(ht.id, "explore:") {
			exploreLine = ht.startLine
			break
		}
	}
	if exploreLine < 0 {
		t.Fatalf("expected explore group hit target")
	}
	clickRow := s.transcriptTopRow + (exploreLine - s.lastTranscriptStart) + 1 // 1-based terminal row
	out.Reset()
	s.HandleInput(fmt.Sprintf("\x1b[<0;10;%dm", clickRow))
	expandedGroupPlain := stripANSI(out.String())
	if !strings.Contains(expandedGroupPlain, "→ Read auth.go") {
		t.Fatalf("expected per-group click to expand ExplorationGroup children, got:\n%s", expandedGroupPlain)
	}
}

func TestSessionFindBarHighlightingAndNavigation(t *testing.T) {
	s, out := openTestSession(t, 120, 30)

	if err := s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "u1", Index: 0, Node: fe.MarkdownText{Role: fe.RoleUser, Text: "Find alpha here"}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "a1", Index: 1, Node: fe.MarkdownText{Role: fe.RoleAssistant, Text: "Alpha appears again and ALPHA once more."}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "editor", Index: 0, Node: fe.Editor{Text: "my unsent draft", Sendable: true}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "footer", Index: 1, Node: fe.Footer{ExtensionStatuses: []string{"opencode:session_find=true"}}},
		},
	}); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	// Open FindBar with Ctrl+X f.
	out.Reset()
	s.HandleInput("\x18")
	s.HandleInput("f")
	if !s.find.open {
		t.Fatalf("expected Ctrl+X f to open FindBar")
	}
	// Type query "alpha".
	out.Reset()
	s.HandleInput("alpha")
	plain := stripANSI(out.String())
	if !strings.Contains(plain, "Find · 1 of 3") {
		t.Fatalf("expected 'Find · 1 of 3' in FindBar, got:\n%s", plain)
	}
	// Press Enter to move to next match (2 of 3).
	out.Reset()
	s.HandleInput("\r")
	plain2 := stripANSI(out.String())
	if !strings.Contains(plain2, "Find · 2 of 3") {
		t.Fatalf("expected 'Find · 2 of 3' after Enter, got:\n%s", plain2)
	}
	// Press Esc to close FindBar and restore prompt box with draft intact.
	out.Reset()
	s.HandleInput("\x1b")
	if s.find.open {
		t.Fatalf("expected Esc to close FindBar")
	}
	restored := stripANSI(out.String())
	if !strings.Contains(restored, "my unsent draft") {
		t.Fatalf("expected original prompt draft to be preserved after closing FindBar, got:\n%s", restored)
	}
}

func TestSessionTimelineMessageActionsAndExecuteDetailModals(t *testing.T) {
	var sentCmds []string
	var lastEdit fe.Edit
	out := &syncBuffer{}
	raw, err := Frontend().Open(fe.Env{
		Out:     out,
		Columns: 120,
		Getenv:  func(string) string { return "" },
		Send:    func(cmd string) { sentCmds = append(sentCmds, cmd) },
		Edit:    func(ed fe.Edit) { lastEdit = ed },
	})
	if err != nil || raw == nil {
		t.Fatalf("Open failed: %v", err)
	}
	s := raw.(*session)
	s.cols = 120
	s.rows = 35
	defer func() { _ = s.Close() }()

	if err := s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "u1", Index: 0, Node: fe.MarkdownText{Role: fe.RoleUser, Text: "First question"}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "a1", Index: 1, Node: fe.MarkdownText{Role: fe.RoleAssistant, Text: "First answer"}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "u2", Index: 2, Node: fe.MarkdownText{Role: fe.RoleUser, Text: "Second question"}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "ex1", Index: 3, Node: fe.ToolCard{
				Name:      "execute",
				Arguments: map[string]any{"code": "return 42"},
				Output:    "42",
				Status:    fe.ToolDone,
			}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "editor", Index: 0, Node: fe.Editor{Sendable: true}},
		},
	}); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	// Open DialogTimeline via Ctrl+X g.
	out.Reset()
	s.HandleInput("\x18")
	s.HandleInput("g")
	tlPlain := stripANSI(out.String())
	if !strings.Contains(tlPlain, "Search timeline") || !strings.Contains(tlPlain, "Second question") || !strings.Contains(tlPlain, "First question") {
		t.Fatalf("expected Timeline modal with Search timeline and user messages, got:\n%s", tlPlain)
	}

	// Press Enter on newest message to chain into DialogMessage ("Message Actions").
	out.Reset()
	s.HandleInput("\r")
	maPlain := stripANSI(out.String())
	for _, want := range []string{"Message Actions", "Jump to", "Revert", "Copy", "Fork"} {
		if !strings.Contains(maPlain, want) {
			t.Fatalf("expected %q in Message Actions modal, got:\n%s", want, maPlain)
		}
	}

	// Down to Revert, Enter -> sends /undo and restores prompt draft.
	s.HandleInput("\x1b[B")
	s.HandleInput("\r")
	if len(sentCmds) == 0 || sentCmds[len(sentCmds)-1] != "/undo" {
		t.Fatalf("expected Revert to send /undo, got %v", sentCmds)
	}
	if lastEdit.Text != "Second question" {
		t.Fatalf("expected Revert to restore user message to composer draft, got %q", lastEdit.Text)
	}

	// Open DialogExecute directly and verify code, output, and 'c' copy feedback.
	out.Reset()
	s.mu.Lock()
	s.openExecuteDetailModalLocked("ex1")
	_ = s.paintLocked()
	s.mu.Unlock()
	exPlain := stripANSI(out.String())
	if !strings.Contains(exPlain, "execute") || !strings.Contains(exPlain, "return 42") || !strings.Contains(exPlain, "copy code") {
		t.Fatalf("expected DialogExecute modal with code and copy actions, got:\n%s", exPlain)
	}
	out.Reset()
	s.HandleInput("c")
	copiedPlain := stripANSI(out.String())
	if !strings.Contains(copiedPlain, "✓ copied") {
		t.Fatalf("expected '✓ copied' feedback after pressing 'c', got:\n%s", copiedPlain)
	}
}

func TestSessionSwitchInstructionsTokensAndLocationMissing(t *testing.T) {
	s, out := openTestSession(t, 120, 40)
	defer func() { _ = s.Close() }()
	s.mu.Lock()
	s.ToggleTurnTokensLocked()
	s.mu.Unlock()

	if err := s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "u1", Index: 0, Node: fe.MarkdownText{Role: fe.RoleUser, Text: "Hello"}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "a1", Index: 1, Node: fe.AssistantTurn{
				Parts:         []fe.AssistantPart{{Markdown: &fe.MarkdownText{Text: "Hi there"}}},
				TerminalError: []string{"provider.free-limit exceeded"},
				TurnUsage:     &fe.TurnUsage{Input: 1000, Output: 250, CacheRead: 500},
			}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "editor", Index: 0, Node: fe.Editor{Sendable: true}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "footer", Index: 1, Node: fe.Footer{
				Model: "gpt-6.1-sol",
				ExtensionStatuses: []string{
					"opencode:instructions=AGENTS.md|CLAUDE.md",
					"opencode:switch=1|agent|Build|Plan",
					"opencode:location_missing=/tmp/gone-dir",
				},
			}},
		},
	}); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	plain := stripANSI(out.String())
	for _, want := range []string{
		"◈ Instructions: 2 files",
		"Session location unavailable",
		"/tmp/gone-dir",
		"You've used today's free messages.",
		"Tokens: 1 step",
		"Switched agent from Build to Plan",
	} {
		if !strings.Contains(plain, want) {
			t.Fatalf("expected %q in rendered session, got:\n%s", want, plain)
		}
	}
}

func TestSessionBtwModalDiffViewerDrawerAndSidebar(t *testing.T) {
	s, out := openTestSession(t, 160, 30)
	defer func() { _ = s.Close() }()

	if err := s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "u1", Index: 0, Node: fe.MarkdownText{Role: fe.RoleUser, Text: "Edit file"}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "e1", Index: 1, Node: fe.ToolCard{
				Name:   "edit",
				Status: fe.ToolDone,
				Diff:   &fe.Diff{Path: "notes.txt", Text: "@@ -1,3 +1,3 @@\n alpha\n-beta\n+BETA\n gamma\n"},
			}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "editor", Index: 0, Node: fe.Editor{Sendable: true}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "footer", Index: 1, Node: fe.Footer{
				Model: "gpt-6.1-sol",
				Cwd:   "/tmp/work",
				ExtensionStatuses: []string{
					"opencode:todos=[ ] t1|[ ] t2|[ ] t3",
					"opencode:mcp=3 configured (fs, git, web)",
					"opencode:btw=pending|what is this?",
				},
			}},
		},
	}); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	plain := stripANSI(out.String())
	for _, want := range []string{"/btw", "▶ Todo (3 remaining)", "▶ MCP (3 active)"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("expected %q in sidebar/footer, got:\n%s", want, plain)
		}
	}

	// Trigger /btw answer modal.
	out.Reset()
	if err := s.Apply(fe.Frame{
		Ops: []fe.Op{
			{Kind: fe.Update, Region: fe.RegionDock, ID: "footer", Node: fe.Footer{
				Model: "gpt-6.1-sol",
				ExtensionStatuses: []string{
					"opencode:btw=answer|what is this?|It is a test answer.",
				},
			}},
		},
	}); err != nil {
		t.Fatalf("Apply btw answer failed: %v", err)
	}
	btwPlain := stripANSI(out.String())
	if !strings.Contains(btwPlain, "Answer") || !strings.Contains(btwPlain, "It is a test answer.") {
		t.Fatalf("expected /btw Answer modal, got:\n%s", btwPlain)
	}
	s.mu.Lock()
	s.handleBtwModalInputLocked("\x1b")
	s.OpenDiffViewerLocked()
	out.Reset()
	_ = s.paintLocked()
	s.mu.Unlock()
	diffPlain := stripANSI(out.String())
	if !strings.Contains(diffPlain, "All · Base not reported") || !strings.Contains(diffPlain, "notes.txt") || !strings.Contains(diffPlain, "focus prompt") {
		t.Fatalf("expected docked DiffViewer with notes.txt, got:\n%s", diffPlain)
	}

	s.mu.Lock()
	s.handleDiffViewerInputLocked("\x1b")
	s.OpenComposerDrawerLocked("subagents")
	out.Reset()
	_ = s.paintLocked()
	s.mu.Unlock()
	drawerPlain := stripANSI(out.String())
	if !strings.Contains(drawerPlain, "Subagents") || !strings.Contains(drawerPlain, "Shell") ||
		strings.Contains(drawerPlain, "Terminals") ||
		!strings.Contains(drawerPlain, "No active subagents") || !strings.Contains(drawerPlain, "show inactive ctrl+a") {
		t.Fatalf("expected ComposerDrawer Subagents/Shell tabs (no inert Terminals), got:\n%s", drawerPlain)
	}
}

func TestTruncateFilePathMatchesUpstream(t *testing.T) {
	got := truncateFilePath("/private/tmp/fleet-parity/pig-opencode/work", 40)
	want := "/…/p…/tmp/fleet-parity/pig-opencode/work"
	if got != want {
		t.Fatalf("truncateFilePath = %q, want %q", got, want)
	}
	got2 := truncateFilePath("/private/tmp/fleet-parity/pig-opencode/cap-OcSession2/work", 27)
	if !strings.HasPrefix(got2, "/…/") || !strings.HasSuffix(got2, "/cap-OcSession2/work") {
		t.Fatalf("unexpected compact path: %q", got2)
	}
}

func TestRichTurnAndPermissionAndQuestionPromptsAndComposerRealData(t *testing.T) {
	for _, sz := range []struct{ cols, rows int }{{122, 40}, {100, 30}, {80, 24}} {
		var submits []fe.FormSubmit
		out := &syncBuffer{}
		rawSess, err := Frontend().Open(fe.Env{
			Out:        out,
			Columns:    sz.cols,
			SubmitForm: func(sub fe.FormSubmit) { submits = append(submits, sub) },
			Getenv:     func(string) string { return "" },
		})
		if err != nil {
			t.Fatalf("Open(%dx%d): %v", sz.cols, sz.rows, err)
		}
		s := rawSess.(*session)
		s.cols = sz.cols
		s.rows = sz.rows
		s.verbosity = verbosityHigh
		s.detailsExpanded = true

		// 1. Full turn: user message, reasoning, exploration reads/searches, edit diff, shell, todo, subagent, final markdown.
		if err := s.Apply(fe.Frame{Ops: []fe.Op{
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "u1", Index: 0, Node: fe.MarkdownText{Role: fe.RoleUser, Text: "Inspect notes.txt, update beta, run echo, update todos, ask explore subagent"}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "th1", Index: 1, Node: fe.Thinking{Text: "**Plan**\n\nRead notes.txt, grep, edit, shell, todo, subagent."}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "r1", Index: 2, Node: fe.ToolCard{Name: "read", Status: fe.ToolDone, Arguments: map[string]any{"filePath": "notes.txt"}, Result: []string{"alpha", "beta", "gamma"}}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "g1", Index: 3, Node: fe.ToolCard{Name: "grep", Status: fe.ToolDone, Arguments: map[string]any{"pattern": "beta"}, Result: []string{"notes.txt:2:beta"}}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "e1", Index: 4, Node: fe.ToolCard{Name: "edit", Status: fe.ToolDone, Diff: &fe.Diff{Path: "notes.txt", Text: "@@ -1,3 +1,3 @@\n alpha\n-beta\n+BETA\n gamma\n"}}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "sh1", Index: 5, Node: fe.ToolCard{Name: "shell", Status: fe.ToolDone, Arguments: map[string]any{"command": "echo ok"}, Result: []string{"ok"}}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "td1", Index: 6, Node: fe.ToolCard{Name: "todowrite", Status: fe.ToolDone, Result: []string{"[✓] Update notes.txt", "[ ] Verify output"}}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "sub1", Index: 7, Node: fe.ToolCard{Name: "subagent", Status: fe.ToolDone, Arguments: map[string]any{"agent": "explore", "description": "Check repo"}, Result: []string{"Clean"}}},
			{Kind: fe.Insert, Region: fe.RegionMain, ID: "a1", Index: 8, Node: fe.MarkdownText{Role: fe.RoleAssistant, Text: "## Summary\n\n- Updated **notes.txt**\n- Ran `echo ok`"}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "ed", Index: 0, Node: fe.Editor{Sendable: true}},
			{Kind: fe.Insert, Region: fe.RegionDock, ID: "ft", Index: 1, Node: fe.Footer{
				Model: "gpt-6.1-sol",
				Cwd:   "/tmp/work",
				ExtensionStatuses: []string{
					`opencode:todos=[✓] Update notes.txt|[ ] Verify output`,
					`opencode:modified=notes.txt`,
					`opencode:subagents=[{"id":"sub_1","agent":"explore","description":"Check repo","status":"running"}]`,
					`opencode:shells=[{"id":"sh_1","command":"sleep 10","done":false,"exitCode":0}]`,
				},
			}},
		}}); err != nil {
			t.Fatalf("Apply turn (%dx%d): %v", sz.cols, sz.rows, err)
		}
		plain := stripANSI(out.String())
		for _, want := range []string{"Summary", "notes.txt", "echo ok"} {
			if !strings.Contains(plain, want) {
				t.Fatalf("turn (%dx%d) missing %q in:\n%s", sz.cols, sz.rows, want, plain)
			}
		}

		// 2. Composer drawer renders real subagents and running shells from opencode:subagents/opencode:shells (no inert Terminals).
		s.mu.Lock()
		s.OpenComposerDrawerLocked("subagents")
		out.Reset()
		_ = s.paintLocked()
		s.mu.Unlock()
		subPlain := stripANSI(out.String())
		if !strings.Contains(subPlain, "Subagents (1)") || !strings.Contains(subPlain, "@explore") || !strings.Contains(subPlain, "Shell (1)") || strings.Contains(subPlain, "Terminals") {
			t.Fatalf("composer subagents tab (%dx%d) mismatch:\n%s", sz.cols, sz.rows, subPlain)
		}
		out.Reset()
		s.HandleInput("\x1b[C") // Right -> Shell tab
		shPlain := stripANSI(out.String())
		if !strings.Contains(shPlain, "$ sleep 10") {
			t.Fatalf("composer shell tab (%dx%d) missing real shell command:\n%s", sz.cols, sz.rows, shPlain)
		}
		s.HandleInput("\x1b") // Esc close drawer

		// 3. Permission prompt: open -> moved (Right to Allow always) -> answered (Enter submits decision=always).
		permCard := fe.FormCard{
			FormID: "perm-1",
			Title:  "Permission required",
			Sections: []fe.FormSection{{
				ID:          "opencode-permission",
				Title:       "shell",
				Description: "rm -rf build/",
				Fields: []fe.FormField{{
					ID:   "decision",
					Kind: "radio",
					Options: []fe.FormOption{
						{Value: "once", Label: "Allow once"},
						{Value: "always", Label: "Allow always", Description: "shell rm -rf build/*"},
						{Value: "reject", Label: "Reject"},
					},
				}},
			}},
		}
		out.Reset()
		_ = s.Apply(fe.Frame{Ops: []fe.Op{{Kind: fe.Insert, Region: fe.RegionMain, ID: "fc-perm", Index: 9, Node: permCard}}})
		if !strings.Contains(stripANSI(out.String()), "Permission required") {
			t.Fatalf("permission open (%dx%d) missing header", sz.cols, sz.rows)
		}
		out.Reset()
		s.HandleInput("\x1b[C") // Right -> Always allow
		if !strings.Contains(stripANSI(out.String()), "This will always allow the following patterns for this project.") {
			t.Fatalf("permission moved (%dx%d) missing always preview", sz.cols, sz.rows)
		}
		s.HandleInput("\r") // Enter -> submit
		if len(submits) != 1 || submits[0].FormID != "perm-1" || submits[0].Values["decision"] != "always" {
			t.Fatalf("permission answered (%dx%d) submit mismatch: %+v", sz.cols, sz.rows, submits)
		}
		_ = s.Apply(fe.Frame{Ops: []fe.Op{{Kind: fe.Remove, Region: fe.RegionMain, ID: "fc-perm"}}})

		// 4. Question prompt: open -> moved (Down to option 2) -> answered (Enter submits).
		qCard := fe.FormCard{
			FormID: "q-1",
			Title:  "Choose approach",
			Sections: []fe.FormSection{{
				ID: "s1",
				Fields: []fe.FormField{{
					ID:    "mode",
					Kind:  "radio",
					Label: "Which strategy?",
					Options: []fe.FormOption{
						{Value: "fast", Label: "Fast path"},
						{Value: "safe", Label: "Safe path"},
					},
				}},
			}},
		}
		out.Reset()
		_ = s.Apply(fe.Frame{Ops: []fe.Op{{Kind: fe.Insert, Region: fe.RegionMain, ID: "fc-q", Index: 9, Node: qCard}}})
		if !strings.Contains(stripANSI(out.String()), "Choose approach") {
			t.Fatalf("question open (%dx%d) missing header", sz.cols, sz.rows)
		}
		s.HandleInput("\x1b[B") // Down -> Safe path
		s.HandleInput("\r")     // Enter -> submit
		if len(submits) != 2 || submits[1].FormID != "q-1" || submits[1].Values["mode"] != "safe" {
			t.Fatalf("question answered (%dx%d) submit mismatch: %+v", sz.cols, sz.rows, submits)
		}
		_ = rawSess.Close()
	}
}
