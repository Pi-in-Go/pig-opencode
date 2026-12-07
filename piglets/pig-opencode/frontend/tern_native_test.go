package frontend

import (
	"bytes"
	"strings"
	"testing"
	"time"

	fe "github.com/MichaelKinsy/PiG/extensions/sdk/frontend"
	"github.com/MichaelKinsy/PiG/extensions/sdk/tui"
	"github.com/MichaelKinsy/pigpen/piglets/pig-tern/frontend/terntest"
	"github.com/stencil-hq/tern-sdk/go/tern"
)

func TestTernNativeBrandWelcomeAndStructuredTranscript(t *testing.T) {
	host := terntest.NewHost(t)
	host.OpenReady(Frontend(), nil)

	// Startup header becomes pig-opencode's branded welcome card.
	ops := host.ApplyOps(fe.Op{
		Kind:   fe.Insert,
		Region: fe.RegionMain,
		ID:     "header",
		Index:  0,
		Node: fe.Lines{
			Lines: []string{"  pig v0.9.0", "  ctrl+o expand · esc interrupt"},
			Click: &fe.Area{Row: 0, Column: 0, Rows: 2, Columns: 6},
		},
	})
	welcomes := terntest.NodesByRole(ops, "opencode.welcome")
	if len(welcomes) != 1 {
		t.Fatalf("expected 1 opencode.welcome node, got %d in %#v", len(welcomes), ops)
	}
	if welcomes[0]["k"] != tern.KindCard {
		t.Fatalf("welcome kind = %v, want %q", welcomes[0]["k"], tern.KindCard)
	}
	if got := terntest.StringProp(welcomes[0], "head"); !strings.Contains(got, "pig-opencode") {
		t.Fatalf("welcome head = %q, want pig-opencode brand", got)
	}

	// Structured transcript options are advertised through Or().
	st, ok := host.Session().(fe.StructuredTranscriptSession)
	if !ok {
		t.Fatalf("session %T does not implement StructuredTranscriptSession", host.Session())
	}
	opts := st.StructuredTranscript()
	if !opts.Toasts || !opts.AssistantTurns || !opts.FormCards {
		t.Fatalf("StructuredTranscript = %+v, want all true", opts)
	}

	// Toast, AssistantTurn, and FormCard render natively.
	ops = host.ApplyOps(
		fe.Op{
			Kind:   fe.Insert,
			Region: fe.RegionMain,
			ID:     "toast1",
			Index:  1,
			Node:   fe.Toast{Level: fe.ToastWarning, Text: "Theme changed", Source: "pig-opencode"},
		},
		fe.Op{
			Kind:   fe.Insert,
			Region: fe.RegionMain,
			ID:     "turn1",
			Index:  2,
			Node: fe.AssistantTurn{
				Parts: []fe.AssistantPart{
					{ID: "th", Thinking: &fe.Thinking{Text: "checking files"}},
					{ID: "md", Markdown: &fe.MarkdownText{Role: fe.RoleAssistant, Text: "All done."}},
				},
			},
		},
		fe.Op{
			Kind:   fe.Insert,
			Region: fe.RegionMain,
			ID:     "form1",
			Index:  3,
			Node: fe.FormCard{
				FormID: "f1",
				Title:  "Permission required",
				Sections: []fe.FormSection{{
					ID:    "opencode-permission",
					Title: "shell",
					Fields: []fe.FormField{{
						ID:      "decision",
						Label:   "Decision",
						Kind:    "select",
						Default: "once",
						Options: []fe.FormOption{{Value: "once", Label: "Allow once"}, {Value: "reject", Label: "Reject"}},
					}},
				}},
			},
		},
	)
	if toasts := terntest.NodesByKind(ops, tern.KindToast); len(toasts) == 0 {
		t.Fatalf("expected native toast node in %#v", ops)
	}
	if turns := terntest.NodesByRole(ops, "pig.assistant"); len(turns) != 1 {
		t.Fatalf("expected native pig.assistant turn, got %d", len(turns))
	}
	if forms := terntest.NodesByRole(ops, "pig.form"); len(forms) != 1 {
		t.Fatalf("expected native pig.form card, got %d", len(forms))
	}
}

