package pigopencode

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ShellScannedCommand matches OpenCode packages/core/src/shell/parse.ts:16-19
// (`commands: Array<{ resource: string; save: string }>`).
type ShellScannedCommand struct {
	Resource string
	Save     string
}

// ShellScanResult holds the permission resources, save patterns, and directory targets
// extracted from a shell command line (matching OpenCode packages/core/src/shell/parse.ts
// and packages/core/src/shell/permissions.ts).
type ShellScanResult struct {
	Commands    []string
	Save        []string
	Directories []string
	Opaque      bool
	Reason      string
}

// ShellUnverifiableError matches OpenCode packages/core/src/shell/permissions.ts:8-14.
type ShellUnverifiableError struct {
	Reason string
}

func (e *ShellUnverifiableError) Error() string {
	return fmt.Sprintf("Portable shell scanner cannot analyze command: %s. A shell deny rule is configured and the command cannot be checked against it; rewrite it without eval or other dynamic execution.", e.Reason)
}

// ShellSelectName mirrors OpenCode packages/core/src/shell/select.ts:148-153.
func ShellSelectName(file string) string {
	if runtime.GOOS == "windows" || reWinShellPath.MatchString(file) {
		norm := strings.ReplaceAll(file, "/", "\\")
		base := norm
		if idx := strings.LastIndexByte(norm, '\\'); idx >= 0 {
			base = norm[idx+1:]
		}
		if dot := strings.LastIndexByte(base, '.'); dot > 0 {
			base = base[:dot]
		}
		return strings.ToLower(base)
	}
	base := file
	if idx := strings.LastIndexByte(file, '/'); idx >= 0 {
		base = file[idx+1:]
	}
	return strings.ToLower(base)
}

// ShellSelectIsPS mirrors OpenCode packages/core/src/shell/select.ts:159-161.
func ShellSelectIsPS(file string) bool {
	n := ShellSelectName(file)
	return n == "powershell" || n == "pwsh"
}

var reWinShellPath = regexp.MustCompile(`(?i)^[A-Za-z]:[\\/]|\\|\.exe$`)

// ScanShellCommand parses a POSIX shell command into individual command resources,
// save patterns, and directory targets using OpenCode's default posix dialect.
func ScanShellCommand(cmd string) ShellScanResult {
	return ScanShellCommandForShell(cmd, "/bin/sh", "")
}

// ScanShellCommandForShell mirrors OpenCode packages/core/src/shell/parse.ts:170-263.
func ScanShellCommandForShell(cmd, shell, cwd string) ShellScanResult {
	home, _ := os.UserHomeDir()
	return scanShellCommandWithHome(cmd, shell, cwd, home, true)
}

