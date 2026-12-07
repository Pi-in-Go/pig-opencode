package frontend

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	fe "github.com/MichaelKinsy/PiG/extensions/sdk/frontend"
)

// sessionVerbosity mirrors OpenCode v2.4.3's 3-level verbosity setting:
//   - "low":    ActivityGroup collapses consecutive tools, thoughts, and instructions.
//   - "medium": ReasoningGroup + ExplorationGroup collapse adjacent thoughts/reads/searches.
//   - "high":   All parts expanded inline.
type sessionVerbosity string

const (
	verbosityLow    sessionVerbosity = "low"
	verbosityMedium sessionVerbosity = "medium"
	verbosityHigh   sessionVerbosity = "high"
)

func nextVerbosity(v sessionVerbosity) sessionVerbosity {
	switch v {
	case verbosityLow:
		return verbosityMedium
	case verbosityMedium:
		return verbosityHigh
	default:
		return verbosityLow
	}
}

// extractReasoningSummary implements OpenCode v2.4.3's context/thinking.ts reasoningSummary:
// strips "[REDACTED]" and splits a leading "**Title**\n\n<body>" block.
func extractReasoningSummary(raw string) (title, body string) {
	cleaned := strings.TrimSpace(strings.ReplaceAll(raw, "[REDACTED]", ""))
	if !strings.HasPrefix(cleaned, "**") {
		return "", cleaned
	}
	rest := cleaned[2:]
	endIdx := strings.Index(rest, "**")
	if endIdx <= 0 {
		return "", cleaned
	}
	candidate := rest[:endIdx]
	if strings.ContainsAny(candidate, "\r\n*") {
		return "", cleaned
	}
	after := rest[endIdx+2:]
	if after == "" {
		return strings.TrimSpace(candidate), ""
	}
	if strings.HasPrefix(after, "\r\n\r\n") {
		return strings.TrimSpace(candidate), strings.TrimRight(after[4:], " \t\r\n")
	}
	if strings.HasPrefix(after, "\n\n") {
		return strings.TrimSpace(candidate), strings.TrimRight(after[2:], " \t\r\n")
	}
	return "", cleaned
}

// isExplorationTool reports whether a tool name belongs to OpenCode's ExplorationGroup
// (read, glob, grep, webfetch, websearch).
func isExplorationTool(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "read", "glob", "grep", "webfetch", "websearch":
		return true
	default:
		return false
	}
}

// isActivityGroupNode reports whether a transcript node can be grouped in low verbosity.
// Active/running, errored, or explicitly expanded tool cards stay visible below.
func isActivityGroupNode(n fe.Node) bool {
	switch node := n.(type) {
	case fe.Thinking:
		return true
	case fe.ToolCard:
		if node.Expanded {
			return false
		}
		// Upstream routes/session/grouping/session.ts collapses completed/errored tools
		// in low verbosity into the ActivityGroup summary (`+ 1 command`), keeping only
		// explicitly expanded cards outside.
		return true
	default:
		return false
	}
}

