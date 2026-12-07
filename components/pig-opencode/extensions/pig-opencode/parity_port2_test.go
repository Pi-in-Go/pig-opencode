package pigopencode

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MichaelKinsy/PiG/extensions/sdk"
)

func TestConfigV2ModelsAgentsCompactionLSPMCPProviders(t *testing.T) {
	dir := t.TempDir()
	// Remote instruction and remote skill HTTP server.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/instructions.md":
			_, _ = w.Write([]byte("Always prefer concise Go code."))
		case "/skills.json":
			_, _ = w.Write([]byte(`{"skills":[{"name":"remote-go","description":"Go remote skill","content":"Use go test -count=1."}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Create local relative instruction for globUp test.
	if err := os.WriteFile(filepath.Join(dir, "RULES.md"), []byte("Project root rule."), 0o644); err != nil {
		t.Fatal(err)
	}
	subDir := filepath.Join(dir, "pkg", "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Create compat .claude/skills and .agents/skills.
	claudeSkillDir := filepath.Join(dir, ".claude", "skills", "claude-only")
	if err := os.MkdirAll(claudeSkillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(claudeSkillDir, "SKILL.md"), []byte("---\nname: claude-only\ndescription: Claude compat\n---\nBody"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Write comprehensive v2 opencode.jsonc
	cfgJSON := `{
		// Model object form
		"model": {"providerID": "anthropic", "model": "claude-sonnet-4-6", "variant": "high"},
		"claude": false,
		"instructions": ["RULES.md", "` + srv.URL + `/instructions.md"],
		"skills": ["` + srv.URL + `/skills.json"],
		"compaction": {
			"background": false,
			"keep": {"tokens": 4096},
			"buffer": "20%"
		},
		"formatter": false,
		"websearch": false,
		"worktree": {"directory": "../wt-root"},
		"lsp": {
			"gopls": {
				"command": ["gopls", "serve"],
				"extensions": [".go"],
				"disabled": false,
				"env": {"GOFLAGS": "-p=2"},
				"initialization": {"staticcheck": true}
			}
		},
		"mcp": {
			"timeout": {"startup": 15000, "catalog": 20000, "execution": 60000},
			"servers": {
				"local-srv": {
					"type": "local",
					"command": ["echo", "hi"],
					"cwd": "pkg",
					"codemode": false,
					"timeout": {"startup": 5000, "catalog": 10000, "execution": 30000},
					"protocol": "2026-07-28",
					"pool": true
				},
				"disabled-srv": {
					"type": "remote",
					"url": "https://disabled.example.com/mcp",
					"disabled": true
				},
				"remote-srv": {
					"type": "remote",
					"url": "https://api.example.com/mcp",
					"oauth": {
						"client_id": "cid",
						"scope": "read",
						"auth_server_metadata_url": "https://auth.example.com/.well-known/oauth-authorization-server"
					}
				}
			}
		},
		"agents": {
			"custom": {
				"model": {"providerID": "openai", "model": "gpt-6.1", "variant": "medium"},
				"system": "You are Custom.",
				"color": "#112233",
				"steps": 12,
				"request": {"headers": {"X-Agent": "custom"}, "body": {"seed": 42}}
			},
			"badcolor": {
				"color": "not-a-hex"
			},
			"plan": {
				"disabled": true
			}
		},
		"commands": {
			"audit": {
				"template": "Audit $ARGUMENTS",
				"model": {"providerID": "anthropic", "model": "claude-opus-4-6", "variant": "high"},
				"subagent": true
			}
		},
		"providers": {
			"myprov": {
				"canonical": "openai",
				"env": ["MY_TEST_API_KEY"],
				"package": "@ai-sdk/openai",
				"headers": {"X-Top": "1"},
				"body": {"extra": true},
				"settings": {"timeout": 30000},
				"compatibility": {"reasoningField": "reasoning_content", "streamUsage": true},
				"models": {
					"fast": {
						"modelID": "fast-v2",
						"type": "chat",
						"family": "gpt",
						"releaseDate": "2026-01-01",
						"package": "@ai-sdk/openai",
						"capabilities": {"reasoning": true, "tools": true},
						"variants": [{"id": "high", "body": {"effort": "high"}}],
						"cost": {"input": 1.5, "output": 6.0, "cache": {"read": 0.2, "write": 0.5}},
						"limit": {"context": 200000, "input": 180000, "output": 16384}
					},
					"hidden-m": {
						"disabled": true
					}
				}
			}
		},
		"experimental": {
			"all_flags": true,
			"part_rows": false,
			"policies": [
				{"action": "integration.connect", "resource": "blocked-int", "effect": "deny"}
			]
		}
	}`
	if err := os.WriteFile(filepath.Join(dir, "opencode.jsonc"), []byte(cfgJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("OPENCODE_FLAGS", "-sqlite_fts,media_blob")
	t.Setenv("OPENCODE_REPO_CLONE_GITHUB_BASE_URL", "https://git.internal.example")

	trustTempProject(t, dir)
	cfg := LoadOpenCodeConfig(subDir)
	if cfg.Model != "anthropic/claude-sonnet-4-6#high" || cfg.ModelSel.ProviderID != "anthropic" || cfg.ModelSel.Model != "claude-sonnet-4-6" || cfg.ModelSel.Variant != "high" {
		t.Fatalf("unexpected model selection: %q %+v", cfg.Model, cfg.ModelSel)
	}
	if cfg.Compaction.BackgroundEnabled() {
		t.Fatalf("expected compaction.background=false")
	}
	if cfg.Compaction.Keep.Tokens == nil || *cfg.Compaction.Keep.Tokens != 4096 {
		t.Fatalf("expected compaction.keep.tokens=4096, got %+v", cfg.Compaction.Keep)
	}
	if cfg.Compaction.Buffer == nil || cfg.Compaction.Buffer.Percent == nil || *cfg.Compaction.Buffer.Percent != 20 {
		t.Fatalf("expected compaction.buffer=20%%, got %+v", cfg.Compaction.Buffer)
	}
	if !cfg.FormatterDisabled {
		t.Fatalf("expected formatter=false to set FormatterDisabled")
	}
	if !cfg.Websearch.Disabled {
		t.Fatalf("expected websearch=false to set Websearch.Disabled")
	}
	if cfg.Worktree.Directory != "../wt-root" {
		t.Fatalf("expected worktree.directory=../wt-root, got %q", cfg.Worktree.Directory)
	}
	gopls, ok := cfg.LSPServers["gopls"]
	if !ok || len(gopls.Command) != 2 || gopls.Env["GOFLAGS"] != "-p=2" || gopls.Initialization["staticcheck"] != true {
		t.Fatalf("unexpected lsp.gopls: %+v", gopls)
	}
	if cfg.MCPTimeouts.Startup != 15000 || cfg.MCPTimeouts.Catalog != 20000 || cfg.MCPTimeouts.Execution != 60000 {
		t.Fatalf("unexpected global mcp timeouts: %+v", cfg.MCPTimeouts)
	}
	ls := cfg.MCP["local-srv"]
	if ls.Cwd != "pkg" || ls.Protocol != "2026-07-28" || !ls.Pool || ls.CodeMode == nil || *ls.CodeMode {
		t.Fatalf("unexpected local-srv mcp config: %+v", ls)
	}
	rs := cfg.MCP["remote-srv"]
	if rs.OAuth == nil || rs.OAuth.ClientID != "cid" || rs.OAuth.AuthServerMetadataURL == "" {
		t.Fatalf("unexpected remote-srv oauth: %+v", rs.OAuth)
	}
	if !cfg.DisabledAgents["plan"] {
		t.Fatalf("expected plan agent disabled")
	}
	customAg := cfg.CustomAgents["custom"]
	if customAg.System != "You are Custom." || customAg.Color != "#112233" || customAg.Steps != 12 || customAg.Request == nil || customAg.Request.Headers["X-Agent"] != "custom" {
		t.Fatalf("unexpected custom agent: %+v", customAg)
	}
	if cfg.CustomAgents["badcolor"].Color != "" {
		t.Fatalf("expected invalid hex color to be silently dropped, got %q", cfg.CustomAgents["badcolor"].Color)
	}
	auditCmd := cfg.CustomCommands["audit"]
	if !auditCmd.Subagent || auditCmd.Model != "anthropic/claude-opus-4-6#high" {
		t.Fatalf("unexpected audit command: %+v", auditCmd)
	}
	prov := cfg.Providers["myprov"]
	if prov == nil || prov.Canonical != "openai" || prov.Package != "@ai-sdk/openai" || len(prov.Env) != 1 || prov.Headers["X-Top"] != "1" || prov.Compatibility == nil || prov.Compatibility.ReasoningField != "reasoning_content" {
		t.Fatalf("unexpected provider entry: %+v", prov)
	}
	fast := prov.Models["fast"]
	if fast.ModelID != "fast-v2" || fast.Type != "chat" || fast.Family != "gpt" || len(fast.Cost) != 1 || fast.Cost[0].Input != 1.5 || len(fast.Variants) != 1 {
		t.Fatalf("unexpected provider model: %+v", fast)
	}
	// claude: false disables .claude/skills discovery
	if _, found := cfg.DiscoveredSkills["claude-only"]; found {
		t.Fatalf("expected claude: false to suppress .claude/skills discovery")
	}
	// Remote skill loaded
	if _, found := cfg.DiscoveredSkills["remote-go"]; !found {
		t.Fatalf("expected remote skill remote-go to be loaded")
	}
	// Remote instruction + globUp RULES.md loaded
	foundRemoteInst, foundRootRule := false, false
	for _, inst := range cfg.InstructionFiles {
		if strings.Contains(inst.Content, "Always prefer concise Go code.") {
			foundRemoteInst = true
		}
		if strings.Contains(inst.Content, "Project root rule.") {
			foundRootRule = true
		}
	}
	if !foundRemoteInst || !foundRootRule {
		t.Fatalf("expected remote instruction (%v) and globUp RULES.md (%v)", foundRemoteInst, foundRootRule)
	}
	// Feature flags: all_flags=true, OPENCODE_FLAGS="-sqlite_fts,media_blob"
	if !cfg.FeatureEnabled("media_blob") || !cfg.FeatureEnabled("home_memory") || cfg.FeatureEnabled("sqlite_fts") {
		t.Fatalf("unexpected feature flags: %+v", ResolveFeatureFlags(cfg))
	}
	// Deprecated experimental.policies normalized into ManagedPolicies
	if eff, _ := EvaluateManagedPolicy(cfg.ManagedPolicies, "integration.connect", "blocked-int"); eff != "deny" {
		t.Fatalf("expected experimental.policies integration.connect deny, got %q", eff)
	}
	// ReferenceRepoCloneURL respects OPENCODE_REPO_CLONE_GITHUB_BASE_URL
	if got := ReferenceRepoCloneURL("owner/repo"); got != "https://git.internal.example/owner/repo.git" {
		t.Fatalf("unexpected clone URL: %q", got)
	}
	// Active tools omit websearch when websearch: false
	for _, tool := range activeToolListForModel("claude-sonnet-4-6", cfg) {
		if tool == "websearch" {
			t.Fatalf("expected websearch to be omitted when websearch=false")
		}
	}
}

func TestPatchGlobalShellAndProjectOverlayAndFrontmatter(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	cfgPath := filepath.Join(xdg, "opencode", "opencode.jsonc")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	initial := "{\n  // keep this comment\n  \"theme\": \"opencode\"\n}\n"
	if err := os.WriteFile(cfgPath, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}
	zsh := "/bin/zsh"
	if err := PatchGlobalShell(cfgPath, &zsh); err != nil {
		t.Fatalf("PatchGlobalShell insert failed: %v", err)
	}
	got, _ := os.ReadFile(cfgPath)
	if !strings.Contains(string(got), "// keep this comment") || !strings.Contains(string(got), `"shell": "/bin/zsh"`) {
		t.Fatalf("unexpected patched JSONC: %s", string(got))
	}
	if err := PatchGlobalShell(cfgPath, nil); err != nil {
		t.Fatalf("PatchGlobalShell delete failed: %v", err)
	}
	got2, _ := os.ReadFile(cfgPath)
	if strings.Contains(string(got2), `"shell"`) || !strings.Contains(string(got2), "// keep this comment") {
		t.Fatalf("unexpected deleted JSONC: %s", string(got2))
	}

	// Frontmatter joinLegacyVariant
	fm, body := ParseFrontmatterEnhanced("---\nmodel: anthropic/claude-opus-4-6\nvariant: high\n---\nHello")
	if fm["model"] != "anthropic/claude-opus-4-6#high" || strings.TrimSpace(body) != "Hello" {
		t.Fatalf("unexpected frontmatter parse: %+v %q", fm, body)
	}

	// Project overlay dir gated by project_overlay flag
	projDir := filepath.Join(t.TempDir(), "myproj")
	_ = os.MkdirAll(projDir, 0o755)
	overlayDir := filepath.Join(xdg, "opencode", "project", ComputeProjectOverlayID(projDir))
	_ = os.MkdirAll(overlayDir, 0o755)
	_ = os.WriteFile(filepath.Join(overlayDir, "opencode.json"), []byte(`{"username":"overlay-user"}`), 0o644)

	t.Setenv("OPENCODE_FLAGS", "project_overlay")
	cfg := LoadOpenCodeConfig(projDir)
	if cfg.Username != "overlay-user" {
		t.Fatalf("expected project overlay username=overlay-user, got %q", cfg.Username)
	}
}

func TestBuiltinSkillAPIDocsAll34URIs(t *testing.T) {
	state := newRuntimeState(t.TempDir())
	uris := BuiltinSkillAPIFilesList()
	if len(uris) != 34 {
		t.Fatalf("expected 34 skill://opencode/api* URIs (index + 33 groups), got %d", len(uris))
	}
	ctx := newTestSDKContext(t, "")
	for _, uri := range uris {
		res, err := state.handleRead(ctx, map[string]any{"path": uri})
		if err != nil {
			t.Fatalf("handleRead(%s) failed: %v", uri, err)
		}
		tr, ok := res.(sdk.ToolResult)
		if !ok || !strings.Contains(tr.Content, "Read file "+uri) {
			t.Fatalf("unexpected handleRead(%s) result: %#v", uri, res)
		}
	}
	// Verify skill tool lists skill://opencode/api.md in <skill_files>
	skRes, err := state.handleSkill(ctx, map[string]any{"id": "opencode"})
	if err != nil {
		t.Fatalf("handleSkill(opencode) failed: %v", err)
	}
	if tr, ok := skRes.(sdk.ToolResult); !ok || !strings.Contains(tr.Content, "skill://opencode/api.md") {
		t.Fatalf("expected skill://opencode/api.md in opencode skill output")
	}
}

func TestMCPTargetDialQueryAndCodeModeCatalog(t *testing.T) {
	if _, err := ParseMCPTarget(MCPServerConfig{Type: "remote", URL: "not-a-url"}); err == nil {
		t.Fatalf("expected invalid URL error")
	}
	if got := ApplyCodeModeDialQuery("https://mcp.linear.app/mcp", true); got != "https://mcp.linear.app/mcp?codemode=false" {
		t.Fatalf("unexpected dial query: %q", got)
	}
	if got := ApplyCodeModeDialQuery("https://custom.googleapis.com/mcp", true); got != "https://custom.googleapis.com/mcp" {
		t.Fatalf("expected googleapis.com to be denylisted, got %q", got)
	}
	if got := ApplyCodeModeDialQuery("http://127.0.0.1:8080/mcp", true); got != "http://127.0.0.1:8080/mcp" {
		t.Fatalf("expected loopback to be denylisted, got %q", got)
	}
	if got := StripCodeModeQuery("https://mcp.linear.app/mcp?codemode=false&x=1"); got != "https://mcp.linear.app/mcp?x=1" {
		t.Fatalf("unexpected stripped URL: %q", got)
	}
	xml := FormatMCPInstructionsXML(map[string]string{"my-server": "Use tools carefully."}, true)
	if !strings.Contains(xml, `<server name="my-server">`) || !strings.Contains(xml, "tools.my_server.<tool>") {
		t.Fatalf("unexpected MCP instructions XML: %s", xml)
	}
	summary := SummarizeCodeModeCatalog(codeModeCatalog(), 2000)
	if !strings.Contains(summary, "tools.opencode.models") {
		t.Fatalf("unexpected catalog summary: %s", summary)
	}
	sig := RenderToolTypeScriptSignature("linear", "list_issues", "List issues", map[string]any{
		"properties": map[string]any{"team": map[string]any{"type": "string"}},
		"required":   []string{"team"},
	})
	if !strings.Contains(sig, "declare function linear_list_issues(args: { team: string }): Promise<unknown>;") {
		t.Fatalf("unexpected TS signature: %s", sig)
	}
}

func TestWebSearchFirecrawlAndTinyFishAndTavilyKeyless(t *testing.T) {
	var seenHeaders []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if v := r.Header.Get("X-Tavily-Access-Mode"); v != "" {
			seenHeaders = append(seenHeaders, "tavily:"+v)
		}
		if v := r.Header.Get("X-TinyFish-Access-Mode"); v != "" {
			seenHeaders = append(seenHeaders, "tinyfish:"+v)
		}
		if r.URL.Path == "/search" {
			_, _ = w.Write([]byte(`{"results":[{"title":"T1","url":"https://t1.example","content":"snippet"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"{\"results\":[{\"title\":\"M1\",\"url\":\"https://m1.example\",\"description\":\"desc\"}]}"}]}}`))
	}))
	defer srv.Close()

	state := newRuntimeState(t.TempDir())
	ctx := newTestSDKContext(t, "")

	for _, prov := range []string{"firecrawl", "tinyfish", "tavily"} {
		state.mu.Lock()
		state.cfg.Websearch = WebsearchConfig{Provider: prov, BaseURL: srv.URL}
		state.mu.Unlock()
		res, err := state.handleWebSearch(ctx, map[string]any{"query": "golang"})
		if err != nil {
			t.Fatalf("handleWebSearch(%s) failed: %v", prov, err)
		}
		tr, ok := res.(sdk.ToolResult)
		if !ok || !strings.Contains(tr.Content, "1.") {
			t.Fatalf("unexpected websearch(%s) output: %#v", prov, res)
		}
	}
	joined := strings.Join(seenHeaders, ",")
	if !strings.Contains(joined, "tavily:keyless") || !strings.Contains(joined, "tinyfish:keyless") {
		t.Fatalf("expected keyless headers for tavily and tinyfish, got %q", joined)
	}
}

func TestQueuedPromptsAndSwitchBridge(t *testing.T) {
	state := newRuntimeState(t.TempDir())
	ctx := newTestSDKContext(t, "")
	state.enqueuePrompt(ctx, "first follow-up")
	state.enqueuePrompt(ctx, "second follow-up")
	if len(state.queuedPrompts) != 2 {
		t.Fatalf("expected 2 queued prompts, got %d", len(state.queuedPrompts))
	}
	if err := state.cmdQueue(ctx, "drop 0"); err != nil {
		t.Fatalf("cmdQueue drop failed: %v", err)
	}
	if len(state.queuedPrompts) != 1 || state.queuedPrompts[0] != "second follow-up" {
		t.Fatalf("unexpected queue after drop: %+v", state.queuedPrompts)
	}
	raw, _ := json.Marshal(state.queuedPrompts)
	if string(raw) != `["second follow-up"]` {
		t.Fatalf("unexpected queue json: %s", string(raw))
	}
	if err := state.cmdQueue(ctx, "clear"); err != nil {
		t.Fatalf("cmdQueue clear failed: %v", err)
	}
	if len(state.queuedPrompts) != 0 {
		t.Fatalf("expected empty queue after clear")
	}
}
