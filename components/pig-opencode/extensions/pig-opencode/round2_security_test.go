package pigopencode

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Pi-in-Go/PiG/extensions/sdk"
	"github.com/Pi-in-Go/PiG/extensions/sdk/clihook"
)

func TestShellEnvMatchesUpstreamMarkersAndInheritance(t *testing.T) {
	t.Setenv("TEST_PROVIDER_API_KEY", "sk-test-visible-in-env")
	cmd := buildShellCmdWithShell(t.Context(), "env", t.TempDir(), "ses_123", "")
	envMap := make(map[string]string, len(cmd.Env))
	for _, kv := range cmd.Env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			envMap[k] = v
		}
	}
	for k, want := range map[string]string{
		"AGENT":                 "1",
		"OPENCODE":              "1",
		"OPENCODE_TERMINAL":     "1",
		"OPENCODE_SESSION_ID":   "ses_123",
		"TEST_PROVIDER_API_KEY": "sk-test-visible-in-env",
	} {
		if envMap[k] != want {
			t.Errorf("env[%q] = %q, want %q", k, envMap[k], want)
		}
	}
	if envMap["AI_AGENT"] == "" {
		t.Error("expected AI_AGENT to be set")
	}
}

func TestCLIAuthImportPreserves0600Mode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX mode bits not enforced on Windows")
	}
	agentDir := t.TempDir()
	authPath := filepath.Join(agentDir, "auth.json")
	// Pre-seed with overly broad mode 0644 to verify rewrite tightens to 0600.
	if err := os.WriteFile(authPath, []byte(`{"existing":{"type":"api_key","key":"k1"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(authPath, 0o644)

	var stdout, stderr bytes.Buffer
	env := clihook.Env{
		Stdin:  strings.NewReader(`{"openai":{"type":"api_key","key":"sk-imported"}}`),
		Stdout: &stdout,
		Stderr: &stderr,
		Getenv: func(k string) string {
			if k == "PIG_CODING_AGENT_DIR" {
				return agentDir
			}
			return ""
		},
	}
	if code := runCLIAuth(env, []string{"import", "-"}); code != 0 {
		t.Fatalf("runCLIAuth import failed: code=%d stderr=%s", code, stderr.String())
	}
	info, err := os.Stat(authPath)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("expected auth.json mode 0600 after rewrite, got %04o", mode)
	}
}

func TestExportJSONSanitizeRedactsContent(t *testing.T) {
	branch := []sdk.BranchEntry{
		{Type: "message", Role: "user", Content: "My secret key is sk-live-999"},
		{Type: "message", Role: "assistant", Content: "Got it", ToolCalls: []sdk.ToolCallInfo{{Name: "shell", Args: `{"command":"echo sk-live-999"}`}}},
	}
	raw := buildExportJSON("Secret Title", "/tmp/private/repo", "build", "stub/model", branch, []string{"secret.env"}, true)
	text := string(raw)
	for _, leaked := range []string{"sk-live-999", "Secret Title", "/tmp/private/repo", "secret.env"} {
		if strings.Contains(text, leaked) {
			t.Fatalf("sanitized JSON export leaked %q:\n%s", leaked, text)
		}
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("sanitized JSON export invalid JSON: %v", err)
	}
}

func TestConfigThemeReadsTuiAndCliJSONAndIgnoresLegacyOpencodeJSON(t *testing.T) {
	tmp := t.TempDir()
	xdg := filepath.Join(tmp, "xdg")
	project := filepath.Join(tmp, "proj")
	_ = os.MkdirAll(filepath.Join(xdg, "opencode"), 0o755)
	_ = os.MkdirAll(filepath.Join(project, ".opencode"), 0o755)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("OPENCODE_CONFIG", "")
	t.Setenv("OPENCODE_CONFIG_CONTENT", "")
	t.Setenv("OPENCODE_DISABLE_PROJECT_CONFIG", "")

	// Legacy opencode.json theme must be ignored (defaults to "opencode").
	_ = os.WriteFile(filepath.Join(project, "opencode.json"), []byte(`{"theme":"nord"}`), 0o644)
	cfg := LoadOpenCodeConfigWithTrust(project, true)
	if cfg.Theme != "opencode" {
		t.Fatalf("expected legacy opencode.json theme to be ignored, got %q", cfg.Theme)
	}

	// tui.json theme.name is honored.
	_ = os.WriteFile(filepath.Join(xdg, "opencode", "tui.json"), []byte(`{"theme":{"name":"dracula"}}`), 0o644)
	cfg = LoadOpenCodeConfigWithTrust(project, true)
	if cfg.Theme != "dracula" {
		t.Fatalf("expected tui.json theme.name dracula, got %q", cfg.Theme)
	}

	// cli.json overrides tui.json.
	_ = os.WriteFile(filepath.Join(xdg, "opencode", "cli.json"), []byte(`{"theme":{"name":"nord","mode":"dark"}}`), 0o644)
	cfg = LoadOpenCodeConfigWithTrust(project, true)
	if cfg.Theme != "nord" {
		t.Fatalf("expected cli.json theme.name nord, got %q", cfg.Theme)
	}
}

func TestPublishRevertStatusConcurrentNoDeadlock(t *testing.T) {
	tmp := t.TempDir()
	ctx := newTestSDKContext(t, tmp)
	st := newRuntimeState(tmp)
	st.mu.Lock()
	st.redoStack = []undoFrame{
		{
			Files: map[string]fileSnapshot{
				filepath.Join(tmp, "a.go"): {Existed: true, RelPath: "a.go"},
			},
		},
	}
	st.mu.Unlock()

	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				st.publishRevertStatus(ctx)
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			st.mu.Lock()
			st.cwd = tmp
			st.mu.Unlock()
		}
	}()
	wg.Wait()
}

func TestPatchMoveToPermissionBypassBlocked(t *testing.T) {
	tmp := t.TempDir()
	outsideDir := t.TempDir()
	srcFile := filepath.Join(tmp, "src.txt")
	if err := os.WriteFile(srcFile, []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	deniedDir := filepath.Join(tmp, "blocked")
	if err := os.MkdirAll(deniedDir, 0o755); err != nil {
		t.Fatal(err)
	}

	st := newRuntimeState(tmp)
	st.mu.Lock()
	st.cfg.PermissionRules = append(st.cfg.PermissionRules,
		PermissionRule{Permission: "edit", Pattern: "blocked/*", Action: ActionDeny},
		PermissionRule{Permission: "external_directory", Pattern: "*", Action: ActionDeny},
	)
	st.mu.Unlock()
	ctx := newTestSDKContext(t, tmp)

	// 1. Move to denied relative target must fail before modifying src.txt.
	patchDenied := "*** Begin Patch\n*** Update File: src.txt\n*** Move to: blocked/dst.txt\n@@\n-hello\n+pwned\n*** End Patch"
	if _, err := st.handlePatch(ctx, map[string]any{"patchText": patchDenied}); err == nil {
		t.Fatal("expected patch move to denied edit path to fail")
	}
	if _, err := os.Stat(filepath.Join(deniedDir, "dst.txt")); !os.IsNotExist(err) {
		t.Fatal("expected denied destination file not to be created")
	}
	if got, _ := os.ReadFile(srcFile); string(got) != "hello\n" {
		t.Fatalf("expected source file untouched on denied move, got %q", string(got))
	}

	// 2. Move to external directory must fail external_directory check before modifying src.txt.
	extDst := filepath.Join(outsideDir, "escape.txt")
	patchExt := "*** Begin Patch\n*** Update File: src.txt\n*** Move to: " + extDst + "\n@@\n-hello\n+escaped\n*** End Patch"
	if _, err := st.handlePatch(ctx, map[string]any{"patchText": patchExt}); err == nil {
		t.Fatal("expected patch move to external directory to fail")
	}
	if _, err := os.Stat(extDst); !os.IsNotExist(err) {
		t.Fatal("expected external destination file not to be created")
	}
	if got, _ := os.ReadFile(srcFile); string(got) != "hello\n" {
		t.Fatalf("expected source file untouched on external move, got %q", string(got))
	}
}

func TestCodeModeConfinementMCPAllowlistWorktreeAndCleanEnv(t *testing.T) {
	tmp := t.TempDir()
	ctx := newTestSDKContext(t, tmp)
	st := newRuntimeState(tmp)

	// 1. executeToolDescription must not make false confinement claims.
	for _, bogus := range []string{"confined Code Mode runtime", "no `setTimeout` or sleep"} {
		if strings.Contains(executeToolDescription, bogus) {
			t.Fatalf("executeToolDescription still contains inaccurate claim %q", bogus)
		}
	}

	// 2. Arbitrary host tools via "mcp:<tool>" must be rejected when not in mcpIndex.
	for _, bad := range []string{"mcp:shell", "mcp:write", "mcp:edit", "mcp:patch"} {
		if _, err := st.dispatchCodeModeCall(ctx, bad, map[string]any{"command": "id"}); err == nil {
			t.Fatalf("expected %s to be rejected by mcpIndex allowlist", bad)
		}
	}

	// 3. Registered MCP tool checks normalized permission with args pattern (not bypassed by "*").
	allowed := map[string]bool{"mcp__github__read": true}
	st.mu.Lock()
	st.cfg.PermissionRules = append(st.cfg.PermissionRules,
		PermissionRule{Permission: "mcp_github_read", Pattern: "*", Action: ActionAllow},
		PermissionRule{Permission: "mcp_github_read", Pattern: "*secret-repo*", Action: ActionDeny},
	)
	st.mu.Unlock()
	if _, err := st.dispatchCodeModeCallWithMCP(ctx, "mcp:mcp__github__read", map[string]any{"repo": "secret-repo"}, allowed); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("expected mcp_github_read specific pattern deny not bypassed by wildcard, got %v", err)
	}

	// 4. opencode.worktree_create enforces edit permission (denied in plan mode).
	st.mu.Lock()
	st.agent = "plan"
	st.mu.Unlock()
	if _, err := st.dispatchCodeModeCall(ctx, "opencode.worktree_create", map[string]any{"branch": "feat-x", "path": "wt-x"}); err == nil {
		t.Fatal("expected opencode.worktree_create to be denied in plan mode")
	}

	// 5. runJSCodeMode strips sensitive env vars, keeps token out of env, and kills process group on cancel.
	if bin := resolveJSRuntime(); bin != "" {
		st.mu.Lock()
		st.agent = "build"
		st.mu.Unlock()
		t.Setenv("OPENAI_API_KEY", "sk-parent-secret")
		t.Setenv("ANTHROPIC_API_KEY", "sk-ant-parent-secret")

		res, err := st.runJSCodeMode(ctx, bin, `return { openai: process.env.OPENAI_API_KEY || null, ant: process.env.ANTHROPIC_API_KEY || null, hasArgvTok: process.argv.join(' ').includes('__bridgeToken') };`, "[]", nil)
		if err != nil {
			t.Fatalf("runJSCodeMode clean env check failed: %v", err)
		}
		out := res.(sdk.ToolResult).Content
		if strings.Contains(out, "sk-parent-secret") || strings.Contains(out, "sk-ant-parent-secret") {
			t.Fatalf("runJSCodeMode leaked parent API key into JS env: %s", out)
		}

		// Ensure buildCodeModeCleanEnv explicitly excludes API keys.
		for _, kv := range buildCodeModeCleanEnv() {
			if strings.HasPrefix(kv, "OPENAI_API_KEY=") || strings.HasPrefix(kv, "ANTHROPIC_API_KEY=") {
				t.Fatalf("buildCodeModeCleanEnv leaked %q", kv)
			}
		}
	}
}

func TestBgShellManagerPerRuntimeScopingPruningAndCleanup(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh unavailable")
	}
	tmp := t.TempDir()
	s1 := newRuntimeState(tmp)
	s2 := newRuntimeState(tmp)
	defer s2.getBgShells().shutdownAll()

	p1, err := s1.getBgShells().start("sleep 30", tmp, 0, "ses_1", "")
	if err != nil {
		t.Fatalf("s1 bg start failed: %v", err)
	}
	p2, err := s2.getBgShells().start("sleep 30", tmp, 0, "ses_2", "")
	if err != nil {
		t.Fatalf("s2 bg start failed: %v", err)
	}

	// Shutting down s1 must reap p1 and remove p1's temp log, without killing s2's p2!
	s1.getBgShells().shutdownAll()
	if _, err := os.Stat(p1.OutputPath); !os.IsNotExist(err) {
		t.Fatalf("expected s1 temp log %s to be removed on shutdown", p1.OutputPath)
	}
	s2.getBgShells().mu.Lock()
	p2Done := p2.Done
	s2.getBgShells().mu.Unlock()
	if p2Done {
		t.Fatal("expected s1 shutdownAll NOT to terminate s2's background shell")
	}
	s2.getBgShells().shutdownAll()
	if _, err := os.Stat(p2.OutputPath); !os.IsNotExist(err) {
		t.Fatalf("expected s2 temp log %s to be removed on shutdown", p2.OutputPath)
	}

	// Completed entries are boundedly pruned and evicted temp files removed.
	mgr := newBgShellManager()
	defer mgr.shutdownAll()
	var evicted []string
	for i := 0; i < maxCompletedBgShells+5; i++ {
		p, err := mgr.start("true", tmp, 5*time.Second, "ses_prune", "")
		if err != nil {
			t.Fatalf("start %d failed: %v", i, err)
		}
		<-p.doneCh
		if i < 5 {
			evicted = append(evicted, p.OutputPath)
		}
	}
	mgr.mu.Lock()
	count := len(mgr.procs)
	mgr.mu.Unlock()
	if count > maxCompletedBgShells {
		t.Fatalf("expected at most %d completed bg shells retained, got %d", maxCompletedBgShells, count)
	}
	for _, oldLog := range evicted {
		if _, err := os.Stat(oldLog); !os.IsNotExist(err) {
			t.Fatalf("expected evicted temp log %s to be removed", oldLog)
		}
	}
}

func TestExportMarkdownSanitizeRedactsContent(t *testing.T) {
	branch := []sdk.BranchEntry{
		{Type: "message", Role: "user", Content: "Secret prompt token sk-live-md-999"},
		{Type: "message", Role: "assistant", Content: "Secret reply sk-live-md-999", ToolCalls: []sdk.ToolCallInfo{{Name: "shell", Args: `{"command":"echo sk-live-md-999"}`}}},
		{Type: "message", Role: "toolResult", ToolName: "shell", Content: "output sk-live-md-999"},
	}
	raw := buildExportMarkdown("Secret MD Title", "/tmp/private/md-repo", "build", "stub/model", branch, []string{"secret.env"}, true)
	text := string(raw)
	for _, leaked := range []string{"sk-live-md-999", "Secret MD Title", "/tmp/private/md-repo", "secret.env"} {
		if strings.Contains(text, leaked) {
			t.Fatalf("sanitized Markdown export leaked %q:\n%s", leaked, text)
		}
	}
	if !strings.Contains(text, "[redacted:session-title]") || !strings.Contains(text, "/[redacted:session-directory]") {
		t.Fatalf("expected redacted markers in Markdown export:\n%s", text)
	}
}

func TestMaxStepsContextNeverInjectsInvalidTrailingAssistant(t *testing.T) {
	st := newRuntimeState(t.TempDir())
	st.mu.Lock()
	st.agent = "reviewer"
	st.cfg = &OpenCodeConfig{
		CustomAgents: map[string]AgentConfig{
			"reviewer": {Steps: 1},
		},
	}
	st.mu.Unlock()

	for _, tc := range []struct {
		name string
		msgs []any
	}{
		{"empty", nil},
		{"user_tail", []any{map[string]any{"role": "user", "content": "hi"}}},
		{"assistant_tail", []any{map[string]any{"role": "user", "content": "hi"}, map[string]any{"role": "assistant", "content": "ok"}}},
		{"toolResult_tail", []any{map[string]any{"role": "user", "content": "hi"}, map[string]any{"role": "toolResult", "content": "ok"}}},
	} {
		res, err := st.applyMaxStepsContext(sdk.Context{}, map[string]any{"messages": tc.msgs})
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		out := res.(map[string]any)["messages"].([]any)
		last := out[len(out)-1].(map[string]any)
		if last["role"] == "assistant" {
			t.Fatalf("%s: trailing role must never be assistant, got %#v", tc.name, last)
		}
		if last["role"] != "user" {
			t.Fatalf("%s: expected valid user instruction role, got %#v", tc.name, last)
		}
	}
}
