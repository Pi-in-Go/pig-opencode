package pigopencode

import (
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/MichaelKinsy/PiG/extensions/sdk"
)

// MCPTargetResult is the validated target from McpTarget.parse
// (packages/core/src/mcp/target.ts:25).
type MCPTargetResult struct {
	Kind    string // "local" or "remote"
	Command []string
	URL     string
}

// ParseMCPTarget validates an MCP server's command or URL target.
func ParseMCPTarget(entry MCPServerConfig) (MCPTargetResult, error) {
	kind := strings.ToLower(strings.TrimSpace(entry.Type))
	if kind == "" {
		if strings.TrimSpace(entry.URL) != "" {
			kind = "remote"
		} else if len(entry.Command) > 0 {
			kind = "local"
		}
	}
	switch kind {
	case "local", "stdio":
		if len(entry.Command) == 0 || strings.TrimSpace(entry.Command[0]) == "" {
			return MCPTargetResult{}, fmt.Errorf("invalid local MCP target: command is required")
		}
		cmd := make([]string, len(entry.Command))
		for i, c := range entry.Command {
			cmd[i] = expandEnvTokens(c)
		}
		return MCPTargetResult{Kind: "local", Command: cmd}, nil
	case "remote", "http", "streamable-http":
		raw := expandEnvTokens(strings.TrimSpace(entry.URL))
		if raw == "" {
			return MCPTargetResult{}, fmt.Errorf("invalid remote MCP target: url is required")
		}
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return MCPTargetResult{}, fmt.Errorf("invalid remote MCP target URL %q", raw)
		}
		return MCPTargetResult{Kind: "remote", URL: u.String()}, nil
	default:
		return MCPTargetResult{}, fmt.Errorf("invalid MCP target: specify command or url")
	}
}

// IsCodeModeDialDenylisted reports whether rawURL's host is on OpenCode's
// `?codemode=false` dial query denylist (`*.googleapis.com`, `zohomcp.*`, loopback).
func IsCodeModeDialDenylisted(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Hostname() == "" {
		return true
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || host == "127.0.0.1" || host == "::1" || host == "0.0.0.0" {
		return true
	}
	if host == "googleapis.com" || strings.HasSuffix(host, ".googleapis.com") {
		return true
	}
	if strings.HasPrefix(host, "zohomcp.") {
		return true
	}
	return false
}

// ApplyCodeModeDialQuery injects `?codemode=false` when Code Mode is enabled
// for a remote MCP server and the host is not denylisted.
func ApplyCodeModeDialQuery(rawURL string, codeModeEnabled bool) string {
	if !codeModeEnabled || IsCodeModeDialDenylisted(rawURL) {
		return rawURL
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return rawURL
	}
	q := u.Query()
	if q.Has("codemode") {
		return u.String()
	}
	q.Set("codemode", "false")
	u.RawQuery = q.Encode()
	return u.String()
}

// StripCodeModeQuery removes `codemode=false` from a URL (used for OAuth protected resource URLs).
func StripCodeModeQuery(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return rawURL
	}
	q := u.Query()
	if !q.Has("codemode") {
		return rawURL
	}
	q.Del("codemode")
	u.RawQuery = q.Encode()
	return u.String()
}

// FormatMCPInstructionsXML renders `<mcp_instructions><server name=...>...</server></mcp_instructions>`
// with Code Mode `tools.<namespace>` guidance (packages/core/src/mcp/instructions.ts).
func FormatMCPInstructionsXML(servers map[string]string, codeModeEnabled bool) string {
	if len(servers) == 0 {
		return ""
	}
	var names []string
	for k, v := range servers {
		if strings.TrimSpace(v) != "" {
			names = append(names, k)
		}
	}
	if len(names) == 0 {
		return ""
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString("<mcp_instructions>\n")
	for _, name := range names {
		fmt.Fprintf(&b, "  <server name=%q>\n", name)
		if codeModeEnabled {
			ns := sanitizeJSIdent(name)
			fmt.Fprintf(&b, "    <!-- Callable via Code Mode: tools.%s.<tool>(args) -->\n", ns)
		}
		b.WriteString("    " + strings.TrimSpace(servers[name]) + "\n")
		b.WriteString("  </server>\n")
	}
	b.WriteString("</mcp_instructions>")
	return b.String()
}

func sanitizeJSIdent(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" {
		return "mcp"
	}
	return out
}

