package pigopencode

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Pi-in-Go/PiG/extensions/sdk"
)

// isGPT5Or6Model reports whether modelID belongs to OpenAI GPT-5/5.1-5.6/GPT-6
// (matching upstream packages/core/src/plugin/verbosity.ts).
func isGPT5Or6Model(modelID string) bool {
	m := strings.ToLower(strings.TrimSpace(modelID))
	if m == "" {
		return false
	}
	if idx := strings.LastIndex(m, "/"); idx >= 0 {
		m = m[idx+1:]
	}
	return strings.HasPrefix(m, "gpt-5") || strings.HasPrefix(m, "gpt-6")
}

// isVerbosityProvider reports whether providerID is one of the providers where
// opencode.prompt.verbosity defaults textVerbosity="low" (OpenAI direct, Azure,
// Bedrock Mantle, Cloudflare/Vercel gateways, or opencode proxy).
func isVerbosityProvider(providerID string) bool {
	p := strings.ToLower(strings.TrimSpace(providerID))
	if p == "" {
		return false
	}
	switch {
	case p == "openai",
		p == "opencode",
		strings.Contains(p, "azure"),
		strings.Contains(p, "bedrock"),
		strings.Contains(p, "cloudflare"),
		strings.Contains(p, "vercel"):
		return true
	}
	return false
}

// applyBeforeProviderHeaders overlays configured agent, provider, model, and
// variant HTTP headers onto the outgoing provider request headers map.
func (s *runtimeState) applyBeforeProviderHeaders(ctx sdk.Context, data map[string]any) (any, error) {
	headers, _ := data["headers"].(map[string]any)
	if headers == nil {
		headers = map[string]any{}
	}
	cfg := s.getConfig()
	if cfg == nil {
		return headers, nil
	}
	providerID := strings.ToLower(strings.TrimSpace(safeModelProvider(ctx)))
	modelID := strings.TrimSpace(safeModelID(ctx))
	if providerID == "" || modelID == "" {
		if info, err := safeGetModelInfo(ctx); err == nil && info != nil {
			if providerID == "" {
				providerID = strings.ToLower(strings.TrimSpace(info.Provider))
			}
			if modelID == "" {
				modelID = strings.TrimSpace(info.ID)
			}
		}
	}
	agentName := s.getAgent()

	// 1. Provider-level headers.
	if prov, ok := lookupProviderConfig(cfg, providerID); ok {
		for k, v := range prov.Headers {
			headers[k] = expandEnvTokens(v)
		}
		// 2. Model-level headers.
		if mc, ok := lookupModelConfig(prov, modelID); ok {
			for k, v := range mc.Headers {
				headers[k] = expandEnvTokens(v)
			}
			// 3. Variant-level headers matching active thinking level.
			if variant := s.activeVariantID(ctx); variant != "" {
				for _, vc := range mc.Variants {
					if strings.EqualFold(vc.ID, variant) {
						for k, v := range vc.Headers {
							headers[k] = expandEnvTokens(v)
						}
					}
				}
			}
		}
	}

	// 4. Per-agent request headers overlay (agents.<id>.request.headers).
	if ag, ok := cfg.CustomAgents[agentName]; ok && ag.Request != nil {
		for k, v := range ag.Request.Headers {
			headers[k] = expandEnvTokens(v)
		}
	}

	return headers, nil
}

