package frontend

import (
	"fmt"
	"strings"
	"time"

	fe "github.com/MichaelKinsy/PiG/extensions/sdk/frontend"
	"github.com/MichaelKinsy/PiG/extensions/sdk/tui"
)

// DialogKind identifies the active modal widget type on the dialog stack.
type DialogKind int

const (
	DialogKindSelect DialogKind = iota
	DialogKindAlert
	DialogKindConfirm
	DialogKindPrompt
	DialogKindExportOptions
	DialogKindExportResult
)

// DialogEntry is a single modal pushed onto dialogManager's stack.
type DialogEntry struct {
	ID       string
	Kind     DialogKind
	Size     DialogSize
	Centered bool

	Select        *DialogSelectState
	Alert         *DialogAlertState
	Confirm       *DialogConfirmState
	Prompt        *DialogPromptState
	ExportOptions *DialogExportOptionsState
	ExportResult  *DialogExportResultState

	OnClose func()
}

type DialogAlertState struct {
	Title       string
	Description string
	Message     string
	OKLabel     string
	FooterGap   int
	Size        DialogSize
	OnOK        func(dm *dialogManager) DialogActionResult
}

// DialogConfirmState models upstream DialogConfirm (Cancel/Confirm toggled via Left/Right/Tab/Shift+Tab).
type DialogConfirmState struct {
	Title        string
	Message      string
	CancelLabel  string
	ConfirmLabel string
	Active       int // 0 = Cancel, 1 = Confirm
	OnConfirm    func(dm *dialogManager) DialogActionResult
	OnCancel     func(dm *dialogManager) DialogActionResult
}

// DialogPromptState models upstream DialogPrompt (single-line text input modal with validation).
type DialogPromptState struct {
	Title       string
	Description string
	Placeholder string
	Value       string
	Error       string
	Validate    func(value string) string
	OnSubmit    func(value string, dm *dialogManager) DialogActionResult
	OnCancel    func(dm *dialogManager) DialogActionResult
}

// DialogExportOptionsState models upstream DialogExportOptions.
type DialogExportOptionsState struct {
	Format          string // "markdown" | "json"
	Location        string // "project" | "temp"
	IncludeThinking bool
	IncludeTools    bool
	Sanitize        bool
	SelectedRow     int // 0..4 options, 5 = Copy, 6 = Export
	OnExport        func(st *DialogExportOptionsState, copyOnly bool, dm *dialogManager) DialogActionResult
}

// DialogExportResultState models upstream DialogExportResult (`Session exported`, path, `c` copy -> `✓ copied`).
type DialogExportResultState struct {
	Path   string
	Copied bool
}

// ToastVariant matches upstream ToastVariant ("info" | "success" | "warning" | "error").
type ToastVariant string

const (
	ToastInfo    ToastVariant = "info"
	ToastSuccess ToastVariant = "success"
	ToastWarning ToastVariant = "warning"
	ToastError   ToastVariant = "error"
)

// ToastItem is a floating top-right toast card with auto-dismiss and optional action.
type ToastItem struct {
	Title       string
	Message     string
	Variant     ToastVariant
	Duration    time.Duration
	ActionLabel string
	ActionCmd   string
	CreatedAt   time.Time
	ExpiresAt   time.Time
	Hovered     bool
	PausedRem   time.Duration
}

type toastRect struct {
	StartRow int
	EndRow   int
	StartCol int
	EndCol   int
}

// ToastQueue manages FIFO toast notifications with +N more indicator and hover-pause.
type ToastQueue struct {
	Items []*ToastItem
}

// Push enqueues a toast with default 5s duration if Duration <= 0.
func (q *ToastQueue) Push(item ToastItem) {
	if item.Variant == "" {
		item.Variant = ToastInfo
	}
	if item.Duration <= 0 {
		item.Duration = 5 * time.Second
	}
	now := time.Now()
	if item.CreatedAt.IsZero() {
		item.CreatedAt = now
	}
	item.ExpiresAt = item.CreatedAt.Add(item.Duration)
	cp := item
	// Upstream toast.tsx:169-174: if a toast is showing and NOT paused and queue is empty,
	// replace the active toast rather than queueing behind it.
	if len(q.Items) == 1 && !q.Items[0].Hovered {
		q.Items[0] = &cp
		return
	}
	q.Items = append(q.Items, &cp)
}

// Prune removes expired non-hovered toasts at time now.
func (q *ToastQueue) Prune(now time.Time) {
	if len(q.Items) == 0 {
		return
	}
	cur := q.Items[0]
	if !cur.Hovered && !cur.ExpiresAt.IsZero() && now.After(cur.ExpiresAt) {
		q.Items = q.Items[1:]
		if len(q.Items) > 0 {
			q.Items[0].ExpiresAt = now.Add(q.Items[0].Duration)
		}
	}
}

// SetHovered pauses or resumes the active toast's auto-dismiss timer.
func (q *ToastQueue) SetHovered(hovered bool, now time.Time) {
	if len(q.Items) == 0 {
		return
	}
	cur := q.Items[0]
	if hovered && !cur.Hovered {
		cur.Hovered = true
		rem := cur.ExpiresAt.Sub(now)
		if rem < 0 {
			rem = 0
		}
		cur.PausedRem = rem
	} else if !hovered && cur.Hovered {
		cur.Hovered = false
		if cur.PausedRem > 0 {
			cur.ExpiresAt = now.Add(cur.PausedRem)
		} else {
			cur.ExpiresAt = now.Add(cur.Duration)
		}
	}
}

// Dismiss pops the active toast.
func (q *ToastQueue) Dismiss() {
	if len(q.Items) > 0 {
		q.Items = q.Items[1:]
	}
}

// Current returns the active toast and the count of queued remaining toasts (`+N more`).
func (q *ToastQueue) Current(now time.Time) (*ToastItem, int) {
	q.Prune(now)
	if len(q.Items) == 0 {
		return nil, 0
	}
	return q.Items[0], len(q.Items) - 1
}

type dialogManager struct {
	stack  []*DialogEntry
	toasts ToastQueue

	lastToastRect toastRect
	hasToastRect  bool

	// Selector bridge state for PiG fe.Selector modals (e.g. /themes live preview & revert).
	selectorNodeID      string
	selectorDialog      *DialogSelectState
	themePreviewInitial string
	themePreviewActive  bool
}

func newDialogManager() *dialogManager {
	return &dialogManager{}
}

// Active returns the top dialog on the stack, or nil.
func (dm *dialogManager) Active() *DialogEntry {
	if dm == nil || len(dm.stack) == 0 {
		return nil
	}
	return dm.stack[len(dm.stack)-1]
}

// Push adds a dialog entry onto the modal stack.
func (dm *dialogManager) Push(entry *DialogEntry) {
	if dm == nil || entry == nil {
		return
	}
	dm.stack = append(dm.stack, entry)
}

