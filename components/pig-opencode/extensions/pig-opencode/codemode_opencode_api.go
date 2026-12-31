package pigopencode

import (
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Pi-in-Go/PiG/extensions/sdk"
)

// codeModeOpenCodeAPIOrigin is the synthetic origin opencode:///... URLs map to.
const codeModeOpenCodeAPIOrigin = "http://opencode.local"

// codeModeOpenCodeAPIAllowed is the curated list of OpenCode API endpoints
// exposed to Code Mode `fetch("opencode:///api/...")` calls (OpenCode v2.7.0
// packages/core/src/codemode/api.ts `allowed`). A trailing `*` matches the path
// itself or any child segment; `/*` matches only child segments.
var codeModeOpenCodeAPIAllowed = []string{
	// Sessions: hand work to other sessions, follow it and answer what they ask.
	"GET /api/session",
	"POST /api/session",
	"GET /api/session/active",
	"GET /api/session/{sessionID}",
	"PATCH /api/session/{sessionID}",
	"DELETE /api/session/{sessionID}",
	"POST /api/session/{sessionID}/fork",
	"POST /api/session/{sessionID}/agent",
	"POST /api/session/{sessionID}/model",
	"POST /api/session/{sessionID}/prompt",
	"POST /api/session/{sessionID}/command",
	"POST /api/session/{sessionID}/synthetic",
	"POST /api/session/{sessionID}/compact",
	"POST /api/session/{sessionID}/interrupt",
	"POST /api/session/{sessionID}/generate",
	"POST /api/experimental/session/{sessionID}/wait",
	"GET /api/session/{sessionID}/context",
	"GET /api/session/{sessionID}/diff",
	"* /api/session/{sessionID}/inbox*",
	"GET /api/session/{sessionID}/message*",
	"GET /api/session/{sessionID}/form*",
	"POST /api/session/{sessionID}/form/{formID}/reply",
	"GET /api/session/{sessionID}/permission*",
	"GET /api/form",
	"GET /api/permission/request",
	// Scheduling and background jobs.
	"* /api/experimental/automation*",
	"GET /api/experimental/job",
	"POST /api/experimental/job/{id}/cancel",
	// Where the session is: location, projects, worktrees and version control.
	"* /api/location*",
	"* /api/project*",
	"* /api/worktree*",
	"* /api/vcs*",
	// What's available.
	"GET /api/info",
	"GET /api/agent*",
	"GET /api/command",
	"GET /api/skill",
	"GET /api/model*",
	"GET /api/provider*",
	"GET /api/reference",
	"GET /api/experimental/usage/limits",
	"GET /api/mcp",
	"GET /api/mcp/resource",
	"POST /api/experimental/mcp/{server}/connect",
	"POST /api/experimental/mcp/{server}/disconnect",
	"GET /api/plugin",
	"POST /api/plugin/check",
	// Generation (excluding the deprecated `POST /api/experimental/generate`),
	// and the stored blobs it returns.
	"* /api/experimental/generate/*",
	"* /api/experimental/blob*",
}

// HEAD and OPTIONS are intentionally omitted: no OpenAPI route declares them,
// and HttpRouter auto-routes HEAD to GET, which would bypass `GET ...`
// `opencode_api` permission deny rules.
var codeModeOpenCodeAPIMethods = map[string]bool{
	"GET": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true,
}

var codeModeOpenCodeAPIRequestMethods = map[string]bool{
	"GET": true, "HEAD": true, "OPTIONS": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true,
}

var (
	codeModeOpenCodeAPIParamRE         = regexp.MustCompile(`\{[^/}]+\}`)
	codeModeOpenCodeAPIEncodedUnresrve = regexp.MustCompile(`(?i)%(?:2[de]|3[0-9]|4[1-9a-f]|5[0-9af]|6[1-9a-f]|7[0-9ae])`)
)

type codeModeOpenCodeAPIPattern struct {
	method    string
	raw       string
	segments  []string
	prefix    bool
	childOnly bool
}

var codeModeOpenCodeAPIParsed = func() []codeModeOpenCodeAPIPattern {
	out := make([]codeModeOpenCodeAPIPattern, 0, len(codeModeOpenCodeAPIAllowed))
	for _, pattern := range codeModeOpenCodeAPIAllowed {
		space := strings.IndexByte(pattern, ' ')
		if space < 0 {
			continue
		}
		method := pattern[:space]
		raw := pattern[space+1:]
		childOnly := strings.HasSuffix(raw, "/*")
		prefix := childOnly || strings.HasSuffix(raw, "*")
		base := raw
		if childOnly {
			base = strings.TrimSuffix(raw, "/*")
		} else if prefix {
			base = strings.TrimSuffix(raw, "*")
		}
		out = append(out, codeModeOpenCodeAPIPattern{
			method:    method,
			raw:       raw,
			segments:  strings.Split(base, "/"),
			prefix:    prefix,
			childOnly: childOnly,
		})
	}
	return out
}()