// ComputeShellSavePatterns returns the deduplicated list of save patterns derived from
// OpenCode's shell scanner (packages/core/src/shell/parse.ts:239-259, 648-654).
// Returns nil for opaque commands (packages/core/src/shell/permissions.ts:38-41: save: undefined).
func ComputeShellSavePatterns(command, shell, cwd string) []string {
	scan := ScanShellCommandForShell(command, shell, cwd)
	if scan.Opaque || len(scan.Save) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(scan.Save))
	out := make([]string, 0, len(scan.Save))
	for _, s := range scan.Save {
		if s == "" {
			continue
		}
		if _, dup := seen[s]; !dup {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	return out
}

func scanShellCommandWithHome(cmd, shell, cwd, home string, hasHome bool) ShellScanResult {
	powershell := ShellSelectIsPS(shell)
	shellName := ShellSelectName(shell)
	var scanned rawScanResult
	if powershell {
		scanned = scanPowerShell(cmd)
	} else {
		dialect := "posix"
		if shellName == "bash" || shellName == "zsh" {
			dialect = shellName
		}
		scanned = scanPosixShell(cmd, dialect)
	}
	if scanned.opaque {
		return ShellScanResult{
			Opaque: true,
			Reason: scanned.reason,
		}
	}

	var out ShellScanResult
	for _, item := range scanned.commands {
		if item.declaration {
			continue
		}
		if item.redirectPrefixEnd >= 0 {
			head := item.resource[:item.redirectPrefixEnd]
			sep := " "
			if item.redirectPrefixEnd < len(item.resource) {
				next := item.resource[item.redirectPrefixEnd]
				if next == '\t' || next == '\n' {
					sep = string(next)
				}
			}
			out.Commands = append(out.Commands, item.resource)
			out.Save = append(out.Save, head+sep+"*")
			continue
		}
		words := item.rawWords
		if item.redirectWordCount >= 0 && item.redirectWordCount <= len(item.rawWords) {
			words = item.rawWords[:item.redirectWordCount]
		}
		if powershell && item.statementHead && len(words) > 1 && rePSForeachHead.MatchString(words[0]) {
			allBlocks := true
			for _, w := range words[1:] {
				if !strings.HasPrefix(w, "{") {
					allBlocks = false
					break
				}
			}
			if allBlocks {
				continue
			}
		}

		var parts []parsePart
		if powershell {
			for idx, raw := range words {
				text := raw
				if !strings.Contains(raw, "`$") && strings.ContainsAny(raw, "'\"`") {
					if idx < len(item.words) {
						text = item.words[idx]
					}
				} else {
					text = strings.ReplaceAll(raw, "`$", "\x00")
				}
				if !rePSParamPart.MatchString(raw) {
					parts = append(parts, parsePart{typ: "word", text: text, raw: raw})
					continue
				}
				colon := strings.IndexByte(text, ':')
				if colon >= 0 {
					rawColon := strings.IndexByte(raw, ':')
					if colon+1 < len(text) {
						rawHead := raw
						rawTail := raw
						if rawColon >= 0 {
							rawHead = raw[:rawColon]
							rawTail = raw[rawColon+1:]
						}
						parts = append(parts,
							parsePart{typ: "command_parameter", text: text[:colon], raw: rawHead},
							parsePart{typ: "word", text: text[colon+1:], raw: rawTail},
						)
					} else {
						parts = append(parts, parsePart{typ: "command_parameter", text: text[:colon], raw: raw})
					}
				} else {
					parts = append(parts, parsePart{typ: "command_parameter", text: text, raw: raw})
				}
			}
		} else {
			for idx, raw := range item.rawWords {
				word := raw
				if idx < len(item.words) {
					word = item.words[idx]
				}
				text := "$"
				if isStaticBashWord(raw) {
					text = strings.ReplaceAll(word, "$", "\x00")
				}
				parts = append(parts, parsePart{
					typ:           "word",
					text:          text,
					raw:           raw,
					unquotedTilde: strings.HasPrefix(raw, "~"),
				})
			}
		}

		dirRawWords := item.rawWords
		if powershell {
			dirRawWords = words
		}
		dirCmd, sameAsParts := unwrapDirectoryCommand(dirRawWords, parts, powershell)
		if dirCmd != nil {
			dirs, complete := directoryArgs(dirCmd, powershell, cwd, shell, home, hasHome)
			out.Directories = append(out.Directories, dirs...)
			if sameAsParts && complete {
				continue
			}
		}

		prefixSlice := words
		if len(prefixSlice) > shellPrefixLength {
			prefixSlice = prefixSlice[:shellPrefixLength]
		}
		selected := shellSavePrefix(prefixSlice)
		conventional := strings.Join(selected, " ") + " *"
		save := conventional
		if powershell && len(selected) > 0 && len(item.wordEnds) >= len(selected) {
			end := item.wordEnds[len(selected)-1]
			if !WildcardMatch(item.resource, conventional, true) {
				if end < len(item.resource) && item.resource[end] == '(' {
					save = item.resource[:end] + "(*"
				} else {
					boundary := end
					for _, val := range item.wordEnds {
						if val >= end && (val >= len(item.resource) || isSpaceByte(item.resource[val])) {
							boundary = val
							break
						}
					}
					sep := " "
					if boundary < len(item.resource) {
						if m := rePSSaveSep.FindString(item.resource[boundary:]); m != "" {
							sep = m
						}
					}
					save = item.resource[:boundary] + sep + "*"
				}
			}
		}

		out.Commands = append(out.Commands, item.resource)
		out.Save = append(out.Save, save)
	}
	return out
}

// ARITY table ported verbatim from OpenCode packages/core/src/shell/parse.ts:29-168.
var shellArity = map[string]int{
	"cat": 1, "cd": 1, "chmod": 1, "chown": 1, "cp": 1, "echo": 1, "env": 1, "export": 1,
	"grep": 1, "kill": 1, "killall": 1, "ln": 1, "ls": 1, "mkdir": 1, "mv": 1, "ps": 1,
	"pwd": 1, "rm": 1, "rmdir": 1, "sleep": 1, "source": 1, "tail": 1, "touch": 1,
	"unset": 1, "which": 1,
	"aws": 3, "az": 3, "bazel": 2, "brew": 2, "bun": 2, "bun run": 3, "bun x": 3,
	"cargo": 2, "cargo add": 3, "cargo run": 3, "cdk": 2, "cf": 2, "cmake": 2,
	"composer": 2, "consul": 2, "consul kv": 3, "crictl": 2, "deno": 2, "deno task": 3,
	"doctl": 3, "docker": 2, "docker builder": 3, "docker compose": 3,
	"docker container": 3, "docker image": 3, "docker network": 3, "docker volume": 3,
	"eksctl": 2, "eksctl create": 3, "firebase": 2, "flyctl": 2, "gcloud": 3, "gh": 3,
	"git": 2, "git config": 3, "git remote": 3, "git stash": 3, "go": 2, "gradle": 2,
	"helm": 2, "heroku": 2, "hugo": 2, "ip": 2, "ip addr": 3, "ip link": 3,
	"ip netns": 3, "ip route": 3, "kind": 2, "kind create": 3, "kubectl": 2,
	"kubectl kustomize": 3, "kubectl rollout": 3, "kustomize": 2, "make": 2, "mc": 2,
	"mc admin": 3, "minikube": 2, "mongosh": 2, "mysql": 2, "mvn": 2, "ng": 2, "npm": 2,
	"npm exec": 3, "npm init": 3, "npm run": 3, "npm view": 3, "npx": 2, "nvm": 2,
	"nx": 2, "openssl": 2, "openssl req": 3, "openssl x509": 3, "pip": 2, "pipenv": 2,
	"pnpm": 2, "pnpm dlx": 3, "pnpm exec": 3, "pnpm run": 3, "poetry": 2, "podman": 2,
	"podman container": 3, "podman image": 3, "psql": 2, "pulumi": 2, "pulumi stack": 3,
	"python": 2, "pyenv": 2, "rake": 2, "rbenv": 2, "redis-cli": 2, "rustup": 2,
	"serverless": 2, "sfdx": 3, "skaffold": 2, "sls": 2, "sst": 2, "swift": 2,
	"systemctl": 2, "terraform": 2, "terraform workspace": 3, "tmux": 2, "turbo": 2,
	"ufw": 2, "vault": 2, "vault auth": 3, "vault kv": 3, "vercel": 2, "volta": 2,
	"wp": 2, "yarn": 2, "yarn dlx": 3, "yarn run": 3,
}

const shellPrefixLength = 3

func shellSavePrefix(tokens []string) []string {
	for length := len(tokens); length > 0; length-- {
		if arity, ok := shellArity[strings.Join(tokens[:length], " ")]; ok {
			if arity > len(tokens) {
				return tokens
			}
			return tokens[:arity]
		}
	}
	if len(tokens) == 0 {
		return nil
	}
	return tokens[:1]
}

type parsePart struct {
	typ           string
	text          string
	raw           string
	unquotedTilde bool
}

var (
	shellCwdSet     = map[string]bool{"cd": true, "chdir": true, "popd": true, "pushd": true, "push-location": true, "set-location": true}
	rePSForeachHead = regexp.MustCompile(`(?i)^foreach(?:-|$)`)
	rePSParamPart   = regexp.MustCompile(`^-[A-Za-z_?][\w?-]*(?::|$)`)
	rePSLiteralFlag = regexp.MustCompile(`(?i)^-(?:lp|l(?:i(?:t(?:e(?:r(?:a(?:l(?:p(?:a(?:t(?:h)?)?)?)?)?)?)?)?)?)?|psp(?:a(?:t(?:h)?)?)?):?$`)
	rePSStackFlag   = regexp.MustCompile(`(?i)^-(?:stack(?:name|nam|na|n)?|st):?$`)
	rePSPathFlag    = regexp.MustCompile(`(?i)^-p(?:ath|at|a)?:?$`)
	rePSSaveSep     = regexp.MustCompile("^\\s+(?:`(?:\\r\\n|\\r|\\n)\\s*)?")
	reCmdVFlag      = regexp.MustCompile(`^-[p]*[vV]`)
	reTildeDynamic  = regexp.MustCompile(`^~(?:[-+](?:\d+)?|\d+)(?:$|/)`)
	reTildeUser     = regexp.MustCompile(`^~([A-Za-z_][A-Za-z0-9._-]*)(?:$|/)`)
	rePSEnvBraced   = regexp.MustCompile(`(?i)\$\{env:([^}]+)\}`)
	rePSEnvBare     = regexp.MustCompile(`(?i)\$env:([A-Za-z_][A-Za-z0-9_]*)`)
	rePSAutoDir     = regexp.MustCompile(`(?i)\$(?:\{(HOME|PWD|PSHOME)\}|(HOME|PWD|PSHOME)(?:$|[\\/]))`)
	rePSAutoPwdOnly = regexp.MustCompile(`(?i)\$(?:\{PWD\}|PWD(?:$|[\\/]))`)
)

func unwrapDirectoryCommand(rawWords []string, parts []parsePart, powershell bool) ([]parsePart, bool) {
	if len(rawWords) == 0 {
		return nil, false
	}
	head := rawWords[0]
	if powershell {
		head = strings.ToLower(head)
	}
	if shellCwdSet[head] {
		return parts, true
	}
	if powershell {
		return nil, false
	}
	idx := 0
	for idx < len(rawWords) && (rawWords[idx] == "builtin" || rawWords[idx] == "command") {
		wrapper := rawWords[idx]
		idx++
		for idx < len(rawWords) && strings.HasPrefix(rawWords[idx], "-") {
			flag := rawWords[idx]
			idx++
			if flag == "--" {
				break
			}
			if wrapper == "command" && reCmdVFlag.MatchString(flag) {
				return nil, false
			}
		}
	}
	if idx > 0 && idx < len(rawWords) && shellCwdSet[rawWords[idx]] {
		return parts[idx:], false
	}
	return nil, false
}

func isStaticBashWord(raw string) bool {
	quote := ""
	segmentStarted := false
	segmentLeadingDot := false
	segmentGlob := false
	hasAnsiEscape := false
	hasUnquotedGlob := false
	var braces []bool
	recordChar := func(ch byte, unquotedGlob bool) bool {
		if unquotedGlob {
			hasUnquotedGlob = true
		}
		if hasAnsiEscape && hasUnquotedGlob {
			return false
		}
		if ch == '/' {
			segmentStarted = false
			segmentLeadingDot = false
			segmentGlob = false
			return true
		}
		if !segmentStarted {
			segmentStarted = true
			segmentLeadingDot = ch == '.'
		}
		if unquotedGlob {
			segmentGlob = true
		}
		return !(segmentLeadingDot && segmentGlob)
	}
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		var next byte
		if i+1 < len(raw) {
			next = raw[i+1]
		}
		if quote == "'" {
			if ch == '\'' {
				quote = ""
				continue
			}
			if !recordChar(ch, false) {
				return false
			}
			continue
		}
		if quote == "$'" {
			if ch == '\\' {
				hasAnsiEscape = true
				if hasUnquotedGlob {
					return false
				}
				i++
				continue
			}
			if ch == '\'' {
				quote = ""
				continue
			}
			if !recordChar(ch, false) {
				return false
			}
			continue
		}
		if quote == `"` {
			if ch == '\\' && (next == '$' || next == '`' || next == '"' || next == '\\' || next == '\n') {
				i++
				if next != '\n' && !recordChar(next, false) {
					return false
				}
				continue
			}
			if ch == '"' {
				quote = ""
				continue
			}
			if ch == '`' || (ch == '$' && (isDollarNextExpand(next) || strings.HasPrefix(raw[i+1:], "\\\n"))) {
				return false
			}
			if !recordChar(ch, false) {
				return false
			}
			continue
		}
		if ch == '\\' {
			i++
			if next != '\n' && i < len(raw) && !recordChar(next, false) {
				return false
			}
			continue
		}
		if ch == '\'' {
			quote = "'"
			continue
		}
		if ch == '"' {
			quote = `"`
			continue
		}
		if ch == '$' && next == '\'' {
			quote = "$'"
			i++
			continue
		}
		if ch == '$' && next == '"' {
			quote = `"`
			i++
			continue
		}
		if ch == '`' || ((ch == '<' || ch == '>' || ch == '=') && next == '(') || (ch == '$' && (isDollarNextExpand(next) || strings.HasPrefix(raw[i+1:], "\\\n"))) {
			return false
		}
		if ch == '{' {
			braces = append(braces, false)
			if !recordChar(ch, false) {
				return false
			}
			continue
		}
		if len(braces) > 0 && (ch == ',' || (ch == '.' && next == '.')) {
			braces[len(braces)-1] = true
		}
		if ch == '}' && len(braces) > 0 {
			hasExp := braces[len(braces)-1]
			braces = braces[:len(braces)-1]
			if hasExp {
				return false
			}
			if !recordChar(ch, false) {
				return false
			}
			continue
		}
		if !recordChar(ch, ch == '*' || ch == '?' || ch == '[') {
			return false
		}
	}
	return quote == ""
}

