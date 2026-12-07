package pigopencode

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/MichaelKinsy/PiG/extensions/sdk/clihook"
)

func init() {
	clihook.Register(handleCLIHook)
}

// handleCLIHook implements OpenCode CLI subcommands (`debug`, `session`, `stats`,
// `auth list|export|import|switch`, `uninstall`) via PiG's clihook.Register before
// PiG parses its own command line. Unrecognized invocations pass through unchanged.
func handleCLIHook(env clihook.Env) clihook.Result {
	if len(env.Args) == 0 {
		return clihook.Result{Args: env.Args}
	}
	cmd := strings.ToLower(strings.TrimSpace(env.Args[0]))
	rest := env.Args[1:]
	switch cmd {
	case "debug":
		return clihook.Result{Handled: true, Exit: runCLIDebug(env, rest)}
	case "session":
		return clihook.Result{Handled: true, Exit: runCLISession(env, rest)}
	case "stats":
		return clihook.Result{Handled: true, Exit: runCLIStats(env, rest)}
	case "auth":
		if len(rest) > 0 {
			switch strings.ToLower(strings.TrimSpace(rest[0])) {
			case "list", "export", "import", "switch":
				return clihook.Result{Handled: true, Exit: runCLIAuth(env, rest)}
			}
		}
		return clihook.Result{Args: env.Args}
	case "uninstall":
		return clihook.Result{Handled: true, Exit: runCLIUninstall(env, rest)}
	default:
		return clihook.Result{Args: env.Args}
	}
}

func cliCwd(env clihook.Env) string {
	if wd, err := os.Getwd(); err == nil && wd != "" {
		return wd
	}
	return "."
}

func cliGlobalPaths(env clihook.Env) map[string]string {
	home, _ := os.UserHomeDir()
	xdgConfig := env.Getenv("XDG_CONFIG_HOME")
	if xdgConfig == "" && home != "" {
		xdgConfig = filepath.Join(home, ".config")
	}
	xdgData := env.Getenv("XDG_DATA_HOME")
	if xdgData == "" && home != "" {
		xdgData = filepath.Join(home, ".local", "share")
	}
	xdgCache := env.Getenv("XDG_CACHE_HOME")
	if xdgCache == "" && home != "" {
		xdgCache = filepath.Join(home, ".cache")
	}
	xdgState := env.Getenv("XDG_STATE_HOME")
	if xdgState == "" && home != "" {
		xdgState = filepath.Join(home, ".local", "state")
	}
	dataDir := filepath.Join(xdgData, "opencode")
	return map[string]string{
		"home":   home,
		"data":   dataDir,
		"config": filepath.Join(xdgConfig, "opencode"),
		"cache":  filepath.Join(xdgCache, "opencode"),
		"state":  filepath.Join(xdgState, "opencode"),
		"tmp":    os.TempDir(),
		"bin":    filepath.Join(dataDir, "bin"),
		"log":    filepath.Join(dataDir, "log"),
		"db":     filepath.Join(dataDir, "opencode.db"),
		"repos":  filepath.Join(dataDir, "repos"),
	}
}

func runCLIDebug(env clihook.Env, args []string) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		_, _ = fmt.Fprintln(env.Stdout, "Usage: opencode debug <agents|config|paths> [args]")
		return 0
	}
	sub := strings.ToLower(strings.TrimSpace(args[0]))
	subArgs := args[1:]
	switch sub {
	case "paths":
		paths := cliGlobalPaths(env)
		if len(subArgs) > 0 && !strings.HasPrefix(subArgs[0], "-") {
			key := strings.ToLower(strings.TrimSpace(subArgs[0]))
			if v, ok := paths[key]; ok {
				_, _ = fmt.Fprintln(env.Stdout, v)
				return 0
			}
			_, _ = fmt.Fprintf(env.Stderr, "Unknown path key: %s\n", key)
			return 1
		}
		keys := make([]string, 0, len(paths))
		for k := range paths {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			_, _ = fmt.Fprintf(env.Stdout, "%-8s %s\n", k, paths[k])
		}
		return 0
	case "agents":
		cfg := LoadOpenCodeConfig(cliCwd(env))
		names := make([]string, 0, len(BuiltinAgents())+len(cfg.CustomAgents))
		seen := make(map[string]bool)
		for name := range BuiltinAgents() {
			if cfg.DisabledAgents[name] {
				continue
			}
			seen[name] = true
			names = append(names, name)
		}
		for name, ag := range cfg.CustomAgents {
			if seen[name] || ag.Disabled || cfg.DisabledAgents[name] {
				continue
			}
			names = append(names, name)
		}
		sort.Strings(names)
		for _, n := range names {
			_, _ = fmt.Fprintln(env.Stdout, n)
		}
		return 0
	case "config":
		cfg := LoadOpenCodeConfig(cliCwd(env))
		if len(cfg.LoadedFiles) == 0 {
			_, _ = fmt.Fprintln(env.Stdout, "No configuration files loaded.")
			return 0
		}
		for _, f := range cfg.LoadedFiles {
			_, _ = fmt.Fprintln(env.Stdout, f)
		}
		return 0
	default:
		_, _ = fmt.Fprintf(env.Stderr, "Unknown debug subcommand: %s\n", sub)
		return 1
	}
}

