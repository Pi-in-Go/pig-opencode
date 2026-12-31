package frontend

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"

	ternfe "github.com/MichaelKinsy/pigpen/piglets/pig-tern/frontend"
	fe "github.com/Pi-in-Go/PiG/extensions/sdk/frontend"
	"github.com/stencil-hq/tern/sdk/go/tern"
	"github.com/stencil-hq/tern/sdk/go/tern/ui"
)

const (
	opencodeBrandName = "pig-opencode"
)

// opencodeNativeFrontend wraps ternfe.FrontendWith so that:
//   - PIG_OPENCODE_STOCK_TUI=1 declines both native and ANSI (falling back to PiG's stock TUI).
//   - A nil Getenv on fe.Env (used by some unit tests) declines cleanly.
type opencodeNativeFrontend struct {
	inner fe.Frontend
}

// opencodeNativeState holds interactive UI state shared across native Tern
// form card callbacks (multi-stage permission reject flow and question answers).
type opencodeNativeState struct {
	mu sync.Mutex

	lastAgent   string                    // latest agent seen in Footer.ExtensionStatuses ("Build", "Plan", ...)
	permStage   map[string]string         // formID -> "permission" | "reject"
	permReason  map[string]string         // formID -> reject feedback text
	questionAns map[string]map[string]any // formID -> fieldID -> answer
}

func newOpencodeNativeState() *opencodeNativeState {
	return &opencodeNativeState{
		lastAgent:   "Build",
		permStage:   map[string]string{},
		permReason:  map[string]string{},
		questionAns: map[string]map[string]any{},
	}
}
func newOpencodeNativeFrontend() fe.Frontend {
	st := newOpencodeNativeState()
	return opencodeNativeFrontend{
		inner: ternfe.FrontendWith(ternfe.Options{
			Brand: &ternfe.Brand{
				Name:    opencodeBrandName,
				Version: appDisplayVersion,
				Welcome: opencodeWelcomeNode,
			},
			ToolMapper:  opencodeToolMapper,
			ToolGrouper: opencodeToolGrouper(),
			SideRegion: &ternfe.SideRegion{
				Side:    ui.SideRight,
				Variant: ui.OverlayEdge,
				Size:    ui.SizeSM,
				Role:    "opencode.sidebar",
				Head:    ui.T(opencodeBrandName),
				Nodes:   opencodeSideRegionNodes,
			},
			FormCardRenderer: &ternfe.FormCardRenderer{
				Build:    st.buildFormCard,
				OnAction: st.onFormCardAction,
				OnChange: st.onFormCardChange,
				OnEdit:   st.onFormCardEdit,
			},
			DockHeader: &ternfe.DockHeader{
				Nodes: opencodeDockHeaderNodes,
			},
			OverlayMapper:       opencodeOverlayMapper,
			ToastMapper:         opencodeToastMapper,
			AssistantTurnFooter: opencodeAssistantTurnFooter,
			WorkingRenderer:     opencodeWorkingRenderer,
			FooterFilter:        st.filterFooter,
			OnKey:               st.onKey,
			StructuredTranscript: fe.StructuredTranscriptOptions{
				Toasts:         true,
				AssistantTurns: true,
				FormCards:      true,
			},
		}),
	}
}
func (f opencodeNativeFrontend) Open(env fe.Env) (fe.Session, error) {
	if env.Getenv == nil {
		return nil, nil
	}
	if env.Getenv("PIG_OPENCODE_STOCK_TUI") == "1" {
		return nil, nil
	}
	return f.inner.Open(env)
}

// opencodeWelcomeNode builds pig-opencode's native Tern welcome card replacing
// PiG's startup header lines.
func opencodeWelcomeNode(ctx ternfe.WelcomeContext) (tern.WireNode, bool) {
	name := strings.TrimSpace(ctx.Name)
	if name == "" {
		name = opencodeBrandName
	}
	head := name
	if v := strings.TrimSpace(ctx.Version); v != "" {
		head += " v" + strings.TrimPrefix(v, "v")
	}
	children := []tern.WireNode{
		{
			ID: ctx.ID + ".sub",
			K:  tern.KindText,
			P: map[string]any{
				"spans": []any{
					map[string]any{"t": "PiG", "s": "accent"},
					map[string]any{"t": " · ", "s": "dim"},
					map[string]any{"t": "Build / Plan / Explore", "s": "muted"},
					map[string]any{"t": " · ", "s": "dim"},
					map[string]any{"t": "shift+tab", "s": "mono"},
					map[string]any{"t": " switch agent · ", "s": "dim"},
					map[string]any{"t": "ctrl+t", "s": "mono"},
					map[string]any{"t": " thinking · ", "s": "dim"},
					map[string]any{"t": "/themes", "s": "mono"},
					map[string]any{"t": " 47 themes", "s": "dim"},
				},
			},
		},
	}
	return tern.WireNode{
		ID: ctx.ID,
		K:  tern.KindCard,
		P: map[string]any{
			"role": "opencode.welcome",
			"head": head,
		},
		C: children,
	}, true
}