func isDollarNextExpand(b byte) bool {
	if (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '_' {
		return true
	}
	switch b {
	case '@', '*', '#', '?', '$', '!', '(', '{', '[', '-':
		return true
	}
	return false
}

func hasPowerShellDotWildcard(raw string) bool {
	quote := byte(0)
	segmentStarted := false
	segmentLeadingDot := false
	segmentGlob := false
	hasQuoteEscape := false
	hasUnquotedGlob := false
	recordChar := func(ch byte, unquotedGlob bool) bool {
		if unquotedGlob {
			hasUnquotedGlob = true
		}
		if hasQuoteEscape && hasUnquotedGlob {
			return true
		}
		if ch == '/' || ch == '\\' {
			segmentStarted = false
			segmentLeadingDot = false
			segmentGlob = false
			return false
		}
		if !segmentStarted {
			segmentStarted = true
			segmentLeadingDot = ch == '.'
		}
		if unquotedGlob {
			segmentGlob = true
		}
		return segmentLeadingDot && segmentGlob
	}
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		var next byte
		if i+1 < len(raw) {
			next = raw[i+1]
		}
		if quote == '\'' {
			if ch == '\'' && next == '\'' {
				i++
				if recordChar('\'', false) {
					return true
				}
				continue
			}
			if ch == '\'' {
				quote = 0
				continue
			}
			if recordChar(ch, false) {
				return true
			}
			continue
		}
		if quote == '"' {
			if ch == '`' {
				hasQuoteEscape = true
				if hasUnquotedGlob {
					return true
				}
				i++
				continue
			}
			if ch == '"' && next == '"' {
				i++
				if recordChar('"', false) {
					return true
				}
				continue
			}
			if ch == '"' {
				quote = 0
				continue
			}
			if recordChar(ch, false) {
				return true
			}
			continue
		}
		if ch == '`' {
			i++
			if i < len(raw) && recordChar(next, false) {
				return true
			}
			continue
		}
		if ch == '\'' || ch == '"' {
			quote = ch
			continue
		}
		if recordChar(ch, ch == '*' || ch == '?' || ch == '[') {
			return true
		}
	}
	return false
}

