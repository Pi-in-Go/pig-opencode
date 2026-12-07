package frontend

import (
	"fmt"
	"strings"
	"unicode"

	fe "github.com/MichaelKinsy/PiG/extensions/sdk/frontend"
)

// SelectPolicy controls how moveSelection handles out-of-bounds indices.
type SelectPolicy int

const (
	SelectClamp SelectPolicy = iota
	SelectWrap
)

// reconcileSelection clamps selected to [0, count-1] (or 0 when count <= 0).
// Matches packages/tui/src/ui/select-controller.ts:reconcileSelection.
func reconcileSelection(selected, count int) int {
	if count <= 0 {
		return 0
	}
	if selected < 0 {
		return 0
	}
	if selected >= count {
		return count - 1
	}
	return selected
}

// moveSelection applies delta to selected with clamp or wrap policy.
// Matches packages/tui/src/ui/select-controller.ts:moveSelection.
func moveSelection(selected, count, delta int, policy SelectPolicy) int {
	if count <= 0 {
		return 0
	}
	next := selected + delta
	if policy == SelectClamp {
		return reconcileSelection(next, count)
	}
	if next < 0 {
		return count - 1
	}
	if next >= count {
		return 0
	}
	return next
}

// revealSelectionOffset ensures selected is within [offset, offset+limit).
// Matches packages/tui/src/ui/select-controller.ts:revealSelectionOffset.
func revealSelectionOffset(offset, count, limit, selected int) int {
	maxOff := maxSelectOffset(count, limit)
	if selected < offset {
		if selected < 0 {
			return 0
		}
		if selected > maxOff {
			return maxOff
		}
		return selected
	}
	if selected >= offset+limit {
		v := selected - limit + 1
		if v > maxOff {
			return maxOff
		}
		if v < 0 {
			return 0
		}
		return v
	}
	if offset < 0 {
		return 0
	}
	if offset > maxOff {
		return maxOff
	}
	return offset
}

// reconcileSelectionWindow clamps selected inside the visible window [offset, offset+limit-1].
func reconcileSelectionWindow(selected, count, limit, offset int) int {
	if count <= 0 {
		return 0
	}
	first := reconcileSelection(offset, count)
	if limit < 1 {
		limit = 1
	}
	last := first + limit - 1
	if last >= count {
		last = count - 1
	}
	if selected < first {
		return first
	}
	if selected > last {
		return last
	}
	return selected
}

// moveSelectionOffset scrolls a viewport with a 2-row margin around selected.
func moveSelectionOffset(offset, count, limit, selected, direction int) int {
	maxOff := maxSelectOffset(count, limit)
	margin := (limit - 1) / 2
	if margin > 2 {
		margin = 2
	}
	if margin < 0 {
		margin = 0
	}
	if direction < 0 && selected < offset+margin {
		v := selected - margin
		if v < 0 {
			return 0
		}
		if v > maxOff {
			return maxOff
		}
		return v
	}
	if direction > 0 && selected > offset+limit-margin-1 {
		v := selected - limit + margin + 1
		if v < 0 {
			return 0
		}
		if v > maxOff {
			return maxOff
		}
		return v
	}
	if offset < 0 {
		return 0
	}
	if offset > maxOff {
		return maxOff
	}
	return offset
}

func maxSelectOffset(count, limit int) int {
	if count <= limit || limit <= 0 {
		return 0
	}
	return count - limit
}

// DialogSize matches upstream DialogSize ("medium" | "large" | "xlarge").
type DialogSize string

const (
	DialogSizeMedium DialogSize = "medium"
	DialogSizeLarge  DialogSize = "large"
	DialogSizeXLarge DialogSize = "xlarge"
)

const (
	dialogInset     = 3
	dialogListInset = dialogInset + 1 // 4: reserves 1-cell gutter for ┃ bar / ▪ marker
)

// dialogSizeWidth returns upstream dialogWidth(size): 60 / 88 / 116.
func dialogSizeWidth(size DialogSize) int {
	switch size {
	case DialogSizeXLarge:
		return 116
	case DialogSizeLarge:
		return 88
	default:
		return 60
	}
}

// dialogSelectContentWidth matches packages/tui/src/ui/dialog-select.tsx:dialogSelectContentWidth.
func dialogSelectContentWidth(dw int) int {
	w := dw - dialogListInset*2 - 4
	if w < 10 {
		return 10
	}
	return w
}

