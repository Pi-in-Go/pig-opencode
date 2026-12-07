package frontend

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	fe "github.com/MichaelKinsy/PiG/extensions/sdk/frontend"
	"github.com/MichaelKinsy/PiG/extensions/sdk/tui"
)

// Attachment bounds matching packages/tui/src/component/prompt/local-attachment.ts.
const (
	MaxPastedFilepaths      = 32
	MaxLocalAttachmentBytes = 20 * 1024 * 1024 // 20 MiB

	// Paste summary chip thresholds matching packages/tui/src/component/prompt/index.tsx.
	PasteSummaryMinLines = 3
	PasteSummaryMinChars = 150

	// Interrupt arm window matching packages/tui/src/component/prompt/index.tsx.
	InterruptArmWindow = 5 * time.Second
)

// ChipKind distinguishes virtual extmark chips inside the prompt composer.
type ChipKind string

const (
	ChipFile   ChipKind = "file"
	ChipAgent  ChipKind = "agent"
	ChipSkill  ChipKind = "skill"
	ChipImage  ChipKind = "image"
	ChipPDF    ChipKind = "pdf"
	ChipPasted ChipKind = "pasted"
)

// PromptChip is a virtual extmark chip tracked inside the composer text.
type PromptChip struct {
	ID       int
	Kind     ChipKind
	Start    int    // rune offset in composer text
	End      int    // exclusive rune offset in composer text
	Label    string // visible chip text e.g. "@foo.go#10-20", "[Image 1]", "[Pasted ~5 lines]"
	Content  string // expanded payload for pasted/SVG chips or URI for binary attachments
	Filename string
	Mime     string
	Path     string
}

// StashEntry is a saved prompt draft in the persistent stash stack.
type StashEntry struct {
	Text      string
	Mode      string // "normal" | "shell"
	Chips     []PromptChip
	Timestamp time.Time
}

// DraftEntry preserves an unsent prompt per session tab across tab switches.
type DraftEntry struct {
	Text   string
	Mode   string
	Chips  []PromptChip
	Cursor int
}

// PastedAttachment represents a resolved local file from a terminal paste.
type PastedAttachment struct {
	Kind     string // "image" | "pdf" | "svg"
	Mime     string
	Filename string
	Path     string
	URI      string // data:<mime>;base64,... for binary
	Text     string // UTF-8 text for SVG
}

var attachmentMimeByExt = map[string]string{
	".avif": "image/avif",
	".gif":  "image/gif",
	".jpeg": "image/jpeg",
	".jpg":  "image/jpeg",
	".pdf":  "application/pdf",
	".png":  "image/png",
	".svg":  "image/svg+xml",
	".webp": "image/webp",
}

// NormalizePastedFilepath strips surrounding quotes, decodes file:// URLs,
// and unescapes POSIX backslashes (matches local-attachment.ts:normalizePastedFilepath).
func NormalizePastedFilepath(value, platform string) string {
	raw := strings.Trim(strings.TrimSpace(value), `"'`)
	if decoded, ok := decodeFileURL(raw, platform); ok {
		return decoded
	}
	if platform == "windows" || platform == "win32" {
		return raw
	}
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\\' && i+1 < len(raw) {
			i++
			b.WriteByte(raw[i])
			continue
		}
		b.WriteByte(raw[i])
	}
	return b.String()
}

var encodedSlashRE = regexp.MustCompile(`(?i)%2f|%5c`)