// opencodeToolMapper maps OpenCode's 12 wire tools (plus legacy aliases bash,
// task, apply_patch, list, todowrite) to native TSP kinds and OpenCode's
// upstream titles, targets, diffs, checklists, and agent rows.
func opencodeToolMapper(id string, tool fe.ToolCard) (ternfe.ToolPresentation, bool) {
	name := strings.ToLower(strings.TrimSpace(tool.Name))
	argStr := func(keys ...string) string {
		if tool.Arguments == nil {
			return ""
		}
		for _, k := range keys {
			if v, ok := tool.Arguments[k]; ok {
				if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
					return sanitizeSingleRow(strings.TrimSpace(s))
				}
			}
		}
		return ""
	}
	argInt := func(keys ...string) (int, bool) {
		if tool.Arguments == nil {
			return 0, false
		}
		for _, k := range keys {
			if v, ok := tool.Arguments[k]; ok {
				if n, ok := toInt(v); ok {
					return n, true
				}
			}
		}
		return 0, false
	}

	switch name {
	case "read":
		p := argStr("filePath", "path", "file_path")
		if p == "" {
			p = sanitizeSingleRow(strings.TrimSpace(strings.TrimPrefix(tool.Header, "read ")))
		}
		var meta []any
		off, hasOff := argInt("offset")
		lim, hasLim := argInt("limit")
		if hasOff || hasLim {
			start := off
			if start <= 0 {
				start = 1
			}
			if hasLim && lim > 0 {
				meta = append(meta, fmt.Sprintf("L%d-%d", start, start+lim-1))
			} else {
				meta = append(meta, fmt.Sprintf("L%d+", start))
			}
		}
		var body []tern.WireNode
		if strings.TrimSpace(tool.Output) != "" {
			lang := langFromFilePath(p)
			if lang == "" {
				lang = "text"
			}
			body = append(body, tern.WireNode{
				ID: id + ".out",
				K:  tern.KindCode,
				P: map[string]any{
					"text": tool.Output,
					"lang": lang,
				},
			})
		}
		return ternfe.ToolPresentation{
			Kind:       tern.KindTool,
			Role:       "opencode.tool.read",
			Title:      "Read",
			Target:     p,
			TargetKind: "path",
			Meta:       meta,
			Body:       body,
		}, true

	case "glob", "list":
		pat := argStr("pattern", "path")
		dir := argStr("path")
		target := pat
		targetKind := "pattern"
		title := "Glob"
		if name == "list" {
			title = "List"
			targetKind = "path"
			if dir != "" {
				target = dir
			}
		}
		var meta []any
		if name == "glob" && dir != "" && dir != pat {
			meta = append(meta, "in "+dir)
		}
		if tool.Status == fe.ToolDone {
			if cnt, ok := argInt("count"); ok {
				meta = append(meta, pluralCount(cnt, "match", "matches"))
			} else if cnt := countMatchesFromOutput(tool.Output); cnt > 0 {
				meta = append(meta, pluralCount(cnt, "match", "matches"))
			}
		}
		var body []tern.WireNode
		if strings.TrimSpace(tool.Output) != "" {
			body = append(body, tern.WireNode{
				ID: id + ".out",
				K:  tern.KindCode,
				P: map[string]any{
					"text": tool.Output,
					"lang": "text",
				},
			})
		}
		return ternfe.ToolPresentation{
			Kind:       tern.KindTool,
			Role:       "opencode.tool." + name,
			Title:      title,
			Target:     target,
			TargetKind: targetKind,
			Meta:       meta,
			Body:       body,
		}, true

	case "grep":
		pat := argStr("pattern")
		dir := argStr("path")
		var meta []any
		if dir != "" {
			meta = append(meta, "in "+dir)
		}
		if tool.Status == fe.ToolDone {
			if cnt, ok := argInt("matches", "count"); ok {
				meta = append(meta, pluralCount(cnt, "match", "matches"))
			} else if cnt := countMatchesFromOutput(tool.Output); cnt > 0 {
				meta = append(meta, pluralCount(cnt, "match", "matches"))
			}
		}
		var body []tern.WireNode
		if strings.TrimSpace(tool.Output) != "" {
			body = append(body, tern.WireNode{
				ID: id + ".out",
				K:  tern.KindCode,
				P: map[string]any{
					"text": tool.Output,
					"lang": "text",
				},
			})
		}
		return ternfe.ToolPresentation{
			Kind:       tern.KindTool,
			Role:       "opencode.tool.grep",
			Title:      "Grep",
			Target:     pat,
			TargetKind: "pattern",
			Meta:       meta,
			Body:       body,
		}, true

	case "edit":
		p := argStr("filePath", "path", "file_path")
		if p == "" && tool.Diff != nil {
			p = sanitizeSingleRow(tool.Diff.Path)
		}
		diffText := ""
		if tool.Diff != nil && strings.TrimSpace(tool.Diff.Text) != "" {
			diffText = tool.Diff.Text
		} else if strings.Contains(tool.Output, "@@") {
			diffText = tool.Output
		}
		pres := ternfe.ToolPresentation{
			Kind:       tern.KindTool,
			Role:       "opencode.tool.edit",
			Title:      "Edit",
			Target:     p,
			TargetKind: "path",
		}
		if diffText != "" {
			add, rem := countUnifiedDiffLines(diffText)
			if add > 0 || rem > 0 {
				pres.Meta = []any{fmt.Sprintf("+%d -%d", add, rem)}
			}
			diffPath := p
			if tool.Diff != nil && tool.Diff.Path != "" {
				diffPath = tool.Diff.Path
			}
			pres.Body = []tern.WireNode{
				{
					ID: id + ".diff",
					K:  tern.KindDiff,
					P: map[string]any{
						"text": diffText,
						"path": diffPath,
					},
				},
			}
		} else if strings.TrimSpace(tool.Output) != "" {
			pres.Body = []tern.WireNode{
				{
					ID: id + ".out",
					K:  tern.KindCode,
					P: map[string]any{
						"text": tool.Output,
						"lang": "text",
					},
				},
			}
		}
		return pres, true

	case "write":
		p := argStr("filePath", "path", "file_path")
		if p == "" && tool.Diff != nil {
			p = sanitizeSingleRow(tool.Diff.Path)
		}
		title := "Wrote"
		if tool.Status == fe.ToolRunning || tool.Status == fe.ToolPending {
			title = "Write"
		}
		pres := ternfe.ToolPresentation{
			Kind:       tern.KindTool,
			Role:       "opencode.tool.write",
			Title:      title,
			Target:     p,
			TargetKind: "path",
		}
		if tool.Diff != nil && strings.TrimSpace(tool.Diff.Text) != "" {
			add, rem := countUnifiedDiffLines(tool.Diff.Text)
			if add > 0 || rem > 0 {
				pres.Meta = []any{fmt.Sprintf("+%d -%d", add, rem)}
			}
			diffPath := p
			if tool.Diff.Path != "" {
				diffPath = tool.Diff.Path
			}
			pres.Body = []tern.WireNode{
				{
					ID: id + ".diff",
					K:  tern.KindDiff,
					P: map[string]any{
						"text": tool.Diff.Text,
						"path": diffPath,
					},
				},
			}
		} else if content := argStr("content"); content != "" {
			lang := langFromFilePath(p)
			if lang == "" {
				lang = "text"
			}
			pres.Body = []tern.WireNode{
				{
					ID: id + ".code",
					K:  tern.KindCode,
					P: map[string]any{
						"text": content,
						"lang": lang,
					},
				},
			}
		} else if strings.TrimSpace(tool.Output) != "" {
			pres.Body = []tern.WireNode{
				{
					ID: id + ".out",
					K:  tern.KindCode,
					P: map[string]any{
						"text": tool.Output,
						"lang": "text",
					},
				},
			}
		}
		return pres, true

	case "patch", "apply_patch":
		diffText := ""
		if tool.Diff != nil && strings.TrimSpace(tool.Diff.Text) != "" {
			diffText = tool.Diff.Text
		} else if pt := argStr("patchText", "patch"); pt != "" {
			diffText = pt
		} else if strings.TrimSpace(tool.Output) != "" {
			diffText = tool.Output
		}
		files := splitMultiFilePatch(diffText)
		pres := ternfe.ToolPresentation{
			Kind:       tern.KindTool,
			Role:       "opencode.tool.patch",
			Title:      "Patch",
			TargetKind: "path",
		}
		if len(files) == 1 {
			pres.Target = files[0].path
		} else if len(files) > 1 {
			pres.Target = fmt.Sprintf("%d files", len(files))
			pres.TargetKind = "text"
		}
		var totalAdd, totalDel int
		for i, pf := range files {
			totalAdd += pf.additions
			totalDel += pf.deletions
			if strings.TrimSpace(pf.patch) != "" {
				pres.Body = append(pres.Body, tern.WireNode{
					ID: fmt.Sprintf("%s.diff.%d", id, i),
					K:  tern.KindDiff,
					P: map[string]any{
						"text": pf.patch,
						"path": pf.path,
					},
				})
			}
		}
		if totalAdd > 0 || totalDel > 0 {
			pres.Meta = []any{fmt.Sprintf("+%d -%d", totalAdd, totalDel)}
		} else if len(pres.Body) == 0 && strings.TrimSpace(diffText) != "" {
			pres.Body = []tern.WireNode{
				{
					ID: id + ".diff",
					K:  tern.KindDiff,
					P: map[string]any{
						"text": diffText,
					},
				},
			}
		}
		return pres, true

	case "shell", "bash":
		cmd := argStr("command")
		if cmd == "" {
			cmd = sanitizeSingleRow(strings.TrimSpace(strings.TrimPrefix(tool.Header, "$ ")))
		}
		workdir := argStr("workdir", "cwd")
		var meta []any
		if workdir != "" && workdir != "." {
			meta = append(meta, workdir)
		}
		var badges []any
		if tool.Arguments != nil {
			if bgFlag, ok := tool.Arguments["background"].(bool); ok && bgFlag {
				badges = append(badges, map[string]any{"text": "background", "tone": "info"})
			}
		}
		if tool.Status == fe.ToolError {
			badges = append(badges, map[string]any{"text": "error", "tone": "error"})
		} else if tool.Status == fe.ToolCancelled {
			badges = append(badges, map[string]any{"text": "cancelled", "tone": "warning"})
		} else if tool.Status == fe.ToolRunning || tool.Status == fe.ToolPending {
			badges = append(badges, map[string]any{"text": "running", "tone": "info"})
		} else if tool.Status == fe.ToolDone {
			badges = append(badges, map[string]any{"text": "done", "tone": "success"})
		}
		var body []tern.WireNode
		if strings.TrimSpace(tool.Output) != "" {
			body = append(body, tern.WireNode{
				ID: id + ".out",
				K:  tern.KindCode,
				P: map[string]any{
					"text": tool.Output,
					"lang": "text",
				},
			})
		}
		return ternfe.ToolPresentation{
			Kind:       tern.KindTool,
			Role:       "opencode.tool.shell",
			Title:      "Shell",
			Target:     cmd,
			TargetKind: "command",
			Badges:     badges,
			Meta:       meta,
			Body:       body,
		}, true

	case "execute":
		nested := extractExecuteNestedCalls(tool)
		var meta []any
		if len(nested) > 0 {
			meta = append(meta, pluralCount(len(nested), "call", "calls"))
		}
		var body []tern.WireNode
		if len(nested) > 0 {
			var lines []string
			for _, nc := range nested {
				pfx := "› "
				if nc.status == "error" {
					pfx = "✗ "
				}
				lines = append(lines, pfx+nc.summary)
			}
			body = append(body, tern.WireNode{
				ID: id + ".calls",
				K:  tern.KindCode,
				P: map[string]any{
					"text": strings.Join(lines, "\n"),
					"lang": "text",
				},
			})
		}
		if strings.TrimSpace(tool.Output) != "" {
			body = append(body, tern.WireNode{
				ID: id + ".out",
				K:  tern.KindCode,
				P: map[string]any{
					"text": tool.Output,
					"lang": "text",
				},
			})
		}
		return ternfe.ToolPresentation{
			Kind:       tern.KindTool,
			Role:       "opencode.tool.execute",
			Title:      "Execute",
			Target:     argStr("description"),
			TargetKind: "text",
			Meta:       meta,
			Body:       body,
		}, true

	case "subagent", "task":
		agentType := argStr("agent", "subagent_type", "type")
		if agentType == "" {
			agentType = "General"
		} else {
			agentType = strings.ToUpper(agentType[:1]) + agentType[1:]
		}
		desc := argStr("description", "prompt")
		if desc == "" {
			desc = "Subagent"
		}
		displayName := agentType + " Subagent"
		if argStr("sessionID", "sessionId") != "" {
			displayName = "Continue subagent"
		}
		agentStatus := "running"
		switch tool.Status {
		case fe.ToolPending:
			agentStatus = "pending"
		case fe.ToolDone:
			agentStatus = "done"
		case fe.ToolError:
			agentStatus = "error"
		case fe.ToolCancelled:
			agentStatus = "aborted"
		}
		props := map[string]any{
			"name":        displayName,
			"agent":       agentType,
			"task":        desc,
			"status":      agentStatus,
			"collapsible": true,
			"collapsed":   !tool.Expanded,
		}
		if model := argStr("model"); model != "" {
			props["model"] = model
		}
		if tool.Elapsed > 0 {
			props["stats"] = map[string]any{"took": float64(tool.Elapsed.Milliseconds())}
		}
		var body []tern.WireNode
		if strings.TrimSpace(tool.Output) != "" {
			body = append(body, tern.WireNode{
				ID: id + ".out",
				K:  tern.KindMd,
				P: map[string]any{
					"text": tool.Output,
				},
			})
		}
		return ternfe.ToolPresentation{
			Kind:  tern.KindAgent,
			Role:  "opencode.tool.subagent",
			Props: props,
			Body:  body,
		}, true

	case "question":
		cnt := 1
		if tool.Arguments != nil {
			if qs, ok := tool.Arguments["questions"].([]any); ok && len(qs) > 0 {
				cnt = len(qs)
			}
		}
		var body []tern.WireNode
		if strings.TrimSpace(tool.Output) != "" {
			body = append(body, tern.WireNode{
				ID: id + ".qa",
				K:  tern.KindMd,
				P: map[string]any{
					"text": tool.Output,
				},
			})
		}
		return ternfe.ToolPresentation{
			Kind:       tern.KindTool,
			Role:       "opencode.tool.question",
			Title:      "Questions",
			Target:     pluralCount(cnt, "question", "questions"),
			TargetKind: "text",
			Body:       body,
		}, true

	case "skill":
		sn := argStr("id", "name", "skill")
		return ternfe.ToolPresentation{
			Kind:       tern.KindTool,
			Role:       "opencode.tool.skill",
			Title:      "Skill",
			Target:     sn,
			TargetKind: "text",
		}, true

	case "webfetch":
		u := argStr("url")
		var body []tern.WireNode
		if strings.TrimSpace(tool.Output) != "" {
			body = append(body, tern.WireNode{
				ID: id + ".out",
				K:  tern.KindMd,
				P: map[string]any{
					"text": tool.Output,
				},
			})
		}
		return ternfe.ToolPresentation{
			Kind:       tern.KindTool,
			Role:       "opencode.tool.webfetch",
			Title:      "WebFetch",
			Target:     u,
			TargetKind: "query",
			Body:       body,
		}, true

	case "websearch":
		q := argStr("query", "q")
		prov := argStr("provider")
		title := "Web Search"
		if prov != "" {
			if strings.EqualFold(prov, "opencode") {
				title = "Web Search via OpenCode"
			} else {
				title = "Web Search via " + strings.ToUpper(prov[:1]) + prov[1:]
			}
		}
		var body []tern.WireNode
		if strings.TrimSpace(tool.Output) != "" {
			body = append(body, tern.WireNode{
				ID: id + ".out",
				K:  tern.KindMd,
				P: map[string]any{
					"text": tool.Output,
				},
			})
		}
		return ternfe.ToolPresentation{
			Kind:       tern.KindTool,
			Role:       "opencode.tool.websearch",
			Title:      title,
			Target:     q,
			TargetKind: "query",
			Body:       body,
		}, true

	case "todowrite":
		items := parseTodoItemsFromTool(tool)
		if len(items) > 0 {
			return ternfe.ToolPresentation{
				Kind: tern.KindChecklist,
				Role: "opencode.tool.todowrite",
				Props: map[string]any{
					"mode": "full",
					"phases": []any{
						map[string]any{
							"id":    "todos",
							"title": "Todos",
							"items": items,
						},
					},
				},
			}, true
		}
		return ternfe.ToolPresentation{
			Kind:       tern.KindTool,
			Role:       "opencode.tool.todowrite",
			Title:      "Todos",
			Target:     "Cleared todos",
			TargetKind: "text",
		}, true

	default:
		return ternfe.ToolPresentation{}, false
	}
}

