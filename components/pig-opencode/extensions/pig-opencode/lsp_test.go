package pigopencode

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Pi-in-Go/PiG/extensions/sdk"
)

// TestMockLSPHelperProcess acts as a real stdio JSON-RPC LSP server when
// invoked with GO_WANT_MOCK_LSP=1.
func TestMockLSPHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_MOCK_LSP") != "1" {
		return
	}
	reader := bufio.NewReader(os.Stdin)
	var seenInitOpts map[string]any
	seenEnv := os.Getenv("MOCK_LSP_ENV")
	for {
		contentLen := -1
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				os.Exit(0)
			}
			trimmed := strings.TrimRight(line, "\r\n")
			if trimmed == "" {
				break
			}
			if idx := strings.IndexByte(trimmed, ':'); idx > 0 {
				if strings.EqualFold(strings.TrimSpace(trimmed[:idx]), "Content-Length") {
					if n, err := strconv.Atoi(strings.TrimSpace(trimmed[idx+1:])); err == nil {
						contentLen = n
					}
				}
			}
		}
		if contentLen <= 0 {
			continue
		}
		buf := make([]byte, contentLen)
		if _, err := io.ReadFull(reader, buf); err != nil {
			os.Exit(0)
		}
		var msg struct {
			ID     *int64          `json:"id,omitempty"`
			Method string          `json:"method,omitempty"`
			Params json.RawMessage `json:"params,omitempty"`
		}
		if err := json.Unmarshal(buf, &msg); err != nil {
			continue
		}
		switch msg.Method {
		case "initialize":
			var p struct {
				InitializationOptions map[string]any `json:"initializationOptions"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			seenInitOpts = p.InitializationOptions
			writeMockLSPPacket(map[string]any{
				"jsonrpc": "2.0",
				"id":      *msg.ID,
				"result":  map[string]any{"capabilities": map[string]any{"textDocumentSync": 1}},
			})
		case "textDocument/didOpen", "textDocument/didChange":
			var p struct {
				TextDocument struct {
					URI  string `json:"uri"`
					Text string `json:"text"`
				} `json:"textDocument"`
				ContentChanges []struct {
					Text string `json:"text"`
				} `json:"contentChanges"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			text := p.TextDocument.Text
			if text == "" && len(p.ContentChanges) > 0 {
				text = p.ContentChanges[0].Text
			}
			var diags []map[string]any
			if strings.Contains(text, "BROKEN_SYMBOL") {
				diags = append(diags, map[string]any{
					"range": map[string]any{
						"start": map[string]any{"line": 1, "character": 4},
						"end":   map[string]any{"line": 1, "character": 17},
					},
					"severity": 1,
					"source":   "mock-lsp",
					"message":  fmt.Sprintf("undefined BROKEN_SYMBOL (env=%s init=%v)", seenEnv, seenInitOpts["strict"]),
				})
			}
			writeMockLSPPacket(map[string]any{
				"jsonrpc": "2.0",
				"method":  "textDocument/publishDiagnostics",
				"params": map[string]any{
					"uri":         p.TextDocument.URI,
					"diagnostics": diags,
				},
			})
		case "shutdown":
			if msg.ID != nil {
				writeMockLSPPacket(map[string]any{
					"jsonrpc": "2.0",
					"id":      *msg.ID,
					"result":  nil,
				})
			}
		case "exit":
			os.Exit(0)
		}
	}
}

func writeMockLSPPacket(v any) {
	b, _ := json.Marshal(v)
	fmt.Printf("Content-Length: %d\r\n\r\n%s", len(b), b)
}