// PushSelect pushes a DialogSelect onto the stack.
func (dm *dialogManager) PushSelect(cfg DialogSelectConfig) *DialogSelectState {
	st := NewDialogSelect(cfg)
	dm.Push(&DialogEntry{
		ID:       cfg.ID,
		Kind:     DialogKindSelect,
		Size:     st.Cfg.Size,
		Centered: cfg.Centered,
		Select:   st,
	})
	return st
}

// Replace replaces the top dialog (or pushes if empty), running OnClose on the replaced entry.
func (dm *dialogManager) Replace(entry *DialogEntry) {
	if dm == nil || entry == nil {
		return
	}
	if len(dm.stack) > 0 {
		old := dm.stack[len(dm.stack)-1]
		if old.OnClose != nil {
			old.OnClose()
		}
		dm.stack[len(dm.stack)-1] = entry
		return
	}
	dm.stack = append(dm.stack, entry)
}

// ReplaceSelect replaces the top dialog with a DialogSelect.
func (dm *dialogManager) ReplaceSelect(cfg DialogSelectConfig) *DialogSelectState {
	st := NewDialogSelect(cfg)
	dm.Replace(&DialogEntry{
		ID:       cfg.ID,
		Kind:     DialogKindSelect,
		Size:     st.Cfg.Size,
		Centered: cfg.Centered,
		Select:   st,
	})
	return st
}

// Pop pops the top dialog and invokes its OnClose callback.
func (dm *dialogManager) Pop() {
	if dm == nil || len(dm.stack) == 0 {
		return
	}
	top := dm.stack[len(dm.stack)-1]
	dm.stack = dm.stack[:len(dm.stack)-1]
	if top.OnClose != nil {
		top.OnClose()
	}
}

// Clear closes all dialogs on the stack.
func (dm *dialogManager) Clear() {
	if dm == nil {
		return
	}
	for len(dm.stack) > 0 {
		dm.Pop()
	}
}

// PushToast adds a toast notification to the queue.
func (dm *dialogManager) PushToast(item ToastItem) {
	if dm == nil {
		return
	}
	dm.toasts.Push(item)
}

// DialogInputOutcome is returned by handleDialogInputLocked for frontend.go to dispatch.
type DialogInputOutcome struct {
	Handled bool
	SendCmd string
	Act     *fe.Action
	Edit    *fe.Edit
}

func (s *session) ensureDialogsLocked() *dialogManager {
	if s.dialogs == nil {
		s.dialogs = newDialogManager()
	}
	return s.dialogs
}

// handleDialogInputLocked routes key/mouse input to the active modal dialog on the stack.
func (s *session) handleDialogInputLocked(data string) DialogInputOutcome {
	dm := s.dialogs
	if dm == nil || dm.Active() == nil {
		return DialogInputOutcome{}
	}
	entry := dm.Active()
	var res DialogActionResult
	switch entry.Kind {
	case DialogKindSelect:
		res = s.handleDialogSelectKeyLocked(entry.Select, dm, data)
	case DialogKindAlert:
		res = handleDialogAlertKey(entry.Alert, dm, data)
	case DialogKindConfirm:
		res = handleDialogConfirmKey(entry.Confirm, dm, data)
	case DialogKindPrompt:
		res = handleDialogPromptKey(entry.Prompt, dm, data)
	case DialogKindExportOptions:
		res = handleDialogExportOptionsKey(entry.ExportOptions, dm, data)
	case DialogKindExportResult:
		res = handleDialogExportResultKey(entry.ExportResult, dm, data)
	}
	if res.Toast != nil {
		dm.PushToast(*res.Toast)
	}
	if res.Close {
		dm.Pop()
	}
	return DialogInputOutcome{
		Handled: true,
		SendCmd: res.SendCmd,
		Act:     res.Act,
		Edit:    res.Edit,
	}
}

// updateActiveDialogCursorLocked positions the hardware cursor inside the active
// dialogManager modal (matching upstream DialogSelect search input & DialogPrompt).
func (s *session) updateActiveDialogCursorLocked(cols, rows int, modal []string) {
	if s.dialogs == nil || s.dialogs.Active() == nil || len(modal) == 0 {
		s.hwCursorOK = false
		return
	}
	entry := s.dialogs.Active()
	modalW := visibleWidth(modal[0])
	startR, padL := dialogModalPosition(rows, len(modal), modalW, cols, entry.Centered)
	_, inset, _ := dialogDimensions(cols, modalW)
	switch entry.Kind {
	case DialogKindSelect:
		d := entry.Select
		if d != nil && d.renderFilterEnabled() && !d.Cfg.Locked {
			if d.Cfg.SearchInTitle {
				s.hwCursorRow = startR + 1
			} else {
				descRows := 0
				if d.Cfg.Description != "" {
					_, _, innerW := dialogDimensions(cols, dialogSizeWidth(d.Cfg.Size))
					descRows = len(wrapPlain(d.Cfg.Description, innerW))
				}
				// Row 0: top pad, Row 1: title, Row 2..: desc, +1 blank, +1 search input
				s.hwCursorRow = startR + 3 + descRows
			}
			s.hwCursorCol = padL + inset + visibleWidth(sanitizeSingleRow(d.Filter))
			s.hwCursorOK = true
			return
		}
	case DialogKindPrompt:
		p := entry.Prompt
		if p != nil {
			descRows := 0
			if p.Description != "" {
				_, _, innerW := dialogDimensions(cols, 60)
				descRows = len(wrapPlain(p.Description, innerW))
			}
			// Row 0: top pad, Row 1: title, Row 2..: desc, +1 blank, +1 input line
			s.hwCursorRow = startR + 3 + descRows
			s.hwCursorCol = padL + inset + visibleWidth(sanitizeSingleRow(p.Value))
			s.hwCursorOK = true
			return
		}
	}
	s.hwCursorOK = false
}

