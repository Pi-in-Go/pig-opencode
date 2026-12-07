package pigopencode

import (
	"os"
	"path/filepath"
	"strings"
)

// ShellScanResult holds the permission resources and directory targets extracted
// from a POSIX shell command line (matching OpenCode packages/core/src/shell/parse.ts
// and packages/core/src/shell/permissions.ts).
type ShellScanResult struct {
	Commands    []string
	Directories []string
	Opaque      bool
	Reason      string
}

var shellCwdCommands = map[string]bool{
	"cd":    true,
	"chdir": true,
	"pushd": true,
	"popd":  true,
}

var shellControlKeywords = map[string]bool{
	"if": true, "then": true, "else": true, "elif": true, "fi": true,
	"do": true, "done": true, "case": true, "esac": true, "in": true,
	"while": true, "until": true, "for": true, "select": true,
	"time": true, "!": true, "{": true, "}": true,
}

// ScanShellCommand parses a POSIX shell command into individual command resources
// and `cd`/`pushd` directory targets, including nested `$(...)` and backtick
// command substitutions, subshells `(...)`, groups `{ ...; }`, control flow
// (`if/then/else/for/while`), pipelines `|`, lists `&&`, `||`, `;`, `&`, and newlines.
func ScanShellCommand(cmd string) ShellScanResult {
	var res ShellScanResult
	scanShellBlock(cmd, &res)
	return res
}

func scanShellBlock(input string, res *ShellScanResult) {
	// Extract nested command substitutions `$(...)` and `` `...` `` outside single quotes
	// so `git status $(rm -rf x)` checks BOTH `git status $(rm -rf x)` AND `rm -rf x`.
	extractSubstitutions(input, res)

	// Split into top-level command segments on `;`, `&&`, `||`, `|`, `&`, `\n`, `(`, `)`, `{`, `}`.
	segments := splitShellSegments(input)
	for _, seg := range segments {
		seg = stripShellComment(seg)
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		// Strip leading control-flow keywords (if, then, else, elif, fi, do, done, while, until, for x in ...).
		seg = stripLeadingControlFlow(seg)
		if seg == "" {
			continue
		}
		fields := splitShellWords(seg)
		if len(fields) == 0 {
			continue
		}
		head := fields[0]
		if shellCwdCommands[head] && len(fields) > 1 {
			// Upstream shell/parse.ts:233-238: `cd <dir>` extracts directory targets for
			// external_directory checking instead of treating `cd` as a standalone shell resource.
			for _, arg := range fields[1:] {
				if arg == "--" || arg == "-" || strings.HasPrefix(arg, "-") {
					continue
				}
				res.Directories = append(res.Directories, unquoteShellWord(arg))
			}
			continue
		}
		res.Commands = append(res.Commands, seg)
	}
}

