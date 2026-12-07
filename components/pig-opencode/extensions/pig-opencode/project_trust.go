package pigopencode

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/MichaelKinsy/PiG/extensions/sdk"
)

type projectTrustProvider interface {
	ProjectTrustState() (sdk.ProjectTrustState, error)
}

// projectTrustState queries PiG's host for the three-state trust decision.
// Project-scoped files load ONLY when the host explicitly returns
// sdk.ProjectTrustStateTrusted ("trusted"). Refused, undecided, nil context,
// or any host/transport error (including older hosts that do not support
// projectTrustState) fail closed.
func projectTrustState(ctx projectTrustProvider) (sdk.ProjectTrustState, bool) {
	if ctx == nil {
		return sdk.ProjectTrustStateUndecided, false
	}
	st, err := ctx.ProjectTrustState()
	if err != nil {
		return "", false
	}
	return st, st == sdk.ProjectTrustStateTrusted
}

// isProjectTrusted reports whether ctx's host explicitly trusts the project.
func isProjectTrusted(ctx projectTrustProvider) bool {
	_, trusted := projectTrustState(ctx)
	return trusted
}

// DetectUntrustedProjectResources returns the repo-relative names of OpenCode
// project files/directories present under cwd that were ignored because cwd is
// not trusted.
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
		".claude",
		"AGENTS.md",
		"CLAUDE.md",
		"CONTEXT.md",
	}
	var found []string
	for _, rel := range checks {
		if _, err := os.Stat(filepath.Join(cwd, rel)); err == nil {
			found = append(found, filepath.ToSlash(rel))
		}
	}
	return found
}