func TestTernNativeToolCardsAndGrouping(t *testing.T) {
	host := terntest.NewHost(t)
	host.OpenReady(Frontend(), nil)

	// Consecutive exploration calls (read + glob + grep) fold into one ExplorationGroup.
	ops := host.ApplyOps(
		fe.Op{
			Kind:   fe.Insert,
			Region: fe.RegionMain,
			ID:     "t-read",
			Index:  0,
			Node: fe.ToolCard{
				Name:      "read",
				Arguments: map[string]any{"filePath": "main.go", "offset": 10, "limit": 20},
				Status:    fe.ToolDone,
				Output:    "package main\n",
			},
		},
		fe.Op{
			Kind:   fe.Insert,
			Region: fe.RegionMain,
			ID:     "t-glob",
			Index:  1,
			Node: fe.ToolCard{
				Name:      "glob",
				Arguments: map[string]any{"pattern": "**/*.go"},
				Status:    fe.ToolDone,
				Output:    "main.go\nutil.go\n",
			},
		},
		fe.Op{
			Kind:   fe.Insert,
			Region: fe.RegionMain,
			ID:     "t-grep",
			Index:  2,
			Node: fe.ToolCard{
				Name:      "grep",
				Arguments: map[string]any{"pattern": "TODO", "path": "src"},
				Status:    fe.ToolDone,
				Output:    "src/a.go:1:TODO\n",
			},
		},
	)

	groups := terntest.NodesByRole(ops, "opencode.group.exploration")
	if len(groups) == 0 {
		t.Fatalf("expected opencode.group.exploration node in %#v", ops)
	}
	grp := groups[len(groups)-1]
	if grp["k"] != tern.KindTool || terntest.StringProp(grp, "title") != "Explored" ||
		terntest.StringProp(grp, "target") != "1 read, 2 searches" {
		t.Fatalf("exploration group = %#v", grp)
	}
	spacers := terntest.NodesByKind(ops, tern.KindSpacer)
	if len(spacers) < 2 {
		t.Fatalf("expected hidden spacers for grouped followers, got %#v", spacers)
	}

	// Non-exploration tool cards: edit (diff), shell (command), subagent (agent), todowrite (checklist), websearch.
	ops = host.ApplyOps(
		fe.Op{
			Kind:   fe.Insert,
			Region: fe.RegionMain,
			ID:     "t-edit",
			Index:  3,
			Node: fe.ToolCard{
				Name:      "edit",
				Arguments: map[string]any{"filePath": "notes.txt"},
				Status:    fe.ToolDone,
				Diff:      &fe.Diff{Path: "notes.txt", Text: "@@ -1 +1 @@\n-old\n+new\n"},
			},
		},
		fe.Op{
			Kind:   fe.Insert,
			Region: fe.RegionMain,
			ID:     "t-shell",
			Index:  4,
			Node: fe.ToolCard{
				Name:      "shell",
				Arguments: map[string]any{"command": "go test ./..."},
				Status:    fe.ToolDone,
				Elapsed:   500 * time.Millisecond,
				Output:    "ok\n",
			},
		},
		fe.Op{
			Kind:   fe.Insert,
			Region: fe.RegionMain,
			ID:     "t-subagent",
			Index:  5,
			Node: fe.ToolCard{
				Name:      "subagent",
				Arguments: map[string]any{"agent": "explore", "description": "Find config loaders", "model": "claude-sonnet-4"},
				Status:    fe.ToolDone,
				Output:    "Found config.go",
			},
		},
		fe.Op{
			Kind:   fe.Insert,
			Region: fe.RegionMain,
			ID:     "t-todo",
			Index:  6,
			Node: fe.ToolCard{
				Name: "todowrite",
				Arguments: map[string]any{
					"todos": []any{
						map[string]any{"content": "Wire Tern", "status": "completed"},
						map[string]any{"content": "Run tests", "status": "in_progress"},
					},
				},
				Status: fe.ToolDone,
			},
		},
		fe.Op{
			Kind:   fe.Insert,
			Region: fe.RegionMain,
			ID:     "t-web",
			Index:  7,
			Node: fe.ToolCard{
				Name:      "websearch",
				Arguments: map[string]any{"query": "opencode tui", "provider": "opencode"},
				Status:    fe.ToolDone,
				Output:    "Search results",
			},
		},
	)

	editCard := terntest.NodeByID(ops, "n.t-edit")
	if editCard == nil || editCard["k"] != tern.KindTool || terntest.StringProp(editCard, "role") != "opencode.tool.edit" ||
		terntest.StringProp(editCard, "title") != "Edit" || terntest.StringProp(editCard, "target") != "notes.txt" {
		t.Fatalf("edit card = %#v", editCard)
	}
	diffNode := terntest.NodeByID(ops, "n.t-edit.diff")
	if diffNode == nil || diffNode["k"] != tern.KindDiff || terntest.StringProp(diffNode, "path") != "notes.txt" {
		t.Fatalf("edit diff child = %#v", diffNode)
	}

	shellCard := terntest.NodeByID(ops, "n.t-shell")
	if shellCard == nil || shellCard["k"] != tern.KindTool || terntest.StringProp(shellCard, "role") != "opencode.tool.shell" ||
		terntest.StringProp(shellCard, "title") != "Shell" || terntest.StringProp(shellCard, "target") != "go test ./..." ||
		terntest.StringProp(shellCard, "targetKind") != "command" {
		t.Fatalf("shell card = %#v", shellCard)
	}

	agentCard := terntest.NodeByID(ops, "n.t-subagent")
	if agentCard == nil || agentCard["k"] != tern.KindAgent || terntest.StringProp(agentCard, "role") != "opencode.tool.subagent" ||
		terntest.StringProp(agentCard, "name") != "Explore Subagent" || terntest.StringProp(agentCard, "task") != "Find config loaders" {
		t.Fatalf("subagent card = %#v", agentCard)
	}

	todoCard := terntest.NodeByID(ops, "n.t-todo")
	if todoCard == nil || todoCard["k"] != tern.KindChecklist || terntest.StringProp(todoCard, "role") != "opencode.tool.todowrite" {
		t.Fatalf("todowrite checklist = %#v", todoCard)
	}

	webCard := terntest.NodeByID(ops, "n.t-web")
	if webCard == nil || webCard["k"] != tern.KindTool || terntest.StringProp(webCard, "role") != "opencode.tool.websearch" ||
		terntest.StringProp(webCard, "title") != "Web Search via OpenCode" {
		t.Fatalf("websearch card = %#v", webCard)
	}
}

