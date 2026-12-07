package pigopencode

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type wireEnvelope struct {
	Type       string          `json:"type"`
	ID         string          `json:"id,omitempty"`
	Register   *wireRegister   `json:"register,omitempty"`
	Ready      *wireReady      `json:"ready,omitempty"`
	Request    *wireRequest    `json:"request,omitempty"`
	Response   *wireResponse   `json:"response,omitempty"`
	Call       *wireCall       `json:"call,omitempty"`
	CallResult *wireCallResult `json:"call_result,omitempty"`
	Shutdown   *wireShutdown   `json:"shutdown,omitempty"`
}

type wireRegister struct {
	Handlers []struct {
		Event     string `json:"event"`
		HandlerID int    `json:"handler_id"`
	} `json:"handlers"`
}

type wireReady struct {
	Cwd   string          `json:"cwd"`
	Mode  string          `json:"mode"`
	Width int             `json:"width"`
	State json.RawMessage `json:"state,omitempty"`
}
type wireRequest struct {
	Method    string          `json:"method"`
	Tool      string          `json:"tool,omitempty"`
	Event     string          `json:"event,omitempty"`
	HandlerID int             `json:"handler_id,omitempty"`
	Args      json.RawMessage `json:"args,omitempty"`
}

type wireResponse struct {
	Result json.RawMessage `json:"result,omitempty"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

type wireCall struct {
	Method string          `json:"method"`
	Args   json.RawMessage `json:"args,omitempty"`
}

type wireCallResult struct {
	Result json.RawMessage `json:"result,omitempty"`
	Error  *wireErrorObj   `json:"error,omitempty"`
}

type wireErrorObj struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type wireShutdown struct {
	Reason string `json:"reason"`
}
type extTestHost struct {
	t        *testing.T
	conn     net.Conn
	done     chan error
	seq      int
	handlers map[string][]int
}

func startExtensionTestHost(t *testing.T, cwd string) *extTestHost {
	t.Helper()
	hostConn, extConn := net.Pipe()
	ext := Extension()
	done := make(chan error, 1)
	go func() {
		done <- ext.RunWithConn(extConn)
	}()
	h := &extTestHost{t: t, conn: hostConn, done: done, handlers: make(map[string][]int)}
	reg := h.readFrame()
	if reg.Type != "register" || reg.Register == nil {
		t.Fatalf("expected register frame, got %q", reg.Type)
	}
	for _, hd := range reg.Register.Handlers {
		h.handlers[hd.Event] = append(h.handlers[hd.Event], hd.HandlerID)
	}
	h.writeFrame(wireEnvelope{
		Type: "ready",
		Ready: &wireReady{
			Cwd:   cwd,
			Mode:  "tui",
			Width: 100,
			State: json.RawMessage(`{"hasUI":true}`),
		},
	})
	t.Cleanup(func() {
		h.writeFrame(wireEnvelope{Type: "shutdown", Shutdown: &wireShutdown{Reason: "test"}})
		_ = hostConn.Close()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Errorf("extension did not shut down cleanly")
		}
	})
	return h
}

func (h *extTestHost) writeFrame(env wireEnvelope) {
	h.t.Helper()
	data, err := json.Marshal(env)
	if err != nil {
		h.t.Fatalf("marshal frame: %v", err)
	}
	hdr := make([]byte, 4)
	binary.BigEndian.PutUint32(hdr, uint32(len(data)))
	if _, err := h.conn.Write(append(hdr, data...)); err != nil {
		h.t.Fatalf("write frame: %v", err)
	}
}

func (h *extTestHost) readFrame() wireEnvelope {
	h.t.Helper()
	_ = h.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var hdr [4]byte
	if _, err := io.ReadFull(h.conn, hdr[:]); err != nil {
		h.t.Fatalf("read frame header: %v", err)
	}
	n := binary.BigEndian.Uint32(hdr[:])
	buf := make([]byte, n)
	if _, err := io.ReadFull(h.conn, buf); err != nil {
		h.t.Fatalf("read frame body: %v", err)
	}
	var env wireEnvelope
	if err := json.Unmarshal(buf, &env); err != nil {
		h.t.Fatalf("unmarshal frame: %v", err)
	}
	return env
}
func (h *extTestHost) dispatchEvent(event string, args json.RawMessage, handler func(method string, args map[string]any) json.RawMessage) json.RawMessage {
	h.t.Helper()
	ids := h.handlers[event]
	if len(ids) == 0 {
		h.t.Fatalf("no registered handler for event %q", event)
	}
	var last json.RawMessage
	for _, id := range ids {
		last = h.dispatch(wireRequest{Method: "event", Event: event, HandlerID: id, Args: args}, handler)
	}
	return last
}

func (h *extTestHost) dispatchCommand(name, argStr string, handler func(method string, args map[string]any) json.RawMessage) {
	h.t.Helper()
	raw, _ := json.Marshal(argStr)
	h.dispatch(wireRequest{Method: "command", Tool: name, Args: raw}, handler)
}

func (h *extTestHost) dispatch(req wireRequest, handler func(method string, args map[string]any) json.RawMessage) json.RawMessage {
	h.t.Helper()
	h.seq++
	reqID := "req-" + string(rune('0'+h.seq%10)) + "-" + time.Now().Format("150405.000000")
	h.writeFrame(wireEnvelope{
		Type:    "request",
		ID:      reqID,
		Request: &req,
	})
	for {
		env := h.readFrame()
		switch env.Type {
		case "response":
			if env.Response != nil && env.Response.Error != nil {
				h.t.Fatalf("request %s (%s/%s) failed: %s", req.Method, req.Tool, req.Event, env.Response.Error.Message)
			}
			if env.Response != nil {
				return env.Response.Result
			}
			return nil
		case "call":
			var args map[string]any
			if len(env.Call.Args) > 0 {
				_ = json.Unmarshal(env.Call.Args, &args)
			}
			res := handler(env.Call.Method, args)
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
}

func TestAgentStepsAppendsMaxStepsPromptInContext(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("PIG_CODING_AGENT_DIR", filepath.Join(tmp, "pig-agent"))
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(tmp, "pi-agent"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "xdg"))

	cfgJSON := `{
		"default_agent": "reviewer",
		"agents": {
			"reviewer": {
				"description": "Bounded reviewer",
				"steps": 2
			},
			"unbounded": {
				"description": "Unbounded agent"
			}
		}
	}`
	if err := os.WriteFile(filepath.Join(tmp, "opencode.json"), []byte(cfgJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	h := startExtensionTestHost(t, tmp)
	var seenMaxTurnsCalls int
	var notifications []string
	answer := func(method string, args map[string]any) json.RawMessage {
		switch method {
		case "setRunMaxTurns":
			seenMaxTurnsCalls++
		case "ui.notify":
			if msg, ok := args["message"].(string); ok {
				notifications = append(notifications, msg)
			}
		case "projectTrustState":
			return json.RawMessage(`{"state":"trusted"}`)
		case "hasPendingMessages":
			return json.RawMessage(`{"pending":false}`)
		case "getSteeringMessages", "getFollowUpMessages":
			return json.RawMessage(`{"messages":[]}`)
		case "getBranch":
			return json.RawMessage(`{"entries":[]}`)
		case "getModelInfo":
			return json.RawMessage(`{}`)
		case "getThinkingLevel":
			return json.RawMessage(`{"level":"off"}`)
		case "getActiveTools":
			return json.RawMessage(`{"tools":[]}`)
		case "getAllTools":
			return json.RawMessage(`{"tools":[]}`)
		}
		return json.RawMessage(`{}`)
	}

	decodeContextResult := func(raw json.RawMessage) (msgs []map[string]any, unchanged bool) {
		t.Helper()
		var out struct {
			Messages  []map[string]any `json:"messages"`
			Unchanged bool             `json:"_pigContextUnchanged"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("decode context result %s: %v", raw, err)
		}
		return out.Messages, out.Unchanged
	}

	baseContext := json.RawMessage(`{"messages":[{"role":"user","content":"check this","timestamp":1}]}`)

	// 1. session_start loads opencode.json with default_agent="reviewer" (steps=2).
	h.dispatchEvent("session_start", json.RawMessage(`{"reason":"startup"}`), answer)

	// 2. First user message run: before_agent_start resets step count to 0.
	h.dispatchEvent("before_agent_start", json.RawMessage(`{"prompt":"check this","systemPromptOptions":{"selectedTools":[]}}`), answer)

	// Request 1 (step=1 < 2): unchanged, no appended assistant message.
	msgs1, unchanged1 := decodeContextResult(h.dispatchEvent("context", baseContext, answer))
	if !unchanged1 || len(msgs1) != 0 {
		t.Fatalf("request 1 (step=1 < 2): expected unchanged context, got unchanged=%v msgs=%v", unchanged1, msgs1)
	}

	// Request 2 (step=2 >= 2): appends trailing assistant message with exact upstream MAX_STEPS_PROMPT.
	msgs2, unchanged2 := decodeContextResult(h.dispatchEvent("context", baseContext, answer))
	if unchanged2 || len(msgs2) != 2 {
		t.Fatalf("request 2 (step=2 >= 2): expected 2 messages, got unchanged=%v len=%d", unchanged2, len(msgs2))
	}
	if msgs2[1]["role"] != "assistant" || msgs2[1]["content"] != maxStepsPrompt {
		t.Fatalf("request 2 trailing message = %#v, want assistant with maxStepsPrompt", msgs2[1])
	}

	// Request 3 in same run (step=3 >= 2): still appends trailing assistant message with exact MAX_STEPS_PROMPT.
	msgs3, unchanged3 := decodeContextResult(h.dispatchEvent("context", baseContext, answer))
	if unchanged3 || len(msgs3) != 2 {
		t.Fatalf("request 3 (step=3 >= 2): expected 2 messages, got unchanged=%v len=%d", unchanged3, len(msgs3))
	}
	if msgs3[1]["role"] != "assistant" || msgs3[1]["content"] != maxStepsPrompt {
		t.Fatalf("request 3 trailing message = %#v, want assistant with maxStepsPrompt", msgs3[1])
	}

	// 3. Next user message resets the step count.
	h.dispatchEvent("before_agent_start", json.RawMessage(`{"prompt":"next question","systemPromptOptions":{"selectedTools":[]}}`), answer)
	msgsNext1, unchangedNext1 := decodeContextResult(h.dispatchEvent("context", baseContext, answer))
	if !unchangedNext1 || len(msgsNext1) != 0 {
		t.Fatalf("next run request 1: expected unchanged context after reset, got unchanged=%v msgs=%v", unchangedNext1, msgsNext1)
	}
	msgsNext2, unchangedNext2 := decodeContextResult(h.dispatchEvent("context", baseContext, answer))
	if unchangedNext2 || len(msgsNext2) != 2 || msgsNext2[1]["content"] != maxStepsPrompt {
		t.Fatalf("next run request 2: expected maxStepsPrompt appended, got unchanged=%v msgs=%v", unchangedNext2, msgsNext2)
	}

	// 4. Switch to an agent without `steps`: never gets maxStepsPrompt.
	h.dispatchCommand("agents", "unbounded", answer)
	h.dispatchEvent("before_agent_start", json.RawMessage(`{"prompt":"unbounded task","systemPromptOptions":{"selectedTools":[]}}`), answer)
	for req := 1; req <= 3; req++ {
		msgs, unchanged := decodeContextResult(h.dispatchEvent("context", baseContext, answer))
		if !unchanged || len(msgs) != 0 {
			t.Fatalf("unbounded agent request %d: expected unchanged context, got unchanged=%v msgs=%v", req, unchanged, msgs)
		}
	}

	// 5. Never calls setRunMaxTurns and agent_end emits no step-limit warning.
	notifications = nil
	h.dispatchEvent("agent_end", json.RawMessage(`{"endReason":"max_turns"}`), answer)
	if seenMaxTurnsCalls != 0 {
		t.Fatalf("expected 0 setRunMaxTurns calls, got %d", seenMaxTurnsCalls)
	}
	for _, n := range notifications {
		if strings.Contains(n, "Maximum steps") || strings.Contains(n, "step limit") {
			t.Fatalf("unexpected step-limit notification on agent_end: %q", n)
		}
	}
}

