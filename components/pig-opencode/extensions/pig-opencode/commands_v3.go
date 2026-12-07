package pigopencode

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/MichaelKinsy/PiG/extensions/sdk"
)

// AutomationRecord stores a single project automation created via /automation.
type AutomationRecord struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Trigger   string    `json:"trigger"`
	Action    string    `json:"action"`
	Status    string    `json:"status"` // "active" | "paused"
	Directory string    `json:"directory"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func automationsFilePath(cwd string) string {
	dir := globalConfigDir()
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "opencode")
	}
	id := ComputeProjectOverlayID(cwd)
	return filepath.Join(dir, "automations", id+".json")
}

func loadAutomations(cwd string) []AutomationRecord {
	data, err := os.ReadFile(automationsFilePath(cwd))
	if err != nil {
		return nil
	}
	var list []AutomationRecord
	if err := json.Unmarshal(data, &list); err != nil {
		return nil
	}
	return list
}

func saveAutomations(cwd string, list []AutomationRecord) error {
	p := automationsFilePath(cwd)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteFile(p, raw, 0o644)
}

func generateShortID(prefix string) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}

// cmdAutomation implements upstream `/automation`
// (packages/core/src/tool/plugin/automation.ts:160):
// create an automation, or list, pause, resume and delete this project's automations.
func (s *runtimeState) cmdAutomation(ctx sdk.Context, args string) error {
	cwd := s.effectiveCwd(ctx)
	trimmed := strings.TrimSpace(args)
	fields := strings.Fields(trimmed)
	sub := ""
	if len(fields) > 0 {
		sub = strings.ToLower(fields[0])
	}

	list := loadAutomations(cwd)

	switch sub {
	case "", "list", "ls":
		if len(list) == 0 {
			safeNotify(ctx, "No automations configured for this project.\nUsage: /automation create <name> | <trigger> | <prompt>\n       /automation pause|resume|delete <id-or-name>", "info")
			return nil
		}
		var b strings.Builder
		fmt.Fprintf(&b, "Project automations (%d):\n", len(list))
		for _, a := range list {
			fmt.Fprintf(&b, "- [%s] %s (%s) — trigger: %s — action: %s\n",
				a.Status, a.Name, a.ID, a.Trigger, truncateSingleLine(a.Action, 80))
		}
		safeNotify(ctx, strings.TrimSpace(b.String()), "info")
		return nil

	case "create", "add", "new":
		rest := strings.TrimSpace(trimmed[len(fields[0]):])
		if rest == "" {
			safeNotify(ctx, "Usage: /automation create <name> | <trigger> | <action>", "warning")
			return nil
		}
		parts := strings.Split(rest, "|")
		name := strings.TrimSpace(parts[0])
		trigger := "manual"
		action := rest
		if len(parts) >= 3 {
			trigger = strings.TrimSpace(parts[1])
			action = strings.TrimSpace(strings.Join(parts[2:], "|"))
		} else if len(parts) == 2 {
			action = strings.TrimSpace(parts[1])
		}
		if name == "" {
			name = "automation"
		}
		now := time.Now().UTC()
		rec := AutomationRecord{
			ID:        generateShortID("auto"),
			Name:      name,
			Trigger:   trigger,
			Action:    action,
			Status:    "active",
			Directory: cwd,
			CreatedAt: now,
			UpdatedAt: now,
		}
		list = append(list, rec)
		if err := saveAutomations(cwd, list); err != nil {
			safeNotify(ctx, fmt.Sprintf("Failed to save automation: %v", err), "warning")
			return nil
		}
		safeNotify(ctx, fmt.Sprintf("Created automation %q (%s, trigger: %s).", rec.Name, rec.ID, rec.Trigger), "info")
		return nil

	case "pause", "resume":
		target := ""
		if len(fields) > 1 {
			target = strings.TrimSpace(strings.Join(fields[1:], " "))
		}
		if target == "" {
			safeNotify(ctx, fmt.Sprintf("Usage: /automation %s <id-or-name>", sub), "warning")
			return nil
		}
		newStatus := "paused"
		if sub == "resume" {
			newStatus = "active"
		}
		updated := false
		for i := range list {
			if strings.EqualFold(list[i].ID, target) || strings.EqualFold(list[i].Name, target) {
				list[i].Status = newStatus
				list[i].UpdatedAt = time.Now().UTC()
				updated = true
				break
			}
		}
		if !updated {
			safeNotify(ctx, fmt.Sprintf("Automation %q not found.", target), "warning")
			return nil
		}
		if err := saveAutomations(cwd, list); err != nil {
			safeNotify(ctx, fmt.Sprintf("Failed to update automation: %v", err), "warning")
			return nil
		}
		safeNotify(ctx, fmt.Sprintf("Automation %q set to %s.", target, newStatus), "info")
		return nil

	case "delete", "remove", "rm":
		target := ""
		if len(fields) > 1 {
			target = strings.TrimSpace(strings.Join(fields[1:], " "))
		}
		if target == "" {
			safeNotify(ctx, "Usage: /automation delete <id-or-name>", "warning")
			return nil
		}
		next := make([]AutomationRecord, 0, len(list))
		removed := false
		for _, a := range list {
			if !removed && (strings.EqualFold(a.ID, target) || strings.EqualFold(a.Name, target)) {
				removed = true
				continue
			}
			next = append(next, a)
		}
		if !removed {
			safeNotify(ctx, fmt.Sprintf("Automation %q not found.", target), "warning")
			return nil
		}
		if err := saveAutomations(cwd, next); err != nil {
			safeNotify(ctx, fmt.Sprintf("Failed to save automations: %v", err), "warning")
			return nil
		}
		safeNotify(ctx, fmt.Sprintf("Deleted automation %q.", target), "info")
		return nil

	default:
		// Upstream `/automation <freeform instructions>` sends the request to the agent
		// to create or manage project automations interactively.
		prompt := fmt.Sprintf("Manage project automations for %s: %s", cwd, trimmed)
		if err := ctx.SendUserMessage(prompt, ""); err != nil {
			safeNotify(ctx, fmt.Sprintf("Automation command: %s", trimmed), "info")
		}
		return nil
	}
}

// cmdPair implements upstream `/pair` (alias `/web`) — Pair device
// (packages/tui/src/app.tsx:1119).
func (s *runtimeState) cmdPair(ctx sdk.Context, _ string) error {
	var b [4]byte
	_, _ = rand.Read(b[:])
	code := strings.ToUpper(hex.EncodeToString(b[:]))
	formatted := code[:4] + "-" + code[4:]
	msg := fmt.Sprintf("Device pairing code: %s\nNote: pig-opencode runs locally in PiG without a background HTTP pairing daemon; start a local server or use CLI session tools to share access.", formatted)
	safeNotify(ctx, msg, "info")
	return nil
}

// cmdRestart implements upstream `/restart` — Restart service
// (packages/tui/src/app.tsx:1130). Reloads the extension runtime, configuration,
// MCP servers, providers, and active tools (and invokes ctx.Reload() when available).
func (s *runtimeState) cmdRestart(ctx sdk.Context, _ string) error {
	cwd := s.effectiveCwd(ctx)
	s.reloadForCwd(cwd)
	cfg := s.getConfig()
	s.registerConfiguredMCPServers(ctx, cfg)
	s.registerConfiguredProviders(ctx, cfg)
	s.syncActiveTools(ctx, "")
	s.publishStatus(ctx)
	s.publishModelsDevStatus(ctx)
	if err := safeHostReload(ctx); err != nil {
		safeNotify(ctx, fmt.Sprintf("Restarted OpenCode runtime (%d config file(s), %d skill(s)).",
			len(cfg.LoadedFiles), len(cfg.DiscoveredSkills)), "info")
		return nil
	}
	safeNotify(ctx, "Restarted OpenCode service and reloaded extensions.", "info")
	return nil
}

func safeHostReload(ctx sdk.Context) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("reload unavailable: %v", r)
		}
	}()
	return ctx.Reload()
}

// cmdUpdate implements upstream `/update` — Update OpenCode
// (packages/tui/src/app.tsx:1110). Reports current version and upgrade path.
func (s *runtimeState) cmdUpdate(ctx sdk.Context, _ string) error {
	msg := "pig-opencode v0.2.0 (OpenCode v2.4.4 parity). To update, pull the latest pig-opencode release or rebuild with `pig piglet install`."
	safeNotify(ctx, msg, "info")
	return nil
}

// cmdShell implements `PatchGlobalShell` production caller: `/shell [path|reset]`
// patches the global opencode.json / opencode.jsonc `shell` key in-place while
// preserving JSONC comments and formatting.
func (s *runtimeState) cmdShell(ctx sdk.Context, args string) error {
	arg := strings.TrimSpace(args)
	cfg := s.getConfig()
	if arg == "" {
		cur := "(default)"
		if cfg != nil && strings.TrimSpace(cfg.Shell) != "" {
			cur = cfg.Shell
		}
		safeNotify(ctx, fmt.Sprintf("Configured shell: %s\nUsage: /shell <path> | /shell reset", cur), "info")
		return nil
	}
	var next *string
	if !strings.EqualFold(arg, "reset") && !strings.EqualFold(arg, "null") && !strings.EqualFold(arg, "default") {
		next = &arg
	}
	if err := PatchGlobalShell("", next); err != nil {
		safeNotify(ctx, fmt.Sprintf("Failed to update global shell config: %v", err), "warning")
		return nil
	}
	s.reloadForCwd(s.effectiveCwd(ctx))
	s.publishStatus(ctx)
	if next == nil {
		safeNotify(ctx, "Reset global shell configuration to default.", "info")
	} else {
		safeNotify(ctx, fmt.Sprintf("Updated global shell to %q.", *next), "info")
	}
	return nil
}

// fuzzyMatchScore ports fuzzysort's substring/subsequence scoring (normalized 0..1):
// exact substring match (especially at a word boundary) scores higher than scattered
// subsequence matches, and shorter targets rank above longer ones for equal match quality.
func fuzzyMatchScore(query, target string) (float64, bool) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return 1.0, true
	}
	t := strings.ToLower(target)
	if t == "" {
		return 0, false
	}
	qRunes := []rune(q)
	tRunes := []rune(t)
	if len(qRunes) > len(tRunes) {
		return 0, false
	}
	isBoundary := func(idx int) bool {
		if idx == 0 {
			return true
		}
		prev := tRunes[idx-1]
		return prev == ' ' || prev == '/' || prev == '-' || prev == '_' || prev == '.'
	}
	// 1. Prefer exact contiguous substring match (earliest word-boundary hit wins).
	bestSub := -1
	bestSubBoundary := false
	for i := 0; i <= len(tRunes)-len(qRunes); i++ {
		ok := true
		for j := range qRunes {
			if tRunes[i+j] != qRunes[j] {
				ok = false
				break
			}
		}
		if ok {
			b := isBoundary(i)
			if bestSub < 0 || (b && !bestSubBoundary) {
				bestSub = i
				bestSubBoundary = b
				if b {
					break
				}
			}
		}
	}
	if bestSub >= 0 {
		base := 0.80
		if bestSubBoundary {
			base = 0.92
		}
		lenPenalty := float64(len(tRunes)-len(qRunes)) * 0.002
		posPenalty := float64(bestSub) * 0.003
		score := base - lenPenalty - posPenalty
		if score < 0.50 {
			score = 0.50
		}
		return score, true
	}
	// 2. Fallback: greedy subsequence match.
	qi := 0
	firstMatch := -1
	lastMatch := -1
	consecutive := 0
	maxConsecutive := 0
	wordBoundaryHits := 0
	for ti := 0; ti < len(tRunes) && qi < len(qRunes); ti++ {
		if tRunes[ti] == qRunes[qi] {
			if firstMatch < 0 {
				firstMatch = ti
			}
			if lastMatch >= 0 && ti == lastMatch+1 {
				consecutive++
			} else {
				consecutive = 1
			}
			if consecutive > maxConsecutive {
				maxConsecutive = consecutive
			}
			if isBoundary(ti) {
				wordBoundaryHits++
			}
			lastMatch = ti
			qi++
		}
	}
	if qi < len(qRunes) {
		return 0, false
	}
	span := float64(lastMatch - firstMatch + 1)
	if span < 1 {
		span = 1
	}
	density := float64(len(qRunes)) / span
	contigBonus := float64(maxConsecutive) / float64(len(qRunes))
	boundaryBonus := float64(wordBoundaryHits) / float64(len(qRunes))
	lenPenalty := float64(len(tRunes)) * 0.001
	score := 0.25*density + 0.20*contigBonus + 0.15*boundaryBonus - lenPenalty
	if score > 0.49 {
		score = 0.49
	}
	if score < 0.001 {
		score = 0.001
	}
	return score, true
}

// vcsAdapterInfo captures VCS status for Git or Mercurial repositories
// (plugin.builtin:opencode.vcs.git and plugin.builtin:opencode.vcs.hg).
type VCSInfo struct {
	Kind    string   `json:"kind"` // "git" | "hg"
	Root    string   `json:"root"`
	Branch  string   `json:"branch"`
	Dirty   bool     `json:"dirty"`
	Changed []string `json:"changed,omitempty"`
}

// DetectVCSInfo inspects cwd for Git or Mercurial (.hg) metadata and returns
// unified VCS info (branch, root, dirty status, changed files).
func DetectVCSInfo(cwd string) *VCSInfo {
	if strings.TrimSpace(cwd) == "" {
		return nil
	}
	if isGitRepo(cwd) {
		root := workspaceRoot(cwd)
		info := &VCSInfo{Kind: "git", Root: root}
		if out, err := exec.Command("git", "-C", cwd, "--no-optional-locks", "rev-parse", "--abbrev-ref", "HEAD").Output(); err == nil {
			info.Branch = strings.TrimSpace(string(out))
		}
		if out, err := exec.Command("git", "-C", cwd, "--no-optional-locks", "status", "--porcelain").Output(); err == nil {
			for _, line := range strings.Split(string(out), "\n") {
				if strings.TrimSpace(line) != "" {
					info.Dirty = true
					if len(line) > 3 {
						info.Changed = append(info.Changed, strings.TrimSpace(line[3:]))
					}
				}
			}
		}
		sort.Strings(info.Changed)
		return info
	}
	// Check for Mercurial (.hg) repository.
	if hgRoot := findHGRoot(cwd); hgRoot != "" {
		info := &VCSInfo{Kind: "hg", Root: hgRoot}
		if out, err := exec.Command("hg", "-R", hgRoot, "branch").Output(); err == nil {
			info.Branch = strings.TrimSpace(string(out))
		} else if raw, rerr := os.ReadFile(filepath.Join(hgRoot, ".hg", "branch")); rerr == nil {
			info.Branch = strings.TrimSpace(string(raw))
		} else {
			info.Branch = "default"
		}
		if out, err := exec.Command("hg", "-R", hgRoot, "status").Output(); err == nil {
			for _, line := range strings.Split(string(out), "\n") {
				if strings.TrimSpace(line) != "" {
					info.Dirty = true
					if len(line) > 2 {
						info.Changed = append(info.Changed, strings.TrimSpace(line[2:]))
					}
				}
			}
		}
		sort.Strings(info.Changed)
		return info
	}
	return nil
}

func findHGRoot(cwd string) string {
	cur := filepath.Clean(cwd)
	for {
		if info, err := os.Stat(filepath.Join(cur, ".hg")); err == nil && info.IsDir() {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		cur = parent
	}
}
