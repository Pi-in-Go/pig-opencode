package pigopencode

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestV270GraduatedFlagsToolsetAndAgentDefaults(t *testing.T) {
	cfg := &OpenCodeConfig{Experimental: map[string]any{
		"subagent_join":          false,
		"codemode_shell_timeout": false,
		"opencode_api":           false,
		"compaction_jobs":        false,
		"litellm_gateways":       false,
		"no_project":             true,
		"home_memory":            true,
	}}
	flags := ResolveFeatureFlags(cfg)
	for _, name := range []string{"subagent_join", "codemode_shell_timeout", "opencode_api", "compaction_jobs", "litellm_gateways"} {
		if !flags[name] {
			t.Fatalf("expected graduated flag %s always on, got %+v", name, flags)
		}
	}
	if _, present := flags["no_project"]; present || flags["no_project"] {
		t.Fatalf("expected removed no_project flag ignored, got %+v", flags)
	}
	if !flags["home_memory"] {
		t.Fatalf("expected non-graduated experimental flag preserved, got %+v", flags)
	}
	t.Setenv("OPENCODE_FLAGS", "-compaction_jobs -opencode_api")
	flags = ResolveFeatureFlags(cfg)
	if !flags["compaction_jobs"] || !flags["opencode_api"] {
		t.Fatalf("expected graduated flags unaffected by OPENCODE_FLAGS opt-out, got %+v", flags)
	}

	tools := activeToolListForModel("claude-sonnet-4-5", &OpenCodeConfig{})
	for _, name := range tools {
		if name == "webfetch" {
			t.Fatalf("standalone webfetch tool must be removed; got %v", tools)
		}
	}
	if defaultSubagentDepth != 2 {
		t.Fatalf("defaultSubagentDepth = %d, want 2", defaultSubagentDepth)
	}
	if BuiltinAgents()["general"].Rules == nil {
		t.Fatal("missing general agent")
	}
	explorePE := NewPermissionEngine("explore", &OpenCodeConfig{})
	if got := explorePE.Evaluate("execute", "*"); got != ActionAllow {
		t.Fatalf("explore execute = %s, want allow", got)
	}
	planPE := NewPermissionEngine("plan", &OpenCodeConfig{})
	if got := planPE.Evaluate("opencode_api", "GET /api/session"); got != ActionDeny {
		t.Fatalf("plan opencode_api = %s, want deny", got)
	}
	generalPE := NewPermissionEngine("general", &OpenCodeConfig{})
	if got := generalPE.Evaluate("subagent", "explore"); got != ActionAllow {
		t.Fatalf("general subagent = %s, want allow", got)
	}
}