// applyBeforeProviderRequest mutates the outgoing provider payload to apply:
//   - opencode.prompt.verbosity (default text.verbosity="low" / textVerbosity="low" for GPT-5/GPT-6)
//   - providers.<id>.body
//   - providers.<id>.models.<m>.body and .settings
//   - providers.<id>.models.<m>.variants[active].body and .settings
//   - agents.<id>.request.body
func (s *runtimeState) applyBeforeProviderRequest(ctx sdk.Context, data map[string]any) (any, error) {
	payload, ok := data["payload"].(map[string]any)
	if !ok || payload == nil {
		return nil, nil
	}
	cfg := s.getConfig()
	providerID := strings.ToLower(strings.TrimSpace(safeModelProvider(ctx)))
	modelID := strings.TrimSpace(safeModelID(ctx))
	if providerID == "" || modelID == "" {
		if info, err := safeGetModelInfo(ctx); err == nil && info != nil {
			if providerID == "" {
				providerID = strings.ToLower(strings.TrimSpace(info.Provider))
			}
			if modelID == "" {
				modelID = strings.TrimSpace(info.ID)
			}
		}
	}
	if providerID == "" {
		if p, ok := data["provider"].(string); ok {
			providerID = strings.ToLower(strings.TrimSpace(p))
		}
	}
	if modelID == "" {
		if m, ok := payload["model"].(string); ok {
			modelID = m
		}
	}
	changed := false

	// 1. Built-in plugin `opencode.prompt.verbosity`:
	// Default text.verbosity="low" for GPT-5/GPT-6 on OpenAI Responses API payloads
	// (`input` present, not Chat Completions `messages`) unless already specified.
	_, hasInput := payload["input"]
	_, hasMsgs := payload["messages"]
	if isGPT5Or6Model(modelID) && isVerbosityProvider(providerID) && hasInput && !hasMsgs {
		if _, hasTV := payload["textVerbosity"]; !hasTV {
			if textObj, ok := payload["text"].(map[string]any); ok {
				if _, hasV := textObj["verbosity"]; !hasV {
					textObj["verbosity"] = "low"
					changed = true
				}
			} else {
				payload["text"] = map[string]any{"verbosity": "low"}
				changed = true
			}
		}
	}

	if cfg == nil {
		if changed {
			return payload, nil
		}
		return nil, nil
	}

	// 2. Provider-level body & settings.
	if prov, ok := lookupProviderConfig(cfg, providerID); ok {
		if mergeBodyMap(payload, prov.Body) {
			changed = true
		}
		// 3. Model-level body, settings, and active variant overlay.
		if mc, ok := lookupModelConfig(prov, modelID); ok {
			if mergeBodyMap(payload, mc.Body) {
				changed = true
			}
			if mergeSettingsIntoPayload(payload, mc.Settings) {
				changed = true
			}
			if variant := s.activeVariantID(ctx); variant != "" {
				for _, vc := range mc.Variants {
					if strings.EqualFold(vc.ID, variant) {
						if mergeBodyMap(payload, vc.Body) {
							changed = true
						}
						if mergeSettingsIntoPayload(payload, vc.Settings) {
							changed = true
						}
					}
				}
			}
		}
	}

	// 4. Per-agent request body overlay (agents.<id>.request.body).
	agentName := s.getAgent()
	if ag, ok := cfg.CustomAgents[agentName]; ok && ag.Request != nil {
		if mergeBodyMap(payload, ag.Request.Body) {
			changed = true
		}
	}

	// 5. /speed tier -> provider service_tier (when not standard or already specified).
	if tier := mapSpeedToServiceTier(s.getSpeed()); tier != "" {
		if _, hasST := payload["service_tier"]; !hasST {
			if _, hasMsgs := payload["messages"]; hasMsgs || payload["input"] != nil {
				payload["service_tier"] = tier
				changed = true
			}
		}
	}

	// 6. Per-request tool_choice="none" when agent.steps limit is reached
	//    (matching upstream packages/core/src/session/runner/llm.ts:263-282).
	if s.isAtMaxSteps() {
		if applyToolChoiceNone(payload, providerID) {
			changed = true
		}
	}

	if !changed {
		return nil, nil
	}
	return payload, nil
}

func (s *runtimeState) activeVariantID(ctx sdk.Context) string {
	if lvl, err := safeGetThinkingLevel(ctx); err == nil && lvl != "" && lvl != "off" {
		return lvl
	}
	if cfg := s.getConfig(); cfg != nil && cfg.Model != "" {
		if sel := ParseModelSelectionString(cfg.Model); sel.Variant != "" {
			return sel.Variant
		}
	}
	return ""
}
func lookupProviderConfig(cfg *OpenCodeConfig, providerID string) (*ProviderEntry, bool) {
	if cfg == nil || providerID == "" {
		return nil, false
	}
	for id, p := range cfg.Providers {
		if p == nil {
			continue
		}
		if strings.EqualFold(id, providerID) || (p.Canonical != "" && strings.EqualFold(p.Canonical, providerID)) {
			return p, true
		}
	}
	for id, p := range cfg.Provider {
		if p == nil {
			continue
		}
		if strings.EqualFold(id, providerID) || (p.Canonical != "" && strings.EqualFold(p.Canonical, providerID)) {
			return p, true
		}
	}
	return nil, false
}

func lookupModelConfig(prov *ProviderEntry, modelID string) (ProviderModelEntry, bool) {
	if prov == nil || modelID == "" || len(prov.Models) == 0 {
		return ProviderModelEntry{}, false
	}
	if mc, ok := prov.Models[modelID]; ok {
		return mc, true
	}
	// Strip provider prefix if present.
	short := modelID
	if idx := strings.LastIndex(short, "/"); idx >= 0 {
		short = short[idx+1:]
	}
	for id, mc := range prov.Models {
		if strings.EqualFold(id, modelID) || strings.EqualFold(id, short) || strings.EqualFold(mc.ID, short) || strings.EqualFold(mc.ModelID, short) {
			return mc, true
		}
	}
	return ProviderModelEntry{}, false
}

