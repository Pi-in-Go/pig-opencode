package frontend

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	fe "github.com/Pi-in-Go/PiG/extensions/sdk/frontend"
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

	// 1. Model dialog: Favorites / Recent / Provider grouping + Ctrl+F toggle.
	models := []ModelDialogItem{
		{ProviderID: "anthropic", ProviderName: "Anthropic", ModelID: "claude-opus", Name: "Claude Opus", Favorite: true},
		{ProviderID: "openai", ProviderName: "OpenAI", ModelID: "gpt-5", Name: "GPT-5", Recent: true},
		{ProviderID: "google", ProviderName: "Google", ModelID: "gemini-pro", Name: "Gemini Pro"},
		{ProviderID: "google", ProviderName: "Google", ModelID: "gemini-old", Name: "Gemini Old", Deprecated: true},
	}
	md := OpenModelDialog(dm, models, "openai/gpt-5", true, nil, nil, nil)
	flat := md.Flat()
	if len(flat) != 3 {
		t.Fatalf("model dialog count = %d, want 3", len(flat))
	}
	if flat[0].Category != "Favorites" || flat[1].Category != "Recent" || flat[2].Category != "Google" {
		t.Fatalf("unexpected model categories: %q, %q, %q", flat[0].Category, flat[1].Category, flat[2].Category)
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

	// 5. Toast queue: unpaused push replaces active toast (upstream toast.tsx:169-174);
	// hovered push queues with +N more and advances after unhover expiry.
	t0 := time.Now()
	dm.PushToast(ToastItem{Title: "Zero", Message: "replaced", Variant: ToastInfo, Duration: 5 * time.Second, CreatedAt: t0})
	dm.PushToast(ToastItem{Title: "First", Message: "hello", Variant: ToastSuccess, Duration: 5 * time.Second, CreatedAt: t0})
	dm.toasts.SetHovered(true, t0.Add(1*time.Second))
	dm.PushToast(ToastItem{Title: "Second", Message: "world", Variant: ToastInfo, Duration: 5 * time.Second, CreatedAt: t0})
	cur, more := dm.toasts.Current(t0.Add(2 * time.Second))
	if cur == nil || cur.Title != "First" || more != 1 {
		t.Fatalf("toast queue mismatch: cur=%v more=%d", cur, more)
	}
	cur, _ = dm.toasts.Current(t0.Add(10 * time.Second))
	if cur == nil || cur.Title != "First" {
		t.Fatalf("hovered toast should not expire")
	}
	dm.toasts.SetHovered(false, t0.Add(10*time.Second))
	cur, more = dm.toasts.Current(t0.Add(15 * time.Second))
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

func TestDialogWiringProductionCallersAndIntegrationForms(t *testing.T) {
	out := &syncBuffer{}
	var sent []string
	var edited []fe.Edit
	var acted []fe.Action
	rawSess, err := Frontend().Open(fe.Env{
		Out:     out,
		Columns: 120,
		Getenv:  func(string) string { return "" },
		Send:    func(text string) { sent = append(sent, text) },
		Edit:    func(e fe.Edit) { edited = append(edited, e) },
		Act:     func(a fe.Action) { acted = append(acted, a) },
	})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = rawSess.Close() }()
	s := rawSess.(*session)

	// 1. Apply a host fe.Selector for /models -> automatically upgrades to DialogModel on s.dialogs.
	_ = s.Apply(fe.Frame{Ops: []fe.Op{
		{Kind: fe.Insert, Region: fe.RegionDock, ID: "ed", Index: 0, Node: fe.Editor{Text: "", Sendable: true}},
		{Kind: fe.Insert, Region: fe.RegionDock, ID: "sel-models", Index: 1, Node: fe.Selector{
			Title: "Select model",
			Items: []fe.SelectorItem{
				{ID: "m1", Label: "github-copilot/gpt-5"},
				{ID: "m2", Label: "anthropic/claude-sonnet"},
			},
			Selected: "m1",
		}},
	}})
	if s.dialogs == nil || s.dialogs.Active() == nil || s.dialogs.Active().ID != "dialog-model:sel-models" {
		t.Fatalf("expected /models selector to upgrade to dialog-model, got %+v", s.dialogs)
	}
	// Press Enter -> sends fe.Action Choose and closes dialog.
	if !s.HandleInput("\r") {
		t.Fatalf("expected Enter to be handled by upgraded model dialog")
	}
	if len(acted) != 1 || acted[0].Kind != fe.Choose || acted[0].Node != "sel-models" {
		t.Fatalf("expected fe.Action Choose on sel-models, got %+v", acted)
	}
	// Remove selector node.
	_ = s.Apply(fe.Frame{Ops: []fe.Op{{Kind: fe.Remove, Region: fe.RegionDock, ID: "sel-models"}}})

	// 2. Host fe.Toast mirrors into floating top-right toast queue.
	_ = s.Apply(fe.Frame{Ops: []fe.Op{
		{Kind: fe.Insert, Region: fe.RegionMain, ID: "toast-1", Index: 0, Node: fe.Toast{
			Level: fe.ToastWarning,
			Text:  "Rate limit warning\nApproaching quota",
		}},
	}})
	if cur, _ := s.dialogs.toasts.Current(time.Now()); cur == nil || cur.Title != "Rate limit warning" || cur.Variant != ToastWarning {
		t.Fatalf("expected host toast in floating queue, got %+v", cur)
	}

	// 3. /mcps, /export, /connect, /stash via slash autocomplete Enter, and /rename (argumentSlash) with popup closed.
	for _, tc := range []struct {
		cmd       string
		withPopup bool
		expectID  string
	}{
		{"/mcps", true, "dialog-mcp"},
		{"/export", true, "dialog-export-options"},
		{"/rename", false, "dialog-session-rename"},
		{"/connect", true, "dialog-integration"},
		{"/stash", true, "dialog-stash"},
	} {
		edNode := fe.Editor{Text: tc.cmd, Sendable: true}
		ops := []fe.Op{
			{Kind: fe.Remove, Region: fe.RegionDock, ID: "dock.below"},
			{Kind: fe.Update, Region: fe.RegionDock, ID: "ed", Node: edNode},
		}
		if tc.withPopup {
			ops = append(ops, fe.Op{
				Kind:   fe.Insert,
				Region: fe.RegionDock,
				ID:     "dock.below",
				Index:  1,
				Node: fe.Lines{
					Lines: []string{"→ " + tc.cmd},
					View: &fe.View{Root: fe.ViewNode{
						Kind:       fe.ViewKindSelectList,
						ID:         "commands",
						Rows:       1,
						Width:      40,
						MaxVisible: 10,
						Selected:   0,
						Items:      []fe.ViewItem{{Value: tc.cmd, Label: tc.cmd}},
					}},
				},
			})
		}
		_ = s.Apply(fe.Frame{Ops: ops})
		if !tc.withPopup {
			s.HandleInput("\x1b") // dismiss empty slash autocomplete popup
		}
		if !s.HandleInput("\r") {
			t.Fatalf("expected Enter on %s to be intercepted", tc.cmd)
		}
		if top := s.dialogs.Active(); top == nil || top.ID != tc.expectID {
			t.Fatalf("%s opened %+v, want ID %q", tc.cmd, top, tc.expectID)
		}
		// Close modal with Escape.
		s.HandleInput("\x1b")
	}

	// 4. Export options -> Enter transitions to DialogExportResult and sends /export <path>.
	_ = s.Apply(fe.Frame{Ops: []fe.Op{
		{Kind: fe.Remove, Region: fe.RegionDock, ID: "dock.below"},
		{Kind: fe.Update, Region: fe.RegionDock, ID: "ed", Node: fe.Editor{
			Text:     "/export",
			Sendable: true,
		}},
		{Kind: fe.Insert, Region: fe.RegionDock, ID: "dock.below", Index: 1, Node: fe.Lines{
			Lines: []string{"→ /export"},
			View: &fe.View{Root: fe.ViewNode{
				Kind:       fe.ViewKindSelectList,
				ID:         "commands",
				Rows:       1,
				Width:      40,
				MaxVisible: 10,
				Selected:   0,
				Items:      []fe.ViewItem{{Value: "/export", Label: "/export"}},
			}},
		}},
	}})
	s.HandleInput("\r")
	s.HandleInput("\r") // save to file
	if top := s.dialogs.Active(); top == nil || top.ID != "dialog-export-result" {
		t.Fatalf("expected DialogExportResult after export confirm, got %+v", top)
	}
	s.HandleInput("c")
	if !s.dialogs.Active().ExportResult.Copied {
		t.Fatalf("expected 'c' in DialogExportResult to mark Copied=true")
	}
	s.HandleInput("\x1b")

	// 5. IntegrationFormEngine sequential form: hidden + text + integer validation.
	dm := newDialogManager()
	var gotAnswers map[string]string
	eng := &IntegrationFormEngine{
		DM:    dm,
		Title: "Configure Provider",
		Fields: []IntegrationFormField{
			{Key: "ver", Kind: "hidden", Default: "2"},
			{Key: "api_key", Label: "API key", Kind: "text", Required: true},
			{Key: "port", Label: "Port", Kind: "integer", Default: "8080", Required: true, WhenKey: "ver", WhenOp: "eq", WhenValue: "2"},
		},
		OnComplete: func(ans map[string]string, dm *dialogManager) DialogActionResult {
			gotAnswers = ans
			return CompleteIntegrationConnect(dm, "custom", "Custom", nil)
		},
	}
	eng.Start()
	if errMsg := dm.Active().Prompt.Validate(""); errMsg == "" {
		t.Fatalf("expected required validation error for empty api_key")
	}
	dm.Active().Prompt.OnSubmit("test-token-value", dm)
	if errMsg := dm.Active().Prompt.Validate("abc"); errMsg == "" {
		t.Fatalf("expected integer validation error for 'abc'")
	}
	res := dm.Active().Prompt.OnSubmit("9090", dm)
	if gotAnswers["ver"] != "2" || gotAnswers["api_key"] != "test-token-value" || gotAnswers["port"] != "9090" {
		t.Fatalf("unexpected form answers: %+v", gotAnswers)
	}
	if res.Toast == nil || res.Toast.Title != "Connected Custom" {
		t.Fatalf("expected post-connect toast, got %+v", res.Toast)
	}
}

