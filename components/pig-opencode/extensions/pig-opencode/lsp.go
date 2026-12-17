package pigopencode

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultLSPInitTimeout = 3 * time.Second
	defaultLSPDiagTimeout = 250 * time.Millisecond
)

type lspDiagnostic struct {
	Range struct {
		Start struct {
			Line      int `json:"line"`
			Character int `json:"character"`
		} `json:"start"`
	} `json:"range"`
	Severity int    `json:"severity"` // 1=Error, 2=Warning, 3=Info, 4=Hint
	Source   string `json:"source,omitempty"`
	Message  string `json:"message"`
}

type lspFormattedDiagnostic struct {
	Server   string `json:"server"`
	Severity int    `json:"severity"`
	Line     int    `json:"line"`   // 1-based
	Column   int    `json:"column"` // 1-based
	Source   string `json:"source,omitempty"`
	Message  string `json:"message"`
}

func (d lspFormattedDiagnostic) String() string {
	label := "Info"
	switch d.Severity {
	case 1:
		label = "Error"
	case 2:
		label = "Warning"
	case 3:
		label = "Info"
	case 4:
		label = "Hint"
	}
	return fmt.Sprintf("%s [%d:%d] %s", label, d.Line, d.Column, d.Message)
}

type lspStatusSnapshot struct {
	Name   string
	Status string // "connected" | "configured" | "disabled" | "error"
	Error  string
}