func directoryArgs(command []parsePart, powershell bool, cwd, shell, home string, hasHome bool) ([]string, bool) {
	if len(command) == 0 {
		return nil, false
	}
	head := strings.ToLower(command[0].text)
	if head == "popd" || head == "pop-location" {
		return nil, false
	}
	if !powershell {
		endOfOptions := false
		var operands []parsePart
		for _, p := range command[1:] {
			if endOfOptions {
				operands = append(operands, p)
				continue
			}
			if p.text == "--" {
				endOfOptions = true
				continue
			}
			if p.text == "-" {
				operands = append(operands, p)
				continue
			}
			if !strings.HasPrefix(p.text, "-") {
				operands = append(operands, p)
			}
		}
		if len(operands) == 0 {
			return nil, false
		}
		var dirs []string
		for _, p := range operands {
			if p.text == "-" {
				continue
			}
			if d, ok := directoryArgument(p.text, false, cwd, shell, p.unquotedTilde, home, hasHome); ok {
				dirs = append(dirs, d)
			}
		}
		return dirs, len(dirs) == len(operands)
	}

	var dirs []string
	pathFlag := false
	literalFlag := false
	endOfParams := false
	sawOperand := false
	complete := true
	for _, p := range command[1:] {
		if !endOfParams && p.text == "--" {
			endOfParams = true
			continue
		}
		if pathFlag {
			sawOperand = true
			var d string
			var ok bool
			if !(!literalFlag && (hasPowerShellDotWildcard(p.raw) || p.text == "-" || p.text == "+")) {
				d, ok = directoryArgument(p.text, true, cwd, shell, false, home, hasHome)
			}
			if ok && d != "" {
				dirs = append(dirs, d)
			} else {
				complete = false
			}
			pathFlag = false
			literalFlag = false
			continue
		}
		if !endOfParams && p.typ == "command_parameter" {
			if rePSStackFlag.MatchString(p.text) {
				return dirs, false
			}
			literalFlag = rePSLiteralFlag.MatchString(p.text)
			pathFlag = literalFlag || rePSPathFlag.MatchString(p.text)
			continue
		}
		sawOperand = true
		var d string
		var ok bool
		if !(hasPowerShellDotWildcard(p.raw) || (!endOfParams && (p.raw == "-" || p.raw == "+"))) {
			d, ok = directoryArgument(p.text, true, cwd, shell, false, home, hasHome)
		}
		if ok && d != "" {
			dirs = append(dirs, d)
		} else {
			complete = false
		}
	}
	return dirs, sawOperand && complete
}

