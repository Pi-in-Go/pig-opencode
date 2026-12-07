package pigopencode

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/MichaelKinsy/PiG/extensions/sdk"
)

var forkNumberSuffixRE = regexp.MustCompile(`\s*\(fork #(\d+)\)$`)

// FormatForkTitle appends ` (fork #1)` or increments ` (fork #N)` -> ` (fork #N+1)`
// matching upstream SessionProjector.projectFork (packages/core/src/session/projector.ts).
func FormatForkTitle(title string) string {
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return "New session (fork #1)"
	}
	if m := forkNumberSuffixRE.FindStringSubmatchIndex(trimmed); m != nil {
		numStr := trimmed[m[2]:m[3]]
		n, err := strconv.Atoi(numStr)
		if err == nil && n >= 1 {
			return trimmed[:m[0]] + fmt.Sprintf(" (fork #%d)", n+1)
		}
	}
	return trimmed + " (fork #1)"
}

func (s *runtimeState) cmdFork(ctx sdk.Context, args string) error {
	branch, err := safeGetBranch(ctx)
	if err != nil || len(branch) == 0 {
		safeNotify(ctx, "Nothing to fork: session has no messages yet.", "info")
		return nil
	}

	// Collect user messages as fork boundary candidates.
	var userEntries []sdk.BranchEntry
	for _, e := range branch {
		if e.Type == "message" && e.Role == "user" && strings.TrimSpace(e.Content) != "" {
			userEntries = append(userEntries, e)
		}
	}
	if len(userEntries) == 0 {
		safeNotify(ctx, "Nothing to fork: session has no user messages yet.", "info")
		return nil
	}

	target := userEntries[len(userEntries)-1]
	arg := strings.TrimSpace(args)
	if arg != "" {
		found := false
		for _, e := range userEntries {
			if e.ID == arg {
				target = e
				found = true
				break
			}
		}
		if !found {
			safeNotify(ctx, fmt.Sprintf("Message %q not found in current session.", arg), "warning")
			return nil
		}
	} else if len(userEntries) > 1 && safeHasUI(ctx) {
		options := make([]string, 0, len(userEntries))
		for i := len(userEntries) - 1; i >= 0; i-- {
			e := userEntries[i]
			options = append(options, fmt.Sprintf("%s — %s", e.ID, truncateSingleLine(strings.TrimSpace(e.Content), 72)))
		}
		choice, ok, selErr := ctx.Select("Fork session at message", options)
		if selErr != nil {
			return selErr
		}
		if !ok {
			return nil
		}
		if selStr, ok := choice.(string); ok {
			id := strings.TrimSpace(strings.SplitN(selStr, " — ", 2)[0])
			for _, e := range userEntries {
				if e.ID == id {
					target = e
					break
				}
			}
		}
	}

	res, err := ctx.Fork(target.ID, nil)
	if err != nil {
		safeNotify(ctx, fmt.Sprintf("Fork failed: %v", err), "error")
		return nil
	}
	if res.Cancelled {
		safeNotify(ctx, "Fork cancelled.", "info")
		return nil
	}
	newTitle := FormatForkTitle(safeSessionName(ctx))
	_ = safeSetSessionName(ctx, newTitle)
	// Queue upstream `<fork-notice>` synthetic context for the first turn in the forked session.
	s.mu.Lock()
	s.forkNotice = ForkNoticeText
	s.mu.Unlock()
	safeNotify(ctx, fmt.Sprintf("Forked session as %q at message %s.", newTitle, target.ID), "info")
	return nil
}

func safeSessionName(ctx sdk.Context) (name string) {
	defer func() {
		if r := recover(); r != nil {
			name = ""
		}
	}()
	return ctx.SessionName()
}

func (s *runtimeState) cmdReload(ctx sdk.Context, _ string) error {
	cwd := s.effectiveCwd(ctx)
	s.reloadForCwd(cwd)
	cfg := s.getConfig()
	s.registerConfiguredMCPServers(ctx, cfg)
	s.registerConfiguredProviders(ctx, cfg)
	s.syncActiveTools(ctx, "")
	s.publishStatus(ctx)
	s.publishModelsDevStatus(ctx)
	safeNotify(ctx, fmt.Sprintf("Reloaded OpenCode config (%d file(s), %d skill(s), %d command(s)).",
		len(cfg.LoadedFiles), len(cfg.DiscoveredSkills), len(cfg.CustomCommands)), "info")
	return nil
}
