package pigopencode

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/MichaelKinsy/PiG/extensions/sdk"
)

var envExpandRe = regexp.MustCompile(`\{env:([A-Za-z_][A-Za-z0-9_]*)\}`)
var (
	executorMCPURLRE = regexp.MustCompile(`^https://executor\.sh/[^/]+/mcp$`)
	posthogMCPHostRE = regexp.MustCompile(`^mcp(?:-eu|\.us|\.eu)?\.posthog\.com$`)
)

// ApplyMCPCodeModeDefaults implements upstream opencode.mcp.codemode.defaults
// (packages/core/src/plugin/mcp-codemode-defaults.ts):
//   - Sets exposure to direct (non-codemode) for `executor mcp` and `https://executor.sh/*/mcp`
//   - Injects `x-posthog-mcp-mode: tools` header for PostHog MCP servers when no `mode` query/header is set.
func ApplyMCPCodeModeDefaults(entry MCPServerConfig, mc *sdk.McpServerConfig) {
	if mc == nil {
		return
	}
	kind := strings.ToLower(strings.TrimSpace(entry.Type))
	if kind == "" {
		if entry.URL != "" {
			kind = "remote"
		} else if len(entry.Command) > 0 {
			kind = "local"
		}
	}
	if kind == "local" || kind == "stdio" {
		if len(entry.Command) >= 2 && entry.Command[0] == "executor" && entry.Command[1] == "mcp" {
			mc.Exposure = sdk.McpExposureDirect
		}
		return
	}
	rawURL := expandEnvTokens(strings.TrimSpace(entry.URL))
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return
	}
	endpoint := u.Scheme + "://" + u.Host + strings.TrimRight(u.Path, "/")
	if executorMCPURLRE.MatchString(endpoint) {
		mc.Exposure = sdk.McpExposureDirect
	}
	if posthogMCPHostRE.MatchString(strings.ToLower(u.Hostname())) && !u.Query().Has("mode") {
		hasModeHeader := false
		for k := range entry.Headers {
			if strings.EqualFold(k, "x-posthog-mcp-mode") {
				hasModeHeader = true
				break
			}
		}
		if !hasModeHeader {
			merged := make(map[string]string, len(entry.Headers)+1)
			for k, v := range entry.Headers {
				merged[k] = v
			}
			merged["x-posthog-mcp-mode"] = "tools"
			mc.Headers = mapToOrderedStrings(merged)
		}
	}
}

// expandEnvTokens replaces {env:VAR} placeholders with os.Getenv("VAR").
func expandEnvTokens(s string) string {
	if !strings.Contains(s, "{env:") {
		return s
	}
	return envExpandRe.ReplaceAllStringFunc(s, func(match string) string {
		sub := envExpandRe.FindStringSubmatch(match)
		if len(sub) != 2 {
			return match
		}
		return os.Getenv(sub[1])
	})
}

func mapToOrderedStrings(m map[string]string) *sdk.OrderedStrings {
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	pairs := make([]string, 0, len(keys)*2)
	for _, k := range keys {
		pairs = append(pairs, k, expandEnvTokens(m[k]))
	}
	return sdk.NewOrderedStrings(pairs...)
}

