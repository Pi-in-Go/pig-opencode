package frontend

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	fe "github.com/MichaelKinsy/PiG/extensions/sdk/frontend"
)

func TestSelectControllerParity(t *testing.T) {
	if got := reconcileSelection(-3, 5); got != 0 {
		t.Fatalf("reconcileSelection(-3,5) = %d, want 0", got)
	}
	if got := reconcileSelection(9, 5); got != 4 {
		t.Fatalf("reconcileSelection(9,5) = %d, want 4", got)
	}
	if got := moveSelection(0, 5, -1, SelectWrap); got != 4 {
		t.Fatalf("moveSelection wrap prev from 0 = %d, want 4", got)
	}
	if got := moveSelection(4, 5, 1, SelectWrap); got != 0 {
		t.Fatalf("moveSelection wrap next from 4 = %d, want 0", got)
	}
	if got := moveSelection(0, 5, -1, SelectClamp); got != 0 {
		t.Fatalf("moveSelection clamp prev from 0 = %d, want 0", got)
	}
	if got := revealSelectionOffset(0, 20, 5, 7); got != 3 {
		t.Fatalf("revealSelectionOffset(0,20,5,7) = %d, want 3", got)
	}
	if got := moveSelectionOffset(0, 20, 10, 8, 1); got != 1 {
		t.Fatalf("moveSelectionOffset(0,20,10,8,+1) = %d, want 1", got)
	}
}

func TestDialogSelectFuzzySectionsNavDetailActionsMouse(t *testing.T) {
	dm := newDialogManager()
	var moved []string
	var triggered string
	d := dm.PushSelect(DialogSelectConfig{
		ID:                "test-select",
		Title:             "Test Picker",
		SearchInTitle:     true,
		TitlePlaceholder:  "Search items",
		Flat:              true,
		SectionNavigation: true,
		Current:           "m2",
		Options: []DialogSelectOption{
			{Value: "m1", Title: "Claude Opus", Category: "Favorites", Detail: "Anthropic flagship model"},
			{Value: "m2", Title: "GPT-5", Category: "OpenAI", Detail: "OpenAI reasoning model"},
			{Value: "m3", Title: "Gemini Pro", Category: "Google", Detail: "Google multimodal model"},
			{Value: "m4", Title: "Disabled Model", Category: "Google", Disabled: true},
		},
		OnMove: func(opt DialogSelectOption) {
			moved = append(moved, opt.Value)
		},
		Actions: []DialogSelectAction{
			{
				Command:    "fav",
				Key:        "ctrl+f",
				MatchKey:   "ctrl+f",
				RequireSel: true,
				Title:      "favorite",
				OnTrigger: func(opt *DialogSelectOption, _ *dialogManager) DialogActionResult {
					triggered = opt.Value
					return DialogActionResult{Handled: true}
				},
			},
		},
	})

	// Initial focus lands on Current ("m2").
	if sel := d.SelectedOption(); sel == nil || sel.Value != "m2" {
		t.Fatalf("initial selection = %v, want m2", sel)
	}
	// Disabled item excluded.
	if len(d.Flat()) != 3 {
		t.Fatalf("len(Flat) = %d, want 3 (disabled excluded)", len(d.Flat()))
	}

	// Section navigation: Alt+Down from OpenAI -> Google -> wraps to Favorites.
	d.MoveSection(1)
	if sel := d.SelectedOption(); sel == nil || sel.Value != "m3" {
		t.Fatalf("after MoveSection(+1) = %v, want m3", sel)
	}
	d.MoveSection(1)
	if sel := d.SelectedOption(); sel == nil || sel.Value != "m1" {
		t.Fatalf("after MoveSection(+1) wrap = %v, want m1", sel)
	}
	d.MoveEnd()
	if sel := d.SelectedOption(); sel == nil || sel.Value != "m3" {
		t.Fatalf("after MoveEnd = %v, want m3", sel)
	}
	d.MoveHome()
	if sel := d.SelectedOption(); sel == nil || sel.Value != "m1" {
		t.Fatalf("after MoveHome = %v, want m1", sel)
	}

	// Fuzzy filter prioritizes title match over category.
	d.SetFilter("opus")
	if len(d.Filtered()) != 1 || d.Filtered()[0].Value != "m1" {
		t.Fatalf("fuzzy filter 'opus' = %v, want [m1]", d.Filtered())
	}

	// Action trigger on selected option.
	res, ok := d.TriggerAction("ctrl+f", dm)
	if !ok || !res.Handled || triggered != "m1" {
		t.Fatalf("TriggerAction ctrl+f got ok=%v triggered=%q, want true/m1", ok, triggered)
	}

	// Render includes detail pane and action bar.
	s := &session{theme: ResolveTheme("opencode")}
	lines := d.Render(s, 120, 40)
	joined := stripANSI(strings.Join(lines, "\n"))
	if !strings.Contains(joined, "Anthropic flagship model") {
		t.Fatalf("expected detail pane in rendered output, got:\n%s", joined)
	}
	if !strings.Contains(joined, "ctrl+f") || !strings.Contains(joined, "favorite") {
		t.Fatalf("expected action bar hint in rendered output, got:\n%s", joined)
	}

	// DialogSelectChoice formatting parity.
	ch := DialogSelectChoiceSpec{Value: "dark", Open: false}
	if ch.Format(false) != "  dark  " || ch.Format(true) != "‹ dark ›" {
		t.Fatalf("choice stepper format mismatch: %q / %q", ch.Format(false), ch.Format(true))
	}
	sub := DialogSelectChoiceSpec{Value: "opencode", Open: true}
	if sub.Format(true) != "  opencode ↵" {
		t.Fatalf("choice submenu format mismatch: %q", sub.Format(true))
	}
	if len(moved) == 0 {
		t.Fatalf("expected OnMove callbacks to fire")
	}
}