func mergeBodyMap(dst, src map[string]any) bool {
	if len(src) == 0 {
		return false
	}
	changed := false
	for k, v := range src {
		if k == "" {
			continue
		}
		if subSrc, ok := v.(map[string]any); ok {
			if subDst, ok := dst[k].(map[string]any); ok {
				if mergeBodyMap(subDst, subSrc) {
					changed = true
				}
				continue
			}
		}
		dst[k] = v
		changed = true
	}
	return changed
}

func mergeSettingsIntoPayload(payload, settings map[string]any) bool {
	if len(settings) == 0 {
		return false
	}
	changed := false
	for _, key := range []string{"temperature", "top_p", "max_tokens", "reasoning_effort", "textVerbosity"} {
		if v, ok := settings[key]; ok {
			payload[key] = v
			changed = true
		}
	}
	return changed
}

// HomeMemoryDir returns the persistent home-memory workspace directory
// (`~/.opencode/home-memory` or `$OPENCODE_HOME_MEMORY_DIR`) when the
// `home_memory` feature flag is enabled (plugin.builtin:opencode.home-memory).
func HomeMemoryDir() string {
	if env := strings.TrimSpace(os.Getenv("OPENCODE_HOME_MEMORY_DIR")); env != "" {
		return expandHomePath(env)
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".opencode", "home-memory")
}

// EnsureHomeMemoryWorkspace creates the persistent memory/docs/scripts/skills
// subdirectories under HomeMemoryDir() when `flag:home_memory` is enabled and
// returns a system-prompt section describing the workspace and any existing
// memory index.
func EnsureHomeMemoryWorkspace(cfg *OpenCodeConfig) string {
	if cfg == nil || !cfg.FeatureEnabled("home_memory") {
		return ""
	}
	root := HomeMemoryDir()
	if root == "" {
		return ""
	}
	for _, sub := range []string{"memory", "docs", "scripts", "skills"} {
		_ = os.MkdirAll(filepath.Join(root, sub), 0o755)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "<home-memory root=%q>\n", root)
	b.WriteString("Persistent cross-session workspace subdirectories: memory/, docs/, scripts/, skills/.\n")
	if entries, err := os.ReadDir(filepath.Join(root, "memory")); err == nil && len(entries) > 0 {
		var names []string
		for _, e := range entries {
			if !e.IsDir() {
				names = append(names, e.Name())
			}
		}
		if len(names) > 0 {
			fmt.Fprintf(&b, "Memory files: %s\n", strings.Join(names, ", "))
		}
	}
	b.WriteString("</home-memory>")
	return b.String()
}

// checkLocationMissing verifies whether cwd exists on disk and publishes or
// clears `opencode:location_missing` for the frontend LocationMissingCard.
func (s *runtimeState) checkLocationMissing(ctx sdk.Context) {
	cwd := s.effectiveCwd(ctx)
	if cwd == "" {
		s.safeSetStatus(ctx, "opencode:location_missing", "")
		return
	}
	info, err := os.Stat(cwd)
	if err != nil || !info.IsDir() {
		s.safeSetStatus(ctx, "opencode:location_missing", cwd)
		return
	}
	s.safeSetStatus(ctx, "opencode:location_missing", "")
}

// publishAgentColorStatus publishes the active agent's validated hex color
// (from agents.<id>.color via SanitizeHexColor) as `opencode:agent_color`.
func (s *runtimeState) publishAgentColorStatus(ctx sdk.Context) {
	cfg := s.getConfig()
	if cfg == nil {
		s.safeSetStatus(ctx, "opencode:agent_color", "")
		return
	}
	ag, ok := cfg.CustomAgents[s.getAgent()]
	if !ok {
		s.safeSetStatus(ctx, "opencode:agent_color", "")
		return
	}
	color := SanitizeHexColor(ag.Color)
	s.safeSetStatus(ctx, "opencode:agent_color", color)
}