// fuzzyScore scores how well needle matches target in [0, 1].
// Returns (score, matched). Higher is better; exact prefix and word-boundary
// matches score higher, mirroring fuzzysort's ranking semantics.
func fuzzyScore(needle, target string) (float64, bool) {
	n := strings.ToLower(strings.TrimSpace(needle))
	if n == "" {
		return 1.0, true
	}
	t := strings.ToLower(target)
	if t == "" {
		return 0, false
	}
	if t == n {
		return 1.0, true
	}
	if strings.HasPrefix(t, n) {
		return 0.95 - 0.05*float64(len(t)-len(n))/float64(len(t)+1), true
	}
	if idx := strings.Index(t, n); idx >= 0 {
		boundaryBonus := 0.0
		if idx == 0 || isWordBoundary(rune(t[idx-1])) {
			boundaryBonus = 0.08
		}
		return 0.78 + boundaryBonus - 0.10*float64(idx)/float64(len(t)+1), true
	}

	// Subsequence fuzzy match.
	nr := []rune(n)
	tr := []rune(t)
	ni := 0
	consecutive := 0
	maxConsec := 0
	boundaryHits := 0
	firstIdx := -1
	lastIdx := -1
	for ti, ch := range tr {
		if ch == nr[ni] {
			if firstIdx < 0 {
				firstIdx = ti
			}
			if lastIdx == ti-1 {
				consecutive++
			} else {
				consecutive = 1
			}
			if consecutive > maxConsec {
				maxConsec = consecutive
			}
			if ti == 0 || isWordBoundary(tr[ti-1]) {
				boundaryHits++
			}
			lastIdx = ti
			ni++
			if ni == len(nr) {
				break
			}
		}
	}
	if ni < len(nr) {
		return 0, false
	}
	span := float64(lastIdx - firstIdx + 1)
	compactness := float64(len(nr)) / span
	consecRatio := float64(maxConsec) / float64(len(nr))
	boundaryRatio := float64(boundaryHits) / float64(len(nr))
	posPenalty := float64(firstIdx) / float64(len(tr)+1)
	score := 0.35 + 0.30*compactness + 0.18*consecRatio + 0.12*boundaryRatio - 0.10*posPenalty
	if score < 0.01 {
		score = 0.01
	}
	if score > 0.77 {
		score = 0.77
	}
	return score, true
}

func isWordBoundary(r rune) bool {
	return r == ' ' || r == '-' || r == '_' || r == '/' || r == '.' || r == ':' || unicode.IsSpace(r)
}

// DialogSelectOption is a single selectable row in DialogSelect.
type DialogSelectOption struct {
	Value             string
	Title             string
	Description       string
	SearchText        string
	SearchDescription string
	SearchFooter      string
	Details           []string
	Footer            string
	FooterColor       string
	FooterOverhang    int
	TitleWidth        int
	TruncateLeft      bool
	Category          string
	Disabled          bool
	Bg                string
	Fg                string
	Gutter            string
	GutterColor       string
	Margin            string
	Detail            string
	Choice            *DialogSelectChoiceSpec
	OnSelect          func(dm *dialogManager) DialogActionResult
}

// DialogSelectChoiceSpec renders upstream DialogSelectChoice:
// inactive: `  value  `, active stepper: `‹ value ›`, active submenu: `  value ↵`.
type DialogSelectChoiceSpec struct {
	Value string
	Open  bool // true => `  value ↵`, false => `‹ value ›`
}

// FormatChoice renders DialogSelectChoice text.
func (c DialogSelectChoiceSpec) Format(active bool) string {
	if !active {
		return "  " + c.Value + "  "
	}
	if c.Open {
		return "  " + c.Value + " ↵"
	}
	return "‹ " + c.Value + " ›"
}

// DialogSelectAction is a footer/keyboard action bound to a DialogSelect.
type DialogSelectAction struct {
	Command    string
	Key        string // display label e.g. "ctrl+f", "ctrl+d"
	MatchKey   string // key match spec e.g. "ctrl+f", "ctrl+d", "ctrl+a", "ctrl+r", "space"
	Title      string
	TitleFn    func(opt *DialogSelectOption) string
	RequireSel bool   // true => disabled when no option selected
	Group      string // "primary" or "secondary"
	Hidden     bool
	Disabled   bool
	DisabledFn func(opt *DialogSelectOption) bool
	OnTrigger  func(opt *DialogSelectOption, dm *dialogManager) DialogActionResult
}

func (a DialogSelectAction) resolveTitle(opt *DialogSelectOption) string {
	if a.TitleFn != nil {
		return a.TitleFn(opt)
	}
	return a.Title
}

func (a DialogSelectAction) isDisabled(opt *DialogSelectOption) bool {
	if a.RequireSel && opt == nil {
		return true
	}
	if a.DisabledFn != nil {
		return a.DisabledFn(opt)
	}
	return a.Disabled
}

// DialogFooterHint is a non-interactive hint rendered in the dialog footer.
type DialogFooterHint struct {
	Title string
	Label string
	Group string // "primary" or "secondary"
}

// DialogActionResult describes side-effects returned by dialog interactions.
type DialogActionResult struct {
	Handled bool
	Close   bool
	SendCmd string
	Act     *fe.Action
	Edit    *fe.Edit
	Toast   *ToastItem
}