func TestModelSessionMCPThemeExportIntegrationDialogs(t *testing.T) {
	dm := newDialogManager()

	// 1. Model dialog: Favorites / Recent / Provider / Free grouping + Ctrl+F toggle.
	models := []ModelDialogItem{
		{ProviderID: "anthropic", ProviderName: "Anthropic", ModelID: "claude-opus", Name: "Claude Opus", Favorite: true},
		{ProviderID: "openai", ProviderName: "OpenAI", ModelID: "gpt-5", Name: "GPT-5", Recent: true},
		{ProviderID: "opencode", ProviderName: "OpenCode", ModelID: "big-pickle", Name: "Big Pickle", Free: true},
		{ProviderID: "google", ProviderName: "Google", ModelID: "gemini-pro", Name: "Gemini Pro"},
		{ProviderID: "google", ProviderName: "Google", ModelID: "gemini-old", Name: "Gemini Old", Deprecated: true},
	}
	md := OpenModelDialog(dm, models, "openai/gpt-5", true, nil, nil, nil)
	flat := md.Flat()
	if len(flat) != 4 {
		t.Fatalf("model dialog count = %d, want 4", len(flat))
	}
	if flat[0].Category != "Favorites" || flat[1].Category != "Recent" || flat[3].Category != "Free" {
		t.Fatalf("unexpected model categories: %q, %q, %q, %q", flat[0].Category, flat[1].Category, flat[2].Category, flat[3].Category)
	}
	dm.Clear()

	// 2. Session list dialog: Pinned / Today / Date grouping + two-step Ctrl+D delete + Ctrl+R rename.
	now := time.Now()
	yesterday := now.Add(-48 * time.Hour)
	var deletedID string
	sd := OpenSessionListDialog(
		dm,
		[]SessionDialogItem{
			{ID: "s1", Title: "Pinned Work", Project: "app", UpdatedAt: yesterday, Pinned: true},
			{ID: "s2", Title: "Today Task", Project: "app", UpdatedAt: now},
			{ID: "s3", Title: "Older Task", Project: "other", UpdatedAt: yesterday},
		},
		"s2", "app", true, nil, nil,
		func(id string) DialogActionResult { deletedID = id; return DialogActionResult{Handled: true} },
		nil,
	)
	if len(sd.Flat()) != 3 || sd.Flat()[0].Category != "Pinned" || sd.Flat()[1].Category != "Today" {
		t.Fatalf("unexpected session grouping: %+v", sd.Flat())
	}
	// First Ctrl+D arms confirmation; second deletes.
	sd.TriggerAction("ctrl+d", dm)
	if deletedID != "" || !strings.Contains(sd.Flat()[0].Title, "Press ctrl+d again to confirm") {
		t.Fatalf("first ctrl+d should arm confirmation, got title=%q deleted=%q", sd.Flat()[0].Title, deletedID)
	}
	sd.TriggerAction("ctrl+d", dm)
	if deletedID != "s1" || len(sd.Flat()) != 2 {
		t.Fatalf("second ctrl+d should delete s1, got deleted=%q remaining=%d", deletedID, len(sd.Flat()))
	}
	dm.Clear()

	// 3. Theme dialog: live preview on move and revert on cancel.
	s := &session{theme: ResolveTheme("opencode")}
	td := s.OpenThemeListDialog(dm, nil)
	td.MoveTo("dracula")
	if s.theme.Name != "dracula" {
		t.Fatalf("expected live preview to switch theme to dracula, got %q", s.theme.Name)
	}
	dm.Pop() // cancel without confirm
	if s.theme.Name != "opencode" {
		t.Fatalf("expected cancel to revert theme to opencode, got %q", s.theme.Name)
	}

	// 4. Integration dialog: Popular vs Services, MCP excluded, dynamic `when` form evaluation.
	ig := OpenIntegrationDialog(dm, []IntegrationItem{
		{ID: "openai", Name: "OpenAI", Priority: 1, Connected: true, Accounts: []IntegrationAccount{{ID: "a1", Label: "Work", Active: true}}},
		{ID: "custom", Name: "Custom", Priority: 50},
		{ID: "mcp-1", Name: "Local MCP", Priority: 1, IsMCP: true},
	}, "", nil, nil, nil)
	if len(ig.Flat()) != 2 || ig.Flat()[0].Category != "Popular" || ig.Flat()[1].Category != "Services" {
		t.Fatalf("unexpected integration list: %+v", ig.Flat())
	}
	answers := map[string]string{"mode": "cloud"}
	activeFields := EvaluateIntegrationFormFields([]IntegrationFormField{
		{Key: "hidden_ver", Kind: "hidden", Default: "2"},
		{Key: "endpoint", Kind: "text", WhenKey: "mode", WhenOp: "eq", WhenValue: "selfhosted"},
		{Key: "api_key", Kind: "text", WhenKey: "mode", WhenOp: "eq", WhenValue: "cloud"},
	}, answers)
	if answers["hidden_ver"] != "2" || len(activeFields) != 1 || activeFields[0].Key != "api_key" {
		t.Fatalf("EvaluateIntegrationFormFields mismatch: answers=%v fields=%+v", answers, activeFields)
	}
	dm.Clear()

	// 5. Toast queue: FIFO +N more + hover pause.
	t0 := time.Now()
	dm.PushToast(ToastItem{Title: "First", Message: "hello", Variant: ToastSuccess, Duration: 5 * time.Second, CreatedAt: t0})
	dm.PushToast(ToastItem{Title: "Second", Message: "world", Variant: ToastInfo, Duration: 5 * time.Second, CreatedAt: t0})
	cur, more := dm.toasts.Current(t0.Add(2 * time.Second))
	if cur == nil || cur.Title != "First" || more != 1 {
		t.Fatalf("toast queue mismatch: cur=%v more=%d", cur, more)
	}
	dm.toasts.SetHovered(true, t0.Add(3*time.Second))
	cur, _ = dm.toasts.Current(t0.Add(10 * time.Second))
	if cur == nil || cur.Title != "First" {
		t.Fatalf("hovered toast should not expire")
	}
	dm.toasts.SetHovered(false, t0.Add(10*time.Second))
	cur, more = dm.toasts.Current(t0.Add(13 * time.Second))
	if cur == nil || cur.Title != "Second" || more != 0 {
		t.Fatalf("after unhover expiry should advance to Second, got cur=%v more=%d", cur, more)
	}
}

