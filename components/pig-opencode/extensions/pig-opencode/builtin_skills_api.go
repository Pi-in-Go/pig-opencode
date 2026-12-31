package pigopencode

import (
	"fmt"
	"sort"
	"strings"
)

// apiEndpointDoc describes one OpenCode HTTP API endpoint in skill://opencode/api/*.md.
type apiEndpointDoc struct {
	Method       string
	Path         string
	Summary      string
	Experimental bool
}

// apiGroupDoc describes one of the 33 OpenCode API reference groups.
type apiGroupDoc struct {
	URI       string
	Title     string
	Endpoints []apiEndpointDoc
}

var openCodeAPIGroups = []apiGroupDoc{
	{
		URI:   "skill://opencode/api/agent.md",
		Title: "Agent",
		Endpoints: []apiEndpointDoc{
			{Method: "GET", Path: "/api/agent", Summary: "List agents"},
			{Method: "GET", Path: "/api/agent/{agentID}", Summary: "Get agent"},
		},
	},
	{
		URI:   "skill://opencode/api/automation.md",
		Title: "Automation",
		Endpoints: []apiEndpointDoc{
			{Method: "GET", Path: "/api/experimental/automation", Summary: "List automations", Experimental: true},
			{Method: "POST", Path: "/api/experimental/automation", Summary: "Create automation", Experimental: true},
			{Method: "GET", Path: "/api/experimental/automation/{automationID}", Summary: "Get automation", Experimental: true},
			{Method: "DELETE", Path: "/api/experimental/automation/{automationID}", Summary: "Delete automation", Experimental: true},
			{Method: "POST", Path: "/api/experimental/automation/{automationID}/pause", Summary: "Pause automation", Experimental: true},
			{Method: "POST", Path: "/api/experimental/automation/{automationID}/resume", Summary: "Resume automation", Experimental: true},
		},
	},
	{
		URI:   "skill://opencode/api/blob.md",
		Title: "Blob",
		Endpoints: []apiEndpointDoc{
			{Method: "GET", Path: "/api/experimental/blob/{id}", Summary: "Read a blob", Experimental: true},
		},
	},
	{
		URI:   "skill://opencode/api/command.md",
		Title: "Command",
		Endpoints: []apiEndpointDoc{
			{Method: "GET", Path: "/api/command", Summary: "List commands"},
		},
	},
	{
		URI:   "skill://opencode/api/form.md",
		Title: "Form",
		Endpoints: []apiEndpointDoc{
			{Method: "GET", Path: "/api/form", Summary: "List pending forms"},
		},
	},
	{
		URI:   "skill://opencode/api/generate.md",
		Title: "Generate",
		Endpoints: []apiEndpointDoc{
			{Method: "POST", Path: "/api/experimental/generate/text", Summary: "Generate text", Experimental: true},
			{Method: "POST", Path: "/api/experimental/generate/image", Summary: "Generate images", Experimental: true},
			{Method: "POST", Path: "/api/experimental/generate/video", Summary: "Create a video generation", Experimental: true},
			{Method: "GET", Path: "/api/experimental/generate/video/{id}", Summary: "Read a video generation", Experimental: true},
			{Method: "POST", Path: "/api/experimental/generate/decisions", Summary: "Generate decisions", Experimental: true},
		},
	},
	{
		URI:   "skill://opencode/api/info.md",
		Title: "Info",
		Endpoints: []apiEndpointDoc{
			{Method: "GET", Path: "/api/info", Summary: "Get server info"},
		},
	},
	{
		URI:   "skill://opencode/api/location.md",
		Title: "Location",
		Endpoints: []apiEndpointDoc{
			{Method: "GET", Path: "/api/location", Summary: "Get location"},
			{Method: "POST", Path: "/api/location/reload", Summary: "Reload configuration"},
		},
	},
	{
		URI:   "skill://opencode/api/model.md",
		Title: "Model",
		Endpoints: []apiEndpointDoc{
			{Method: "GET", Path: "/api/model", Summary: "List models"},
			{Method: "GET", Path: "/api/model/default", Summary: "Get default model"},
		},
	},
	{
		URI:   "skill://opencode/api/permission.md",
		Title: "Permission",
		Endpoints: []apiEndpointDoc{
			{Method: "GET", Path: "/api/permission/request", Summary: "List pending permission requests"},
		},
	},
	{
		URI:   "skill://opencode/api/project.md",
		Title: "Project",
		Endpoints: []apiEndpointDoc{
			{Method: "GET", Path: "/api/project", Summary: "List projects"},
			{Method: "PATCH", Path: "/api/project/{projectID}", Summary: "Update project"},
		},
	},
	{
		URI:   "skill://opencode/api/provider.md",
		Title: "Provider",
		Endpoints: []apiEndpointDoc{
			{Method: "GET", Path: "/api/provider", Summary: "List providers"},
			{Method: "GET", Path: "/api/provider/{providerID}", Summary: "Get provider"},
		},
	},
	{
		URI:   "skill://opencode/api/session/index.md",
		Title: "Session",
		Endpoints: []apiEndpointDoc{
			{Method: "GET", Path: "/api/session", Summary: "List sessions"},
			{Method: "POST", Path: "/api/session", Summary: "Create session"},
			{Method: "GET", Path: "/api/session/{sessionID}", Summary: "Get session"},
			{Method: "PATCH", Path: "/api/session/{sessionID}", Summary: "Update session"},
		},
	},
	{
		URI:   "skill://opencode/api/session/active.md",
		Title: "Session Active",
		Endpoints: []apiEndpointDoc{
			{Method: "GET", Path: "/api/session/active", Summary: "List active sessions"},
		},
	},
	{
		URI:   "skill://opencode/api/session/agent.md",
		Title: "Session Agent",
		Endpoints: []apiEndpointDoc{
			{Method: "POST", Path: "/api/session/{sessionID}/agent", Summary: "Switch session agent"},
		},
	},
	{
		URI:   "skill://opencode/api/session/command.md",
		Title: "Session Command",
		Endpoints: []apiEndpointDoc{
			{Method: "POST", Path: "/api/session/{sessionID}/command", Summary: "Run command"},
		},
	},
	{
		URI:   "skill://opencode/api/session/compact.md",
		Title: "Session Compact",
		Endpoints: []apiEndpointDoc{
			{Method: "POST", Path: "/api/session/{sessionID}/compact", Summary: "Compact session"},
		},
	},
	{
		URI:   "skill://opencode/api/session/context.md",
		Title: "Session Context",
		Endpoints: []apiEndpointDoc{
			{Method: "GET", Path: "/api/session/{sessionID}/context", Summary: "Get session context"},
		},
	},
	{
		URI:   "skill://opencode/api/session/diff.md",
		Title: "Session Diff",
		Endpoints: []apiEndpointDoc{
			{Method: "GET", Path: "/api/session/{sessionID}/diff", Summary: "Diff session turns"},
		},
	},
	{
		URI:   "skill://opencode/api/session/fork.md",
		Title: "Session Fork",
		Endpoints: []apiEndpointDoc{
			{Method: "POST", Path: "/api/session/{sessionID}/fork", Summary: "Fork session"},
		},
	},
	{
		URI:   "skill://opencode/api/session/form.md",
		Title: "Session Form",
		Endpoints: []apiEndpointDoc{
			{Method: "GET", Path: "/api/session/{sessionID}/form", Summary: "List session forms"},
			{Method: "GET", Path: "/api/session/{sessionID}/form/{formID}", Summary: "Get session form"},
			{Method: "POST", Path: "/api/session/{sessionID}/form/{formID}/reply", Summary: "Reply to form"},
		},
	},
	{
		URI:   "skill://opencode/api/session/generate.md",
		Title: "Session Generate",
		Endpoints: []apiEndpointDoc{
			{Method: "POST", Path: "/api/session/{sessionID}/generate", Summary: "Generate text from session context"},
		},
	},
	{
		URI:   "skill://opencode/api/session/inbox.md",
		Title: "Session Inbox",
		Endpoints: []apiEndpointDoc{
			{Method: "GET", Path: "/api/session/{sessionID}/inbox", Summary: "List session inbox"},
			{Method: "PATCH", Path: "/api/session/{sessionID}/inbox/{inboxID}", Summary: "Update inbox item"},
			{Method: "DELETE", Path: "/api/session/{sessionID}/inbox/{inboxID}", Summary: "Cancel inbox input"},
		},
	},
	{
		URI:   "skill://opencode/api/session/interrupt.md",
		Title: "Session Interrupt",
		Endpoints: []apiEndpointDoc{
			{Method: "POST", Path: "/api/session/{sessionID}/interrupt", Summary: "Interrupt session execution"},
		},
	},
	{
		URI:   "skill://opencode/api/session/message.md",
		Title: "Session Message",
		Endpoints: []apiEndpointDoc{
			{Method: "GET", Path: "/api/session/{sessionID}/message/{messageID}", Summary: "Get session message"},
			{Method: "GET", Path: "/api/session/{sessionID}/message", Summary: "Get session messages"},
		},
	},
	{
		URI:   "skill://opencode/api/session/model.md",
		Title: "Session Model",
		Endpoints: []apiEndpointDoc{
			{Method: "POST", Path: "/api/session/{sessionID}/model", Summary: "Switch session model"},
		},
	},
	{
		URI:   "skill://opencode/api/session/permission.md",
		Title: "Session Permission",
		Endpoints: []apiEndpointDoc{
			{Method: "GET", Path: "/api/session/{sessionID}/permission", Summary: "List session permission requests"},
			{Method: "GET", Path: "/api/session/{sessionID}/permission/{requestID}", Summary: "Get permission request"},
		},
	},
	{
		URI:   "skill://opencode/api/session/prompt.md",
		Title: "Session Prompt",
		Endpoints: []apiEndpointDoc{
			{Method: "POST", Path: "/api/session/{sessionID}/prompt", Summary: "Send message"},
		},
	},
	{
		URI:   "skill://opencode/api/session/synthetic.md",
		Title: "Session Synthetic",
		Endpoints: []apiEndpointDoc{
			{Method: "POST", Path: "/api/session/{sessionID}/synthetic", Summary: "Add synthetic message"},
		},
	},
	{
		URI:   "skill://opencode/api/session/wait.md",
		Title: "Session Wait",
		Endpoints: []apiEndpointDoc{
			{Method: "POST", Path: "/api/experimental/session/{sessionID}/wait", Summary: "Wait for session", Experimental: true},
		},
	},
	{
		URI:   "skill://opencode/api/skill.md",
		Title: "Skill",
		Endpoints: []apiEndpointDoc{
			{Method: "GET", Path: "/api/skill", Summary: "List skills"},
		},
	},
	{
		URI:   "skill://opencode/api/vcs.md",
		Title: "VCS",
		Endpoints: []apiEndpointDoc{
			{Method: "POST", Path: "/api/vcs/init", Summary: "Initialize VCS repository"},
			{Method: "GET", Path: "/api/vcs", Summary: "VCS info"},
			{Method: "GET", Path: "/api/vcs/base", Summary: "VCS review base"},
			{Method: "GET", Path: "/api/vcs/status", Summary: "VCS status"},
			{Method: "GET", Path: "/api/vcs/branch", Summary: "VCS branches"},
			{Method: "GET", Path: "/api/vcs/diff", Summary: "VCS diff"},
		},
	},
	{
		URI:   "skill://opencode/api/worktree.md",
		Title: "Worktree",
		Endpoints: []apiEndpointDoc{
			{Method: "GET", Path: "/api/worktree", Summary: "List worktrees"},
			{Method: "POST", Path: "/api/worktree", Summary: "Create worktree"},
			{Method: "DELETE", Path: "/api/worktree", Summary: "Remove worktree"},
			{Method: "POST", Path: "/api/worktree/refresh", Summary: "Refresh worktrees"},
		},
	},
}