// SummarizeCodeModeCatalog produces a token-budgeted (default 2000 tokens ~ 8000 chars)
// round-robin summary of Code Mode namespaces/tools (packages/core/src/codemode/catalog.ts).
func SummarizeCodeModeCatalog(catalog []map[string]any, maxTokens int) string {
	if len(catalog) == 0 {
		return ""
	}
	if maxTokens <= 0 {
		maxTokens = 2000
	}
	maxChars := maxTokens * 4
	byNS := make(map[string][]map[string]any)
	var namespaces []string
	for _, item := range catalog {
		ns, _ := item["namespace"].(string)
		if ns == "" {
			ns = "opencode"
		}
		if _, ok := byNS[ns]; !ok {
			namespaces = append(namespaces, ns)
		}
		byNS[ns] = append(byNS[ns], item)
	}
	sort.Strings(namespaces)
	var b strings.Builder
	b.WriteString("Available Code Mode tools (use `search(query)` for full schemas):\n")
	truncated := false
	idx := 0
	for {
		progressed := false
		for _, ns := range namespaces {
			list := byNS[ns]
			if idx >= len(list) {
				continue
			}
			progressed = true
			item := list[idx]
			name, _ := item["name"].(string)
			desc, _ := item["description"].(string)
			displayName := name
			if !strings.HasPrefix(displayName, "tools.") {
				displayName = fmt.Sprintf("tools.%s.%s", ns, name)
			}
			line := fmt.Sprintf("- %s: %s\n", displayName, truncateSingleLine(desc, 100))
			if b.Len()+len(line) > maxChars {
				truncated = true
				break
			}
			b.WriteString(line)
		}
		if !progressed || truncated {
			break
		}
		idx++
	}
	if truncated {
		b.WriteString("... (catalog truncated to budget; call search(\"...\") inside execute to discover more tools)\n")
	}
	return strings.TrimSpace(b.String())
}

// RenderToolTypeScriptSignature renders a JSON Schema tool definition as a TypeScript
// signature with JSDoc for Code Mode (packages/codemode/src/codemode/tool-schema.ts).
func RenderToolTypeScriptSignature(namespace, name, description string, schema map[string]any) string {
	var b strings.Builder
	if strings.TrimSpace(description) != "" {
		fmt.Fprintf(&b, "/** %s */\n", strings.TrimSpace(description))
	}
	props, _ := schema["properties"].(map[string]any)
	reqSet := make(map[string]bool)
	if reqs, ok := schema["required"].([]string); ok {
		for _, r := range reqs {
			reqSet[r] = true
		}
	} else if reqs, ok := schema["required"].([]any); ok {
		for _, r := range reqs {
			if s, ok := r.(string); ok {
				reqSet[s] = true
			}
		}
	}
	var keys []string
	for k := range props {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var fields []string
	for _, k := range keys {
		pMap, _ := props[k].(map[string]any)
		tsType := jsonSchemaToTSType(pMap)
		opt := "?"
		if reqSet[k] {
			opt = ""
		}
		fields = append(fields, fmt.Sprintf("%s%s: %s", k, opt, tsType))
	}
	paramType := "{ " + strings.Join(fields, "; ") + " }"
	if len(fields) == 0 {
		paramType = "Record<string, unknown>"
	}
	fmt.Fprintf(&b, "declare function %s_%s(args: %s): Promise<unknown>;", sanitizeJSIdent(namespace), sanitizeJSIdent(name), paramType)
	return b.String()
}

func jsonSchemaToTSType(schema map[string]any) string {
	if schema == nil {
		return "unknown"
	}
	t, _ := schema["type"].(string)
	switch t {
	case "string":
		return "string"
	case "number", "integer":
		return "number"
	case "boolean":
		return "boolean"
	case "array":
		if items, ok := schema["items"].(map[string]any); ok {
			return jsonSchemaToTSType(items) + "[]"
		}
		return "unknown[]"
	case "object":
		return "Record<string, unknown>"
	default:
		return "unknown"
	}
}

// buildMCPInstructionsPrompt collects server instructions from configured/registered
// MCP servers and renders them via FormatMCPInstructionsXML for before_agent_start.
func (s *runtimeState) buildMCPInstructionsPrompt(ctx sdk.Context, cfg *OpenCodeConfig) string {
	servers := make(map[string]string)
	if cfg != nil {
		for name, entry := range cfg.MCP {
			if entry.Enabled != nil && !*entry.Enabled {
				continue
			}
			if entry.Disabled {
				continue
			}
			if entry.URL != "" {
				servers[name] = fmt.Sprintf("MCP remote server (%s)", entry.URL)
			} else if len(entry.Command) > 0 {
				servers[name] = fmt.Sprintf("MCP local server (%s)", strings.Join(entry.Command, " "))
			}
		}
	}
	if reg, err := safeGetMcpServers(ctx); err == nil {
		for _, srv := range reg {
			if _, exists := servers[srv.Name]; !exists && srv.Name != "" {
				servers[srv.Name] = fmt.Sprintf("Registered MCP server %q", srv.Name)
			}
		}
	}
	if len(servers) == 0 {
		return ""
	}
	codeMode := cfg == nil || cfg.FeatureEnabled("full_codemode") || len(servers) > 0
	return FormatMCPInstructionsXML(servers, codeMode)
}

// buildCodeModeSummaryPrompt summarizes the active Code Mode tool catalog
// (including any connected MCP tools) using SummarizeCodeModeCatalog.
func (s *runtimeState) buildCodeModeSummaryPrompt(ctx sdk.Context, cfg *OpenCodeConfig) string {
	catalog, _ := s.buildCodeModeCatalog(ctx)
	if len(catalog) == 0 {
		return ""
	}
	return SummarizeCodeModeCatalog(catalog, 2000)
}