func TestPromptFeaturesChipsInterruptPasteStashMetadata(t *testing.T) {
	ps := newPromptState()

	// Two-press Escape interrupt within 5s window.
	t0 := time.Now()
	if ps.ArmOrConfirmInterrupt(t0) {
		t.Fatalf("first escape should arm, not confirm")
	}
	if !ps.IsInterruptArmed(t0.Add(2 * time.Second)) {
		t.Fatalf("should remain armed within 5s")
	}
	if !ps.ArmOrConfirmInterrupt(t0.Add(3 * time.Second)) {
		t.Fatalf("second escape within 5s should confirm")
	}
	if ps.IsInterruptArmed(t0.Add(3 * time.Second)) {
		t.Fatalf("should disarm after confirm")
	}

	// Paste summary chip (>=3 lines) and re-paste expansion.
	big := "line 1\nline 2\nline 3\nline 4"
	ins, _, _, hasRep := ps.ProcessPaste(big, "", 0)
	if hasRep || ins != "[Pasted ~4 lines]" || len(ps.Chips) != 1 {
		t.Fatalf("expected summary chip '[Pasted ~4 lines]', got %q chips=%d", ins, len(ps.Chips))
	}
	// Re-paste identical content immediately after chip expands inline.
	exp, rs, re, hasRep := ps.ProcessPaste(big, ins, len([]rune(ins)))
	if !hasRep || exp != big || rs != 0 || re != len([]rune(ins)) || len(ps.Chips) != 0 {
		t.Fatalf("expected inline expansion on re-paste, got hasRep=%v exp=%q", hasRep, exp)
	}

	// Local attachment parsing (POSIX unescape, file:// URL, SVG/PNG).
	tmpDir := t.TempDir()
	svgPath := filepath.Join(tmpDir, "icon.svg")
	_ = os.WriteFile(svgPath, []byte("<svg></svg>"), 0o644)
	atts := ResolvePastedAttachments("file://" + svgPath)
	if len(atts) != 1 || atts[0].Kind != "svg" || atts[0].Text != "<svg></svg>" {
		t.Fatalf("expected SVG attachment, got %+v", atts)
	}
	if got := NormalizePastedFilepath(`/tmp/my\ file.png`, "darwin"); got != "/tmp/my file.png" {
		t.Fatalf("NormalizePastedFilepath = %q, want /tmp/my file.png", got)
	}

	// Reference mention parsing with line range.
	ref := ParseReferenceMention("@src/main.go#10-25")
	if ref.Target != "src/main.go" || !ref.HasRange || ref.StartLine != 10 || ref.EndLine != 25 {
		t.Fatalf("ParseReferenceMention = %+v", ref)
	}

	// Bare exit words.
	for _, w := range []string{"exit", "quit", ":q"} {
		if !IsBareExitWord(w) {
			t.Fatalf("expected %q to be exit word", w)
		}
	}
	if IsBareExitWord("exit now") {
		t.Fatalf("non-bare exit phrase should not match")
	}

	// Stash push/pop + DialogStash restore.
	ps.PushStash("draft one\nline two", "normal")
	ps.PushStash("draft two", "shell")
	popped, ok := ps.PopStash()
	if !ok || popped.Text != "draft two" || popped.Mode != "shell" {
		t.Fatalf("PopStash = %+v, ok=%v", popped, ok)
	}

	// Responsive PromptMetadataLayout degradation.
	narrow := ComputePromptMetadataLayout(PromptMetadataInput{
		Width: 30, TerminalWidth: 40, Mode: "normal",
		Agent: "Build", Auto: true, Model: "claude-sonnet-4-5", Provider: "Anthropic / Direct", Variant: "high",
	})
	if narrow.Agent != "" || narrow.Provider != "" || narrow.Variant != "high" {
		t.Fatalf("below 44 cols should hide agent/provider and keep variant: %+v", narrow)
	}
}

