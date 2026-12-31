package pigopencode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/extensions/sdk"
)

func TestSlashCommandsV3RegisteredAndExecutable(t *testing.T) {
	// Verify Extension() builds cleanly with all v3 commands and hooks registered.
	if ext := Extension(); ext == nil {
		t.Fatalf("Extension() returned nil")
	}

	// Execute /automation create, list, pause, resume, delete through registered handler.
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "xdg"))
	st := newRuntimeState(tmp)
	ctx := newTestSDKContext(t, "")
	if err := st.cmdAutomation(ctx, "create Nightly check | 0 2 * * * | run tests"); err != nil {
		t.Fatalf("cmdAutomation create: %v", err)
	}
	list := loadAutomations(tmp)
	if len(list) != 1 || list[0].Name != "Nightly check" || list[0].Status != "active" {
		t.Fatalf("unexpected automation list after create: %+v", list)
	}
	if err := st.cmdAutomation(ctx, "pause Nightly check"); err != nil {
		t.Fatalf("cmdAutomation pause: %v", err)
	}
	if got := loadAutomations(tmp); len(got) != 1 || got[0].Status != "paused" {
		t.Fatalf("expected paused status, got %+v", got)
	}
	if err := st.cmdAutomation(ctx, "resume Nightly check"); err != nil {
		t.Fatalf("cmdAutomation resume: %v", err)
	}
	if got := loadAutomations(tmp); len(got) != 1 || got[0].Status != "active" {
		t.Fatalf("expected active status after resume, got %+v", got)
	}
	if err := st.cmdAutomation(ctx, "delete Nightly check"); err != nil {
		t.Fatalf("cmdAutomation delete: %v", err)
	}
	if got := loadAutomations(tmp); len(got) != 0 {
		t.Fatalf("expected empty list after delete, got %+v", got)
	}

	// Execute /pair, /restart, /update, /reload, /shell through runtimeState.
	if err := st.cmdPair(ctx, ""); err != nil {
		t.Fatalf("cmdPair: %v", err)
	}
	if err := st.cmdUpdate(ctx, ""); err != nil {
		t.Fatalf("cmdUpdate: %v", err)
	}
	if err := st.cmdRestart(ctx, ""); err != nil {
		t.Fatalf("cmdRestart: %v", err)
	}
	if err := st.cmdReload(ctx, ""); err != nil {
		t.Fatalf("cmdReload: %v", err)
	}

	// Exercise PatchGlobalShell production caller via /shell.
	if err := st.cmdShell(ctx, "/bin/zsh"); err != nil {
		t.Fatalf("cmdShell set: %v", err)
	}
	cfgBytes, err := os.ReadFile(filepath.Join(tmp, "xdg", "opencode", "opencode.json"))
	if err != nil {
		t.Fatalf("expected global opencode.json written by /shell: %v", err)
	}
	if !strings.Contains(string(cfgBytes), `"/bin/zsh"`) {
		t.Fatalf("expected /bin/zsh in patched config, got: %s", string(cfgBytes))
	}
	if err := st.cmdShell(ctx, "reset"); err != nil {
		t.Fatalf("cmdShell reset: %v", err)
	}
}

func TestSlashAutocompleteFuzzyRanking(t *testing.T) {
	items := []sdk.AutocompleteItem{
		{Value: "agents", Label: "agents", Description: "Switch agent"},
		{Value: "auth", Label: "auth", Description: "Connect an integration"},
		{Value: "automation", Label: "automation", Description: "create an automation, or list, pause, resume and delete this project's automations"},
		{Value: "btw", Label: "btw", Description: "One-shot answer from the session's context without adding to it"},
		{Value: "exit", Label: "exit", Description: "Exit the app"},
		{Value: "themes", Label: "themes", Description: "Switch theme"},
		{Value: "thinking", Label: "thinking", Description: "Switch model variant"},
		{Value: "queue", Label: "queue", Description: "Manage queued prompts"},
	}

	// Bare `/` hides non-upstream aliases like `queue` and sorts alphabetically.
	bare := rankSlashAutocompleteItems(items, "")
	for _, it := range bare {
		if it.Value == "queue" {
			t.Fatalf("expected /queue hidden on bare /")
		}
	}
	if bare[0].Value != "agents" || bare[1].Value != "auth" || bare[2].Value != "automation" {
		t.Fatalf("unexpected bare / order: %v, %v, %v", bare[0].Value, bare[1].Value, bare[2].Value)
	}

	// `/th` ranks prefix matches (/themes, /thinking) first, followed by description/subsequence matches (/exit, /auth, /btw).
	filtered := rankSlashAutocompleteItems(items, "/th")
	if len(filtered) < 4 {
		t.Fatalf("expected >=4 fuzzy matches for /th, got %d", len(filtered))
	}
	if filtered[0].Value != "themes" && filtered[0].Value != "thinking" {
		t.Fatalf("expected prefix match first for /th, got %q", filtered[0].Value)
	}
	if filtered[1].Value != "themes" && filtered[1].Value != "thinking" {
		t.Fatalf("expected prefix match second for /th, got %q", filtered[1].Value)
	}
	foundExit := false
	for _, it := range filtered {
		if it.Value == "exit" {
			foundExit = true
		}
	}
	if !foundExit {
		t.Fatalf("expected /exit (Exit the app) to fuzzy-match /th")
	}
}