func decodeFileURL(value, platform string) (string, bool) {
	if !strings.HasPrefix(value, "file://") {
		return "", false
	}
	u, err := url.Parse(value)
	if err != nil {
		return "", false
	}
	if encodedSlashRE.MatchString(u.EscapedPath()) {
		return "", false
	}
	pathname, err := url.PathUnescape(u.EscapedPath())
	if err != nil {
		return "", false
	}
	isWin := platform == "windows" || platform == "win32"
	if !isWin {
		if u.Hostname() != "" && u.Hostname() != "localhost" {
			return "", false
		}
		return pathname, true
	}
	local := pathname
	if len(local) >= 3 && local[0] == '/' && local[2] == ':' {
		local = local[1:]
	}
	local = strings.ReplaceAll(local, "/", `\`)
	if u.Hostname() != "" && u.Hostname() != "localhost" {
		return `\\` + u.Hostname() + local, true
	}
	return local, true
}

// ParsePastedFilepaths splits multi-file pastes (respecting quotes, POSIX escapes,
// and ignoring `#` comment lines in `file://` lists). Returns nil if > MaxPastedFilepaths.
func ParsePastedFilepaths(value, platform string) []string {
	input := value
	if strings.Contains(input, "file://") {
		lines := strings.Split(strings.ReplaceAll(input, "\r\n", "\n"), "\n")
		var kept []string
		for _, l := range lines {
			if !strings.HasPrefix(strings.TrimLeft(l, " \t"), "#") {
				kept = append(kept, l)
			}
		}
		input = strings.Join(kept, "\n")
	}
	isWin := platform == "windows" || platform == "win32"
	var result []string
	var cur strings.Builder
	var quote byte
	push := func() {
		if cur.Len() == 0 {
			return
		}
		tok := cur.String()
		cur.Reset()
		if dec, ok := decodeFileURL(tok, platform); ok {
			result = append(result, dec)
		} else {
			result = append(result, tok)
		}
	}
	for i := 0; i < len(input); i++ {
		ch := input[i]
		if quote != 0 {
			if ch == quote {
				quote = 0
				continue
			}
			if ch == '\\' && !isWin && quote == '"' && i+1 < len(input) {
				i++
				cur.WriteByte(input[i])
				continue
			}
			cur.WriteByte(ch)
			continue
		}
		if ch == '\'' || ch == '"' {
			quote = ch
			continue
		}
		if ch == '\\' && !isWin && i+1 < len(input) {
			i++
			cur.WriteByte(input[i])
			continue
		}
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' {
			push()
			if len(result) > MaxPastedFilepaths {
				return nil
			}
			continue
		}
		cur.WriteByte(ch)
	}
	push()
	if len(result) > MaxPastedFilepaths {
		return nil
	}
	return result
}

// ResolvePastedAttachments checks whether pasted text refers to 1..32 local image/PDF/SVG files
// within MaxLocalAttachmentBytes total budget.
func ResolvePastedAttachments(text string) []PastedAttachment {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil
	}
	platform := runtime.GOOS
	fp := NormalizePastedFilepath(trimmed, platform)
	if strings.HasPrefix(fp, "http://") || strings.HasPrefix(fp, "https://") {
		return nil
	}
	if att, ok := readSingleLocalAttachment(fp, MaxLocalAttachmentBytes); ok {
		return []PastedAttachment{att}
	}
	paths := ParsePastedFilepaths(trimmed, platform)
	if len(paths) <= 1 {
		return nil
	}
	remaining := MaxLocalAttachmentBytes
	var out []PastedAttachment
	for _, p := range paths {
		att, ok := readSingleLocalAttachment(p, remaining)
		if !ok {
			return nil
		}
		if att.Kind == "svg" {
			remaining -= len(att.Text)
		} else {
			remaining -= len(att.URI) * 3 / 4
		}
		if remaining < 0 {
			return nil
		}
		out = append(out, att)
	}
	return out
}

func readSingleLocalAttachment(filePath string, maxBytes int) (PastedAttachment, bool) {
	ext := strings.ToLower(filepath.Ext(filePath))
	mime, known := attachmentMimeByExt[ext]
	if !known {
		return PastedAttachment{}, false
	}
	info, err := os.Stat(filePath)
	if err != nil || info.IsDir() || info.Size() > int64(maxBytes) {
		return PastedAttachment{}, false
	}
	f, err := os.Open(filePath)
	if err != nil {
		return PastedAttachment{}, false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(maxBytes)+1))
	if err != nil || len(data) > maxBytes {
		return PastedAttachment{}, false
	}
	abs, _ := filepath.Abs(filePath)
	name := filepath.Base(filePath)
	if mime == "image/svg+xml" {
		return PastedAttachment{
			Kind:     "svg",
			Mime:     mime,
			Filename: name,
			Path:     abs,
			Text:     string(data),
		}, true
	}
	kind := "image"
	if mime == "application/pdf" {
		kind = "pdf"
	}
	return PastedAttachment{
		Kind:     kind,
		Mime:     mime,
		Filename: name,
		Path:     abs,
		URI:      "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data),
	}, true
}

// ReferenceMention represents a parsed `@` mention with optional `#start-end` line range.
type ReferenceMention struct {
	Raw       string
	Target    string
	StartLine int
	EndLine   int
	HasRange  bool
}