func TestTabsStripIndicatorsContextMenu(t *testing.T) {
	tb := newTabBarState()
	tb.UpsertTab(SessionTabItem{SessionID: "s1", Title: "Refactor auth", Busy: true}, true)
	tb.UpsertTab(SessionTabItem{SessionID: "s2", Title: "Fix bug", Attention: "permission"}, false)
	tb.UpsertTab(SessionTabItem{SessionID: "s3", Title: "Write tests", Unread: "complete"}, false)

	th := ResolveTheme("opencode")
	g1, _ := TabIndicatorGlyph(tb.Tabs[0], 1, true, false, TabSpinnerArcs, TabUnreadSmallDot, 0, th)
	if g1 != "◜" {
		t.Fatalf("expected arc spinner frame '◜', got %q", g1)
	}
	g2, _ := TabIndicatorGlyph(tb.Tabs[1], 2, false, false, TabSpinnerDots, TabUnreadSmallDot, 0, th)
	if g2 != "!" {
		t.Fatalf("expected permission badge '!', got %q", g2)
	}
	g3, _ := TabIndicatorGlyph(tb.Tabs[2], 3, false, false, TabSpinnerDots, TabUnreadSquare, 0, th)
	if g3 != "▪" {
		t.Fatalf("expected square unread marker '▪', got %q", g3)
	}

	// Close & reopen recently closed tab.
	if !tb.CloseTab("s2") || len(tb.Tabs) != 2 || len(tb.RecentlyClosed) != 1 {
		t.Fatalf("CloseTab failed: tabs=%d closed=%d", len(tb.Tabs), len(tb.RecentlyClosed))
	}
	if !tb.ReopenTab("s2") || len(tb.Tabs) != 3 || tb.ActiveID != "s2" {
		t.Fatalf("ReopenTab failed: tabs=%d active=%q", len(tb.Tabs), tb.ActiveID)
	}

	// Render strip and verify hit ranges + `+` affordance.
	s := &session{theme: th, tabs: tb}
	row := stripANSI(s.renderTabsStripLocked(100, fe.Footer{}, false))
	if !strings.Contains(row, "Refactor auth") || !strings.Contains(row, "+") {
		t.Fatalf("expected tab strip with title and '+', got %q", row)
	}
	if len(tb.HitRanges) < 4 {
		t.Fatalf("expected hit ranges for 3 tabs + add button, got %d", len(tb.HitRanges))
	}
}