type lspResponse struct {
	Result json.RawMessage `json:"result,omitempty"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

type lspManager struct {
	mu      sync.Mutex
	clients map[string]*lspClient
	errors  map[string]string
}

func newLSPManager() *lspManager {
	return &lspManager{
		clients: make(map[string]*lspClient),
		errors:  make(map[string]string),
	}
}

func pathToFileURI(absPath string) string {
	slash := filepath.ToSlash(filepath.Clean(absPath))
	if runtime.GOOS == "windows" && !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	u := url.URL{Scheme: "file", Path: slash}
	return u.String()
}

func matchesLSPExtensions(absPath string, exts []string) bool {
	if len(exts) == 0 {
		return true
	}
	fileExt := strings.ToLower(filepath.Ext(absPath))
	if fileExt == "" {
		return false
	}
	for _, allowed := range exts {
		norm := strings.ToLower(strings.TrimSpace(allowed))
		if norm == "" {
			continue
		}
		if norm == "*" || norm == ".*" {
			return true
		}
		if !strings.HasPrefix(norm, ".") {
			norm = "." + norm
		}
		if norm == fileExt {
			return true
		}
	}
	return false
}

func lspLanguageID(absPath string) string {
	switch strings.ToLower(filepath.Ext(absPath)) {
	case ".go":
		return "go"
	case ".ts":
		return "typescript"
	case ".tsx":
		return "typescriptreact"
	case ".js":
		return "javascript"
	case ".jsx":
		return "javascriptreact"
	case ".py":
		return "python"
	case ".rs":
		return "rust"
	case ".json", ".jsonc":
		return "json"
	case ".md":
		return "markdown"
	case ".sh", ".bash", ".zsh":
		return "shellscript"
	default:
		return strings.TrimPrefix(strings.ToLower(filepath.Ext(absPath)), ".")
	}
}

// touchAndDiagnose notifies any configured, enabled LSP servers matching absPath
// of the file's updated contents and collects any published diagnostics within waitTimeout.
func (m *lspManager) touchAndDiagnose(cfg *OpenCodeConfig, cwd, absPath string, content string, waitTimeout time.Duration) []lspFormattedDiagnostic {
	if m == nil || cfg == nil || cfg.LSPDisabled || len(cfg.LSPServers) == 0 || absPath == "" {
		return nil
	}
	if waitTimeout <= 0 {
		waitTimeout = defaultLSPDiagTimeout
	}
	if cwd == "" {
		cwd = filepath.Dir(absPath)
	}

	names := make([]string, 0, len(cfg.LSPServers))
	for name, srv := range cfg.LSPServers {
		if srv.Disabled || len(srv.Command) == 0 {
			continue
		}
		if matchesLSPExtensions(absPath, srv.Extensions) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	sort.Strings(names)

	uri := pathToFileURI(absPath)
	langID := lspLanguageID(absPath)
	var out []lspFormattedDiagnostic

	for _, name := range names {
		srv := cfg.LSPServers[name]
		client, err := m.ensureClient(name, srv, cwd)
		if err != nil {
			continue
		}
		diags := client.touchAndWait(uri, langID, content, waitTimeout)
		for _, d := range diags {
			line := d.Range.Start.Line + 1
			if line < 1 {
				line = 1
			}
			col := d.Range.Start.Character + 1
			if col < 1 {
				col = 1
			}
			sev := d.Severity
			if sev <= 0 {
				sev = 1
			}
			out = append(out, lspFormattedDiagnostic{
				Server:   name,
				Severity: sev,
				Line:     line,
				Column:   col,
				Source:   d.Source,
				Message:  strings.TrimSpace(d.Message),
			})
		}
	}
	return out
}

func (m *lspManager) ensureClient(name string, srv LSPServerConfig, rootDir string) (*lspClient, error) {
	m.mu.Lock()
	existing := m.clients[name]
	if existing != nil && existing.alive() && existing.rootDir == rootDir {
		m.mu.Unlock()
		return existing, nil
	}
	if existing != nil {
		delete(m.clients, name)
		go existing.shutdown()
	}
	m.mu.Unlock()

	client, err := startLSPClient(name, srv, rootDir)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		m.errors[name] = err.Error()
		return nil, err
	}
	delete(m.errors, name)
	// Another goroutine may have raced; close ours if matching, otherwise shut down overwritten prev.
	if prev := m.clients[name]; prev != nil {
		if prev.alive() && prev.rootDir == rootDir {
			go client.shutdown()
			return prev, nil
		}
		go prev.shutdown()
	}
	m.clients[name] = client
	return client, nil
}

func (m *lspManager) shutdownAll() {
	if m == nil {
		return
	}
	m.mu.Lock()
	list := make([]*lspClient, 0, len(m.clients))
	for k, c := range m.clients {
		list = append(list, c)
		delete(m.clients, k)
	}
	m.errors = make(map[string]string)
	m.mu.Unlock()

	for _, c := range list {
		c.shutdown()
	}
}

func (m *lspManager) statusSnapshots(cfg *OpenCodeConfig) []lspStatusSnapshot {
	if cfg == nil {
		return nil
	}
	names := make([]string, 0, len(cfg.LSPServers))
	for name := range cfg.LSPServers {
		names = append(names, name)
	}
	sort.Strings(names)

	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]lspStatusSnapshot, 0, len(names))
	for _, name := range names {
		srv := cfg.LSPServers[name]
		if cfg.LSPDisabled || srv.Disabled {
			out = append(out, lspStatusSnapshot{Name: name, Status: "disabled"})
			continue
		}
		if c := m.clients[name]; c != nil && c.alive() {
			out = append(out, lspStatusSnapshot{Name: name, Status: "connected"})
			continue
		}
		if errMsg := m.errors[name]; errMsg != "" {
			out = append(out, lspStatusSnapshot{Name: name, Status: "error", Error: errMsg})
			continue
		}
		out = append(out, lspStatusSnapshot{Name: name, Status: "configured"})
	}
	return out
}

type lspClient struct {
	name        string
	cfg         LSPServerConfig
	rootDir     string
	cmd         *exec.Cmd
	stdin       io.WriteCloser
	stdout      io.ReadCloser
	writeMu     sync.Mutex
	nextID      atomic.Int64
	pendingMu   sync.Mutex
	pending     map[int64]chan lspResponse
	diagMu      sync.Mutex
	diagnostics map[string][]lspDiagnostic
	diagWaiters map[string][]chan struct{}
	versions    map[string]int
	closed      atomic.Bool
	shutting    atomic.Bool
	done        chan struct{}
}

func startLSPClient(name string, srv LSPServerConfig, rootDir string) (*lspClient, error) {
	if len(srv.Command) == 0 || strings.TrimSpace(srv.Command[0]) == "" {
		return nil, fmt.Errorf("lsp server %q has empty command", name)
	}
	cmdArgs := make([]string, len(srv.Command))
	for i, tok := range srv.Command {
		cmdArgs[i] = expandEnvTokens(tok)
	}
	cmd := exec.Command(cmdArgs[0], cmdArgs[1:]...)
	cmd.Dir = rootDir
	if len(srv.Env) > 0 {
		env := os.Environ()
		for k, v := range srv.Env {
			env = append(env, fmt.Sprintf("%s=%s", k, expandEnvTokens(v)))
		}
		cmd.Env = env
	}
	setProcAttr(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	cmd.Stderr = io.Discard

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, err
	}

	c := &lspClient{
		name:        name,
		cfg:         srv,
		rootDir:     rootDir,
		cmd:         cmd,
		stdin:       stdin,
		stdout:      stdout,
		pending:     make(map[int64]chan lspResponse),
		diagnostics: make(map[string][]lspDiagnostic),
		diagWaiters: make(map[string][]chan struct{}),
		versions:    make(map[string]int),
		done:        make(chan struct{}),
	}

	go func() {
		c.readLoop()
		_ = cmd.Wait()
		c.closed.Store(true)
		close(c.done)
	}()

	initParams := map[string]any{
		"processId": os.Getpid(),
		"rootUri":   pathToFileURI(rootDir),
		"workspaceFolders": []map[string]any{
			{"name": filepath.Base(rootDir), "uri": pathToFileURI(rootDir)},
		},
		"capabilities": map[string]any{
			"textDocument": map[string]any{
				"publishDiagnostics": map[string]any{
					"relatedInformation": true,
				},
				"synchronization": map[string]any{
					"didSave": true,
				},
			},
		},
	}
	if len(srv.Initialization) > 0 {
		initParams["initializationOptions"] = srv.Initialization
	}

	ctx, cancel := context.WithTimeout(context.Background(), defaultLSPInitTimeout)
	defer cancel()
	if _, err := c.request(ctx, "initialize", initParams); err != nil {
		c.shutdown()
		return nil, fmt.Errorf("lsp initialize %q failed: %w", name, err)
	}
	if err := c.notify("initialized", map[string]any{}); err != nil {
		c.shutdown()
		return nil, fmt.Errorf("lsp initialized %q failed: %w", name, err)
	}
	return c, nil
}

func (c *lspClient) alive() bool {
	if c == nil || c.closed.Load() {
		return false
	}
	select {
	case <-c.done:
		return false
	default:
		return true
	}
}

func (c *lspClient) sendPacket(payload any) error {
	if !c.alive() {
		return fmt.Errorf("lsp client %q closed", c.name)
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	header := fmt.Sprintf("Content-Length: %d\r\n\r\n", len(body))
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if _, err := io.WriteString(c.stdin, header); err != nil {
		return err
	}
	_, err = c.stdin.Write(body)
	return err
}

func (c *lspClient) notify(method string, params any) error {
	return c.sendPacket(map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  params,
	})
}

func (c *lspClient) request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := c.nextID.Add(1)
	ch := make(chan lspResponse, 1)
	c.pendingMu.Lock()
	c.pending[id] = ch
	c.pendingMu.Unlock()
	defer func() {
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
	}()

	if err := c.sendPacket(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	}); err != nil {
		return nil, err
	}

	select {
	case resp := <-ch:
		if resp.Error != nil {
			return nil, fmt.Errorf("rpc error %d: %s", resp.Error.Code, resp.Error.Message)
		}
		return resp.Result, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.done:
		return nil, fmt.Errorf("lsp client %q exited", c.name)
	}
}

func (c *lspClient) readLoop() {
	reader := bufio.NewReader(c.stdout)
	for {
		contentLen := -1
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				c.failAllPending()
				return
			}
			trimmed := strings.TrimRight(line, "\r\n")
			if trimmed == "" {
				break
			}
			if idx := strings.IndexByte(trimmed, ':'); idx > 0 {
				key := strings.TrimSpace(trimmed[:idx])
				val := strings.TrimSpace(trimmed[idx+1:])
				if strings.EqualFold(key, "Content-Length") {
					if n, convErr := strconv.Atoi(val); convErr == nil {
						contentLen = n
					}
				}
			}
		}
		if contentLen <= 0 || contentLen > 16*1024*1024 {
			continue
		}
		buf := make([]byte, contentLen)
		if _, err := io.ReadFull(reader, buf); err != nil {
			c.failAllPending()
			return
		}
		c.handleMessage(buf)
	}
}

func (c *lspClient) failAllPending() {
	c.pendingMu.Lock()
	for id, ch := range c.pending {
		select {
		case ch <- lspResponse{Error: &struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		}{Code: -32000, Message: "lsp stream closed"}}:
		default:
		}
		delete(c.pending, id)
	}
	c.pendingMu.Unlock()
}

func (c *lspClient) handleMessage(raw []byte) {
	var msg struct {
		ID     *int64          `json:"id,omitempty"`
		Method string          `json:"method,omitempty"`
		Params json.RawMessage `json:"params,omitempty"`
		Result json.RawMessage `json:"result,omitempty"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error,omitempty"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		return
	}
	if msg.ID != nil && msg.Method == "" {
		c.pendingMu.Lock()
		ch := c.pending[*msg.ID]
		c.pendingMu.Unlock()
		if ch != nil {
			select {
			case ch <- lspResponse{Result: msg.Result, Error: msg.Error}:
			default:
			}
		}
		return
	}
	if msg.Method == "textDocument/publishDiagnostics" {
		var p struct {
			URI         string          `json:"uri"`
			Diagnostics []lspDiagnostic `json:"diagnostics"`
		}
		if json.Unmarshal(msg.Params, &p) == nil && p.URI != "" {
			c.diagMu.Lock()
			c.diagnostics[p.URI] = p.Diagnostics
			waiters := c.diagWaiters[p.URI]
			delete(c.diagWaiters, p.URI)
			c.diagMu.Unlock()
			for _, w := range waiters {
				close(w)
			}
		}
		return
	}
	// Reply cleanly to server-initiated requests (e.g. workspace/configuration) off readLoop
	// so stdin backpressure cannot deadlock incoming responses.
	if msg.ID != nil && msg.Method != "" {
		reqID := *msg.ID
		go func() {
			if c.shutting.Load() || !c.alive() {
				return
			}
			_ = c.sendPacket(map[string]any{
				"jsonrpc": "2.0",
				"id":      reqID,
				"result":  nil,
			})
		}()
	}
}

