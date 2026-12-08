package pigopencode

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/MichaelKinsy/PiG/extensions/sdk"
)

func safeIsIdle(ctx sdk.Context) bool {
	v, err := ctx.IsIdle()
	if err != nil {
		return true
	}
	return v
}

func safeHasPendingMessages(ctx sdk.Context) bool {
	v, err := ctx.HasPendingMessages()
	if err != nil {
		return false
	}
	return v
}

func safeGetSteeringMessages(ctx sdk.Context) ([]string, bool) {
	list, err := ctx.GetSteeringMessages()
	if err != nil {
		return nil, false
	}
	return list, true
}

func safeGetFollowUpMessages(ctx sdk.Context) ([]string, bool) {
	list, err := ctx.GetFollowUpMessages()
	if err != nil {
		return nil, false
	}
	return list, true
}

func safeRemoveSteeringMessage(ctx sdk.Context, idx int) (bool, bool) {
	v, err := ctx.RemoveSteeringMessage(idx)
	if err != nil {
		return false, false
	}
	return v, true
}

func safeRemoveFollowUpMessage(ctx sdk.Context, idx int) (bool, bool) {
	v, err := ctx.RemoveFollowUpMessage(idx)
	if err != nil {
		return false, false
	}
	return v, true
}

func safeClearSteeringQueue(ctx sdk.Context) bool {
	return ctx.ClearSteeringQueue() == nil
}

func safeClearFollowUpQueue(ctx sdk.Context) bool {
	return ctx.ClearFollowUpQueue() == nil
}

type queuedItem struct {
	kind  string // "steer" or "queue"
	index int    // index within that host queue
	text  string
}

// readHostQueues reads the live steering and follow-up queues from the host.
// Returns (items, true) when the host queue APIs are reachable, or (nil, false)
// in hostless unit tests where the local fallback slice is used.
func (s *runtimeState) readHostQueues(ctx sdk.Context) ([]queuedItem, bool) {
	steer, okS := safeGetSteeringMessages(ctx)
	follow, okF := safeGetFollowUpMessages(ctx)
	if !okS && !okF {
		return nil, false
	}
	items := make([]queuedItem, 0, len(steer)+len(follow))
	for i, msg := range steer {
		items = append(items, queuedItem{kind: "steer", index: i, text: msg})
	}
	for i, msg := range follow {
		items = append(items, queuedItem{kind: "queue", index: i, text: msg})
	}
	return items, true
}

func (s *runtimeState) syncLocalQueueFromHost(ctx sdk.Context) ([]queuedItem, bool) {
	items, ok := s.readHostQueues(ctx)
	if !ok {
		return nil, false
	}
	texts := make([]string, len(items))
	for i, it := range items {
		texts[i] = it.text
	}
	s.mu.Lock()
	s.queuedPrompts = texts
	s.mu.Unlock()
	return items, true
}

func (s *runtimeState) enqueuePrompt(ctx sdk.Context, text string) {
	if _, ok := s.syncLocalQueueFromHost(ctx); !ok {
		s.mu.Lock()
		s.queuedPrompts = append(s.queuedPrompts, text)
		s.mu.Unlock()
	}
	s.publishQueuedStatus(ctx)
}

func (s *runtimeState) popQueuedOnStart(ctx sdk.Context) {
	if _, ok := s.syncLocalQueueFromHost(ctx); !ok {
		s.mu.Lock()
		if len(s.queuedPrompts) > 0 {
			s.queuedPrompts = s.queuedPrompts[1:]
		}
		s.mu.Unlock()
	}
	s.publishQueuedStatus(ctx)
}

func (s *runtimeState) reconcileQueuedPrompts(ctx sdk.Context) {
	if _, ok := s.syncLocalQueueFromHost(ctx); ok {
		s.publishQueuedStatus(ctx)
		return
	}
	if !safeHasPendingMessages(ctx) {
		s.mu.Lock()
		had := len(s.queuedPrompts) > 0
		s.queuedPrompts = nil
		s.mu.Unlock()
		if had {
			s.publishQueuedStatus(ctx)
		}
	}
}

func (s *runtimeState) publishQueuedStatus(ctx sdk.Context) {
	s.mu.RLock()
	list := append([]string(nil), s.queuedPrompts...)
	s.mu.RUnlock()
	if len(list) == 0 {
		s.safeSetStatus(ctx, "opencode:queued", "")
		return
	}
	raw, err := json.Marshal(list)
	if err != nil {
		return
	}
	s.safeSetStatus(ctx, "opencode:queued", string(raw))
}

func (s *runtimeState) publishSwitch(ctx sdk.Context, kind, from, to string) {
	s.mu.Lock()
	s.switchSeq++
	seq := s.switchSeq
	s.mu.Unlock()
	s.safeSetStatus(ctx, "opencode:switch", fmt.Sprintf("%d|%s|%s|%s", seq, kind, from, to))
}