func TestPromptHistoryDirectoryCompletionAndV2ThemeTokens(t *testing.T) {
	// PromptHistory Up/Down + draft restoration.
	var h PromptHistory
	h.Append("first prompt", "normal", nil)
	h.Append("second prompt", "normal", nil)
	prev, ok := h.Previous("unsent draft")
	if !ok || prev.Text != "second prompt" {
		t.Fatalf("Previous(1) = %+v, ok=%v", prev, ok)
	}
	prev, ok = h.Previous("")
	if !ok || prev.Text != "first prompt" {
		t.Fatalf("Previous(2) = %+v, ok=%v", prev, ok)
	}
	nxt, ok := h.Next()
	if !ok || nxt.Text != "second prompt" {
		t.Fatalf("Next(1) = %+v, ok=%v", nxt, ok)
	}
	nxt, ok = h.Next()
	if !ok || nxt.Text != "unsent draft" {
		t.Fatalf("Next(2) should restore draft, got %+v, ok=%v", nxt, ok)
	}

	// CompleteDirectoryArg combines recents and filesystem dirs without duplicates.
	tmp := t.TempDir()
	subA := filepath.Join(tmp, "alpha")
	subB := filepath.Join(tmp, "beta")
	_ = os.MkdirAll(subA, 0o755)
	_ = os.MkdirAll(subB, 0o755)
	items := CompleteDirectoryArg(tmp, "", []string{subA})
	if len(items) != 2 || !items[0].IsRecent || items[0].Description != "recent" || items[1].Path != subB {
		t.Fatalf("CompleteDirectoryArg mismatch: %+v", items)
	}

	// V2 theme tokens + StatefulColor precedence (disabled > pressed > focused > selected > hovered > base).
	v2 := ResolveTheme("opencode").ExpandV2Tokens()
	if v2.TextFaint == "" || v2.BgRaisedMax == "" || v2.FindBgCurrent == "" || len(v2.Categorical) < 6 {
		t.Fatalf("V2ThemeTokens incomplete: %+v", v2)
	}
	sc := v2.BgActionPrimary
	if got := sc.Resolve(StateFlags{Disabled: true, Pressed: true}); got != sc.Disabled {
		t.Fatalf("disabled must beat pressed: got %q, want %q", got, sc.Disabled)
	}
	if got := sc.Resolve(StateFlags{Pressed: true, Hovered: true}); got != sc.Pressed {
		t.Fatalf("pressed must beat hovered: got %q, want %q", got, sc.Pressed)
	}
	if got := sc.Resolve(StateFlags{}); got != sc.Base {
		t.Fatalf("empty flags should return base: got %q, want %q", got, sc.Base)
	}
}