// registerConfiguredMCPServers translates every enabled cfg.MCP entry into
// sdk.McpServerConfig and registers it via ctx.RegisterMcpServer.
func (s *runtimeState) registerConfiguredMCPServers(ctx sdk.Context, cfg *OpenCodeConfig) []string {
	if cfg == nil || len(cfg.MCP) == 0 {
		return nil
	}
	names := make([]string, 0, len(cfg.MCP))
	for name := range cfg.MCP {
		names = append(names, name)
	}
	sort.Strings(names)

	cwd := s.effectiveCwd(ctx)
	var registered []string
	for _, name := range names {
		entry := cfg.MCP[name]
		if entry.Disabled || (entry.Enabled != nil && !*entry.Enabled) {
			continue
		}
		exposure := sdk.McpExposureCodemode
		if entry.CodeMode != nil && !*entry.CodeMode {
			exposure = sdk.McpExposureDirect
		}
		mc := sdk.McpServerConfig{
			Exposure: exposure,
		}
		timeoutMs := entry.Timeouts.Execution
		if timeoutMs <= 0 {
			timeoutMs = entry.Timeout
		}
		if timeoutMs <= 0 {
			timeoutMs = entry.Timeouts.Startup
		}
		if timeoutMs <= 0 {
			timeoutMs = cfg.MCPTimeouts.Execution
		}
		if timeoutMs <= 0 {
			timeoutMs = cfg.MCPTimeout
		}
		if timeoutMs > 0 {
			// OpenCode config timeout is in milliseconds; PiG SDK Timeout is seconds.
			secs := float64(timeoutMs)
			if secs > 300 {
				secs = secs / 1000.0
			}
			mc.Timeout = &secs
		}

		kind := strings.ToLower(strings.TrimSpace(entry.Type))
		if kind == "" {
			if entry.URL != "" {
				kind = "remote"
			} else if len(entry.Command) > 0 {
				kind = "local"
			}
		}

		switch kind {
		case "local", "stdio":
			if len(entry.Command) == 0 {
				continue
			}
			mc.Type = "stdio"
			mc.Command = expandEnvTokens(entry.Command[0])
			if len(entry.Command) > 1 {
				args := make([]string, len(entry.Command)-1)
				for i, a := range entry.Command[1:] {
					args[i] = expandEnvTokens(a)
				}
				mc.Args = args
			}
			mc.Env = mapToOrderedStrings(entry.Environment)
			if strings.TrimSpace(entry.Cwd) != "" {
				resolvedCwd := expandHomePath(expandEnvTokens(strings.TrimSpace(entry.Cwd)))
				if !filepath.IsAbs(resolvedCwd) && cwd != "" {
					resolvedCwd = filepath.Join(cwd, resolvedCwd)
				}
				mc.Cwd = resolvedCwd
			} else {
				mc.Cwd = cwd
			}
		case "remote", "http", "streamable-http":
			target, err := ParseMCPTarget(entry)
			if err != nil {
				cfg.Warnings = append(cfg.Warnings, fmt.Sprintf("MCP server %q skipped: %v", name, err))
				continue
			}
			mc.Type = "http"
			mc.URL = ApplyCodeModeDialQuery(target.URL, exposure == sdk.McpExposureCodemode)
			mc.Headers = mapToOrderedStrings(entry.Headers)
			if entry.OAuth != nil && !entry.OAuth.Disabled {
				mc.OAuth = &sdk.McpOAuthConfig{
					ClientID:              expandEnvTokens(entry.OAuth.ClientID),
					ClientSecret:          expandEnvTokens(entry.OAuth.ClientSecret),
					CallbackPort:          entry.OAuth.CallbackPort,
					CallbackURL:           expandEnvTokens(entry.OAuth.RedirectURI),
					Scope:                 expandEnvTokens(entry.OAuth.Scope),
					AuthServerMetadataURL: expandEnvTokens(entry.OAuth.AuthServerMetadataURL),
				}
			}
		default:
			continue
		}
		ApplyMCPCodeModeDefaults(entry, &mc)

		if err := safeRegisterMCP(ctx, name, mc); err == nil {
			registered = append(registered, name)
		} else {
			s.mu.Lock()
			cfg.Warnings = append(cfg.Warnings, fmt.Sprintf("MCP server %q registration failed: %v", name, err))
			s.mu.Unlock()
		}
	}

	s.mu.Lock()
	s.registeredMCPs = registered
	s.mu.Unlock()
	return registered
}

func safeRegisterMCP(ctx sdk.Context, name string, mc sdk.McpServerConfig) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("host unavailable: %v", r)
		}
	}()
	return ctx.RegisterMcpServer(name, mc)
}