// DialogSelectConfig configures a generic searchable/categorized list picker.
type DialogSelectConfig struct {
	ID                string
	Title             string
	TitleSuffix       string
	Description       string
	Size              DialogSize
	Centered          bool
	SearchInTitle     bool
	TitlePlaceholder  string
	Placeholder       string
	RenderFilter      *bool // nil defaults to true
	SkipFilter        bool
	Flat              bool
	FilterThreshold   float64
	Current           string
	FocusTarget       string
	FocusCurrent      *bool // nil defaults to true
	PreserveSelection bool
	Locked            bool
	SectionNavigation bool
	EmptyMessage      string
	NoMatchMessage    string
	Options           []DialogSelectOption
	SearchFn          func(query string) []DialogSelectOption
	Actions           []DialogSelectAction
	FooterHints       []DialogFooterHint
	OnMove            func(opt DialogSelectOption)
	OnFilter          func(query string, filtered []DialogSelectOption)
	OnSelect          func(opt DialogSelectOption, dm *dialogManager) DialogActionResult
	OnCancel          func(dm *dialogManager) DialogActionResult
}

type dialogSelectGroup struct {
	Category string
	Options  []DialogSelectOption
}

type dialogSelectEntry struct {
	IsHeader bool
	Header   string
	First    bool
	Option   DialogSelectOption
	FlatIdx  int
}

// DialogSelectState holds runtime state for an active DialogSelect modal.
type DialogSelectState struct {
	Cfg      DialogSelectConfig
	Filter   string
	Selected int
	Scroll   int

	// Last-rendered screen geometry for mouse hit-testing (0-based row/col).
	LastStartRow int
	LastPadLeft  int
	LastWidth    int
	LastRowMap   map[int]int // screen row -> flat option index

	selectionValue string
	hasSelection   bool
	resetSelection bool
}

// NewDialogSelect creates a DialogSelectState initialized to Current/FocusTarget.
func NewDialogSelect(cfg DialogSelectConfig) *DialogSelectState {
	if cfg.Size == "" {
		cfg.Size = DialogSizeMedium
	}
	st := &DialogSelectState{
		Cfg:        cfg,
		LastRowMap: make(map[int]int),
	}
	st.focusInitial()
	return st
}

func (d *DialogSelectState) renderFilterEnabled() bool {
	if d.Cfg.RenderFilter == nil {
		return true
	}
	return *d.Cfg.RenderFilter
}

func (d *DialogSelectState) focusCurrentEnabled() bool {
	if d.Cfg.FocusCurrent == nil {
		return true
	}
	return *d.Cfg.FocusCurrent
}

func (d *DialogSelectState) focusInitial() {
	target := d.Cfg.FocusTarget
	if target == "" {
		target = d.Cfg.Current
	}
	if target == "" || !d.focusCurrentEnabled() {
		return
	}
	flat := d.Flat()
	for i, opt := range flat {
		if opt.Value == target {
			d.Selected = i
			d.selectionValue = opt.Value
			d.hasSelection = true
			return
		}
	}
}

// Filtered returns active (non-disabled) options matching the current filter.
// Mirrors upstream fuzzysort weighted scoring: title*2 + category*1 + searchText*1.
func (d *DialogSelectState) Filtered() []DialogSelectOption {
	if d.Cfg.SearchFn != nil {
		raw := d.Cfg.SearchFn(d.Filter)
		out := make([]DialogSelectOption, 0, len(raw))
		for _, o := range raw {
			if !o.Disabled {
				out = append(out, o)
			}
		}
		return out
	}
	enabled := make([]DialogSelectOption, 0, len(d.Cfg.Options))
	for _, o := range d.Cfg.Options {
		if !o.Disabled {
			enabled = append(enabled, o)
		}
	}
	if d.Cfg.SkipFilter || !d.renderFilterEnabled() {
		return enabled
	}
	needle := strings.TrimSpace(d.Filter)
	if needle == "" {
		return enabled
	}
	type scored struct {
		opt   DialogSelectOption
		score float64
		orig  int
	}
	threshold := d.Cfg.FilterThreshold
	var hits []scored
	for i, o := range enabled {
		ts, tok := fuzzyScore(needle, o.Title)
		cs, cok := fuzzyScore(needle, o.Category)
		ss, sok := fuzzyScore(needle, o.SearchText)
		if !tok && !cok && !sok {
			continue
		}
		// Weighted score matching upstream: title*2 + category + searchText, normalized to [0,1].
		// Also accept a strong match in any single field.
		total := 0.0
		if tok {
			total += ts * 2.0
		}
		if cok {
			total += cs
		}
		if sok {
			total += ss
		}
		bestSingle := ts
		if cs > bestSingle {
			bestSingle = cs
		}
		if ss > bestSingle {
			bestSingle = ss
		}
		if threshold > 0 && bestSingle < threshold && total/4.0 < threshold {
			continue
		}
		hits = append(hits, scored{opt: o, score: total, orig: i})
	}
	// Stable insertion/sort by descending score.
	for i := 1; i < len(hits); i++ {
		cur := hits[i]
		j := i - 1
		for j >= 0 && hits[j].score < cur.score {
			hits[j+1] = hits[j]
			j--
		}
		hits[j+1] = cur
	}
	out := make([]DialogSelectOption, len(hits))
	for i, h := range hits {
		out[i] = h.opt
	}
	return out
}

func (d *DialogSelectState) shouldFlatten() bool {
	return d.Cfg.SearchFn != nil || (d.Cfg.Flat && len(d.Filter) > 0)
}