func extractSubstitutions(input string, res *ShellScanResult) {
	inSingle := false
	inDouble := false
	for i := 0; i < len(input); i++ {
		c := input[i]
		if c == '\\' && !inSingle && i+1 < len(input) {
			i++
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if inSingle {
			continue
		}
		// $( ... ) command substitution
		if c == '$' && i+1 < len(input) && input[i+1] == '(' {
			// Skip arithmetic $(( ... ))
			if i+2 < len(input) && input[i+2] == '(' {
				continue
			}
			depth := 1
			j := i + 2
			subS, subD := false, false
			for j < len(input) && depth > 0 {
				ch := input[j]
				if ch == '\\' && !subS && j+1 < len(input) {
					j += 2
					continue
				}
				if ch == '\'' && !subD {
					subS = !subS
				} else if ch == '"' && !subS {
					subD = !subD
				} else if !subS && !subD {
					if ch == '(' {
						depth++
					} else if ch == ')' {
						depth--
						if depth == 0 {
							break
						}
					}
				}
				j++
			}
			if depth == 0 {
				inner := input[i+2 : j]
				scanShellBlock(inner, res)
				i = j
			} else {
				res.Opaque = true
				res.Reason = "unterminated command substitution"
			}
			continue
		}
		// `...` backtick command substitution
		if c == '`' {
			j := i + 1
			for j < len(input) {
				if input[j] == '\\' && j+1 < len(input) {
					j += 2
					continue
				}
				if input[j] == '`' {
					break
				}
				j++
			}
			if j < len(input) {
				inner := input[i+1 : j]
				scanShellBlock(inner, res)
				i = j
			} else {
				res.Opaque = true
				res.Reason = "unterminated backtick substitution"
			}
		}
	}
}

func splitShellSegments(cmd string) []string {
	var parts []string
	var cur strings.Builder
	inSingle, inDouble := false, false
	substDepth := 0
	inBacktick := false
	flush := func() {
		if s := strings.TrimSpace(cur.String()); s != "" {
			parts = append(parts, s)
		}
		cur.Reset()
	}
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		if c == '\\' && !inSingle && i+1 < len(cmd) {
			cur.WriteByte(c)
			cur.WriteByte(cmd[i+1])
			i++
			continue
		}
		if c == '\'' && !inDouble && !inBacktick && substDepth == 0 {
			inSingle = !inSingle
			cur.WriteByte(c)
			continue
		}
		if c == '"' && !inSingle && !inBacktick && substDepth == 0 {
			inDouble = !inDouble
			cur.WriteByte(c)
			continue
		}
		if !inSingle {
			if c == '$' && i+1 < len(cmd) && cmd[i+1] == '(' {
				substDepth++
				cur.WriteString("$(")
				i++
				continue
			}
			if substDepth > 0 {
				if c == '(' {
					substDepth++
				} else if c == ')' {
					substDepth--
				}
				cur.WriteByte(c)
				continue
			}
			if c == '`' {
				inBacktick = !inBacktick
				cur.WriteByte(c)
				continue
			}
			if inBacktick {
				cur.WriteByte(c)
				continue
			}
		}
		if !inSingle && !inDouble {
			// Keep redirections like `>&2`, `2>&1`, `&>` intact inside the current command.
			if c == '>' && i+1 < len(cmd) && cmd[i+1] == '&' {
				cur.WriteString(">&")
				i++
				continue
			}
			if c == '&' && i+1 < len(cmd) && cmd[i+1] == '>' {
				cur.WriteString("&>")
				i++
				continue
			}
			if (c == '&' && i+1 < len(cmd) && cmd[i+1] == '&') || (c == '|' && i+1 < len(cmd) && cmd[i+1] == '|') {
				flush()
				i++
				continue
			}
			if c == ';' || c == '|' || c == '&' || c == '\n' || c == '(' || c == ')' || c == '{' || c == '}' {
				flush()
				continue
			}
		}
		cur.WriteByte(c)
	}
	flush()
	return parts
}

func stripShellComment(seg string) string {
	inSingle, inDouble := false, false
	for i := 0; i < len(seg); i++ {
		c := seg[i]
		if c == '\\' && !inSingle && i+1 < len(seg) {
			i++
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if !inSingle && !inDouble && c == '#' && (i == 0 || seg[i-1] == ' ' || seg[i-1] == '\t') {
			return seg[:i]
		}
	}
	return seg
}

func stripLeadingControlFlow(seg string) string {
	for {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			return ""
		}
		fields := splitShellWords(seg)
		if len(fields) == 0 {
			return ""
		}
		head := fields[0]
		if head == "for" || head == "select" {
			// `for f in a b` header is a declaration/binding, not an executed command.
			return ""
		}
		if shellControlKeywords[head] {
			seg = strings.TrimSpace(strings.TrimPrefix(seg, head))
			continue
		}
		return seg
	}
}