func cliSessionsDir(env clihook.Env) string {
	agentDir := strings.TrimSpace(env.Getenv("PIG_CODING_AGENT_DIR"))
	if agentDir == "" {
		agentDir = strings.TrimSpace(env.Getenv("PI_CODING_AGENT_DIR"))
	}
	if agentDir == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			agentDir = filepath.Join(home, ".pig", "agent")
		}
	}
	return filepath.Join(agentDir, "sessions")
}

type cliSessionMeta struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Cwd     string `json:"cwd,omitempty"`
	Path    string `json:"path"`
	Updated int64  `json:"updated"`
}

func listCLISessions(env clihook.Env) []cliSessionMeta {
	root := cliSessionsDir(env)
	var out []cliSessionMeta
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(strings.ToLower(d.Name()), ".jsonl") {
			return nil
		}
		info, serr := d.Info()
		if serr != nil {
			return nil
		}
		id := strings.TrimSuffix(d.Name(), ".jsonl")
		title := id
		cwd := ""
		if data, rerr := os.ReadFile(p); rerr == nil {
			for _, line := range strings.Split(string(data), "\n") {
				line = strings.TrimSpace(line)
				if line == "" {
					continue
				}
				var rec map[string]any
				if json.Unmarshal([]byte(line), &rec) != nil {
					continue
				}
				if t, _ := rec["type"].(string); t == "session" {
					if sid, _ := rec["id"].(string); sid != "" {
						id = sid
					}
					if c, _ := rec["cwd"].(string); c != "" {
						cwd = c
					}
				}
				if t, _ := rec["type"].(string); t == "session_info" {
					if name, _ := rec["name"].(string); name != "" {
						title = name
					}
				}
			}
		}
		out = append(out, cliSessionMeta{
			ID:      id,
			Title:   title,
			Cwd:     cwd,
			Path:    p,
			Updated: info.ModTime().UnixMilli(),
		})
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Updated > out[j].Updated })
	return out
}

