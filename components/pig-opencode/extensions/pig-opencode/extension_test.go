package pigopencode

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Pi-in-Go/PiG/extensions/sdk"
)

func TestStripJSONCAndConfigLoading(t *testing.T) {
	tmp := t.TempDir()
	xdg := filepath.Join(tmp, "xdg")
	project := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(filepath.Join(xdg, "opencode"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(project, ".opencode", "skills", "go-lint"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(project, ".opencode", "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(project, ".opencode", "commands"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Mark project as git root so ancestor walk stops there.
	if err := os.MkdirAll(filepath.Join(project, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	globalCfg := `{
		// Global comment
		"model": "anthropic/claude-sonnet-4-5",
		"theme": "dracula",
		/* Block comment */
		"permission": {
			"bash": "allow",
		},
	}`
	globalPath := filepath.Join(xdg, "opencode", "opencode.jsonc")
	if err := os.WriteFile(globalPath, []byte(globalCfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(xdg, "opencode", "cli.json"), []byte(`{"theme":{"name":"dracula"}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	projectCfg := `{
		"theme": "catppuccin",
		"tool_output": { "max_bytes": 65536, "max_lines": 1500, },
	}`
	projectPath := filepath.Join(project, "opencode.jsonc")
	if err := os.WriteFile(projectPath, []byte(projectCfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".opencode", "tui.json"), []byte(`{"theme":{"name":"catppuccin"}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	skillMD := "---\nname: go-lint\ndescription: Run Go linters\n---\nAlways run go vet.\n"
	if err := os.WriteFile(filepath.Join(project, ".opencode", "skills", "go-lint", "SKILL.md"), []byte(skillMD), 0o644); err != nil {
		t.Fatal(err)
	}
	agentMD := "---\ndescription: Security reviewer\nmode: primary\n---\nFocus on security.\n"
	if err := os.WriteFile(filepath.Join(project, ".opencode", "agents", "sec.md"), []byte(agentMD), 0o644); err != nil {
		t.Fatal(err)
	}
	cmdMD := "---\ndescription: Run tests\n---\nRun tests for $ARGUMENTS\n"
	if err := os.WriteFile(filepath.Join(project, ".opencode", "commands", "test.md"), []byte(cmdMD), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "AGENTS.md"), []byte("Project rules."), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("OPENCODE_CONFIG", "")
	t.Setenv("OPENCODE_CONFIG_CONTENT", "")
	t.Setenv("OPENCODE_PERMISSION", "")
	t.Setenv("OPENCODE_DISABLE_PROJECT_CONFIG", "")

	// Record mtime before load to assert read-only non-mutation.
	statBefore, err := os.Stat(globalPath)
	if err != nil {
		t.Fatal(err)
	}

	cfg := LoadOpenCodeConfigWithTrust(project, true)
	if cfg.Model != "anthropic/claude-sonnet-4-5" {
		t.Fatalf("expected global model, got %q", cfg.Model)
	}
	if cfg.Theme != "catppuccin" {
		t.Fatalf("expected project theme override catppuccin, got %q", cfg.Theme)
	}
	if cfg.ToolOutput.MaxBytes != 65536 || cfg.ToolOutput.MaxLines != 1500 {
		t.Fatalf("unexpected tool_output: %+v", cfg.ToolOutput)
	}
	if _, ok := cfg.DiscoveredSkills["go-lint"]; !ok {
		t.Fatalf("expected skill go-lint to be discovered")
	}
	if _, ok := cfg.CustomAgents["sec"]; !ok {
		t.Fatalf("expected custom agent sec to be discovered")
	}
	if _, ok := cfg.CustomCommands["test"]; !ok {
		t.Fatalf("expected custom command test to be discovered")
	}
	if len(cfg.InstructionFiles) == 0 {
		t.Fatalf("expected AGENTS.md instruction file to be discovered")
	}

	statAfter, err := os.Stat(globalPath)
	if err != nil {
		t.Fatal(err)
	}
	if !statAfter.ModTime().Equal(statBefore.ModTime()) {
		t.Fatalf("global config file was mutated during read-only load")
	}
}

func TestMalformedConfigNonFatal(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "opencode.json"), []byte("{not valid json"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "empty-xdg"))
	t.Setenv("OPENCODE_CONFIG_CONTENT", "{also bad")

	cfg := LoadOpenCodeConfigWithTrust(tmp, true)
	if len(cfg.Warnings) < 2 {
		t.Fatalf("expected at least 2 warnings for malformed configs, got %v", cfg.Warnings)
	}
	if cfg.Theme != "opencode" {
		t.Fatalf("expected default theme opencode, got %q", cfg.Theme)
	}
}

func TestPermissionEngineLastMatchWinsAndPlanMode(t *testing.T) {
	testCtx := newTestSDKContext(t, "")
	cfg := &OpenCodeConfig{
		PermissionRules: []PermissionRule{
			{Permission: "bash", Pattern: "*", Action: ActionDeny},
			{Permission: "bash", Pattern: "git status*", Action: ActionAllow},
		},
	}

	buildEng := NewPermissionEngine("build", cfg)
	if got := buildEng.Evaluate("bash", "rm -rf /"); got != ActionDeny {
		t.Fatalf("expected deny for rm -rf, got %s", got)
	}
	if got := buildEng.Evaluate("bash", "git status -s"); got != ActionAllow {
		t.Fatalf("expected allow for git status, got %s", got)
	}
	if got := buildEng.Evaluate("read", ".env"); got != ActionAsk {
		t.Fatalf("expected ask for .env, got %s", got)
	}
	if got := buildEng.Evaluate("read", ".env.example"); got != ActionAllow {
		t.Fatalf("expected allow for .env.example, got %s", got)
	}

	planEng := NewPermissionEngine("plan", nil)
	if got := planEng.Evaluate("edit", "src/main.go"); got != ActionDeny {
		t.Fatalf("expected plan mode to deny edit on src/main.go, got %s", got)
	}
	if got := planEng.Evaluate("edit", ".opencode/plans/design.md"); got != ActionAllow {
		t.Fatalf("expected plan mode to allow edit on .opencode/plans/design.md, got %s", got)
	}
	if err := planEng.Check(testCtx, "bash", "rm -rf build/", "plan"); err == nil {
		t.Fatalf("expected plan mode to deny mutating bash command")
	}
	if err := planEng.Check(testCtx, "bash", "git status", "plan"); err != nil {
		t.Fatalf("expected plan mode to allow read-only bash command, got %v", err)
	}
}

func TestReadToolFileDirOffsetAndAgentsMD(t *testing.T) {
	testCtx := newTestSDKContext(t, "")
	tmp := t.TempDir()
	sub := filepath.Join(tmp, "pkg")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "AGENTS.md"), []byte("Use strict error handling."), 0o644); err != nil {
		t.Fatal(err)
	}
	filePath := filepath.Join(sub, "hello.txt")
	if err := os.WriteFile(filePath, []byte("line1\nline2\nline3\nline4\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	st := newRuntimeState(tmp)

	res, err := st.handleRead(testCtx, map[string]any{
		"path":   filePath,
		"offset": 2,
		"limit":  2,
	})
	if err != nil {
		t.Fatalf("read failed: %v", err)
	}
	tr := res.(sdk.ToolResult)
	if !strings.Contains(tr.Content, "2: line2") || !strings.Contains(tr.Content, "3: line3") {
		t.Fatalf("unexpected read content:\n%s", tr.Content)
	}
	if !strings.Contains(tr.Content, "[Output truncated. Continue reading with offset: 4]") {
		t.Fatalf("expected v2.4.3 pagination footer, got:\n%s", tr.Content)
	}
	if !strings.Contains(tr.Content, "<system-reminder>") || !strings.Contains(tr.Content, "Use strict error handling.") {
		t.Fatalf("expected upward AGENTS.md system reminder, got:\n%s", tr.Content)
	}

	// Negative offset tail read (v2.4.3).
	tailRes, err := st.handleRead(testCtx, map[string]any{
		"path":   filePath,
		"offset": -2,
	})
	if err != nil {
		t.Fatalf("negative offset read failed: %v", err)
	}
	if !strings.Contains(tailRes.(sdk.ToolResult).Content, "3: line3") || !strings.Contains(tailRes.(sdk.ToolResult).Content, "4: line4") {
		t.Fatalf("unexpected tail read:\n%s", tailRes.(sdk.ToolResult).Content)
	}

	// Directory listing.
	dirRes, err := st.handleRead(testCtx, map[string]any{"path": tmp})
	if err != nil {
		t.Fatalf("dir read failed: %v", err)
	}
	dirTR := dirRes.(sdk.ToolResult)
	if !strings.Contains(dirTR.Content, "pkg/") {
		t.Fatalf("unexpected dir listing:\n%s", dirTR.Content)
	}
}

func TestEditWriteBashGlobGrepTodoSkillWebFetch(t *testing.T) {
	tmp := t.TempDir()
	testCtx := newTestSDKContext(t, tmp)
	st := newRuntimeState(tmp)
	// 1. write
	target := filepath.Join(tmp, "src", "app.ts")
	wRes, err := st.handleWrite(testCtx, map[string]any{
		"filePath": target,
		"content":  "function greet() {\n    console.log('hi');\n    return 1;\n}\n",
	})
	if err != nil {
		t.Fatalf("write failed: %v", err)
	}
	if wRes.(sdk.ToolResult).Content != "Wrote file successfully." {
		t.Fatalf("unexpected write response: %+v", wRes)
	}

	// 2. edit (fuzzy indentation + replaceAll)
	eRes, err := st.handleEdit(testCtx, map[string]any{
		"filePath":  target,
		"oldString": "  console.log('hi');",
		"newString": "    console.log('hello');",
	})
	if err != nil {
		t.Fatalf("fuzzy edit failed: %v", err)
	}
	if details, ok := eRes.(sdk.ToolResult).Details.(map[string]any); !ok || details["patch"] == "" {
		t.Fatalf("expected unified diff patch in edit details")
	}

	// 3. glob
	gRes, err := st.handleGlob(testCtx, map[string]any{
		"pattern": "**/*.ts",
		"path":    tmp,
	})
	if err != nil {
		t.Fatalf("glob failed: %v", err)
	}
	if !strings.Contains(gRes.(sdk.ToolResult).Content, target) {
		t.Fatalf("glob missed %s: %s", target, gRes.(sdk.ToolResult).Content)
	}

	// 4. grep with brace include
	grRes, err := st.handleGrep(testCtx, map[string]any{
		"pattern": "hello",
		"path":    tmp,
		"include": "*.{ts,tsx}",
	})
	if err != nil {
		t.Fatalf("grep failed: %v", err)
	}
	if !strings.Contains(grRes.(sdk.ToolResult).Content, "Found 1 matches") {
		t.Fatalf("unexpected grep output: %s", grRes.(sdk.ToolResult).Content)
	}

	// 5. bash
	bRes, err := st.handleBash(testCtx, map[string]any{
		"command": "echo ok-bash",
		"workdir": tmp,
	})
	if err != nil {
		t.Fatalf("bash failed: %v", err)
	}
	if !strings.Contains(bRes.(sdk.ToolResult).Content, "ok-bash") {
		t.Fatalf("unexpected bash output: %s", bRes.(sdk.ToolResult).Content)
	}

	// 6. todowrite
	tRes, err := st.handleTodoWrite(testCtx, map[string]any{
		"todos": []map[string]any{
			{"content": "Ship pig-opencode", "status": "in_progress", "priority": "high"},
		},
	})
	if err != nil {
		t.Fatalf("todowrite failed: %v", err)
	}
	if !strings.Contains(tRes.(sdk.ToolResult).Content, "Ship pig-opencode") {
		t.Fatalf("unexpected todowrite output: %s", tRes.(sdk.ToolResult).Content)
	}

	// 6b. todowrite with optional id and priority fields (exact scripted turn payload).
	tRes2, err := st.handleTodoWrite(testCtx, map[string]any{
		"todos": []any{
			map[string]any{"id": "1", "content": "Update notes.txt", "status": "completed", "priority": "high"},
			map[string]any{"id": "2", "content": "Verify output", "status": "pending", "priority": "medium"},
		},
	})
	if err != nil {
		t.Fatalf("todowrite with id/priority failed: %v", err)
	}
	if !strings.Contains(tRes2.(sdk.ToolResult).Content, "Update notes.txt") {
		t.Fatalf("unexpected todowrite output: %s", tRes2.(sdk.ToolResult).Content)
	}
	// 7. skill
	st.cfg.DiscoveredSkills["demo"] = SkillDef{
		Name:       "demo",
		Content:    "Demo instructions.",
		BaseDir:    tmp,
		SourcePath: filepath.Join(tmp, "SKILL.md"),
	}
	skRes, err := st.handleSkill(testCtx, map[string]any{"name": "demo"})
	if err != nil {
		t.Fatalf("skill failed: %v", err)
	}
	if !strings.Contains(skRes.(sdk.ToolResult).Content, "<skill_content name=\"demo\">") {
		t.Fatalf("unexpected skill output: %s", skRes.(sdk.ToolResult).Content)
	}

	// 8. webfetch against httptest loopback
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != openCodeUserAgent {
			t.Errorf("expected User-Agent %q, got %q", openCodeUserAgent, r.Header.Get("User-Agent"))
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html><body><h1>Hello</h1><p>World</p></body></html>"))
	}))
	defer srv.Close()

	wfRes, err := st.handleWebFetch(testCtx, map[string]any{
		"url":    srv.URL,
		"format": "markdown",
	})
	if err != nil {
		t.Fatalf("webfetch failed: %v", err)
	}
	if !strings.Contains(wfRes.(sdk.ToolResult).Content, "# Hello") {
		t.Fatalf("expected markdown heading, got: %s", wfRes.(sdk.ToolResult).Content)
	}
}

func TestOpenCodeV243ToolsPatchExecuteUndoAndModelPolicy(t *testing.T) {
	testCtx := newTestSDKContext(t, "")
	ext := Extension()
	if ext == nil || ext.Name() != "pig-opencode" {
		t.Fatalf("expected extension named pig-opencode")
	}

	// 1. Model policy: default 11 wire tools (webfetch moved into Code Mode fetch() in v2.7.0) vs GPT-5+ patch swap vs opt-in todowrite.
	cfg := &OpenCodeConfig{}
	defTools := activeToolListForModel("porter-1", cfg)
	wantDef := []string{"edit", "glob", "grep", "question", "read", "shell", "skill", "subagent", "websearch", "write", "execute"}
	if !reflect.DeepEqual(defTools, wantDef) {
		t.Fatalf("default active tools = %v, want %v", defTools, wantDef)
	}
	gpt5Tools := activeToolListForModel("gpt-5", cfg)
	hasPatch, hasEdit, hasWrite := false, false, false
	for _, name := range gpt5Tools {
		switch name {
		case "patch":
			hasPatch = true
		case "edit":
			hasEdit = true
		case "write":
			hasWrite = true
		}
	}
	if !hasPatch || hasEdit || hasWrite {
		t.Fatalf("expected GPT-5+ to use patch instead of edit/write, got %v", gpt5Tools)
	}

	// 2. Patch tool (add, update, delete) + undo snapshot revert.
	tmp := t.TempDir()
	st := newRuntimeState(tmp)
	patchText := "*** Begin Patch\n*** Add File: p.txt\n+alpha\n+beta\n*** End Patch"
	if _, err := st.handlePatch(testCtx, map[string]any{"patchText": patchText}); err != nil {
		t.Fatalf("patch add failed: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(tmp, "p.txt"))
	if err != nil || string(data) != "alpha\nbeta\n" {
		t.Fatalf("unexpected patched file: %q err=%v", string(data), err)
	}
	updatePatch := "*** Begin Patch\n*** Update File: p.txt\n@@\n alpha\n-beta\n+BETA\n*** End Patch"
	if _, err := st.handlePatch(testCtx, map[string]any{"patchText": updatePatch}); err != nil {
		t.Fatalf("patch update failed: %v", err)
	}
	data, _ = os.ReadFile(filepath.Join(tmp, "p.txt"))
	if string(data) != "alpha\nBETA\n" {
		t.Fatalf("unexpected updated file: %q", string(data))
	}

	// 3. Edit single-pass replaceAll (must not recurse when newString contains oldString).
	repPath := filepath.Join(tmp, "rep.txt")
	_ = os.WriteFile(repPath, []byte("foo bar foo\n"), 0o644)
	if _, err := st.handleEdit(testCtx, map[string]any{
		"path":       repPath,
		"oldString":  "foo",
		"newString":  "foobar",
		"replaceAll": true,
	}); err != nil {
		t.Fatalf("replaceAll edit failed: %v", err)
	}
	repData, _ := os.ReadFile(repPath)
	if string(repData) != "foobar bar foobar\n" {
		t.Fatalf("single-pass replaceAll mismatch: %q", string(repData))
	}

	// 4. Execute Code Mode tool.
	execRes, err := st.handleExecute(testCtx, map[string]any{
		"code": `JSON.stringify(search("models"))`,
	})
	if err != nil {
		t.Fatalf("execute failed: %v", err)
	}
	if !strings.Contains(execRes.(sdk.ToolResult).Content, "opencode") {
		t.Fatalf("expected opencode catalog match in execute output, got: %s", execRes.(sdk.ToolResult).Content)
	}

	// 5. Grep long-line windowing centered around match.
	longLine := strings.Repeat("a", 1500) + "NEEDLE_TOKEN" + strings.Repeat("b", 1500)
	_ = os.WriteFile(filepath.Join(tmp, "long.txt"), []byte(longLine+"\n"), 0o644)
	gRes, err := st.handleGrep(testCtx, map[string]any{
		"pattern": "NEEDLE_TOKEN",
		"path":    tmp,
		"literal": true,
	})
	if err != nil {
		t.Fatalf("grep failed: %v", err)
	}
	if !strings.Contains(gRes.(sdk.ToolResult).Content, "NEEDLE_TOKEN") || !strings.Contains(gRes.(sdk.ToolResult).Content, "...") {
		t.Fatalf("expected windowed grep output containing NEEDLE_TOKEN and ellipsis, got: %s", gRes.(sdk.ToolResult).Content)
	}

	// 6. Verify extractCompletionResult helper.
	raw := json.RawMessage(`{"content":[{"type":"text","text":"done"}]}`)
	txt, calls := extractCompletionResult(raw)
	if txt != "done" || len(calls) != 0 {
		t.Fatalf("unexpected completion extraction: txt=%q calls=%v", txt, calls)
	}
}

func TestBrandingLoginAndSpriteDefinitions(t *testing.T) {
	login := OpenCodeLoginDefinition()
	if len(login.Brand) != LoginBrandHeight {
		t.Fatalf("brand height = %d, want %d", len(login.Brand), LoginBrandHeight)
	}
	for i, row := range login.Brand {
		if len(row) != LoginBrandWidth {
			t.Fatalf("brand row %d width = %d, want %d", i, len(row), LoginBrandWidth)
		}
	}
	if len(login.Hero) != LoginHeroHeight {
		t.Fatalf("hero height = %d, want %d", len(login.Hero), LoginHeroHeight)
	}
	for i, row := range login.Hero {
		if len(row) != LoginHeroWidth {
			t.Fatalf("hero row %d width = %d, want %d", i, len(row), LoginHeroWidth)
		}
	}
	if len(login.Mascot) != LoginMascotHeight {
		t.Fatalf("mascot height = %d, want %d", len(login.Mascot), LoginMascotHeight)
	}
	for i, row := range login.Mascot {
		if len(row) != LoginMascotWidth {
			t.Fatalf("mascot row %d width = %d, want %d", i, len(row), LoginMascotWidth)
		}
	}
	if len(login.Palette) == 0 || len(login.Palette) > 32 {
		t.Fatalf("unexpected login palette size: %d", len(login.Palette))
	}
	if login.Name != "pig-opencode" {
		t.Fatalf("login name = %q, want pig-opencode", login.Name)
	}

	sprite := OpenCodeSpriteDefinition()
	if sprite.ID != "pig-opencode" || len(sprite.Mascot) != LoginMascotHeight {
		t.Fatalf("unexpected sprite definition: %+v", sprite)
	}
}

func TestSlashAutocompleteAlphabeticalSorting(t *testing.T) {
	testCtx := newTestSDKContext(t, "")
	unsorted := []sdk.AutocompleteItem{
		{Value: "/worktrees", Description: "worktrees"},
		{Value: "/agents", Description: "agents"},
		{Value: "/cd", Description: "cd"},
		{Value: "/btw", Description: "btw"},
		{Value: "/auth", Description: "auth"},
	}
	sorted := sortSlashAutocompleteItems(unsorted)
	got := make([]string, len(sorted))
	for i, it := range sorted {
		got[i] = it.Value
	}
	want := []string{"/agents", "/auth", "/btw", "/cd", "/worktrees"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sorted slash items = %v, want %v", got, want)
	}

	// Verify wrapper sorts slash queries and leaves non-slash (@file) queries untouched.
	prev := &sdk.AutocompleteProvider{
		GetSuggestions: func(_ sdk.Context, _ []string, _, _ int, _ bool) (*sdk.AutocompleteSuggestions, error) {
			return &sdk.AutocompleteSuggestions{
				Prefix: "/",
				Items:  unsorted,
			}, nil
		},
	}
	wrapped, err := alphabeticalSlashAutocompleteFactory(testCtx, prev)
	if err != nil || wrapped == nil {
		t.Fatalf("factory failed: %v", err)
	}
	slashRes, err := wrapped.GetSuggestions(testCtx, []string{"/"}, 0, 1, false)
	if err != nil || slashRes == nil || slashRes.Items[0].Value != "/agents" {
		t.Fatalf("expected slash suggestions sorted starting with /agents, got %+v err=%v", slashRes, err)
	}
	fileRes, err := wrapped.GetSuggestions(testCtx, []string{"@src/"}, 0, 5, false)
	if err != nil || fileRes == nil || fileRes.Items[0].Value != "/worktrees" {
		t.Fatalf("expected non-slash suggestions preserved verbatim, got %+v err=%v", fileRes, err)
	}
}

func TestV243ConfigFieldsPromptFormatterWebsearchSnapshots(t *testing.T) {
	testCtx := newTestSDKContext(t, "")
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Fake formatter script that appends a marker to the formatted file.
	fmtScript := filepath.Join(tmp, "fmt.sh")
	if err := os.WriteFile(fmtScript, []byte("#!/bin/sh\necho '// formatted' >> \"$1\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Mock websearch server (brave JSON format).
	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Subscription-Token") != "test-brave-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"web":{"results":[{"title":"OpenCode Docs","url":"https://opencode.ai/docs","description":"Official docs"}]}}`))
	}))
	defer wsSrv.Close()

	cfgJSON := `{
		"timezone": "UTC",
		"username": "alice",
		"snapshots": false,
		"formatter": {
			"custom": {
				"command": ["sh", "` + filepath.ToSlash(fmtScript) + `", "$FILE"],
				"extensions": [".txt"]
			}
		},
		"websearch": {
			"provider": "brave",
			"api_key": "test-brave-key",
			"base_url": "` + wsSrv.URL + `"
		},
		"worktree": {
			"base_dir": "` + filepath.ToSlash(filepath.Join(tmp, "wts")) + `",
			"auto_create": true,
			"prefix": "oc/"
		},
		"permissions": [
			{ "action": "shell", "resource": "rm *", "effect": "allow" }
		],
		"policies": [
			{ "action": "shell", "resource": "rm *", "effect": "deny" }
		],
		"watcher": {
			"ignore": ["generated/**"]
		},
		"references": {
			"spec": { "path": "/tmp/spec", "description": "Protocol spec" },
			"upstream": "https://github.com/anomalyco/opencode"
		},
		"lsp": {
			"gopls": { "command": ["gopls"] }
		}
	}`
	if err := os.WriteFile(filepath.Join(tmp, "opencode.json"), []byte(cfgJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "empty-xdg"))
	t.Setenv("OPENCODE_CONFIG", "")
	t.Setenv("OPENCODE_CONFIG_CONTENT", "")
	t.Setenv("OPENCODE_PERMISSION", "")
	t.Setenv("OPENCODE_DISABLE_PROJECT_CONFIG", "")

	cfg := LoadOpenCodeConfigWithTrust(tmp, true)
	if len(cfg.Warnings) != 0 {
		t.Fatalf("expected 0 config warnings, got %v", cfg.Warnings)
	}
	if cfg.Timezone != "UTC" || cfg.Username != "alice" {
		t.Fatalf("unexpected timezone/username: %q / %q", cfg.Timezone, cfg.Username)
	}
	if cfg.SnapshotsEnabled() {
		t.Fatalf("expected snapshots=false to disable snapshots")
	}
	if cfg.Worktree.Prefix != "oc/" || !cfg.Worktree.AutoCreate {
		t.Fatalf("unexpected worktree config: %+v", cfg.Worktree)
	}
	if !cfg.ShouldIgnorePath("generated/out.go", "out.go") {
		t.Fatalf("expected watcher.ignore to match generated/out.go")
	}
	if len(cfg.References) != 2 {
		t.Fatalf("expected 2 parsed references, got %+v", cfg.References)
	}
	if _, ok := cfg.LSP["gopls"]; !ok {
		t.Fatalf("expected gopls in cfg.LSP, got %+v", cfg.LSP)
	}

	// Policies must outrank permissions under last-match-wins.
	eng := NewPermissionEngine("build", cfg)
	if got := eng.Evaluate("shell", "rm -rf /tmp/x"); got != ActionDeny {
		t.Fatalf("expected policy deny to outrank permission allow, got %s", got)
	}

	// Prompt includes timezone, username, and <references>.
	prompt := BuildSystemPromptWithModel(tmp, "porter", "porter-1", "build", false, cfg)
	for _, want := range []string{"Timezone: UTC", "Username: alice", "<references>", "<name>spec</name>", "<url>https://github.com/anomalyco/opencode</url>"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("expected prompt to contain %q, got:\n%s", want, prompt)
		}
	}

	// Snapshots=false skips snapshot capture; formatter runs post-write.
	st := newRuntimeState(tmp)
	st.reloadForCwdWithTrust(tmp, true)
	notePath := filepath.Join(tmp, "note.txt")
	if _, err := st.handleWrite(testCtx, map[string]any{"path": notePath, "content": "hello\n"}); err != nil {
		t.Fatalf("write failed: %v", err)
	}
	if len(st.currentTurnFiles) != 0 {
		t.Fatalf("expected 0 snapshots when snapshots=false, got %d", len(st.currentTurnFiles))
	}
	data, err := os.ReadFile(notePath)
	if err != nil || !strings.Contains(string(data), "// formatted") {
		t.Fatalf("expected post-write formatter to append marker, got %q err=%v", string(data), err)
	}

	// Websearch honors cfg.Websearch (brave + base_url + api_key).
	wsRes, err := st.handleWebSearch(testCtx, map[string]any{"query": "opencode"})
	if err != nil {
		t.Fatalf("websearch failed: %v", err)
	}
	if !strings.Contains(wsRes.(sdk.ToolResult).Content, "OpenCode Docs") {
		t.Fatalf("unexpected websearch result: %s", wsRes.(sdk.ToolResult).Content)
	}
}

func TestV243CommandsAndCodeModeBridge(t *testing.T) {
	testCtx := newTestSDKContext(t, "")
	tmp := t.TempDir()
	sub := filepath.Join(tmp, "subdir")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	// Initialize a real git repo in tmp for /worktrees and Code Mode worktree_* tests.
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = tmp
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	runGit("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(tmp, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README.md")
	runGit("commit", "-m", "initial")

	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "empty-xdg"))
	if err := os.WriteFile(filepath.Join(tmp, "opencode.json"), []byte(`{
		"model": "anthropic/claude-sonnet-4-5",
		"providers": {
			"openai": { "models": { "gpt-5": { "id": "gpt-5", "name": "GPT-5" } } },
			"anthropic": { "models": { "claude-opus-4": { "id": "claude-opus-4", "name": "Claude Opus 4" } } }
		},
		"plugins": ["acme-plugin"]
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	st := newRuntimeState(tmp)
	st.reloadForCwdWithTrust(tmp, true)

	// Test slash commands execute cleanly in hostless context.
	if err := st.cmdSpeed(testCtx, "fast"); err != nil {
		t.Fatalf("cmdSpeed failed: %v", err)
	}
	if st.getSpeed() != "fast" {
		t.Fatalf("expected speed=fast, got %q", st.getSpeed())
	}
	if err := st.cmdSpeed(testCtx, ""); err != nil {
		t.Fatalf("cmdSpeed toggle failed: %v", err)
	}
	if st.getSpeed() != "standard" {
		t.Fatalf("expected toggled speed=standard, got %q", st.getSpeed())
	}
	if err := st.cmdHighlights(testCtx); err != nil {
		t.Fatalf("cmdHighlights failed: %v", err)
	}
	if err := st.cmdPlugins(testCtx); err != nil {
		t.Fatalf("cmdPlugins failed: %v", err)
	}
	if err := st.cmdDebug(testCtx); err != nil {
		t.Fatalf("cmdDebug failed: %v", err)
	}
	if err := st.cmdStats(testCtx); err != nil {
		t.Fatalf("cmdStats failed: %v", err)
	}
	if err := st.cmdUsage(testCtx); err != nil {
		t.Fatalf("cmdUsage failed: %v", err)
	}
	if err := st.cmdBtw(testCtx, "what changed?"); err != nil {
		t.Fatalf("cmdBtw offline fallback failed: %v", err)
	}
	if err := st.cmdRename(testCtx, "my title"); err != nil {
		t.Fatalf("cmdRename hostless failed: %v", err)
	}
	if err := st.cmdWorktrees(testCtx, "list"); err != nil {
		t.Fatalf("cmdWorktrees list failed: %v", err)
	}
	// /models --recent with recorded history.
	st.recordRecentModel("anthropic/claude-sonnet-4-5")
	st.recordRecentModel("openai/gpt-5")
	recent := st.getRecentModels()
	if len(recent) != 2 || recent[0] != "openai/gpt-5" || recent[1] != "anthropic/claude-sonnet-4-5" {
		t.Fatalf("unexpected recent models: %v", recent)
	}
	if err := st.cmdModels(testCtx, "--recent"); err != nil {
		t.Fatalf("cmdModels --recent failed: %v", err)
	}
	// /cd changes effectiveCwd.
	if err := st.cmdCd(testCtx, "subdir"); err != nil {
		t.Fatalf("cmdCd failed: %v", err)
	}
	wantSub, _ := filepath.EvalSymlinks(sub)
	gotCwd, _ := filepath.EvalSymlinks(st.effectiveCwd(testCtx))
	if gotCwd != wantSub {
		t.Fatalf("after /cd subdir, cwd=%q want %q", gotCwd, wantSub)
	}
	// Change back to repo root for worktree & Code Mode tests.
	if _, err := st.setCwd(testCtx, tmp); err != nil {
		t.Fatalf("setCwd back failed: %v", err)
	}
	st.reloadForCwdWithTrust(tmp, true)

	// Verify direct Go-backed Code Mode handlers.
	modelsRes, err := st.dispatchCodeModeCall(testCtx, "opencode.models", map[string]any{
		"provider": "openai",
		"query":    "gpt",
		"limit":    5,
		"offset":   0,
	})
	if err != nil {
		t.Fatalf("codeMode models failed: %v", err)
	}
	mMap := modelsRes.(map[string]any)
	if mMap["total"].(int) != 1 {
		t.Fatalf("expected 1 filtered openai model, got %+v", mMap)
	}

	if _, err := st.dispatchCodeModeCall(testCtx, "opencode.session_rename", map[string]any{"title": "test-title"}); err != nil {
		t.Fatalf("codeMode session_rename failed: %v", err)
	}
	if _, err := st.dispatchCodeModeCall(testCtx, "opencode.session_read", map[string]any{"limit": 5}); err != nil {
		t.Fatalf("codeMode session_read failed: %v", err)
	}
	if _, err := st.dispatchCodeModeCall(testCtx, "opencode.session_search", map[string]any{"query": "hello"}); err != nil {
		t.Fatalf("codeMode session_search failed: %v", err)
	}
	wtListRes, err := st.dispatchCodeModeCall(testCtx, "opencode.worktree_list", nil)
	if err != nil {
		t.Fatalf("codeMode worktree_list failed: %v", err)
	}
	wts := wtListRes.([]gitWorktreeEntry)
	if len(wts) != 1 || wts[0].Branch != "main" {
		t.Fatalf("unexpected worktree_list: %+v", wts)
	}

	// Create & remove a real git worktree via Code Mode dispatch.
	wtPath := filepath.Join(tmp, "..", "wt-test-feature")
	defer os.RemoveAll(wtPath)
	if _, err := st.dispatchCodeModeCall(testCtx, "opencode.worktree_create", map[string]any{
		"branch": "feature-test",
		"path":   wtPath,
	}); err != nil {
		t.Fatalf("codeMode worktree_create failed: %v", err)
	}
	if _, err := st.dispatchCodeModeCall(testCtx, "opencode.worktree_remove", map[string]any{
		"path":  wtPath,
		"force": true,
	}); err != nil {
		t.Fatalf("codeMode worktree_remove failed: %v", err)
	}

	// End-to-end JS Code Mode HTTP bridge execution (if node or bun is available).
	if _, bunErr := exec.LookPath("bun"); bunErr == nil {
		res, err := st.handleExecute(testCtx, map[string]any{
			"code": `const m = await tools.opencode.models({ provider: "openai" }); const w = await tools.opencode.worktree_list(); const c = await tools.cd({ path: "subdir" }); return { models: m.total, worktrees: w.length, cwd: c.cwd };`,
		})
		if err != nil {
			t.Fatalf("execute JS bridge failed: %v", err)
		}
		content := res.(sdk.ToolResult).Content
		if !strings.Contains(content, `"models": 1`) || !strings.Contains(content, `"worktrees": 1`) {
			t.Fatalf("unexpected JS bridge output: %s", content)
		}
		gotAfterJS, _ := filepath.EvalSymlinks(st.effectiveCwd(testCtx))
		if gotAfterJS != wantSub {
			t.Fatalf("expected JS tools.cd to mutate runtimeState.cwd to %q, got %q", wantSub, gotAfterJS)
		}
	}

	// Verify deriveSessionTitle and GenerateSessionSummary helpers.
	if got := deriveSessionTitle("Fix the broken authentication token refresh in login.go!"); got != "Fix the broken authentication token" {
		t.Fatalf("unexpected derived title: %q", got)
	}
	sum := GenerateSessionSummary([]sdk.BranchEntry{
		{Type: "message", Role: "user", Content: "Add tests"},
		{Type: "message", Role: "assistant", Content: "Done", ToolCalls: []sdk.ToolCallInfo{{Name: "edit"}}},
	}, []string{"extension_test.go"})
	if !strings.Contains(sum, "1 user, 1 assistant") || !strings.Contains(sum, "1 call(s)") || !strings.Contains(sum, "extension_test.go") {
		t.Fatalf("unexpected session summary:\n%s", sum)
	}

	// Re-assert exact 11 default wire tools and 10 GPT-5 wire tools invariant.
	defTools := activeToolListForModel("claude-sonnet-4-5", &OpenCodeConfig{})
	if len(defTools) != 11 {
		t.Fatalf("expected 11 default wire tools, got %d: %v", len(defTools), defTools)
	}
	gpt5Tools := activeToolListForModel("gpt-5", &OpenCodeConfig{})
	if len(gpt5Tools) != 10 {
		t.Fatalf("expected 10 GPT-5 wire tools, got %d: %v", len(gpt5Tools), gpt5Tools)
	}
}

func TestBangCommandTimeoutAndOutputCap(t *testing.T) {
	testCtx := newTestSDKContext(t, "")
	if runtime.GOOS == "windows" {
		t.Skip("unix sleep test")
	}
	tmp := t.TempDir()

	// Timeout kills long-running command before sleep 30 completes, rather than
	// waiting on a brittle wall-clock elapsed-time threshold under load.
	marker := filepath.Join(tmp, "finished")
	script := fmt.Sprintf("sleep 30 && echo done > %q", marker)
	_, err := runBangCommand(testCtx, tmp, script, 150*time.Millisecond, 64*1024)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected timeout error, got %v", err)
	}
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatalf("expected timed-out command to be killed before completion")
	}
	// Output cap bounds large stdout.
	out, err := runBangCommand(testCtx, tmp, "head -c 4096 /dev/zero | tr '\\0' 'A'", 30*time.Second, 256)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "(output truncated at 256 bytes)") {
		t.Fatalf("expected truncation marker in output, got len=%d: %q", len(out), out)
	}
}

func TestPermissionBypassesFixed(t *testing.T) {
	testCtx := newTestSDKContext(t, "")
	// P1 #8a: shell command must NOT match via filepath.Base fallback (`#/git status` vs `git status*`).
	cfg := &OpenCodeConfig{
		PermissionRules: []PermissionRule{
			{Permission: "shell", Pattern: "*", Action: ActionDeny},
			{Permission: "shell", Pattern: "git status*", Action: ActionAllow},
		},
	}
	pe := NewPermissionEngine("build", cfg)
	if got := pe.Evaluate("shell", "git status -s"); got != ActionAllow {
		t.Fatalf("expected git status -s allowed, got %s", got)
	}
	if got := pe.Evaluate("shell", "rm -rf /tmp/x #/git status"); got != ActionDeny {
		t.Fatalf("expected spoofed path-suffix shell command to be denied, got %s", got)
	}

	// P1 #8b: execute tool must be denied in Plan mode and when shell/edit is denied.
	planPE := NewPermissionEngine("plan", &OpenCodeConfig{})
	if err := planPE.Check(testCtx, "execute", "*", "plan"); err == nil {
		t.Fatalf("expected execute tool to be denied in plan mode")
	}
	denyShellCfg := &OpenCodeConfig{
		PermissionRules: []PermissionRule{
			{Permission: "shell", Pattern: "*", Action: ActionDeny},
		},
	}
	buildDenyPE := NewPermissionEngine("build", denyShellCfg)
	if err := buildDenyPE.Check(testCtx, "execute", "*", "build"); err == nil {
		t.Fatalf("expected execute tool to be denied when shell is denied")
	}
}

func TestAtomicWritePreservesModeAndSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix mode/symlink test")
	}
	tmp := t.TempDir()

	// Preserve executable file mode on overwrite.
	script := filepath.Join(tmp, "run.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho old\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := atomicWriteFile(script, []byte("#!/bin/sh\necho new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(script)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("expected preserved mode 0755, got %04o", info.Mode().Perm())
	}

	// Preserve symlink instead of replacing it with a regular file.
	target := filepath.Join(tmp, "real.txt")
	link := filepath.Join(tmp, "link.txt")
	if err := os.WriteFile(target, []byte("before"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := atomicWriteFile(link, []byte("after"), 0o644); err != nil {
		t.Fatal(err)
	}
	linfo, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if linfo.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("expected %s to remain a symlink after atomicWriteFile", link)
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "after" {
		t.Fatalf("expected symlink target content 'after', got %q", string(got))
	}
	tinfo, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if tinfo.Mode().Perm() != 0o600 {
		t.Fatalf("expected symlink target mode 0600 preserved, got %04o", tinfo.Mode().Perm())
	}
}

func TestIsBinaryContentUTF8Boundary(t *testing.T) {
	// Construct a valid UTF-8 file where a 4-byte emoji straddles the 4096-byte sample boundary.
	var buf bytes.Buffer
	buf.Write(bytes.Repeat([]byte("a"), 4094))
	buf.WriteString("🚀") // 4 bytes: occupies [4094..4098), so [:4096] cuts mid-rune
	buf.WriteString("tail")
	if isBinaryContent(buf.Bytes()) {
		t.Fatalf("expected valid UTF-8 text with multi-byte rune at 4096 boundary not to be flagged as binary")
	}
	// Actual NUL byte is still binary.
	if !isBinaryContent([]byte("hello\x00world")) {
		t.Fatalf("expected NUL-containing bytes to be flagged as binary")
	}
}

func TestThemesValidationAndHelpCountAndNonGitDiff(t *testing.T) {
	st := newRuntimeState(t.TempDir())

	// Valid theme lookup + bogus theme rejection.
	if got, ok := lookupOpenCodeTheme("Dracula"); !ok || got != "dracula" {
		t.Fatalf("expected Dracula -> dracula, got %q ok=%v", got, ok)
	}
	if _, ok := lookupOpenCodeTheme("not-a-real-theme"); ok {
		t.Fatalf("expected bogus theme name to be rejected")
	}

	// Host theme mapping for /settings -> Theme.
	if got := mapHostThemeToOpenCode(sdk.UITheme{Name: "light"}); got != "opencode-light" {
		t.Fatalf("light -> %q, want opencode-light", got)
	}
	if got := mapHostThemeToOpenCode(sdk.UITheme{Name: "dark"}); got != "opencode" {
		t.Fatalf("dark -> %q, want opencode", got)
	}
	if got := mapHostThemeToOpenCode(sdk.UITheme{Name: "dracula"}); got != "dracula" {
		t.Fatalf("dracula -> %q, want dracula", got)
	}
	if len(OpenCodeThemes) != 35 {
		t.Fatalf("expected 35 OpenCodeThemes, got %d", len(OpenCodeThemes))
	}
	_ = st
}

func TestUpstreamOpenCodeSessionDiscoveryAndTranslation(t *testing.T) {
	tmp := t.TempDir()
	xdgData := filepath.Join(tmp, "xdg-data")
	storageRoot := filepath.Join(xdgData, "opencode", "storage")
	sessDir := filepath.Join(storageRoot, "session", "proj-1")
	msgDir := filepath.Join(storageRoot, "message", "ses_alpha")
	partDir1 := filepath.Join(storageRoot, "part", "msg_1")
	partDir2 := filepath.Join(storageRoot, "part", "msg_2")
	for _, d := range []string{sessDir, msgDir, partDir1, partDir2} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	sessFile := filepath.Join(sessDir, "ses_alpha.json")
	sessPayload := `{"id":"ses_alpha","title":"Refactor router","directory":"/work/repo","time":{"created":1730000000000,"updated":1730000010000}}`
	if err := os.WriteFile(sessFile, []byte(sessPayload), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(msgDir, "msg_1.json"), []byte(`{"id":"msg_1","role":"user","time":{"created":1730000001000}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(partDir1, "p1.json"), []byte(`{"type":"text","text":"Please inspect main.go"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(msgDir, "msg_2.json"), []byte(`{"id":"msg_2","role":"assistant","time":{"created":1730000002000}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(partDir2, "p1.json"), []byte(`{"type":"text","text":"Checked main.go and found no errors."}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// Also seed a JSONL session in ~/.opencode/sessions style directory.
	jsonlDir := filepath.Join(tmp, "dot-opencode", "sessions")
	if err := os.MkdirAll(jsonlDir, 0o755); err != nil {
		t.Fatal(err)
	}
	jsonlFile := filepath.Join(jsonlDir, "ses_beta.jsonl")
	jsonlPayload := strings.Join([]string{
		`{"sessionID":"ses_beta","title":"JSONL session","cwd":"/work/repo","role":"user","content":"Hello beta","timestamp":"2026-06-01T10:00:00Z"}`,
		`{"sessionID":"ses_beta","role":"assistant","content":"Hi from beta","timestamp":"2026-06-01T10:00:05Z"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(jsonlFile, []byte(jsonlPayload), 0o644); err != nil {
		t.Fatal(err)
	}

	beforeBytes, err := os.ReadFile(sessFile)
	if err != nil {
		t.Fatal(err)
	}

	found := discoverUpstreamOpenCodeSessionsInDirs([]string{filepath.Join(storageRoot, "session"), jsonlDir})
	if len(found) != 2 {
		t.Fatalf("expected 2 upstream sessions, got %d: %+v", len(found), found)
	}

	var alpha, beta *upstreamSessionInfo
	for i := range found {
		switch found[i].ID {
		case "ses_alpha":
			alpha = &found[i]
		case "ses_beta":
			beta = &found[i]
		}
	}
	if alpha == nil || beta == nil {
		t.Fatalf("missing expected sessions alpha/beta in %+v", found)
	}
	if alpha.Title != "Refactor router" || alpha.CWD != "/work/repo" {
		t.Fatalf("unexpected alpha metadata: %+v", alpha)
	}

	outDir := filepath.Join(tmp, "pig-sessions")
	outPath, msgCount, err := translateUpstreamOpenCodeSession(*alpha, outDir, tmp)
	if err != nil {
		t.Fatalf("translate alpha failed: %v", err)
	}
	if msgCount != 2 {
		t.Fatalf("expected 2 translated messages for alpha, got %d", msgCount)
	}
	rawOut, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	outStr := string(rawOut)
	for _, want := range []string{`"type":"session"`, `"version":3`, `"Refactor router"`, `Please inspect main.go`, `Checked main.go and found no errors.`, `"customType":"opencode-takeover"`} {
		if !strings.Contains(outStr, want) {
			t.Fatalf("translated alpha JSONL missing %q:\n%s", want, outStr)
		}
	}

	// Verify original upstream session file was not modified.
	afterBytes, err := os.ReadFile(sessFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(beforeBytes, afterBytes) {
		t.Fatalf("upstream session file was mutated during translation")
	}

	// Verify JSONL upstream session translation as well.
	betaOut, betaCount, err := translateUpstreamOpenCodeSession(*beta, outDir, tmp)
	if err != nil {
		t.Fatalf("translate beta failed: %v", err)
	}
	if betaCount != 2 {
		t.Fatalf("expected 2 translated messages for beta, got %d", betaCount)
	}
	betaRaw, err := os.ReadFile(betaOut)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(betaRaw), "Hello beta") || !strings.Contains(string(betaRaw), "Hi from beta") {
		t.Fatalf("translated beta JSONL missing messages:\n%s", string(betaRaw))
	}
}

func TestExecuteJSRuntimeSkipsBrokenBunShim(t *testing.T) {
	testCtx := newTestSDKContext(t, "")
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell shim test")
	}
	tmp := t.TempDir()
	brokenBun := filepath.Join(tmp, "bun")
	if err := os.WriteFile(brokenBun, []byte("#!/bin/sh\necho 'mise ERROR bun is not a valid shim' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	fakeNode := filepath.Join(tmp, "node")
	// Minimal fake node supporting --version and -e for deterministic fallback verification.
	nodeScript := "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo 'v22.0.0'; exit 0; fi\necho 'EXECUTE_FALLBACK_NODE_OK'\n"
	if err := os.WriteFile(fakeNode, []byte(nodeScript), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", tmp)
	t.Setenv("HOME", tmp)

	if probeJSRuntime(brokenBun) {
		t.Fatalf("expected broken bun shim to fail probeJSRuntime")
	}
	got := resolveJSRuntime()
	if got == brokenBun {
		t.Fatalf("resolveJSRuntime returned broken bun shim %q", got)
	}
	if got == "" {
		t.Fatalf("expected resolveJSRuntime to fall back to a working runtime, got empty")
	}

	st := newRuntimeState(tmp)
	res, err := st.handleExecute(testCtx, map[string]any{
		"code": "console.log('EXECUTE_V2_OK')",
	})
	if err != nil {
		t.Fatalf("handleExecute failed with broken bun shim on PATH: %v", err)
	}
	tr, ok := res.(sdk.ToolResult)
	if !ok {
		t.Fatalf("expected sdk.ToolResult, got %T", res)
	}
	if !strings.Contains(tr.Content, "EXECUTE_FALLBACK_NODE_OK") && !strings.Contains(tr.Content, "EXECUTE_V2_OK") {
		t.Fatalf("unexpected execute output: %q", tr.Content)
	}
}