// opencodeToolGrouper folds consecutive read/glob/grep/list/webfetch/websearch
// calls into an OpenCode ExplorationGroup summary node, mirroring upstream
// packages/tui/src/routes/session/grouping/session.ts.
func opencodeToolGrouper() *ternfe.ToolGrouper {
	return &ternfe.ToolGrouper{
		Match: func(tool fe.ToolCard) (string, bool) {
			if tool.Expanded || tool.Status == fe.ToolError {
				return "", false
			}
			switch strings.ToLower(strings.TrimSpace(tool.Name)) {
			case "read", "glob", "grep", "list", "webfetch", "websearch":
				return "exploration", true
			default:
				return "", false
			}
		},
		MinRun: 2,
		Build: func(leaderID, _ string, entries []ternfe.ToolGroupEntry) (tern.WireNode, bool) {
			var reads, searches, fetches int
			completed := true
			var body []tern.WireNode
			for i, e := range entries {
				if e.Tool.Status == fe.ToolRunning || e.Tool.Status == fe.ToolPending {
					completed = false
				}
				lname := strings.ToLower(strings.TrimSpace(e.Tool.Name))
				switch lname {
				case "read":
					reads++
				case "glob", "grep", "list", "websearch":
					searches++
				case "webfetch":
					fetches++
				}
				if pres, ok := opencodeToolMapper(fmt.Sprintf("%s.m%d", leaderID, i), e.Tool); ok {
					title, _ := pres.Title.(string)
					target, _ := pres.Target.(string)
					line := strings.TrimSpace(title + " " + target)
					if line != "" {
						body = append(body, tern.WireNode{
							ID: fmt.Sprintf("%s.m%d", leaderID, i),
							K:  tern.KindText,
							P: map[string]any{
								"spans": []any{
									map[string]any{"t": title, "s": "muted"},
									map[string]any{"t": " " + target, "s": "mono"},
								},
							},
						})
					}
				}
			}
			var parts []string
			if reads > 0 {
				parts = append(parts, pluralCount(reads, "read", "reads"))
			}
			if searches > 0 {
				parts = append(parts, pluralCount(searches, "search", "searches"))
			}
			if fetches > 0 {
				parts = append(parts, pluralCount(fetches, "fetch", "fetches"))
			}
			if len(parts) == 0 {
				return tern.WireNode{}, false
			}
			title := "Explored"
			status := string(fe.ToolDone)
			badge := map[string]any{"text": "done", "tone": "success"}
			if !completed {
				title = "Exploring"
				status = string(fe.ToolRunning)
				badge = map[string]any{"text": "running", "tone": "info"}
			}
			return tern.WireNode{
				ID: leaderID,
				K:  tern.KindTool,
				P: map[string]any{
					"role":        "opencode.group.exploration",
					"name":        "read",
					"title":       title,
					"target":      strings.Join(parts, ", "),
					"targetKind":  "text",
					"status":      status,
					"badges":      []any{badge},
					"collapsible": true,
					"collapsed":   true,
				},
				C: body,
			}, true
		},
	}
}