func (s *runtimeState) publishInstructionsStatus(ctx sdk.Context) {
	s.mu.RLock()
	cfg := s.cfg
	seen := make([]string, 0, len(s.seenInstructions))
	seenMap := make(map[string]bool)
	if cfg != nil {
		for _, inst := range cfg.InstructionFiles {
			if inst.Path != "" && !seenMap[inst.Path] {
				seenMap[inst.Path] = true
				seen = append(seen, inst.Path)
			}
		}
	}
	var extra []string
	for p := range s.seenInstructions {
		if p != "" && !seenMap[p] {
			seenMap[p] = true
			extra = append(extra, p)
		}
	}
	s.mu.RUnlock()
	sort.Strings(extra)
	seen = append(seen, extra...)
	if len(seen) == 0 {
		s.safeSetStatus(ctx, "opencode:instructions", "")
		return
	}
	s.safeSetStatus(ctx, "opencode:instructions", strings.Join(seen, "|"))
}

type statusAgentEntry struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// publishAgentsStatus publishes the active primary agents (respecting opencode.json
// custom/disabled agents and .opencode/agents markdown files, gated by project trust)
// so the frontend's /agents dialog displays the exact upstream agent list.
func (s *runtimeState) publishAgentsStatus(ctx sdk.Context) {
	cfg := s.getConfig()
	builtins := BuiltinAgents()
	primaries := s.primaryAgentNames()
	entries := make([]statusAgentEntry, 0, len(primaries))
	for _, name := range primaries {
		desc := ""
		if cfg != nil {
			if ac, ok := cfg.CustomAgents[name]; ok && strings.TrimSpace(ac.Description) != "" {
				desc = strings.TrimSpace(ac.Description)
			}
		}
		if desc == "" {
			if bi, ok := builtins[name]; ok {
				desc = strings.TrimSpace(bi.Description)
			}
		}
		entries = append(entries, statusAgentEntry{Name: name, Description: desc})
	}
	if len(entries) == 0 {
		s.safeSetStatus(ctx, "opencode:agents", "")
		return
	}
	raw, err := json.Marshal(entries)
	if err != nil {
		return
	}
	s.safeSetStatus(ctx, "opencode:agents", string(raw))
}

// publishCustomCommandsStatus publishes custom slash command names from opencode.json /
// .opencode/commands so the frontend dispatches them as server commands on Enter.
func (s *runtimeState) publishCustomCommandsStatus(ctx sdk.Context) {
	cfg := s.getConfig()
	if cfg == nil || len(cfg.CustomCommands) == 0 {
		s.safeSetStatus(ctx, "opencode:custom_commands", "")
		return
	}
	names := make([]string, 0, len(cfg.CustomCommands))
	for name := range cfg.CustomCommands {
		names = append(names, name)
	}
	sort.Strings(names)
	raw, err := json.Marshal(names)
	if err != nil {
		return
	}
	s.safeSetStatus(ctx, "opencode:custom_commands", string(raw))
}