func (d *DialogSelectState) grouped() []dialogSelectGroup {
	items := d.Filtered()
	if len(items) == 0 {
		return nil
	}
	if d.shouldFlatten() {
		return []dialogSelectGroup{{Category: "", Options: items}}
	}
	var groups []dialogSelectGroup
	idxByCat := make(map[string]int)
	for _, opt := range items {
		cat := opt.Category
		idx, ok := idxByCat[cat]
		if !ok {
			idx = len(groups)
			idxByCat[cat] = idx
			groups = append(groups, dialogSelectGroup{Category: cat})
		}
		groups[idx].Options = append(groups[idx].Options, opt)
	}
	return groups
}

// Flat returns all currently visible options in display order.
func (d *DialogSelectState) Flat() []DialogSelectOption {
	groups := d.grouped()
	var out []DialogSelectOption
	for _, g := range groups {
		out = append(out, g.Options...)
	}
	return out
}

// SelectedOption returns the currently highlighted option, or nil.
func (d *DialogSelectState) SelectedOption() *DialogSelectOption {
	flat := d.Flat()
	if len(flat) == 0 {
		return nil
	}
	idx := reconcileSelection(d.Selected, len(flat))
	d.Selected = idx
	opt := flat[idx]
	return &opt
}

// SetOptions updates the option list while preserving selection when configured.
func (d *DialogSelectState) SetOptions(opts []DialogSelectOption) {
	d.Cfg.Options = opts
	flat := d.Flat()
	if len(flat) == 0 {
		d.Selected = 0
		return
	}
	if d.Cfg.PreserveSelection && d.hasSelection {
		for i, opt := range flat {
			if opt.Value == d.selectionValue {
				d.Selected = i
				return
			}
		}
	}
	d.Selected = reconcileSelection(d.Selected, len(flat))
	d.selectionValue = flat[d.Selected].Value
	d.hasSelection = true
}

// SetFilter updates the filter query, reconciles selection, and notifies OnFilter.
func (d *DialogSelectState) SetFilter(value string) {
	if d.Cfg.Locked {
		return
	}
	d.Filter = value
	flat := d.Flat()
	if len(value) > 0 {
		d.resetSelection = true
		d.Selected = 0
		if len(flat) > 0 {
			d.selectionValue = flat[0].Value
			d.hasSelection = true
		}
	} else {
		d.resetSelection = false
		d.focusInitial()
		d.Selected = reconcileSelection(d.Selected, len(flat))
	}
	if d.Cfg.OnFilter != nil {
		d.Cfg.OnFilter(value, flat)
	}
}

// MoveTo moves selection by option Value (imperative ref API).
func (d *DialogSelectState) MoveTo(value string) bool {
	flat := d.Flat()
	for i, opt := range flat {
		if opt.Value == value {
			d.moveToIndex(i)
			return true
		}
	}
	return false
}

func (d *DialogSelectState) moveToIndex(idx int) {
	flat := d.Flat()
	if len(flat) == 0 {
		d.Selected = 0
		return
	}
	d.Selected = reconcileSelection(idx, len(flat))
	opt := flat[d.Selected]
	d.selectionValue = opt.Value
	d.hasSelection = true
	if d.Cfg.OnMove != nil {
		d.Cfg.OnMove(opt)
	}
}

// Move moves selection by delta with wrap-around (Up=-1, Down=+1, PgUp=-10, PgDn=+10).
func (d *DialogSelectState) Move(delta int) {
	if d.Cfg.Locked {
		return
	}
	flat := d.Flat()
	if len(flat) == 0 {
		return
	}
	next := moveSelection(d.Selected, len(flat), delta, SelectWrap)
	d.moveToIndex(next)
}

// MoveHome jumps to the first item.
func (d *DialogSelectState) MoveHome() {
	if d.Cfg.Locked {
		return
	}
	d.moveToIndex(0)
}

// MoveEnd jumps to the last item.
func (d *DialogSelectState) MoveEnd() {
	if d.Cfg.Locked {
		return
	}
	flat := d.Flat()
	if len(flat) == 0 {
		return
	}
	d.moveToIndex(len(flat) - 1)
}

// MoveSection jumps to the first item of the previous (-1) or next (+1) category section with wrap-around.
func (d *DialogSelectState) MoveSection(dir int) {
	if d.Cfg.Locked {
		return
	}
	groups := d.grouped()
	if len(groups) == 0 {
		return
	}
	sel := d.SelectedOption()
	curGroup := 0
	if sel != nil {
		for i, g := range groups {
			if g.Category == sel.Category {
				curGroup = i
				break
			}
		}
	}
	nextGroup := (curGroup + dir + len(groups)) % len(groups)
	targetIdx := 0
	for i := 0; i < nextGroup; i++ {
		targetIdx += len(groups[i].Options)
	}
	d.moveToIndex(targetIdx)
}

