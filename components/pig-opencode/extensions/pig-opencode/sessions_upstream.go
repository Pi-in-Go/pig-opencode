package pigopencode

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// upstreamSessionInfo describes a discovered upstream OpenCode session on disk.
type upstreamSessionInfo struct {
	ID        string
	Title     string
	CWD       string
	Path      string
	SourceDir string
	ModTime   time.Time
	Format    string // "storage-json" | "jsonl"
}

// upstreamMessage represents a normalized message extracted from an upstream OpenCode session.
type upstreamMessage struct {
	Role      string
	Content   string
	Timestamp time.Time
}

// upstreamOpenCodeSessionDirs returns candidate directories where upstream OpenCode stores sessions.
func upstreamOpenCodeSessionDirs() []string {
	if isHarnessDropInDisabled() {
		return nil
	}
	var dirs []string
	seen := make(map[string]struct{})
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		clean := filepath.Clean(p)
		if _, ok := seen[clean]; ok {
			return
		}
		seen[clean] = struct{}{}
		dirs = append(dirs, clean)
	}

	if xdgData := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdgData != "" {
		add(filepath.Join(xdgData, "opencode", "storage", "session"))
		add(filepath.Join(xdgData, "opencode", "sessions"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		add(filepath.Join(home, ".local", "share", "opencode", "storage", "session"))
		add(filepath.Join(home, ".local", "share", "opencode", "sessions"))
		add(filepath.Join(home, ".opencode", "sessions"))
		add(filepath.Join(home, ".opencode", "storage", "session"))
	}
	return dirs
}

// discoverUpstreamOpenCodeSessions scans upstream OpenCode session directories read-only
// and returns discovered sessions ordered newest-first.
func discoverUpstreamOpenCodeSessions() []upstreamSessionInfo {
	if isHarnessDropInDisabled() {
		return nil
	}
	return discoverUpstreamOpenCodeSessionsInDirs(upstreamOpenCodeSessionDirs())
}

func discoverUpstreamOpenCodeSessionsInDirs(roots []string) []upstreamSessionInfo {
	var out []upstreamSessionInfo
	seenPaths := make(map[string]struct{})
	for _, root := range roots {
		info, err := os.Stat(root)
		if err != nil || !info.IsDir() {
			continue
		}
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() {
				return nil
			}
			ext := strings.ToLower(filepath.Ext(d.Name()))
			if ext != ".json" && ext != ".jsonl" {
				return nil
			}
			clean := filepath.Clean(path)
			if _, ok := seenPaths[clean]; ok {
				return nil
			}
			seenPaths[clean] = struct{}{}

			fi, statErr := d.Info()
			var modTime time.Time
			if statErr == nil {
				modTime = fi.ModTime()
			}

			sess, ok := inspectUpstreamSessionFile(clean, root, modTime)
			if !ok {
				return nil
			}
			out = append(out, sess)
			return nil
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].ModTime.Equal(out[j].ModTime) {
			return out[i].ModTime.After(out[j].ModTime)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func inspectUpstreamSessionFile(path, root string, modTime time.Time) (upstreamSessionInfo, bool) {
	ext := strings.ToLower(filepath.Ext(path))
	baseID := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if ext == ".json" {
		raw, err := os.ReadFile(path)
		if err != nil || len(raw) == 0 {
			return upstreamSessionInfo{}, false
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			return upstreamSessionInfo{}, false
		}
		// Must look like an OpenCode session metadata or transcript JSON.
		id := firstNonEmptyString(
			stringField(doc, "id"),
			stringField(doc, "sessionID"),
			stringField(doc, "session_id"),
			baseID,
		)
		title := firstNonEmptyString(
			stringField(doc, "title"),
			stringField(doc, "name"),
			stringField(doc, "slug"),
		)
		cwd := firstNonEmptyString(
			stringField(doc, "directory"),
			stringField(doc, "cwd"),
			stringField(doc, "projectDir"),
		)
		if ts := extractUpstreamTime(doc); !ts.IsZero() {
			modTime = ts
		}
		return upstreamSessionInfo{
			ID:        id,
			Title:     title,
			CWD:       cwd,
			Path:      path,
			SourceDir: root,
			ModTime:   modTime,
			Format:    "storage-json",
		}, true
	}

	// .jsonl format
	f, err := os.Open(path)
	if err != nil {
		return upstreamSessionInfo{}, false
	}
	defer f.Close()

	id := baseID
	title := ""
	cwd := ""
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	linesRead := 0
	for scanner.Scan() && linesRead < 5 {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		linesRead++
		var obj map[string]any
		if err := json.Unmarshal([]byte(line), &obj); err != nil {
			continue
		}
		if id == baseID {
			if cand := firstNonEmptyString(stringField(obj, "sessionID"), stringField(obj, "session_id"), stringField(obj, "id")); cand != "" {
				id = cand
			}
		}
		if title == "" {
			title = firstNonEmptyString(stringField(obj, "title"), stringField(obj, "name"))
		}
		if cwd == "" {
			cwd = firstNonEmptyString(stringField(obj, "directory"), stringField(obj, "cwd"))
		}
		if ts := extractUpstreamTime(obj); !ts.IsZero() && linesRead == 1 {
			modTime = ts
		}
	}
	if linesRead == 0 {
		return upstreamSessionInfo{}, false
	}
	return upstreamSessionInfo{
		ID:        id,
		Title:     title,
		CWD:       cwd,
		Path:      path,
		SourceDir: root,
		ModTime:   modTime,
		Format:    "jsonl",
	}, true
}

// translateUpstreamOpenCodeSession reads an upstream OpenCode session file (without modifying it)
// and writes a PiG-compatible session JSONL file into targetSessionDir, returning its path.
func translateUpstreamOpenCodeSession(upstream upstreamSessionInfo, targetSessionDir, fallbackCWD string) (string, int, error) {
	if strings.TrimSpace(targetSessionDir) == "" {
		return "", 0, fmt.Errorf("target session directory is required")
	}
	if err := os.MkdirAll(targetSessionDir, 0o700); err != nil {
		return "", 0, fmt.Errorf("create session dir: %w", err)
	}

	msgs, err := loadUpstreamSessionMessages(upstream)
	if err != nil {
		return "", 0, err
	}

	cwd := strings.TrimSpace(upstream.CWD)
	if cwd == "" {
		cwd = strings.TrimSpace(fallbackCWD)
	}
	if cwd == "" {
		cwd, _ = os.Getwd()
	}

	ts := upstream.ModTime
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	ts = ts.UTC()

	safeID := sanitizeUpstreamSessionID(upstream.ID)
	hashBytes := sha256.Sum256([]byte(upstream.Path))
	shortHash := hex.EncodeToString(hashBytes[:4])
	outFile := filepath.Join(targetSessionDir, fmt.Sprintf("opencode-takeover-%s-%s.jsonl", safeID, shortHash))

	var lines []string
	header := map[string]any{
		"type":      "session",
		"version":   3,
		"id":        "oc-" + safeID + "-" + shortHash,
		"timestamp": ts.Format(time.RFC3339Nano),
		"cwd":       cwd,
	}
	hb, err := json.Marshal(header)
	if err != nil {
		return "", 0, err
	}
	lines = append(lines, string(hb))

	var prevID any = nil
	seq := 0
	nextID := func() string {
		seq++
		return fmt.Sprintf("%08x", seq)
	}

	if title := strings.TrimSpace(upstream.Title); title != "" {
		id := nextID()
		infoEntry := map[string]any{
			"type":      "session_info",
			"id":        id,
			"parentId":  prevID,
			"timestamp": ts.Format(time.RFC3339Nano),
			"name":      title,
		}
		if b, mErr := json.Marshal(infoEntry); mErr == nil {
			lines = append(lines, string(b))
			prevID = id
		}
	}

	for _, m := range msgs {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		if role != "user" && role != "assistant" {
			continue
		}
		content := strings.TrimSpace(m.Content)
		if content == "" {
			continue
		}
		mt := m.Timestamp
		if mt.IsZero() {
			mt = ts.Add(time.Duration(seq) * time.Millisecond)
		}
		mt = mt.UTC()
		id := nextID()
		msgObj := map[string]any{
			"role":      role,
			"content":   content,
			"timestamp": mt.UnixMilli(),
		}
		if role == "assistant" {
			msgObj["content"] = []map[string]any{
				{"type": "text", "text": content},
			}
		}
		entry := map[string]any{
			"type":      "message",
			"id":        id,
			"parentId":  prevID,
			"timestamp": mt.Format(time.RFC3339Nano),
			"message":   msgObj,
		}
		b, mErr := json.Marshal(entry)
		if mErr != nil {
			continue
		}
		lines = append(lines, string(b))
		prevID = id
	}

	// Preserve provenance as a non-destructive custom entry pointing back to the original upstream file.
	provID := nextID()
	provEntry := map[string]any{
		"type":       "custom",
		"customType": "opencode-takeover",
		"id":         provID,
		"parentId":   prevID,
		"timestamp":  time.Now().UTC().Format(time.RFC3339Nano),
		"data": map[string]any{
			"upstreamId":   upstream.ID,
			"upstreamPath": upstream.Path,
			"format":       upstream.Format,
		},
	}
	if b, mErr := json.Marshal(provEntry); mErr == nil {
		lines = append(lines, string(b))
	}

	payload := strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(outFile, []byte(payload), 0o600); err != nil {
		return "", 0, fmt.Errorf("write translated session: %w", err)
	}
	return outFile, len(msgs), nil
}

func loadUpstreamSessionMessages(upstream upstreamSessionInfo) ([]upstreamMessage, error) {
	if upstream.Format == "jsonl" {
		return loadUpstreamJSONLMessages(upstream.Path)
	}
	return loadUpstreamStorageJSONMessages(upstream)
}

func loadUpstreamJSONLMessages(path string) ([]upstreamMessage, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var msgs []upstreamMessage
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(line), &obj); err != nil {
			continue
		}
		if m, ok := extractUpstreamMessageObj(obj); ok {
			msgs = append(msgs, m)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return msgs, nil
}

func loadUpstreamStorageJSONMessages(upstream upstreamSessionInfo) ([]upstreamMessage, error) {
	raw, err := os.ReadFile(upstream.Path)
	if err != nil {
		return nil, err
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}

	var msgs []upstreamMessage
	// Case 1: messages embedded directly in the session JSON.
	if rawMsgs, ok := doc["messages"].([]any); ok {
		for _, item := range rawMsgs {
			if mObj, ok := item.(map[string]any); ok {
				if m, ok := extractUpstreamMessageObj(mObj); ok {
					msgs = append(msgs, m)
				}
			}
		}
	}
	if len(msgs) > 0 {
		return msgs, nil
	}

	// Case 2: OpenCode storage layout:
	//   <storage>/session/<project>/<sessionID>.json
	//   <storage>/message/<sessionID>/<messageID>.json
	//   <storage>/part/<messageID>/<partID>.json
	storageRoot := findOpenCodeStorageRoot(upstream.Path)
	if storageRoot == "" || upstream.ID == "" {
		return msgs, nil
	}
	msgDir := filepath.Join(storageRoot, "message", upstream.ID)
	entries, err := os.ReadDir(msgDir)
	if err != nil {
		return msgs, nil
	}
	type msgRecord struct {
		id   string
		role string
		text string
		ts   time.Time
	}
	var recs []msgRecord
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".json") {
			continue
		}
		b, rErr := os.ReadFile(filepath.Join(msgDir, e.Name()))
		if rErr != nil {
			continue
		}
		var mDoc map[string]any
		if json.Unmarshal(b, &mDoc) != nil {
			continue
		}
		msgID := firstNonEmptyString(stringField(mDoc, "id"), strings.TrimSuffix(e.Name(), ".json"))
		role := firstNonEmptyString(stringField(mDoc, "role"), nestedStringField(mDoc, "info", "role"))
		text := extractUpstreamContent(mDoc)
		if text == "" {
			text = loadUpstreamMessageParts(filepath.Join(storageRoot, "part", msgID))
		}
		ts := extractUpstreamTime(mDoc)
		if ts.IsZero() {
			if fi, sErr := e.Info(); sErr == nil {
				ts = fi.ModTime()
			}
		}
		if role != "" && strings.TrimSpace(text) != "" {
			recs = append(recs, msgRecord{id: msgID, role: role, text: text, ts: ts})
		}
	}
	sort.Slice(recs, func(i, j int) bool {
		if !recs[i].ts.Equal(recs[j].ts) {
			return recs[i].ts.Before(recs[j].ts)
		}
		return recs[i].id < recs[j].id
	})
	for _, r := range recs {
		msgs = append(msgs, upstreamMessage{
			Role:      r.role,
			Content:   r.text,
			Timestamp: r.ts,
		})
	}
	return msgs, nil
}

func loadUpstreamMessageParts(partDir string) string {
	entries, err := os.ReadDir(partDir)
	if err != nil {
		return ""
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Name() < entries[j].Name()
	})
	var parts []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".json") {
			continue
		}
		b, rErr := os.ReadFile(filepath.Join(partDir, e.Name()))
		if rErr != nil {
			continue
		}
		var pDoc map[string]any
		if json.Unmarshal(b, &pDoc) != nil {
			continue
		}
		if t := strings.TrimSpace(stringField(pDoc, "text")); t != "" {
			parts = append(parts, t)
		} else if c := strings.TrimSpace(stringField(pDoc, "content")); c != "" {
			parts = append(parts, c)
		}
	}
	return strings.Join(parts, "\n")
}

