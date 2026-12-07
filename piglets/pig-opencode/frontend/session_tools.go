package frontend

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	fe "github.com/MichaelKinsy/PiG/extensions/sdk/frontend"
)

// diffLineKind classifies one line in a parsed unified diff hunk.
type diffLineKind int

const (
	diffLineContext diffLineKind = iota
	diffLineAdded
	diffLineRemoved
)

type diffLine struct {
	kind   diffLineKind
	oldNum int // 0 when not applicable
	newNum int // 0 when not applicable
	text   string
}

type diffHunk struct {
	header string
	lines  []diffLine
}

// parsedPatchFile represents one file section in a multi-file patch.
type parsedPatchFile struct {
	kind      string // "add" | "delete" | "update"
	path      string
	patch     string
	additions int
	deletions int
}

// parseUnifiedDiff parses a unified diff into hunks with line numbers.
func parseUnifiedDiff(diffText string) []diffHunk {
	normalized := strings.ReplaceAll(diffText, "\r\n", "\n")
	rawLines := strings.Split(strings.TrimRight(normalized, "\n"), "\n")
	var hunks []diffHunk
	var cur *diffHunk
	oldLine, newLine := 1, 1

	for _, raw := range rawLines {
		if strings.HasPrefix(raw, "diff --git ") ||
			strings.HasPrefix(raw, "index ") ||
			strings.HasPrefix(raw, "--- ") ||
			strings.HasPrefix(raw, "+++ ") ||
			strings.HasPrefix(raw, "new file mode") ||
			strings.HasPrefix(raw, "deleted file mode") {
			continue
		}
		if strings.HasPrefix(raw, "@@") {
			o, n := parseHunkHeader(raw)
			oldLine, newLine = o, n
			hunks = append(hunks, diffHunk{header: raw})
			cur = &hunks[len(hunks)-1]
			continue
		}
		if strings.HasPrefix(raw, `\ No newline`) {
			continue
		}
		if cur == nil {
			// Diff without explicit @@ header: synthesize one starting at line 1.
			hunks = append(hunks, diffHunk{header: ""})
			cur = &hunks[len(hunks)-1]
			oldLine, newLine = 1, 1
		}
		switch {
		case strings.HasPrefix(raw, "+"):
			cur.lines = append(cur.lines, diffLine{
				kind:   diffLineAdded,
				newNum: newLine,
				text:   raw[1:],
			})
			newLine++
		case strings.HasPrefix(raw, "-"):
			cur.lines = append(cur.lines, diffLine{
				kind:   diffLineRemoved,
				oldNum: oldLine,
				text:   raw[1:],
			})
			oldLine++
		case strings.HasPrefix(raw, " "):
			cur.lines = append(cur.lines, diffLine{
				kind:   diffLineContext,
				oldNum: oldLine,
				newNum: newLine,
				text:   raw[1:],
			})
			oldLine++
			newLine++
		default:
			cur.lines = append(cur.lines, diffLine{
				kind:   diffLineContext,
				oldNum: oldLine,
				newNum: newLine,
				text:   raw,
			})
			oldLine++
			newLine++
		}
	}
	return hunks
}

// parseHunkHeader extracts the old and new start line numbers from "@@ -a,b +c,d @@".
func parseHunkHeader(hdr string) (oldStart, newStart int) {
	oldStart, newStart = 1, 1
	fields := strings.Fields(hdr)
	for _, f := range fields {
		if strings.HasPrefix(f, "-") && len(f) > 1 {
			numPart := strings.SplitN(f[1:], ",", 2)[0]
			if v, err := strconv.Atoi(numPart); err == nil && v >= 0 {
				oldStart = v
			}
		} else if strings.HasPrefix(f, "+") && len(f) > 1 {
			numPart := strings.SplitN(f[1:], ",", 2)[0]
			if v, err := strconv.Atoi(numPart); err == nil && v >= 0 {
				newStart = v
			}
		}
	}
	return oldStart, newStart
}

// splitMultiFilePatch splits a unified diff or OpenCode *** Apply Patch text into per-file sections.
func splitMultiFilePatch(patchText string) []parsedPatchFile {
	normalized := strings.ReplaceAll(patchText, "\r\n", "\n")
	if strings.Contains(normalized, "*** Add File:") ||
		strings.Contains(normalized, "*** Update File:") ||
		strings.Contains(normalized, "*** Delete File:") {
		return splitApplyPatchFormat(normalized)
	}

	lines := strings.Split(normalized, "\n")
	var files []parsedPatchFile
	var cur *parsedPatchFile
	var buf []string

	flush := func() {
		if cur == nil {
			return
		}
		cur.patch = strings.Join(buf, "\n")
		files = append(files, *cur)
		cur = nil
		buf = nil
	}

	for _, l := range lines {
		if strings.HasPrefix(l, "diff --git ") {
			flush()
			p := parseGitDiffPath(l)
			cur = &parsedPatchFile{kind: "update", path: p}
			buf = append(buf, l)
			continue
		}
		if cur == nil && strings.HasPrefix(l, "--- ") {
			p := strings.TrimPrefix(strings.TrimSpace(l[4:]), "a/")
			if p == "/dev/null" {
				cur = &parsedPatchFile{kind: "add"}
			} else {
				cur = &parsedPatchFile{kind: "update", path: p}
			}
			buf = append(buf, l)
			continue
		}
		if cur != nil {
			if strings.HasPrefix(l, "new file mode") {
				cur.kind = "add"
			} else if strings.HasPrefix(l, "deleted file mode") {
				cur.kind = "delete"
			} else if strings.HasPrefix(l, "+++ ") {
				p := strings.TrimPrefix(strings.TrimSpace(l[4:]), "b/")
				if p == "/dev/null" {
					cur.kind = "delete"
				} else if p != "" {
					cur.path = p
				}
			} else if strings.HasPrefix(l, "+") && !strings.HasPrefix(l, "+++") {
				cur.additions++
			} else if strings.HasPrefix(l, "-") && !strings.HasPrefix(l, "---") {
				cur.deletions++
			}
			buf = append(buf, l)
		}
	}
	flush()
	return files
}