var refLineRangeRE = regexp.MustCompile(`^(.+?)#(\d+)(?:-(\d+))?$`)

// ParseReferenceMention parses `@path#10-20`, `@path#10`, `@skill`, or `@agent`.
func ParseReferenceMention(token string) ReferenceMention {
	raw := strings.TrimPrefix(strings.TrimSpace(token), "@")
	if m := refLineRangeRE.FindStringSubmatch(raw); m != nil {
		start, _ := strconv.Atoi(m[2])
		end := start
		if m[3] != "" {
			end, _ = strconv.Atoi(m[3])
		}
		return ReferenceMention{
			Raw:       token,
			Target:    m[1],
			StartLine: start,
			EndLine:   end,
			HasRange:  true,
		}
	}
	return ReferenceMention{Raw: token, Target: raw}
}

// IsBareExitWord matches upstream bare exit words (`exit`, `quit`, `:q`).
func IsBareExitWord(text string) bool {
	switch strings.TrimSpace(text) {
	case "exit", "quit", ":q":
		return true
	default:
		return false
	}
}

// promptState holds interactive composer state: extmark chips, two-press interrupt arm,
// paste summary/expansion tracking, stash stack, and per-tab draft persistence.
type promptState struct {
	Chips        []PromptChip
	nextChipID   int
	imageCounter int
	pdfCounter   int

	// Two-press Escape interrupt state (5s arm window).
	InterruptArmedAt time.Time

	// Last pasted content for immediate re-paste expansion.
	LastPasteChipID  int
	LastPasteContent string
	// Persistent prompt stash stack, per-tab in-memory drafts, structured prompt history, and /cd recents.
	Stash     []StashEntry
	Drafts    map[string]DraftEntry
	History   PromptHistory
	CDRecents []string

	// Bracketed paste accumulator (`\x1b[200~` ... `\x1b[201~`).
	inPaste  bool
	pasteBuf strings.Builder
}

func newPromptState() *promptState {
	return &promptState{
		Drafts: make(map[string]DraftEntry),
	}
}

func (s *session) ensurePromptLocked() *promptState {
	if s.prompt == nil {
		s.prompt = newPromptState()
	}
	return s.prompt
}

// IsInterruptArmed reports whether Escape was pressed within InterruptArmWindow.
func (p *promptState) IsInterruptArmed(now time.Time) bool {
	if p == nil || p.InterruptArmedAt.IsZero() {
		return false
	}
	if now.Sub(p.InterruptArmedAt) > InterruptArmWindow {
		p.InterruptArmedAt = time.Time{}
		return false
	}
	return true
}

// ArmOrConfirmInterrupt implements upstream's two-press Escape interrupt (5s window).
// First press arms and returns false; second press within 5s disarms and returns true.
func (p *promptState) ArmOrConfirmInterrupt(now time.Time) (confirmed bool) {
	if p.IsInterruptArmed(now) {
		p.InterruptArmedAt = time.Time{}
		return true
	}
	p.InterruptArmedAt = now
	return false
}

// AddChip inserts a virtual extmark chip at rune offset start.
func (p *promptState) AddChip(kind ChipKind, start int, label, content, filename, mime, filePath string) PromptChip {
	p.nextChipID++
	rs := []rune(label)
	chip := PromptChip{
		ID:       p.nextChipID,
		Kind:     kind,
		Start:    start,
		End:      start + len(rs),
		Label:    label,
		Content:  content,
		Filename: filename,
		Mime:     mime,
		Path:     filePath,
	}
	p.Chips = append(p.Chips, chip)
	return chip
}

// SyncChipsOnEdit updates chip offsets when text changes, dropping any chip whose span was altered.
func (p *promptState) SyncChipsOnEdit(newText string) {
	rs := []rune(newText)
	kept := p.Chips[:0]
	for _, c := range p.Chips {
		if c.Start >= 0 && c.End <= len(rs) && string(rs[c.Start:c.End]) == c.Label {
			kept = append(kept, c)
		}
	}
	p.Chips = kept
}

// DeleteChipAtBackspace checks if cursorRune sits immediately after a virtual chip;
// if so, removes it atomically and returns the chip's [start, end) rune range.
func (p *promptState) DeleteChipAtBackspace(cursorRune int) (start, end int, ok bool) {
	for i, c := range p.Chips {
		if c.End == cursorRune {
			p.Chips = append(p.Chips[:i], p.Chips[i+1:]...)
			return c.Start, c.End, true
		}
	}
	return 0, 0, false
}