func (s *session) handleDialogSelectKeyLocked(d *DialogSelectState, dm *dialogManager, data string) DialogActionResult {
	if d == nil {
		return DialogActionResult{Handled: true, Close: true}
	}
	// Mouse interaction (SGR 1006).
	if btn, row, col, pressed, release, motion, ok := parseSGRMouse(data); ok {
		if btn == 64 {
			d.Move(-1)
			return DialogActionResult{Handled: true}
		}
		if btn == 65 {
			d.Move(1)
			return DialogActionResult{Handled: true}
		}
		if btn == 0 || motion {
			if res, handled := d.HandleMouse(row, col, pressed, release, motion, dm); handled {
				return res
			}
		}
		return DialogActionResult{Handled: true}
	}

	// Escape / Ctrl+C: close modal directly (matching upstream dialog-select.tsx).
	if tui.MatchesKey(data, tui.Key.Escape) || tui.MatchesKey(data, tui.Key.Ctrl("c")) {
		if d.Cfg.OnCancel != nil {
			return d.Cfg.OnCancel(dm)
		}
		return DialogActionResult{Handled: true, Close: true}
	}

	// Section navigation (Alt+Up / Alt+Down).
	if d.Cfg.SectionNavigation {
		if tui.MatchesKey(data, tui.Key.Alt(tui.Key.Up)) || data == "\x1b[1;3A" {
			d.MoveSection(-1)
			return DialogActionResult{Handled: true}
		}
		if tui.MatchesKey(data, tui.Key.Alt(tui.Key.Down)) || data == "\x1b[1;3B" {
			d.MoveSection(1)
			return DialogActionResult{Handled: true}
		}
	}

	// Standard navigation: Up, Down, PgUp, PgDn, Home, End, Enter.
	switch {
	case tui.MatchesKey(data, tui.Key.Up) || data == "\x10":
		d.Move(-1)
		return DialogActionResult{Handled: true}
	case tui.MatchesKey(data, tui.Key.Down) || data == "\x0e":
		d.Move(1)
		return DialogActionResult{Handled: true}
	case tui.MatchesKey(data, tui.Key.PageUp) || data == "\x1b[5~":
		d.Move(-10)
		return DialogActionResult{Handled: true}
	case tui.MatchesKey(data, tui.Key.PageDown) || data == "\x1b[6~":
		d.Move(10)
		return DialogActionResult{Handled: true}
	case tui.MatchesKey(data, tui.Key.Home) || data == "\x1b[H" || data == "\x1bOH":
		d.MoveHome()
		return DialogActionResult{Handled: true}
	case tui.MatchesKey(data, tui.Key.End) || data == "\x1b[F" || data == "\x1bOF":
		d.MoveEnd()
		return DialogActionResult{Handled: true}
	case tui.MatchesKey(data, tui.Key.Enter) || data == "\n":
		return d.Submit(dm)
	}

	// Action shortcuts.
	if matchKey := matchDialogActionKey(data); matchKey != "" {
		if res, ok := d.TriggerAction(matchKey, dm); ok {
			return res
		}
	}

	// Filter editing when renderFilter is enabled.
	if d.renderFilterEnabled() && !d.Cfg.Locked {
		if tui.MatchesKey(data, tui.Key.Backspace) || data == "\b" {
			if len(d.Filter) > 0 {
				rs := []rune(d.Filter)
				d.SetFilter(string(rs[:len(rs)-1]))
			}
			return DialogActionResult{Handled: true}
		}
		if decoded, ok := tui.DecodePrintableKey(data); ok && decoded != "" {
			d.SetFilter(d.Filter + decoded)
			return DialogActionResult{Handled: true}
		}
		if len(data) > 0 && data[0] >= 0x20 && data[0] != 0x7f && !strings.HasPrefix(data, "\x1b") {
			d.SetFilter(d.Filter + data)
			return DialogActionResult{Handled: true}
		}
	}
	return DialogActionResult{Handled: true}
}

func matchDialogActionKey(data string) string {
	switch {
	case tui.MatchesKey(data, tui.Key.Ctrl("f")):
		return "ctrl+f"
	case tui.MatchesKey(data, tui.Key.Ctrl("d")):
		return "ctrl+d"
	case tui.MatchesKey(data, tui.Key.Ctrl("a")):
		return "ctrl+a"
	case tui.MatchesKey(data, tui.Key.Ctrl("r")):
		return "ctrl+r"
	case tui.MatchesKey(data, tui.Key.Ctrl("p")):
		return "ctrl+p"
	case tui.MatchesKey(data, tui.Key.Ctrl("n")):
		return "ctrl+n"
	case data == " ":
		return "space"
	case tui.MatchesKey(data, tui.Key.Left):
		return "left"
	case tui.MatchesKey(data, tui.Key.Right):
		return "right"
	}
	return ""
}

func handleDialogAlertKey(a *DialogAlertState, dm *dialogManager, data string) DialogActionResult {
	if a == nil {
		return DialogActionResult{Handled: true, Close: true}
	}
	if tui.MatchesKey(data, tui.Key.Enter) || data == "\n" ||
		tui.MatchesKey(data, tui.Key.Escape) || tui.MatchesKey(data, tui.Key.Ctrl("c")) {
		if a.OnOK != nil {
			return a.OnOK(dm)
		}
		return DialogActionResult{Handled: true, Close: true}
	}
	return DialogActionResult{Handled: true}
}

func handleDialogConfirmKey(c *DialogConfirmState, dm *dialogManager, data string) DialogActionResult {
	if c == nil {
		return DialogActionResult{Handled: true, Close: true}
	}
	switch {
	case tui.MatchesKey(data, tui.Key.Escape) || tui.MatchesKey(data, tui.Key.Ctrl("c")):
		if c.OnCancel != nil {
			return c.OnCancel(dm)
		}
		return DialogActionResult{Handled: true, Close: true}
	case tui.MatchesKey(data, tui.Key.Left) || tui.MatchesKey(data, tui.Key.Right) ||
		tui.MatchesKey(data, tui.Key.Tab) || tui.MatchesKey(data, tui.Key.Shift(tui.Key.Tab)):
		c.Active = 1 - c.Active
		return DialogActionResult{Handled: true}
	case tui.MatchesKey(data, tui.Key.Enter) || data == "\n":
		if c.Active == 1 {
			if c.OnConfirm != nil {
				return c.OnConfirm(dm)
			}
			return DialogActionResult{Handled: true, Close: true}
		}
		if c.OnCancel != nil {
			return c.OnCancel(dm)
		}
		return DialogActionResult{Handled: true, Close: true}
	}
	return DialogActionResult{Handled: true}
}

func handleDialogPromptKey(p *DialogPromptState, dm *dialogManager, data string) DialogActionResult {
	if p == nil {
		return DialogActionResult{Handled: true, Close: true}
	}
	switch {
	case tui.MatchesKey(data, tui.Key.Escape) || tui.MatchesKey(data, tui.Key.Ctrl("c")):
		if p.OnCancel != nil {
			return p.OnCancel(dm)
		}
		return DialogActionResult{Handled: true, Close: true}
	case tui.MatchesKey(data, tui.Key.Enter) || data == "\n":
		if p.Validate != nil {
			if errMsg := p.Validate(p.Value); errMsg != "" {
				p.Error = errMsg
				return DialogActionResult{Handled: true}
			}
		}
		if p.OnSubmit != nil {
			return p.OnSubmit(p.Value, dm)
		}
		return DialogActionResult{Handled: true, Close: true}
	case tui.MatchesKey(data, tui.Key.Backspace) || data == "\b":
		if len(p.Value) > 0 {
			rs := []rune(p.Value)
			p.Value = string(rs[:len(rs)-1])
			p.Error = ""
		}
		return DialogActionResult{Handled: true}
	default:
		if decoded, ok := tui.DecodePrintableKey(data); ok && decoded != "" {
			p.Value += decoded
			p.Error = ""
		} else if len(data) > 0 && data[0] >= 0x20 && data[0] != 0x7f && !strings.HasPrefix(data, "\x1b") {
			p.Value += data
			p.Error = ""
		}
	}
	return DialogActionResult{Handled: true}
}

