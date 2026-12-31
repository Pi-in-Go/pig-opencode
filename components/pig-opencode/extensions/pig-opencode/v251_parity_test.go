package pigopencode

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Pi-in-Go/PiG/extensions/sdk"
)

func TestV251ShellCwdRenameToWorkdir(t *testing.T) {
	shellSchema := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []any{"command"},
		"properties": map[string]any{
			"command": map[string]any{"type": "string"},
			"workdir": map[string]any{"type": "string"},
		},
	}

	got, ok := RepairToolInputForTool("shell", map[string]any{
		"command": "pwd",
		"cwd":     "/tmp/work",
	}, shellSchema).(map[string]any)
	if !ok {
		t.Fatalf("expected map from RepairToolInputForTool")
	}
	if got["workdir"] != "/tmp/work" {
		t.Fatalf("expected cwd renamed to workdir, got %#v", got)
	}
	if _, hasCwd := got["cwd"]; hasCwd {
		t.Fatalf("expected cwd removed after rename, got %#v", got)
	}

	// Explicit workdir wins over cwd.
	kept, ok := RepairToolInputForTool("shell", map[string]any{
		"command": "pwd",
		"cwd":     "/tmp/ignored",
		"workdir": "/tmp/kept",
	}, shellSchema).(map[string]any)
	if !ok || kept["workdir"] != "/tmp/kept" {
		t.Fatalf("expected explicit workdir to win, got %#v", kept)
	}
	if _, hasCwd := kept["cwd"]; hasCwd {
		t.Fatalf("expected cwd stripped when workdir present, got %#v", kept)
	}

	// Non-shell closed schemas drop cwd like any unknown property.
	other, ok := RepairToolInputForTool("read", map[string]any{
		"command": "pwd",
		"cwd":     "/tmp/work",
	}, shellSchema).(map[string]any)
	if !ok {
		t.Fatalf("expected map for non-shell repair")
	}
	if _, hasWorkdir := other["workdir"]; hasWorkdir {
		t.Fatalf("non-shell tool must not rename cwd to workdir: %#v", other)
	}
}

func TestV251CodeModeFetchRedirectsAndNonASCIISearch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/dest", http.StatusFound)
		case "/dest":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("arrived"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	st := newRuntimeState(t.TempDir())
	st.reloadForCwdWithTrust(t.TempDir(), false)
	// Allow webfetch in test state.
	st.mu.Lock()
	st.cfg.PermissionRules = append(st.cfg.PermissionRules, PermissionRule{
		Permission: "webfetch",
		Pattern:    "*",
		Action:     ActionAllow,
	})
	st.mu.Unlock()
	ctx := newTestSDKContext(t, "")

	// 1. redirect: "manual" returns 302 without following.
	manRaw, err := st.codeModeFetch(ctx, map[string]any{
		"url":      srv.URL + "/redirect",
		"redirect": "manual",
	})
	if err != nil {
		t.Fatalf("manual redirect failed: %v", err)
	}
	man := manRaw.(map[string]any)
	if man["status"] != http.StatusFound || man["redirected"] != false {
		t.Fatalf("expected 302 with redirected=false, got %#v", man)
	}
	hdrs := man["headers"].(map[string]string)
	if !strings.HasSuffix(hdrs["location"], "/dest") {
		t.Fatalf("expected location header ending in /dest, got %#v", hdrs)
	}

	// 2. redirect: "error" fails with TypeError prefix.
	_, errMode := st.codeModeFetch(ctx, map[string]any{
		"url":      srv.URL + "/redirect",
		"redirect": "error",
	})
	if errMode == nil || !strings.HasPrefix(errMode.Error(), "TypeError:") {
		t.Fatalf("expected TypeError for redirect=error, got %v", errMode)
	}

	// 3. redirect: "follow" follows and sets redirected=true.
	folRaw, err := st.codeModeFetch(ctx, map[string]any{
		"url":      srv.URL + "/redirect",
		"redirect": "follow",
	})
	if err != nil {
		t.Fatalf("follow redirect failed: %v", err)
	}
	fol := folRaw.(map[string]any)
	if fol["status"] != http.StatusOK || fol["redirected"] != true || fol["body"] != "arrived" {
		t.Fatalf("expected 200 redirected=true body=arrived, got %#v", fol)
	}

	// 4. JS runtime checks (if node/bun is installed).
	if bin := resolveJSRuntime(); bin != "" {
		catalog := []map[string]any{
			{"namespace": "notes", "name": "notes.find", "description": "搜索记录"},
			{"namespace": "notes", "name": "notes.menu", "description": "Lister le menu du café"},
		}
		catJSON, _ := json.Marshal(catalog)
		res, jsErr := st.runJSCodeMode(ctx, bin, `
const cjk = search({ query: "记录" }).map(x => x.name);
const nfd = search({ query: "cafe\u0301" }).map(x => x.name);
const errName = await fetch(`+jsonQuote(srv.URL+"/redirect")+`, { redirect: "error" }).catch(e => e.name);
const man = await fetch(`+jsonQuote(srv.URL+"/redirect")+`, { redirect: "manual" });
return { cjk, nfd, errName, manStatus: man.status, manRedirected: man.redirected };
`, string(catJSON), nil)
		if jsErr != nil {
			t.Fatalf("runJSCodeMode failed: %v", jsErr)
		}
		tr := res.(sdk.ToolResult)
		var out struct {
			CJK           []string `json:"cjk"`
			NFD           []string `json:"nfd"`
			ErrName       string   `json:"errName"`
			ManStatus     int      `json:"manStatus"`
			ManRedirected bool     `json:"manRedirected"`
		}
		if err := json.Unmarshal([]byte(tr.Content), &out); err != nil {
			t.Fatalf("unmarshal JS result %q: %v", tr.Content, err)
		}
		if len(out.CJK) != 1 || out.CJK[0] != "notes.find" {
			t.Fatalf("expected CJK search match notes.find, got %#v", out.CJK)
		}
		if len(out.NFD) != 1 || out.NFD[0] != "notes.menu" {
			t.Fatalf("expected NFD accent search match notes.menu, got %#v", out.NFD)
		}
		if out.ErrName != "TypeError" || out.ManStatus != 302 || out.ManRedirected {
			t.Fatalf("unexpected JS fetch redirect behavior: %+v", out)
		}
	}
}

func jsonQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestV251ExecuteDescriptionAndParallelToolPrompt(t *testing.T) {
	execDesc := executeToolDescription
	if execDesc == "" {
		t.Fatal("expected execute tool description to be non-empty")
	}
	if len(execDesc) > 2048 {
		t.Fatalf("execute description length %d exceeds 2048 limit", len(execDesc))
	}
	if !strings.Contains(execDesc, "Promise.allSettled") || !strings.Contains(execDesc, "run dependent steps in order") {
		t.Fatalf("execute description missing v2.5.1 Code Mode guidance: %q", execDesc)
	}

	const wantLine = "- Run independent tool calls in parallel. They run at the same time, so they can't depend on each other."
	if !strings.Contains(openCodeBasePrompt, wantLine) {
		t.Fatalf("openCodeBasePrompt missing v2.5.1 parallel tool guidance")
	}
	for _, tpl := range []struct {
		name string
		text string
	}{
		{"gpt.txt", promptGPT},
		{"gpt-6.2.txt", promptGPT62},
		{"gpt-astra.txt", promptGPTAstra},
	} {
		if !strings.Contains(tpl.text, wantLine) {
			t.Fatalf("template %s missing v2.5.1 parallel tool guidance", tpl.name)
		}
	}
}

func TestV251ConfigGlobalNestedOpenCodeAndMacOSMDMPaths(t *testing.T) {
	const machine = "/Library/Managed Preferences/ai.opencode.managed.plist"
	gotValid := macOSPreferencePathsForUser("alex")
	if len(gotValid) != 2 || gotValid[0] != "/Library/Managed Preferences/alex/ai.opencode.managed.plist" || gotValid[1] != machine {
		t.Fatalf("unexpected macOSPreferencePathsForUser(alex): %#v", gotValid)
	}
	for _, bad := range []string{"", ".", "..", "../../tmp/evil", "a/b", "a\x00b"} {
		got := macOSPreferencePathsForUser(bad)
		if len(got) != 1 || got[0] != machine {
			t.Fatalf("macOSPreferencePathsForUser(%q) = %#v, want [%q]", bad, got, machine)
		}
	}

	tmp := t.TempDir()
	xdg := filepath.Join(tmp, "xdg")
	globalDir := filepath.Join(xdg, "opencode")
	nestedProject := filepath.Join(globalDir, ".opencode")
	if err := os.MkdirAll(nestedProject, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(globalDir, "opencode.json"), []byte(`{"username":"global-user"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nestedProject, "opencode.json"), []byte(`{"timezone":"UTC"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// Ancestor above globalDir must NOT be loaded when cwd == globalDir.
	if err := os.WriteFile(filepath.Join(tmp, "opencode.json"), []byte(`{"username":"ancestor-leak"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("OPENCODE_DISABLE_PROJECT_CONFIG", "")
	cfg := LoadOpenCodeConfigWithTrust(globalDir, true)
	if cfg.Username != "global-user" {
		t.Fatalf("expected global username without ancestor leak, got %q", cfg.Username)
	}
	if cfg.Timezone != "UTC" {
		t.Fatalf("expected nested global .opencode/opencode.json timezone=UTC, got %q", cfg.Timezone)
	}
}