func splitApplyPatchFormat(text string) []parsedPatchFile {
	lines := strings.Split(text, "\n")
	var files []parsedPatchFile
	var cur *parsedPatchFile
	var buf []string
	flush := func() {
		if cur == nil {
			return
		}
		cur.patch = strings.Join(buf, "\n")
		files = append(files, *cur)
		cur = nil
		buf = nil
	}
	for _, l := range lines {
		switch {
		case strings.HasPrefix(l, "*** Add File: "):
			flush()
			cur = &parsedPatchFile{kind: "add", path: strings.TrimSpace(l[len("*** Add File: "):])}
		case strings.HasPrefix(l, "*** Update File: "):
			flush()
			cur = &parsedPatchFile{kind: "update", path: strings.TrimSpace(l[len("*** Update File: "):])}
		case strings.HasPrefix(l, "*** Delete File: "):
			flush()
			cur = &parsedPatchFile{kind: "delete", path: strings.TrimSpace(l[len("*** Delete File: "):])}
		case strings.HasPrefix(l, "*** End Patch"):
			flush()
		default:
			if cur != nil {
				if strings.HasPrefix(l, "+") {
					cur.additions++
				} else if strings.HasPrefix(l, "-") {
					cur.deletions++
				}
				buf = append(buf, l)
			}
		}
	}
	flush()
	return files
}

func parseGitDiffPath(line string) string {
	// "diff --git a/foo/bar b/foo/bar"
	parts := strings.Fields(line)
	if len(parts) >= 4 {
		return strings.TrimPrefix(parts[3], "b/")
	}
	return ""
}

// langFromFilePath returns a short language hint for syntax highlighting.
func langFromFilePath(path string) string {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
	switch ext {
	case "go", "ts", "tsx", "js", "jsx", "py", "rs", "sh", "bash", "json", "yaml", "yml", "md":
		return ext
	default:
		return ""
	}
}

// renderPatchDiffLocked renders a unified diff in either unified or side-by-side
// split view (matching OpenCode v2.4.3 PatchDiff: auto split when width > 120,
// line numbers, syntax highlighting, and +/- background tints).
func (s *session) renderPatchDiffLocked(diffText, filePath string, innerW int, forceSplit, expanded bool, rowPrefix func(bg string) string) []string {
	hunks := parseUnifiedDiff(diffText)
	if len(hunks) == 0 {
		return nil
	}

	// Compute max line number width (minimum 3, matching OpenCode line_number minWidth=3).
	maxNum := 1
	for _, h := range hunks {
		for _, dl := range h.lines {
			if dl.oldNum > maxNum {
				maxNum = dl.oldNum
			}
			if dl.newNum > maxNum {
				maxNum = dl.newNum
			}
		}
	}
	numW := len(strconv.Itoa(maxNum))
	if numW < 3 {
		numW = 3
	}

	lang := langFromFilePath(filePath)
	useSplit := forceSplit && innerW >= 60

	if useSplit {
		return s.renderSplitPatchDiffLocked(hunks, lang, numW, innerW, expanded, rowPrefix)
	}
	return s.renderUnifiedPatchDiffLocked(hunks, lang, numW, innerW, expanded, rowPrefix)
}

func (s *session) renderUnifiedPatchDiffLocked(hunks []diffHunk, lang string, numW, innerW int, expanded bool, rowPrefix func(bg string) string) []string {
	bg := s.theme.BackgroundPanel
	maxLines := 40
	if expanded {
		maxLines = 500
	}
	var out []string
	rendered := 0
	omitted := 0

	for hi, h := range hunks {
		if h.header != "" && hi > 0 {
			if rendered >= maxLines {
				omitted++
			} else {
				hdr := fgHex(s.theme.Info) + bgHex(bg) + sanitizeTerminalLine(h.header) + ansiReset
				out = append(out, rowPrefix(bg)+padRightBg(hdr, bg, innerW))
				rendered++
			}
		}
		for _, dl := range h.lines {
			if rendered >= maxLines {
				omitted++
				continue
			}
			rendered++
			lineBg := bg
			sign := " "
			signColor := s.theme.TextMuted
			numStr := ""
			switch dl.kind {
			case diffLineAdded:
				lineBg = s.theme.DiffAddedBg
				sign = "+"
				signColor = s.theme.DiffAdded
				numStr = fmt.Sprintf("%*d", numW, dl.newNum)
			case diffLineRemoved:
				lineBg = s.theme.DiffRemovedBg
				sign = "-"
				signColor = s.theme.DiffRemoved
				numStr = fmt.Sprintf("%*d", numW, dl.oldNum)
			default:
				numStr = fmt.Sprintf("%*d", numW, dl.newNum)
			}
			gutter := fgHex(s.theme.TextMuted) + bgHex(lineBg) + numStr + " " +
				fgHex(signColor) + bgHex(lineBg) + sign + " " + ansiReset
			codeW := innerW - numW - 3
			if codeW < 4 {
				codeW = 4
			}
			codeText := clipPlainToWidth(sanitizeTerminalLine(dl.text), codeW)
			highlighted := s.highlightCodeLineLocked(codeText, lang, lineBg)
			out = append(out, rowPrefix(lineBg)+padRightBg(gutter+highlighted, lineBg, innerW))
		}
	}
	if omitted > 0 {
		note := fgHex(s.theme.TextMuted) + bgHex(bg) + fmt.Sprintf("… %d more diff lines", omitted) + ansiReset
		out = append(out, rowPrefix(bg)+padRightBg(note, bg, innerW))
	}
	return out
}

