package pigopencode

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"testing"
	"time"

	"github.com/MichaelKinsy/PiG/extensions/sdk"
)

// newTestSDKContext starts an in-memory sdk.Extension over net.Pipe() with a minimal
// fake host that responds to host calls with empty/default JSON results, and returns
// a real host-backed sdk.Context usable in unit tests without recover() wrappers.
func newTestSDKContext(t *testing.T, cwd string) sdk.Context {
	t.Helper()
	if cwd == "" {
		cwd = t.TempDir()
	}
	extConn, hostConn := net.Pipe()
	ext := sdk.New("pig-opencode-test")
	ctxCh := make(chan sdk.Context, 1)
	ext.Command("__test_ctx", "capture test context", func(ctx sdk.Context, _ string) error {
		ctxCh <- ctx
		return nil
	})
	done := make(chan error, 1)
	go func() {
		done <- ext.RunWithConn(extConn)
	}()

	readFrame := func() ([]byte, error) {
		var hdr [4]byte
		if _, err := io.ReadFull(hostConn, hdr[:]); err != nil {
			return nil, err
		}
		buf := make([]byte, binary.BigEndian.Uint32(hdr[:]))
		if _, err := io.ReadFull(hostConn, buf); err != nil {
			return nil, err
		}
		return buf, nil
	}
	writeFrame := func(v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		var hdr [4]byte
		binary.BigEndian.PutUint32(hdr[:], uint32(len(b)))
		if _, err := hostConn.Write(hdr[:]); err != nil {
			return err
		}
		_, err = hostConn.Write(b)
		return err
	}

	// Read register frame.
	if _, err := readFrame(); err != nil {
		t.Fatalf("read register frame: %v", err)
	}
	// Send ready frame.
	if err := writeFrame(map[string]any{
		"type": "ready",
		"ready": map[string]any{
			"cwd":   cwd,
			"width": 120,
			"state": map[string]any{
				"hasUI": false,
			},
		},
	}); err != nil {
		t.Fatalf("write ready frame: %v", err)
	}

	// Serve host loop in background.
	go func() {
		for {
			raw, err := readFrame()
			if err != nil {
				return
			}
			var env struct {
				Type string `json:"type"`
				ID   string `json:"id"`
				Call *struct {
					Method string          `json:"method"`
					Args   json.RawMessage `json:"args"`
				} `json:"call"`
			}
			if json.Unmarshal(raw, &env) != nil {
				return
			}
			if env.Type == "call" && env.Call != nil {
				var res any = map[string]any{}
				var callErr map[string]any
				switch env.Call.Method {
				case "getBranch":
					res = map[string]any{"entries": []any{}}
				case "getAllTools":
					res = map[string]any{"tools": []any{}}
				case "getActiveTools":
					res = map[string]any{"tools": []any{}}
				case "getThinkingLevel":
					res = map[string]any{"level": "off"}
				case "isIdle":
					res = map[string]any{"idle": true}
				case "hasPendingMessages":
					res = map[string]any{"pending": false}
				case "getSteeringMessages", "getFollowUpMessages":
					callErr = map[string]any{"message": "host queue unavailable in test"}
				case "getSessionID":
					res = map[string]any{"sessionId": "test-session"}
				case "getSessionName":
					res = map[string]any{"name": nil}
				case "getSessionFile":
					res = map[string]any{"path": nil}
				case "getContextUsage":
					res = map[string]any{"usage": nil}
				case "getModelInfo":
					res = map[string]any{"model": nil}
				case "modelRegistry.getAvailable", "modelRegistry.getRegisteredProviderIDs":
					res = map[string]any{"models": []any{}, "providers": []any{}}
				case "getFlag":
					res = map[string]any{"value": nil}
				}
				if callErr != nil {
					_ = writeFrame(map[string]any{
						"type": "call_result",
						"id":   env.ID,
						"call_result": map[string]any{
							"error": callErr,
						},
					})
				} else {
					rawRes, _ := json.Marshal(res)
					_ = writeFrame(map[string]any{
						"type": "call_result",
						"id":   env.ID,
						"call_result": map[string]any{
							"result": json.RawMessage(rawRes),
						},
					})
				}
			}
		}
	}()

	// Trigger __test_ctx command to obtain a live sdk.Context.
	if err := writeFrame(map[string]any{
		"type": "request",
		"id":   "req-test-ctx",
		"request": map[string]any{
			"method": "command",
			"tool":   "__test_ctx",
			"args":   map[string]any{"args": ""},
		},
	}); err != nil {
		t.Fatalf("write __test_ctx request: %v", err)
	}

	var ctx sdk.Context
	select {
	case ctx = <-ctxCh:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for test sdk.Context")
	}

	t.Cleanup(func() {
		_ = writeFrame(map[string]any{
			"type":     "shutdown",
			"shutdown": map[string]any{"reason": "test done"},
		})
		_ = hostConn.Close()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	})
	return ctx
}