func handleDialogExportOptionsKey(st *DialogExportOptionsState, dm *dialogManager, data string) DialogActionResult {
	if st == nil {
		return DialogActionResult{Handled: true, Close: true}
	}
	const totalRows = 4
	switch {
	case tui.MatchesKey(data, tui.Key.Escape) || tui.MatchesKey(data, tui.Key.Ctrl("c")):
		return DialogActionResult{Handled: true, Close: true}
	case tui.MatchesKey(data, tui.Key.Up):
		st.SelectedRow = moveSelection(st.SelectedRow, totalRows, -1, SelectWrap)
	case tui.MatchesKey(data, tui.Key.Down) || tui.MatchesKey(data, tui.Key.Tab):
		st.SelectedRow = moveSelection(st.SelectedRow, totalRows, 1, SelectWrap)
	case tui.MatchesKey(data, tui.Key.Left) || tui.MatchesKey(data, tui.Key.Right) || data == " ":
		toggleExportOptionRow(st)
	case strings.EqualFold(data, "c"):
		if st.OnExport != nil {
			return st.OnExport(st, true, dm)
		}
		return DialogActionResult{Handled: true, Close: true, SendCmd: buildExportCommand(st, true)}
	case tui.MatchesKey(data, tui.Key.Enter) || data == "\n":
		if st.OnExport != nil {
			return st.OnExport(st, false, dm)
		}
		return DialogActionResult{Handled: true, Close: true, SendCmd: buildExportCommand(st, false)}
	}
	return DialogActionResult{Handled: true}
}

func toggleExportOptionRow(st *DialogExportOptionsState) {
	switch st.SelectedRow {
	case 0:
		if st.Format == "json" {
			st.Format = "markdown"
		} else {
			st.Format = "json"
		}
	case 1:
		if st.Location == "temp" {
			st.Location = "project"
		} else {
			st.Location = "temp"
		}
	case 2:
		st.IncludeThinking = !st.IncludeThinking
	case 3:
		st.IncludeTools = !st.IncludeTools
	case 4:
		st.Sanitize = !st.Sanitize
	}
}

func buildExportCommand(st *DialogExportOptionsState, copyOnly bool) string {
	args := []string{"/export"}
	if st.Format == "json" {
		args = append(args, "--format=json")
	}
	if st.Location == "temp" {
		args = append(args, "--temp")
	}
	if !st.IncludeThinking {
		args = append(args, "--no-thinking")
	}
	if !st.IncludeTools {
		args = append(args, "--no-tools")
	}
	if st.Sanitize {
		args = append(args, "--sanitize")
	}
	if copyOnly {
		args = append(args, "--copy")
	}
	return strings.Join(args, " ")
}

func handleDialogExportResultKey(st *DialogExportResultState, dm *dialogManager, data string) DialogActionResult {
	if st == nil {
		return DialogActionResult{Handled: true, Close: true}
	}
	switch {
	case tui.MatchesKey(data, tui.Key.Enter) || data == "\n" ||
		tui.MatchesKey(data, tui.Key.Escape) || tui.MatchesKey(data, tui.Key.Ctrl("c")):
		return DialogActionResult{Handled: true, Close: true}
	case strings.EqualFold(data, "c"):
		st.Copied = true
		return DialogActionResult{Handled: true}
	}
	return DialogActionResult{Handled: true}
}

// handleSelectorDialogInputLocked bridges PiG's fe.Selector (used by /themes, /models, /sessions, etc.)
// to DialogSelectState, adding live theme preview + revert on Escape, fuzzy search, PgUp/PgDn/Home/End,
// and mouse click support.
func (s *session) handleSelectorDialogInputLocked(selID string, sel fe.Selector, data string) (handled bool, act *fe.Action) {
	dm := s.ensureDialogsLocked()
	themePicker := isThemeSelector(sel)
	if dm.selectorNodeID != selID || dm.selectorDialog == nil {
		dm.selectorNodeID = selID
		opts := make([]DialogSelectOption, len(sel.Items))
		for i, it := range sel.Items {
			opts[i] = DialogSelectOption{
				Value:       it.ID,
				Title:       it.Label,
				Description: it.Detail,
			}
		}
		currentVal := sel.Selected
		if themePicker {
			dm.themePreviewInitial = s.theme.Name
			dm.themePreviewActive = true
			for _, it := range sel.Items {
				if strings.EqualFold(strings.TrimSpace(it.Label), s.theme.Name) {
					currentVal = it.ID
					break
				}
			}
		} else {
			dm.themePreviewActive = false
		}
		placeholder := "Search"
		if themePicker {
			placeholder = "Search themes"
		}
		dm.selectorDialog = NewDialogSelect(DialogSelectConfig{
			ID:               selID,
			Title:            sel.Title,
			Size:             DialogSizeMedium,
			SearchInTitle:    themePicker,
			TitlePlaceholder: placeholder,
			Current:          currentVal,
			Options:          opts,
			OnMove: func(opt DialogSelectOption) {
				if themePicker {
					if pal, ok := LookupTheme(opt.Title); ok {
						s.theme = pal
					}
				}
			},
			OnFilter: func(query string, filtered []DialogSelectOption) {
				if !themePicker {
					return
				}
				if query == "" {
					if pal, ok := LookupTheme(dm.themePreviewInitial); ok {
						s.theme = pal
					}
					return
				}
				if len(filtered) > 0 && strings.EqualFold(filtered[0].Title, query) {
					if pal, ok := LookupTheme(filtered[0].Title); ok {
						s.theme = pal
					}
				}
			},
		})
	}

	d := dm.selectorDialog
	syncLegacyThemeFilter := func() {
		if !themePicker {
			return
		}
		s.themeFilterNodeID = selID
		s.themeFilterQuery = d.Filter
		s.themeFilterIdx = d.Selected
	}

	// Handle Escape/Ctrl+C: clear filter first, else revert theme preview and Dismiss.
	if tui.MatchesKey(data, tui.Key.Escape) || tui.MatchesKey(data, tui.Key.Ctrl("c")) {
		if d.Filter != "" {
			d.SetFilter("")
			syncLegacyThemeFilter()
			return true, nil
		}
		if dm.themePreviewActive && dm.themePreviewInitial != "" {
			if pal, ok := LookupTheme(dm.themePreviewInitial); ok {
				s.theme = pal
			}
		}
		dm.selectorNodeID = ""
		dm.selectorDialog = nil
		dm.themePreviewActive = false
		s.themeFilterNodeID = ""
		s.themeFilterQuery = ""
		s.themeFilterIdx = 0
		return false, nil
	}

	// Handle Enter: confirm choice.
	if tui.MatchesKey(data, tui.Key.Enter) || data == "\n" {
		opt := d.SelectedOption()
		if opt == nil {
			return true, nil
		}
		chosenID := opt.Value
		if themePicker {
			if pal, ok := LookupTheme(opt.Title); ok {
				s.theme = pal
			}
		}
		dm.selectorNodeID = ""
		dm.selectorDialog = nil
		dm.themePreviewActive = false
		s.themeFilterNodeID = ""
		s.themeFilterQuery = ""
		s.themeFilterIdx = 0
		return true, &fe.Action{Node: selID, Kind: fe.Choose, Item: chosenID}
	}

	s.handleDialogSelectKeyLocked(d, dm, data)
	syncLegacyThemeFilter()
	return true, nil
}