// ExpandPastedChips replaces all ChipPasted labels in text with their full Content.
func (p *promptState) ExpandPastedChips(text string) string {
	out := text
	for _, c := range p.Chips {
		if c.Kind == ChipPasted && c.Label != "" {
			out = strings.Replace(out, c.Label, c.Content, 1)
		}
	}
	return out
}

// ProcessPaste normalizes pasted text (strip ANSI, CRLF->LF), checks local attachments,
// and summarizes large pastes (>=3 lines or >150 chars) as `[Pasted ~N lines]`.
// Re-pasting identical content immediately after a summary chip expands it inline.
func (p *promptState) ProcessPaste(raw string, currentText string, cursorRune int) (insertText string, replaceStart, replaceEnd int, hasReplace bool) {
	clean := stripANSI(raw)
	clean = strings.ReplaceAll(clean, "\r\n", "\n")
	clean = strings.ReplaceAll(clean, "\r", "\n")

	// Local file attachments (images, PDF, SVG).
	if atts := ResolvePastedAttachments(clean); len(atts) > 0 {
		var labels []string
		pos := cursorRune
		for _, att := range atts {
			var label string
			var kind ChipKind
			content := att.URI
			switch att.Kind {
			case "image":
				p.imageCounter++
				label = fmt.Sprintf("[Image %d]", p.imageCounter)
				kind = ChipImage
			case "pdf":
				p.pdfCounter++
				label = fmt.Sprintf("[PDF %d]", p.pdfCounter)
				kind = ChipPDF
			case "svg":
				label = fmt.Sprintf("[SVG: %s]", att.Filename)
				kind = ChipPasted
				content = att.Text
			}
			p.AddChip(kind, pos, label, content, att.Filename, att.Mime, att.Path)
			labels = append(labels, label)
			pos += len([]rune(label)) + 1
		}
		return strings.Join(labels, " ") + " ", 0, 0, false
	}

	// Re-paste identical content immediately after its summary chip expands full text inline.
	if p.LastPasteChipID != 0 && clean == p.LastPasteContent {
		for i, c := range p.Chips {
			if c.ID == p.LastPasteChipID && c.End == cursorRune {
				p.Chips = append(p.Chips[:i], p.Chips[i+1:]...)
				p.LastPasteChipID = 0
				p.LastPasteContent = ""
				return clean, c.Start, c.End, true
			}
		}
	}

	lines := strings.Count(clean, "\n") + 1
	if lines >= PasteSummaryMinLines || len([]rune(clean)) > PasteSummaryMinChars {
		label := fmt.Sprintf("[Pasted ~%d lines]", lines)
		chip := p.AddChip(ChipPasted, cursorRune, label, clean, "", "text/plain", "")
		p.LastPasteChipID = chip.ID
		p.LastPasteContent = clean
		return label, 0, 0, false
	}

	p.LastPasteChipID = 0
	p.LastPasteContent = ""
	return clean, 0, 0, false
}

// PushStash saves the current prompt onto the stash stack.
func (p *promptState) PushStash(text, mode string) {
	if strings.TrimSpace(text) == "" && len(p.Chips) == 0 {
		return
	}
	chipsCopy := append([]PromptChip(nil), p.Chips...)
	p.Stash = append(p.Stash, StashEntry{
		Text:      text,
		Mode:      mode,
		Chips:     chipsCopy,
		Timestamp: time.Now(),
	})
	p.Chips = nil
}

// PopStash pops the most recent stashed prompt.
func (p *promptState) PopStash() (StashEntry, bool) {
	if len(p.Stash) == 0 {
		return StashEntry{}, false
	}
	last := p.Stash[len(p.Stash)-1]
	p.Stash = p.Stash[:len(p.Stash)-1]
	p.Chips = append([]PromptChip(nil), last.Chips...)
	return last, true
}

// SaveDraft stores an unsent draft for tabID.
func (p *promptState) SaveDraft(tabID string, entry DraftEntry) {
	if p.Drafts == nil {
		p.Drafts = make(map[string]DraftEntry)
	}
	p.Drafts[tabID] = entry
}