func (c *lspClient) removeDiagWaiterLocked(uri string, waitCh chan struct{}) {
	if list := c.diagWaiters[uri]; len(list) > 0 {
		kept := list[:0]
		for _, ch := range list {
			if ch != waitCh {
				kept = append(kept, ch)
			}
		}
		if len(kept) == 0 {
			delete(c.diagWaiters, uri)
		} else {
			c.diagWaiters[uri] = kept
		}
	}
}

func (c *lspClient) touchAndWait(uri, langID, content string, waitTimeout time.Duration) []lspDiagnostic {
	if !c.alive() {
		return nil
	}
	waitCh := make(chan struct{})
	c.diagMu.Lock()
	ver := c.versions[uri] + 1
	c.versions[uri] = ver
	c.diagWaiters[uri] = append(c.diagWaiters[uri], waitCh)
	c.diagMu.Unlock()

	var err error
	if ver == 1 {
		err = c.notify("textDocument/didOpen", map[string]any{
			"textDocument": map[string]any{
				"uri":        uri,
				"languageId": langID,
				"version":    ver,
				"text":       content,
			},
		})
	} else {
		err = c.notify("textDocument/didChange", map[string]any{
			"textDocument": map[string]any{
				"uri":     uri,
				"version": ver,
			},
			"contentChanges": []map[string]any{
				{"text": content},
			},
		})
	}
	if err != nil {
		c.diagMu.Lock()
		c.removeDiagWaiterLocked(uri, waitCh)
		if c.versions[uri] == ver {
			if ver <= 1 {
				delete(c.versions, uri)
			} else {
				c.versions[uri] = ver - 1
			}
		}
		c.diagMu.Unlock()
		return nil
	}
	_ = c.notify("textDocument/didSave", map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"text":         content,
	})

	timer := time.NewTimer(waitTimeout)
	defer timer.Stop()
	select {
	case <-waitCh:
	case <-timer.C:
	case <-c.done:
	}

	c.diagMu.Lock()
	defer c.diagMu.Unlock()
	// Clean up waiter if we timed out before publishDiagnostics arrived.
	c.removeDiagWaiterLocked(uri, waitCh)
	diags := c.diagnostics[uri]
	if len(diags) == 0 {
		return nil
	}
	cp := make([]lspDiagnostic, len(diags))
	copy(cp, diags)
	return cp
}

