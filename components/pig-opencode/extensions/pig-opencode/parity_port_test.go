package pigopencode

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/MichaelKinsy/PiG/extensions/sdk"
)

func TestApplyModelSystemPromptAllSixTemplates(t *testing.T) {
	base := openCodeBasePrompt

	// 1. Anthropic Claude (append mode)
	gotClaude := ApplyModelSystemPrompt(base, "anthropic/claude-sonnet-4", nil)
	if !strings.HasPrefix(gotClaude, base) {
		t.Fatalf("claude prompt should preserve base prompt")
	}
	if !strings.Contains(gotClaude, "# Code comments") || !strings.Contains(gotClaude, "match the surrounding comment density") {
		t.Fatalf("claude prompt missing anthropic.txt addendum: %s", gotClaude)
	}

	// 2. GPT default (override mode)
	gotGPT := ApplyModelSystemPrompt(base, "openai/gpt-5.4", nil)
	if !strings.Contains(gotGPT, "## Intermediate Commentary") || !strings.Contains(gotGPT, "# Autonomy") {
		t.Fatalf("gpt prompt missing gpt.txt override sections")
	}
	if strings.Contains(gotGPT, "${OPENCODE_TOOL_GUIDANCE}") {
		t.Fatalf("gpt prompt did not render ${OPENCODE_TOOL_GUIDANCE}")
	}
	if !strings.Contains(gotGPT, "Prefer dedicated tools over shell commands") {
		t.Fatalf("gpt prompt missing rendered shell tool guidance")
	}

	// 3. GPT Astra (override mode, includes gpt + astra, excludes gpt-astra-latest)
	gotAstra := ApplyModelSystemPrompt(base, "openai/gpt-5-astra", nil)
	if !strings.Contains(gotAstra, "Do not use a skill based solely on keywords") || !strings.Contains(gotAstra, "## Autonomy") {
		t.Fatalf("gpt-astra prompt missing gpt-astra.txt sections")
	}

	// 4. GPT-6.2 & latest prefixes (override mode)
	for _, id := range []string{"gpt-6.2", "openai/gpt-6-2", "gpt-62", "gpt-latest", "gpt-sol-latest", "gpt-astra-latest", "gpt-terra-latest"} {
		got62 := ApplyModelSystemPrompt(base, id, nil)
		if !strings.Contains(got62, "# Completing the user's task") || !strings.Contains(got62, "# Coding Style") {
			t.Fatalf("model %q did not receive gpt-6.2.txt override", id)
		}
	}

	// 5. Meta Muse (append mode)
	gotMuse := ApplyModelSystemPrompt(base, "meta/muse-1", nil)
	if !strings.HasPrefix(gotMuse, base) {
		t.Fatalf("muse prompt should preserve base prompt")
	}
	if !strings.Contains(gotMuse, "# Behavior - Truthfulness") || !strings.Contains(gotMuse, "# Code Style - Comments") {
		t.Fatalf("muse prompt missing meta.txt addendum")
	}

	// 6. Arcee Trinity (override mode)
	gotTrinity := ApplyModelSystemPrompt(base, "arcee/trinity-mini", nil)
	if !strings.HasPrefix(gotTrinity, "You are opencode, an interactive CLI tool") {
		t.Fatalf("trinity prompt missing trinity.txt override")
	}
	if !strings.Contains(gotTrinity, "# Code References") {
		t.Fatalf("trinity prompt missing Code References section")
	}

	// Custom agent prompt is NOT overridden by model family templates.
	cfg := &OpenCodeConfig{
		CustomAgents: map[string]AgentConfig{
			"custom": {Name: "custom", Prompt: "CUSTOM AGENT SYSTEM PROMPT"},
		},
	}
	built := BuildSystemPromptWithModel("/tmp", "openai", "gpt-6.2", "custom", false, cfg)
	if !strings.HasPrefix(built, "CUSTOM AGENT SYSTEM PROMPT") {
		t.Fatalf("custom agent prompt should not be overridden by gpt-6.2 template")
	}
	// Built-in explore agent keeps exploreBasePrompt.
	builtExplore := BuildSystemPromptWithModel("/tmp", "openai", "gpt-6.2", "explore", false, cfg)
	if !strings.HasPrefix(builtExplore, "You are a file search specialist.") {
		t.Fatalf("explore agent prompt should not be overridden by gpt-6.2 template")
	}
}