// codeModeOpenCodeAPIMatchedPattern returns the opencode_api wildcard pattern
// for a concrete request, or "" when the route is not exposed.
func codeModeOpenCodeAPIMatchedPattern(method, pathname string) string {
	if !codeModeOpenCodeAPIMethods[method] {
		return ""
	}
	actual := strings.Split(pathname, "/")
	for _, entry := range codeModeOpenCodeAPIParsed {
		if entry.method != "*" && entry.method != method {
			continue
		}
		min := len(entry.segments)
		if entry.childOnly {
			min++
		}
		if entry.prefix {
			if len(actual) < min {
				continue
			}
		} else if len(actual) != len(entry.segments) {
			continue
		}
		matched := true
		for i, expected := range entry.segments {
			segment := actual[i]
			if strings.HasPrefix(expected, "{") {
				if segment == "" {
					matched = false
					break
				}
				continue
			}
			if segment != expected {
				matched = false
				break
			}
		}
		if matched {
			return method + " " + codeModeOpenCodeAPIParamRE.ReplaceAllString(entry.raw, "*")
		}
	}
	return ""
}

// codeModeOpenCodeAPIPath validates an opencode:///api/... URL and returns the
// canonical API path and query (packages/core/src/codemode/api.ts `path`).
func codeModeOpenCodeAPIPath(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	invalid := func() error {
		return fmt.Errorf("TypeError: Invalid opencode URI %q: use opencode:///api/..., for example \"opencode:///api/session\".", raw)
	}
	if hash := strings.IndexByte(raw, '#'); hash >= 0 {
		raw = raw[:hash]
	}
	if len(raw) < len("opencode://") || !strings.EqualFold(raw[:len("opencode://")], "opencode://") {
		return "", invalid()
	}
	if len(raw) < len("opencode:///") || !strings.EqualFold(raw[:len("opencode:///")], "opencode:///") {
		return "", invalid()
	}
	rest := raw[len("opencode://"):]
	rawPath := rest
	if idx := strings.IndexAny(rest, "?#"); idx >= 0 {
		rawPath = rest[:idx]
	}
	if strings.ContainsAny(rawPath, "\\;") {
		return "", invalid()
	}
	parsed, err := url.Parse(codeModeOpenCodeAPIOrigin + rest)
	if err != nil || parsed.Scheme != "http" || parsed.Host != "opencode.local" || parsed.User != nil {
		return "", invalid()
	}
	if !strings.HasPrefix(parsed.Path, "/api/") || strings.Contains(parsed.Path, "//") || strings.HasSuffix(parsed.Path, "/") {
		return "", invalid()
	}
	if codeModeOpenCodeAPIEncodedUnresrve.MatchString(parsed.EscapedPath()) {
		return "", invalid()
	}
	for _, segment := range strings.Split(parsed.Path, "/") {
		if segment == "." || segment == ".." {
			return "", invalid()
		}
	}
	if parsed.RawQuery != "" {
		return parsed.Path + "?" + parsed.RawQuery, nil
	}
	return parsed.Path, nil
}

func codeModeOpenCodeAPIDisallowed(method, pathname string) string {
	return fmt.Sprintf("opencode:// does not expose %s %s. It only exposes a curated subset of the OpenCode API (see skill://opencode/api.md); use a built-in tool instead.", method, pathname)
}

func codeModeOpenCodeAPIBodyDirectory(method, pathname string, body string) any {
	if strings.TrimSpace(body) == "" {
		return nil
	}
	var obj map[string]any
	if json.Unmarshal([]byte(body), &obj) != nil {
		return nil
	}
	if method == "POST" && pathname == "/api/session" {
		if loc, ok := obj["location"].(map[string]any); ok {
			return loc["directory"]
		}
		return nil
	}
	if (method == "POST" || method == "DELETE") && pathname == "/api/worktree" {
		return obj["directory"]
	}
	if method == "PATCH" && strings.HasPrefix(pathname, "/api/project/") && !strings.Contains(strings.TrimPrefix(pathname, "/api/project/"), "/") {
		return obj["canonical"]
	}
	return nil
}