// summarizeActivityRun implements OpenCode v2.4.3's activity-summary.ts summarizeActivity:
// counts finished commands, edits, thoughts, reads, tools (including execute nested calls),
// and falls back to busyLabel ("Running command…", "Thinking…") when nothing finished yet.
func summarizeActivityRun(nodes []treeNode) (label string, active bool) {
	var commands, edits, thoughts, reads, tools int
	var firstBusy string

	for _, tn := range nodes {
		switch n := tn.node.(type) {
		case fe.Thinking:
			if n.Streaming {
				active = true
				if firstBusy == "" {
					firstBusy = "Thinking…"
				}
			} else {
				_, body := extractReasoningSummary(n.Text)
				title, _ := extractReasoningSummary(n.Text)
				if body != "" || title != "" {
					thoughts++
				}
			}
		case fe.AssistantTurn:
			for _, p := range n.Parts {
				if p.Thinking != nil {
					if p.Thinking.Streaming {
						active = true
						if firstBusy == "" {
							firstBusy = "Thinking…"
						}
					} else if strings.TrimSpace(strings.ReplaceAll(p.Thinking.Text, "[REDACTED]", "")) != "" {
						thoughts++
					}
				}
			}
		case fe.ToolCard:
			name := strings.ToLower(strings.TrimSpace(n.Name))
			if name == "execute" {
				nested := extractExecuteNestedCalls(n)
				finishedNested := 0
				for _, nc := range nested {
					if nc.status == "running" {
						active = true
						continue
					}
					finishedNested++
					if strings.EqualFold(nc.tool, "read") {
						reads++
					} else {
						tools++
					}
				}
				if n.Status == fe.ToolRunning || n.Status == fe.ToolPending {
					active = true
					if firstBusy == "" {
						if n.Status == fe.ToolPending {
							firstBusy = "Preparing code…"
						} else {
							firstBusy = "Running code…"
						}
					}
				} else if finishedNested == 0 {
					tools++
				}
				continue
			}
			if n.Status == fe.ToolRunning || n.Status == fe.ToolPending {
				active = true
				if firstBusy == "" {
					noun := name
					if name == "shell" || name == "bash" {
						noun = "command"
					}
					verb := "Running"
					if n.Status == fe.ToolPending {
						verb = "Preparing"
					}
					firstBusy = fmt.Sprintf("%s %s…", verb, noun)
				}
				continue
			}
			switch name {
			case "shell", "bash":
				commands++
			case "edit", "write", "patch", "apply_patch":
				edits++
			case "read":
				reads++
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
	// Exact OpenCode activity-summary.ts order: command, edit, thought, read, tool.
	var parts []string
	if commands > 0 {
		parts = append(parts, plural(commands, "command", "commands"))
	}
	if edits > 0 {
		parts = append(parts, plural(edits, "edit", "edits"))
	}
	if thoughts > 0 {
		parts = append(parts, plural(thoughts, "thought", "thoughts"))
	}
	if reads > 0 {
		parts = append(parts, plural(reads, "read", "reads"))
	}
	if tools > 0 {
		parts = append(parts, plural(tools, "tool", "tools"))
	}
	if len(parts) > 0 {
		return strings.Join(parts, ", "), active
	}
	return firstBusy, active
}

// summarizeExplorationRun implements OpenCode v2.4.3's ExplorationGroup label:
// "Explored: 2 reads, 1 search, 1 fetch" or "Exploring: ...".
func summarizeExplorationRun(nodes []treeNode) (label string, completed bool) {
	var reads, searches, fetches int
	completed = true
	for _, tn := range nodes {
		tc, ok := tn.node.(fe.ToolCard)
		if !ok {
			continue
		}
		if tc.Status == fe.ToolRunning || tc.Status == fe.ToolPending {
			completed = false
		}
		switch strings.ToLower(strings.TrimSpace(tc.Name)) {
		case "read":
			reads++
		case "glob", "grep", "websearch":
			searches++
		case "webfetch":
			fetches++
		}
	}
	var parts []string
	if reads > 0 {
		if reads == 1 {
			parts = append(parts, "1 read")
		} else {
			parts = append(parts, fmt.Sprintf("%d reads", reads))
		}
	}
	if searches > 0 {
		if searches == 1 {
			parts = append(parts, "1 search")
		} else {
			parts = append(parts, fmt.Sprintf("%d searches", searches))
		}
	}
	if fetches > 0 {
		if fetches == 1 {
			parts = append(parts, "1 fetch")
		} else {
			parts = append(parts, fmt.Sprintf("%d fetches", fetches))
		}
	}
	if len(parts) == 0 {
		return "", completed
	}
	prefix := "Explored: "
	if !completed {
		prefix = "Exploring: "
	}
	return prefix + strings.Join(parts, ", "), completed
}

// renderActivityGroupHeaderLocked renders a clickable ActivityGroup disclosure header
// (`+ <summary>` or `− <summary>`, or spinner when active and collapsed).
func (s *session) renderActivityGroupHeaderLocked(groupID string, nodes []treeNode, expanded bool, width int) string {
	label, active := summarizeActivityRun(nodes)
	if label == "" {
		return ""
	}
	icon := "+"
	if expanded {
		icon = "−"
	} else if active {
		icon = blockSpinnerFrames[s.spinFrame%len(blockSpinnerFrames)]
	}
	return clipANSI(styleFg(s.theme.TextMuted, icon+" "+label), width)
}

// renderExplorationGroupHeaderLocked renders a clickable ExplorationGroup disclosure header.
func (s *session) renderExplorationGroupHeaderLocked(nodes []treeNode, expanded bool, width int) string {
	label, completed := summarizeExplorationRun(nodes)
	if label == "" {
		return ""
	}
	icon := "→"
	if !completed {
		icon = blockSpinnerFrames[s.spinFrame%len(blockSpinnerFrames)]
	}
	return clipANSI(styleFg(s.theme.TextMuted, icon+" "+label), width)
}

// renderReasoningGroupLocked renders a ReasoningGroup (adjacent Thinking nodes) with
// OpenCode's "+/- Thought: <latest title> · <N> steps" header and bordered ReasoningBody.
func (s *session) renderReasoningGroupLocked(nodes []fe.Thinking, expanded bool, width int) []string {
	var valid []fe.Thinking
	streaming := false
	var latestTitle string
	for _, th := range nodes {
		title, body := extractReasoningSummary(th.Text)
		if th.Streaming {
			streaming = true
		}
		if title == "" && body == "" && !th.Streaming {
			continue
		}
		if title != "" {
			latestTitle = title
		}
		valid = append(valid, th)
	}
	if len(valid) == 0 {
		return nil
	}
	var hdr string
	if streaming {
		spin := blockSpinnerFrames[s.spinFrame%len(blockSpinnerFrames)]
		if latestTitle != "" {
			hdr = styleFg(s.theme.Warning, spin+" Thinking: "+sanitizeSingleRow(latestTitle))
		} else {
			hdr = styleFg(s.theme.Warning, spin+" Thinking")
		}
	} else {
		icon := "+ "
		if expanded {
			icon = "- "
		}
		text := "Thought"
		if !expanded && latestTitle != "" {
			text += ": " + sanitizeSingleRow(latestTitle)
		}
		if len(valid) > 1 {
			text += fmt.Sprintf(" · %d steps", len(valid))
		}
		hdr = styleFg(s.theme.Warning, icon+text)
	}
	out := []string{clipANSI(hdr, width)}
	if expanded || streaming {
		border := styleFg(s.theme.BorderSubtle, "┃ ")
		for _, th := range valid {
			title, body := extractReasoningSummary(th.Text)
			full := body
			if title != "" && body != "" {
				full = "**" + title + "**\n\n" + body
			} else if title != "" {
				full = title
			}
			for _, ml := range s.renderMarkdownBodyLocked(full, width-4) {
				out = append(out, "  "+border+ml)
			}
		}
	}
	return out
}

// renderCompactionDividerLocked renders OpenCode v2.4.3's CompactionMessage divider:
// `────── Compaction · 12K in · 1.2K out ──────` with optional summary markdown body.
func (s *session) renderCompactionDividerLocked(label, usage, summary string, running, failed, cancelled bool, width int) []string {
	if width < 16 {
		width = 16
	}
	color := s.theme.TextMuted
	if failed && !cancelled {
		color = s.theme.Error
	}
	if label == "" {
		label = "Compaction"
	}
	var centerParts []string
	if running {
		centerParts = append(centerParts, blockSpinnerFrames[s.spinFrame%len(blockSpinnerFrames)])
	} else if failed && !cancelled {
		centerParts = append(centerParts, "✗")
	}
	centerParts = append(centerParts, label)
	if cancelled {
		centerParts = append(centerParts, "· cancelled")
	}
	if usage != "" {
		centerParts = append(centerParts, "· "+usage)
	}
	center := " " + strings.Join(centerParts, " ") + " "
	cw := visibleWidth(center)
	ruleTotal := width - cw
	if ruleTotal < 2 {
		ruleTotal = 2
	}
	leftRule := strings.Repeat("─", ruleTotal/2)
	rightRule := strings.Repeat("─", ruleTotal-ruleTotal/2)
	out := []string{clipANSI(styleFg(color, leftRule+center+rightRule), width)}
	if strings.TrimSpace(summary) != "" {
		out = append(out, "")
		for _, ml := range s.renderMarkdownBodyLocked(strings.TrimSpace(summary), width-3) {
			out = append(out, "   "+ml)
		}
	}
	return out
}

// renderCompactionQueuedLocked renders OpenCode v2.4.3's CompactionQueued divider:
// `────── ◇ Compaction queued ──────`.
func (s *session) renderCompactionQueuedLocked(width int) string {
	if width < 16 {
		width = 16
	}
	center := " ◇ Compaction queued "
	cw := visibleWidth(center)
	ruleTotal := width - cw
	if ruleTotal < 2 {
		ruleTotal = 2
	}
	leftRule := strings.Repeat("─", ruleTotal/2)
	rightRule := strings.Repeat("─", ruleTotal-ruleTotal/2)
	return clipANSI(styleFg(s.theme.Border, leftRule)+styleFg(s.theme.TextMuted, center)+styleFg(s.theme.Border, rightRule), width)
}

// renderAssistantRetryLocked renders OpenCode v2.4.3's AssistantRetry countdown banner:
// `⚠ Retrying in <N>s · attempt <k> · <error>` (or raw message when parsed from WorkingRetry).
func (s *session) renderAssistantRetryLocked(msg string, width int) string {
	clean := sanitizeSingleRow(strings.TrimSpace(stripANSI(msg)))
	if clean == "" {
		return ""
	}
	if !strings.HasPrefix(clean, "⚠") {
		clean = "⚠ " + clean
	}
	return clipANSI("   "+styleFg(s.theme.Warning, clean), width)
}

// renderQueuedPromptDockLocked renders OpenCode v2.4.3's QueuedPromptDock card above the prompt:
// left `┃` border, raised BackgroundPanel fill, `<N> queued · <next text>`.
func (s *session) renderQueuedPromptDockLocked(queued []string, width int) []string {
	if len(queued) == 0 || width < 12 {
		return nil
	}
	bg := s.theme.BackgroundPanel
	bd := s.theme.Border
	innerW := width - 2
	if innerW < 6 {
		innerW = 6
	}
	bar := fgHex(bd) + bgHex(bg) + "┃" + ansiReset
	next := sanitizeSingleRow(strings.ReplaceAll(queued[0], "\n", " "))
	label := fgHex(s.theme.Text) + bgHex(bg) + fmt.Sprintf("%d queued", len(queued)) + ansiReset
	if next != "" {
		label += fgHex(s.theme.TextMuted) + bgHex(bg) + " · " + next + ansiReset
	}
	return []string{
		bar + bgHex(bg) + " " + ansiReset + padRightBg(label, bg, innerW),
	}
}

// parseQueuedStatus parses `opencode:queued=...` (either JSON array of strings or `N|preview`).
func parseQueuedStatus(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "0" {
		return nil
	}
	if strings.HasPrefix(raw, "[") {
		var items []string
		if err := json.Unmarshal([]byte(raw), &items); err == nil {
			var out []string
			for _, it := range items {
				if t := strings.TrimSpace(it); t != "" {
					out = append(out, t)
				}
			}
			return out
		}
	}
	if idx := strings.IndexByte(raw, '|'); idx > 0 {
		preview := strings.TrimSpace(raw[idx+1:])
		if preview != "" {
			return []string{preview}
		}
	}
	return []string{raw}
}

// renderAssistantFooterResponsiveLocked renders OpenCode v2.4.3's AssistantFooter with
// responsive width thresholds (model >= 28, duration <28 or >=36, tok/s, interrupted badge).
func (s *session) renderAssistantFooterResponsiveLocked(turn fe.AssistantTurn, width int, st opencodeStatus, footer fe.Footer, hasFooter bool) []string {
	accent := s.agentColorLocked(st.agent)
	var out []string

	interrupted := false
	for _, errLine := range turn.TerminalError {
		clean := strings.TrimSpace(stripANSI(errLine))
		if clean == "" {
			continue
		}
		if strings.Contains(strings.ToLower(clean), "interrupted") || strings.Contains(strings.ToLower(clean), "aborted") {
			interrupted = true
			continue
		}
		if fl := s.renderFreeLimitNoticeLocked(clean, width); len(fl) > 0 {
			out = append(out, fl...)
			continue
		}
		out = append(out, clipANSI(styleFg(s.theme.Error, "Error: "+clean), width))
	}
	if !turn.Streaming {
		agentColor := accent
		if len(turn.TerminalError) > 0 && !interrupted {
			agentColor = s.theme.TextMuted
		}
		var meta strings.Builder
		if width >= 28 && hasFooter && footer.Model != "" {
			meta.WriteString(" · ")
			if st.modelName != "" {
				meta.WriteString(st.modelName)
			} else {
				meta.WriteString(footer.Model)
			}
		}
		if turn.TurnUsage != nil && turn.TurnUsage.Duration > 0 && (width < 28 || width >= 36) {
			meta.WriteString(" · ")
			meta.WriteString(formatDurationShort(turn.TurnUsage.Duration))
			if turn.TurnUsage.Output > 0 && turn.TurnUsage.Duration.Seconds() > 0 {
				tps := float64(turn.TurnUsage.Output) / turn.TurnUsage.Duration.Seconds()
				meta.WriteString(fmt.Sprintf(" · %.1f tok/s", tps))
			}
		}
		if interrupted {
			meta.WriteString(" · interrupted")
		}
		badge := styleFg(agentColor, st.agent) + styleFg(s.theme.TextMuted, meta.String())
		out = append(out, clipANSI(badge, width))
	}
	return out
}

// isCompactionToast detects PiG compaction notices so they render as OpenCode's
// CompactionMessage / CompactionQueued horizontal-rule divider instead of a plain toast.
func isCompactionToast(toast fe.Toast) (isCompaction bool, queued bool, running bool) {
	lower := strings.ToLower(strings.TrimSpace(toast.Text))
	if strings.Contains(lower, "compaction queued") {
		return true, true, false
	}
	if strings.Contains(lower, "compacting session") || strings.Contains(lower, "compacting context") {
		return true, false, true
	}
	if strings.HasPrefix(lower, "compaction") || strings.Contains(lower, "context compacted") {
		return true, false, false
	}
	return false, false, false
}

// Unused time import guard if needed by future duration helpers.
var _ = time.Second