type splitPair struct {
	left  *diffLine
	right *diffLine
}

// pairHunkLines pairs consecutive removed and added lines side-by-side for split diff view.
func pairHunkLines(lines []diffLine) []splitPair {
	var pairs []splitPair
	i := 0
	for i < len(lines) {
		if lines[i].kind == diffLineContext {
			l := lines[i]
			pairs = append(pairs, splitPair{left: &l, right: &l})
			i++
			continue
		}
		var removed []diffLine
		var added []diffLine
		for i < len(lines) && lines[i].kind == diffLineRemoved {
			removed = append(removed, lines[i])
			i++
		}
		for i < len(lines) && lines[i].kind == diffLineAdded {
			added = append(added, lines[i])
			i++
		}
		n := len(removed)
		if len(added) > n {
			n = len(added)
		}
		for k := 0; k < n; k++ {
			var p splitPair
			if k < len(removed) {
				r := removed[k]
				p.left = &r
			}
			if k < len(added) {
				a := added[k]
				p.right = &a
			}
			pairs = append(pairs, p)
		}
	}
	return pairs
}

func (s *session) renderSplitPatchDiffLocked(hunks []diffHunk, lang string, numW, innerW int, expanded bool, rowPrefix func(bg string) string) []string {
	bg := s.theme.BackgroundPanel
	maxLines := 40
	if expanded {
		maxLines = 500
	}
	// Two equal columns separated by a 1-cell divider "│".
	halfW := (innerW - 1) / 2
	rightW := innerW - 1 - halfW
	codeLeftW := halfW - numW - 3
	codeRightW := rightW - numW - 3
	if codeLeftW < 4 {
		codeLeftW = 4
	}
	if codeRightW < 4 {
		codeRightW = 4
	}

	renderHalf := func(dl *diffLine, side string, colW, codeW int) string {
		if dl == nil {
			return bgHex(bg) + strings.Repeat(" ", colW) + ansiReset
		}
		lineBg := bg
		sign := " "
		signColor := s.theme.TextMuted
		num := dl.oldNum
		if side == "right" {
			num = dl.newNum
		}
		if dl.kind == diffLineRemoved && side == "left" {
			lineBg = s.theme.DiffRemovedBg
			sign = "-"
			signColor = s.theme.DiffRemoved
		} else if dl.kind == diffLineAdded && side == "right" {
			lineBg = s.theme.DiffAddedBg
			sign = "+"
			signColor = s.theme.DiffAdded
		}
		numStr := fmt.Sprintf("%*d", numW, num)
		gutter := fgHex(s.theme.TextMuted) + bgHex(lineBg) + numStr + " " +
			fgHex(signColor) + bgHex(lineBg) + sign + " " + ansiReset
		codeText := clipPlainToWidth(sanitizeTerminalLine(dl.text), codeW)
		highlighted := s.highlightCodeLineLocked(codeText, lang, lineBg)
		return padRightBg(gutter+highlighted, lineBg, colW)
	}

	var out []string
	rendered := 0
	omitted := 0
	div := fgHex(s.theme.BorderSubtle) + bgHex(bg) + "│" + ansiReset

	for _, h := range hunks {
		if h.header != "" {
			if rendered >= maxLines {
				omitted++
			} else {
				hdr := fgHex(s.theme.Info) + bgHex(bg) + sanitizeTerminalLine(h.header) + ansiReset
				out = append(out, rowPrefix(bg)+padRightBg(hdr, bg, innerW))
				rendered++
			}
		}
		for _, pair := range pairHunkLines(h.lines) {
			if rendered >= maxLines {
				omitted++
				continue
			}
			rendered++
			leftCell := renderHalf(pair.left, "left", halfW, codeLeftW)
			rightCell := renderHalf(pair.right, "right", rightW, codeRightW)
			out = append(out, rowPrefix(bg)+leftCell+div+rightCell)
		}
	}
	if omitted > 0 {
		note := fgHex(s.theme.TextMuted) + bgHex(bg) + fmt.Sprintf("… %d more diff lines", omitted) + ansiReset
		out = append(out, rowPrefix(bg)+padRightBg(note, bg, innerW))
	}
	return out
}

// clipPlainToWidth truncates a plain string to at most maxCols display columns.
func clipPlainToWidth(s string, maxCols int) string {
	if maxCols <= 0 {
		return ""
	}
	if visibleWidth(s) <= maxCols {
		return s
	}
	return stripANSI(clipANSI(s, maxCols))
}

// isPermissionDeniedError matches OpenCode v2.4.3 InlineTool denied error patterns.
func isPermissionDeniedError(errText string) bool {
	if errText == "" {
		return false
	}
	return strings.Contains(errText, "QuestionRejectedError") ||
		strings.Contains(errText, "rejected permission") ||
		strings.Contains(errText, "permission denied by user") ||
		strings.Contains(errText, "specified a rule") ||
		strings.Contains(errText, "user dismissed")
}