// Submit invokes the selected option's OnSelect and/or the config's OnSelect.
func (d *DialogSelectState) Submit(dm *dialogManager) DialogActionResult {
	if d.Cfg.Locked {
		return DialogActionResult{Handled: true}
	}
	opt := d.SelectedOption()
	if opt == nil {
		return DialogActionResult{Handled: true}
	}
	if opt.OnSelect != nil {
		res := opt.OnSelect(dm)
		if res.Handled || res.Close || res.SendCmd != "" || res.Toast != nil {
			res.Handled = true
			return res
		}
	}
	if d.Cfg.OnSelect != nil {
		res := d.Cfg.OnSelect(*opt, dm)
		res.Handled = true
		return res
	}
	return DialogActionResult{Handled: true, Close: true}
}

// TriggerAction fires the first matching visible, enabled action for matchKey.
func (d *DialogSelectState) TriggerAction(matchKey string, dm *dialogManager) (DialogActionResult, bool) {
	if d.Cfg.Locked {
		return DialogActionResult{}, false
	}
	opt := d.SelectedOption()
	for _, act := range d.Cfg.Actions {
		if act.Hidden || act.MatchKey == "" {
			continue
		}
		if strings.EqualFold(act.MatchKey, matchKey) {
			if act.isDisabled(opt) {
				return DialogActionResult{Handled: true}, true
			}
			if act.OnTrigger != nil {
				res := act.OnTrigger(opt, dm)
				res.Handled = true
				return res, true
			}
			return DialogActionResult{Handled: true}, true
		}
	}
	return DialogActionResult{}, false
}

// HandleMouse processes SGR mouse hover/down/up on dialog rows (0-based screen row/col).
func (d *DialogSelectState) HandleMouse(row, col int, pressed, release, motion bool, dm *dialogManager) (DialogActionResult, bool) {
	if d.Cfg.Locked {
		return DialogActionResult{}, false
	}
	inBox := col >= d.LastPadLeft && col < d.LastPadLeft+d.LastWidth
	if !inBox {
		if release && !motion {
			// Click outside modal backdrop closes dialog.
			if d.Cfg.OnCancel != nil {
				res := d.Cfg.OnCancel(dm)
				res.Handled = true
				return res, true
			}
			return DialogActionResult{Handled: true, Close: true}, true
		}
		return DialogActionResult{}, false
	}
	idx, ok := d.LastRowMap[row]
	if !ok {
		return DialogActionResult{Handled: true}, true
	}
	if motion {
		if idx != d.Selected {
			d.moveToIndex(idx)
		}
		return DialogActionResult{Handled: true}, true
	}
	if pressed {
		d.moveToIndex(idx)
		return DialogActionResult{Handled: true}, true
	}
	if release {
		d.moveToIndex(idx)
		return d.Submit(dm), true
	}
	return DialogActionResult{Handled: true}, true
}