// opencodeSideRegionNodes builds pig-opencode's right-hand session sidebar for
// Tern's layer region when the pane is wide enough (>= 120 cols) and footer
// telemetry is available.
func opencodeSideRegionNodes(ctx ternfe.SideRegionContext) []tern.Element {
	if !ctx.HasFooter || ctx.Cols < 120 {
		return nil
	}
	f := ctx.Footer
	st := parseOpencodeStatusesFromFooter(f)

	title := strings.TrimSpace(f.SessionName)
	if title == "" {
		title = "New Session"
	}

	var pairs []ui.Pair
	pairs = append(pairs, ui.Pair{K: ui.T("Session"), V: ui.Spans(ui.Span{T: title, S: "accent"})})
	pairs = append(pairs, ui.Pair{K: ui.T("Agent"), V: ui.Spans(ui.Span{T: st.agent, S: "accent"})})
	model := f.Model
	if f.Routed.Model != "" {
		model = f.Routed.Model
	}
	if model != "" {
		pairs = append(pairs, ui.Pair{K: ui.T("Model"), V: ui.T(model)})
	}
	if st.goal != "" {
		pairs = append(pairs, ui.Pair{K: ui.T("Goal"), V: ui.T(sanitizeSingleRow(st.goal))})
	}
	if cwd := strings.TrimSpace(f.Cwd); cwd != "" {
		loc := abbreviateHomePath(cwd)
		if br := strings.TrimSpace(f.GitBranch); br != "" {
			loc += ":" + br
		}
		pairs = append(pairs, ui.Pair{K: ui.T("Workspace"), V: ui.Spans(ui.Span{T: loc, S: "mono"})})
	}
	if ctx.Working {
		pairs = append(pairs, ui.Pair{K: ui.T("Status"), V: ui.Spans(ui.Span{T: "working", S: "warning"})})
	}

	els := []tern.Element{
		ui.KV{
			Common: ui.Common{Key: "session", Role: "opencode.sidebar.session"},
			Items:  pairs,
		},
	}

	// Context meter + usage stats.
	if !f.ContextUsage.Unknown {
		pct := f.ContextUsage.Percent
		frac := math.Max(0, math.Min(1, pct/100.0))
		val := frac
		warnAt, badAt := 0.70, 0.90
		els = append(els, ui.Meter{
			Common:     ui.Common{Key: "context", Role: "opencode.sidebar.context"},
			Value:      &val,
			Style:      ui.MeterBlocks,
			Steps:      10,
			Thresholds: &ui.Thresholds{Warn: &warnAt, Bad: &badAt},
			Label:      ui.T(fmt.Sprintf("Context %.0f%%", pct)),
			Total:      ui.T(fmt.Sprintf("%s tokens", formatTokens(f.ContextUsage.Tokens))),
		})
	}

	var stats []ui.Stat
	if f.ContextUsage.Tokens > 0 {
		stats = append(stats, ui.Stat{
			Label: ui.T("Tokens"),
			Value: ui.T(formatTokens(f.ContextUsage.Tokens)),
		})
	}
	if f.UsageTotals.Cost > 0 || !f.UsingSubscription {
		stats = append(stats, ui.Stat{
			Label: ui.T("Spent"),
			Value: ui.T(fmt.Sprintf("$%.2f", f.UsageTotals.Cost)),
		})
	}
	if len(stats) > 0 {
		els = append(els, ui.Stats{
			Common: ui.Common{Key: "usage", Role: "opencode.sidebar.usage"},
			Items:  stats,
		})
	}

	// Todos checklist.
	if len(st.todos) > 0 {
		todos := make([]ui.Todo, 0, len(st.todos))
		for i, td := range st.todos {
			clean := strings.TrimSpace(sanitizeSingleRow(td))
			status := ui.TodoPending
			switch {
			case strings.HasPrefix(clean, "[✓]"), strings.HasPrefix(clean, "[x]"), strings.HasPrefix(clean, "✓"):
				status = ui.TodoDone
				clean = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(clean, "[✓]"), "[x]"), "✓"))
			case strings.HasPrefix(clean, "[•]"), strings.HasPrefix(clean, "◐"):
				status = ui.TodoActive
				clean = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(clean, "[•]"), "◐"))
			case strings.HasPrefix(clean, "[ ]"):
				clean = strings.TrimSpace(strings.TrimPrefix(clean, "[ ]"))
			}
			todos = append(todos, ui.Todo{
				ID:     fmt.Sprintf("todo-%d", i),
				Text:   ui.T(clean),
				Status: status,
			})
		}
		els = append(els, ui.Checklist{
			Common: ui.Common{Key: "todos", Role: "opencode.sidebar.todos"},
			Mode:   ui.ChecklistFull,
			Phases: []ui.Phase{{
				ID:    "todos",
				Title: ui.T("Todo"),
				Items: todos,
			}},
		})
	}

	// Modified Files.
	if len(st.modified) > 0 {
		modPairs := make([]ui.Pair, 0, len(st.modified))
		for i, mf := range st.modified {
			modPairs = append(modPairs, ui.Pair{
				K: ui.T(strconv.Itoa(i + 1)),
				V: ui.Spans(ui.Span{T: sanitizeSingleRow(mf), S: "mono"}),
			})
		}
		els = append(els, ui.KV{
			Common: ui.Common{Key: "modified", Role: "opencode.sidebar.modified"},
			Items:  modPairs,
		})
	}

	// MCP servers.
	if st.mcp != "" {
		els = append(els, ui.KV{
			Common: ui.Common{Key: "mcp", Role: "opencode.sidebar.mcp"},
			Items:  []ui.Pair{{K: ui.T("MCP"), V: ui.T(sanitizeSingleRow(st.mcp))}},
		})
	}

	return els
}