// TakeDraft pops and returns the stored draft for tabID (consumed on take).
func (p *promptState) TakeDraft(tabID string) (DraftEntry, bool) {
	if p.Drafts == nil {
		return DraftEntry{}, false
	}
	d, ok := p.Drafts[tabID]
	if ok {
		delete(p.Drafts, tabID)
	}
	return d, ok
}

// OpenStashDialog pushes upstream DialogStash (most-recent-first, relative time, line count,
// restore on Enter, two-step Ctrl+D delete confirmation).
func OpenStashDialog(
	dm *dialogManager,
	ps *promptState,
	onRestore func(entry StashEntry) DialogActionResult,
) *DialogSelectState {
	toDeleteIdx := -1
	var selState *DialogSelectState

	rebuild := func() []DialogSelectOption {
		opts := make([]DialogSelectOption, 0, len(ps.Stash))
		for i := len(ps.Stash) - 1; i >= 0; i-- {
			entry := ps.Stash[i]
			idxCopy := i
			deleting := toDeleteIdx == i
			firstLine := strings.TrimSpace(strings.SplitN(entry.Text, "\n", 2)[0])
			if len([]rune(firstLine)) > 50 {
				firstLine = string([]rune(firstLine)[:49]) + "…"
			}
			title := firstLine
			if deleting {
				title = "Press ctrl+d again to confirm"
			}
			lineCount := strings.Count(entry.Text, "\n") + 1
			footer := ""
			if lineCount > 1 {
				footer = fmt.Sprintf("~%d lines", lineCount)
			}
			opt := DialogSelectOption{
				Value:       strconv.Itoa(i),
				Title:       title,
				Description: formatRelativeTime(entry.Timestamp),
				Footer:      footer,
				OnSelect: func(_ *dialogManager) DialogActionResult {
					if idxCopy >= 0 && idxCopy < len(ps.Stash) {
						chosen := ps.Stash[idxCopy]
						ps.Stash = append(ps.Stash[:idxCopy], ps.Stash[idxCopy+1:]...)
						ps.Chips = append([]PromptChip(nil), chosen.Chips...)
						if onRestore != nil {
							return onRestore(chosen)
						}
					}
					return DialogActionResult{Handled: true, Close: true}
				},
			}
			if deleting {
				opt.Bg = "#7a2020"
				opt.Fg = "#ffffff"
			}
			opts = append(opts, opt)
		}
		return opts
	}

	selState = dm.PushSelect(DialogSelectConfig{
		ID:           "dialog-stash",
		Title:        "Stash",
		Size:         DialogSizeMedium,
		EmptyMessage: "No stashed prompts",
		Options:      rebuild(),
		OnMove: func(_ DialogSelectOption) {
			if toDeleteIdx >= 0 {
				toDeleteIdx = -1
				if selState != nil {
					selState.SetOptions(rebuild())
				}
			}
		},
		Actions: []DialogSelectAction{
			{
				Command:    "stash.delete",
				Key:        "ctrl+d",
				MatchKey:   "ctrl+d",
				RequireSel: true,
				Title:      "delete",
				OnTrigger: func(opt *DialogSelectOption, _ *dialogManager) DialogActionResult {
					if opt == nil {
						return DialogActionResult{Handled: true}
					}
					idx, err := strconv.Atoi(opt.Value)
					if err != nil {
						return DialogActionResult{Handled: true}
					}
					if toDeleteIdx == idx {
						if idx >= 0 && idx < len(ps.Stash) {
							ps.Stash = append(ps.Stash[:idx], ps.Stash[idx+1:]...)
						}
						toDeleteIdx = -1
						if selState != nil {
							selState.SetOptions(rebuild())
						}
						return DialogActionResult{Handled: true}
					}
					toDeleteIdx = idx
					if selState != nil {
						selState.SetOptions(rebuild())
					}
					return DialogActionResult{Handled: true}
				},
			},
		},
	})
	return selState
}

func formatRelativeTime(ts time.Time) string {
	if ts.IsZero() {
		return "just now"
	}
	diff := time.Since(ts)
	if diff < time.Minute {
		return "just now"
	}
	if diff < time.Hour {
		return fmt.Sprintf("%dm ago", int(diff.Minutes()))
	}
	if diff < 24*time.Hour {
		return fmt.Sprintf("%dh ago", int(diff.Hours()))
	}
	if diff < 7*24*time.Hour {
		return fmt.Sprintf("%dd ago", int(diff.Hours()/24))
	}
	return ts.Format("Jan 2 15:04")
}