func directoryArgument(value string, powershell bool, cwd, shell string, unquotedTilde bool, home string, hasHome bool) (string, bool) {
	if !powershell {
		return expandKnownDirectory(value, false, cwd, unquotedTilde, home, hasHome)
	}
	text := value
	if len(value) >= 2 && ((value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'')) {
		text = value[1 : len(value)-1]
	}
	if !hasHome {
		replaced := rePSAutoPwdOnly.ReplaceAllStringFunc(text, func(m string) string {
			if strings.HasSuffix(m, "/") || strings.HasSuffix(m, "\\") {
				return cwd + m[len(m)-1:]
			}
			return cwd
		})
		return expandKnownDirectory(replaced, true, cwd, false, home, hasHome)
	}
	replaced := rePSEnvBraced.ReplaceAllStringFunc(text, func(m string) string {
		sub := rePSEnvBraced.FindStringSubmatch(m)
		if len(sub) < 2 {
			return ""
		}
		return lookupEnvCompat(sub[1])
	})
	replaced = rePSEnvBare.ReplaceAllStringFunc(replaced, func(m string) string {
		sub := rePSEnvBare.FindStringSubmatch(m)
		if len(sub) < 2 {
			return ""
		}
		return lookupEnvCompat(sub[1])
	})
	replaced = rePSAutoDir.ReplaceAllStringFunc(replaced, func(m string) string {
		trail := ""
		if strings.HasSuffix(m, "/") || strings.HasSuffix(m, "\\") {
			trail = m[len(m)-1:]
			m = m[:len(m)-1]
		}
		key := strings.ToUpper(strings.Trim(strings.TrimPrefix(m, "$"), "{}"))
		switch key {
		case "HOME":
			return home + trail
		case "PWD":
			return cwd + trail
		default:
			return filepath.Dir(shell) + trail
		}
	})
	return expandKnownDirectory(replaced, true, cwd, false, home, hasHome)
}