// opencodeDockHeaderNodes renders OpenCode's queued-prompts summary above the
// Tern input dock whenever pig-tern reports pending steering or follow-up
// messages via DockHeaderContext.QueuedMessages.
func opencodeDockHeaderNodes(ctx ternfe.DockHeaderContext) []tern.Element {
	total := len(ctx.QueuedMessages.Steering) + len(ctx.QueuedMessages.FollowUps)
	if total == 0 {
		return nil
	}
	var items []ui.Pair
	for _, msg := range ctx.QueuedMessages.Steering {
		if t := sanitizeSingleRow(strings.TrimSpace(msg)); t != "" {
			items = append(items, ui.Pair{K: ui.Spans(ui.Span{T: "Steer", S: "warning"}), V: ui.T(t)})
		}
	}
	for _, msg := range ctx.QueuedMessages.FollowUps {
		if t := sanitizeSingleRow(strings.TrimSpace(msg)); t != "" {
			items = append(items, ui.Pair{K: ui.Spans(ui.Span{T: "Queued", S: "accent"}), V: ui.T(t)})
		}
	}
	if len(items) == 0 {
		return nil
	}
	return []tern.Element{
		ui.Card{
			Common: ui.Common{Key: "queued", Role: "opencode.queued", Tone: ui.ToneInfo},
			Head:   ui.T(fmt.Sprintf("Queued (%d)", len(items))),
			Children: []tern.Element{
				ui.KV{Common: ui.Common{Key: "items"}, Items: items},
			},
		},
	}
}

// opencodeOverlayMapper wraps capturing non-View overlays in a native Tern card
// with real Confirm (Enter) and Close (Escape) buttons backed by
// OverlayContext.Confirm and OverlayContext.Dismiss.
func opencodeOverlayMapper(ctx ternfe.OverlayContext) (tern.Element, bool) {
	if ctx.Overlay.NonCapturing || len(ctx.Overlay.Lines) == 0 {
		return nil, false
	}
	var bodyLines []string
	title := opencodeBrandName
	for _, raw := range ctx.Overlay.Lines {
		clean := strings.TrimSpace(stripANSI(raw))
		if clean == "" {
			continue
		}
		if title == opencodeBrandName && len(bodyLines) == 0 {
			title = clean
			continue
		}
		bodyLines = append(bodyLines, clean)
	}
	if len(bodyLines) == 0 && title == opencodeBrandName {
		return nil, false
	}
	var actions []tern.Element
	if ctx.Confirm != nil {
		confirm := ctx.Confirm
		actions = append(actions, ui.Button{
			Common: ui.Common{
				Key:     "confirm",
				Role:    "opencode.overlay.confirm",
				Tone:    ui.ToneAccent,
				OnClick: func(*tern.Action) { confirm() },
			},
			Text: "Confirm",
		})
	}
	if ctx.Dismiss != nil {
		dismiss := ctx.Dismiss
		actions = append(actions, ui.Button{
			Common: ui.Common{
				Key:     "dismiss",
				Role:    "opencode.overlay.dismiss",
				OnClick: func(*tern.Action) { dismiss() },
			},
			Text: "Close",
		})
	}
	var kids []tern.Element
	if len(bodyLines) > 0 {
		kids = append(kids, ui.Text{
			Common: ui.Common{Key: "body"},
			Text:   strings.Join(bodyLines, "\n"),
		})
	}
	if len(actions) > 0 {
		kids = append(kids, ui.Row{
			Common:   ui.Common{Key: "actions"},
			Gap:      ui.GapSM,
			Children: actions,
		})
	}
	return ui.Card{
		Common:   ui.Common{Key: ctx.ID, Role: "opencode.overlay"},
		Head:     ui.T(title),
		Children: kids,
	}, true
}

// opencodeWorkingRenderer draws OpenCode's working row with spinner, elapsed
// timer, and interruptible Stop button wired to Env.Interrupt.
func opencodeWorkingRenderer(ctx ternfe.WorkingContext) (tern.Element, bool) {
	msg := strings.TrimSpace(ctx.Working.Message)
	if msg == "" {
		msg = "Working…"
	}
	children := []tern.Element{
		ui.Spinner{
			Common: ui.Common{Key: "spin", Role: "opencode.working.spinner"},
			Style:  ui.SpinnerBraille,
			Label:  ui.T(msg),
		},
	}
	if !ctx.StartedAt.IsZero() {
		children = append(children, ui.Elapsed{
			Common: ui.Common{Key: "elapsed", Role: "opencode.working.elapsed"},
			Format: ui.ElapsedShort,
		})
	}
	if ctx.Interrupt != nil {
		interrupt := ctx.Interrupt
		children = append(children, ui.Button{
			Common: ui.Common{
				Key:     "stop",
				Role:    "opencode.working.stop",
				Tone:    ui.ToneError,
				OnClick: func(*tern.Action) { interrupt() },
			},
			Text: "Stop",
		})
	}
	return ui.Row{
		Common:   ui.Common{Key: ctx.ID, Role: "opencode.working"},
		Children: children,
	}, true
}