func runCLISession(env clihook.Env, args []string) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		_, _ = fmt.Fprintln(env.Stdout, "Usage: opencode session <list|delete|export|import> [args]")
		return 0
	}
	sub := strings.ToLower(strings.TrimSpace(args[0]))
	subArgs := args[1:]
	switch sub {
	case "list":
		asJSON := false
		for _, a := range subArgs {
			if a == "--format=json" || a == "--json" || a == "json" {
				asJSON = true
			}
		}
		list := listCLISessions(env)
		if asJSON {
			enc := json.NewEncoder(env.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(list)
			return 0
		}
		if len(list) == 0 {
			_, _ = fmt.Fprintln(env.Stdout, "No sessions found.")
			return 0
		}
		for _, s := range list {
			ts := time.UnixMilli(s.Updated).Format("2006-01-02 15:04")
			_, _ = fmt.Fprintf(env.Stdout, "%-36s  %s  %s\n", s.ID, ts, s.Title)
		}
		return 0
	case "delete":
		if len(subArgs) == 0 {
			_, _ = fmt.Fprintln(env.Stderr, "Usage: opencode session delete <sessionID>")
			return 1
		}
		target := strings.TrimSpace(subArgs[0])
		for _, s := range listCLISessions(env) {
			if s.ID == target || strings.HasPrefix(s.ID, target) {
				if err := os.Remove(s.Path); err != nil {
					_, _ = fmt.Fprintf(env.Stderr, "Failed to delete session %s: %v\n", s.ID, err)
					return 1
				}
				_, _ = fmt.Fprintf(env.Stdout, "Deleted session %s\n", s.ID)
				return 0
			}
		}
		_, _ = fmt.Fprintf(env.Stderr, "Session not found: %s\n", target)
		return 1
	case "export":
		list := listCLISessions(env)
		if len(list) == 0 {
			_, _ = fmt.Fprintln(env.Stderr, "No sessions found.")
			return 1
		}
		target := list[0]
		if len(subArgs) > 0 && !strings.HasPrefix(subArgs[0], "-") {
			want := strings.TrimSpace(subArgs[0])
			found := false
			for _, s := range list {
				if s.ID == want || strings.HasPrefix(s.ID, want) {
					target = s
					found = true
					break
				}
			}
			if !found {
				_, _ = fmt.Fprintf(env.Stderr, "Session not found: %s\n", want)
				return 1
			}
		}
		raw, err := os.ReadFile(target.Path)
		if err != nil {
			_, _ = fmt.Fprintf(env.Stderr, "Failed to read session %s: %v\n", target.ID, err)
			return 1
		}
		var entries []any
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			var rec any
			if json.Unmarshal([]byte(line), &rec) == nil {
				entries = append(entries, rec)
			}
		}
		payload := map[string]any{
			"info":    target,
			"entries": entries,
		}
		enc := json.NewEncoder(env.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(payload)
		return 0
	case "import":
		if len(subArgs) == 0 {
			_, _ = fmt.Fprintln(env.Stderr, "Usage: opencode session import <file>")
			return 1
		}
		data, err := os.ReadFile(subArgs[0])
		if err != nil {
			_, _ = fmt.Fprintf(env.Stderr, "Failed to read %s: %v\n", subArgs[0], err)
			return 1
		}
		var payload struct {
			Info    cliSessionMeta `json:"info"`
			Entries []any          `json:"entries"`
		}
		if err := json.Unmarshal(data, &payload); err != nil {
			_, _ = fmt.Fprintf(env.Stderr, "Invalid session JSON: %v\n", err)
			return 1
		}
		id := strings.TrimSpace(payload.Info.ID)
		if id == "" {
			id = fmt.Sprintf("imported-%d", time.Now().UnixMilli())
		}
		dir := cliSessionsDir(env)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			_, _ = fmt.Fprintf(env.Stderr, "Failed to create sessions dir: %v\n", err)
			return 1
		}
		dst := filepath.Join(dir, id+".jsonl")
		var buf strings.Builder
		for _, entry := range payload.Entries {
			if b, merr := json.Marshal(entry); merr == nil {
				buf.Write(b)
				buf.WriteByte('\n')
			}
		}
		if err := os.WriteFile(dst, []byte(buf.String()), 0o600); err != nil {
			_, _ = fmt.Fprintf(env.Stderr, "Failed to write %s: %v\n", dst, err)
			return 1
		}
		_, _ = fmt.Fprintf(env.Stdout, "Imported session %s\n", id)
		return 0
	default:
		_, _ = fmt.Fprintf(env.Stderr, "Unknown session subcommand: %s\n", sub)
		return 1
	}
}

func runCLIStats(env clihook.Env, _ []string) int {
	list := listCLISessions(env)
	_, _ = fmt.Fprintf(env.Stdout, "Sessions: %d\n", len(list))
	if len(list) > 0 {
		_, _ = fmt.Fprintf(env.Stdout, "Latest:   %s (%s)\n", list[0].Title, time.UnixMilli(list[0].Updated).Format(time.RFC3339))
	}
	return 0
}

func cliAuthPath(env clihook.Env) string {
	agentDir := strings.TrimSpace(env.Getenv("PIG_CODING_AGENT_DIR"))
	if agentDir == "" {
		agentDir = strings.TrimSpace(env.Getenv("PI_CODING_AGENT_DIR"))
	}
	if agentDir == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			agentDir = filepath.Join(home, ".pig", "agent")
		}
	}
	return filepath.Join(agentDir, "auth.json")
}