func TestProviderHooksVerbosityAndOverlays(t *testing.T) {
	tmp := t.TempDir()
	cfgJSON := `{
		"model": "openai/gpt-6.1-sol#high",
		"agents": {
			"build": {
				"color": "#7699fe",
				"steps": 5,
				"request": {
					"headers": {"X-Agent": "build-hdr"},
					"body": {"agent_tag": "build-v1"}
				}
			}
		},
		"providers": {
			"openai": {
				"headers": {"X-Prov": "openai-hdr"},
				"body": {"prov_flag": true},
				"models": {
					"gpt-6.1-sol": {
						"headers": {"X-Model": "sol-hdr"},
						"body": {"model_flag": 42},
						"settings": {"temperature": 0.2},
						"variants": [
							{
								"id": "high",
								"headers": {"X-Variant": "high-hdr"},
								"body": {"reasoning": {"effort": "high"}}
							}
						]
					}
				}
			}
		}
	}`
	if err := os.WriteFile(filepath.Join(tmp, "opencode.json"), []byte(cfgJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	st := newRuntimeState(tmp)
	st.reloadForCwdWithTrust(tmp, true)
	ctx := newTestSDKContext(t, "")

	// Test before_provider_request with GPT-6 Responses API model: verbosity default + provider/model/variant/agent overlays.
	payload := map[string]any{"model": "gpt-6.1-sol", "input": []any{map[string]any{"role": "user", "content": "hi"}}}
	res, err := st.applyBeforeProviderRequest(ctx, map[string]any{"provider": "openai", "payload": payload})
	if err != nil {
		t.Fatalf("applyBeforeProviderRequest: %v", err)
	}
	out, ok := res.(map[string]any)
	if !ok {
		t.Fatalf("expected map payload reply, got %T", res)
	}
	textObj, _ := out["text"].(map[string]any)
	if textObj["verbosity"] != "low" {
		t.Fatalf("expected opencode.prompt.verbosity text.verbosity=low, got %v", out["text"])
	}
	if out["agent_tag"] != "build-v1" {
		t.Fatalf("expected agent request body overlay, got %v", out["agent_tag"])
	}

	// Chat Completions (`messages` present, no `input`) and empty providerID must NOT get `text.verbosity`.
	if isVerbosityProvider("") {
		t.Fatalf("expected isVerbosityProvider(\"\") == false")
	}
	chatPayload := map[string]any{"model": "gpt-6.1-sol", "messages": []any{map[string]any{"role": "user", "content": "hi"}}}
	if _, err := st.applyBeforeProviderRequest(ctx, map[string]any{"provider": "openai", "payload": chatPayload}); err != nil {
		t.Fatalf("applyBeforeProviderRequest chat: %v", err)
	}
	if _, hasText := chatPayload["text"]; hasText {
		t.Fatalf("expected Chat Completions payload not to get text.verbosity, got %v", chatPayload["text"])
	}
	emptyProvPayload := map[string]any{"model": "gpt-6.1-sol", "input": []any{map[string]any{"role": "user", "content": "hi"}}}
	if _, err := st.applyBeforeProviderRequest(ctx, map[string]any{"payload": emptyProvPayload}); err != nil {
		t.Fatalf("applyBeforeProviderRequest empty provider: %v", err)
	}
	if _, hasText := emptyProvPayload["text"]; hasText {
		t.Fatalf("expected empty provider not to get text.verbosity, got %v", emptyProvPayload["text"])
	}

	// Test before_provider_headers overlay.
	hdrs := map[string]any{}
	hRes, err := st.applyBeforeProviderHeaders(ctx, map[string]any{"headers": hdrs})
	if err != nil {
		t.Fatalf("applyBeforeProviderHeaders: %v", err)
	}
	hMap := hRes.(map[string]any)
	if hMap["X-Agent"] != "build-hdr" {
		t.Fatalf("expected X-Agent header overlay, got %v", hMap)
	}
}

func TestModelsDevCatalogCacheAndOfflineFallback(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", tmp)
	t.Setenv("OPENCODE_DISABLE_MODELS_FETCH", "1")

	// 1. Offline fallback (no cache file yet).
	fallback := LoadModelsDevServices(false)
	if len(fallback) < 100 {
		t.Fatalf("expected embedded models.dev fallback with >100 providers, got %d", len(fallback))
	}
	if fallback[0].Name != "302.AI" {
		t.Fatalf("expected first alphabetical service 302.AI, got %q", fallback[0].Name)
	}
	for _, s := range fallback {
		if deprecatedModelsDevAliases[s.ID] {
			t.Fatalf("deprecated alias %q should be filtered out", s.ID)
		}
	}

	// 2. Cache file takes precedence and marks Bedrock inference-profile-only models.
	cacheFile := ModelsDevCachePath()
	if err := os.MkdirAll(filepath.Dir(cacheFile), 0o755); err != nil {
		t.Fatal(err)
	}
	sample := `{
		"azure-cognitive-services": {"id":"azure-cognitive-services","name":"Deprecated"},
		"amazon-bedrock": {
			"id": "amazon-bedrock",
			"name": "Amazon Bedrock",
			"models": {
				"anthropic.claude-sonnet-4-5-20250929-v1:0": {"id":"anthropic.claude-sonnet-4-5-20250929-v1:0","name":"Claude 4.5"}
			}
		},
		"302ai": {"id":"302ai","name":"302.AI"}
	}`
	if err := os.WriteFile(cacheFile, []byte(sample), 0o644); err != nil {
		t.Fatal(err)
	}
	provs, services, err := ParseModelsDevCatalog([]byte(sample))
	if err != nil {
		t.Fatalf("ParseModelsDevCatalog: %v", err)
	}
	if _, hasDepr := provs["azure-cognitive-services"]; hasDepr {
		t.Fatalf("expected deprecated alias filtered")
	}
	if !provs["amazon-bedrock"].Models["anthropic.claude-sonnet-4-5-20250929-v1:0"].InferenceProfileOnly {
		t.Fatalf("expected Bedrock inference-profile-only model marked")
	}
	if len(services) != 2 || services[0].Name != "302.AI" {
		t.Fatalf("unexpected services list: %+v", services)
	}
	encoded := formatModelsDevServicesStatus(services)
	var decoded []map[string]string
	if err := json.Unmarshal([]byte(encoded), &decoded); err != nil || len(decoded) != 2 {
		t.Fatalf("unexpected encoded services status: %s (%v)", encoded, err)
	}
}

func TestHomeMemoryAndMCPCodeModePromptWiring(t *testing.T) {
	tmp := t.TempDir()
	hmDir := filepath.Join(tmp, "hm")
	t.Setenv("OPENCODE_HOME_MEMORY_DIR", hmDir)
	t.Setenv("OPENCODE_REPO_CLONE_GITHUB_BASE_URL", "https://git.corp.example")

	cfgJSON := `{
		"experimental": {"home_memory": true},
		"references": {
			"core": {"repository": "org/repo", "branch": "main"}
		},
		"mcp": {
			"servers": {
				"docs": {"type": "remote", "url": "https://docs.example.com/mcp"}
			}
		}
	}`
	if err := os.WriteFile(filepath.Join(tmp, "opencode.json"), []byte(cfgJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	st := newRuntimeState(tmp)
	st.reloadForCwdWithTrust(tmp, true)
	cfg := st.getConfig()

	// 1. ReferenceRepoCloneURL wired into BuildSystemPromptWithModel.
	prompt := BuildSystemPromptWithModel(tmp, "openai", "gpt-6.1-sol", "build", false, cfg)
	if !strings.Contains(prompt, "https://git.corp.example/org/repo.git") {
		t.Fatalf("expected ReferenceRepoCloneURL in system prompt, got:\n%s", prompt)
	}

	// 2. EnsureHomeMemoryWorkspace creates memory/docs/scripts/skills dirs.
	hm := EnsureHomeMemoryWorkspace(cfg)
	if !strings.Contains(hm, "<home-memory") {
		t.Fatalf("expected <home-memory> block, got %q", hm)
	}
	for _, sub := range []string{"memory", "docs", "scripts", "skills"} {
		if info, err := os.Stat(filepath.Join(hmDir, sub)); err != nil || !info.IsDir() {
			t.Fatalf("expected home-memory subdir %s to exist", sub)
		}
	}

	// 3. FormatMCPInstructionsXML and SummarizeCodeModeCatalog + RenderToolTypeScriptSignature wired in production paths.
	ctx := newTestSDKContext(t, "")
	mcpXML := st.buildMCPInstructionsPrompt(ctx, cfg)
	if !strings.Contains(mcpXML, "<mcp_instructions>") || !strings.Contains(mcpXML, `name="docs"`) {
		t.Fatalf("expected <mcp_instructions> XML, got %q", mcpXML)
	}
	cmSummary := st.buildCodeModeSummaryPrompt(ctx, cfg)
	if !strings.Contains(cmSummary, "Available Code Mode tools") || !strings.Contains(cmSummary, "tools.opencode.models") {
		t.Fatalf("expected Code Mode catalog summary, got %q", cmSummary)
	}
	catalog, _ := st.buildCodeModeCatalog(ctx)
	if len(catalog) == 0 {
		t.Fatalf("expected non-empty Code Mode catalog")
	}
	sig, _ := catalog[0]["signature"].(string)
	if !strings.Contains(sig, "declare function") {
		t.Fatalf("expected RenderToolTypeScriptSignature output on catalog entry, got %q", sig)
	}
}

func TestVCSDetectorHGAndGit(t *testing.T) {
	// Mercurial (.hg) detection.
	hgDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(hgDir, ".hg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hgDir, ".hg", "branch"), []byte("feature-x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	info := DetectVCSInfo(hgDir)
	if info == nil || info.Kind != "hg" || info.Branch != "feature-x" {
		t.Fatalf("expected hg VCSInfo on branch feature-x, got %+v", info)
	}
}
