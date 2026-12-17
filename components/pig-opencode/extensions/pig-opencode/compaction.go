package pigopencode

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Pi-in-Go/PiG/extensions/sdk"
)

type cachedCompactionSummary struct {
	LastEntryID      string
	FirstKeptEntryID string
	TokensBefore     int
	Summary          string
	KeepTokens       int
	HasCustomKeep    bool
}

type compactionState struct {
	mu         sync.Mutex
	compacting bool
	cached     *cachedCompactionSummary
	bgRunning  bool
	bgCancel   context.CancelFunc
	bgWg       sync.WaitGroup
}

func newCompactionState() *compactionState {
	return &compactionState{}
}

func (c *compactionState) setCompacting(v bool) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.compacting = v
	c.mu.Unlock()
}

func (c *compactionState) tryStartBackground() (context.Context, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.bgRunning || c.compacting {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	c.bgRunning = true
	c.bgCancel = cancel
	c.bgWg.Add(1)
	return ctx, true
}

func (c *compactionState) finishBackground(cancel context.CancelFunc) {
	if cancel != nil {
		cancel()
	}
	if c == nil {
		return
	}
	c.mu.Lock()
	c.bgRunning = false
	c.bgCancel = nil
	c.mu.Unlock()
	c.bgWg.Done()
}

func (c *compactionState) clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.cached = nil
	c.compacting = false
	cancel := c.bgCancel
	c.bgCancel = nil
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (c *compactionState) shutdown() {
	if c == nil {
		return
	}
	c.clear()
	c.bgWg.Wait()
}

// resolveCompactionBufferTokens computes the free headroom below contextWindow
// configured by `compaction.buffer` (percent or token count) or `compaction.reserved`.
func resolveCompactionBufferTokens(cfg *OpenCodeConfig, contextWindow int) (int, bool) {
	if cfg == nil {
		return 0, false
	}
	if cfg.Compaction.Buffer != nil {
		if cfg.Compaction.Buffer.Percent != nil && contextWindow > 0 {
			pct := *cfg.Compaction.Buffer.Percent
			if pct < 1 {
				pct = 1
			}
			if pct > 99 {
				pct = 99
			}
			return (contextWindow * pct) / 100, true
		}
		if cfg.Compaction.Buffer.Tokens != nil {
			return *cfg.Compaction.Buffer.Tokens, true
		}
	}
	if cfg.Compaction.Reserved != nil && *cfg.Compaction.Reserved >= 0 {
		return *cfg.Compaction.Reserved, true
	}
	return 0, false
}

type compactionCutPoint struct {
	FirstKeptEntryID string
	CutIndex         int
	StartIndex       int
	TokensBefore     int
	Entries          []rawSessionEntry
}

type rawSessionEntry struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Role    string `json:"role,omitempty"`
	Content string `json:"content,omitempty"`
	Summary string `json:"summary,omitempty"`
	Message *struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"message,omitempty"`
	Raw json.RawMessage `json:"-"`
}

func parseRawSessionEntries(rawList []any) []rawSessionEntry {
	if len(rawList) == 0 {
		return nil
	}
	out := make([]rawSessionEntry, 0, len(rawList))
	for _, item := range rawList {
		raw, err := json.Marshal(item)
		if err != nil {
			continue
		}
		var e rawSessionEntry
		if err := json.Unmarshal(raw, &e); err != nil {
			continue
		}
		e.Raw = raw
		if e.Message != nil {
			if e.Role == "" {
				e.Role = e.Message.Role
			}
			if e.Content == "" {
				e.Content = extractRawContentText(e.Message.Content)
			}
		}
		out = append(out, e)
	}
	return out
}

func extractRawContentText(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	if strings.HasPrefix(trimmed, "\"") {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return s
		}
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) == nil {
		var parts []string
		for _, b := range blocks {
			if b.Text != "" {
				parts = append(parts, b.Text)
			}
		}
		return strings.Join(parts, "\n")
	}
	return trimmed
}

func estimateEntryTokens(e rawSessionEntry) int {
	n := len(e.Content) + len(e.Summary)
	if n <= 0 && len(e.Raw) > 0 {
		n = len(e.Raw) / 2
	}
	if n <= 0 {
		return 1
	}
	return (n + 3) / 4
}

// computeKeepTokensCutPoint walks backward from the end of entries after the latest
// compaction entry until keepTokens of recent context is covered, snapping to a
// user turn boundary when available.
func computeKeepTokensCutPoint(entries []rawSessionEntry, keepTokens int) compactionCutPoint {
	if len(entries) == 0 {
		return compactionCutPoint{}
	}
	startIdx := 0
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].Type == "compaction" {
			startIdx = i + 1
			break
		}
	}
	if startIdx >= len(entries) {
		return compactionCutPoint{StartIndex: startIdx, CutIndex: len(entries), Entries: entries}
	}

	totalTokens := 0
	for i := startIdx; i < len(entries); i++ {
		totalTokens += estimateEntryTokens(entries[i])
	}

	if keepTokens < 0 {
		keepTokens = 0
	}
	kept := 0
	cutIdx := len(entries) - 1
	for i := len(entries) - 1; i >= startIdx; i-- {
		kept += estimateEntryTokens(entries[i])
		cutIdx = i
		if kept >= keepTokens && i > startIdx {
			break
		}
	}

	// Snap to the start of a user turn if cutIdx lands inside an assistant/toolResponse sequence.
	for i := cutIdx; i >= startIdx; i-- {
		if entries[i].Type == "message" && entries[i].Role == "user" {
			cutIdx = i
			break
		}
	}
	// Ensure at least one entry before cutIdx is summarized when possible.
	if cutIdx <= startIdx && len(entries)-startIdx > 1 {
		cutIdx = startIdx + 1
	}

	firstKeptID := ""
	for i := cutIdx; i < len(entries); i++ {
		if entries[i].ID != "" {
			firstKeptID = entries[i].ID
			break
		}
	}
	return compactionCutPoint{
		FirstKeptEntryID: firstKeptID,
		CutIndex:         cutIdx,
		StartIndex:       startIdx,
		TokensBefore:     totalTokens,
		Entries:          entries,
	}
}

func branchEntriesToRawEntries(branch []sdk.BranchEntry) []rawSessionEntry {
	out := make([]rawSessionEntry, 0, len(branch))
	for _, b := range branch {
		out = append(out, rawSessionEntry{
			ID:      b.ID,
			Type:    b.Type,
			Role:    b.Role,
			Content: b.Content,
		})
	}
	return out
}

func (s *runtimeState) buildCompactionJobsMetadata() string {
	var b strings.Builder

	s.mu.RLock()
	type subInfo struct {
		ID     string
		Agent  string
		Status string
		Title  string
	}
	var subs []subInfo
	for _, sub := range s.subagentSessions {
		if sub == nil {
			continue
		}
		subs = append(subs, subInfo{
			ID:     sub.ID,
			Agent:  sub.Agent,
			Status: sub.Status,
			Title:  truncateSingleLine(sub.Description, 120),
		})
		if len(subs) >= 20 {
			break
		}
	}
	s.mu.RUnlock()

	if len(subs) > 0 {
		b.WriteString("<subagents>\n")
		for _, sub := range subs {
			fmt.Fprintf(&b, "- id=%q agent=%q status=%q title=%q\n", sub.ID, sub.Agent, sub.Status, sub.Title)
		}
		b.WriteString("</subagents>\n")
	}

	bgMgr := s.getBgShells()
	bgMgr.mu.Lock()
	var cmds []string
	for id, proc := range bgMgr.procs {
		if proc == nil || proc.Done {
			continue
		}
		cmds = append(cmds, fmt.Sprintf("- id=%q pid=%d cmd=%q", id, proc.PID, truncateSingleLine(proc.Command, 200)))
		if len(cmds) >= 20 {
			break
		}
	}
	bgMgr.mu.Unlock()

	if len(cmds) > 0 {
		b.WriteString("<background-work>\n")
		for _, c := range cmds {
			b.WriteString(c + "\n")
		}
		b.WriteString("</background-work>\n")
	}
	return strings.TrimSpace(b.String())
}

func (s *runtimeState) summarizeEntriesForCompaction(ctx sdk.Context, entries []rawSessionEntry, previousSummary, customInstructions string) string {
	var transcript strings.Builder
	if strings.TrimSpace(previousSummary) != "" {
		fmt.Fprintf(&transcript, "Previous summary:\n%s\n\n", strings.TrimSpace(previousSummary))
	}
	var userGoals []string
	msgCount := 0
	for _, e := range entries {
		if e.Type != "message" || strings.TrimSpace(e.Content) == "" {
			continue
		}
		msgCount++
		if e.Role == "user" && len(userGoals) < 5 {
			userGoals = append(userGoals, truncateSingleLine(e.Content, 160))
		}
		if transcript.Len() < 12000 {
			fmt.Fprintf(&transcript, "[%s] %s\n", e.Role, truncateSingleLine(e.Content, 600))
		}
	}

	if customInstructions != "" {
		fmt.Fprintf(&transcript, "\nCustom instructions: %s\n", customInstructions)
	}

	// Attempt model-backed compaction summary when an active model is available.
	if info, err := safeGetModelInfo(ctx); err == nil && info != nil && strings.TrimSpace(info.ID) != "" {
		resolved := map[string]any{"provider": info.Provider, "id": info.ID}
		if m, findErr := safeFindModel(ctx, info.Provider, info.ID); findErr == nil && m != nil {
			resolved = m
		}
		var auth map[string]any
		if rawAuth, aErr := safeGetModelAuthRaw(ctx, info.Provider, info.ID); aErr == nil && len(rawAuth) > 0 {
			_ = json.Unmarshal(rawAuth, &auth)
		}
		req := map[string]any{
			"systemPrompt": "Summarize the conversation above into a concise, accurate handoff covering Goal, Progress, Key Decisions, and Next Steps.",
			"messages": []map[string]any{
				{
					"role":    "user",
					"content": []map[string]any{{"type": "text", "text": transcript.String()}},
				},
			},
			"tools":     nil,
			"maxTokens": 1024,
		}
		if raw, cErr := safeComplete(ctx, resolved, req, auth); cErr == nil {
			if text, _ := extractCompletionResult(raw); strings.TrimSpace(text) != "" {
				return strings.TrimSpace(text)
			}
		}
	}

	// Deterministic offline fallback summary.
	var fb strings.Builder
	fmt.Fprintf(&fb, "## Goal & Context\nCompacted %d prior message(s).", msgCount)
	if len(userGoals) > 0 {
		fb.WriteString("\n\n## User Requests\n")
		for _, g := range userGoals {
			fmt.Fprintf(&fb, "- %s\n", g)
		}
	}
	if strings.TrimSpace(previousSummary) != "" {
		fmt.Fprintf(&fb, "\n## Prior Summary\n%s", strings.TrimSpace(previousSummary))
	}
	return strings.TrimSpace(fb.String())
}

// handleSessionBeforeCompact enforces `compaction.auto`, `compaction.buffer`,
// `compaction.keep.tokens`, `compaction.background`, and `flag:compaction_jobs`.
func (s *runtimeState) handleSessionBeforeCompact(ctx sdk.Context, data map[string]any) (any, error) {
	cfg := s.getConfig()
	if cfg == nil {
		return nil, nil
	}
	reason, _ := data["reason"].(string)
	customInstructions, _ := data["customInstructions"].(string)

	// 1. Honor compaction.auto=false for automatic threshold/overflow compactions.
	if (reason == "threshold" || reason == "overflow") && cfg.Compaction.Auto != nil && !*cfg.Compaction.Auto {
		s.compaction.setCompacting(false)
		return map[string]any{"cancel": true}, nil
	}

	// 2. Honor compaction.buffer for host-triggered threshold compactions.
	if reason == "threshold" && (cfg.Compaction.Buffer != nil || cfg.Compaction.Reserved != nil) {
		if usage, err := safeGetContextUsage(ctx); err == nil && usage != nil && usage.Tokens != nil && usage.ContextWindow > 0 {
			if bufTokens, ok := resolveCompactionBufferTokens(cfg, usage.ContextWindow); ok {
				if *usage.Tokens <= usage.ContextWindow-bufTokens {
					s.compaction.setCompacting(false)
					return map[string]any{"cancel": true}, nil
				}
			}
		}
	}

	prep, _ := data["preparation"].(map[string]any)
	prepFirstKept, _ := prep["firstKeptEntryId"].(string)
	prepTokensBefore := paramInt(prep, "tokensBefore", 0)
	prevSummary, _ := prep["previousSummary"].(string)

	rawBranch, _ := data["branchEntries"].([]any)
	entries := parseRawSessionEntries(rawBranch)
	lastEntryID := ""
	if len(entries) > 0 {
		lastEntryID = entries[len(entries)-1].ID
	}

	hasKeep := cfg.Compaction.Keep.Tokens != nil
	jobsEnabled := cfg.FeatureEnabled("compaction_jobs")
	jobsMeta := ""
	if jobsEnabled {
		jobsMeta = s.buildCompactionJobsMetadata()
	}

	// 3. Reuse cached background compaction summary when eligible.
	if cfg.Compaction.BackgroundEnabled() && strings.TrimSpace(customInstructions) == "" && s.compaction != nil {
		s.compaction.mu.Lock()
		cached := s.compaction.cached
		s.compaction.cached = nil
		s.compaction.mu.Unlock()
		if cached != nil && cached.Summary != "" && cached.FirstKeptEntryID != "" &&
			cached.LastEntryID != "" && lastEntryID != "" && cached.LastEntryID == lastEntryID &&
			(!hasKeep || (cached.HasCustomKeep && cached.KeepTokens == *cfg.Compaction.Keep.Tokens)) {
			summary := cached.Summary
			if jobsMeta != "" && !strings.Contains(summary, "<subagents>") && !strings.Contains(summary, "<background-work>") {
				summary += "\n\n" + jobsMeta
			}
			tokensBefore := cached.TokensBefore
			if tokensBefore <= 0 {
				tokensBefore = prepTokensBefore
			}
			return map[string]any{
				"compaction": map[string]any{
					"summary":          summary,
					"firstKeptEntryId": cached.FirstKeptEntryID,
					"tokensBefore":     tokensBefore,
				},
			}, nil
		}
	}

	// 4. Honor compaction.keep.tokens custom cut point.
	if hasKeep && len(entries) > 0 {
		cut := computeKeepTokensCutPoint(entries, *cfg.Compaction.Keep.Tokens)
		firstKept := cut.FirstKeptEntryID
		if firstKept == "" {
			firstKept = prepFirstKept
		}
		if firstKept != "" && cut.CutIndex > cut.StartIndex {
			summary := s.summarizeEntriesForCompaction(ctx, entries[cut.StartIndex:cut.CutIndex], prevSummary, customInstructions)
			if jobsMeta != "" {
				summary += "\n\n" + jobsMeta
			}
			tokensBefore := cut.TokensBefore
			if tokensBefore <= 0 {
				tokensBefore = prepTokensBefore
			}
			return map[string]any{
				"compaction": map[string]any{
					"summary":          summary,
					"firstKeptEntryId": firstKept,
					"tokensBefore":     tokensBefore,
				},
			}, nil
		}
	}

	// 5. Enrich checkpoint summary with <subagents>/<background-work> when compaction_jobs is enabled.
	if jobsMeta != "" && prepFirstKept != "" {
		rawMsgs, _ := prep["messagesToSummarize"].([]any)
		msgEntries := parseRawSessionEntries(rawMsgs)
		summary := s.summarizeEntriesForCompaction(ctx, msgEntries, prevSummary, customInstructions) + "\n\n" + jobsMeta
		return map[string]any{
			"compaction": map[string]any{
				"summary":          summary,
				"firstKeptEntryId": prepFirstKept,
				"tokensBefore":     prepTokensBefore,
			},
		}, nil
	}

	return nil, nil
}

// maybeHandleCompactionOnAgentEnd evaluates `compaction.buffer` auto-compaction
// and `compaction.background` summary pre-generation at the end of an agent run.
func (s *runtimeState) maybeHandleCompactionOnAgentEnd(ctx sdk.Context) {
	cfg := s.getConfig()
	if cfg == nil {
		return
	}
	usage, err := safeGetContextUsage(ctx)
	if err != nil || usage == nil || usage.Tokens == nil || usage.ContextWindow <= 0 {
		return
	}
	used := *usage.Tokens
	bufTokens, hasBuf := resolveCompactionBufferTokens(cfg, usage.ContextWindow)
	effectiveBuf := bufTokens
	if !hasBuf {
		effectiveBuf = 16384
	}
	threshold := usage.ContextWindow - effectiveBuf
	if threshold <= 0 {
		return
	}

	// Trigger auto-compaction if configured buffer threshold is exceeded.
	if hasBuf && (cfg.Compaction.Auto == nil || *cfg.Compaction.Auto) && used > threshold {
		if s.compaction != nil {
			s.compaction.mu.Lock()
			busy := s.compaction.compacting
			if !busy {
				s.compaction.compacting = true
			}
			s.compaction.mu.Unlock()
			if busy {
				return
			}
		}
		ctx.CompactWithOptions(sdk.CompactOptions{
			OnComplete: func(_ map[string]any) {
				s.compaction.setCompacting(false)
			},
			OnError: func(_ error) {
				s.compaction.setCompacting(false)
			},
		})
		return
	}

	// Pre-generate compaction summary asynchronously in the background when approaching threshold (>= 70%).
	if cfg.Compaction.BackgroundEnabled() && used >= (threshold*70)/100 && s.compaction != nil {
		keepTokens := 20000
		hasCustomKeep := false
		if cfg.Compaction.Keep.Tokens != nil {
			keepTokens = *cfg.Compaction.Keep.Tokens
			hasCustomKeep = true
		}
		bgCtx, started := s.compaction.tryStartBackground()
		if !started {
			return
		}
		var cancelFn context.CancelFunc
		s.compaction.mu.Lock()
		cancelFn = s.compaction.bgCancel
		s.compaction.mu.Unlock()
		go func() {
			defer s.compaction.finishBackground(cancelFn)
			if bgCtx.Err() != nil {
				return
			}
			branch, bErr := safeGetBranch(ctx)
			if bErr != nil || len(branch) < 2 || bgCtx.Err() != nil {
				return
			}
			lastID := branch[len(branch)-1].ID
			if lastID == "" {
				return
			}
			s.compaction.mu.Lock()
			already := s.compaction.cached != nil && s.compaction.cached.LastEntryID == lastID
			s.compaction.mu.Unlock()
			if already {
				return
			}
			rawEntries := branchEntriesToRawEntries(branch)
			cut := computeKeepTokensCutPoint(rawEntries, keepTokens)
			if cut.FirstKeptEntryID == "" || cut.CutIndex <= cut.StartIndex || bgCtx.Err() != nil {
				return
			}
			summary := s.summarizeEntriesForCompaction(ctx, rawEntries[cut.StartIndex:cut.CutIndex], "", "")
			if summary == "" || bgCtx.Err() != nil {
				return
			}
			s.compaction.mu.Lock()
			s.compaction.cached = &cachedCompactionSummary{
				LastEntryID:      lastID,
				FirstKeptEntryID: cut.FirstKeptEntryID,
				TokensBefore:     cut.TokensBefore,
				Summary:          summary,
				KeepTokens:       keepTokens,
				HasCustomKeep:    hasCustomKeep,
			}
			s.compaction.mu.Unlock()
		}()
	}
}