func TestTernNativeSidebarWorkingStopAutocompleteAndReceipt(t *testing.T) {
	host := terntest.NewHost(t)
	host.OpenReady(Frontend(), nil)

	start := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	end := start.Add(2 * time.Second)

	ops := host.ApplyOps(
		fe.Op{
			Kind:   fe.Insert,
			Region: fe.RegionDock,
			ID:     "working",
			Index:  0,
			Node:   fe.Working{Message: "Thinking…", StartedAt: start, Interruptible: true},
		},
		fe.Op{
			Kind:   fe.Insert,
			Region: fe.RegionDock,
			ID:     "editor",
			Index:  1,
			Node: fe.Editor{
				Text:     "/th",
				Cursor:   3,
				Sendable: true,
				Autocomplete: &fe.Autocomplete{
					Prefix:   "/th",
					Selected: 0,
					Total:    1,
					Items: []fe.AutocompleteItem{
						{Value: "/themes", Label: "/themes", Description: "Pick a color theme"},
					},
				},
			},
		},
		fe.Op{
			Kind:   fe.Insert,
			Region: fe.RegionDock,
			ID:     "footer",
			Index:  2,
			Node: fe.Footer{
				SessionName:  "Fix parser",
				Cwd:          "~/repo",
				GitBranch:    "main",
				Model:        "claude-sonnet-4",
				ContextUsage: fe.ContextUsage{Percent: 35, Tokens: 35000, ContextWindow: 100000},
				UsageTotals:  fe.UsageTotals{Input: 1200, Output: 400, Cost: 0.08},
				ExtensionStatuses: []string{
					"opencode:agent=Plan",
					"opencode:todos=[✓] Audit|[•] Implement",
					"opencode:modified=frontend/tern_native.go",
					"opencode:mcp=[github]",
				},
			},
		},
	)

	// Right-docked sidebar (default terntest width 137 >= 120).
	side := terntest.NodeByID(ops, "layer.side")
	if side == nil || side["k"] != tern.KindOverlay ||
		terntest.StringProp(side, "side") != "right" ||
		terntest.StringProp(side, "role") != "opencode.sidebar" {
		t.Fatalf("side region overlay = %#v", side)
	}
	if kv := terntest.NodeByID(ops, "layer.side.session"); kv == nil || kv["k"] != tern.KindKV {
		t.Fatalf("sidebar session kv = %#v", kv)
	}
	if meter := terntest.NodeByID(ops, "layer.side.context"); meter == nil || meter["k"] != tern.KindMeter {
		t.Fatalf("sidebar context meter = %#v", meter)
	}
	if todos := terntest.NodeByID(ops, "layer.side.todos"); todos == nil || todos["k"] != tern.KindChecklist {
		t.Fatalf("sidebar todos checklist = %#v", todos)
	}
	if mod := terntest.NodeByID(ops, "layer.side.modified"); mod == nil || mod["k"] != tern.KindKV {
		t.Fatalf("sidebar modified kv = %#v", mod)
	}
	if mcp := terntest.NodeByID(ops, "layer.side.mcp"); mcp == nil || mcp["k"] != tern.KindKV {
		t.Fatalf("sidebar mcp kv = %#v", mcp)
	}

	// Native autocomplete overlay list.
	if ac := terntest.NodesByRole(ops, "pig.autocomplete"); len(ac) != 1 {
		t.Fatalf("expected 1 pig.autocomplete overlay, got %d", len(ac))
	}

	// Custom working row with spinner, elapsed, and Stop button invoking Env.Interrupt.
	workRow := terntest.NodeByID(ops, "dock.working")
	if workRow == nil || workRow["k"] != tern.KindRow || terntest.StringProp(workRow, "role") != "opencode.working" {
		t.Fatalf("working row = %#v", workRow)
	}
	stopBtn := terntest.NodeByID(ops, "dock.working.stop")
	if stopBtn == nil || stopBtn["k"] != tern.KindButton || terntest.StringProp(stopBtn, "role") != "opencode.working.stop" {
		t.Fatalf("working stop button = %#v", stopBtn)
	}
	host.Event(`{"ev":"action","sf":"pig","id":"dock.working.stop","act":"click"}`)
	host.Eventually("working Stop button to invoke Env.Interrupt", func() bool {
		return host.Interrupts() == 1
	})

	// Removing working and reporting LastTurnEndedAt renders the OpenCode turn receipt.
	ops = host.ApplyOps(
		fe.Op{
			Kind:   fe.Update,
			Region: fe.RegionDock,
			ID:     "footer",
			Index:  2,
			Node: fe.Footer{
				SessionName:          "Fix parser",
				Model:                "claude-sonnet-4",
				LastTurnEndedAt:      end,
				LastTurnTokensPerSec: 42.5,
				ExtensionStatuses:    []string{"opencode:agent=Plan"},
			},
		},
		fe.Op{
			Kind:   fe.Remove,
			Region: fe.RegionDock,
			ID:     "working",
			Index:  0,
		},
	)
	rcpt := terntest.NodeByID(ops, "dock.receipt")
	if rcpt == nil || rcpt["k"] != tern.KindText || terntest.StringProp(rcpt, "role") != "opencode.receipt" {
		t.Fatalf("turn receipt = %#v", rcpt)
	}
}