// PromptMetadataInput configures PromptMetadataLayout.
type PromptMetadataInput struct {
	Width         int
	TerminalWidth int
	Mode          string // "normal" | "shell"
	Agent         string
	Auto          bool
	Model         string
	Provider      string
	Variant       string
	Speed         string
	Limit         string
	LimitDanger   bool
}

// PromptMetadataLayoutResult is the responsively degraded layout of the inside-prompt metadata row.
type PromptMetadataLayoutResult struct {
	Agent    string
	Auto     bool
	Model    string
	Provider string
	Variant  string
	Speed    string
	Limit    string
}

// ComputePromptMetadataLayout ports packages/tui/src/component/prompt/metadata.tsx:promptMetadataLayout.
// Progressively degrades: hides agent/provider below 44 cols, drops `auto`, shortens provider to last
// ` / ` segment, drops provider, then truncates model to min 9 cols while preserving variant/speed/limit.
func ComputePromptMetadataLayout(in PromptMetadataInput) PromptMetadataLayoutResult {
	if in.Mode == "shell" {
		ag := in.Agent
		if ag == "" {
			ag = "Shell"
		}
		return PromptMetadataLayoutResult{Agent: ag}
	}
	agent := in.Agent
	provider := in.Provider
	if in.TerminalWidth < 44 {
		agent = ""
		provider = ""
	}
	shortProvider := provider
	if parts := strings.Split(provider, " / "); len(parts) > 0 {
		shortProvider = parts[len(parts)-1]
	}

	candidates := []PromptMetadataLayoutResult{
		{Agent: agent, Auto: in.Auto, Model: in.Model, Provider: provider, Variant: in.Variant, Speed: in.Speed, Limit: in.Limit},
		{Agent: agent, Model: in.Model, Provider: provider, Variant: in.Variant, Speed: in.Speed, Limit: in.Limit},
		{Agent: agent, Model: in.Model, Provider: shortProvider, Variant: in.Variant, Speed: in.Speed, Limit: in.Limit},
		{Agent: agent, Model: in.Model, Variant: in.Variant, Speed: in.Speed, Limit: in.Limit},
	}
	for _, c := range candidates {
		if visibleWidth(formatPromptMetadataPlain(c)) <= in.Width {
			return c
		}
	}

	prefix := ""
	if agent != "" {
		prefix = agent + " · "
	}
	suffix := ""
	if in.Variant != "" {
		suffix += " · " + in.Variant
	}
	if in.Speed != "" {
		suffix += " · " + in.Speed
	}
	if in.Limit != "" {
		suffix += "  " + in.Limit
	}
	maxModel := in.Width - visibleWidth(prefix) - visibleWidth(suffix)
	if maxModel < 9 {
		maxModel = 9
	}
	model := in.Model
	if visibleWidth(model) > maxModel {
		model = strings.TrimRight(clipANSI(model, maxModel-1), " ") + "…"
	}
	return PromptMetadataLayoutResult{
		Agent:   agent,
		Model:   model,
		Variant: in.Variant,
		Speed:   in.Speed,
		Limit:   in.Limit,
	}
}

func formatPromptMetadataPlain(r PromptMetadataLayoutResult) string {
	var parts []string
	if r.Agent != "" {
		parts = append(parts, r.Agent)
	}
	if r.Auto {
		parts = append(parts, "auto")
	}
	if r.Model != "" {
		if r.Agent != "" {
			parts = append(parts, "·")
		}
		parts = append(parts, r.Model)
	}
	if r.Provider != "" {
		parts = append(parts, r.Provider)
	}
	if r.Variant != "" {
		parts = append(parts, "·", r.Variant)
	}
	if r.Speed != "" {
		parts = append(parts, "·", r.Speed)
	}
	if r.Limit != "" {
		parts = append(parts, " "+r.Limit)
	}
	return strings.Join(parts, " ")
}

// PromptInputOutcome is returned by handlePromptInputLocked for frontend.go to dispatch.
type PromptInputOutcome struct {
	Handled bool
	SendCmd string
	Edit    *fe.Edit
	Quit    bool
}