func TestSpeedCommandSetsHostServiceTier(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("PIG_CODING_AGENT_DIR", filepath.Join(tmp, "pig-agent"))
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(tmp, "pi-agent"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "xdg"))

	h := startExtensionTestHost(t, tmp)

	var seenTiers []string
	var notifications []string
	answer := func(method string, args map[string]any) json.RawMessage {
		switch method {
		case "setServiceTier":
			if tier, ok := args["serviceTier"].(string); ok {
				seenTiers = append(seenTiers, tier)
			}
		case "ui.notify":
			if msg, ok := args["message"].(string); ok {
				notifications = append(notifications, msg)
			}
		}
		return json.RawMessage(`{}`)
	}

	// /speed fast -> maps to host serviceTier "priority" (upstream models-dev.ts).
	h.dispatchCommand("speed", "fast", answer)
	// /speed flex -> passes "flex".
	h.dispatchCommand("speed", "flex", answer)
	// /speed standard -> clears host serviceTier ("").
	h.dispatchCommand("speed", "standard", answer)
	// /speed bogus -> warns and does not call setServiceTier.
	h.dispatchCommand("speed", "bogus", answer)

	want := []string{"priority", "flex", ""}
	if !slices.Equal(seenTiers, want) {
		t.Fatalf("setServiceTier calls = %v, want %v", seenTiers, want)
	}
	if len(notifications) < 4 || !strings.Contains(notifications[len(notifications)-1], "Unknown speed tier") {
		t.Fatalf("unexpected notifications: %v", notifications)
	}
}