func runCLIAuth(env clihook.Env, args []string) int {
	if len(args) == 0 {
		return 1
	}
	sub := strings.ToLower(strings.TrimSpace(args[0]))
	subArgs := args[1:]
	authPath := cliAuthPath(env)
	readAuth := func() map[string]any {
		out := map[string]any{}
		if raw, err := os.ReadFile(authPath); err == nil {
			_ = json.Unmarshal(raw, &out)
		}
		return out
	}
	switch sub {
	case "list":
		auth := readAuth()
		asJSON := false
		for _, a := range subArgs {
			if a == "--format=json" || a == "--json" || a == "json" {
				asJSON = true
			}
		}
		names := make([]string, 0, len(auth))
		for k := range auth {
			names = append(names, k)
		}
		sort.Strings(names)
		if asJSON {
			enc := json.NewEncoder(env.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(names)
			return 0
		}
		if len(names) == 0 {
			_, _ = fmt.Fprintln(env.Stdout, "No authenticated integrations.")
			return 0
		}
		for _, n := range names {
			_, _ = fmt.Fprintln(env.Stdout, n)
		}
		return 0
	case "export":
		auth := readAuth()
		if len(subArgs) > 0 && !strings.HasPrefix(subArgs[0], "-") {
			target := strings.TrimSpace(subArgs[0])
			if v, ok := auth[target]; ok {
				auth = map[string]any{target: v}
			} else {
				auth = map[string]any{}
			}
		}
		if f, ok := env.Stdout.(*os.File); ok {
			if fi, err := f.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
				_, _ = fmt.Fprintln(env.Stderr, "Warning: the output contains secrets; redirect it to a file or pipe it to auth import")
			}
		}
		enc := json.NewEncoder(env.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(auth)
		return 0
	case "import":
		var raw []byte
		var err error
		if len(subArgs) == 0 || subArgs[0] == "-" {
			raw, err = io.ReadAll(env.Stdin)
		} else {
			raw, err = os.ReadFile(subArgs[0])
		}
		if err != nil {
			_, _ = fmt.Fprintf(env.Stderr, "Failed to read credentials: %v\n", err)
			return 1
		}
		var incoming map[string]any
		if err := json.Unmarshal(raw, &incoming); err != nil {
			_, _ = fmt.Fprintf(env.Stderr, "Invalid credentials JSON: %v\n", err)
			return 1
		}
		existing := readAuth()
		for k, v := range incoming {
			existing[k] = v
		}
		if err := os.MkdirAll(filepath.Dir(authPath), 0o700); err != nil {
			_, _ = fmt.Fprintf(env.Stderr, "Failed to prepare auth dir: %v\n", err)
			return 1
		}
		encoded, _ := json.MarshalIndent(existing, "", "  ")
		if err := atomicWriteFile(authPath, encoded, 0o600); err != nil {
			_, _ = fmt.Fprintf(env.Stderr, "Failed to write auth.json: %v\n", err)
			return 1
		}
		_ = os.Chmod(authPath, 0o600)
		_, _ = fmt.Fprintf(env.Stdout, "Imported %d credential(s)\n", len(incoming))
		return 0
	case "switch":
		if len(subArgs) == 0 {
			_, _ = fmt.Fprintln(env.Stderr, "Usage: opencode auth switch <provider> [credential]")
			return 1
		}
		auth := readAuth()
		target := strings.TrimSpace(subArgs[0])
		if _, ok := auth[target]; !ok {
			_, _ = fmt.Fprintf(env.Stderr, "Integration not found: %s\n", target)
			return 1
		}
		_, _ = fmt.Fprintf(env.Stdout, "Active integration: %s\n", target)
		return 0
	}
	return 1
}

func runCLIUninstall(env clihook.Env, args []string) int {
	dryRun := false
	for _, a := range args {
		if a == "--dry-run" {
			dryRun = true
		}
	}
	exe, _ := os.Executable()
	paths := cliGlobalPaths(env)
	if dryRun {
		_, _ = fmt.Fprintf(env.Stdout, "Would remove binary: %s\n", exe)
		_, _ = fmt.Fprintf(env.Stdout, "Keeping data/config/state:\n  data:   %s\n  config: %s\n  state:  %s\n", paths["data"], paths["config"], paths["state"])
		return 0
	}
	_, _ = fmt.Fprintf(env.Stdout, "To uninstall pig-opencode, remove %s or run `pig piglet remove pig-opencode`.\n", exe)
	return 0
}