// BuiltinSkillVirtualFiles returns the virtual file registry for `skill://opencode/api.md`
// and all 33 `skill://opencode/api/*.md` reference groups (64 endpoints total), plus
// `skill://opencode/SKILL.md` and `skill://report/SKILL.md`.
func BuiltinSkillVirtualFiles(cfg *OpenCodeConfig) map[string]string {
	files := make(map[string]string, len(openCodeAPIGroups)+3)
	if cfg != nil {
		if sk, ok := cfg.DiscoveredSkills["opencode"]; ok {
			files["skill://opencode/SKILL.md"] = sk.Content
		}
		if sk, ok := cfg.DiscoveredSkills["report"]; ok {
			files["skill://report/SKILL.md"] = sk.Content
		}
	}

	var idx strings.Builder
	idx.WriteString("# OpenCode HTTP API Reference\n\n")
	idx.WriteString("Use `fetch(\"opencode:///api/...\")` inside Code Mode (gated by the `opencode_api` permission) or HTTP requests against the local OpenCode server. Only the curated routes listed below are exposed.\n\n")
	idx.WriteString("## Conventions\n")
	idx.WriteString("- `current` in place of `{sessionID}` aliases the calling session.\n")
	idx.WriteString("- Directory scoping uses the `x-opencode-directory` header or `directory` query parameter.\n")
	idx.WriteString("- Errors return JSON objects of shape `{ \"_tag\": \"...\", \"message\": \"...\" }`.\n\n")
	idx.WriteString("## Endpoint Groups (33 groups, 64 endpoints)\n\n")

	for _, g := range openCodeAPIGroups {
		fmt.Fprintf(&idx, "- **%s** (`%s`, %d endpoint(s))\n", g.Title, g.URI, len(g.Endpoints))

		var doc strings.Builder
		fmt.Fprintf(&doc, "# OpenCode API: %s\n\n", g.Title)
		doc.WriteString("Use `current` for `{sessionID}` to address the calling session. Pass `x-opencode-directory` header or `directory` query parameter for directory-scoped routes. Errors use `{ \"_tag\", \"message\" }`.\n\n")
		for _, ep := range g.Endpoints {
			expTag := ""
			if ep.Experimental {
				expTag = " (experimental)"
			}
			fmt.Fprintf(&doc, "## `%s %s`%s\n\n%s.\n\n", ep.Method, ep.Path, expTag, ep.Summary)
		}
		files[g.URI] = strings.TrimSpace(doc.String()) + "\n"
	}
	files["skill://opencode/api.md"] = strings.TrimSpace(idx.String()) + "\n"
	return files
}

// ResolveBuiltinSkillURI resolves a `skill://...` virtual file URI if registered.
func ResolveBuiltinSkillURI(uri string, cfg *OpenCodeConfig) (string, bool) {
	trimmed := strings.TrimSpace(uri)
	if !strings.HasPrefix(trimmed, "skill://") {
		return "", false
	}
	files := BuiltinSkillVirtualFiles(cfg)
	content, ok := files[trimmed]
	return content, ok
}

// BuiltinSkillAPIFilesList returns sorted `skill://opencode/api...` virtual URIs.
func BuiltinSkillAPIFilesList() []string {
	uris := make([]string, 0, len(openCodeAPIGroups)+1)
	uris = append(uris, "skill://opencode/api.md")
	for _, g := range openCodeAPIGroups {
		uris = append(uris, g.URI)
	}
	sort.Strings(uris)
	return uris
}