func TestQueueCommandUsesHostSteeringAndFollowUpQueues(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("PIG_CODING_AGENT_DIR", filepath.Join(tmp, "pig-agent"))
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(tmp, "pi-agent"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "xdg"))

	h := startExtensionTestHost(t, tmp)

	steering := []string{"urgent fix"}
	followUp := []string{"after that", "then tests"}
	var notifications []string
	var lastQueuedStatus string

	answer := func(method string, args map[string]any) json.RawMessage {
		switch method {
		case "getSteeringMessages":
			b, _ := json.Marshal(map[string]any{"messages": steering})
			return b
		case "getFollowUpMessages":
			b, _ := json.Marshal(map[string]any{"messages": followUp})
			return b
		case "removeSteeringMessage":
			idx := int(args["index"].(float64))
			removed := false
			if idx >= 0 && idx < len(steering) {
				steering = append(steering[:idx], steering[idx+1:]...)
				removed = true
			}
			b, _ := json.Marshal(map[string]any{"removed": removed})
			return b
		case "removeFollowUpMessage":
			idx := int(args["index"].(float64))
			removed := false
			if idx >= 0 && idx < len(followUp) {
				followUp = append(followUp[:idx], followUp[idx+1:]...)
				removed = true
			}
			b, _ := json.Marshal(map[string]any{"removed": removed})
			return b
		case "clearSteeringQueue":
			steering = []string{}
		case "clearFollowUpQueue":
			followUp = []string{}
		case "sendUserMessage":
			if content, ok := args["content"].(string); ok {
				deliverAs, _ := args["deliverAs"].(string)
				if opts, ok := args["options"].(map[string]any); ok && deliverAs == "" {
					deliverAs, _ = opts["deliverAs"].(string)
				}
				if deliverAs == "steer" {
					steering = append(steering, content)
				} else {
					followUp = append(followUp, content)
				}
			}
		case "ui.setStatus":
			if k, _ := args["key"].(string); k == "opencode:queued" {
				if text, ok := args["text"].(string); ok {
					lastQueuedStatus = text
				} else {
					lastQueuedStatus = ""
				}
			}
		case "ui.notify":
			if msg, ok := args["message"].(string); ok {
				notifications = append(notifications, msg)
			}
		}
		return json.RawMessage(`{}`)
	}

	// 1. /queue list shows steering + follow-up items in order.
	h.dispatchCommand("queue", "list", answer)
	if len(notifications) == 0 || !strings.Contains(notifications[0], "(steer) urgent fix") || !strings.Contains(notifications[0], "(queue) after that") {
		t.Fatalf("unexpected /queue list output: %v", notifications)
	}

	// 2. /queue steer 1 promotes followUp[0] ("after that") into steering queue.
	h.dispatchCommand("queue", "steer 1", answer)
	if !slices.Equal(steering, []string{"urgent fix", "after that"}) || !slices.Equal(followUp, []string{"then tests"}) {
		t.Fatalf("after steer 1: steering=%v followUp=%v", steering, followUp)
	}

	// 3. /queue drop 0 removes steering[0] ("urgent fix").
	h.dispatchCommand("queue", "drop 0", answer)
	if !slices.Equal(steering, []string{"after that"}) || !slices.Equal(followUp, []string{"then tests"}) {
		t.Fatalf("after drop 0: steering=%v followUp=%v", steering, followUp)
	}
	if lastQueuedStatus != `opencode:queued=["after that","then tests"]` {
		t.Fatalf("unexpected opencode:queued status: %q", lastQueuedStatus)
	}

	// 4. /queue clear empties both host queues.
	h.dispatchCommand("queue", "clear", answer)
	if len(steering) != 0 || len(followUp) != 0 {
		t.Fatalf("expected empty host queues after clear, got steering=%v followUp=%v", steering, followUp)
	}
	if lastQueuedStatus != "" && lastQueuedStatus != "opencode:queued=" {
		t.Fatalf("expected cleared opencode:queued status, got %q", lastQueuedStatus)
	}
}