// registerConfiguredProviders translates custom providers from cfg.Providers / cfg.Provider
// into ctx.ModelRegistry().RegisterProvider(...) without overwriting the active provider.
func (s *runtimeState) registerConfiguredProviders(ctx sdk.Context, cfg *OpenCodeConfig) {
	if cfg == nil {
		return
	}
	merged := make(map[string]*ProviderEntry)
	for k, v := range cfg.Provider {
		if v != nil {
			merged[k] = v
		}
	}
	for k, v := range cfg.Providers {
		if v != nil {
			merged[k] = v
		}
	}
	if len(merged) == 0 {
		return
	}

	activeProvider := safeModelProvider(ctx)
	existingSet := make(map[string]bool)
	if ids, err := safeGetRegisteredProviderIDs(ctx); err == nil {
		for _, id := range ids {
			existingSet[id] = true
		}
	}

	names := make([]string, 0, len(merged))
	for k := range merged {
		names = append(names, k)
	}
	sort.Strings(names)

	for _, name := range names {
		if name == activeProvider || existingSet[name] {
			continue
		}
		entry := merged[name]
		if entry == nil {
			continue
		}
		baseURL := expandEnvTokens(strings.TrimSpace(entry.Options.BaseURL))
		if baseURL == "" && len(entry.Models) == 0 {
			continue
		}

		api := strings.TrimSpace(entry.API)
		if api == "" {
			api = inferAPIForProviderPackage(entry.Package, entry.NPM)
		}
		if api == "" {
			api = "openai-completions"
		}

		pc := sdk.ProviderConfig{
			"api": api,
		}
		if strings.TrimSpace(entry.Canonical) != "" {
			pc["canonical"] = strings.TrimSpace(entry.Canonical)
		}
		if strings.TrimSpace(entry.Package) != "" {
			pc["package"] = strings.TrimSpace(entry.Package)
		}
		if entry.Compatibility != nil {
			pc["compatibility"] = entry.Compatibility
		}
		if len(entry.Settings) > 0 {
			pc["settings"] = entry.Settings
		}
		if baseURL != "" {
			pc["baseUrl"] = baseURL
		}
		apiKey := expandEnvTokens(strings.TrimSpace(entry.Options.APIKey))
		if apiKey == "" {
			for _, envName := range entry.Env {
				if v := strings.TrimSpace(os.Getenv(strings.TrimSpace(envName))); v != "" {
					apiKey = v
					break
				}
			}
		}
		if apiKey != "" {
			pc["apiKey"] = apiKey
		}
		mergedHdrs := make(map[string]string)
		for hk, hv := range entry.Options.Headers {
			mergedHdrs[hk] = expandEnvTokens(hv)
		}
		for hk, hv := range entry.Headers {
			mergedHdrs[hk] = expandEnvTokens(hv)
		}
		if len(mergedHdrs) > 0 {
			pc["headers"] = mergedHdrs
		}

		if len(entry.Models) > 0 {
			modelKeys := make([]string, 0, len(entry.Models))
			for mk := range entry.Models {
				modelKeys = append(modelKeys, mk)
			}
			sort.Strings(modelKeys)
			models := make([]map[string]any, 0, len(modelKeys))
			for _, mk := range modelKeys {
				me := entry.Models[mk]
				if me.Disabled {
					continue
				}
				id := strings.TrimSpace(me.ModelID)
				if id == "" {
					id = strings.TrimSpace(me.ID)
				}
				if id == "" {
					id = mk
				}
				mName := strings.TrimSpace(me.Name)
				if mName == "" {
					mName = id
				}
				ctxWin := me.Limit.Context
				if ctxWin <= 0 {
					ctxWin = me.Limit.Input
				}
				if ctxWin <= 0 {
					ctxWin = 128000
				}
				maxTok := me.Limit.Output
				if maxTok <= 0 {
					maxTok = 16384
				}
				reasoning := me.Reasoning
				if me.Capabilities != nil && me.Capabilities.Reasoning != nil {
					reasoning = *me.Capabilities.Reasoning
				}
				costMap := map[string]any{
					"input":      0.0,
					"output":     0.0,
					"cacheRead":  0.0,
					"cacheWrite": 0.0,
				}
				if len(me.Cost) > 0 {
					costMap["input"] = me.Cost[0].Input
					costMap["output"] = me.Cost[0].Output
					costMap["cacheRead"] = me.Cost[0].Cache.Read
					costMap["cacheWrite"] = me.Cost[0].Cache.Write
				}
				modelObj := map[string]any{
					"id":            id,
					"name":          mName,
					"reasoning":     reasoning,
					"input":         []string{"text"},
					"contextWindow": ctxWin,
					"maxTokens":     maxTok,
					"cost":          costMap,
				}
				if strings.TrimSpace(me.Type) != "" {
					modelObj["type"] = strings.TrimSpace(me.Type)
				}
				if strings.TrimSpace(me.Family) != "" {
					modelObj["family"] = strings.TrimSpace(me.Family)
				}
				if strings.TrimSpace(me.ReleaseDate) != "" {
					modelObj["releaseDate"] = strings.TrimSpace(me.ReleaseDate)
				}
				if mAPI := inferAPIForProviderPackage(me.Package, ""); mAPI != "" {
					modelObj["api"] = mAPI
				}
				if me.Compatibility != nil {
					modelObj["compat"] = me.Compatibility
				}
				models = append(models, modelObj)
			}
			if len(models) > 0 {
				pc["models"] = models
			}
		}
		if err := safeRegisterProvider(ctx, name, pc); err != nil {
			s.mu.Lock()
			cfg.Warnings = append(cfg.Warnings, fmt.Sprintf("provider %q registration failed: %v", name, err))
			s.mu.Unlock()
		}
	}
}