// handlePromptInputLocked handles prompt-specific interactions:
// - Two-press Escape interrupt when working (5s arm window)
// - Ctrl+C exit shell mode when prompt is empty (`!`)
// - Enter on bare exit words (`exit`, `quit`, `:q`)
// - Atomic chip deletion on Backspace
// - Bracketed paste (`\x1b[200~`...`\x1b[201~`) with summary chip & re-paste expansion
func (s *session) handlePromptInputLocked(data string) PromptInputOutcome {
	ps := s.ensurePromptLocked()

	// Bracketed paste start/end handling.
	if strings.HasPrefix(data, "\x1b[200~") || ps.inPaste {
		chunk := data
		if strings.HasPrefix(chunk, "\x1b[200~") {
			ps.inPaste = true
			ps.pasteBuf.Reset()
			chunk = chunk[len("\x1b[200~"):]
		}
		if idx := strings.Index(chunk, "\x1b[201~"); idx >= 0 {
			ps.pasteBuf.WriteString(chunk[:idx])
			ps.inPaste = false
			pasted := ps.pasteBuf.String()
			ps.pasteBuf.Reset()
			if ed, hasEd := s.findEditorLocked(); hasEd {
				curRune := len([]rune(ed.Text))
				ins, repStart, repEnd, hasRep := ps.ProcessPaste(pasted, ed.Text, curRune)
				edLen := utf16Len(ed.Text)
				if hasRep {
					rs := []rune(ed.Text)
					if repStart >= 0 && repEnd <= len(rs) {
						next := string(rs[:repStart]) + ins + string(rs[repEnd:])
						return PromptInputOutcome{
							Handled: true,
							Edit:    &fe.Edit{From: 0, To: edLen, Text: next, Cursor: utf16Len(next), Len: edLen},
						}
					}
				}
				next := ed.Text + ins
				return PromptInputOutcome{
					Handled: true,
					Edit:    &fe.Edit{From: 0, To: edLen, Text: next, Cursor: utf16Len(next), Len: edLen},
				}
			}
			return PromptInputOutcome{Handled: true}
		}
		ps.pasteBuf.WriteString(chunk)
		return PromptInputOutcome{Handled: true}
	}

	// Two-press Escape interrupt when a turn is running: first Esc arms; second Esc returns
	// Handled=false so PiG's host input handler aborts the streaming turn cleanly (never send "/abort" as chat text).
	if tui.MatchesKey(data, tui.Key.Escape) {
		if _, working := s.findWorkingLocked(); working {
			if ps.ArmOrConfirmInterrupt(time.Now()) {
				return PromptInputOutcome{Handled: false}
			}
			return PromptInputOutcome{Handled: true}
		}
	}

	// Ctrl+C exits shell mode when prompt is empty (just `!`).
	if tui.MatchesKey(data, tui.Key.Ctrl("c")) {
		if ed, hasEd := s.findEditorLocked(); hasEd && ed.Text == "!" {
			return PromptInputOutcome{
				Handled: true,
				Edit:    &fe.Edit{From: 0, To: 1, Text: "", Cursor: 0, Len: 1},
			}
		}
	}

	// Bare exit words (`exit`, `quit`, `:q`) on Enter; record submitted prompts in structured history.
	if tui.MatchesKey(data, tui.Key.Enter) || data == "\n" {
		if ed, hasEd := s.findEditorLocked(); hasEd {
			if IsBareExitWord(ed.Text) {
				return PromptInputOutcome{Handled: true, SendCmd: "/exit", Quit: true}
			}
			trimmed := strings.TrimSpace(ed.Text)
			if trimmed != "" {
				mode := "normal"
				histText := ed.Text
				if strings.HasPrefix(histText, "!") {
					mode = "shell"
					histText = histText[1:]
				}
				ps.History.Append(histText, mode, ps.Chips)
				if strings.HasPrefix(strings.ToLower(trimmed), "/cd ") {
					dirArg := strings.TrimSpace(trimmed[4:])
					if dirArg != "" {
						if !filepath.IsAbs(dirArg) && !strings.HasPrefix(dirArg, "~") {
							if cwd := s.effectiveCwdLocked(); cwd != "" {
								dirArg = filepath.Join(cwd, dirArg)
							}
						}
						ps.CDRecents = append([]string{filepath.Clean(dirArg)}, ps.CDRecents...)
						if len(ps.CDRecents) > 20 {
							ps.CDRecents = ps.CDRecents[:20]
						}
					}
				}
			}
		}
	}

	// Up/Down structured prompt history recall when no autocomplete popup is open and cursor is on a single line.
	if _, hasAC := s.findDockBelowLocked(); !hasAC {
		if ed, hasEd := s.findEditorLocked(); hasEd && (ed.Autocomplete == nil || len(ed.Autocomplete.Items) == 0) && !strings.Contains(ed.Text, "\n") {
			if tui.MatchesKey(data, tui.Key.Up) && len(ps.History.Entries) > 0 {
				if entry, ok := ps.History.Previous(ed.Text); ok {
					text := entry.Text
					if entry.Mode == "shell" && !strings.HasPrefix(text, "!") {
						text = "!" + text
					}
					edLen := utf16Len(ed.Text)
					return PromptInputOutcome{
						Handled: true,
						Edit:    &fe.Edit{From: 0, To: edLen, Text: text, Cursor: utf16Len(text), Len: edLen},
					}
				}
			}
			if tui.MatchesKey(data, tui.Key.Down) && ps.History.Index < len(ps.History.Entries) {
				if entry, ok := ps.History.Next(); ok {
					text := entry.Text
					if entry.Mode == "shell" && !strings.HasPrefix(text, "!") {
						text = "!" + text
					}
					edLen := utf16Len(ed.Text)
					return PromptInputOutcome{
						Handled: true,
						Edit:    &fe.Edit{From: 0, To: edLen, Text: text, Cursor: utf16Len(text), Len: edLen},
					}
				}
			}
		}
	}

	// Tab directory completion for `/cd <arg>` using CompleteDirectoryArg.
	if tui.MatchesKey(data, tui.Key.Tab) {
		if ed, hasEd := s.findEditorLocked(); hasEd {
			trimmed := strings.TrimLeft(ed.Text, " ")
			if strings.HasPrefix(strings.ToLower(trimmed), "/cd ") {
				arg := trimmed[4:]
				matches := CompleteDirectoryArg(s.effectiveCwdLocked(), arg, ps.CDRecents)
				if len(matches) == 1 {
					next := "/cd " + matches[0].Display
					edLen := utf16Len(ed.Text)
					return PromptInputOutcome{
						Handled: true,
						Edit:    &fe.Edit{From: 0, To: edLen, Text: next, Cursor: utf16Len(next), Len: edLen},
					}
				}
				if len(matches) > 1 {
					dm := s.ensureDialogsLocked()
					opts := make([]DialogSelectOption, 0, len(matches))
					for _, m := range matches {
						mCopy := m
						opts = append(opts, DialogSelectOption{
							Value:       mCopy.Path,
							Title:       mCopy.Display,
							Description: mCopy.Description,
							OnSelect: func(_ *dialogManager) DialogActionResult {
								next := "/cd " + mCopy.Display
								var edit *fe.Edit
								if curEd, ok := s.findEditorLocked(); ok {
									l := utf16Len(curEd.Text)
									edit = &fe.Edit{From: 0, To: l, Text: next, Cursor: utf16Len(next), Len: l}
								}
								return DialogActionResult{Handled: true, Close: true, Edit: edit}
							},
						})
					}
					dm.PushSelect(DialogSelectConfig{
						ID:               "dialog-cd-complete",
						Title:            "Select directory",
						Size:             DialogSizeMedium,
						SearchInTitle:    true,
						TitlePlaceholder: "Filter directories",
						Options:          opts,
					})
					return PromptInputOutcome{Handled: true}
				}
			}
		}
	}
	// Atomic extmark chip deletion on Backspace.
	if tui.MatchesKey(data, tui.Key.Backspace) || data == "\b" {
		if ed, hasEd := s.findEditorLocked(); hasEd && len(ps.Chips) > 0 {
			rs := []rune(ed.Text)
			if start, end, ok := ps.DeleteChipAtBackspace(len(rs)); ok && start >= 0 && end <= len(rs) {
				next := string(rs[:start]) + string(rs[end:])
				edLen := utf16Len(ed.Text)
				return PromptInputOutcome{
					Handled: true,
					Edit:    &fe.Edit{From: 0, To: edLen, Text: next, Cursor: utf16Len(string(rs[:start])), Len: edLen},
				}
			}
		}
	}

	return PromptInputOutcome{}
}