func TestTernNonTernAndOptOuts(t *testing.T) {
	front := Frontend()

	// Outside Tern, Frontend opens pig-opencode's ANSI session directly.
	var buf bytes.Buffer
	tmpAgent := t.TempDir()
	nonTernHost := terntest.NewHost(t)
	env := nonTernHost.NonTernEnv(map[string]string{"PIG_CODING_AGENT_DIR": tmpAgent})
	env.Out = &buf
	env.Columns = 100
	sess, err := front.Open(env)
	if err != nil || sess == nil {
		t.Fatalf("expected ANSI session outside Tern, got (%v, %v)", sess, err)
	}
	if _, ok := sess.(*session); !ok {
		t.Fatalf("outside Tern expected *session (ANSI), got %T", sess)
	}
	_ = sess.Close()

	// Inside Tern with PIG_TUI_NATIVE=0, native declines and ANSI opens.
	buf.Reset()
	optOutHost := terntest.NewHost(t)
	optOutEnv := optOutHost.Env(map[string]string{
		"PIG_TUI_NATIVE":       "0",
		"PIG_CODING_AGENT_DIR": tmpAgent,
	})
	optOutEnv.Out = &buf
	optOutEnv.Columns = 100
	sess, err = front.Open(optOutEnv)
	if err != nil || sess == nil {
		t.Fatalf("expected ANSI session under PIG_TUI_NATIVE=0, got (%v, %v)", sess, err)
	}
	if _, ok := sess.(*session); !ok {
		t.Fatalf("under PIG_TUI_NATIVE=0 expected *session (ANSI), got %T", sess)
	}
	_ = sess.Close()

	// Inside Tern with PIG_OPENCODE_STOCK_TUI=1, both native and ANSI decline (stock PiG TUI).
	stockHost := terntest.NewHost(t)
	sess, err = front.Open(stockHost.Env(map[string]string{"PIG_OPENCODE_STOCK_TUI": "1"}))
	if err != nil || sess != nil {
		t.Fatalf("under PIG_OPENCODE_STOCK_TUI=1 in Tern expected (nil, nil), got (%v, %v)", sess, err)
	}
}