// renderToolDiagnosticsLocked renders up to 3 severity-1 LSP error lines
// (`Error [line:col] message`) inside Write and Edit BlockTools.
func (s *session) renderToolDiagnosticsLocked(card fe.ToolCard, innerW int, row func(string) string) []string {
	var diags []string
	// Extract diagnostics from Arguments or Output lines matching "Error [line:col] ..."
	if card.Arguments != nil {
		if raw, ok := card.Arguments["diagnostics"]; ok {
			diags = append(diags, extractStructuredDiagnostics(raw)...)
		}
	}
	if len(diags) == 0 && card.Output != "" {
		for _, l := range strings.Split(strings.ReplaceAll(card.Output, "\r\n", "\n"), "\n") {
			t := strings.TrimSpace(stripANSI(l))
			if strings.HasPrefix(t, "Error [") && strings.Contains(t, "] ") {
				diags = append(diags, t)
				if len(diags) >= 3 {
					break
				}
			}
		}
	}
	if len(diags) == 0 {
		return nil
	}
	if len(diags) > 3 {
		diags = diags[:3]
	}
	bg := s.theme.BackgroundPanel
	out := make([]string, 0, len(diags))
	for _, d := range diags {
		out = append(out, row(fgHex(s.theme.Error)+bgHex(bg)+sanitizeSingleRow(d)+ansiReset))
	}
	return out
}

func extractStructuredDiagnostics(raw any) []string {
	var out []string
	var list []any
	switch v := raw.(type) {
	case []any:
		list = v
	case map[string]any:
		for _, entry := range v {
			if arr, ok := entry.([]any); ok {
				list = append(list, arr...)
			}
		}
	}
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		sev, _ := toInt(m["severity"])
		if sev != 1 {
			continue
		}
		msg, _ := m["message"].(string)
		if msg == "" {
			continue
		}
		line, col := 1, 1
		if rng, ok := m["range"].(map[string]any); ok {
			if st, ok := rng["start"].(map[string]any); ok {
				if l, ok := toInt(st["line"]); ok {
					line = l + 1
				}
				if c, ok := toInt(st["character"]); ok {
					col = c + 1
				}
			}
		}
		out = append(out, fmt.Sprintf("Error [%d:%d] %s", line, col, msg))
		if len(out) >= 3 {
			break
		}
	}
	return out
}

func toInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		return int(n), true
	case json.Number:
		i, err := n.Int64()
		return int(i), err == nil
	default:
		return 0, false
	}
}

// executeNestedCall represents one child tool call inside a CodeMode `execute` card.
type executeNestedCall struct {
	tool    string
	summary string
	status  string // "running" | "completed" | "error"
	input   map[string]any
}

// extractExecuteNestedCalls parses nested tool calls from card.Arguments["toolCalls"]
// or structured lines in card.Output (`› tool ...` / `✗ tool ...`).
func extractExecuteNestedCalls(card fe.ToolCard) []executeNestedCall {
	var calls []executeNestedCall
	if card.Arguments != nil {
		if raw, ok := card.Arguments["toolCalls"].([]any); ok {
			for _, item := range raw {
				m, ok := item.(map[string]any)
				if !ok {
					continue
				}
				tool, _ := m["tool"].(string)
				if tool == "" {
					tool, _ = m["name"].(string)
				}
				status, _ := m["status"].(string)
				if status == "" {
					status = "completed"
				}
				inp, _ := m["input"].(map[string]any)
				sum := tool
				if s := primitiveArgSummary(inp); s != "" {
					sum += " " + s
				}
				calls = append(calls, executeNestedCall{
					tool:    tool,
					summary: sum,
					status:  status,
					input:   inp,
				})
			}
		}
	}
	return calls
}

// primitiveArgSummary builds OpenCode's genericToolSummary / primitiveInputSummary string.
func primitiveArgSummary(input map[string]any) string {
	if len(input) == 0 {
		return ""
	}
	keys := make([]string, 0, len(input))
	for k := range input {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		v := input[k]
		switch tv := v.(type) {
		case string:
			s := strings.Join(strings.Fields(tv), " ")
			if len(s) > 40 {
				s = s[:37] + "…"
			}
			parts = append(parts, fmt.Sprintf("%s=%q", k, s))
		case float64:
			parts = append(parts, fmt.Sprintf("%s=%v", k, tv))
		case int:
			parts = append(parts, fmt.Sprintf("%s=%d", k, tv))
		case bool:
			parts = append(parts, fmt.Sprintf("%s=%v", k, tv))
		}
		if len(parts) >= 3 {
			break
		}
	}
	return strings.Join(parts, " ")
}

// countMatchesFromOutput counts non-empty result lines for Glob/Grep match count display.
func countMatchesFromOutput(output string) int {
	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return 0
	}
	// If output starts with "No matches" or "0 matches", return 0.
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "no ") || strings.HasPrefix(lower, "0 ") {
		return 0
	}
	n := 0
	for _, l := range strings.Split(strings.ReplaceAll(trimmed, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(l) != "" {
			n++
		}
	}
	return n
}