// renderActiveDialogLocked renders the top dialog on s.dialogs.
func (s *session) renderActiveDialogLocked(cols, rows int) []string {
	if s.dialogs == nil || s.dialogs.Active() == nil {
		return nil
	}
	entry := s.dialogs.Active()
	switch entry.Kind {
	case DialogKindSelect:
		if entry.Select == nil {
			return nil
		}
		modal := entry.Select.Render(s, cols, rows)
		startR, padL := dialogModalPosition(rows, len(modal), entry.Select.LastWidth, cols, entry.Centered)
		entry.Select.LastStartRow = startR
		entry.Select.LastPadLeft = padL
		// Remap modal-relative row indices to absolute screen rows.
		absMap := make(map[int]int, len(entry.Select.LastRowMap))
		for relRow, flatIdx := range entry.Select.LastRowMap {
			absMap[startR+relRow] = flatIdx
		}
		entry.Select.LastRowMap = absMap
		return modal
	case DialogKindAlert:
		return s.renderDialogAlertLocked(entry.Alert, cols)
	case DialogKindConfirm:
		return s.renderDialogConfirmLocked(entry.Confirm, cols)
	case DialogKindPrompt:
		return s.renderDialogPromptLocked(entry.Prompt, cols)
	case DialogKindExportOptions:
		return s.renderDialogExportOptionsLocked(entry.ExportOptions, cols)
	case DialogKindExportResult:
		return s.renderDialogExportResultLocked(entry.ExportResult, cols)
	}
	return nil
}

func dialogModalPosition(totalRows, modalH, modalW, cols int, centered bool) (startR, padL int) {
	if centered {
		startR = (totalRows - modalH) / 2
	} else {
		// Upstream Dialog: paddingTop = dimensions.height / 4 (Yoga rounds 30/4=7.5 -> 8).
		startR = (totalRows + 2) / 4
		if startR+modalH > totalRows {
			startR = totalRows - modalH
		}
	}
	if startR < 0 {
		startR = 0
	}
	padL = (cols - modalW) / 2
	if padL < 0 {
		padL = 0
	}
	return startR, padL
}

// overlayDialogDimmed composites modal over a dimmed base frame (alpha ~0.41 matching upstream rgba(0,0,0,150)).
func overlayDialogDimmed(base, modal []string, cols int, centered bool) []string {
	if len(modal) == 0 || len(base) == 0 {
		return base
	}
	out := make([]string, len(base))
	for i, line := range base {
		out[i] = dimANSILine(line, 0.41)
	}
	modalW := visibleWidth(modal[0])
	startR, padL := dialogModalPosition(len(base), len(modal), modalW, cols, centered)
	for i, mline := range modal {
		r := startR + i
		if r < 0 || r >= len(out) {
			continue
		}
		left := clipANSI(out[r], padL)
		if lw := visibleWidth(left); lw < padL {
			left += strings.Repeat(" ", padL-lw)
		}
		right := ""
		rightStart := padL + visibleWidth(mline)
		if rightStart < cols {
			right = sliceANSIFrom(out[r], rightStart)
		}
		out[r] = left + mline + right
	}
	return out
}