// opencodeToastMapper renders PiG compaction notices as OpenCode's horizontal
// rule divider instead of a plain toast.
func opencodeToastMapper(id string, toast fe.Toast) (tern.WireNode, bool) {
	isCompaction, queued, running := isCompactionToast(toast)
	if !isCompaction {
		return tern.WireNode{}, false
	}
	label := "Compaction"
	tone := string(ui.ToneMuted)
	switch {
	case queued:
		label = "Compaction queued"
		tone = string(ui.ToneWarning)
	case running:
		label = "Compacting context…"
		tone = string(ui.ToneInfo)
	}
	return tern.WireNode{
		ID: id,
		K:  tern.KindRule,
		P: map[string]any{
			"role":    "opencode.compaction",
			"variant": string(ui.RuleLine),
			"label":   label,
			"tone":    tone,
		},
	}, true
}

// opencodeAssistantTurnFooter renders OpenCode's agent-coloured per-turn footer
// (`agent · model · duration · tok/s`) on settled AssistantTurns.
func opencodeAssistantTurnFooter(ctx ternfe.AssistantTurnContext) (tern.WireNode, bool) {
	if ctx.Turn.Streaming {
		return tern.WireNode{}, false
	}
	agent := "Build"
	if ctx.HasFooter {
		st := parseOpencodeStatusesFromFooter(ctx.Footer)
		if st.agent != "" {
			agent = st.agent
		}
	}
	interrupted := false
	for _, errLine := range ctx.Turn.TerminalError {
		low := strings.ToLower(strings.TrimSpace(stripANSI(errLine)))
		if strings.Contains(low, "interrupted") || strings.Contains(low, "aborted") {
			interrupted = true
			break
		}
	}
	agentStyle := "accent"
	switch strings.ToLower(agent) {
	case "plan":
		agentStyle = "info"
	case "shell":
		agentStyle = "warning"
	}
	if len(ctx.Turn.TerminalError) > 0 && !interrupted {
		agentStyle = "muted"
	}

	spans := []any{map[string]any{"t": agent, "s": agentStyle}}
	if ctx.HasFooter && strings.TrimSpace(ctx.Footer.Model) != "" {
		spans = append(spans,
			map[string]any{"t": " · ", "s": "dim"},
			map[string]any{"t": strings.TrimSpace(ctx.Footer.Model), "s": "muted"},
		)
	}
	if ctx.Turn.TurnUsage != nil && ctx.Turn.TurnUsage.Duration > 0 {
		spans = append(spans,
			map[string]any{"t": " · ", "s": "dim"},
			map[string]any{"t": formatDurationShort(ctx.Turn.TurnUsage.Duration), "s": "muted"},
		)
		if ctx.Turn.TurnUsage.Output > 0 && ctx.Turn.TurnUsage.Duration.Seconds() > 0 {
			tps := float64(ctx.Turn.TurnUsage.Output) / ctx.Turn.TurnUsage.Duration.Seconds()
			spans = append(spans,
				map[string]any{"t": " · ", "s": "dim"},
				map[string]any{"t": fmt.Sprintf("%.1f tok/s", tps), "s": "muted"},
			)
		}
	}
	if interrupted {
		spans = append(spans,
			map[string]any{"t": " · ", "s": "dim"},
			map[string]any{"t": "interrupted", "s": "warning"},
		)
	}
	return tern.WireNode{
		ID: ctx.ID + ".footer",
		K:  tern.KindText,
		P: map[string]any{
			"role":  "opencode.turn.footer",
			"spans": spans,
		},
	}, true
}

// isQuestionFormCard reports whether a FormCard is OpenCode's question tool dialog.
func isQuestionFormCard(card fe.FormCard) bool {
	if strings.EqualFold(strings.TrimSpace(card.Title), "Questions") {
		return true
	}
	if len(card.Sections) > 0 && strings.HasPrefix(card.Sections[0].ID, "sec_") &&
		len(card.Sections[0].Fields) > 0 && strings.HasPrefix(card.Sections[0].Fields[0].ID, "q_") {
		return true
	}
	return false
}

func (s *opencodeNativeState) buildFormCard(ctx ternfe.FormCardContext) (tern.WireNode, bool) {
	if isPermissionFormCard(ctx.Card) {
		return s.buildPermissionFormCard(ctx), true
	}
	if isQuestionFormCard(ctx.Card) {
		return s.buildQuestionFormCard(ctx), true
	}
	return tern.WireNode{}, false
}

func (s *opencodeNativeState) buildPermissionFormCard(ctx ternfe.FormCardContext) tern.WireNode {
	s.mu.Lock()
	stage := s.permStage[ctx.Card.FormID]
	if stage == "" {
		stage = "permission"
	}
	reason := s.permReason[ctx.Card.FormID]
	s.mu.Unlock()

	if stage == "reject" {
		return tern.WireNode{
			ID: ctx.ID,
			K:  tern.KindCard,
			P: map[string]any{
				"role": "opencode.permission.reject",
				"tone": string(ui.ToneError),
				"head": "✗ Reject permission",
			},
			C: []tern.WireNode{
				{
					ID: ctx.ID + ".reason",
					K:  tern.KindInput,
					P: map[string]any{
						"text":        reason,
						"placeholder": "Tell OpenCode what to do differently",
					},
				},
				{
					ID: ctx.ID + ".actions",
					K:  tern.KindRow,
					P:  map[string]any{"gap": "sm", "align": "center"},
					C: []tern.WireNode{
						{
							ID: ctx.ID + ".back",
							K:  tern.KindButton,
							P: map[string]any{
								"text":    "Back",
								"variant": string(ui.ButtonQuiet),
								"actions": map[string]any{"click": "perm.reject_back"},
							},
						},
						{
							ID: ctx.ID + ".confirm",
							K:  tern.KindButton,
							P: map[string]any{
								"text":    "Reject",
								"variant": string(ui.ButtonPrimary),
								"tone":    string(ui.ToneError),
								"actions": map[string]any{"click": "perm.reject_confirm"},
							},
						},
					},
				},
			},
		}
	}

	action, pattern, icon := permissionCardActionAndPattern(ctx.Card)
	opts := permissionCardOptions(ctx.Card)
	var children []tern.WireNode
	if action != "" || pattern != "" {
		var spans []any
		if action != "" {
			spans = append(spans, map[string]any{"t": action, "s": "strong"})
		}
		if pattern != "" {
			if len(spans) > 0 {
				spans = append(spans, map[string]any{"t": " ", "s": "dim"})
			}
			spans = append(spans, map[string]any{"t": pattern, "s": "mono"})
		}
		children = append(children, tern.WireNode{
			ID: ctx.ID + ".target",
			K:  tern.KindText,
			P:  map[string]any{"spans": spans},
		})
	}
	var btns []tern.WireNode
	for _, o := range opts {
		props := map[string]any{
			"text":    o.label,
			"actions": map[string]any{"click": "perm." + o.value},
		}
		switch o.value {
		case "once":
			props["variant"] = string(ui.ButtonPrimary)
		case "reject":
			props["tone"] = string(ui.ToneError)
		}
		if o.description != "" {
			props["title"] = o.description
		}
		btns = append(btns, tern.WireNode{
			ID: ctx.ID + ".opt." + o.value,
			K:  tern.KindButton,
			P:  props,
		})
	}
	btns = append(btns, tern.WireNode{
		ID: ctx.ID + ".opt.reject_reason",
		K:  tern.KindButton,
		P: map[string]any{
			"text":    "Reject with feedback",
			"variant": string(ui.ButtonQuiet),
			"actions": map[string]any{"click": "perm.reject_reason"},
		},
	})
	children = append(children, tern.WireNode{
		ID: ctx.ID + ".actions",
		K:  tern.KindRow,
		P:  map[string]any{"gap": "sm", "align": "center"},
		C:  btns,
	})
	return tern.WireNode{
		ID: ctx.ID,
		K:  tern.KindCard,
		P: map[string]any{
			"role": "opencode.permission",
			"tone": string(ui.ToneWarning),
			"head": strings.TrimSpace(icon + " Permission required"),
		},
		C: children,
	}
}