func TestBuiltinSkillsOpenCodeAndReport(t *testing.T) {
	cfg := &OpenCodeConfig{}
	RegisterBuiltinSkills(cfg)

	oc, ok := cfg.DiscoveredSkills["opencode"]
	if !ok {
		t.Fatal("expected built-in opencode skill")
	}
	if oc.SourcePath != "skill://opencode/SKILL.md" || !strings.Contains(oc.Content, "# OpenCode") || !strings.Contains(oc.Content, "opencode api get /api/info") {
		t.Fatalf("unexpected built-in opencode skill content/source: %q", oc.SourcePath)
	}

	rep, ok := cfg.DiscoveredSkills["report"]
	if !ok {
		t.Fatal("expected built-in report skill")
	}
	if rep.SourcePath != "skill://report/SKILL.md" || !strings.Contains(rep.Content, "## Runtime Diagnostics Snapshot") || !strings.Contains(rep.Content, "- OS:") {
		t.Fatalf("unexpected built-in report skill content/source")
	}

	// Test opencode_api section swap.
	t.Setenv("OPENCODE_ENABLE_OPENCODE_API", "1")
	cfgAPI := &OpenCodeConfig{}
	RegisterBuiltinSkills(cfgAPI)
	if !strings.Contains(cfgAPI.DiscoveredSkills["opencode"].Content, `fetch("opencode:///api/...")`) {
		t.Fatalf("expected opencode-api.md swap when OPENCODE_ENABLE_OPENCODE_API=1")
	}
}

func TestPermissionWildcardCaseAndPolicyLayers(t *testing.T) {
	// Trailing ` *` matches bare command AND command with args.
	if !WildcardMatch("git", "git *", false) {
		t.Fatal("expected `git *` to match bare `git`")
	}
	if !WildcardMatch("git status", "git *", false) {
		t.Fatal("expected `git *` to match `git status`")
	}
	if WildcardMatch("gitk", "git *", false) {
		t.Fatal("expected `git *` NOT to match `gitk`")
	}
	// Backslash normalization.
	if !WildcardMatch(`foo\bar\baz.go`, "foo/bar/*.go", false) {
		t.Fatal("expected backslash normalization in WildcardMatch")
	}

	// Case-insensitive path matching on macOS / Windows machine paths.
	if !IgnoresCase("read", "win:C:/Users/Alice/.ENV") {
		t.Fatal("expected Windows machine path to ignore case")
	}
	if IgnoresCase("shell", "git status") {
		t.Fatal("shell action must not ignore case")
	}
	if runtime.GOOS == "darwin" {
		pe := NewPermissionEngine("build", nil)
		if pe.Evaluate("read", "/tmp/project/.ENV") != ActionAsk {
			t.Fatal("expected case-insensitive .ENV rule match on darwin")
		}
	}

	// Home expansion applies only to path actions, not shell rules.
	rules := parsePermissionConfig([]any{
		map[string]any{"action": "shell", "resource": "echo ~/foo", "effect": "allow"},
		map[string]any{"action": "read", "resource": "~/secret.txt", "effect": "deny"},
	})
	if len(rules) != 2 {
		t.Fatalf("expected 2 rules, got %d", len(rules))
	}
	if rules[0].Pattern != "echo ~/foo" {
		t.Fatalf("shell rule should preserve ~/ verbatim, got %q", rules[0].Pattern)
	}
	if strings.HasPrefix(rules[1].Pattern, "~/") {
		t.Fatalf("read rule should expand ~/, got %q", rules[1].Pattern)
	}

	// Monotone restrict layer cannot be undone by custom agent override or saved fallback.
	cfg := &OpenCodeConfig{
		CustomAgents: map[string]AgentConfig{
			"build": {
				Permission: map[string]any{"shell": "allow"},
			},
		},
		PolicyRules: []PermissionRule{
			{Permission: "shell", Pattern: "rm -rf *", Action: ActionDeny},
		},
	}
	pe := NewPermissionEngine("build", cfg).WithSavedRules(
		PermissionRule{Permission: "shell", Pattern: "rm -rf *", Action: ActionAllow},
	)
	if pe.Evaluate("shell", "rm -rf /tmp/x") != ActionDeny {
		t.Fatal("monotone restrict deny must override agent rules and saved fallback")
	}

	// Saved fallback settles `ask` without overriding `deny` or `allow`.
	pe2 := NewPermissionEngine("build", nil).WithSavedRules(
		PermissionRule{Permission: "read", Pattern: "*.env", Action: ActionAllow},
	)
	if pe2.Evaluate("read", ".env") != ActionAllow {
		t.Fatal("saved fallback should settle `ask` to `allow`")
	}

	// Effect lattice: deny > ask > allow.
	if got := pe.EvaluateAll("shell", []string{"ls", "rm -rf /"}); got != ActionDeny {
		t.Fatalf("EvaluateAll expected deny, got %s", got)
	}

	// Whole-action denial check (IsActionDenied).
	peDenied := NewPermissionEngine("build", &OpenCodeConfig{
		PermissionRules: []PermissionRule{
			{Permission: "shell", Pattern: "*", Action: ActionDeny},
			{Permission: "shell", Pattern: "git *", Action: ActionDeny},
		},
	})
	if !peDenied.IsActionDenied("shell") {
		t.Fatal("expected shell to be wholly denied")
	}
	pePartial := NewPermissionEngine("build", &OpenCodeConfig{
		PermissionRules: []PermissionRule{
			{Permission: "shell", Pattern: "*", Action: ActionDeny},
			{Permission: "shell", Pattern: "git *", Action: ActionAllow},
		},
	})
	if pePartial.IsActionDenied("shell") {
		t.Fatal("expected shell NOT to be wholly denied when `git *` is allowed")
	}

	// PermissionSite origin scoping.
	sitePats := PermissionSite("https://docs.opencode.ai/guide/start?q=1")
	if len(sitePats) != 2 || sitePats[0] != "https://docs.opencode.ai" || sitePats[1] != "https://docs.opencode.ai/*" {
		t.Fatalf("unexpected PermissionSite patterns: %#v", sitePats)
	}
	if len(PermissionSite("https://*")) != 0 {
		t.Fatal("wildcard host URL should produce no Allow always patterns")
	}
	if got := PermissionSite("https://user@evil.com/path"); len(got) != 1 || got[0] != "https://user@evil.com/path" {
		t.Fatalf("URL with credentials should save only itself, got %#v", got)
	}

	// Nested call attribution.
	cleanupOuter := pe.RegisterNested("call_inner", "call_outer")
	cleanupDeep := pe.RegisterNested("call_deep", "call_inner")
	if pe.ResolveNestedParent("call_deep") != "call_outer" {
		t.Fatalf("expected transitive outer parent call_outer, got %s", pe.ResolveNestedParent("call_deep"))
	}
	cleanupDeep()
	cleanupOuter()
}

