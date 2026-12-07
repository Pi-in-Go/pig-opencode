package frontend

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type fuzzysortOracle struct {
	Generator string `json:"generator"`
	Singles   []struct {
		Query   string  `json:"query"`
		Target  string  `json:"target"`
		Matched bool    `json:"matched"`
		Score   float64 `json:"score"`
		Indexes []int   `json:"indexes"`
	} `json:"singles"`
	Orders []struct {
		Name      string   `json:"name"`
		Query     string   `json:"query"`
		Threshold float64  `json:"threshold"`
		Targets   []string `json:"targets"`
		Expected  []struct {
			Target  string  `json:"target"`
			Score   float64 `json:"score"`
			Indexes []int   `json:"indexes"`
		} `json:"expected"`
	} `json:"orders"`
}

func TestFuzzysortMatchesUpstreamV310Oracle(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "fuzzysort_v3.1.0.json"))
	if err != nil {
		t.Fatalf("read oracle fixture: %v", err)
	}
	var oracle fuzzysortOracle
	if err := json.Unmarshal(raw, &oracle); err != nil {
		t.Fatalf("decode oracle fixture: %v", err)
	}
	if len(oracle.Singles) < 60 {
		t.Fatalf("expected >= 60 single oracle cases, got %d", len(oracle.Singles))
	}

	for _, tc := range oracle.Singles {
		score, idxs, ok := fuzzysortSingleDetail(tc.Query, tc.Target)
		if ok != tc.Matched {
			t.Errorf("fuzzysort(%q, %q): matched=%v, want %v", tc.Query, tc.Target, ok, tc.Matched)
			continue
		}
		if !ok {
			continue
		}
		if math.Abs(score-tc.Score) > 1e-9 {
			t.Errorf("fuzzysort(%q, %q): score=%.12f, want %.12f", tc.Query, tc.Target, score, tc.Score)
		}
		if !reflect.DeepEqual(idxs, tc.Indexes) {
			t.Errorf("fuzzysort(%q, %q): indexes=%v, want %v", tc.Query, tc.Target, idxs, tc.Indexes)
		}
	}

	for _, grp := range oracle.Orders {
		type hit struct {
			target string
			score  float64
			idxs   []int
		}
		var heapHits []fuzzysortHeapItem[hit]
		for _, tgt := range grp.Targets {
			sc, idxs, ok := fuzzysortSingleDetail(grp.Query, tgt)
			if !ok {
				continue
			}
			if grp.Threshold > 0 && sc < grp.Threshold {
				continue
			}
			heapHits = append(heapHits, fuzzysortHeapItem[hit]{
				item:  hit{target: tgt, score: sc, idxs: idxs},
				score: fuzzysortDenormalize(sc),
			})
		}
		hits := fuzzysortRank(heapHits, 0)
		if len(hits) != len(grp.Expected) {
			t.Errorf("order %s (%q): got %d hits, want %d", grp.Name, grp.Query, len(hits), len(grp.Expected))
			continue
		}
		for i, want := range grp.Expected {
			got := hits[i]
			if math.Abs(got.score-want.Score) > 1e-9 {
				t.Errorf("order %s[%d] (%q): score=%.12f, want %.12f (target %q)", grp.Name, i, got.target, got.score, want.Score, want.Target)
				continue
			}
			if got.target != want.Target {
				t.Errorf("order %s[%d]: target=%q (score=%.6f), want %q (score=%.6f)", grp.Name, i, got.target, got.score, want.Target, want.Score)
			}
			if got.target == want.Target && !reflect.DeepEqual(got.idxs, want.Indexes) {
				t.Errorf("order %s[%d] (%q): indexes=%v, want %v", grp.Name, i, got.target, got.idxs, want.Indexes)
			}
		}
	}
}