func (s *opencodeNativeState) buildQuestionFormCard(ctx ternfe.FormCardContext) tern.WireNode {
	s.mu.Lock()
	ans := make(map[string]any, len(ctx.Values))
	for k, v := range ctx.Values {
		ans[k] = v
	}
	for k, v := range s.questionAns[ctx.Card.FormID] {
		ans[k] = v
	}
	s.mu.Unlock()

	var items []any
	var children []tern.WireNode
	for _, sec := range ctx.Card.Sections {
		for _, f := range sec.Fields {
			choices := make([]any, 0, len(f.Options))
			for _, o := range f.Options {
				c := map[string]any{
					"value": o.Value,
					"label": o.Label,
				}
				if o.Description != "" {
					c["detail"] = o.Description
				}
				choices = append(choices, c)
			}
			q := map[string]any{
				"id":       f.ID,
				"prompt":   f.Label,
				"choices":  choices,
				"multi":    f.Kind == "checkbox",
				"required": f.Required,
			}
			if sec.Title != "" {
				q["description"] = sec.Title
			}
			if f.AllowOther {
				q["other"] = map[string]any{"placeholder": "Type your own answer"}
				otherText, _ := ans[f.ID].(string)
				children = append(children, tern.WireNode{
					ID: ctx.ID + "." + f.ID + ".other",
					K:  tern.KindInput,
					P: map[string]any{
						"text":        otherText,
						"placeholder": "Type your own answer",
					},
				})
			}
			items = append(items, q)
		}
	}
	submitLabel := strings.TrimSpace(ctx.Card.SubmitText)
	if submitLabel == "" {
		submitLabel = "Submit"
	}
	return tern.WireNode{
		ID: ctx.ID,
		K:  tern.KindQuestions,
		P: map[string]any{
			"role":    "opencode.question",
			"variant": string(ui.QuestionsList),
			"items":   items,
			"answers": ans,
			"submit":  submitLabel,
		},
		C: children,
	}
}

func (s *opencodeNativeState) onFormCardAction(ctx ternfe.FormCardContext, ev *tern.Action) {
	if ev == nil {
		return
	}
	if isPermissionFormCard(ctx.Card) {
		switch ev.Act {
		case "perm.once":
			s.clearPermState(ctx.Card.FormID)
			ctx.Submit(true, map[string]any{"decision": "once"}, nil)
		case "perm.always":
			s.clearPermState(ctx.Card.FormID)
			ctx.Submit(true, map[string]any{"decision": "always"}, nil)
		case "perm.reject":
			s.clearPermState(ctx.Card.FormID)
			ctx.Submit(true, map[string]any{"decision": "reject"}, nil)
		case "perm.reject_reason":
			s.mu.Lock()
			s.permStage[ctx.Card.FormID] = "reject"
			s.mu.Unlock()
			ctx.Refresh()
		case "perm.reject_back":
			s.clearPermState(ctx.Card.FormID)
			ctx.Refresh()
		case "perm.reject_confirm":
			s.mu.Lock()
			reason := strings.TrimSpace(s.permReason[ctx.Card.FormID])
			delete(s.permStage, ctx.Card.FormID)
			delete(s.permReason, ctx.Card.FormID)
			s.mu.Unlock()
			vals := map[string]any{"decision": "reject"}
			if reason != "" {
				vals["reason"] = reason
			}
			ctx.Submit(true, vals, nil)
		}
		return
	}
	if isQuestionFormCard(ctx.Card) {
		switch ev.Act {
		case "submit":
			s.mu.Lock()
			vals := make(map[string]any, len(ctx.Values))
			for k, v := range ctx.Values {
				vals[k] = v
			}
			for k, v := range s.questionAns[ctx.Card.FormID] {
				vals[k] = v
			}
			delete(s.questionAns, ctx.Card.FormID)
			s.mu.Unlock()
			if m, ok := ev.Value.(map[string]any); ok {
				for k, v := range m {
					vals[k] = v
				}
			}
			if len(ev.Values) > 0 {
				for k, v := range ev.Values {
					vals[k] = v
				}
			}
			ctx.Submit(true, vals, nil)
		case "cancel":
			s.mu.Lock()
			delete(s.questionAns, ctx.Card.FormID)
			s.mu.Unlock()
			ctx.Submit(false, nil, nil)
		}
	}
}

func (s *opencodeNativeState) onFormCardChange(ctx ternfe.FormCardContext, ev *tern.Change) {
	if ev == nil {
		return
	}
	if isPermissionFormCard(ctx.Card) {
		if strings.HasSuffix(ev.ID, ".reason") {
			if txt, ok := ev.Value.(string); ok {
				s.mu.Lock()
				s.permReason[ctx.Card.FormID] = txt
				s.mu.Unlock()
			}
		}
		return
	}
	if isQuestionFormCard(ctx.Card) {
		s.mu.Lock()
		ans := s.questionAns[ctx.Card.FormID]
		if ans == nil {
			ans = map[string]any{}
			s.questionAns[ctx.Card.FormID] = ans
		}
		if len(ev.Values) > 0 {
			for k, v := range ev.Values {
				ans[k] = v
			}
		} else if ev.Item != "" && ev.Value != nil {
			ans[ev.Item] = ev.Value
		} else if ev.Name != "" && ev.Value != nil {
			ans[ev.Name] = ev.Value
		}
		s.mu.Unlock()
	}
}