func lookupEnvCompat(key string) string {
	if runtime.GOOS != "windows" {
		return os.Getenv(key)
	}
	for _, kv := range os.Environ() {
		if eq := strings.IndexByte(kv, '='); eq > 0 && strings.EqualFold(kv[:eq], key) {
			return kv[eq+1:]
		}
	}
	return ""
}

func expandKnownDirectory(value string, powershell bool, cwd string, unquotedTilde bool, home string, hasHome bool) (string, bool) {
	if strings.Contains(value, "$") || strings.Contains(value, "`") || (powershell && strings.HasPrefix(value, "(")) {
		return "", false
	}
	resolved := strings.ReplaceAll(value, "\x00", "$")
	if strings.HasPrefix(resolved, "~") {
		if !hasHome {
			if unquotedTilde || powershell {
				return resolved, true
			}
			return "./" + resolved, true
		}
		if resolved == "~" {
			return home, true
		}
		if strings.HasPrefix(resolved, "~/") || (runtime.GOOS == "windows" && strings.HasPrefix(resolved, `~\`)) {
			return filepath.Join(home, resolved[2:]), true
		}
	}
	if unquotedTilde && runtime.GOOS != "windows" {
		if resolved == "~+" {
			return cwd, true
		}
		if strings.HasPrefix(resolved, "~+/") {
			return filepath.Join(cwd, resolved[3:]), true
		}
		if reTildeDynamic.MatchString(resolved) {
			return "", false
		}
		if m := reTildeUser.FindStringSubmatch(resolved); len(m) == 2 {
			uHome := resolveUserHomeDir(m[1])
			if uHome == "" {
				return "", false
			}
			return filepath.Join(uHome, resolved[len(m[1])+1:]), true
		}
	}
	return resolved, true
}

func resolveUserHomeDir(name string) string {
	if u, err := user.Lookup(name); err == nil && u.HomeDir != "" {
		return u.HomeDir
	}
	if runtime.GOOS == "darwin" {
		cand := filepath.Join("/Users", name)
		if st, err := os.Stat(cand); err == nil && st.IsDir() {
			return cand
		}
	}
	return ""
}

// EvaluateShellCommand evaluates a full shell command line against the permission engine
// by scanning it into individual command resources and directory targets, matching
// OpenCode packages/core/src/shell/permissions.ts:16-60.
func (pe *PermissionEngine) EvaluateShellCommand(command, cwd string) (shellEffect PermissionAction, externalDirs []string) {
	return pe.EvaluateShellCommandForShell(command, defaultRuntimeShell(), cwd)
}

// EvaluateShellCommandForShell evaluates a command line using the given shell path/name.
func (pe *PermissionEngine) EvaluateShellCommandForShell(command, shell, cwd string) (shellEffect PermissionAction, externalDirs []string) {
	if pe == nil {
		return ActionAsk, nil
	}
	scan := ScanShellCommandForShell(command, shell, cwd)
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

func defaultRuntimeShell() string {
	if runtime.GOOS == "windows" {
		return "powershell.exe"
	}
	if sh := os.Getenv("SHELL"); sh != "" {
		return sh
	}
	return "/bin/sh"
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

func isSpaceByte(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f' || b == '\v'
}

// ---- Low-level scanner types shared by POSIX/Bash/Zsh and PowerShell ----

type rawCommand struct {
	resource          string
	words             []string
	rawWords          []string
	wordEnds          []int
	statementHead     bool
	declaration       bool
	redirectWordCount int // -1 if unset
	redirectPrefixEnd int // -1 if unset
}

type rawScanResult struct {
	opaque   bool
	reason   string
	commands []rawCommand
	end      int
}

const (
	shellMaxInputLength       = 64 * 1024
	shellMaxSubstitutionDepth = 32
)

func opaqueRes(reason string) rawScanResult {
	return rawScanResult{opaque: true, reason: reason}
}

func parseIntBase(s string, base int) int {
	v, err := strconv.ParseInt(s, base, 64)
	if err != nil {
		return -1
	}
	return int(v)
}

func isUnicodeSpace(r rune) bool {
	return unicode.IsSpace(r)
}

func runeAt(s string, i int) (rune, int) {
	if i >= len(s) {
		return 0, 0
	}
	return utf8.DecodeRuneInString(s[i:])
}