func TestThemesSystemLightDarkCustomDiscovery(t *testing.T) {
	// All 34 built-in themes + "system" present.
	names := ListAllThemeNames()
	if len(names) < 35 {
		t.Fatalf("expected at least 35 themes (34 built-in + system), got %d", len(names))
	}
	// opencode dark & light pair with full markdown/syntax/diff highlight tokens.
	dark, ok := LookupThemeMode("opencode", ThemeModeDark)
	if !ok || dark.Background != "#080808" || dark.BackgroundElement != "#202020" ||
		dark.DiffHighlightAdded == "" || dark.SyntaxKeyword == "" || dark.MarkdownHeading == "" {
		t.Fatalf("opencode dark palette incomplete: %+v", dark)
	}
	light, ok := LookupThemeMode("opencode", ThemeModeLight)
	if !ok || light.Background != "#ffffff" || light.Text != "#101010" {
		t.Fatalf("opencode light palette mismatch: %+v", light)
	}
	// System theme generation.
	sysDark := GenerateSystemTheme("#101010", "#eeeeee", ThemeModeDark)
	if sysDark.Name != "system" || sysDark.Background != "#101010" || sysDark.SyntaxKeyword == "" {
		t.Fatalf("system dark theme mismatch: %+v", sysDark)
	}
	if DetectTerminalMode("#fafafa") != ThemeModeLight || DetectTerminalMode("#080808") != ThemeModeDark {
		t.Fatalf("DetectTerminalMode luminance threshold failed")
	}
	// Custom theme discovery from temp config dir.
	cfgDir := t.TempDir()
	themesDir := filepath.Join(cfgDir, "themes")
	_ = os.MkdirAll(themesDir, 0o755)
	customJSON := `{"defs":{"bg":"#112233","fg":"#ddeeff"},"theme":{"background":"bg","text":"fg","primary":"#ff00aa","syntaxKeyword":"#00ffaa"}}`
	_ = os.WriteFile(filepath.Join(themesDir, "my-custom.json"), []byte(customJSON), 0o644)
	loaded, errs := DiscoverCustomThemes([]string{cfgDir})
	if len(errs) != 0 || len(loaded) != 1 || loaded[0] != "my-custom" {
		t.Fatalf("DiscoverCustomThemes = loaded:%v errs:%v", loaded, errs)
	}
	cust, ok := LookupThemeMode("my-custom", ThemeModeDark)
	if !ok || cust.Background != "#112233" || cust.Primary != "#ff00aa" || cust.SyntaxKeyword != "#00ffaa" {
		t.Fatalf("custom theme lookup mismatch: %+v", cust)
	}
}