func splitShellWords(seg string) []string {
	var words []string
	var cur strings.Builder
	inSingle, inDouble := false, false
	flush := func() {
		if cur.Len() > 0 {
			words = append(words, cur.String())
			cur.Reset()
		}
	}
	for i := 0; i < len(seg); i++ {
		c := seg[i]
		if c == '\\' && !inSingle && i+1 < len(seg) {
			cur.WriteByte(c)
			cur.WriteByte(seg[i+1])
			i++
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			cur.WriteByte(c)
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			cur.WriteByte(c)
			continue
		}
		if !inSingle && !inDouble && (c == ' ' || c == '\t') {
			flush()
			continue
		}
		cur.WriteByte(c)
	}
	flush()
	return words
}

func unquoteShellWord(w string) string {
	if len(w) >= 2 && ((w[0] == '\'' && w[len(w)-1] == '\'') || (w[0] == '"' && w[len(w)-1] == '"')) {
		return w[1 : len(w)-1]
	}
	return w
}

// EvaluateShellCommand evaluates a full shell command line against the permission engine
// by scanning it into individual command resources and directory targets, matching
// OpenCode packages/core/src/shell/permissions.ts:16-60.
func (pe *PermissionEngine) EvaluateShellCommand(command, cwd string) (shellEffect PermissionAction, externalDirs []string) {
	if pe == nil {
		return ActionAsk, nil
	}
	scan := ScanShellCommand(command)
	if scan.Opaque {
		if pe.ReachableEffects("shell")[ActionDeny] {
			return ActionDeny, []string{"*"}
		}
		return ActionAsk, []string{"*"}
	}
	for _, dir := range scan.Directories {
		if extRes, isExt := CheckExternalDirectory(cwd, dir, true); isExt {
			externalDirs = append(externalDirs, extRes)
		}
	}
	if len(scan.Commands) == 0 {
		return ActionAllow, externalDirs
	}
	return pe.EvaluateAll("shell", scan.Commands), externalDirs
}

// CheckExternalDirectory resolves targetPath relative to cwd (expanding `~` and symlinks
// inside the project that point outside) and reports whether it falls outside cwd.
// When external, returns the OpenCode external_directory resource `<dir>/*`
// (matching packages/core/src/file-access.ts:250-286).
func CheckExternalDirectory(cwd, targetPath string, isDir bool) (resource string, external bool) {
	if strings.TrimSpace(cwd) == "" || strings.TrimSpace(targetPath) == "" {
		return "", false
	}
	absCwd, err := filepath.Abs(cwd)
	if err != nil {
		absCwd = filepath.Clean(cwd)
	}
	expanded := expandHomePath(strings.TrimSpace(targetPath))
	var absTarget string
	if filepath.IsAbs(expanded) {
		absTarget = filepath.Clean(expanded)
	} else {
		absTarget = filepath.Clean(filepath.Join(absCwd, expanded))
	}
	// Resolve symlinks on both cwd and target (when existing) so a symlink inside the
	// project pointing outside is caught as external_directory.
	realCwd := absCwd
	if rc, err := filepath.EvalSymlinks(absCwd); err == nil {
		realCwd = rc
	}
	realTarget := resolveExistingAncestorSymlinks(absTarget)
	if pathContains(absCwd, absTarget) && pathContains(realCwd, realTarget) {
		return "", false
	}
	dir := realTarget
	if !isDir {
		if info, err := os.Stat(realTarget); err == nil && info.IsDir() {
			dir = realTarget
		} else {
			dir = filepath.Dir(realTarget)
		}
	}
	return filepath.ToSlash(filepath.Join(dir, "*")), true
}

func pathContains(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel))
}

// resolveExistingAncestorSymlinks walks upward until an existing ancestor is found,
// resolves symlinks on that ancestor, and re-appends the non-existent tail.
func resolveExistingAncestorSymlinks(p string) string {
	if rt, err := filepath.EvalSymlinks(p); err == nil {
		return rt
	}
	var tail []string
	cur := p
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		tail = append([]string{filepath.Base(cur)}, tail...)
		cur = parent
		if rt, err := filepath.EvalSymlinks(cur); err == nil {
			parts := append([]string{rt}, tail...)
			return filepath.Join(parts...)
		}
	}
}