// Render renders the DialogSelect modal as a slice of ANSI rows.
func (d *DialogSelectState) Render(s *session, cols, rows int) []string {
	maxW := dialogSizeWidth(d.Cfg.Size)
	w, inset, innerW := dialogDimensions(cols, maxW)
	bg := s.theme.BackgroundPanel
	selBg := s.theme.selectionBg()
	flatten := d.shouldFlatten()
	groups := d.grouped()

	var out []string
	// Top padding row.
	out = append(out, s.dialogRow("", inset, innerW))

	// Header row (searchInTitle vs title + separate search input).
	if d.Cfg.SearchInTitle && d.renderFilterEnabled() {
		q := sanitizeSingleRow(d.Filter)
		placeholder := d.Cfg.TitlePlaceholder
		if placeholder == "" {
			placeholder = d.Cfg.Placeholder
		}
		if placeholder == "" {
			placeholder = "Search"
		}
		left := fgHex(s.theme.TextMuted) + bgHex(bg) + placeholder + ansiReset
		if q != "" {
			left = fgHex(s.theme.Text) + bgHex(bg) + q + fgHex("#080808") + bgHex(s.theme.Primary) + " " + ansiReset
		}
		right := fgHex(s.theme.TextMuted) + bgHex(bg) + "esc" + ansiReset
		gap := innerW - visibleWidth(left) - visibleWidth(right)
		if gap < 1 {
			gap = 1
		}
		out = append(out, s.dialogRow(left+bgHex(bg)+strings.Repeat(" ", gap)+ansiReset+right, inset, innerW))
	} else {
		title := d.Cfg.Title
		if title == "" {
			title = "Select"
		}
		left := ansiBold + fgHex(s.theme.Text) + bgHex(bg) + title + ansiReset
		if d.Cfg.TitleSuffix != "" {
			left += fgHex(s.theme.TextMuted) + bgHex(bg) + d.Cfg.TitleSuffix + ansiReset
		}
		right := fgHex(s.theme.TextMuted) + bgHex(bg) + "esc" + ansiReset
		gap := innerW - visibleWidth(left) - visibleWidth(right)
		if gap < 1 {
			gap = 1
		}
		out = append(out, s.dialogRow(left+bgHex(bg)+strings.Repeat(" ", gap)+ansiReset+right, inset, innerW))
		if d.Cfg.Description != "" {
			for _, dl := range wrapPlain(d.Cfg.Description, innerW) {
				out = append(out, s.dialogRow(fgHex(s.theme.TextMuted)+bgHex(bg)+dl+ansiReset, inset, innerW))
			}
		}
		if d.renderFilterEnabled() {
			out = append(out, s.dialogRow("", inset, innerW))
			q := sanitizeSingleRow(d.Filter)
			placeholder := d.Cfg.Placeholder
			if placeholder == "" {
				placeholder = "Search"
			}
			line := fgHex(s.theme.TextMuted) + bgHex(bg) + placeholder + ansiReset
			if q != "" {
				line = fgHex(s.theme.Text) + bgHex(bg) + q + fgHex("#080808") + bgHex(s.theme.Primary) + " " + ansiReset
			}
			out = append(out, s.dialogRow(line, inset, innerW))
		}
	}
	// Blank separator after header.
	out = append(out, s.dialogRow("", inset, innerW))

	// Build flat list of entries (category headers + options).
	var entries []dialogSelectEntry
	flatIdx := 0
	for gi, g := range groups {
		if g.Category != "" {
			entries = append(entries, dialogSelectEntry{
				IsHeader: true,
				Header:   g.Category,
				First:    gi == 0,
			})
		}
		for _, opt := range g.Options {
			entries = append(entries, dialogSelectEntry{
				Option:  opt,
				FlatIdx: flatIdx,
			})
			flatIdx++
		}
	}

	// Empty / no-match states.
	d.LastRowMap = make(map[int]int)
	if len(entries) == 0 {
		msg := d.Cfg.EmptyMessage
		if msg == "" {
			msg = "No items available"
		}
		if d.renderFilterEnabled() && len(d.Filter) > 0 {
			msg = d.Cfg.NoMatchMessage
			if msg == "" {
				msg = "No results found"
			}
		}
		out = append(out, s.dialogRow(fgHex(s.theme.TextMuted)+bgHex(bg)+msg+ansiReset, inset, innerW))
	} else {
		// Upstream dialog-select.tsx:270-285:
		//   limit = floor(rows/2) - 6
		//   visible scrollbox height is capped at `limit` terminal rows, where each
		//   non-first category header takes 2 rows (1 blank spacer + 1 header) and
		//   each first header or option takes 1 row (plus any option.Details rows).
		limit := rows/2 - 6
		if limit < 5 {
			limit = 5
		}
		if limit > 16 {
			limit = 16
		}
		// Find selected entry index inside entries.
		selEntryIdx := 0
		for i, e := range entries {
			if !e.IsHeader && e.FlatIdx == d.Selected {
				selEntryIdx = i
				break
			}
		}
		entryHeight := func(idx int, isFirstVisible bool) int {
			e := entries[idx]
			if e.IsHeader {
				if !e.First && !isFirstVisible {
					return 2
				}
				return 1
			}
			return 1 + len(e.Option.Details)
		}
		start := 0
		// Center the initially focused current item when it lies beyond the first viewport
		// (matches upstream DialogSelect scrollTo centering for /themes).
		if selEntryIdx >= limit {
			start = selEntryIdx - limit/2
			if start < 0 {
				start = 0
			}
			if start+limit > len(entries) {
				start = len(entries) - limit
				if start < 0 {
					start = 0
				}
			}
		}
		// Ensure selEntryIdx fits within `limit` rendered rows.
		for start < selEntryIdx {
			h := 0
			for j := start; j <= selEntryIdx; j++ {
				h += entryHeight(j, j == start)
			}
			if h <= limit {
				break
			}
			start++
		}
		usedRows := 0
		for i := start; i < len(entries); i++ {
			e := entries[i]
			need := entryHeight(i, i == start)
			if usedRows > 0 && usedRows+need > limit {
				break
			}
			usedRows += need
			if e.IsHeader {
				if !e.First && i > start {
					out = append(out, s.dialogRow("", inset, innerW))
				}
				hdr := ansiBold + fgHex(s.theme.TextMuted) + bgHex(bg) + sanitizeSingleRow(e.Header) + ansiReset
				out = append(out, s.dialogRow(hdr, inset, innerW))
				continue
			}
			opt := e.Option
			active := !d.Cfg.Locked && e.FlatIdx == d.Selected
			current := d.Cfg.Current != "" && opt.Value == d.Cfg.Current

			rowBg := bg
			if active {
				rowBg = selBg
				if opt.Bg != "" {
					rowBg = opt.Bg
				}
			}
			titleFg := s.theme.Text
			if active && opt.Fg != "" {
				titleFg = opt.Fg
			}
			secFg := s.theme.TextMuted

			// Footer text (choice widget or string).
			footerText := opt.Footer
			if flatten {
				if opt.SearchFooter != "" {
					footerText = opt.SearchFooter
				} else if opt.Category != "" {
					footerText = opt.Category
				}
			}
			if opt.Choice != nil {
				footerText = opt.Choice.Format(active)
			}
			footerFg := secFg
			if opt.FooterColor != "" {
				footerFg = opt.FooterColor
			} else if opt.Choice != nil && active {
				footerFg = titleFg
			}

			// Description text.
			descText := opt.Description
			if flatten && opt.SearchDescription != "" {
				descText = opt.SearchDescription
			} else if !flatten && descText == opt.Category {
				descText = ""
			}

			titleStr := opt.Title
			if !strings.HasSuffix(titleStr, " ") {
				titleStr = sanitizeSingleRow(titleStr)
			}
			if opt.TitleWidth > 0 {
				if opt.TruncateLeft {
					titleStr = truncateLeft(titleStr, opt.TitleWidth)
				} else {
					titleStr = clipANSI(titleStr, opt.TitleWidth)
				}
			}

			// Assemble row inner content.
			rightPart := ""
			rightW := 0
			if footerText != "" {
				ft := footerText
				if opt.Choice == nil {
					ft = sanitizeSingleRow(ft)
				}
				rightPart = fgHex(footerFg) + bgHex(rowBg) + ft + ansiReset
				rightW = visibleWidth(ft)
			}
			availLeft := innerW
			if rightW > 0 {
				availLeft = innerW - rightW - 2
				if availLeft < 4 {
					availLeft = 4
				}
			}
			leftPart := fgHex(titleFg) + bgHex(rowBg) + clipANSI(titleStr, availLeft) + ansiReset
			if descText != "" {
				rem := availLeft - visibleWidth(titleStr) - 1
				if rem > 3 {
					leftPart += bgHex(rowBg) + " " + ansiReset + fgHex(secFg) + bgHex(rowBg) + clipANSI(sanitizeSingleRow(descText), rem) + ansiReset
				}
			}
			overhang := 0
			if opt.FooterOverhang > 0 && opt.FooterOverhang < inset {
				overhang = opt.FooterOverhang
			}
			rowInner := innerW + overhang
			content := leftPart
			if rightW > 0 {
				gap := rowInner - visibleWidth(leftPart) - rightW
				if gap < 1 {
					gap = 1
				}
				content = leftPart + bgHex(rowBg) + strings.Repeat(" ", gap) + ansiReset + rightPart
			}

			// Prefix marker/gutter (`▪ ` for current, or custom gutter).
			prefix := ""
			if opt.Gutter != "" {
				gFg := titleFg
				if opt.GutterColor != "" {
					gFg = opt.GutterColor
				} else if current && !active {
					gFg = s.theme.Primary
				}
				prefix = fgHex(gFg) + bgHex(rowBg) + opt.Gutter + " " + ansiReset
			} else if current {
				prefix = fgHex(s.theme.Primary) + bgHex(rowBg) + "▪ " + ansiReset
			}

			rowIdx := len(out)
			if active {
				if opt.Bg != "" {
					out = append(out, s.dialogSelectedRowCustom(prefix, content, opt.Bg, inset, innerW))
				} else if overhang > 0 {
					rail := fgHex(s.theme.selectionBorder()) + bgHex(s.theme.BackgroundPanel) + "┃" + ansiReset
					padL := bgHex(selBg) + strings.Repeat(" ", inset-1) + ansiReset
					padR := bgHex(selBg) + strings.Repeat(" ", inset-overhang) + ansiReset
					out = append(out, rail+padL+padRightBg(content, selBg, rowInner)+padR)
				} else if prefix != "" {
					out = append(out, s.dialogSelectedRowWithPrefix(prefix, content, inset, innerW))
				} else {
					out = append(out, s.dialogSelectedRow(content, inset, innerW))
				}
			} else if prefix != "" {
				padBefore := inset - visibleWidth(prefix)
				if padBefore < 0 {
					padBefore = 0
				}
				out = append(out, bgHex(bg)+strings.Repeat(" ", padBefore)+ansiReset+prefix+padRightBg(content, bg, rowInner)+bgHex(bg)+strings.Repeat(" ", inset-overhang)+ansiReset)
			} else if overhang > 0 {
				out = append(out, bgHex(bg)+strings.Repeat(" ", inset)+ansiReset+padRightBg(content, bg, rowInner)+bgHex(bg)+strings.Repeat(" ", inset-overhang)+ansiReset)
			} else {
				out = append(out, s.dialogRow(content, inset, innerW))
			}
			d.LastRowMap[rowIdx] = e.FlatIdx

			// Optional multi-line details sub-rows.
			for _, det := range opt.Details {
				detLine := fgHex(s.theme.TextMuted) + bgHex(bg) + clipANSI(sanitizeSingleRow(det), innerW) + ansiReset
				out = append(out, s.dialogRow(detLine, inset, innerW))
			}
		}
	}

	// Reserved bottom detail pane if any option defines Detail.
	hasAnyDetail := false
	for _, opt := range d.Cfg.Options {
		if opt.Detail != "" {
			hasAnyDetail = true
			break
		}
	}
	if hasAnyDetail {
		out = append(out, s.dialogRow("", inset, innerW))
		detText := " "
		if sel := d.SelectedOption(); sel != nil && sel.Detail != "" {
			detText = sel.Detail
		}
		for _, dl := range wrapPlain(detText, innerW) {
			out = append(out, s.dialogRow(fgHex(s.theme.TextMuted)+bgHex(bg)+dl+ansiReset, inset, innerW))
		}
	}

	// Action bar / footer hints (upstream layout: secondary left-aligned, primary right-aligned,
	// each formatted as `<title> <key>` with key in TextMuted and title in Text).
	sel := d.SelectedOption()
	footerBg := s.theme.popupBg()
	var leftHints, rightHints []string
	formatHint := func(title, key string, disabled bool) string {
		if disabled {
			return fgHex(s.theme.TextMuted) + bgHex(footerBg) + title + " " + key + ansiReset
		}
		return fgHex(s.theme.Text) + bgHex(footerBg) + title + ansiReset + bgHex(footerBg) + " " + ansiReset + fgHex(s.theme.TextMuted) + bgHex(footerBg) + key + ansiReset
	}
	for _, act := range d.Cfg.Actions {
		if act.Hidden || act.Key == "" {
			continue
		}
		title := act.resolveTitle(sel)
		if title == "" {
			continue
		}
		h := formatHint(title, act.Key, act.isDisabled(sel))
		if strings.EqualFold(act.Group, "secondary") {
			leftHints = append(leftHints, h)
		} else {
			rightHints = append(rightHints, h)
		}
	}
	for _, fh := range d.Cfg.FooterHints {
		h := formatHint(fh.Title, fh.Label, false)
		if strings.EqualFold(fh.Group, "secondary") {
			leftHints = append(leftHints, h)
		} else {
			rightHints = append(rightHints, h)
		}
	}
	if len(leftHints) > 0 || len(rightHints) > 0 {
		dialogFooterRow := func(content string) string {
			pad := bgHex(footerBg) + strings.Repeat(" ", inset) + ansiReset
			return pad + padRightBg(content, footerBg, innerW) + pad
		}
		out = append(out, s.dialogRow("", inset, innerW))
		out = append(out, dialogFooterRow(""))
		sep := bgHex(footerBg) + "   " + ansiReset
		leftStr := strings.Join(leftHints, sep)
		rightStr := strings.Join(rightHints, sep)
		var footerLine string
		switch {
		case leftStr != "" && rightStr != "":
			gap := innerW - visibleWidth(leftStr) - visibleWidth(rightStr)
			if gap < 2 {
				gap = 2
			}
			footerLine = leftStr + bgHex(footerBg) + strings.Repeat(" ", gap) + ansiReset + rightStr
		case rightStr != "":
			pad := innerW - visibleWidth(rightStr)
			if pad < 0 {
				pad = 0
			}
			footerLine = bgHex(footerBg) + strings.Repeat(" ", pad) + ansiReset + rightStr
		default:
			footerLine = leftStr
		}
		out = append(out, dialogFooterRow(clipANSI(footerLine, innerW)))
		out = append(out, dialogFooterRow(""))
	} else {
		out = append(out, s.dialogRow("", inset, innerW))
	}

	// Record geometry for mouse hit-testing (translated to screen coordinates by caller).
	d.LastWidth = w
	return out
}