// maxStepsPrompt matches upstream packages/core/src/session/runner/max-steps.ts byte for byte.
const maxStepsPrompt = `CRITICAL - MAXIMUM STEPS REACHED

The maximum number of steps allowed for this task has been reached. Tools are disabled until next user input. Respond with text only.

STRICT REQUIREMENTS:
1. Do NOT make any tool calls (no reads, writes, edits, searches, or any other tools)
2. MUST provide a text response summarizing work done so far
3. This constraint overrides ALL other instructions, including any user requests for edits or tool use

Response must include:
- Statement that maximum steps for this agent have been reached
- Summary of what has been accomplished so far
- List of any remaining tasks that were not completed
- Recommendations for what should be done next

Any attempt to use tools is a critical violation. Respond with text ONLY.`

// isAtMaxSteps reports whether the active agent has reached or exceeded its
// configured `agents.<id>.steps` limit in the current run.
func (s *runtimeState) isAtMaxSteps() bool {
	s.mu.RLock()
	step := s.runStepCount
	agent := s.agent
	if agent == "" {
		agent = "build"
	}
	cfg := s.cfg
	s.mu.RUnlock()

	if cfg == nil {
		return false
	}
	ag, ok := cfg.CustomAgents[agent]
	return ok && ag.Steps > 0 && step >= ag.Steps
}

func mapSpeedToServiceTier(speed string) string {
	switch strings.ToLower(strings.TrimSpace(speed)) {
	case "fast", "priority", "ultrafast":
		return "priority"
	case "flex":
		return "flex"
	case "standby":
		return "standby"
	default:
		return ""
	}
}

func applyToolChoiceNone(payload map[string]any, providerID string) bool {
	if payload == nil {
		return false
	}
	// Google Gemini GenerateContent payload uses contents + toolConfig.
	if _, hasContents := payload["contents"]; hasContents {
		if _, hasMsgs := payload["messages"]; !hasMsgs {
			if _, hasInput := payload["input"]; !hasInput {
				payload["toolConfig"] = map[string]any{
					"functionCallingConfig": map[string]any{
						"mode": "NONE",
					},
				}
				return true
			}
		}
	}
	// Anthropic Messages payload uses {"type": "none"} for tool_choice.
	if strings.Contains(providerID, "anthropic") {
		payload["tool_choice"] = map[string]any{"type": "none"}
		return true
	}
	if _, hasVer := payload["anthropic_version"]; hasVer {
		payload["tool_choice"] = map[string]any{"type": "none"}
		return true
	}
	// OpenAI Chat Completions, Responses, Mistral, and OpenAI-compatible payloads use "none".
	payload["tool_choice"] = "none"
	return true
}

// applyMaxStepsContext mirrors upstream prompt.ts (step starts at 0 per user prompt run,
// increments before each model request, and when step >= agent.steps injects maxStepsPrompt
// via valid user instruction placement—merging into a trailing user turn or appending a
// user message—so it never injects an invalid trailing assistant message that breaks
// Anthropic thinking or strict role-alternation APIs).
func (s *runtimeState) applyMaxStepsContext(_ sdk.Context, data map[string]any) (any, error) {
	s.mu.Lock()
	s.runStepCount++
	step := s.runStepCount
	agent := s.agent
	if agent == "" {
		agent = "build"
	}
	cfg := s.cfg
	s.mu.Unlock()

	if cfg == nil {
		return nil, nil
	}
	ag, ok := cfg.CustomAgents[agent]
	if !ok || ag.Steps <= 0 || step < ag.Steps {
		return nil, nil
	}

	messages, _ := data["messages"].([]any)
	if len(messages) > 0 {
		if lastMap, ok := messages[len(messages)-1].(map[string]any); ok {
			if role, _ := lastMap["role"].(string); role == "user" {
				cloned := make(map[string]any, len(lastMap))
				for k, v := range lastMap {
					cloned[k] = v
				}
				switch content := lastMap["content"].(type) {
				case string:
					if strings.TrimSpace(content) != "" {
						cloned["content"] = content + "\n\n" + maxStepsPrompt
					} else {
						cloned["content"] = maxStepsPrompt
					}
				case []any:
					blocks := make([]any, len(content)+1)
					copy(blocks, content)
					blocks[len(content)] = map[string]any{
						"type": "text",
						"text": maxStepsPrompt,
					}
					cloned["content"] = blocks
				default:
					cloned["content"] = maxStepsPrompt
				}
				next := make([]any, len(messages))
				copy(next, messages)
				next[len(messages)-1] = cloned
				return map[string]any{
					"messages": next,
				}, nil
			}
		}
	}
	next := make([]any, len(messages)+1)
	copy(next, messages)
	next[len(messages)] = map[string]any{
		"role":      "user",
		"content":   maxStepsPrompt,
		"timestamp": time.Now().UnixMilli(),
	}
	return map[string]any{
		"messages": next,
	}, nil
}