func TestV270OpenCodeAPIValidationAndPermissionGating(t *testing.T) {
	for raw, want := range map[string]string{
		"opencode:///api/session":                         "/api/session",
		"opencode:///api/session/ses_1?location[dir]=foo": "/api/session/ses_1?location[dir]=foo",
	} {
		got, err := codeModeOpenCodeAPIPath(raw)
		if err != nil || got != want {
			t.Fatalf("codeModeOpenCodeAPIPath(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{
		"opencode://host/api/session",
		"opencode:///api/session/",
		"opencode:///api//session",
		"opencode:///api/session;x",
		"opencode:///other/x",
		"opencode:///api/../session",
		"opencode:///api/session%61",
	} {
		if _, err := codeModeOpenCodeAPIPath(raw); err == nil {
			t.Fatalf("expected %q rejected", raw)
		}
	}

	for _, tc := range []struct {
		method, path, want string
	}{
		{"GET", "/api/session", "GET /api/session"},
		{"POST", "/api/session", "POST /api/session"},
		{"GET", "/api/session/ses_1", "GET /api/session/*"},
		{"POST", "/api/session/ses_1/prompt", "POST /api/session/*/prompt"},
		{"GET", "/api/session/ses_1/message/abc", "GET /api/session/*/message*"},
		{"GET", "/api/model/gpt", "GET /api/model*"},
		{"HEAD", "/api/session", ""},
		{"GET", "/api/not-exposed", ""},
	} {
		if got := codeModeOpenCodeAPIMatchedPattern(tc.method, tc.path); got != tc.want {
			t.Fatalf("matchedPattern(%s %s) = %q, want %q", tc.method, tc.path, got, tc.want)
		}
	}

	tmp := t.TempDir()
	testCtx := newTestSDKContext(t, tmp)

	st := newRuntimeState(tmp)
	st.mu.Lock()
	st.agent = "plan"
	st.mu.Unlock()
	_, err := st.codeModeFetch(testCtx, map[string]any{"url": "opencode:///api/session"})
	if err == nil || !strings.Contains(err.Error(), "opencode_api") {
		t.Fatalf("expected plan opencode_api denial, got %v", err)
	}

	st.mu.Lock()
	st.agent = "build"
	st.mu.Unlock()
	if _, err := st.codeModeFetch(testCtx, map[string]any{"url": "opencode:///api/not-exposed"}); err == nil || !strings.Contains(err.Error(), "does not expose") {
		t.Fatalf("expected disallowed route error, got %v", err)
	}
	if _, err := st.codeModeFetch(testCtx, map[string]any{"url": "opencode:///api/session", "method": "TRACE"}); err == nil || !strings.Contains(err.Error(), "Unsupported HTTP method") {
		t.Fatalf("expected unsupported method error, got %v", err)
	}
	if _, err := st.codeModeFetch(testCtx, map[string]any{"url": "opencode:///api/session"}); err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("expected unavailable after permission gate, got %v", err)
	}
	if _, err := st.codeModeFetch(testCtx, map[string]any{"url": "opencode:///api/session?auth_token=x"}); err == nil || !strings.Contains(err.Error(), "auth_token") {
		t.Fatalf("expected auth_token rejection, got %v", err)
	}
	if _, err := st.codeModeFetch(testCtx, map[string]any{
		"url":    "opencode:///api/session",
		"method": "POST",
		"body":   fmt.Sprintf(`{"location":{"directory":%q}}`, t.TempDir()),
	}); err == nil || !strings.Contains(err.Error(), "external_directory") {
		t.Fatalf("expected external_directory check for body directory, got %v", err)
	}
	if got := computeSavePatternsForShell("opencode_api", "GET /api/session/*", "sh"); len(got) != 1 || got[0] != "GET /api/session/*" {
		t.Fatalf("opencode_api save patterns = %v", got)
	}
}

func TestV270UndoKeepFiles(t *testing.T) {
	tmp := t.TempDir()
	path := filepath.Join(tmp, "note.txt")
	if err := os.WriteFile(path, []byte("before\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap, err := captureWorkspaceFileSnapshot(tmp, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("after\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testCtx := newTestSDKContext(t, tmp)
	st := newRuntimeState(tmp)
	st.undoStack = []undoFrame{{Files: map[string]fileSnapshot{path: snap}}}
	if err := st.cmdUndoWithOptions(testCtx, true); err != nil {
		t.Fatalf("cmdUndoWithOptions keepFiles failed: %v", err)
	}
	data, _ := os.ReadFile(path)
	if string(data) != "after\n" {
		t.Fatalf("Revert (keep files) touched file: %q", string(data))
	}
	if len(st.undoStack) != 0 || len(st.redoStack) != 1 || len(st.redoStack[0].Files) != 0 {
		t.Fatalf("unexpected undo/redo stacks after keep-files undo: undo=%d redo=%d", len(st.undoStack), len(st.redoStack))
	}

	st2 := newRuntimeState(tmp)
	st2.undoStack = []undoFrame{{Files: map[string]fileSnapshot{path: snap}}}
	if err := st2.cmdUndo(testCtx); err != nil {
		t.Fatalf("cmdUndo failed: %v", err)
	}
	data, _ = os.ReadFile(path)
	if string(data) != "before\n" {
		t.Fatalf("normal undo did not restore file: %q", string(data))
	}
}

func TestV270MiddleTruncationOfToolOutput(t *testing.T) {
	var lines []string
	for i := 1; i <= 100; i++ {
		lines = append(lines, fmt.Sprintf("line-%03d", i))
	}
	raw := strings.Join(lines, "\n") + "\n"
	out, truncated := middleTruncateToolOutput(raw, 1<<20, 10, "/tmp/full.log")
	if !truncated {
		t.Fatal("expected long output truncated")
	}
	for _, want := range []string{"line-001", "line-100", "[lines 6-95 of 100 cut (", "; full output saved to /tmp/full.log]"} {
		if !strings.Contains(out, want) {
			t.Fatalf("middle truncation missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "line-050") {
		t.Fatalf("middle truncation kept cut line:\n%s", out)
	}

	out2, truncated2, saved := capShellOutput(raw, 1<<20, 10, "/tmp/shell.log")
	if !truncated2 || saved != "/tmp/shell.log" || !strings.Contains(out2, "full output saved to /tmp/shell.log") {
		t.Fatalf("capShellOutput middle truncation mismatch: truncated=%v saved=%q out=%q", truncated2, saved, out2)
	}
}