// dimANSILine scales 24-bit ANSI foreground/background RGB values by factor in [0,1].
func dimANSILine(s string, factor float64) string {
	var b strings.Builder
	b.Grow(len(s))
	i := 0
	for i < len(s) {
		if s[i] == '\x1b' && i+1 < len(s) && s[i+1] == '[' {
			end := skipANSI(s, i)
			seq := s[i:end]
			b.WriteString(dimCSISeq(seq, factor))
			i = end
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func dimCSISeq(seq string, factor float64) string {
	if len(seq) < 4 || seq[len(seq)-1] != 'm' {
		return seq
	}
	params := strings.Split(seq[2:len(seq)-1], ";")
	changed := false
	for i := 0; i+4 < len(params); i++ {
		if (params[i] == "38" || params[i] == "48") && params[i+1] == "2" {
			var r, g, bl int
			if _, err := fmt.Sscanf(params[i+2], "%d", &r); err == nil {
				_, _ = fmt.Sscanf(params[i+3], "%d", &g)
				_, _ = fmt.Sscanf(params[i+4], "%d", &bl)
				params[i+2] = fmt.Sprintf("%d", int(float64(r)*factor))
				params[i+3] = fmt.Sprintf("%d", int(float64(g)*factor))
				params[i+4] = fmt.Sprintf("%d", int(float64(bl)*factor))
				changed = true
				i += 4
			}
		}
	}
	if !changed {
		return seq
	}
	return "\x1b[" + strings.Join(params, ";") + "m"
}

// sliceANSIFrom returns the suffix of s starting at visible column startCol, preserving active SGR state.
func sliceANSIFrom(s string, startCol int) string {
	if startCol <= 0 {
		return s
	}
	var activeSGR strings.Builder
	vis := 0
	i := 0
	for i < len(s) && vis < startCol {
		if s[i] == '\x1b' {
			end := skipANSI(s, i)
			seq := s[i:end]
			if seq == ansiReset {
				activeSGR.Reset()
			} else if strings.HasSuffix(seq, "m") {
				activeSGR.WriteString(seq)
			}
			i = end
			continue
		}
		r, sz := decodeRuneAt(s, i)
		vis += runeWidth(r)
		i += sz
	}
	if i >= len(s) {
		return ""
	}
	return activeSGR.String() + s[i:]
}

func decodeRuneAt(s string, i int) (rune, int) {
	if i >= len(s) {
		return 0, 0
	}
	for _, r := range s[i:] {
		return r, len(string(r))
	}
	return 0, 1
}

func (s *session) renderDialogAlertLocked(a *DialogAlertState, cols int) []string {
	if a == nil {
		return nil
	}
	maxW := dialogSizeWidth(a.Size)
	w := maxW
	if cols-4 < w {
		w = cols - 4
	}
	if w < 24 {
		w = 24
	}
	inset := 3
	innerW := w - inset*2
	if innerW < 12 {
		inset = 1
		innerW = w - 2
	}
	bg := s.theme.BackgroundPanel
	var out []string
	out = append(out, s.dialogRow("", inset, innerW))
	out = append(out, s.dialogHeaderRow(a.Title, inset, innerW))
	if a.Description != "" {
		out = append(out, s.dialogRow(fgHex(s.theme.TextMuted)+bgHex(bg)+sanitizeSingleRow(a.Description)+ansiReset, inset, innerW))
	}
	out = append(out, s.dialogRow("", inset, innerW))
	for _, rawLine := range strings.Split(a.Message, "\n") {
		if strings.HasPrefix(rawLine, "• ") {
			body := strings.TrimPrefix(rawLine, "• ")
			wrapped := wrapPlain(body, innerW-2)
			for wi, wl := range wrapped {
				if wi == 0 {
					out = append(out, s.dialogRow(fgHex(s.theme.Error)+bgHex(bg)+"• "+fgHex(s.theme.Text)+wl+ansiReset, inset, innerW))
				} else {
					out = append(out, s.dialogRow(fgHex(s.theme.TextMuted)+bgHex(bg)+"  "+wl+ansiReset, inset, innerW))
				}
			}
			continue
		}
		for _, line := range wrapPlain(rawLine, innerW) {
			out = append(out, s.dialogRow(fgHex(s.theme.Text)+bgHex(bg)+line+ansiReset, inset, innerW))
		}
	}
	if a.OKLabel != "__none__" {
		gap := a.FooterGap
		if gap < 1 {
			gap = 1
		}
		for range gap {
			out = append(out, s.dialogRow("", inset, innerW))
		}
		v2 := s.theme.ExpandV2Tokens()
		okLabel := a.OKLabel
		if okLabel == "" {
			okLabel = "ok"
		}
		btnFg := v2.TextActionPrimary.Resolve(StateFlags{Focused: true})
		btnBg := v2.BgActionPrimary.Resolve(StateFlags{Focused: true})
		btn := fgHex(btnFg) + bgHex(btnBg) + " " + okLabel + " " + ansiReset
		if a.FooterGap >= 2 {
			// Upstream DialogFooterItem (ui/dialog.tsx) renders plain text action without pill padding.
			btn = fgHex(s.theme.Text) + bgHex(bg) + okLabel + ansiReset
		}
		pad := innerW - visibleWidth(btn)
		if pad < 0 {
			pad = 0
		}
		out = append(out, s.dialogRow(bgHex(bg)+strings.Repeat(" ", pad)+ansiReset+btn, inset, innerW))
	}
	// Upstream DialogLayout (ui/dialog.tsx:165) always applies paddingBottom={1}.
	out = append(out, s.dialogRow("", inset, innerW))
	return out
}

func (s *session) renderDialogConfirmLocked(c *DialogConfirmState, cols int) []string {
	if c == nil {
		return nil
	}
	_, inset, innerW := dialogDimensions(cols, 60)
	bg := s.theme.BackgroundPanel
	var out []string
	out = append(out, s.dialogRow("", inset, innerW))
	out = append(out, s.dialogHeaderRow(c.Title, inset, innerW))
	out = append(out, s.dialogRow("", inset, innerW))
	for _, line := range wrapPlain(c.Message, innerW) {
		out = append(out, s.dialogRow(fgHex(s.theme.TextMuted)+bgHex(bg)+line+ansiReset, inset, innerW))
	}
	out = append(out, s.dialogRow("", inset, innerW))
	v2 := s.theme.ExpandV2Tokens()
	cancelLbl := c.CancelLabel
	if cancelLbl == "" {
		cancelLbl = "Cancel"
	}
	confirmLbl := c.ConfirmLabel
	if confirmLbl == "" {
		confirmLbl = "Confirm"
	}
	renderBtn := func(lbl string, active bool) string {
		if active {
			fg := v2.TextActionPrimary.Resolve(StateFlags{Focused: true})
			b := v2.BgActionPrimary.Resolve(StateFlags{Focused: true})
			return fgHex(fg) + bgHex(b) + " " + lbl + " " + ansiReset
		}
		fg := v2.TextActionSecondary.Resolve(StateFlags{})
		return fgHex(fg) + bgHex(bg) + " " + lbl + " " + ansiReset
	}
	row := renderBtn(cancelLbl, c.Active == 0) + bgHex(bg) + "  " + ansiReset + renderBtn(confirmLbl, c.Active == 1)
	pad := innerW - visibleWidth(row)
	if pad < 0 {
		pad = 0
	}
	out = append(out, s.dialogRow(bgHex(bg)+strings.Repeat(" ", pad)+ansiReset+row, inset, innerW))
	out = append(out, s.dialogRow("", inset, innerW))
	return out
}

func (s *session) renderDialogPromptLocked(p *DialogPromptState, cols int) []string {
	if p == nil {
		return nil
	}
	_, inset, innerW := dialogDimensions(cols, 60)
	bg := s.theme.BackgroundPanel
	var out []string
	out = append(out, s.dialogRow("", inset, innerW))
	out = append(out, s.dialogHeaderRow(p.Title, inset, innerW))
	if p.Description != "" {
		for _, dl := range wrapPlain(p.Description, innerW) {
			out = append(out, s.dialogRow(fgHex(s.theme.TextMuted)+bgHex(bg)+dl+ansiReset, inset, innerW))
		}
	}
	out = append(out, s.dialogRow("", inset, innerW))
	val := sanitizeSingleRow(p.Value)
	var inputLine string
	if val == "" {
		ph := p.Placeholder
		if ph == "" {
			ph = "Enter value..."
		}
		inputLine = fgHex(s.theme.TextMuted) + bgHex(bg) + ph + ansiReset
	} else {
		inputLine = fgHex(s.theme.Text) + bgHex(bg) + val + ansiReset
	}
	out = append(out, s.dialogRow(inputLine, inset, innerW))
	if p.Error != "" {
		out = append(out, s.dialogRow(fgHex(s.theme.Error)+bgHex(bg)+sanitizeSingleRow(p.Error)+ansiReset, inset, innerW))
	}
	out = append(out, s.dialogRow("", inset, innerW))
	submitBtn := fgHex(s.theme.Text) + bgHex(bg) + "Submit" + ansiReset
	pad := innerW - visibleWidth(submitBtn)
	if pad < 0 {
		pad = 0
	}
	out = append(out, s.dialogRow(bgHex(bg)+strings.Repeat(" ", pad)+ansiReset+submitBtn, inset, innerW))
	out = append(out, s.dialogRow("", inset, innerW))
	return out
}

func (s *session) renderDialogExportOptionsLocked(st *DialogExportOptionsState, cols int) []string {
	if st == nil {
		return nil
	}
	_, inset, innerW := dialogDimensions(cols, 60)
	bg := s.theme.BackgroundPanel
	selBg := s.theme.selectionBg()
	var out []string
	out = append(out, s.dialogRow("", inset, innerW))
	out = append(out, s.dialogHeaderRow("Export session", inset, innerW))
	out = append(out, s.dialogRow("", inset, innerW))

	inclLabel := func(v bool) string {
		if v {
			return "include"
		}
		return "exclude"
	}
	renderOptRow := func(idx int, label, val string) string {
		active := idx == st.SelectedRow
		rowBg := bg
		if active {
			rowBg = selBg
		}
		left := fgHex(s.theme.Text) + bgHex(rowBg) + label + ansiReset
		ch := DialogSelectChoiceSpec{Value: val}.Format(active)
		fg := s.theme.TextMuted
		if active {
			fg = s.theme.Text
		}
		right := fgHex(fg) + bgHex(rowBg) + ch + ansiReset
		// Upstream DialogSelectChoice overhangs 2 cols into the right inset when active (`‹ value ›`)
		// and aligns inactive values with the inner right edge (`value`).
		if active {
			overhang := 2
			if overhang > inset {
				overhang = inset
			}
			extW := innerW + overhang
			gap := extW - visibleWidth(left) - visibleWidth(right)
			if gap < 1 {
				gap = 1
			}
			content := left + bgHex(rowBg) + strings.Repeat(" ", gap) + ansiReset + right
			selBar := fgHex(s.theme.selectionBorder()) + bgHex(bg) + "┃" + ansiReset
			leftInner := ""
			if inset > 1 {
				leftInner = bgHex(rowBg) + strings.Repeat(" ", inset-1) + ansiReset
			}
			rightInner := bgHex(rowBg) + strings.Repeat(" ", inset-overhang) + ansiReset
			return selBar + leftInner + padRightBg(content, rowBg, extW) + rightInner
		}
		trimmedRight := fgHex(fg) + bgHex(rowBg) + strings.TrimSpace(ch) + ansiReset
		gap := innerW - visibleWidth(left) - visibleWidth(trimmedRight)
		if gap < 1 {
			gap = 1
		}
		content := left + bgHex(rowBg) + strings.Repeat(" ", gap) + ansiReset + trimmedRight
		return s.dialogRow(content, inset, innerW)
	}

	out = append(out, renderOptRow(0, "Format", st.Format))
	out = append(out, renderOptRow(1, "Location", st.Location))
	out = append(out, s.dialogRow("", inset, innerW))
	out = append(out, s.dialogRow(ansiBold+fgHex(s.theme.TextMuted)+bgHex(bg)+"Options"+ansiReset, inset, innerW))
	out = append(out, renderOptRow(2, "Thinking", inclLabel(st.IncludeThinking)))
	out = append(out, renderOptRow(3, "Tools", inclLabel(st.IncludeTools)))
	out = append(out, s.dialogRow("", inset, innerW))
	out = append(out, s.dialogRow("", inset, innerW))
	footer := fgHex(s.theme.Text) + bgHex(bg) + "copy" + ansiReset + bgHex(bg) + " " + ansiReset + fgHex(s.theme.TextMuted) + bgHex(bg) + "c" + ansiReset +
		bgHex(bg) + "   " + ansiReset +
		fgHex(s.theme.Text) + bgHex(bg) + "save to file" + ansiReset + bgHex(bg) + " " + ansiReset + fgHex(s.theme.TextMuted) + bgHex(bg) + "enter" + ansiReset
	pad := innerW - visibleWidth(footer)
	if pad < 0 {
		pad = 0
	}
	out = append(out, s.dialogRow(bgHex(bg)+strings.Repeat(" ", pad)+ansiReset+footer, inset, innerW))
	out = append(out, s.dialogRow("", inset, innerW))
	return out
}

func (s *session) renderDialogExportResultLocked(st *DialogExportResultState, cols int) []string {
	if st == nil {
		return nil
	}
	// Upstream DialogExportResult uses width=60 with inset=3 (content cols 33..87, innerW=54).
	w := cols - 8
	if w > 60 {
		w = 60
	}
	if w < 28 {
		w = cols - 2
	}
	inset := 3
	if w < 24 {
		inset = 1
	}
	innerW := w - inset*2
	if innerW < 6 {
		innerW = 6
	}
	bg := s.theme.BackgroundPanel
	var out []string
	out = append(out, s.dialogRow("", inset, innerW))
	out = append(out, s.dialogHeaderRow("Session exported", inset, innerW))
	out = append(out, s.dialogRow("", inset, innerW))
	// Upstream wraps "Saved to <path>" inline across innerW (breaking the path across lines
	// rather than kicking the whole path to line 2).
	fullText := "Saved to " + sanitizeSingleRow(st.Path)
	for _, line := range wrapHardPlain(fullText, innerW) {
		out = append(out, s.dialogRow(fgHex(s.theme.TextMuted)+bgHex(bg)+line+ansiReset, inset, innerW))
	}
	out = append(out, s.dialogRow("", inset, innerW))
	out = append(out, s.dialogRow("", inset, innerW))
	copyHint := fgHex(s.theme.Text) + bgHex(bg) + "copy path" + ansiReset + bgHex(bg) + " " + ansiReset + fgHex(s.theme.TextMuted) + bgHex(bg) + "c" + ansiReset
	if st.Copied {
		copyHint = fgHex(s.theme.Success) + bgHex(bg) + "✓ copied" + ansiReset
	}
	pad := innerW - visibleWidth(copyHint)
	if pad < 0 {
		pad = 0
	}
	out = append(out, s.dialogRow(bgHex(bg)+strings.Repeat(" ", pad)+ansiReset+copyHint, inset, innerW))
	out = append(out, s.dialogRow("", inset, innerW))
	return out
}

// wrapHardPlain wraps text at maxCols breaking long unbroken tokens (like file paths) cleanly
// so the first line starts with "Saved to /..." instead of wrapping after "Saved to".
func wrapHardPlain(text string, maxCols int) []string {
	if maxCols <= 0 {
		maxCols = 1
	}
	if text == "" {
		return []string{""}
	}
	var out []string
	var cur strings.Builder
	w := 0
	for _, r := range text {
		if r == '\n' {
			out = append(out, cur.String())
			cur.Reset()
			w = 0
			continue
		}
		rw := runeWidth(r)
		if w+rw > maxCols && w > 0 {
			out = append(out, cur.String())
			cur.Reset()
			w = 0
		}
		cur.WriteRune(r)
		w += rw
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// renderToastOverlayLocked composites the top-right floating toast card over frame lines.
// Matches upstream packages/tui/src/ui/toast.tsx:
//   - position="absolute" top=1 right=2 maxWidth=min(60, cols-6)
//   - SplitBorder `┃` left/right in feedback[variant].base on page background
//   - inner box: paddingLeft/Right=2, paddingTop/Bottom=1, backgroundColor=theme.background.raised.high (BackgroundElement)
//   - title row: bold title left, `› <ActionLabel>` (or `x`) right in TextMuted, marginBottom=1
//   - message lines in Text, word-wrapped with explicit newlines preserved.
func (s *session) renderToastOverlayLocked(lines []string, cols, rows int) []string {
	if s.dialogs == nil || len(lines) == 0 || cols < 24 {
		if s.dialogs != nil {
			s.dialogs.hasToastRect = false
		}
		return lines
	}
	item, more := s.dialogs.toasts.Current(time.Now())
	if item == nil {
		s.dialogs.hasToastRect = false
		return lines
	}
	borderColor := s.theme.Info
	switch item.Variant {
	case ToastSuccess:
		borderColor = s.theme.Success
	case ToastWarning:
		borderColor = s.theme.Warning
	case ToastError:
		borderColor = s.theme.Error
	}
	pageBg := s.theme.Background
	bg := s.theme.popupBg()
	maxW := 60
	if cols-6 < maxW {
		maxW = cols - 6
	}
	if maxW < 24 {
		maxW = 24
	}
	affordanceText := "x"
	if item.ActionLabel != "" {
		affordanceText = "› " + item.ActionLabel
	}
	affordanceFg := s.theme.TextMuted
	if item.Hovered {
		affordanceFg = s.theme.Primary
	}
	affordanceStyled := fgHex(affordanceFg) + bgHex(bg) + affordanceText + ansiReset
	// Upstream ui/toast.tsx:51 uses maxWidth={Math.min(60, cols-6)} (shrink-to-fit content).
	affW := visibleWidth(affordanceText)
	neededInner := 0
	if item.Title != "" {
		if w := visibleWidth(sanitizeSingleRow(item.Title)) + 2 + affW; w > neededInner {
			neededInner = w
		}
		for _, rawLine := range strings.Split(item.Message, "\n") {
			if w := visibleWidth(rawLine); w > neededInner {
				neededInner = w
			}
		}
	} else {
		for i, rawLine := range strings.Split(item.Message, "\n") {
			w := visibleWidth(rawLine)
			if i == 0 {
				w += 2 + affW
			}
			if w > neededInner {
				neededInner = w
			}
		}
	}
	if neededInner+6 < maxW {
		maxW = neededInner + 6
	}
	if maxW < 16 {
		maxW = 16
	}
	innerW := maxW - 6 // `┃` + 2 spaces + innerW + 2 spaces + `┃`
	if innerW < 10 {
		innerW = 10
	}
	borderL := fgHex(borderColor) + bgHex(pageBg) + "┃" + ansiReset
	borderR := fgHex(borderColor) + bgHex(pageBg) + "┃" + ansiReset
	padLine := func(content string) string {
		inner := bgHex(bg) + "  " + ansiReset + padRightBg(content, bg, innerW) + bgHex(bg) + "  " + ansiReset
		return borderL + inner + borderR
	}
	var card []string
	card = append(card, padLine("")) // paddingTop=1
	if item.Title != "" {
		affW := visibleWidth(affordanceText)
		titleAvail := innerW - affW - 2
		if titleAvail < 4 {
			titleAvail = 4
		}
		titleStr := clipANSI(sanitizeSingleRow(item.Title), titleAvail)
		gap := innerW - visibleWidth(titleStr) - affW
		if gap < 2 {
			gap = 2
		}
		tRow := ansiBold + fgHex(s.theme.Text) + bgHex(bg) + titleStr + ansiReset +
			bgHex(bg) + strings.Repeat(" ", gap) + ansiReset + affordanceStyled
		card = append(card, padLine(tRow))
		card = append(card, padLine("")) // marginBottom=1
		for _, rawLine := range strings.Split(item.Message, "\n") {
			for _, ml := range wrapToastLine(rawLine, innerW) {
				card = append(card, padLine(fgHex(s.theme.Text)+bgHex(bg)+ml+ansiReset))
			}
		}
	} else {
		affW := visibleWidth(affordanceText)
		msgAvail := innerW - affW - 2
		if msgAvail < 4 {
			msgAvail = 4
		}
		var msgLines []string
		for _, rawLine := range strings.Split(item.Message, "\n") {
			msgLines = append(msgLines, wrapToastLine(rawLine, msgAvail)...)
		}
		for i, ml := range msgLines {
			if i == 0 {
				gap := innerW - visibleWidth(ml) - affW
				if gap < 2 {
					gap = 2
				}
				row := fgHex(s.theme.Text) + bgHex(bg) + ml + ansiReset +
					bgHex(bg) + strings.Repeat(" ", gap) + ansiReset + affordanceStyled
				card = append(card, padLine(row))
			} else {
				card = append(card, padLine(fgHex(s.theme.Text)+bgHex(bg)+ml+ansiReset))
			}
		}
	}
	if more > 0 {
		card = append(card, padLine(""))
		card = append(card, padLine(fgHex(s.theme.TextMuted)+bgHex(bg)+fmt.Sprintf("+%d more", more)+ansiReset))
	}
	card = append(card, padLine("")) // paddingBottom=1

	out := make([]string, len(lines))
	copy(out, lines)
	startRow := 1
	padL := cols - maxW - 2
	if padL < 0 {
		padL = 0
	}
	s.dialogs.lastToastRect = toastRect{
		StartRow: startRow,
		EndRow:   startRow + len(card) - 1,
		StartCol: padL,
		EndCol:   padL + maxW - 1,
	}
	s.dialogs.hasToastRect = true
	for i, cl := range card {
		r := startRow + i
		if r < 0 || r >= len(out) {
			break
		}
		left := clipANSI(out[r], padL)
		if lw := visibleWidth(left); lw < padL {
			left += strings.Repeat(" ", padL-lw)
		}
		right := sliceANSIFrom(out[r], padL+visibleWidth(cl))
		out[r] = left + cl + right
	}
	return out
}

func wrapToastLine(s string, width int) []string {
	if width <= 0 || len(s) <= width {
		return []string{s}
	}
	// Upstream word-wrap splits on spaces, hyphens, or slashes when a long path exceeds width.
	var out []string
	rem := s
	for visibleWidth(rem) > width {
		cut := -1
		w := 0
		for i, r := range rem {
			rw := runeWidth(r)
			if w+rw > width {
				break
			}
			w += rw
			if r == ' ' || r == '-' || r == '/' {
				cut = i + len(string(r))
			}
		}
		if cut <= 0 {
			// Hard break at width.
			w = 0
			for i, r := range rem {
				rw := runeWidth(r)
				if w+rw > width {
					cut = i
					break
				}
				w += rw
			}
		}
		if cut <= 0 {
			break
		}
		part := strings.TrimRight(rem[:cut], " ")
		out = append(out, part)
		rem = strings.TrimLeft(rem[cut:], " ")
	}
	if rem != "" || len(out) == 0 {
		out = append(out, rem)
	}
	return out
}