func TestClimbParityDialogsAndTabDrafts(t *testing.T) {
	out := &syncBuffer{}
	var edits []fe.Edit
	rawSess, err := Frontend().Open(fe.Env{
		Out:     out,
		Columns: 122,
		Edit: func(e fe.Edit) {
			edits = append(edits, e)
		},
		Getenv: func(k string) string {
			if k == "HOME" {
				return "/tmp/test-home"
			}
			return ""
		},
	})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = rawSess.Close() }()
	s := rawSess.(*session)
	s.cols = 122
	s.rows = 40
	s.inAltScr = true

	// 1. MCP startup warning toast does not flip splash -> session view;
	// configured servers without live host state report neutral pending/Connecting state.
	_ = s.Apply(fe.Frame{Ops: []fe.Op{
		{Kind: fe.Insert, Region: fe.RegionDock, ID: "footer", Index: 0, Node: fe.Footer{
			Cwd:               "/tmp/proj",
			Model:             "test-model",
			Provider:          "opencode",
			ExtensionStatuses: []string{"opencode:mcp=1 configured (demo-mc)"},
		}},
		{Kind: fe.Insert, Region: fe.RegionMain, ID: "mcp-warn", Index: 0, Node: fe.Toast{
			Level: fe.ToastWarning,
			Text:  "MCP servers need attention:\n  demo-mc: failed: token expired\nRun /mcp to fix.",
		}},
	}})
	s.mu.Lock()
	if s.hasConversationLocked() {
		s.mu.Unlock()
		t.Fatalf("MCP startup warning toast must not leave home splash")
	}
	frame := strings.Join(s.composeFrameLocked(122, 40), "\n")
	if !strings.Contains(stripANSI(frame), "1 MCP") {
		s.mu.Unlock()
		t.Fatalf("expected '1 MCP' in home footer")
	}

	// 2. /status, /mcps, /agents, /settings, /skills, /open all open native dialogs.
	for _, tc := range []struct {
		cmd  string
		want string
	}{
		{"/status", "1 MCP server"},
		{"/mcps", "Connecting …"},
		{"/settings", "Search settings"},
		{"/skills", "Browser"},
		{"/open", "Search sessions and projects"},
	} {
		s.dialogs.Clear()
		handled, _ := s.maybeInterceptSlashCommandLocked(tc.cmd)
		if !handled || s.dialogs.Active() == nil {
			s.mu.Unlock()
			t.Fatalf("%s did not open dialog", tc.cmd)
		}
		rendered := stripANSI(strings.Join(s.renderActiveDialogLocked(122, 40), "\n"))
		if !strings.Contains(rendered, tc.want) {
			s.mu.Unlock()
			t.Fatalf("%s dialog missing %q; got:\n%s", tc.cmd, tc.want, rendered)
		}
	}

	// 3. Per-tab draft stash saves on tab click and restores when switching back.
	s.dialogs.Clear()
	s.dockNodes = append(s.dockNodes, treeNode{id: "ed", node: fe.Editor{Text: "draft for tab 1", Cursor: 15}})
	tb := s.ensureTabsLocked()
	tb.UpsertTab(SessionTabItem{SessionID: "s1", Title: "One"}, true)
	tb.UpsertTab(SessionTabItem{SessionID: "s2", Title: "Two"}, false)
	_ = s.renderTabsStripLocked(100, fe.Footer{}, false)
	// Find s2 hit range and click it.
	s2Col := -1
	for _, hr := range tb.HitRanges {
		if hr.SessionID == "s2" {
			s2Col = hr.StartCol + 1
			break
		}
	}
	if s2Col < 0 {
		s.mu.Unlock()
		t.Fatalf("missing hit range for s2")
	}
	// SGR mouse release on row 1 (1-based) col s2Col+1.
	clickS2 := fmt.Sprintf("\x1b[<0;%d;1m", s2Col+1)
	if handled, _ := s.handleTabMouseLocked(clickS2); !handled {
		s.mu.Unlock()
		t.Fatalf("expected tab click to be handled")
	}
	if _, ok := s.ensurePromptLocked().Drafts["s1"]; !ok {
		s.mu.Unlock()
		t.Fatalf("expected draft for s1 to be saved on tab switch")
	}
	// Click back to s1 -> restores draft via env.Edit.
	s1Col := tb.HitRanges[0].StartCol + 1
	clickS1 := fmt.Sprintf("\x1b[<0;%d;1m", s1Col+1)
	_, _ = s.handleTabMouseLocked(clickS1)
	s.mu.Unlock()
	if len(edits) == 0 || edits[len(edits)-1].Text != "draft for tab 1" {
		t.Fatalf("expected restored draft edit, got %+v", edits)
	}
}

