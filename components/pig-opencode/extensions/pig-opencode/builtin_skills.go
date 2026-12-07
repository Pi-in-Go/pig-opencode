package pigopencode

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

//go:embed skills/opencode.md
var builtinSkillOpenCodeMD string

//go:embed skills/opencode-api.md
var builtinSkillOpenCodeAPIMD string

//go:embed skills/report.md
var builtinSkillReportMD string

const (
	builtinSkillOpenCodeDescription = "Use this skill for any question about OpenCode itself, including how OpenCode works, using or configuring it, migrating from V1 to V2, troubleshooting it, developing plugins or integrations, using the OpenCode SDK, clients, server, or API, and contributing to the OpenCode codebase. Also use it for OpenCode agents, commands, skills, tools, permissions, MCP servers, providers, models, themes, keybinds, formatters, the CLI, TUI, desktop app, and web app."
	builtinSkillReportDescription   = "Use when the user wants to report an opencode issue or bug. Collect standard diagnostics, add user-specific reproduction context, and publish the issue with GitHub CLI."
)

// RegisterBuiltinSkills populates the built-in `opencode` and `report` skills
// matching upstream packages/core/src/plugin/skill.ts unless already overridden
// by a user/workspace skill with the same name.
func RegisterBuiltinSkills(cfg *OpenCodeConfig) {
	if cfg == nil {
		return
	}
	if cfg.DiscoveredSkills == nil {
		cfg.DiscoveredSkills = make(map[string]SkillDef)
	}
	if _, exists := cfg.DiscoveredSkills["opencode"]; !exists {
		content := strings.TrimSpace(builtinSkillOpenCodeMD)
		if envTruthy("OPENCODE_ENABLE_OPENCODE_API") {
			if idx := strings.Index(content, "## [API]"); idx >= 0 {
				nextSec := strings.Index(content[idx+8:], "\n## ")
				if nextSec >= 0 {
					content = content[:idx] + strings.TrimSpace(builtinSkillOpenCodeAPIMD) + content[idx+8+nextSec:]
				} else {
					content = content[:idx] + strings.TrimSpace(builtinSkillOpenCodeAPIMD)
				}
			}
		}
		cfg.DiscoveredSkills["opencode"] = SkillDef{
			Name:        "opencode",
			Description: builtinSkillOpenCodeDescription,
			Content:     content,
			SourcePath:  "skill://opencode/SKILL.md",
		}
	}
	if _, exists := cfg.DiscoveredSkills["report"]; !exists {
		cfg.DiscoveredSkills["report"] = SkillDef{
			Name:        "report",
			Description: builtinSkillReportDescription,
			Content:     buildReportSkillContent(cfg),
			SourcePath:  "skill://report/SKILL.md",
		}
	}
}

func buildReportSkillContent(cfg *OpenCodeConfig) string {
	var plugins []string
	if cfg != nil {
		seen := make(map[string]bool)
		for _, p := range append(append([]string{}, cfg.Plugin...), cfg.Plugins...) {
			p = strings.TrimSpace(p)
			if p != "" && !seen[p] {
				seen[p] = true
				plugins = append(plugins, p)
			}
		}
		sort.Strings(plugins)
	}
	pluginLine := "None found in config"
	if len(plugins) > 0 {
		pluginLine = strings.Join(plugins, ", ")
	}
	var termParts []string
	if v := os.Getenv("TERM_PROGRAM"); v != "" {
		termParts = append(termParts, "TERM_PROGRAM="+v)
	}
	if v := os.Getenv("TERM"); v != "" {
		termParts = append(termParts, "TERM="+v)
	}
	if v := os.Getenv("COLORTERM"); v != "" {
		termParts = append(termParts, "COLORTERM="+v)
	}
	termLine := "Unavailable: terminal environment variables are not set"
	if len(termParts) > 0 {
		termLine = strings.Join(termParts, ", ")
	}
	shellLine := os.Getenv("SHELL")
	if shellLine == "" {
		shellLine = os.Getenv("ComSpec")
	}
	if shellLine == "" {
		shellLine = os.Getenv("COMSPEC")
	}
	if shellLine == "" {
		shellLine = "Unavailable: shell environment variable is not set"
	}
	emulated := ""
	if runtime.GOOS == "windows" && runtime.GOARCH == "amd64" && strings.HasPrefix(os.Getenv("PROCESSOR_IDENTIFIER"), "ARM") {
		emulated = ", emulated on ARM64"
	}
	logDir := filepath.Join(opencodeDataDir(), "log")
	return strings.Join([]string{
		strings.TrimSpace(builtinSkillReportMD),
		"",
		"## Runtime Diagnostics Snapshot",
		"",
		"These values were captured when the built-in report skill was registered. Verify them before publishing.",
		"",
		"- opencode version: 0.2.0 (upstream parity v2.4.3)",
		"- install/channel: pig-opencode",
		fmt.Sprintf("- OS: %s (%s %s%s)", runtime.GOOS, runtime.GOOS, runtime.GOARCH, emulated),
		fmt.Sprintf("- Terminal: %s", termLine),
		fmt.Sprintf("- Shell: %s", shellLine),
		fmt.Sprintf("- Active plugins: %s", pluginLine),
		fmt.Sprintf("- Log directory: %s", logDir),
	}, "\n")
}
