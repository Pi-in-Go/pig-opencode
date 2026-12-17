package pigopencode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCompactionConfigAutoFalseAndBufferWire(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("PIG_CODING_AGENT_DIR", filepath.Join(tmp, "pig-agent"))
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(tmp, "pi-agent"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "xdg"))

	if err := os.WriteFile(filepath.Join(tmp, "opencode.json"), []byte(`{
		"compaction": {
			"auto": false,
			"buffer": "20%"
		}
	}`), 0o644); err != nil {
		t.Fatal(err)
	}

	h := startExtensionTestHost(t, tmp)
	answer := func(method string, _ map[string]any) json.RawMessage {
		if method == "isProjectTrusted" {
			return json.RawMessage(`{"trusted":true}`)
		}
		return json.RawMessage(`{}`)
	}

	h.dispatchEvent("session_start", json.RawMessage(`{"reason":"startup"}`), answer)

	// 1. Threshold compaction is cancelled when compaction.auto=false.
	rawThresh := h.dispatchEvent("session_before_compact", json.RawMessage(`{
		"reason":"threshold",
		"preparation":{"firstKeptEntryId":"e1","tokensBefore":1000},
		"branchEntries":[{"id":"e1","type":"message","role":"user","content":"hi"}]
	}`), answer)
	var cancelRes struct {
		Cancel bool `json:"cancel"`
	}
	if err := json.Unmarshal(rawThresh, &cancelRes); err != nil || !cancelRes.Cancel {
		t.Fatalf("expected threshold compaction cancelled when auto=false, got %s (err=%v)", rawThresh, err)
	}

	// 2. Manual compaction proceeds even when compaction.auto=false.
	rawManual := h.dispatchEvent("session_before_compact", json.RawMessage(`{
		"reason":"manual",
		"preparation":{"firstKeptEntryId":"e1","tokensBefore":1000},
		"branchEntries":[{"id":"e1","type":"message","role":"user","content":"hi"}]
	}`), answer)
	var manualRes struct {
		Cancel bool `json:"cancel"`
	}
	_ = json.Unmarshal(rawManual, &manualRes)
	if manualRes.Cancel {
		t.Fatalf("expected manual compaction not cancelled when auto=false, got %s", rawManual)
	}

	// 3. Re-enable auto=true with buffer="20%": threshold below 80% is cancelled;
	//    agent_end above 80% triggers compact.
	if err := os.WriteFile(filepath.Join(tmp, "opencode.json"), []byte(`{
		"compaction": {
			"auto": true,
			"buffer": "20%"
		}
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	usageTokens := 7000
	answerBuf := func(method string, _ map[string]any) json.RawMessage {
		switch method {
		case "isProjectTrusted":
			return json.RawMessage(`{"trusted":true}`)
		case "getContextUsage":
			b, _ := json.Marshal(map[string]any{"tokens": usageTokens, "contextWindow": 10000})
			return b
		case "hasPendingMessages":
			return json.RawMessage(`{"pending":false}`)
		case "getSessionName":
			return json.RawMessage(`{"name":"test"}`)
		}
		return json.RawMessage(`{}`)
	}
	h.dispatchEvent("session_start", json.RawMessage(`{"reason":"reload"}`), answerBuf)

	// 7000 <= 10000 - 2000 (8000): threshold compaction cancelled.
	rawBelow := h.dispatchEvent("session_before_compact", json.RawMessage(`{
		"reason":"threshold",
		"preparation":{"firstKeptEntryId":"e1","tokensBefore":7000},
		"branchEntries":[]
	}`), answerBuf)
	cancelRes.Cancel = false
	_ = json.Unmarshal(rawBelow, &cancelRes)
	if !cancelRes.Cancel {
		t.Fatalf("expected threshold compaction cancelled below buffer threshold, got %s", rawBelow)
	}

	// 8500 > 8000: agent_end triggers async CompactWithOptions ("compact" call).
	usageTokens = 8500
	h.dispatchEvent("agent_end", json.RawMessage(`{}`), answerBuf)
	env := h.readFrame()
	if env.Type != "call" || env.Call == nil || env.Call.Method != "compact" {
		t.Fatalf("expected async compact call after agent_end, got %#v", env)
	}
	h.writeFrame(wireEnvelope{
		Type:       "call_result",
		ID:         env.ID,
		CallResult: &wireCallResult{Result: json.RawMessage(`{"summary":"ok"}`)},
	})
}

func TestCompactionKeepTokensBackgroundAndJobsWire(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("PIG_CODING_AGENT_DIR", filepath.Join(tmp, "pig-agent"))
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(tmp, "pi-agent"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "xdg"))

	if err := os.WriteFile(filepath.Join(tmp, "opencode.json"), []byte(`{
		"compaction": {
			"background": true,
			"keep": { "tokens": 20 }
		},
		"experimental": {
			"compaction_jobs": true
		}
	}`), 0o644); err != nil {
		t.Fatal(err)
	}

	h := startExtensionTestHost(t, tmp)
	var completeCalls atomic.Int32
	entriesJSON := `[
		{"id":"u1","parentId":"","type":"message","message":{"role":"user","content":"` + strings.Repeat("old-alpha ", 12) + `"}},
		{"id":"a1","parentId":"u1","type":"message","message":{"role":"assistant","content":"` + strings.Repeat("old-reply ", 12) + `"}},
		{"id":"u2","parentId":"a1","type":"message","message":{"role":"user","content":"recent prompt with enough words to exceed twelve tokens"}},
		{"id":"a2","parentId":"u2","type":"message","message":{"role":"assistant","content":"recent reply with enough words to exceed ten tokens"}}
	]`

	answer := func(method string, args map[string]any) json.RawMessage {
		switch method {
		case "isProjectTrusted":
			return json.RawMessage(`{"trusted":true}`)
		case "getContextUsage":
			return json.RawMessage(`{"tokens":75000,"contextWindow":100000}`)
		case "watchSessionLog":
			cursor := 0
			if c, ok := args["cursor"].(float64); ok {
				cursor = int(c)
			}
			if cursor > 0 {
				return json.RawMessage(`{"entries":[],"entryCount":4,"hasMore":false,"leafId":"a2"}`)
			}
			return json.RawMessage(`{"entries":` + entriesJSON + `,"entryCount":4,"hasMore":false,"leafId":"a2"}`)
		case "getSessionName":
			return json.RawMessage(`{"name":"compaction test"}`)
		case "getModelInfo":
			return json.RawMessage(`{"provider":"openai","id":"gpt-5"}`)
		case "getModel", "getModelAuth":
			return json.RawMessage(`{}`)
		case "complete":
			completeCalls.Add(1)
			return json.RawMessage(`{"content":[{"type":"text","text":"## Goal\nPre-generated summary"}]}`)
		case "hasPendingMessages":
			return json.RawMessage(`{"pending":false}`)
		}
		return json.RawMessage(`{}`)
	}

	h.dispatchEvent("session_start", json.RawMessage(`{"reason":"startup"}`), answer)

	// Start a real background shell via the shell tool (scoped to this runtimeState).
	shellArgs, _ := json.Marshal(map[string]any{
		"command":     "sleep 30",
		"description": "background compaction job test",
		"background":  true,
	})
	h.dispatch(wireRequest{Method: "tool_call", Tool: "shell", Args: shellArgs}, answer)
	t.Cleanup(func() {
		h.dispatchEvent("session_shutdown", json.RawMessage(`{}`), answer)
	})

	// 1. agent_end triggers background pre-generation asynchronously (calls complete once).
	h.dispatchEvent("agent_end", json.RawMessage(`{}`), answer)
	deadline := time.Now().Add(3 * time.Second)
	for completeCalls.Load() < 1 && time.Now().Before(deadline) {
		env := h.readFrame()
		if env.Type == "call" && env.Call != nil {
			var args map[string]any
			if len(env.Call.Args) > 0 {
				_ = json.Unmarshal(env.Call.Args, &args)
			}
			res := answer(env.Call.Method, args)
			if res == nil {
				res = json.RawMessage(`{}`)
			}
			h.writeFrame(wireEnvelope{
				Type:       "call_result",
				ID:         env.ID,
				CallResult: &wireCallResult{Result: res},
			})
		}
	}
	if got := completeCalls.Load(); got != 1 {
		t.Fatalf("expected 1 background complete call on agent_end, got %d", got)
	}
	// Yield briefly so the background goroutine finishes storing s.compaction.cached after complete returns.
	time.Sleep(25 * time.Millisecond)

	// 2. session_before_compact reuses cached pre-generated summary (completeCalls stays 1!)
	//    and appends <background-work> block for compaction_jobs, plus honors keep.tokens cut point ("u2").
	beforePayload := `{"reason":"manual","preparation":{"firstKeptEntryId":"u1","tokensBefore":500},"branchEntries":` + entriesJSON + `}`
	rawBefore := h.dispatchEvent("session_before_compact", json.RawMessage(beforePayload), answer)
	if got := completeCalls.Load(); got != 1 {
		t.Fatalf("expected cached background summary reuse without extra complete call, got completeCalls=%d", got)
	}
	var beforeOut struct {
		Compaction struct {
			Summary          string `json:"summary"`
			FirstKeptEntryID string `json:"firstKeptEntryId"`
			TokensBefore     int    `json:"tokensBefore"`
		} `json:"compaction"`
	}
	if err := json.Unmarshal(rawBefore, &beforeOut); err != nil {
		t.Fatalf("unmarshal session_before_compact reply %s: %v", rawBefore, err)
	}
	if beforeOut.Compaction.FirstKeptEntryID != "u2" {
		t.Fatalf("expected keep.tokens cut point at u2, got %q (raw=%s)", beforeOut.Compaction.FirstKeptEntryID, rawBefore)
	}
	if !strings.Contains(beforeOut.Compaction.Summary, "Pre-generated summary") {
		t.Fatalf("expected cached summary text, got %q", beforeOut.Compaction.Summary)
	}
	if !strings.Contains(beforeOut.Compaction.Summary, "<background-work>") || !strings.Contains(beforeOut.Compaction.Summary, "sleep 30") {
		t.Fatalf("expected <background-work> block from compaction_jobs, got %q", beforeOut.Compaction.Summary)
	}

	// 3. Second compaction with customInstructions bypasses cache and recomputes with keep.tokens.
	beforeCustom := `{"reason":"manual","customInstructions":"keep errors","preparation":{"firstKeptEntryId":"u1","tokensBefore":500},"branchEntries":` + entriesJSON + `}`
	_ = h.dispatchEvent("session_before_compact", json.RawMessage(beforeCustom), answer)
	if got := completeCalls.Load(); got != 2 {
		t.Fatalf("expected customInstructions to trigger fresh complete call, got completeCalls=%d", got)
	}
}

func TestCompactionCancelResetsCompactingAndRequiresNonEmptyLastEntryID(t *testing.T) {
	tmp := t.TempDir()
	st := newRuntimeState(tmp)
	autoFalse := false
	bgTrue := true
	st.mu.Lock()
	st.cfg = &OpenCodeConfig{
		Compaction: CompactionConfig{
			Auto:       &autoFalse,
			Background: &bgTrue,
		},
	}
	st.mu.Unlock()
	ctx := newTestSDKContext(t, tmp)

	// 1. Canceling in handleSessionBeforeCompact must ALWAYS reset s.compaction.compacting.
	st.compaction.setCompacting(true)
	res, err := st.handleSessionBeforeCompact(ctx, map[string]any{
		"reason": "threshold",
	})
	if err != nil {
		t.Fatalf("handleSessionBeforeCompact failed: %v", err)
	}
	if resMap, ok := res.(map[string]any); !ok || resMap["cancel"] != true {
		t.Fatalf("expected cancel=true when compaction.auto=false, got %#v", res)
	}
	st.compaction.mu.Lock()
	stillCompacting := st.compaction.compacting
	st.compaction.mu.Unlock()
	if stillCompacting {
		t.Fatal("expected s.compaction.compacting to be reset to false when compaction is canceled")
	}

	// 2. Cached compaction summary must NOT match when lastEntryID or cached.LastEntryID is empty.
	st.compaction.mu.Lock()
	st.compaction.cached = &cachedCompactionSummary{
		LastEntryID:      "entry-1",
		FirstKeptEntryID: "entry-1",
		TokensBefore:     500,
		Summary:          "stale cached summary",
	}
	st.compaction.mu.Unlock()

	resEmptyBranch, err := st.handleSessionBeforeCompact(ctx, map[string]any{
		"reason":        "manual",
		"branchEntries": []any{map[string]any{"id": "", "type": "message", "role": "user", "content": "hi"}},
	})
	if err != nil {
		t.Fatalf("handleSessionBeforeCompact manual failed: %v", err)
	}
	if resEmptyBranch != nil {
		t.Fatalf("expected empty lastEntryID not to match cached summary, got %#v", resEmptyBranch)
	}
}