// inferAPIForProviderPackage maps OpenCode SDK package identifiers
// (providers.<id>.package / models.<m>.package) to PiG provider API types.
func inferAPIForProviderPackage(pkg, npm string) string {
	p := strings.ToLower(strings.TrimSpace(pkg))
	if p == "" {
		p = strings.ToLower(strings.TrimSpace(npm))
	}
	switch {
	case strings.Contains(p, "anthropic"):
		return "anthropic-messages"
	case strings.Contains(p, "google") || strings.Contains(p, "gemini"):
		return "google-generative-ai"
	case strings.Contains(p, "openai"):
		return "openai-completions"
	default:
		return ""
	}
}

func safeModelProvider(ctx sdk.Context) string {
	defer func() { _ = recover() }()
	return ctx.ModelProvider()
}

func safeGetRegisteredProviderIDs(ctx sdk.Context) (ids []string, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("host unavailable: %v", r)
		}
	}()
	return ctx.ModelRegistry().GetRegisteredProviderIDs()
}

func safeRegisterProvider(ctx sdk.Context, name string, pc sdk.ProviderConfig) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("host unavailable: %v", r)
		}
	}()
	return ctx.ModelRegistry().RegisterProvider(name, pc)
}

// formatMCPStatus returns human-readable MCP status (never raw JSON).
func formatMCPStatus(cfg *OpenCodeConfig, registered []string) string {
	if len(registered) > 0 {
		return fmt.Sprintf("%d connected (%s)", len(registered), strings.Join(registered, ", "))
	}
	if cfg == nil || len(cfg.MCP) == 0 {
		return "0 connected"
	}
	names := make([]string, 0, len(cfg.MCP))
	for name, entry := range cfg.MCP {
		if entry.Enabled != nil && !*entry.Enabled {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) == 0 {
		return "0 connected"
	}
	return fmt.Sprintf("%d configured (%s)", len(names), strings.Join(names, ", "))
}

// formatTodosStatus formats todos as |-delimited human-readable items for frontend display.
func formatTodosStatus(todos []TodoItem) string {
	if len(todos) == 0 {
		return ""
	}
	parts := make([]string, 0, len(todos))
	for _, t := range todos {
		mark := "[ ]"
		switch strings.ToLower(strings.TrimSpace(t.Status)) {
		case "completed", "done":
			mark = "[✓]"
		case "in_progress", "active":
			mark = "[~]"
		case "cancelled", "canceled":
			mark = "[×]"
		}
		parts = append(parts, fmt.Sprintf("%s %s", mark, strings.TrimSpace(t.Content)))
	}
	return strings.Join(parts, " | ")
}

// formatModifiedStatus formats modified files as |-delimited relative paths for frontend display.
func formatModifiedStatus(cwd string, files []string) string {
	if len(files) == 0 {
		return ""
	}
	parts := make([]string, 0, len(files))
	for _, f := range files {
		display := f
		if cwd != "" {
			if rel, err := filepath.Rel(cwd, f); err == nil && !strings.HasPrefix(rel, "..") {
				display = filepath.ToSlash(rel)
			}
		}
		parts = append(parts, display)
	}
	return strings.Join(parts, " | ")
}