func (s *opencodeNativeState) onFormCardEdit(ctx ternfe.FormCardContext, ev *tern.Edit) {
	if ev == nil {
		return
	}
	if isPermissionFormCard(ctx.Card) && strings.HasSuffix(ev.ID, ".reason") {
		s.mu.Lock()
		cur := s.permReason[ctx.Card.FormID]
		s.permReason[ctx.Card.FormID] = applySimpleEdit(cur, ev.From, ev.To, ev.Text)
		s.mu.Unlock()
		return
	}
	if isQuestionFormCard(ctx.Card) && strings.HasSuffix(ev.ID, ".other") {
		rest := strings.TrimPrefix(ev.ID, ctx.ID+".")
		qid := strings.TrimSuffix(rest, ".other")
		if qid == "" {
			return
		}
		s.mu.Lock()
		ans := s.questionAns[ctx.Card.FormID]
		if ans == nil {
			ans = map[string]any{}
			s.questionAns[ctx.Card.FormID] = ans
		}
		cur, _ := ans[qid].(string)
		ans[qid] = applySimpleEdit(cur, ev.From, ev.To, ev.Text)
		s.mu.Unlock()
	}
}

func (s *opencodeNativeState) clearPermState(formID string) {
	s.mu.Lock()
	delete(s.permStage, formID)
	delete(s.permReason, formID)
	s.mu.Unlock()
}

func applySimpleEdit(cur string, from, to int, insert string) string {
	rs := []rune(cur)
	if from < 0 {
		from = 0
	}
	if from > len(rs) {
		from = len(rs)
	}
	if to < from {
		to = from
	}
	if to > len(rs) {
		to = len(rs)
	}
	return string(rs[:from]) + insert + string(rs[to:])
}

// parseOpencodeStatusesFromFooter extracts opencodeStatus from a fe.Footer
// snapshot without requiring an ANSI session lock.
func parseOpencodeStatusesFromFooter(footer fe.Footer) opencodeStatus {
	st := opencodeStatus{agent: "Build"}
	for _, raw := range footer.ExtensionStatuses {
		line := strings.TrimSpace(stripANSI(raw))
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		switch {
		case strings.HasPrefix(lower, "opencode:agent="):
			st.agent = normalizeAgentName(strings.TrimSpace(line[len("opencode:agent="):]))
		case strings.HasPrefix(lower, "agent:"):
			st.agent = normalizeAgentName(strings.TrimSpace(line[len("agent:"):]))
		case lower == "plan" || lower == "[plan]" || strings.Contains(lower, "mode: plan"):
			st.agent = "Plan"
		case lower == "shell" || lower == "[shell]" || strings.Contains(lower, "mode: shell"):
			st.agent = "Shell"
		case strings.HasPrefix(lower, "opencode:todos="):
			st.todos = append(st.todos, parseStatusList(strings.TrimSpace(line[len("opencode:todos="):]))...)
		case strings.HasPrefix(lower, "opencode:modified="):
			st.modified = append(st.modified, parseStatusList(strings.TrimSpace(line[len("opencode:modified="):]))...)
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
		}
	}
	return st
}

// filterFooter strips pig-opencode's internal machine-state `opencode:*`
// entries from Footer.ExtensionStatuses before pig-tern renders the bottom
// status strip, replacing `opencode:agent=<name>` with a clean agent label
// while preserving any non-internal extension statuses.
func (s *opencodeNativeState) filterFooter(f fe.Footer) fe.Footer {
	st := parseOpencodeStatusesFromFooter(f)
	s.mu.Lock()
	if st.agent != "" {
		s.lastAgent = st.agent
	}
	s.mu.Unlock()

	if len(f.ExtensionStatuses) == 0 {
		return f
	}
	out := make([]string, 0, len(f.ExtensionStatuses))
	hasAgent := false
	for _, raw := range f.ExtensionStatuses {
		line := strings.TrimSpace(stripANSI(raw))
		lower := strings.ToLower(line)
		if strings.HasPrefix(lower, "opencode:") {
			if strings.HasPrefix(lower, "opencode:agent=") && !hasAgent && st.agent != "" {
				out = append(out, st.agent)
				hasAgent = true
			}
			continue
		}
		out = append(out, raw)
	}
	f.ExtensionStatuses = out
	return f
}

// onKey handles pig-opencode's interactive keybinds that have real slash-command
// paths in native Tern mode: Shift+Tab toggles Build/Plan (matching frontend.go),
// and Ctrl+T opens the thinking variant picker when idle.
func (s *opencodeNativeState) onKey(ev ternfe.KeyEvent) bool {
	if ev.Send == nil {
		return false
	}
	switch {
	case ev.Key.Is("shift+tab"):
		s.mu.Lock()
		agent := s.lastAgent
		s.mu.Unlock()
		cmd := "/plan"
		if strings.EqualFold(agent, "Plan") {
			cmd = "/build"
		}
		ev.Send(cmd)
		return true
	case ev.Key.Is("ctrl+t"):
		if ev.Working {
			return false
		}
		ev.Send("/thinking")
		return true
	}
	return false
}

func pluralCount(n int, singular, plural string) string {
	if n == 1 {
		return "1 " + singular
	}
	return fmt.Sprintf("%d %s", n, plural)
}

func countUnifiedDiffLines(diffText string) (added, removed int) {
	for _, line := range strings.Split(strings.ReplaceAll(diffText, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
			added++
		} else if strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---") {
			removed++
		}
	}
	return added, removed
}

func parseTodoItemsFromTool(tool fe.ToolCard) []any {
	var items []any
	if tool.Arguments != nil {
		if rawTodos, ok := tool.Arguments["todos"].([]any); ok {
			for i, raw := range rawTodos {
				m, ok := raw.(map[string]any)
				if !ok {
					continue
				}
				text, _ := m["content"].(string)
				if text == "" {
					text, _ = m["text"].(string)
				}
				if strings.TrimSpace(text) == "" {
					continue
				}
				st := "pending"
				if s, ok := m["status"].(string); ok {
					switch strings.ToLower(strings.TrimSpace(s)) {
					case "completed", "done":
						st = "done"
					case "in_progress", "active":
						st = "active"
					case "cancelled", "dropped":
						st = "dropped"
					}
				}
				items = append(items, map[string]any{
					"id":     fmt.Sprintf("todo-%d", i),
					"text":   sanitizeSingleRow(text),
					"status": st,
				})
			}
		}
	}
	if len(items) > 0 {
		return items
	}
	if strings.TrimSpace(tool.Output) == "" {
		return nil
	}
	for i, line := range strings.Split(strings.TrimSpace(strings.ReplaceAll(tool.Output, "\r\n", "\n")), "\n") {
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		st := "pending"
		switch {
		case strings.HasPrefix(t, "[x]"), strings.HasPrefix(t, "[✓]"), strings.HasPrefix(t, "✓"):
			st = "done"
			t = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(t, "[x]"), "[✓]"), "✓"))
		case strings.HasPrefix(t, "[•]"), strings.HasPrefix(t, "◐"):
			st = "active"
			t = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(t, "[•]"), "◐"))
		case strings.HasPrefix(t, "[ ]"):
			t = strings.TrimSpace(strings.TrimPrefix(t, "[ ]"))
		}
		items = append(items, map[string]any{
			"id":     fmt.Sprintf("todo-%d", i),
			"text":   sanitizeSingleRow(t),
			"status": st,
		})
	}
	return items
}