func TestFuzzysortHeapTieOrderMatchesOpenCodeQueries(t *testing.T) {
	// 12 queries recorded directly against OpenCode v2.4.3's fuzzysort@3.1.0:
	// 5 DialogSelect (settings) queries + 7 slash autocomplete queries.
	settings := []DialogSelectOption{
		{Value: "theme.name", Title: "Theme", Category: "Appearance", SearchText: "color scheme colors"},
		{Value: "theme.mode", Title: "Color mode", Category: "Appearance", SearchText: "dark mode light mode system theme"},
		{Value: "animations", Title: "Animations", Category: "Appearance", SearchText: "motion effects"},
		{Value: "session.sidebar", Title: "Sidebar", Category: "Session", SearchText: "side panel"},
		{Value: "session.scrollbar", Title: "Scrollbar", Category: "Session", SearchText: "scroll bar"},
		{Value: "session.submit_scroll", Title: "Scroll on send", Category: "Session", SearchText: "submit scroll position jump to latest follow"},
		{Value: "session.thinking", Title: "Thinking", Category: "Session", SearchText: "reasoning chain of thought"},
		{Value: "session.markdown", Title: "Markdown", Category: "Session", SearchText: "syntax concealment rendering"},
		{Value: "session.grouping", Title: "Tool grouping", Category: "Session", SearchText: "transcript messages reads searches"},
		{Value: "session.verbosity", Title: "Verbosity", Category: "Session", SearchText: "detail activity summary transcript"},
		{Value: "session.image_preview", Title: "Transcript images", Category: "Session", SearchText: "images inline"},
		{Value: "session.tps", Title: "TPS", Category: "Session", SearchText: "tokens per second speed"},
		{Value: "session.new_location", Title: "New session location", Category: "Session", SearchText: "launch directory workspace"},
		{Value: "session.permissions", Title: "Permissions", Category: "Session", SearchText: "auto accept approval"},
		{Value: "tabs.mode", Title: "Mode", Category: "Tabs"},
		{Value: "tabs.scope", Title: "Scope", Category: "Tabs"},
		{Value: "tabs.layout", Title: "Layout", Category: "Tabs", SearchText: "sidebar orientation left"},
		{Value: "tabs.indicators", Title: "Indicators", Category: "Tabs", SearchText: "tab numbers number mode status icons"},
		{Value: "diffs.view", Title: "Layout", Category: "Diffs", SearchText: "diff layout split diff unified diff"},
		{Value: "diffs.wrap", Title: "Wrapping", Category: "Diffs", SearchText: "diff wrap word wrap line wrap"},
		{Value: "terminal.title", Title: "Window title", Category: "Terminal", SearchText: "terminal title tab title"},
	}
	settingsCases := []struct {
		query string
		want  []string
	}{
		{"tab", []string{"Tabs:Indicators", "Tabs:Layout", "Tabs:Scope", "Tabs:Mode", "Terminal:Window title"}},
		{"session", []string{"Session:New session location", "Session:Sidebar", "Session:Scroll on send", "Session:Verbosity", "Session:Markdown", "Session:TPS", "Session:Permissions", "Session:Tool grouping", "Session:Transcript images", "Session:Thinking", "Session:Scrollbar", "Tabs:Indicators"}},
		{"diff", []string{"Diffs:Wrapping", "Diffs:Layout"}},
		{"mode", []string{"Appearance:Color mode", "Tabs:Mode", "Tabs:Indicators"}},
		{"a", []string{"Appearance:Animations", "Tabs:Layout", "Tabs:Indicators", "Session:Markdown", "Diffs:Layout", "Session:Transcript images", "Diffs:Wrapping", "Appearance:Color mode", "Session:Sidebar", "Session:New session location", "Session:Scrollbar", "Appearance:Theme", "Terminal:Window title", "Session:Permissions", "Session:Verbosity", "Tabs:Scope", "Tabs:Mode", "Session:Thinking", "Session:Tool grouping", "Session:Scroll on send"}},
	}
	for _, tc := range settingsCases {
		ds := NewDialogSelect(DialogSelectConfig{Options: settings})
		ds.SetFilter(tc.query)
		gotOpts := ds.Filtered()
		got := make([]string, len(gotOpts))
		for i, o := range gotOpts {
			got[i] = o.Category + ":" + o.Title
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("settings query %q:\n got  %v\n want %v", tc.query, got, tc.want)
		}
	}

	type slashCmd struct {
		display string
		desc    string
	}
	homeCommands := []slashCmd{
		{"/agents", "Switch agent"},
		{"/auth", "Connect an integration"},
		{"/automation", "create an automation, or list, pause, resume and delete them"},
		{"/btw", "One-shot answer from the session's context without adding to it"},
		{"/cd", "Change working directory"},
		{"/clear", "Start a new session"},
		{"/connect", "Connect an integration"},
		{"/continue", "Switch session"},
		{"/debug", "Show debug info"},
		{"/diff", "Open diff viewer"},
		{"/editor", "Open editor"},
		{"/effort", "Switch model variant"},
		{"/exit", "Exit the app"},
		{"/goal", "Set, pause, resume, or clear the session goal"},
		{"/help", "Show help"},
		{"/highlights", "Show release highlights"},
		{"/init", "guided AGENTS.md setup"},
		{"/login", "Connect an integration"},
		{"/mcps", "Toggle MCPs"},
		{"/models", "Switch model"},
		{"/new", "Start a new session"},
		{"/open", "Open project or session"},
		{"/pair", "Pair device"},
		{"/plugins", "Manage plugins"},
		{"/project", "Open project or session"},
		{"/projects", "Open project or session"},
		{"/q", "Exit the app"},
		{"/quit", "Exit the app"},
		{"/reload", "Reload configuration"},
		{"/restart", "Restart service"},
		{"/resume", "Switch session"},
		{"/review", "review changes [commit|branch|pr], defaults to uncommitted"},
		{"/sessions", "Switch session"},
		{"/settings", "Open settings"},
		{"/skills", "Browse skills"},
		{"/stash", "View stashed prompts"},
		{"/stats", "Show usage stats"},
		{"/status", "View status"},
		{"/terminal", "Open terminal"},
		{"/themes", "Switch theme"},
		{"/thinking", "Switch model variant"},
		{"/update", "Update OpenCode"},
		{"/usage", "Show usage"},
		{"/variants", "Switch model variant"},
		{"/web", "Pair device"},
		{"/worktrees", "Manage worktrees"},
	}
	slashCases := []struct {
		query string
		want  []string
	}{
		{"th", []string{"/themes", "/thinking", "/quit", "/exit", "/q", "/goal", "/btw", "/automation", "/auth", "/stash"}},
		{"speed", []string{"/review", "/automation"}},
		{"se", []string{"/settings", "/sessions", "/continue", "/resume", "/restart", "/new", "/clear", "/init", "/open", "/project"}},
		{"co", []string{"/connect", "/continue", "/update", "/reload", "/login", "/auth", "/review", "/btw", "/automation", "/models"}},
		{"re", []string{"/restart", "/review", "/reload", "/resume", "/highlights", "/goal", "/automation", "/worktrees", "/cd", "/project"}},
		{"pr", []string{"/project", "/projects", "/stash", "/open", "/review", "/goal", "/automation", "/web", "/pair", "/terminal"}},
		{"ex", []string{"/exit", "/q", "/quit", "/btw"}},
	}
	for _, tc := range slashCases {
		var scored []fuzzysortHeapItem[string]
		for _, cmd := range homeCommands {
			ns, nok := fuzzysortSingle(tc.query, cmd.display)
			ds, dok := fuzzysortSingle(tc.query, cmd.desc)
			if !nok && !dok {
				continue
			}
			raw := make([]float64, 0, 2)
			if nok {
				raw = append(raw, fuzzysortDenormalize(ns))
			}
			if dok {
				raw = append(raw, fuzzysortDenormalize(ds))
			}
			combined := fuzzysortNormalize(fuzzysortCombineRaw(raw))
			if nok && strings.HasPrefix(cmd.display, "/"+tc.query) {
				combined *= 2.0
			}
			scored = append(scored, fuzzysortHeapItem[string]{
				item:  cmd.display,
				score: fuzzysortDenormalize(combined),
			})
		}
		got := fuzzysortRank(scored, 10)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("slash query %q:\n got  %v\n want %v", tc.query, got, tc.want)
		}
	}
}

func TestFuzzysortPortBodiesIdenticalAcrossModules(t *testing.T) {
	otherPath := filepath.Join("..", "..", "..", "components", "pig-opencode", "extensions", "pig-opencode", "fuzzysort.go")
	otherRaw, err := os.ReadFile(otherPath)
	if err != nil {
		t.Skipf("extension module fuzzysort.go not present at %s: %v", otherPath, err)
	}
	thisRaw, err := os.ReadFile("fuzzysort.go")
	if err != nil {
		t.Fatalf("read frontend fuzzysort.go: %v", err)
	}
	stripPkg := func(s string) string {
		if idx := strings.IndexByte(s, '\n'); idx >= 0 {
			return s[idx+1:]
		}
		return s
	}
	if stripPkg(string(thisRaw)) != stripPkg(string(otherRaw)) {
		t.Fatalf("frontend/fuzzysort.go and extensions/pig-opencode/fuzzysort.go bodies diverged; keep them identical apart from the package clause")
	}
}