func codeModeOpenCodeAPIChecksSessionPermissions(method, pathname string, body string) bool {
	if strings.TrimSpace(body) == "" {
		return false
	}
	isSessionWrite := (method == "POST" && pathname == "/api/session") ||
		(method == "PATCH" && strings.HasPrefix(pathname, "/api/session/") && !strings.Contains(strings.TrimPrefix(pathname, "/api/session/"), "/"))
	if !isSessionWrite {
		return false
	}
	var obj map[string]any
	if json.Unmarshal([]byte(body), &obj) != nil {
		return false
	}
	_, ok := obj["permissions"]
	return ok
}

// codeModeOpenCodeAPIDirectories returns every directory explicitly named by an
// opencode:// request (query location[directory], x-opencode-directory header,
// and mutating-session body locations) so external_directory can be enforced.
func codeModeOpenCodeAPIDirectories(method, pathname string, query url.Values, headers map[string]any, body string) ([]string, error) {
	var dirs []string
	seen := make(map[string]bool)
	add := func(dir string) error {
		dir = strings.TrimSpace(dir)
		if dir == "" || seen[dir] {
			return nil
		}
		if !filepath.IsAbs(dir) {
			return fmt.Errorf("TypeError: opencode:// directory must be an absolute path: %q.", dir)
		}
		seen[dir] = true
		dirs = append(dirs, dir)
		return nil
	}
	for _, v := range query["location[directory]"] {
		if err := add(v); err != nil {
			return nil, err
		}
	}
	for k, v := range headers {
		if strings.EqualFold(k, "x-opencode-directory") {
			dir := fmt.Sprint(v)
			if decoded, err := url.QueryUnescape(dir); err == nil {
				dir = decoded
			}
			if err := add(dir); err != nil {
				return nil, err
			}
		}
	}
	if dir, ok := codeModeOpenCodeAPIBodyDirectory(method, pathname, body).(string); ok {
		if err := add(dir); err != nil {
			return nil, err
		}
	}
	return dirs, nil
}

// codeModeFetchOpenCodeAPI implements Code Mode `fetch("opencode:///api/...")`:
// validates the URL/method/route, enforces external_directory for named
// directories, asks for the opencode_api permission with the curated route
// pattern, then dispatches. pig-opencode has no in-process OpenCode HTTP server,
// so after the permission gate it reports the documented "unavailable" error.
func (s *runtimeState) codeModeFetchOpenCodeAPI(ctx sdk.Context, rawURL string, args map[string]any) (any, error) {
	pathWithQuery, err := codeModeOpenCodeAPIPath(rawURL)
	if err != nil {
		return nil, err
	}
	rawMethod := sdk.Param[string](args, "method")
	method := strings.ToUpper(strings.TrimSpace(rawMethod))
	if method == "" {
		method = "GET"
	}
	if !codeModeOpenCodeAPIRequestMethods[method] {
		return nil, fmt.Errorf("TypeError: Unsupported HTTP method %q for opencode:// URLs.", rawMethod)
	}
	pathname := pathWithQuery
	queryPart := ""
	if idx := strings.IndexByte(pathWithQuery, '?'); idx >= 0 {
		pathname = pathWithQuery[:idx]
		queryPart = pathWithQuery[idx+1:]
	}
	var query url.Values
	if queryPart != "" {
		query, err = url.ParseQuery(queryPart)
		if err != nil {
			return nil, fmt.Errorf("TypeError: Invalid opencode URI %q: %v", rawURL, err)
		}
		if query.Has("auth_token") {
			return nil, fmt.Errorf("TypeError: opencode:// URLs cannot include the auth_token query parameter.")
		}
	}
	pattern := codeModeOpenCodeAPIMatchedPattern(method, pathname)
	if pattern == "" {
		return nil, fmt.Errorf("%s", codeModeOpenCodeAPIDisallowed(method, pathname))
	}
	body := ""
	if method != "GET" && method != "HEAD" {
		body = sdk.Param[string](args, "body")
	}
	if codeModeOpenCodeAPIChecksSessionPermissions(method, pathname, body) {
		return nil, fmt.Errorf("opencode:// cannot set session permissions.")
	}
	var headers map[string]any
	if h, ok := args["headers"].(map[string]any); ok {
		headers = h
	}
	dirs, err := codeModeOpenCodeAPIDirectories(method, pathname, query, headers, body)
	if err != nil {
		return nil, err
	}
	cwd := s.effectiveCwd(ctx)
	for _, dir := range dirs {
		if extRes, isExt := CheckExternalDirectory(cwd, dir, true); isExt {
			if err := s.checkPermission(ctx, "external_directory", extRes); err != nil {
				return nil, err
			}
		}
	}
	agent := s.getAgent()
	engine := NewPermissionEngine(agent, s.getConfig())
	if err := engine.CheckWithSavePatterns(ctx, "opencode_api", method+" "+pathname, []string{pattern}, agent); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("opencode:// URLs are unavailable in this environment.")
}