func (c *lspClient) shutdown() {
	if c == nil || c.shutting.Swap(true) {
		return
	}
	if !c.closed.Load() {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		_, _ = c.request(ctx, "shutdown", nil)
		cancel()
		_ = c.notify("exit", nil)
	}
	c.closed.Store(true)
	c.writeMu.Lock()
	if c.stdin != nil {
		_ = c.stdin.Close()
	}
	c.writeMu.Unlock()

	select {
	case <-c.done:
		if c.stdout != nil {
			_ = c.stdout.Close()
		}
	case <-time.After(250 * time.Millisecond):
		killProcessGroup(c.cmd)
		if c.stdout != nil {
			_ = c.stdout.Close()
		}
		select {
		case <-c.done:
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// formatLSPDiagnosticsOutput formats LSP diagnostics into OpenCode's
// `<diagnostics file="...">...</diagnostics>` block and structured details.
func formatLSPDiagnosticsOutput(absPath string, diags []lspFormattedDiagnostic) (string, []map[string]any) {
	if len(diags) == 0 {
		return "", nil
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "\n\n<diagnostics file=%q>\n", absPath)
	structured := make([]map[string]any, 0, len(diags))
	for _, d := range diags {
		fmt.Fprintf(&b, "%s\n", d.String())
		structured = append(structured, map[string]any{
			"server":   d.Server,
			"severity": d.Severity,
			"line":     d.Line,
			"column":   d.Column,
			"source":   d.Source,
			"message":  d.Message,
		})
	}
	b.WriteString("</diagnostics>")
	return b.String(), structured
}

func (s *runtimeState) collectLSPDiagnosticsForFile(absPath string, fallbackContent string) (string, []map[string]any) {
	if s == nil || s.lsp == nil || absPath == "" {
		return "", nil
	}
	cfg := s.getConfig()
	if cfg == nil || cfg.LSPDisabled || len(cfg.LSPServers) == 0 {
		return "", nil
	}
	content := fallbackContent
	if data, err := os.ReadFile(absPath); err == nil {
		content = string(data)
	}
	s.mu.RLock()
	cwd := s.cwd
	s.mu.RUnlock()
	diags := s.lsp.touchAndDiagnose(cfg, cwd, absPath, content, defaultLSPDiagTimeout)
	return formatLSPDiagnosticsOutput(absPath, diags)
}
