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

// isProjectTrustedWithCtx queries PiG's live host `ctx.IsProjectTrusted()` first
// (covering session-only trust decisions) and falls back to IsProjectTrustedForDir.
// Returns false on host/transport error (fail closed).
func isProjectTrustedWithCtx(ctx interface{ IsProjectTrusted() (bool, error) }, cwd string) bool {
	if ctx != nil {
		if trusted, err := ctx.IsProjectTrusted(); err == nil {
			return trusted
		}
	}
	return IsProjectTrustedForDir(cwd, pigAgentDir())
}