func TestParseSkillFrontmatterMultilineYAML(t *testing.T) {
	raw := "---\nname: amazon-bedrock\ndescription: >-\n  Builds generative AI applications\n  on Amazon Bedrock.\nversion: 9\n---\n"
	name, desc := parseSkillFrontmatter(raw, "fallback")
	if name != "amazon-bedrock" || desc != "Builds generative AI applications on Amazon Bedrock." {
		t.Fatalf("parseSkillFrontmatter = (%q, %q)", name, desc)
	}
}

func TestReadUpstreamSQLiteSessionsDegradesWithoutSqlite3(t *testing.T) {
	// Create a dummy db file and run with empty PATH so sqlite3 binary is unavailable.
	tmp := t.TempDir()
	db := filepath.Join(tmp, "opencode.db")
	if err := os.WriteFile(db, []byte("not-a-db"), 0o600); err != nil {
		t.Fatalf("write dummy db: %v", err)
	}
	t.Setenv("PATH", tmp)
	got := readUpstreamSQLiteSessions(db, map[string]bool{})
	if len(got) != 0 {
		t.Fatalf("expected empty sessions without sqlite3, got %+v", got)
	}
	// Opening /sessions with no sessions renders "No sessions available" with no error toast.
	out := &syncBuffer{}
	rawSess, err := Frontend().Open(fe.Env{
		Out:     out,
		Columns: 122,
		Getenv: func(k string) string {
			if k == "HOME" || k == "PIG_CODING_AGENT_DIR" {
				return tmp
			}
			return ""
		},
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = rawSess.Close() }()
	s := rawSess.(*session)
	s.mu.Lock()
	s.openSessionsDialogLocked()
	rendered := stripANSI(strings.Join(s.renderActiveDialogLocked(122, 40), "\n"))
	hasToast := len(s.dialogs.toasts.Items) > 0
	s.mu.Unlock()
	if !strings.Contains(rendered, "No sessions available") {
		t.Fatalf("expected 'No sessions available', got:\n%s", rendered)
	}
	if hasToast {
		t.Fatalf("expected no error toast when sqlite3 is absent")
	}
}