func findOpenCodeStorageRoot(sessionPath string) string {
	dir := filepath.Dir(sessionPath)
	for range 6 {
		if filepath.Base(dir) == "storage" {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

func extractUpstreamMessageObj(obj map[string]any) (upstreamMessage, bool) {
	// PiG-style wrapped message entry: {"type":"message","message":{"role":...,"content":...}}
	if inner, ok := obj["message"].(map[string]any); ok {
		role := stringField(inner, "role")
		content := extractUpstreamContent(inner)
		ts := extractUpstreamTime(inner)
		if ts.IsZero() {
			ts = extractUpstreamTime(obj)
		}
		if role != "" && content != "" {
			return upstreamMessage{Role: role, Content: content, Timestamp: ts}, true
		}
	}
	role := firstNonEmptyString(stringField(obj, "role"), nestedStringField(obj, "info", "role"))
	content := extractUpstreamContent(obj)
	if role != "" && content != "" {
		return upstreamMessage{Role: role, Content: content, Timestamp: extractUpstreamTime(obj)}, true
	}
	return upstreamMessage{}, false
}

func extractUpstreamContent(obj map[string]any) string {
	if s := strings.TrimSpace(stringField(obj, "content")); s != "" {
		return s
	}
	if s := strings.TrimSpace(stringField(obj, "text")); s != "" {
		return s
	}
	if arr, ok := obj["content"].([]any); ok {
		var parts []string
		for _, item := range arr {
			switch v := item.(type) {
			case string:
				if strings.TrimSpace(v) != "" {
					parts = append(parts, v)
				}
			case map[string]any:
				if t := strings.TrimSpace(stringField(v, "text")); t != "" {
					parts = append(parts, t)
				} else if c := strings.TrimSpace(stringField(v, "content")); c != "" {
					parts = append(parts, c)
				}
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "\n")
		}
	}
	if arr, ok := obj["parts"].([]any); ok {
		var parts []string
		for _, item := range arr {
			if m, ok := item.(map[string]any); ok {
				if t := strings.TrimSpace(stringField(m, "text")); t != "" {
					parts = append(parts, t)
				} else if c := strings.TrimSpace(stringField(m, "content")); c != "" {
					parts = append(parts, c)
				}
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "\n")
		}
	}
	return ""
}

func extractUpstreamTime(obj map[string]any) time.Time {
	// Nested OpenCode v2 format: {"time": {"updated": 1730000000000, "created": ...}}
	if tm, ok := obj["time"].(map[string]any); ok {
		for _, k := range []string{"updated", "created"} {
			if t := parseAnyTime(tm[k]); !t.IsZero() {
				return t
			}
		}
	}
	for _, k := range []string{"updatedAt", "updated_at", "timestamp", "createdAt", "created_at"} {
		if t := parseAnyTime(obj[k]); !t.IsZero() {
			return t
		}
	}
	return time.Time{}
}

func parseAnyTime(v any) time.Time {
	switch tv := v.(type) {
	case string:
		s := strings.TrimSpace(tv)
		if s == "" {
			return time.Time{}
		}
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
			if parsed, err := time.Parse(layout, s); err == nil {
				return parsed
			}
		}
	case float64:
		if tv <= 0 {
			return time.Time{}
		}
		if tv > 1e12 {
			return time.UnixMilli(int64(tv)).UTC()
		}
		return time.Unix(int64(tv), 0).UTC()
	}
	return time.Time{}
}

func stringField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return strings.TrimSpace(s)
}

func nestedStringField(m map[string]any, parent, key string) string {
	if m == nil {
		return ""
	}
	sub, ok := m[parent].(map[string]any)
	if !ok {
		return ""
	}
	return stringField(sub, key)
}

func firstNonEmptyString(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func sanitizeUpstreamSessionID(id string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return "session"
	}
	var b strings.Builder
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return "session"
	}
	if len(out) > 48 {
		out = out[:48]
	}
	return out
}
