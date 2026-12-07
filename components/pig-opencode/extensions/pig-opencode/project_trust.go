package pigopencode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// IsProjectTrustedForDir checks PiG's project trust store (<agentDir>/trust.json)
// and settings.json (`defaultProjectTrust: "always"`) for cwd, mirroring PiG's
// ProjectTrustStore.GetEntry (internal/codingagent/trust_manager.go:307-330).
//
// Returns true ONLY when the user has explicitly trusted cwd (or an ancestor)
// in trust.json, or configured `defaultProjectTrust: "always"` in settings.json.
// An undecided or explicitly distrusted repository returns false (fail closed).
func IsProjectTrustedForDir(cwd, agentDir string) bool {
	if strings.TrimSpace(cwd) == "" {
		return false
	}
	if strings.TrimSpace(agentDir) == "" {
		agentDir = pigAgentDir()
	}
	if agentDir == "" {
		return false
	}

	// 1. Check <agentDir>/trust.json (nearest ancestor decision wins).
	if data, err := os.ReadFile(filepath.Join(agentDir, "trust.json")); err == nil {
		var store map[string]*bool
		if json.Unmarshal(data, &store) == nil && len(store) > 0 {
			cur := canonicalTrustPath(cwd)
			for {
				for k, v := range store {
					if v != nil && canonicalTrustPath(k) == cur {
						return *v
					}
				}
				parent := filepath.Dir(cur)
				if parent == cur {
					break
				}
				cur = parent
			}
		}
	}

	// 2. Check <agentDir>/settings.json for `defaultProjectTrust: "always"`.
	if data, err := os.ReadFile(filepath.Join(agentDir, "settings.json")); err == nil {
		var settings struct {
			DefaultProjectTrust string `json:"defaultProjectTrust"`
		}
		if json.Unmarshal(data, &settings) == nil {
			if strings.EqualFold(strings.TrimSpace(settings.DefaultProjectTrust), "always") {
				return true
			}
		}
	}

	return false
}

func canonicalTrustPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = filepath.Clean(p)
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(real)
	}
	return filepath.Clean(abs)
}

// isProjectTrustedWithCtx enforces explicit project trust.
//
// IMPORTANT: PiG's host `ctx.IsProjectTrusted()` returns TRUE for an undecided
// project that has no stored decision and no `.pig`/`.pi` resources
// (PiG coding/cli/cli_runtime_build.go:205-211: `projectTrusted = saved == nil || *saved`;
// coding/cli/project_trust.go:44-50). Therefore, a host `true` alone is NOT enough:
// if the host says false or errors, return false; if the host says true, we STILL
// require an explicit stored `true` in `<agentDir>/trust.json` (or `defaultProjectTrust: "always"`
// in settings.json) via IsProjectTrustedForDir. Never treat "undecided" as trusted.
func isProjectTrustedWithCtx(ctx interface{ IsProjectTrusted() (bool, error) }, cwd string) bool {
	if ctx != nil {
		trusted, err := ctx.IsProjectTrusted()
		if err != nil || !trusted {
			return false
		}
	}
	return IsProjectTrustedForDir(cwd, pigAgentDir())
}

// DetectUntrustedProjectResources returns the repo-relative names of OpenCode
// project files/directories present under cwd that were ignored because cwd is
// not trusted under PiG's project trust store.
func DetectUntrustedProjectResources(cwd string) []string {
	if strings.TrimSpace(cwd) == "" {
		return nil
	}
	checks := []string{
		"opencode.json",
		"opencode.jsonc",
		filepath.Join(".opencode", "opencode.json"),
		filepath.Join(".opencode", "opencode.jsonc"),
		filepath.Join(".opencode", "agent"),
		filepath.Join(".opencode", "agents"),
		filepath.Join(".opencode", "command"),
		filepath.Join(".opencode", "commands"),
		filepath.Join(".opencode", "plugin"),
		filepath.Join(".opencode", "plugins"),
		filepath.Join(".opencode", "skill"),
		filepath.Join(".opencode", "skills"),
		"AGENTS.md",
	}
	var found []string
	for _, rel := range checks {
		if _, err := os.Stat(filepath.Join(cwd, rel)); err == nil {
			found = append(found, filepath.ToSlash(rel))
		}
	}
	return found
}
