package frontend

import (
	"bytes"
	"strings"
	"testing"
	"time"

	ternfe "github.com/MichaelKinsy/pigpen/piglets/pig-tern/frontend"
	"github.com/MichaelKinsy/pigpen/piglets/pig-tern/frontend/terntest"
	fe "github.com/Pi-in-Go/PiG/extensions/sdk/frontend"
	"github.com/Pi-in-Go/PiG/extensions/sdk/tui"
	"github.com/stencil-hq/tern/sdk/go/tern"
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
	// pig-tern v0.0.0-20261231190005 renders fe.Toast as a Tern notice part
	// (ANSI node with chatPart "notice"), not tern.KindToast.
	foundNotice := false
	for _, n := range terntest.NodesByKind(ops, tern.KindAnsi) {
		if terntest.StringProp(n, "chatPart") == "notice" && strings.Contains(terntest.StringProp(n, "text"), "Theme changed") {
			foundNotice = true
			break
		}
	}
	if !foundNotice {
		t.Fatalf("expected native notice node for toast in %#v", ops)
	}
	if turns := terntest.NodesByRole(ops, "pig.assistant"); len(turns) != 1 {
		t.Fatalf("expected native pig.assistant turn, got %d", len(turns))
	}
	if forms := terntest.NodesByRole(ops, "opencode.permission"); len(forms) != 1 {
		t.Fatalf("expected custom opencode.permission card, got %d", len(forms))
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

func TestTernNativeSidebarWorkingStopAndAutocomplete(t *testing.T) {
	host := terntest.NewHost(t)
	host.OpenReady(Frontend(), nil)

	start := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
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
			},
		},
		fe.Op{
			Kind:   fe.Insert,
			Region: fe.RegionDock,
			ID:     "dock.below",
			Index:  2,
			Node: fe.Lines{
				Lines: []string{"→ /themes  Pick a color theme"},
				View: &fe.View{Root: fe.ViewNode{
					Kind:       fe.ViewKindSelectList,
					ID:         "commands",
					Rows:       1,
					Width:      40,
					MaxVisible: 10,
					Selected:   0,
					Items:      []fe.ViewItem{{Value: "/themes", Label: "/themes", Description: "Pick a color theme"}},
				}},
			},
		},
		fe.Op{
			Kind:   fe.Insert,
			Region: fe.RegionDock,
			ID:     "footer",
			Index:  3,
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

	// Native dock.below SelectList renders as a Tern list.
	if lists := terntest.NodesByKind(ops, tern.KindList); len(lists) == 0 {
		t.Fatalf("expected dock.below SelectList as a native list, got %#v", ops)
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

}

func TestTernNativeCompactionRuleAndAssistantTurnFooter(t *testing.T) {
	host := terntest.NewHost(t)
	host.OpenReady(Frontend(), nil)

	ops := host.ApplyOps(
		fe.Op{
			Kind:   fe.Insert,
			Region: fe.RegionDock,
			ID:     "footer",
			Index:  0,
			Node: fe.Footer{
				Model:             "claude-sonnet-4",
				ExtensionStatuses: []string{"opencode:agent=Plan"},
			},
		},
		fe.Op{
			Kind:   fe.Insert,
			Region: fe.RegionMain,
			ID:     "compact1",
			Index:  0,
			Node:   fe.Toast{Level: fe.ToastInfo, Text: "Context compacted (120k → 30k tokens)"},
		},
		fe.Op{
			Kind:   fe.Insert,
			Region: fe.RegionMain,
			ID:     "turn1",
			Index:  1,
			Node: fe.AssistantTurn{
				Streaming: false,
				Parts: []fe.AssistantPart{
					{ID: "md", Markdown: &fe.MarkdownText{Role: fe.RoleAssistant, Text: "Refactored."}},
				},
				TurnUsage: &fe.TurnUsage{Output: 100, Duration: 2 * time.Second},
			},
		},
	)

	// Compaction toast renders as a horizontal rule divider.
	rule := terntest.NodeByID(ops, "n.compact1")
	if rule == nil || rule["k"] != tern.KindRule || terntest.StringProp(rule, "role") != "opencode.compaction" ||
		terntest.StringProp(rule, "label") != "Compaction" {
		t.Fatalf("compaction rule = %#v", rule)
	}

	// Settled AssistantTurn includes OpenCode's agent-coloured per-turn footer.
	footer := terntest.NodeByID(ops, "n.turn1.footer")
	if footer == nil || footer["k"] != tern.KindText || terntest.StringProp(footer, "role") != "opencode.turn.footer" {
		t.Fatalf("assistant turn footer = %#v", footer)
	}
	spans, _ := terntest.Props(footer)["spans"].([]any)
	var joined strings.Builder
	for _, sp := range spans {
		if m, ok := sp.(map[string]any); ok {
			if txt, ok := m["t"].(string); ok {
				joined.WriteString(txt)
			}
		}
	}
	got := joined.String()
	if !strings.Contains(got, "Plan") || !strings.Contains(got, "claude-sonnet-4") || !strings.Contains(got, "2.0s") {
		t.Fatalf("assistant turn footer text = %q, want Plan, model, and duration", got)
	}
}

func TestTernNativePermissionPromptStagesAndQuestionPrompt(t *testing.T) {
	host := terntest.NewHost(t)
	host.OpenReady(Frontend(), nil)

	permCard := fe.FormCard{
		FormID: "perm-1",
		Title:  "Permission required",
		Sections: []fe.FormSection{{
			ID:          "opencode-permission",
			Title:       "shell",
			Description: "rm -rf dist",
			Fields: []fe.FormField{{
				ID:      "decision",
				Kind:    "radio",
				Default: "once",
				Options: []fe.FormOption{
					{Value: "once", Label: "Allow once"},
					{Value: "always", Label: "Allow always", Description: "shell(rm *)"},
					{Value: "reject", Label: "Reject"},
				},
			}},
		}},
	}
	qCard := fe.FormCard{
		FormID:     "q-1",
		Title:      "Questions",
		SubmitText: "Submit",
		Sections: []fe.FormSection{{
			ID:    "sec_0",
			Title: "Deployment",
			Fields: []fe.FormField{{
				ID:         "q_0",
				Kind:       "radio",
				Label:      "Target environment?",
				Required:   true,
				AllowOther: true,
				Options: []fe.FormOption{
					{Value: "Staging", Label: "Staging"},
					{Value: "Production", Label: "Production"},
				},
			}},
		}},
	}

	ops := host.ApplyOps(
		fe.Op{Kind: fe.Insert, Region: fe.RegionMain, ID: "fperm", Index: 0, Node: permCard},
		fe.Op{Kind: fe.Insert, Region: fe.RegionMain, ID: "fq", Index: 1, Node: qCard},
	)

	// Permission prompt stage 1 renders as card[opencode.permission].
	pNode := terntest.NodeByID(ops, "n.fperm")
	if pNode == nil || pNode["k"] != tern.KindCard || terntest.StringProp(pNode, "role") != "opencode.permission" {
		t.Fatalf("permission card = %#v", pNode)
	}

	// Advance to reject-with-feedback second stage, type reason, and confirm.
	host.Out().Take()
	host.Event(`{"ev":"action","sf":"pig","id":"n.fperm.opt.reject_reason","act":"perm.reject_reason"}`)
	host.Eventually("permission reject stage card", func() bool {
		for _, f := range host.Frames() {
			rawOps, _ := f.Body["ops"].([]any)
			if rej := terntest.NodeByID(rawOps, "n.fperm"); rej != nil &&
				terntest.StringProp(rej, "role") == "opencode.permission.reject" {
				return true
			}
		}
		return false
	})
	host.Event(`{"ev":"edit","sf":"pig","id":"n.fperm.reason","from":0,"to":0,"text":"use safe clean"}`)
	host.Event(`{"ev":"action","sf":"pig","id":"n.fperm.confirm","act":"perm.reject_confirm"}`)
	host.Eventually("permission reject submit", func() bool {
		subs := host.FormSubmits()
		return len(subs) == 1 && subs[0].FormID == "perm-1" && subs[0].Submitted &&
			subs[0].Values["decision"] == "reject" && subs[0].Values["reason"] == "use safe clean"
	})

	// Question prompt renders as native questions[opencode.question] and submits selected answer.
	qNode := terntest.NodeByID(ops, "n.fq")
	if qNode == nil || qNode["k"] != tern.KindQuestions || terntest.StringProp(qNode, "role") != "opencode.question" {
		t.Fatalf("question card = %#v", qNode)
	}
	host.Event(`{"ev":"change","sf":"pig","id":"n.fq","item":"q_0","value":"Staging"}`)
	host.Event(`{"ev":"action","sf":"pig","id":"n.fq","act":"submit"}`)
	host.Eventually("question form submit", func() bool {
		subs := host.FormSubmits()
		return len(subs) == 2 && subs[1].FormID == "q-1" && subs[1].Submitted &&
			subs[1].Values["q_0"] == "Staging"
	})

	// Permission "Allow always" submits decision="always" (persisted by extension's pe.saved.Add).
	permAlways := permCard
	permAlways.FormID = "perm-2"
	qOther := qCard
	qOther.FormID = "q-2"
	host.ApplyOps(
		fe.Op{Kind: fe.Insert, Region: fe.RegionMain, ID: "fperm2", Index: 2, Node: permAlways},
		fe.Op{Kind: fe.Insert, Region: fe.RegionMain, ID: "fq2", Index: 3, Node: qOther},
	)
	host.Event(`{"ev":"action","sf":"pig","id":"n.fperm2.opt.always","act":"perm.always"}`)
	host.Eventually("permission allow always submit", func() bool {
		subs := host.FormSubmits()
		return len(subs) == 3 && subs[2].FormID == "perm-2" && subs[2].Submitted &&
			subs[2].Values["decision"] == "always"
	})

	// Question free-text "other" input edits and submits custom answer.
	host.Event(`{"ev":"edit","sf":"pig","id":"n.fq2.q_0.other","from":0,"to":0,"text":"Canary"}`)
	host.Event(`{"ev":"action","sf":"pig","id":"n.fq2","act":"submit"}`)
	host.Eventually("question other input submit", func() bool {
		subs := host.FormSubmits()
		return len(subs) == 4 && subs[3].FormID == "q-2" && subs[3].Submitted &&
			subs[3].Values["q_0"] == "Canary"
	})
}

func TestTernNativeFooterFilterAndOnKey(t *testing.T) {
	host := terntest.NewHost(t)
	host.OpenReady(Frontend(), nil)

	ops := host.ApplyOps(
		fe.Op{
			Kind:   fe.Insert,
			Region: fe.RegionDock,
			ID:     "footer",
			Index:  0,
			Node: fe.Footer{
				Model: "claude-sonnet-4",
				ExtensionStatuses: []string{
					"opencode:agent=Build",
					"opencode:todos=[✓] Audit",
					"opencode:modified=a.go",
					"opencode:mcp=[github]",
					"opencode:theme=opencode",
					"custom:ready",
				},
			},
		},
	)

	// Bottom status strip filters internal opencode:* machine statuses, showing clean agent + non-internal statuses.
	var statusTexts []string
	for _, n := range terntest.NodesByKind(ops, tern.KindSeg) {
		if txt := terntest.StringProp(n, "text"); txt != "" {
			statusTexts = append(statusTexts, txt)
		}
	}
	joined := strings.Join(statusTexts, " | ")
	if strings.Contains(joined, "opencode:") {
		t.Fatalf("status strip leaked raw opencode:* machine state: %q", joined)
	}
	if !strings.Contains(joined, "Build") || !strings.Contains(joined, "custom:ready") {
		t.Fatalf("status strip = %q, want Build and custom:ready", joined)
	}
	// Raw footer still reaches SideRegion (todos, modified, mcp still render).
	if todos := terntest.NodeByID(ops, "layer.side.todos"); todos == nil || todos["k"] != tern.KindChecklist {
		t.Fatalf("sidebar should still receive raw opencode:todos, got %#v", todos)
	}

	// Shift+Tab toggles Build -> /plan; updating agent to Plan then toggles Plan -> /build.
	if !host.Session().HandleInput("\x1b[Z") {
		t.Fatal("expected Shift+Tab to be consumed by OnKey")
	}
	if sends := host.Sends(); len(sends) != 1 || sends[0] != "/plan" {
		t.Fatalf("Shift+Tab from Build sends = %v, want [/plan]", sends)
	}
	host.ApplyOps(fe.Op{
		Kind:   fe.Update,
		Region: fe.RegionDock,
		ID:     "footer",
		Index:  0,
		Node: fe.Footer{
			Model:             "claude-sonnet-4",
			ExtensionStatuses: []string{"opencode:agent=Plan"},
		},
	})
	if !host.Session().HandleInput("\x1b[Z") {
		t.Fatal("expected Shift+Tab to be consumed by OnKey")
	}
	if sends := host.Sends(); len(sends) != 2 || sends[1] != "/build" {
		t.Fatalf("Shift+Tab from Plan sends = %v, want [/plan /build]", sends)
	}

	// Ctrl+T while idle sends /thinking; while working it is not consumed.
	if !host.Session().HandleInput("\x14") {
		t.Fatal("expected Ctrl+T while idle to be consumed by OnKey")
	}
	if sends := host.Sends(); len(sends) != 3 || sends[2] != "/thinking" {
		t.Fatalf("Ctrl+T sends = %v, want [..., /thinking]", sends)
	}
	host.ApplyOps(fe.Op{
		Kind:   fe.Insert,
		Region: fe.RegionDock,
		ID:     "working",
		Index:  1,
		Node:   fe.Working{Message: "Working…"},
	})
	if host.Session().HandleInput("\x14") {
		t.Fatal("expected Ctrl+T while working to pass through")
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

func TestTernNativeOverlayDismissConfirmAndQueuedMessages(t *testing.T) {
	host := terntest.NewHost(t)
	host.OpenReady(Frontend(), nil)

	// DockHeaderContext.QueuedMessages renders the opencode.queued dock header card.
	queuedEls := opencodeDockHeaderNodes(ternfe.DockHeaderContext{QueuedMessages: ternfe.QueuedMessages{
		Steering:  []string{"prioritize tests"},
		FollowUps: []string{"summarize changes"},
	}})
	if len(queuedEls) != 1 {
		t.Fatalf("expected 1 opencode.queued dock header element, got %d", len(queuedEls))
	}
	if empty := opencodeDockHeaderNodes(ternfe.DockHeaderContext{}); len(empty) != 0 {
		t.Fatalf("expected no dock header elements without queued messages, got %d", len(empty))
	}

	// Capturing non-View overlay renders opencode.overlay with Confirm and Close buttons.
	ops := host.ApplyOps(fe.Op{
		Kind:   fe.Insert,
		Region: fe.RegionOverlay,
		ID:     "overlay.1",
		Index:  0,
		Node:   fe.Overlay{Lines: []string{"Review Plan", "Proceed with edits?"}},
	})
	ovNodes := terntest.NodesByRole(ops, "opencode.overlay")
	if len(ovNodes) != 1 {
		t.Fatalf("expected 1 opencode.overlay card, got %d in %#v", len(ovNodes), ops)
	}
	confirmNodes := terntest.NodesByRole(ops, "opencode.overlay.confirm")
	dismissNodes := terntest.NodesByRole(ops, "opencode.overlay.dismiss")
	if len(confirmNodes) != 1 || len(dismissNodes) != 1 {
		t.Fatalf("expected confirm and dismiss buttons, got confirm=%d dismiss=%d", len(confirmNodes), len(dismissNodes))
	}
	confirmID, _ := confirmNodes[0]["id"].(string)
	dismissID, _ := dismissNodes[0]["id"].(string)
	if confirmID == "" || dismissID == "" {
		t.Fatalf("empty button ids: confirm=%#v dismiss=%#v", confirmNodes[0], dismissNodes[0])
	}
	host.Event(`{"ev":"action","sf":"pig","id":"` + confirmID + `","act":"click"}`)
	host.Event(`{"ev":"action","sf":"pig","id":"` + dismissID + `","act":"click"}`)
	host.Sync()
	acts := host.Actions()
	if len(acts) < 2 || acts[0].Node != "overlay.1" || acts[0].Kind != fe.Choose || acts[1].Node != "overlay.1" || acts[1].Kind != fe.Dismiss {
		t.Fatalf("expected overlay.1 Choose + Dismiss actions for ids (%q, %q), got acts=%#v ignored=%#v", confirmID, dismissID, acts, host.IgnoredActions())
	}
}