func (s *runtimeState) cmdQueue(ctx sdk.Context, args string) error {
	fields := strings.Fields(strings.TrimSpace(args))
	items, hostBacked := s.syncLocalQueueFromHost(ctx)

	if len(fields) == 0 || strings.EqualFold(fields[0], "list") {
		if hostBacked {
			if len(items) == 0 {
				safeNotify(ctx, "No queued prompts.", "info")
				return nil
			}
			var b strings.Builder
			fmt.Fprintf(&b, "Queued prompts (%d):\n", len(items))
			for i, it := range items {
				fmt.Fprintf(&b, "  [%d] (%s) %s\n", i, it.kind, truncateSingleLine(it.text, 80))
			}
			safeNotify(ctx, strings.TrimRight(b.String(), "\n"), "info")
			return nil
		}
		s.mu.RLock()
		list := append([]string(nil), s.queuedPrompts...)
		s.mu.RUnlock()
		if len(list) == 0 {
			safeNotify(ctx, "No queued prompts.", "info")
			return nil
		}
		var b strings.Builder
		fmt.Fprintf(&b, "Queued prompts (%d):\n", len(list))
		for i, q := range list {
			fmt.Fprintf(&b, "  [%d] %s\n", i, truncateSingleLine(q, 80))
		}
		safeNotify(ctx, strings.TrimRight(b.String(), "\n"), "info")
		return nil
	}

	sub := strings.ToLower(fields[0])
	switch sub {
	case "clear":
		if hostBacked {
			n := len(items)
			_ = safeClearSteeringQueue(ctx)
			_ = safeClearFollowUpQueue(ctx)
			s.syncLocalQueueFromHost(ctx)
			s.publishQueuedStatus(ctx)
			safeNotify(ctx, fmt.Sprintf("Cleared %d queued prompt(s).", n), "info")
			return nil
		}
		s.mu.Lock()
		n := len(s.queuedPrompts)
		s.queuedPrompts = nil
		s.mu.Unlock()
		s.publishQueuedStatus(ctx)
		safeNotify(ctx, fmt.Sprintf("Cleared %d queued prompt(s).", n), "info")
		return nil
	case "drop", "delete", "remove":
		if len(fields) < 2 {
			safeNotify(ctx, "Usage: /queue drop <0-based index>", "warning")
			return nil
		}
		idx, err := strconv.Atoi(fields[1])
		if hostBacked {
			if err != nil || idx < 0 || idx >= len(items) {
				safeNotify(ctx, fmt.Sprintf("Invalid queue index %q (have %d item(s)).", fields[1], len(items)), "warning")
				return nil
			}
			it := items[idx]
			if it.kind == "steer" {
				_, _ = safeRemoveSteeringMessage(ctx, it.index)
			} else {
				_, _ = safeRemoveFollowUpMessage(ctx, it.index)
			}
			s.syncLocalQueueFromHost(ctx)
			s.publishQueuedStatus(ctx)
			safeNotify(ctx, fmt.Sprintf("Removed queued prompt [%d]: %s", idx, truncateSingleLine(it.text, 60)), "info")
			return nil
		}
		s.mu.Lock()
		if err != nil || idx < 0 || idx >= len(s.queuedPrompts) {
			n := len(s.queuedPrompts)
			s.mu.Unlock()
			safeNotify(ctx, fmt.Sprintf("Invalid queue index %q (have %d item(s)).", fields[1], n), "warning")
			return nil
		}
		removed := s.queuedPrompts[idx]
		s.queuedPrompts = append(s.queuedPrompts[:idx], s.queuedPrompts[idx+1:]...)
		s.mu.Unlock()
		s.publishQueuedStatus(ctx)
		safeNotify(ctx, fmt.Sprintf("Removed queued prompt [%d]: %s", idx, truncateSingleLine(removed, 60)), "info")
		return nil
	case "steer":
		if len(fields) < 2 {
			safeNotify(ctx, "Usage: /queue steer <0-based index>", "warning")
			return nil
		}
		idx, err := strconv.Atoi(fields[1])
		if hostBacked {
			if err != nil || idx < 0 || idx >= len(items) {
				safeNotify(ctx, fmt.Sprintf("Invalid queue index %q (have %d item(s)).", fields[1], len(items)), "warning")
				return nil
			}
			it := items[idx]
			if it.kind == "steer" {
				safeNotify(ctx, fmt.Sprintf("Prompt [%d] is already queued as steer: %s", idx, truncateSingleLine(it.text, 60)), "info")
				return nil
			}
			_, _ = safeRemoveFollowUpMessage(ctx, it.index)
			if sendErr := ctx.SendUserMessage(it.text, "steer"); sendErr != nil {
				safeNotify(ctx, fmt.Sprintf("Failed to steer prompt: %v", sendErr), "warning")
				return nil
			}
			s.syncLocalQueueFromHost(ctx)
			s.publishQueuedStatus(ctx)
			safeNotify(ctx, fmt.Sprintf("Steered prompt [%d]: %s", idx, truncateSingleLine(it.text, 60)), "info")
			return nil
		}
		s.mu.Lock()
		if err != nil || idx < 0 || idx >= len(s.queuedPrompts) {
			n := len(s.queuedPrompts)
			s.mu.Unlock()
			safeNotify(ctx, fmt.Sprintf("Invalid queue index %q (have %d item(s)).", fields[1], n), "warning")
			return nil
		}
		prompt := s.queuedPrompts[idx]
		s.queuedPrompts = append(s.queuedPrompts[:idx], s.queuedPrompts[idx+1:]...)
		s.mu.Unlock()
		s.publishQueuedStatus(ctx)
		if sendErr := ctx.SendUserMessage(prompt, "steer"); sendErr != nil {
			safeNotify(ctx, fmt.Sprintf("Failed to steer prompt: %v", sendErr), "warning")
			return nil
		}
		safeNotify(ctx, fmt.Sprintf("Steered prompt [%d]: %s", idx, truncateSingleLine(prompt, 60)), "info")
		return nil
	default:
		safeNotify(ctx, "Usage: /queue [list | steer <idx> | drop <idx> | clear]", "info")
		return nil
	}
}