func TestConfigSubstitutionsV2ShapesAndManagedPolicies(t *testing.T) {
	dir := t.TempDir()
	secretPath := filepath.Join(dir, "secret.txt")
	if err := os.WriteFile(secretPath, []byte("  sk-test-123\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OC_TEST_PATH", `C:\Users\dev\repo`)

	rawJSONC := `{
  // ignored {file:missing-in-comment.txt}
  "model": "openai/gpt-5.4",
  "username": "{env:OC_TEST_PATH}",
  "websearch": {
    "provider": "tavily",
    "api_key": "{file:secret.txt}"
  },
  "mcp": {
    "timeout": 15000,
    "servers": {
      "docs": { "type": "remote", "url": "https://docs.example.com/mcp" },
      "blocked": { "type": "remote", "url": "https://blocked.example.com/mcp" }
    }
  },
  "tools": {
    "websearch": false
  },
  "policies": [
    { "action": "tool.use", "resource": "shell:curl *", "effect": "deny" },
    { "action": "integration.use", "resource": "mcp:blocked", "effect": "deny" }
  ]
}`
	cfg := &OpenCodeConfig{
		MCP:            make(map[string]MCPServerConfig),
		Agent:          make(map[string]*AgentConfig),
		Agents:         make(map[string]*AgentConfig),
		Command:        make(map[string]*CommandConfig),
		Commands:       make(map[string]*CommandConfig),
		Provider:       make(map[string]*ProviderEntry),
		Providers:      make(map[string]*ProviderEntry),
		Experimental:   make(map[string]any),
		Automations:    make(map[string]any),
		Keybinds:       make(map[string]string),
		Formatter:      make(map[string]FormatterConfig),
		LSP:            make(map[string]any),
		CustomAgents:   make(map[string]AgentConfig),
		CustomCommands: make(map[string]CommandDef),
	}
	if !cfg.mergeConfigBytes([]byte(rawJSONC), filepath.Join(dir, "opencode.jsonc")) {
		t.Fatalf("mergeConfigBytes failed: %v", cfg.Warnings)
	}
	if cfg.Username != `C:\Users\dev\repo` {
		t.Fatalf("expected auto-escaped Windows path from {env:...}, got %q", cfg.Username)
	}
	if cfg.Websearch.APIKey != "sk-test-123" {
		t.Fatalf("expected trimmed {file:...} content, got %q", cfg.Websearch.APIKey)
	}
	if cfg.MCPTimeout != 15000 || cfg.MCP["docs"].URL != "https://docs.example.com/mcp" {
		t.Fatalf("expected v2 mcp.servers and timeout parsed, got timeout=%d mcp=%#v", cfg.MCPTimeout, cfg.MCP)
	}
	// Legacy integration.use `mcp:blocked` should migrate to `mcp.use` with resource `blocked`.
	if eff, _ := EvaluateManagedPolicy(cfg.ManagedPolicies, "mcp.use", "blocked"); eff != "deny" {
		t.Fatalf("expected legacy mcp:blocked policy to migrate to mcp.use deny, got %q", eff)
	}
	// tool.use policy should deny `shell:curl https://x`.
	pe := NewPermissionEngine("build", cfg)
	if act, msg := pe.EvaluateWithReason("shell", "curl https://example.com"); act != ActionDeny || !strings.Contains(msg, "policy") {
		t.Fatalf("expected tool.use deny with policy message, got act=%s msg=%q", act, msg)
	}
	// v1 `tools: { websearch: false }` should normalize to deny permission rule.
	if pe.Evaluate("websearch", "anything") != ActionDeny {
		t.Fatal("expected v1 tools: { websearch: false } to deny websearch")
	}

	// MDM preference metadata stripping.
	stripped := StripMDMPreferenceMetadata([]byte(`{"PayloadIdentifier":"ai.opencode","model":"openai/gpt-5.4","_manualProfile":true}`))
	if strings.Contains(string(stripped), "PayloadIdentifier") || !strings.Contains(string(stripped), "gpt-5.4") {
		t.Fatalf("unexpected StripMDMPreferenceMetadata output: %s", stripped)
	}
}

func TestToolInputRepairAndForkTitleAndMCPDefaults(t *testing.T) {
	// Alias resolution & notice.
	if target, ok := ResolveToolAlias("Bash"); !ok || target != "shell" {
		t.Fatalf("expected Bash -> shell alias")
	}
	notice := FormatToolRepairNotice("Bash", "shell", "tools.opencode.shell", false, true)
	if !strings.Contains(notice, "<tool-repair>") || !strings.Contains(notice, `There is no "Bash" tool`) {
		t.Fatalf("unexpected tool repair notice: %s", notice)
	}

	// Schema repair: stringified object, numeric/boolean strings, optional null/empty-obj removal,
	// closed-object unknown key stripping, single-item-to-array wrapping.
	schema := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []any{"limit"},
		"properties": map[string]any{
			"limit":   map[string]any{"type": "integer"},
			"enabled": map[string]any{"type": "boolean"},
			"note":    map[string]any{"type": "string"},
			"tags":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		},
	}
	repaired := RepairToolInput(`{"limit":"20","enabled":"false","note":null,"tags":"alpha","extra":true}`, schema)
	m, ok := repaired.(map[string]any)
	if !ok {
		t.Fatalf("expected repaired map, got %T", repaired)
	}
	if m["limit"] != float64(20) || m["enabled"] != false {
		t.Fatalf("expected coerced limit=20 enabled=false, got %#v", m)
	}
	if _, hasNote := m["note"]; hasNote {
		t.Fatalf("expected optional null property removed, got %#v", m)
	}
	if _, hasExtra := m["extra"]; hasExtra {
		t.Fatalf("expected unknown extra property stripped on closed object, got %#v", m)
	}
	tags, ok := m["tags"].([]any)
	if !ok || len(tags) != 1 || tags[0] != "alpha" {
		t.Fatalf("expected single string wrapped into array, got %#v", m["tags"])
	}

	// Fork title numbering.
	if got := FormatForkTitle("Fix bug"); got != "Fix bug (fork #1)" {
		t.Fatalf("unexpected fork title: %q", got)
	}
	if got := FormatForkTitle("Fix bug (fork #2)"); got != "Fix bug (fork #3)" {
		t.Fatalf("unexpected incremented fork title: %q", got)
	}

	// MCP Code Mode defaults (executor + PostHog).
	mcExec := sdkMcpConfigForTest()
	ApplyMCPCodeModeDefaults(MCPServerConfig{Type: "local", Command: []string{"executor", "mcp"}}, &mcExec)
	if mcExec.Exposure != "direct" {
		t.Fatalf("expected executor mcp to disable codemode (direct), got %s", mcExec.Exposure)
	}
	mcPH := sdkMcpConfigForTest()
	ApplyMCPCodeModeDefaults(MCPServerConfig{Type: "remote", URL: "https://mcp.posthog.com/mcp"}, &mcPH)
	if mcPH.Headers == nil {
		t.Fatal("expected PostHog MCP to inject x-posthog-mcp-mode: tools header")
	}
}

func sdkMcpConfigForTest() sdk.McpServerConfig {
	return sdk.McpServerConfig{Exposure: sdk.McpExposureCodemode}
}