func TestLSPManagerDiagnosticsAndConfigLifecycle(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	t.Setenv("PIG_CODING_AGENT_DIR", filepath.Join(tmp, "pig-agent"))
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(tmp, "pi-agent"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "xdg"))
	t.Setenv("MOCK_ENV_TOKEN", "lsp_ok_42")

	globalDir := filepath.Join(tmp, "xdg", "opencode")
	if err := os.MkdirAll(globalDir, 0o755); err != nil {
		t.Fatal(err)
	}
	globalCfg := map[string]any{
		"lsp": map[string]any{
			"mockgo": map[string]any{
				"command":    []string{exe, "-test.run=^TestMockLSPHelperProcess$"},
				"extensions": []string{".go"},
				"env": map[string]any{
					"GO_WANT_MOCK_LSP": "1",
					"MOCK_LSP_ENV":     "{env:MOCK_ENV_TOKEN}",
				},
				"initialization": map[string]any{
					"strict": true,
				},
			},
			"disabledsrv": map[string]any{
				"command":    []string{exe, "-test.run=^TestMockLSPHelperProcess$"},
				"extensions": []string{".py"},
				"disabled":   true,
			},
		},
	}
	rawGlobal, _ := json.Marshal(globalCfg)
	if err := os.WriteFile(filepath.Join(globalDir, "opencode.json"), rawGlobal, 0o644); err != nil {
		t.Fatal(err)
	}

	// Project overlay disables disabledsrv explicitly without wiping command/extensions
	// of mockgo when merged.
	projCfg := `{"lsp":{"mockgo":{"disabled":false}}}`
	if err := os.WriteFile(filepath.Join(tmp, "opencode.json"), []byte(projCfg), 0o644); err != nil {
		t.Fatal(err)
	}

	s := newRuntimeState("")
	s.reloadForCwdWithTrust(tmp, true)
	t.Cleanup(func() {
		s.lsp.shutdownAll()
	})
	cfg := s.getConfig()
	if cfg.LSPDisabled {
		t.Fatalf("expected LSPDisabled=false")
	}
	if got := cfg.LSPServers["mockgo"]; len(got.Command) != 2 || got.Disabled || got.Initialization["strict"] != true {
		t.Fatalf("unexpected merged mockgo config: %+v", got)
	}
	if !cfg.LSPServers["disabledsrv"].Disabled {
		t.Fatalf("expected disabledsrv to stay disabled")
	}

	ctx := newTestSDKContext(t, tmp)
	// 1. write tool on .go file with BROKEN_SYMBOL triggers mock LSP diagnostics.
	res, err := s.handleWrite(ctx, map[string]any{
		"path":    "main.go",
		"content": "package main\nfunc f() { _ = BROKEN_SYMBOL }\n",
	})
	if err != nil {
		t.Fatalf("handleWrite failed: %v", err)
	}
	tr, ok := res.(sdk.ToolResult)
	if !ok {
		t.Fatalf("expected ToolResult, got %T", res)
	}
	if !strings.Contains(tr.Content, "<diagnostics file=") || !strings.Contains(tr.Content, "Error [2:5] undefined BROKEN_SYMBOL (env=lsp_ok_42 init=true)") {
		t.Fatalf("expected LSP diagnostics in write output, got:\n%s", tr.Content)
	}
	detMap, _ := tr.Details.(map[string]any)
	if _, hasDiags := detMap["diagnostics"]; !hasDiags {
		t.Fatalf("expected structured diagnostics in Details, got %#v", tr.Details)
	}

	// 2. edit tool clearing BROKEN_SYMBOL sends didChange and clears diagnostics.
	editRes, err := s.handleEdit(ctx, map[string]any{
		"path":      "main.go",
		"oldString": "BROKEN_SYMBOL",
		"newString": "42",
	})
	if err != nil {
		t.Fatalf("handleEdit failed: %v", err)
	}
	etr := editRes.(sdk.ToolResult)
	if strings.Contains(etr.Content, "<diagnostics") {
		t.Fatalf("expected diagnostics to clear after fix, got:\n%s", etr.Content)
	}

	// 3. patch tool introducing BROKEN_SYMBOL also surfaces diagnostics.
	patchText := "*** Begin Patch\n*** Update File: main.go\n@@\n-func f() { _ = 42 }\n+func f() { _ = BROKEN_SYMBOL }\n*** End Patch"
	patchRes, err := s.handlePatch(ctx, map[string]any{"patchText": patchText})
	if err != nil {
		t.Fatalf("handlePatch failed: %v", err)
	}
	ptr := patchRes.(sdk.ToolResult)
	if !strings.Contains(ptr.Content, "Error [2:5] undefined BROKEN_SYMBOL") {
		t.Fatalf("expected LSP diagnostics in patch output, got:\n%s", ptr.Content)
	}

	// 4. Non-matching extension (.txt) and disabled server (.py) do not run diagnostics.
	txtRes, err := s.handleWrite(ctx, map[string]any{
		"path":    "notes.txt",
		"content": "BROKEN_SYMBOL\n",
	})
	if err != nil {
		t.Fatalf("handleWrite .txt failed: %v", err)
	}
	if strings.Contains(txtRes.(sdk.ToolResult).Content, "<diagnostics") {
		t.Fatalf("expected no diagnostics for .txt file")
	}
	pyRes, err := s.handleWrite(ctx, map[string]any{
		"path":    "script.py",
		"content": "x = BROKEN_SYMBOL\n",
	})
	if err != nil {
		t.Fatalf("handleWrite .py failed: %v", err)
	}
	if strings.Contains(pyRes.(sdk.ToolResult).Content, "<diagnostics") {
		t.Fatalf("expected no diagnostics for disabled .py LSP server")
	}

	// 5. Status snapshots show mockgo=connected and disabledsrv=disabled.
	snaps := s.lsp.statusSnapshots(cfg)
	if len(snaps) != 2 {
		t.Fatalf("expected 2 LSP status snapshots, got %+v", snaps)
	}
	if snaps[0].Name != "disabledsrv" || snaps[0].Status != "disabled" {
		t.Fatalf("unexpected snap[0]: %+v", snaps[0])
	}
	if snaps[1].Name != "mockgo" || snaps[1].Status != "connected" {
		t.Fatalf("unexpected snap[1]: %+v", snaps[1])
	}

	// 6. Project `lsp: false` disables all LSP servers and shuts down running clients.
	if err := os.WriteFile(filepath.Join(tmp, "opencode.json"), []byte(`{"lsp":false}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s.reloadForCwdWithTrust(tmp, true)
	cfg2 := s.getConfig()
	if !cfg2.LSPDisabled {
		t.Fatalf("expected LSPDisabled=true after lsp:false")
	}
	if diags := s.lsp.touchAndDiagnose(cfg2, tmp, filepath.Join(tmp, "main.go"), "BROKEN_SYMBOL\n", 100*time.Millisecond); len(diags) != 0 {
		t.Fatalf("expected no diagnostics when lsp:false, got %+v", diags)
	}
}

func TestLSPDeadlockSafetyAndCleanup(t *testing.T) {
	// 1. Duplicate response ID + server-initiated request does not deadlock readLoop.
	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()
	c := &lspClient{
		name:        "pipe-test",
		stdin:       stdinW,
		stdout:      stdoutR,
		pending:     make(map[int64]chan lspResponse),
		diagnostics: make(map[string][]lspDiagnostic),
		diagWaiters: make(map[string][]chan struct{}),
		versions:    make(map[string]int),
		done:        make(chan struct{}),
	}
	go func() {
		c.readLoop()
		c.closed.Store(true)
		close(c.done)
	}()

	// Drain stdin asynchronously so server-initiated replies don't block pipe.
	replyReceived := make(chan struct{}, 1)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := stdinR.Read(buf)
			if n > 0 && strings.Contains(string(buf[:n]), `"id":99`) {
				select {
				case replyReceived <- struct{}{}:
				default:
				}
			}
			if err != nil {
				return
			}
		}
	}()

	respCh := make(chan lspResponse, 1)
	c.pendingMu.Lock()
	c.pending[1] = respCh
	c.pendingMu.Unlock()

	writePacket := func(v any) {
		b, _ := json.Marshal(v)
		_, _ = fmt.Fprintf(stdoutW, "Content-Length: %d\r\n\r\n%s", len(b), b)
	}
	// Send duplicate responses for ID 1 plus a server-initiated request ID 99, then response for ID 2.
	writePacket(map[string]any{"jsonrpc": "2.0", "id": 1, "result": "first"})
	writePacket(map[string]any{"jsonrpc": "2.0", "id": 1, "result": "duplicate"})
	writePacket(map[string]any{"jsonrpc": "2.0", "id": 99, "method": "workspace/configuration", "params": map[string]any{}})

	respCh2 := make(chan lspResponse, 1)
	c.pendingMu.Lock()
	c.pending[2] = respCh2
	c.pendingMu.Unlock()
	writePacket(map[string]any{"jsonrpc": "2.0", "id": 2, "result": "second"})

	select {
	case r := <-respCh2:
		if string(r.Result) != `"second"` {
			t.Fatalf("unexpected response for id 2: %s", string(r.Result))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("readLoop deadlocked on duplicate response ID or server-initiated request")
	}
	select {
	case <-replyReceived:
	case <-time.After(2 * time.Second):
		t.Fatal("expected async reply to server-initiated request")
	}

	// 2. touchAndWait failure cleans up diagWaiters and reverts version increment.
	_ = stdinW.Close()
	_ = stdinR.Close()
	c.closed.Store(false) // exercise sendPacket write error path while c.done is still open
	if diags := c.touchAndWait("file:///tmp/x.go", "go", "package x", 50*time.Millisecond); diags != nil {
		t.Fatalf("expected nil diagnostics on send failure, got %+v", diags)
	}
	c.diagMu.Lock()
	if len(c.diagWaiters["file:///tmp/x.go"]) != 0 {
		c.diagMu.Unlock()
		t.Fatalf("expected diagWaiters cleaned up on send failure")
	}
	if v, ok := c.versions["file:///tmp/x.go"]; ok || v != 0 {
		c.diagMu.Unlock()
		t.Fatalf("expected version reverted/deleted on didOpen failure, got %d (ok=%v)", v, ok)
	}
	c.diagMu.Unlock()

	// 3. Shutdown closes stdout cleanly and unblocks readLoop.
	c.shutdown()
	select {
	case <-c.done:
	case <-time.After(2 * time.Second):
		t.Fatal("expected shutdown to close stdout and complete c.done")
	}
	_ = stdoutW.Close()
}

func TestLSPEnsureClientDifferentRootDirAndStubbornShutdown(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh unavailable")
	}
	dir1 := t.TempDir()
	dir2 := t.TempDir()
	// Helper script that responds to initialize/shutdown JSON-RPC but intentionally ignores exit (sleeps).
	script := filepath.Join(t.TempDir(), "lsp_stub.sh")
	shBody := `#!/bin/sh
while IFS= read -r line; do
  line=$(printf '%s' "$line" | tr -d '\r')
  case "$line" in
    Content-Length:*)
      len=${line#Content-Length: }
      ;;
    "")
      if [ -n "$len" ] && [ "$len" -gt 0 ] 2>/dev/null; then
        body=$(dd bs=1 count="$len" 2>/dev/null)
        case "$body" in
          *'"method":"initialize"'*)
            resp='{"jsonrpc":"2.0","id":1,"result":{"capabilities":{}}}'
            printf 'Content-Length: %d\r\n\r\n%s' "${#resp}" "$resp"
            ;;
          *'"method":"shutdown"'*)
            sleep 10 &
            ;;
        esac
        len=""
      fi
      ;;
  esac
done
`
	if err := os.WriteFile(script, []byte(shBody), 0o755); err != nil {
		t.Fatal(err)
	}
	srv := LSPServerConfig{Command: []string{"sh", script}, Extensions: []string{".go"}}
	mgr := newLSPManager()
	defer mgr.shutdownAll()

	c1, err := mgr.ensureClient("stub", srv, dir1)
	if err != nil {
		t.Fatalf("ensureClient dir1: %v", err)
	}
	// Race concurrent ensureClient calls across different rootDirs.
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = mgr.ensureClient("stub", srv, dir2)
	}()
	go func() {
		defer wg.Done()
		_, _ = mgr.ensureClient("stub", srv, dir2)
	}()
	wg.Wait()

	// Overwritten c1 must be shut down even though dir2 won.
	select {
	case <-c1.done:
	case <-time.After(3 * time.Second):
		t.Fatal("expected overwritten c1 client to be shut down cleanly")
	}
}