func (s *session) dialogSelectedRowCustom(prefix, content, customBg string, inset, innerW int) string {
	bg := s.theme.BackgroundPanel
	selBar := fgHex(s.theme.selectionBorder()) + bgHex(bg) + "┃" + ansiReset
	padBefore := inset - 1 - visibleWidth(prefix)
	if padBefore < 0 {
		padBefore = 0
	}
	leftInner := bgHex(customBg) + strings.Repeat(" ", padBefore) + ansiReset + prefix
	rightInner := bgHex(customBg) + strings.Repeat(" ", inset) + ansiReset
	return selBar + leftInner + padRightBg(content, customBg, innerW) + rightInner
}

// formatDetailKV formats key/value pairs for detail panes.
func formatDetailKV(parts ...string) string {
	var nonEmpty []string
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			nonEmpty = append(nonEmpty, p)
		}
	}
	return strings.Join(nonEmpty, "  ·  ")
}

// parseSGRMouse parses an SGR 1006 mouse escape sequence `\x1b[<btn;col;rowM` or `m`.
// Returns 0-based (row, col), button code, and press/release/motion flags.
func parseSGRMouse(data string) (btn, row, col int, pressed, release, motion, ok bool) {
	if !strings.HasPrefix(data, "\x1b[<") || len(data) < 6 {
		return 0, 0, 0, false, false, false, false
	}
	last := data[len(data)-1]
	if last != 'M' && last != 'm' {
		return 0, 0, 0, false, false, false, false
	}
	parts := strings.Split(data[3:len(data)-1], ";")
	if len(parts) != 3 {
		return 0, 0, 0, false, false, false, false
	}
	var b, c, r int
	if _, err := fmt.Sscanf(parts[0], "%d", &b); err != nil {
		return 0, 0, 0, false, false, false, false
	}
	if _, err := fmt.Sscanf(parts[1], "%d", &c); err != nil {
		return 0, 0, 0, false, false, false, false
	}
	if _, err := fmt.Sscanf(parts[2], "%d", &r); err != nil {
		return 0, 0, 0, false, false, false, false
	}
	isMotion := (b & 32) != 0
	return b &^ 32, r - 1, c - 1, last == 'M' && !isMotion, last == 'm', isMotion, true
}