// registerFlags declares OpenCode CLI flags supported by PiG's extension flag mechanism.
func (s *runtimeState) registerFlags(ext *sdk.Extension) {
	ext.Flag("auto", sdk.FlagOptions{
		Description: "Auto-approve permissions that are not explicitly denied",
		Type:        sdk.FlagBoolean,
		Default:     false,
	})
	ext.Flag("yolo", sdk.FlagOptions{
		Description: "Alias for --auto",
		Type:        sdk.FlagBoolean,
		Default:     false,
	})
	ext.Flag("dangerously-skip-permissions", sdk.FlagOptions{
		Description: "Alias for --auto",
		Type:        sdk.FlagBoolean,
		Default:     false,
	})
	ext.Flag("agent", sdk.FlagOptions{
		Description: "Agent to use (e.g. build, plan)",
		Type:        sdk.FlagString,
		Default:     "",
	})
	ext.Flag("worktree", sdk.FlagOptions{
		Description: "Start session in a new git worktree",
		Type:        sdk.FlagString,
		Default:     "",
	})
}

func safeGetFlag(ctx sdk.Context, name string) any {
	v, err := ctx.GetFlag(name)
	if err != nil {
		return nil
	}
	return v
}

func (s *runtimeState) applyStartupFlags(ctx sdk.Context) {
	autoApprove := false
	for _, flagName := range []string{"auto", "yolo", "dangerously-skip-permissions"} {
		if b, ok := safeGetFlag(ctx, flagName).(bool); ok && b {
			autoApprove = true
			break
		}
	}
	if autoApprove {
		s.mu.Lock()
		if s.cfg != nil {
			// Prepend catch-all allow before explicit denies are evaluated by policy/restricts.
			// Explicit denies in ManagedPolicies or user PermissionRules still take precedence.
			hasExplicit := s.cfg.PermissionRules
			rules := make([]PermissionRule, 0, len(hasExplicit)+1)
			rules = append(rules, PermissionRule{Permission: "*", Pattern: "*", Action: ActionAllow})
			for _, r := range hasExplicit {
				if r.Action == ActionDeny {
					rules = append(rules, r)
				}
			}
			s.cfg.PermissionRules = rules
		}
		s.mu.Unlock()
	}
	if agentFlag, ok := safeGetFlag(ctx, "agent").(string); ok && strings.TrimSpace(agentFlag) != "" {
		a := strings.TrimSpace(agentFlag)
		if s.isKnownAgent(a) {
			s.setAgent(ctx, a)
		}
	}
	if wtFlag, ok := safeGetFlag(ctx, "worktree").(string); ok && strings.TrimSpace(wtFlag) != "" {
		cwd := s.effectiveCwd(ctx)
		if entry, err := s.createGitWorktree(cwd, strings.TrimSpace(wtFlag), "", ""); err == nil && entry.Path != "" {
			_, _ = s.setCwd(ctx, entry.Path)
		}
	}
}

type composerSubagentStatus struct {
	ID          string `json:"id"`
	Agent       string `json:"agent"`
	Description string `json:"description,omitempty"`
	Status      string `json:"status"`
}

type composerShellStatus struct {
	ID       string `json:"id"`
	Command  string `json:"command"`
	Done     bool   `json:"done"`
	ExitCode int    `json:"exitCode"`
}

// publishComposerStatuses publishes the real tracked subagent sessions and
// background shell processes for the frontend composer drawer tabs.
func (s *runtimeState) publishComposerStatuses(ctx sdk.Context) {
	s.mu.RLock()
	subs := make([]composerSubagentStatus, 0, len(s.subagentSessions))
	for _, sub := range s.subagentSessions {
		if sub == nil {
			continue
		}
		st := sub.Status
		if st == "" {
			st = "completed"
		}
		subs = append(subs, composerSubagentStatus{
			ID:          sub.ID,
			Agent:       sub.Agent,
			Description: sub.Description,
			Status:      st,
		})
	}
	s.mu.RUnlock()
	sort.Slice(subs, func(i, j int) bool { return subs[i].ID < subs[j].ID })
	if len(subs) == 0 {
		s.safeSetStatus(ctx, "opencode:subagents", "")
	} else if raw, err := json.Marshal(subs); err == nil {
		s.safeSetStatus(ctx, "opencode:subagents", string(raw))
	}

	bgShells.mu.Lock()
	shells := make([]composerShellStatus, 0, len(bgShells.procs))
	for _, proc := range bgShells.procs {
		if proc == nil {
			continue
		}
		shells = append(shells, composerShellStatus{
			ID:       proc.ID,
			Command:  proc.Command,
			Done:     proc.Done,
			ExitCode: proc.ExitCode,
		})
	}
	bgShells.mu.Unlock()
	sort.Slice(shells, func(i, j int) bool { return shells[i].ID < shells[j].ID })
	if len(shells) == 0 {
		s.safeSetStatus(ctx, "opencode:shells", "")
	} else if raw, err := json.Marshal(shells); err == nil {
		s.safeSetStatus(ctx, "opencode:shells", string(raw))
	}
}