// renderEnhancedToolCardLocked renders all 17 OpenCode v2.4.3 tool part renderers
// with exact upstream icons, spinners, denied strikethrough, split/unified PatchDiff
// with line numbers & syntax highlighting, Write line-numbered code body, Execute
// nested calls + error preview + PatchedFiles, Question Q&A summary, TodoWrite
// styled items, Read :offset-end + loaded instructions, Glob/Grep path + match count,
// Subagent continuation + model, and GenericTool arg summary + expand.
func (s *session) renderEnhancedToolCardLocked(nodeID string, card fe.ToolCard, width int) []string {
	name := strings.ToLower(strings.TrimSpace(card.Name))
	argStr := func(keys ...string) string {
		if card.Arguments == nil {
			return ""
		}
		for _, k := range keys {
			if v, ok := card.Arguments[k]; ok {
				if str, ok := v.(string); ok && str != "" {
					return str
				}
			}
		}
		return ""
	}
	argInt := func(keys ...string) (int, bool) {
		if card.Arguments == nil {
			return 0, false
		}
		for _, k := range keys {
			if v, ok := card.Arguments[k]; ok {
				if n, ok := toInt(v); ok {
					return n, true
				}
			}
		}
		return 0, false
	}

	isRunning := card.Status == fe.ToolRunning || card.Status == fe.ToolPending
	isError := card.Status == fe.ToolError
	errText := ""
	if isError {
		errText = strings.TrimSpace(stripANSI(card.Output))
	}
	denied := isError && isPermissionDeniedError(errText)
	failed := isError && !denied
	expanded := card.Expanded || s.expandedToolIDs[nodeID]
	spinGlyph := blockSpinnerFrames[s.spinFrame%len(blockSpinnerFrames)]

	renderInline := func(icon, label, pending string, showSpinner bool) []string {
		fg := s.theme.TextMuted
		if failed {
			fg = s.theme.Error
		} else if card.WaitingForPermission {
			fg = s.theme.Warning
		}
		prefix := icon + " "
		if showSpinner {
			prefix = spinGlyph + " "
		}
		body := label
		if body == "" {
			body = pending
		}
		var line string
		if denied {
			// ANSI strikethrough (\x1b[9m) for denied inline tools, matching OpenCode InlineToolRow.
			line = fgHex(s.theme.TextMuted) + "\x1b[9m" + prefix + sanitizeSingleRow(body) + ansiReset
		} else {
			line = fgHex(fg) + prefix + sanitizeSingleRow(body) + ansiReset
		}
		out := []string{clipANSI("   "+line, width)}
		if failed && errText != "" && expanded {
			for _, el := range strings.Split(strings.ReplaceAll(errText, "\r\n", "\n"), "\n") {
				if strings.TrimSpace(el) != "" {
					out = append(out, clipANSI("     "+styleFg(s.theme.Error, sanitizeTerminalLine(el)), width))
				}
			}
		}
		return out
	}

	// BlockTool helper matching OpenCode v2.4.3 BlockTool (left ┃ border, BackgroundPanel, paddingLeft=2, paddingTop/Bottom=1).
	bg := s.theme.BackgroundPanel
	borderColor := s.theme.Border
	if isError {
		borderColor = s.theme.Error
	} else if card.WaitingForPermission {
		borderColor = s.theme.Warning
	}
	innerW := width - 3
	if innerW < 8 {
		innerW = 8
	}
	bar := fgHex(borderColor) + bgHex(bg) + "┃" + ansiReset
	row := func(content string) string {
		return bar + bgHex(bg) + "  " + ansiReset + padRightBg(content, bg, innerW)
	}
	rowWithBg := func(lineBg string) string {
		return fgHex(borderColor) + bgHex(bg) + "┃" + ansiReset + bgHex(bg) + "  " + ansiReset
	}
	switch name {
	case "read":
		p := argStr("filePath", "path", "file_path")
		if p == "" {
			p = strings.TrimPrefix(card.Header, "read ")
		}
		label := "Read " + p
		off, hasOff := argInt("offset")
		lim, hasLim := argInt("limit")
		if hasOff || hasLim {
			start := off
			if start <= 0 {
				start = 1
			}
			if hasLim && lim > 0 {
				label += fmt.Sprintf(":%d-%d", start, start+lim-1)
			} else {
				label += fmt.Sprintf(":%d-", start)
			}
		}
		out := renderInline("→", label, "Reading file…", isRunning)
		// Render auto-loaded instructions rows (`↳ Loaded <filepath>`) if present.
		if card.Arguments != nil {
			if loaded, ok := card.Arguments["loaded"].([]any); ok {
				for _, item := range loaded {
					if fp, ok := item.(string); ok && fp != "" {
						out = append(out, clipANSI("      "+styleFg(s.theme.TextMuted, "↳ Loaded "+sanitizeSingleRow(fp)), width))
					}
				}
			}
		}
		return out

	case "glob":
		pat := argStr("pattern")
		dir := argStr("path")
		label := fmt.Sprintf("Glob %q", pat)
		if dir != "" {
			label += " in " + dir
		}
		if card.Status == fe.ToolDone {
			if cnt, ok := argInt("count"); ok {
				unit := "matches"
				if cnt == 1 {
					unit = "match"
				}
				label += fmt.Sprintf(" (%d %s)", cnt, unit)
			} else if cnt := countMatchesFromOutput(card.Output); cnt > 0 {
				unit := "matches"
				if cnt == 1 {
					unit = "match"
				}
				label += fmt.Sprintf(" (%d %s)", cnt, unit)
			}
		}
		return renderInline("✱", label, "Finding files…", isRunning)

	case "grep":
		pat := argStr("pattern")
		dir := argStr("path")
		label := fmt.Sprintf("Grep %q", pat)
		if dir != "" {
			label += " in " + dir
		}
		if card.Status == fe.ToolDone {
			if cnt, ok := argInt("matches", "count"); ok {
				unit := "matches"
				if cnt == 1 {
					unit = "match"
				}
				label += fmt.Sprintf(" (%d %s)", cnt, unit)
			} else if cnt := countMatchesFromOutput(card.Output); cnt > 0 {
				unit := "matches"
				if cnt == 1 {
					unit = "match"
				}
				label += fmt.Sprintf(" (%d %s)", cnt, unit)
			}
		}
		return renderInline("✱", label, "Searching content…", isRunning)

	case "skill":
		sn := argStr("id", "name", "skill")
		label := ""
		if sn != "" {
			label = fmt.Sprintf("Skill %q", sn)
		}
		return renderInline("→", label, "Loading skill…", isRunning)

	case "webfetch":
		u := argStr("url")
		label := ""
		if u != "" {
			label = "WebFetch " + u
		}
		return renderInline("%", label, "Fetching from the web…", isRunning)

	case "websearch":
		q := argStr("query", "q")
		prov := argStr("provider")
		label := ""
		if q != "" {
			if prov != "" {
				label = fmt.Sprintf("Web Search via %s %q", prov, q)
			} else {
				label = fmt.Sprintf("Web Search %q", q)
			}
		}
		return renderInline("◈", label, "Searching web…", isRunning)

	case "subagent", "task":
		agent := argStr("agent", "subagent_type", "type")
		if agent == "" {
			agent = "General"
		} else {
			agent = strings.ToUpper(agent[:1]) + agent[1:]
		}
		desc := argStr("description", "prompt")
		if desc == "" {
			desc = "Subagent"
		}
		model := argStr("model")
		cont := argStr("sessionID", "sessionId") != ""
		icon := "│"
		if cont {
			icon = "↳"
		} else if card.Status == fe.ToolDone {
			icon = "✓"
		}
		prefix := agent + " Subagent"
		if cont {
			prefix = "Continue subagent"
		}
		label := prefix + " — " + desc
		if model != "" {
			label += " · " + model
		}
		return renderInline(icon, label, "Delegating…", isRunning)

	case "question":
		// If completed with Q&A output, render BlockTool "# Questions" showing Q & A.
		if card.Status == fe.ToolDone && card.Output != "" {
			var out []string
			out = append(out, row(""))
			out = append(out, row(fgHex(s.theme.TextMuted)+bgHex(bg)+"# Questions"+ansiReset))
			raw := strings.TrimSpace(strings.ReplaceAll(card.Output, "\r\n", "\n"))
			// Parse upstream format: `User has answered your questions: "Q1"="A1", "Q2"="A2". ...`
			if idx := strings.Index(raw, `User has answered your questions: `); idx >= 0 {
				rest := raw[idx+len(`User has answered your questions: `):]
				if dot := strings.Index(rest, `. You can now`); dot >= 0 {
					rest = rest[:dot]
				}
				pairs := parseQuotedQAPairs(rest)
				for _, pair := range pairs {
					out = append(out, row(""))
					out = append(out, row(fgHex(s.theme.TextMuted)+bgHex(bg)+sanitizeTerminalLine(pair[0])+ansiReset))
					out = append(out, row(fgHex(s.theme.Text)+bgHex(bg)+sanitizeTerminalLine(pair[1])+ansiReset))
				}
				out = append(out, row(""))
				return out
			}
			for _, ql := range strings.Split(raw, "\n") {
				t := strings.TrimSpace(ql)
				if t == "" {
					continue
				}
				if strings.HasPrefix(t, "Q:") || strings.HasPrefix(t, "?") {
					out = append(out, row(fgHex(s.theme.TextMuted)+bgHex(bg)+sanitizeTerminalLine(t)+ansiReset))
				} else {
					out = append(out, row(fgHex(s.theme.Text)+bgHex(bg)+sanitizeTerminalLine(t)+ansiReset))
				}
			}
			out = append(out, row(""))
			return out
		}
		cnt := 1
		if card.Arguments != nil {
			if qs, ok := card.Arguments["questions"].([]any); ok && len(qs) > 0 {
				cnt = len(qs)
			}
		}
		unit := "questions"
		if cnt == 1 {
			unit = "question"
		}
		return renderInline("→", fmt.Sprintf("Asked %d %s", cnt, unit), "Asking questions…", false)

	case "shell", "bash":
		cmd := argStr("command")
		if cmd == "" {
			cmd = strings.TrimPrefix(card.Header, "$ ")
		}
		workdir := argStr("workdir", "cwd")
		prefix := ""
		if workdir != "" && workdir != "." {
			prefix = "cd " + workdir + " && "
		}
		var out []string
		if cmd == "" {
			hdr := "Writing command…"
			if isRunning {
				hdr = spinGlyph + " " + hdr
			}
			out = append(out, row(fgHex(s.theme.TextMuted)+bgHex(bg)+hdr+ansiReset))
		} else if isRunning {
			out = append(out, row(""))
			out = append(out, row(fgHex(s.theme.Primary)+bgHex(bg)+spinGlyph+" "+fgHex(s.theme.Text)+sanitizeSingleRow(prefix+cmd)+ansiReset))
			out = append(out, row(""))
		} else {
			// Upstream routes/session/index.tsx:3307-3352 + collapse-tool-output.ts:26-95:
			// BlockTool adds top/bottom blank padding rows, 1 blank row between `$ cmd` and output,
			// and collapses >8 output lines to `(<N> earlier lines)` + last 7 lines.
			out = append(out, row(""))
			out = append(out, row(fgHex(s.theme.Primary)+bgHex(bg)+"$ "+fgHex(s.theme.Text)+sanitizeSingleRow(prefix+cmd)+ansiReset))
		}
		if card.Output != "" {
			lines := strings.Split(strings.TrimRight(strings.ReplaceAll(card.Output, "\r\n", "\n"), "\n"), "\n")
			if !isRunning {
				out = append(out, row(""))
			}
			const maxOutLines = 8 // maxLines(10) - commandLines(1) - gap(1)
			if !expanded && len(lines) > maxOutLines {
				earlier := len(lines) - (maxOutLines - 1)
				unit := "lines"
				if earlier == 1 {
					unit = "line"
				}
				out = append(out, row(fgHex(s.theme.TextMuted)+bgHex(bg)+fmt.Sprintf("(%d earlier %s)", earlier, unit)+ansiReset))
				for _, l := range lines[len(lines)-(maxOutLines-1):] {
					out = append(out, row(fgHex(s.theme.TextMuted)+bgHex(bg)+sanitizeTerminalLine(l)+ansiReset))
				}
			} else {
				for _, l := range lines {
					out = append(out, row(fgHex(s.theme.TextMuted)+bgHex(bg)+sanitizeTerminalLine(l)+ansiReset))
				}
			}
		}
		if !isRunning && cmd != "" {
			out = append(out, row(""), "")
		}
		if card.Arguments != nil {
			if bgFlag, ok := card.Arguments["background"].(bool); ok && bgFlag {
				out = append(out, row(fgHex(s.theme.TextMuted)+bgHex(s.theme.BackgroundElement)+" Background "+ansiReset))
			}
		}
		return out

	case "write":
		p := argStr("filePath", "path", "file_path")
		if isRunning {
			label := ""
			if p != "" {
				label = "Write " + p
			}
			return renderInline("←", label, "Preparing write…", true)
		}
		var out []string
		out = append(out, row(fgHex(s.theme.Success)+bgHex(bg)+"# Wrote "+fgHex(s.theme.Text)+sanitizeSingleRow(p)+ansiReset))
		content := argStr("content")
		if content != "" {
			lang := langFromFilePath(p)
			lines := strings.Split(strings.TrimRight(strings.ReplaceAll(content, "\r\n", "\n"), "\n"), "\n")
			numW := len(strconv.Itoa(len(lines)))
			if numW < 3 {
				numW = 3
			}
			limit := 30
			if expanded {
				limit = len(lines)
			}
			codeW := innerW - numW - 2
			if codeW < 4 {
				codeW = 4
			}
			for i, l := range lines {
				if i >= limit {
					out = append(out, row(fgHex(s.theme.TextMuted)+bgHex(bg)+fmt.Sprintf("… %d more lines", len(lines)-limit)+ansiReset))
					break
				}
				gutter := fgHex(s.theme.TextMuted) + bgHex(bg) + fmt.Sprintf("%*d ", numW, i+1) + ansiReset
				highlighted := s.highlightCodeLineLocked(clipPlainToWidth(sanitizeTerminalLine(l), codeW), lang, bg)
				out = append(out, row(gutter+highlighted))
			}
		}
		out = append(out, s.renderToolDiagnosticsLocked(card, innerW, row)...)
		return out

	case "edit":
		p := argStr("filePath", "path", "file_path")
		if p == "" && card.Diff != nil {
			p = card.Diff.Path
		}
		var out []string
		if p == "" {
			hdr := "# Preparing edit…"
			if isRunning {
				hdr = spinGlyph + " Preparing edit…"
			}
			out = append(out, row(fgHex(s.theme.TextMuted)+bgHex(bg)+hdr+ansiReset))
			return out
		}
		displayPath := p
		if footer, ok := s.findFooterLocked(); ok && footer.Cwd != "" {
			if rel, err := filepath.Rel(footer.Cwd, p); err == nil && !strings.HasPrefix(rel, "..") {
				displayPath = rel
			}
		}
		hdrPrefix := "← Edit "
		if isRunning {
			hdrPrefix = spinGlyph + " Edit "
		}
		out = append(out, row(""))
		out = append(out, row(fgHex(s.theme.Secondary)+bgHex(bg)+hdrPrefix+fgHex(s.theme.Text)+sanitizeSingleRow(displayPath)+ansiReset))
		diffText := ""
		if card.Diff != nil {
			diffText = card.Diff.Text
		} else if card.Output != "" {
			diffText = card.Output
		}
		if diffText != "" {
			out = append(out, row(""))
			// OpenCode auto split diff when terminal width > 120 (or user configured split).
			useSplit := s.diffViewMode == "split" || (s.diffViewMode != "unified" && s.cols > 120)
			out = append(out, s.renderPatchDiffLocked(diffText, p, innerW, useSplit, expanded, rowWithBg)...)
		}
		out = append(out, s.renderToolDiagnosticsLocked(card, innerW, row)...)
		out = append(out, row(""))
		return out

	case "patch", "apply_patch":
		diffText := ""
		if card.Diff != nil {
			diffText = card.Diff.Text
		} else if patchArg := argStr("patchText", "patch"); patchArg != "" {
			diffText = patchArg
		} else if card.Output != "" {
			diffText = card.Output
		}
		files := splitMultiFilePatch(diffText)
		if len(files) > 0 {
			useSplit := s.diffViewMode == "split" || (s.diffViewMode != "unified" && s.cols > 120)
			var out []string
			for fi, pf := range files {
				if fi > 0 {
					out = append(out, "")
				}
				label := "← Edit "
				labelColor := s.theme.Secondary
				switch pf.kind {
				case "add":
					label = "# Created "
					labelColor = s.theme.Success
				case "delete":
					label = "# Deleted "
					labelColor = s.theme.Error
				}
				displayPath := pf.path
				if footer, ok := s.findFooterLocked(); ok && footer.Cwd != "" {
					if rel, err := filepath.Rel(footer.Cwd, pf.path); err == nil && !strings.HasPrefix(rel, "..") {
						displayPath = rel
					}
				}
				out = append(out, row(""))
				out = append(out, row(fgHex(labelColor)+bgHex(bg)+label+fgHex(s.theme.Text)+sanitizeSingleRow(displayPath)+ansiReset))
				if pf.kind != "delete" && strings.Contains(pf.patch, "@@") {
					out = append(out, row(""))
					out = append(out, s.renderPatchDiffLocked(pf.patch, pf.path, innerW, useSplit, expanded, rowWithBg)...)
				} else if pf.additions > 0 || pf.deletions > 0 {
					var parts []string
					if pf.additions > 0 {
						parts = append(parts, fgHex(s.theme.DiffAdded)+bgHex(bg)+fmt.Sprintf("+%d", pf.additions)+ansiReset)
					}
					if pf.deletions > 0 {
						parts = append(parts, fgHex(s.theme.DiffRemoved)+bgHex(bg)+fmt.Sprintf("-%d", pf.deletions)+ansiReset)
					}
					unit := " lines"
					if pf.additions+pf.deletions == 1 {
						unit = " line"
					}
					out = append(out, row(strings.Join(parts, bgHex(bg)+" ")+fgHex(s.theme.TextMuted)+bgHex(bg)+unit+ansiReset))
				}
				out = append(out, row(""))
			}
			return out
		}
		hdr := "Patching"
		if isError {
			hdr = "# Patch failed"
		} else if isRunning {
			hdr = spinGlyph + " Patching"
		} else {
			hdr = "← Patch"
		}
		out := []string{row(fgHex(s.theme.Secondary) + bgHex(bg) + hdr + ansiReset)}
		if diffText != "" {
			useSplit := s.diffViewMode == "split" || (s.diffViewMode != "unified" && s.cols > 120)
			out = append(out, s.renderPatchDiffLocked(diffText, "", innerW, useSplit, expanded, rowWithBg)...)
		}
		return out

	case "execute":
		icon := "│"
		if isError {
			icon = "✗"
		} else if card.Status == fe.ToolDone {
			icon = "✓"
		}
		out := renderInline(icon, "execute", "execute", isRunning)
		// Render nested ExecuteCallView rows (`› <summary>` / `✗ <summary>`).
		nested := extractExecuteNestedCalls(card)
		for _, nc := range nested {
			ncIcon := "›"
			ncColor := s.theme.TextMuted
			if nc.status == "error" {
				ncIcon = "✗"
				ncColor = s.theme.Error
			}
			out = append(out, clipANSI("      "+styleFg(ncColor, ncIcon+" "+sanitizeSingleRow(nc.summary)), width))
		}
		// On runtime error, show 4-line error preview prefixed with `↳ `.
		if isError && errText != "" {
			errLines := strings.Split(strings.ReplaceAll(errText, "\r\n", "\n"), "\n")
			if len(errLines) > 4 {
				errLines = errLines[:4]
			}
			for idx, el := range errLines {
				pfx := "  "
				if idx == 0 {
					pfx = "↳ "
				}
				out = append(out, clipANSI("      "+styleFg(s.theme.Error, pfx+sanitizeTerminalLine(el)), width))
			}
		}
		return out

	case "todowrite":
		if card.Status == fe.ToolDone && card.Output != "" {
			lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(card.Output, "\r\n", "\n")), "\n")
			if len(lines) > 0 && strings.TrimSpace(lines[0]) != "" {
				out := []string{row(fgHex(s.theme.TextMuted) + bgHex(bg) + "# Todos" + ansiReset)}
				for _, tl := range lines {
					t := strings.TrimSpace(tl)
					if t == "" {
						continue
					}
					itemColor := s.theme.Text
					if strings.HasPrefix(t, "[x]") || strings.HasPrefix(t, "✓") {
						itemColor = s.theme.TextMuted
					} else if strings.HasPrefix(t, "[•]") || strings.HasPrefix(t, "◐") {
						itemColor = s.theme.Warning
					}
					out = append(out, row(fgHex(itemColor)+bgHex(bg)+sanitizeTerminalLine(t)+ansiReset))
				}
				return out
			}
		}
		msg := "Cleared todos"
		if isError {
			msg = "Todo update failed"
		}
		return renderInline("⚙", msg, "Updating todos…", isRunning)

	default:
		// GenericTool: inline `✓/✗ <tool> <arg summary>` with click-to-expand input & output.
		icon := "✓"
		if isError {
			icon = "✗"
		}
		sum := card.Name
		if s := primitiveArgSummary(card.Arguments); s != "" {
			sum += " " + s
		}
		out := renderInline(icon, sum, card.Name, isRunning)
		if expanded {
			if len(card.Arguments) > 0 {
				keys := make([]string, 0, len(card.Arguments))
				for k := range card.Arguments {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				for _, k := range keys {
					v := card.Arguments[k]
					vs := ""
					if sv, ok := v.(string); ok {
						vs = sv
					} else if b, err := json.Marshal(v); err == nil {
						vs = string(b)
					}
					out = append(out, clipANSI("     "+styleFg(s.theme.TextMuted, k+": ")+styleFg(s.theme.Text, sanitizeSingleRow(vs)), width))
				}
			}
			if card.Output != "" {
				out = append(out, clipANSI("     "+styleFg(s.theme.TextMuted, "output: ")+styleFg(s.theme.Text, sanitizeSingleRow(card.Output)), width))
			}
		}
		return out
	}
}

// parseQuotedQAPairs parses `"Q1"="A1", "Q2"="A2"` from question tool output.
func parseQuotedQAPairs(s string) [][2]string {
	var pairs [][2]string
	for len(s) > 0 {
		qStart := strings.IndexByte(s, '"')
		if qStart < 0 {
			break
		}
		s = s[qStart+1:]
		qEnd := strings.Index(s, `"="`)
		if qEnd < 0 {
			break
		}
		q := s[:qEnd]
		s = s[qEnd+3:]
		aEnd := strings.IndexByte(s, '"')
		if aEnd < 0 {
			pairs = append(pairs, [2]string{q, s})
			break
		}
		a := s[:aEnd]
		pairs = append(pairs, [2]string{q, a})
		s = s[aEnd+1:]
	}
	return pairs
}
