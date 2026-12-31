package pigopencode

import (
	"os"
	"path/filepath"
	"strings"
)

type projectTrustProvider interface {
	IsProjectTrusted() (bool, error)
}

// projectTrustStatus queries PiG's host for the project trust decision.
// Project-scoped files load ONLY when the host explicitly returns trusted=true
// with a nil error. False, nil context, or any host/transport error (including
// older hosts that do not support isProjectTrusted) fail closed.
func projectTrustStatus(ctx projectTrustProvider) (bool, error) {
	if ctx == nil {
		return false, nil
	}
	trusted, err := ctx.IsProjectTrusted()
	if err != nil {
		return false, err
	}
	return trusted, nil
}

// isProjectTrusted reports whether ctx's host explicitly trusts the project.
func isProjectTrusted(ctx projectTrustProvider) bool {
	trusted, err := projectTrustStatus(ctx)
	return err == nil && trusted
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