func TestTernMidRunFallbackHandsOverToANSI(t *testing.T) {
	host := terntest.NewHost(t)
	tmpAgent := t.TempDir()
	host.OpenReady(Frontend(), map[string]string{"PIG_CODING_AGENT_DIR": tmpAgent})

	// Apply a frame natively while Tern is connected.
	_ = host.ApplyOps(
		fe.Op{Kind: fe.Insert, Region: fe.RegionMain, ID: "u1", Index: 0, Node: fe.MarkdownText{Role: fe.RoleUser, Text: "hello fallback"}},
		fe.Op{Kind: fe.Insert, Region: fe.RegionDock, ID: "editor", Index: 0, Node: fe.Editor{Text: "draft", Sendable: true}},
	)
	host.Out().Take()

	// Simulate Tern closing the surface mid-run ("gone" on surface "pig").
	host.Event(`{"ev":"gone","ids":["pig"]}`)

	// Wait until the next owner-loop Apply switches to pig-opencode's ANSI session and paints the replayed frame.
	host.Eventually("mid-run ANSI fallback output", func() bool {
		_ = host.Session().Apply(fe.Frame{
			Ops: []fe.Op{{
				Kind:   fe.Update,
				Region: fe.RegionDock,
				ID:     "editor",
				Node:   fe.Editor{Text: "draft after fallback", Sendable: true},
			}},
		})
		plain := tui.StripTerminalSequences(host.Out().Peek())
		return strings.Contains(plain, "hello fallback") && strings.Contains(plain, "draft after fallback")
	})

	// Original Env.Fallback must not have fired because pig-opencode's ANSI fallback took over cleanly.
	if fbs := host.Fallbacks(); len(fbs) != 0 {
		t.Fatalf("unexpected outer Env.Fallback calls: %v", fbs)
	}
}
