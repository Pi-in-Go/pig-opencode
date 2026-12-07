package pigopencode

import (
	"regexp"
	"strings"
)

// Faithful port of OpenCode v2.4.3 packages/core/src/shell/scan.ts:1-1836 (POSIX/Bash/Zsh scanner).

var (
	bashRedirects      = []string{"&>>", "&>", "<<<", "<<-", "<<", "<>", "<&", ">&", ">|", ">>", ">", "<"}
	bashListOperators  = []string{"&&", "||", "|&"}
	zshListOperators   = []string{"&&", "||", "|&", "&!", "&|"}
	bashCaseOperators  = []string{";;&", ";;", ";&", ";|", "&&", "||", "|&"}
	zshCaseOperators   = []string{";;&", ";;", ";&", ";|", "&&", "||", "|&", "&!", "&|"}
	bashBindingBuiltin = map[string]bool{
		"declare": true, "typeset": true, "local": true, "export": true, "readonly": true,
		"private": true, "unset": true, "read": true, "getln": true, "vared": true,
		"getopts": true, "mapfile": true, "readarray": true, "compgen": true,
		"zparseopts": true, "zregexparse": true, "zformat": true, "zstyle": true,
		"zstat": true, "stat": true,
	}
	bashArithCmp = map[string]bool{
		"-eq": true, "-ne": true, "-lt": true, "-le": true, "-gt": true, "-ge": true,
	}
	bashAssignDecls = map[string]bool{
		"declare": true, "typeset": true, "export": true, "readonly": true, "local": true,
	}
	bashDecls = map[string]bool{
		"declare": true, "typeset": true, "export": true, "readonly": true, "local": true,
		"unset": true, "unsetenv": true,
	}
	bashPrecommands = map[string]bool{
		"builtin": true, "command": true, "time": true, "coproc": true, "!": true,
	}
	zshPrecommands = map[string]bool{
		"noglob": true, "nocorrect": true, "exec": true, "-": true,
	}
	zshArithBuiltins = map[string]bool{
		"integer": true, "float": true, "exit": true, "return": true,
		"shift": true, "break": true, "continue": true, "bye": true, "logout": true,
	}
	bashNonFuncKeywords = map[string]bool{
		"if": true, "for": true, "select": true, "case": true, "then": true,
		"elif": true, "else": true, "fi": true, "do": true, "done": true, "in": true, "esac": true,
	}
	bashAnsiEscapes = map[byte]string{
		'a': "\x07", 'b': "\b", 'e': "\x1b", 'E': "\x1b", 'f': "\f",
		'n': "\n", 'r': "\r", 't': "\t", 'v': "\v",
		'\\': "\\", '\'': "'", '"': `"`, '?': "?",
	}
)

var (
	reBashExpansion   = regexp.MustCompile(`\$(?:\\.|\\\n)*[({]|` + "`")
	reBashEscape      = regexp.MustCompile(`\\(?:x[\da-fA-F]{1,2}|[0-7]{1,3}|u[\da-fA-F]{1,4}|U[\da-fA-F]{1,8})`)
	reZshNullCmd      = regexp.MustCompile(`(?:READ)?NULLCMD`)
	reZshSpecialBind  = regexp.MustCompile(`^(?:-[A-Za-z]*v)?(?:(?:dis_)?(?:functions|[gs]?aliases)|options|commands)(?:\+?=|\[|$)`)
	reDupRedirectWord = regexp.MustCompile(`^(?:\d+-?|-)$`)
	reSetArrayFlag    = regexp.MustCompile(`^[-+][A-Za-z0-9]*A`)
	rePrintVFlag      = regexp.MustCompile(`^-[A-Za-z]*v`)
	reWaitPFlag       = regexp.MustCompile(`^-[nf]*p`)
	reWaitPFlagExact  = regexp.MustCompile(`^-[nf]*p$`)
	reExecAFlag       = regexp.MustCompile(`^-[cl]*a$`)
	reSetKFlag        = regexp.MustCompile(`^-[A-Za-z0-9]*k`)
	reSetOFlag        = regexp.MustCompile(`^[-+][A-Za-z0-9]*o`)
	reSetMFlag        = regexp.MustCompile(`^-[A-Za-z0-9]*m`)
	reSetOStrip       = regexp.MustCompile(`(?i)^[-+][A-Za-z0-9]*?o`)
	reZshUnsafeOpt    = regexp.MustCompile(`^(?:no)?(?:globsubst|kshglob|promptsubst|promptvars|aliases)$`)
	reIdentExact      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	reAssignHead      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\+?$`)
	reFdPrefix        = regexp.MustCompile(`^(?:\d+|\{[A-Za-z_][A-Za-z0-9_]*\})$`)
	reLeadingWS       = regexp.MustCompile(`^[ \t\n]+`)
	reParamNullCmd    = regexp.MustCompile(`^(?:READ)?NULLCMD$`)
	reParamZshSpecial = regexp.MustCompile(`^(?:(?:dis_)?(?:functions|[gs]?aliases)|options|commands)$`)
	reDeclArrayBash   = regexp.MustCompile(`\+?=(?:\(|[$` + "`" + `])`)
	reHex2            = regexp.MustCompile(`^[\da-fA-F]{1,2}`)
	reHex4            = regexp.MustCompile(`^[\da-fA-F]{1,4}`)
	reHex8            = regexp.MustCompile(`^[\da-fA-F]{1,8}`)
	reOct3            = regexp.MustCompile(`^[0-7]{1,3}`)
	reDollarSingle    = regexp.MustCompile(`^[A-Za-z_0-9@*#?$!-]`)
	reZshGlobQual     = regexp.MustCompile(`^\((?:[/F.@=*rwxAIERWsStUG^MTNDn-]|[oO][nLlamcdN]|[amc][Mwhmsd]?[-+]?\d+|L[kKmMpPgGtT]?[-+]?\d+|[lY][-+]?\d+|\[[-+]?\d+(?:,[-+]?\d+)?\]|,)+\)`)
	reZshSubscript    = regexp.MustCompile(`^\$(?:[\^=+~#]|\\\n)*(?:[A-Za-z_](?:[A-Za-z0-9_]|\\\n)*|[@*#?$!0-9-])(?:\\\n)*\[`)
	reZshGlobMod      = regexp.MustCompile(`^(?:[\^=~#+]|\\\n)*~`)
	reParamPrefix     = regexp.MustCompile(`^(?:\\\n)*(?:\([^)]*\))?(?:[!#^=+~]|\\\n)*`)
	reParamName       = regexp.MustCompile(`^(?:[A-Za-z_](?:[A-Za-z0-9_]|\\\n)*|\d(?:\d|\\\n)*|[@*#?$!-])(?:\\\n)*`)
	reParamPrompt     = regexp.MustCompile(`^@(?:\\\n)*[EP](?:\\\n)*\}`)
	reIndirectBang    = regexp.MustCompile(`^(?:\\\n)*!`)
	reNoforkOpen      = regexp.MustCompile(`^\$\{(?:\\\n)*(?:[ \t\n]|\|)`)
	reFuncHead        = regexp.MustCompile(`^(function[ \t](?:[ \t]|\\\n)*)?([A-Za-z_][\w.:+@%-]*)?(?:[ \t]|\\\n)*(\([ \t]*\))?((?:[ \t\n]|\\\n|#[^\n]*\n)*)`)
)

type bashContext struct {
	remaining    int
	dialect      string // "posix", "bash", "zsh"
	boundDollar  bool
	boundOpen    bool
	boundBracket bool
	sinkBracket  bool
	variableSink bool
	evalSink     bool
}

type bashHeredoc struct {
	delimiter     string
	dashDelimiter string
	hasDashDelim  bool
	quoted        bool
	tabs          bool
	binding       bool
	owned         bool
	commandIdx    int // -1 if none
	start         int
	hasStart      bool
}

type bashStructure struct {
	kind           string // "if", "while", "until", "for", "case", "repeat"
	phase          string // "header", "condition", "pattern", "body", "do"
	count          int
	sawElse        bool
	sawIn          bool
	patternStarted bool
	parenthesized  bool
}

type bashText struct {
	word    string
	literal string
	output  string
}

type bashState struct {
	input                  string
	context                *bashContext
	commands               []rawCommand
	nestedCommands         []rawCommand
	words                  []string
	rawWords               []string
	heredocs               *[]*bashHeredoc
	structures             []*bashStructure
	text                   bashText
	wordStarted            bool
	wordStart              int
	wordEnd                int
	commandStart           int // -1 if unset
	redirectWordCount      int // -1 if unset
	redirectPrefixEnd      int // -1 if unset
	ampersandRedirectWords int // -1 if unset
	commandWordIndex       int
	assignmentWord         bool
	assignmentHeadUnsafe   bool
	invalid                string
	redirectTarget         bool
	dupRedirect            bool
	hereString             bool
	hasRedirect            bool
	hasFileRedirect        bool
	compoundEnd            bool
	dangling               bool
	outer                  *bashText
}

type bashSpan struct {
	open   byte
	close  byte
	reject string
	mode   string // "quoted" or "arithmetic"
}

var (
	spanDouble          = bashSpan{close: '"', reject: "", mode: "quoted"}
	spanHeredoc         = bashSpan{reject: "", mode: "quoted"}
	spanArithmetic      = bashSpan{open: '(', close: ')', reject: ";#}", mode: "arithmetic"}
	spanForArithmetic   = bashSpan{open: '(', close: ')', reject: "#}", mode: "arithmetic"}
	spanBracketArith    = bashSpan{close: ']', reject: ";|&<>()[\n'\"\\#", mode: "arithmetic"}
	spanSubscript       = bashSpan{open: '[', close: ']', reject: `"}`, mode: "arithmetic"}
	spanQuotedSubscript = bashSpan{open: '[', close: ']', reject: `"`, mode: "quoted"}
	spanAssignSubscript = bashSpan{open: '[', close: ']', reject: " \t\n\r\v\f;&|<>()", mode: "arithmetic"}
	spanArithQuote      = bashSpan{close: '\'', reject: `()[];"}`, mode: "quoted"}
	spanArithDouble     = bashSpan{close: '"', reject: `()[];}`, mode: "quoted"}
	spanParameterQuote  = bashSpan{close: '\'', reject: `"}[]`, mode: "quoted"}
)

func scanPosixShell(input, dialect string) rawScanResult {
	if len(input) > shellMaxInputLength {
		return opaqueRes("invalid-structure")
	}
	if dialect == "" {
		dialect = "posix"
	}
	ctx := &bashContext{
		remaining: shellMaxInputLength * shellMaxSubstitutionDepth,
		dialect:   dialect,
	}
	res := scanBash(input, 0, 0, ctx, "", nil, nil)
	if res.opaque {
		return res
	}
	if ctx.boundDollar && ctx.boundOpen && (ctx.evalSink || ((ctx.boundBracket || ctx.sinkBracket) && ctx.variableSink)) {
		return opaqueRes("dynamic-execution")
	}
	return rawScanResult{commands: res.commands}
}

func (s *bashState) setInvalid(reason string) {
	if s.invalid == "" {
		s.invalid = reason
	}
}

func (s *bashState) topStructure() *bashStructure {
	if len(s.structures) == 0 {
		return nil
	}
	return s.structures[len(s.structures)-1]
}

func (s *bashState) bashStatement() {
	if st := s.topStructure(); st != nil {
		st.count++
	}
}

func (s *bashState) bashInHeader() bool {
	st := s.topStructure()
	if st == nil {
		return false
	}
	return st.phase == "header" || st.phase == "pattern" || st.phase == "do"
}

func (s *bashState) atCommandStart() bool {
	return len(s.words) == 0 && !s.hasRedirect && !s.compoundEnd && !s.bashInHeader()
}

func (s *bashState) pending() bool {
	return s.wordStarted || len(s.words) > 0 || s.hasRedirect || s.compoundEnd
}

func (s *bashState) endBashList() bool {
	if s.pending() {
		s.finishBashCommand(false, true)
	}
	return !s.dangling
}

func (s *bashState) closeBashList(end int) rawScanResult {
	if !s.endBashList() {
		return opaqueRes("invalid-structure")
	}
	if s.invalid != "" {
		return opaqueRes(s.invalid)
	}
	if len(s.structures) > 0 {
		return opaqueRes("compound-command")
	}
	return rawScanResult{commands: s.commands, end: end}
}

func (s *bashState) bashBuiltinIndex() int {
	name := s.commandWordIndex
	for name < len(s.words) && (bashPrecommands[s.words[name]] || (s.context.dialect != "bash" && zshPrecommands[s.words[name]])) {
		pre := s.words[name]
		name++
		for pre != "-" && name < len(s.words) && strings.HasPrefix(s.words[name], "-") {
			if pre == "exec" && reExecAFlag.MatchString(s.words[name]) {
				name++
			}
			name++
		}
	}
	return name
}

func (s *bashState) bashWordEvaluation() string {
	if s.redirectTarget {
		if s.hereString {
			return "deferred"
		}
		return ""
	}
	st := s.topStructure()
	if st != nil && st.kind == "repeat" && st.phase == "header" {
		return "arithmetic"
	}
	if st != nil && st.kind == "for" && st.phase == "header" && st.sawIn {
		return "deferred"
	}
	if s.commandWordIndex < 0 {
		if s.assignmentWord {
			return "deferred"
		}
		return ""
	}
	name := s.bashBuiltinIndex()
	if name < 0 || name >= len(s.words) {
		return ""
	}
	cmd := s.words[name]
	if cmd == "let" || (s.context.dialect != "bash" && zshArithBuiltins[cmd]) {
		return "arithmetic"
	}
	if cmd == "set" {
		for _, w := range s.words[name+1:] {
			if reSetArrayFlag.MatchString(w) {
				return "binding"
			}
		}
		return "deferred"
	}
	if bashBindingBuiltin[cmd] {
		opts := s.words[name+1:]
		allNonFlag := true
		for _, w := range opts {
			if strings.HasPrefix(w, "-") {
				allNonFlag = false
				if strings.ContainsAny(w, "EFin") {
					return "arithmetic"
				}
			}
		}
		if s.assignmentWord && bashAssignDecls[cmd] && allNonFlag &&
			(cmd == "export" || cmd == "readonly" || s.context.dialect == "zsh" || !reDeclArrayBash.MatchString(s.text.word)) {
			return "deferred"
		}
		return "binding"
	}
	if cmd == "printf" || cmd == "print" {
		check := func(w string) bool {
			if cmd == "print" {
				return rePrintVFlag.MatchString(w)
			}
			return strings.HasPrefix(w, "-v")
		}
		for _, w := range s.words[name+1:] {
			if check(w) {
				return "binding"
			}
		}
		if check(s.text.word) {
			return "binding"
		}
		return ""
	}
	if cmd == "wait" {
		last := ""
		if len(s.words) > 0 {
			last = s.words[len(s.words)-1]
		}
		if reWaitPFlag.MatchString(s.text.word) || reWaitPFlagExact.MatchString(last) {
			return "binding"
		}
		return ""
	}
	if cmd == "test" || cmd == "[" {
		last := ""
		if len(s.words) > 0 {
			last = s.words[len(s.words)-1]
		}
		if last == "-v" {
			return "binding"
		}
		if s.context.dialect != "bash" && last == "-t" {
			return "arithmetic"
		}
	}
	return ""
}

func (s *bashState) finishBashWord() {
	if !s.wordStarted {
		return
	}
	if strings.Contains(s.text.word, "PS4") {
		s.context.evalSink = true
	}
	evaluation := s.bashWordEvaluation()
	if s.context.dialect != "bash" && (reZshNullCmd.MatchString(s.text.word) ||
		((s.assignmentWord || evaluation == "binding") && reZshSpecialBind.MatchString(s.text.word))) {
		s.setInvalid("dynamic-execution")
	}
	if evaluation != "" && bashEvaluatesExpansion(&s.text, evaluation, s.context) {
		s.setInvalid("dynamic-execution")
	}
	if s.text.word != s.text.literal && s.commandWordIndex >= 0 {
		bi := s.bashBuiltinIndex()
		if bi >= 0 && bi < len(s.words) {
			b := s.words[bi]
			if b == "declare" || b == "typeset" || b == "local" {
				s.context.evalSink = true
			}
		}
	}
	if s.outer != nil {
		s.outer.output += " " + s.text.literal + " " + s.text.output
	}
	st := s.topStructure()
	repeatHeader := st != nil && st.kind == "repeat" && st.phase == "header"
	if !s.redirectTarget && repeatHeader {
		st.phase = "do"
	}
	if !s.redirectTarget && !repeatHeader {
		if !s.assignmentWord && s.commandWordIndex < 0 {
			s.commandWordIndex = len(s.words)
		}
		if s.commandStart < 0 {
			s.commandStart = s.wordStart
		}
		s.words = append(s.words, s.text.word)
		s.rawWords = append(s.rawWords, s.input[s.wordStart:s.wordEnd])
	}
	if s.redirectTarget {
		if !s.dupRedirect || !reDupRedirectWord.MatchString(s.input[s.wordStart:s.wordEnd]) {
			s.hasFileRedirect = true
		}
		if s.redirectPrefixEnd < 0 {
			s.redirectPrefixEnd = s.wordEnd
		}
	}
	s.redirectTarget = false
	s.dupRedirect = false
	s.hereString = false
	s.text.word = ""
	s.text.literal = ""
	s.text.output = ""
	s.wordStarted = false
	s.assignmentWord = false
	s.assignmentHeadUnsafe = false
}

func (s *bashState) finishBashCommand(boundary, newline bool) {
	s.finishBashWord()
	if s.redirectTarget {
		s.setInvalid("invalid-redirect")
	}
	s.redirectTarget = false
	if s.compoundEnd && len(s.words) > 0 {
		s.setInvalid("invalid-structure")
	}
	name := s.commandWordIndex
	inHeader := s.bashInHeader()
	if name >= 0 && (name >= len(s.words) || s.words[name] == "") {
		s.setInvalid("invalid-structure")
	}
	ownerIdx := -1
	if name >= 0 && !inHeader {
		resource := strings.Trim(s.input[s.commandStart:s.wordEnd], " \t\n")
		cmd := rawCommand{
			resource:          resource,
			words:             append([]string(nil), s.words[name:]...),
			rawWords:          append([]string(nil), s.rawWords[name:]...),
			redirectWordCount: -1,
			redirectPrefixEnd: -1,
		}
		if name == 0 && !s.hasRedirect && len(s.rawWords) > 0 && bashDecls[s.rawWords[0]] && strings.HasPrefix(resource, s.rawWords[0]) {
			cmd.declaration = true
		}
		if s.redirectWordCount >= 0 && s.redirectWordCount < len(s.words) {
			cmd.redirectWordCount = s.redirectWordCount - name
		}
		ownerIdx = len(s.commands)
		s.commands = append(s.commands, cmd)

		bi := s.bashBuiltinIndex()
		builtinName := ""
		var builtinArgs []string
		if bi >= 0 && bi < len(s.words) {
			builtinName = s.words[bi]
			builtinArgs = s.words[bi+1:]
		}
		if builtinName == "eval" {
			s.context.evalSink = true
		}
		if builtinName == "set" {
			for _, w := range builtinArgs {
				if reSetKFlag.MatchString(w) || w == "keyword" {
					s.setInvalid("dynamic-execution")
					break
				}
			}
		}
		if builtinName == "alias" {
			for _, w := range builtinArgs {
				if strings.Contains(w, "=") {
					s.setInvalid("dynamic-execution")
					break
				}
			}
		}
		if s.context.dialect != "bash" {
			if builtinName == "emulate" {
				s.setInvalid("dynamic-execution")
			} else if builtinName == "setopt" || builtinName == "unsetopt" || (builtinName == "set" && anyMatch(builtinArgs, reSetOFlag)) {
				for _, w := range builtinArgs {
					if reSetMFlag.MatchString(w) {
						s.setInvalid("dynamic-execution")
						break
					}
					norm := strings.NewReplacer("_", "", "-", "").Replace(strings.ToLower(reSetOStrip.ReplaceAllString(w, "")))
					if reZshUnsafeOpt.MatchString(norm) {
						s.setInvalid("dynamic-execution")
						break
					}
				}
			}
		}
		if s.context.dialect != "zsh" && builtinName == "compgen" {
			for _, w := range builtinArgs {
				if strings.HasPrefix(w, "-") && strings.ContainsAny(w, "CF") {
					s.setInvalid("dynamic-execution")
					break
				}
			}
		}
		if bashBindingBuiltin[builtinName] {
			for _, hd := range *s.heredocs {
				if !hd.binding {
					hd.binding = true
				}
			}
		}
	} else if name < 0 && !inHeader && s.commandStart >= 0 && (s.hasFileRedirect || (s.hasRedirect && !s.compoundEnd)) {
		rawSpan := s.input[s.commandStart:s.wordEnd]
		leading := len(reLeadingWS.FindString(rawSpan))
		resource := strings.TrimRight(rawSpan[leading:], " \t\n")
		if resource != "" {
			prefixEnd := len(resource)
			if s.redirectPrefixEnd >= 0 {
				p := s.redirectPrefixEnd - s.commandStart - leading
				if p < 1 {
					p = 1
				}
				if p > len(resource) {
					p = len(resource)
				}
				prefixEnd = p
			}
			prefixTok := resource[:prefixEnd]
			ownerIdx = len(s.commands)
			s.commands = append(s.commands, rawCommand{
				resource:          resource,
				words:             []string{prefixTok},
				rawWords:          []string{prefixTok},
				redirectWordCount: -1,
				redirectPrefixEnd: prefixEnd,
			})
		}
	}

	for _, hd := range *s.heredocs {
		if ownerIdx >= 0 && newline && !hd.owned {
			hd.commandIdx = ownerIdx
			hd.start = s.commandStart
			hd.hasStart = s.commandStart >= 0
		}
		hd.owned = true
	}
	if boundary && len(s.words) == 0 && !s.hasRedirect && !s.compoundEnd && !inHeader {
		s.setInvalid("invalid-structure")
	}
	if s.ampersandRedirectWords >= 0 && len(s.words) > s.ampersandRedirectWords {
		s.setInvalid("invalid-redirect")
	}
	if len(s.nestedCommands) > 0 {
		s.commands = append(s.commands, s.nestedCommands...)
		s.nestedCommands = s.nestedCommands[:0]
	}
	if !inHeader && (len(s.words) > 0 || s.hasRedirect) {
		s.bashStatement()
	}
	s.words = s.words[:0]
	s.rawWords = s.rawWords[:0]
	s.commandWordIndex = -1
	s.commandStart = -1
	s.dupRedirect = false
	s.hasRedirect = false
	s.hasFileRedirect = false
	s.redirectWordCount = -1
	s.redirectPrefixEnd = -1
	s.ampersandRedirectWords = -1
	s.compoundEnd = false
	s.dangling = false
}

func anyMatch(list []string, re *regexp.Regexp) bool {
	for _, s := range list {
		if re.MatchString(s) {
			return true
		}
	}
	return false
}

func scanBash(input string, start, depth int, ctx *bashContext, closeKind string, sharedHeredocs *[]*bashHeredoc, outer *bashText) rawScanResult {
	if depth > shellMaxSubstitutionDepth || ctx.remaining < 0 {
		return opaqueRes("invalid-structure")
	}
	hds := sharedHeredocs
	if hds == nil {
		local := []*bashHeredoc{}
		hds = &local
	}
	state := &bashState{
		input:                  input,
		context:                ctx,
		heredocs:               hds,
		wordStart:              start,
		wordEnd:                start,
		commandStart:           -1,
		redirectWordCount:      -1,
		redirectPrefixEnd:      -1,
		ampersandRedirectWords: -1,
		commandWordIndex:       -1,
		outer:                  outer,
	}

	for index := start; index < len(input); index++ {
		ctx.remaining--
		if ctx.remaining < 0 {
			return opaqueRes("invalid-structure")
		}
		ch := input[index]
		if ch == '\\' && index+1 < len(input) && input[index+1] == '\n' {
			index++
			continue
		}
		if !state.wordStarted {
			state.wordStart = index
			if ch == ' ' || ch == '\t' {
				continue
			}
			if ch == '}' &&
				len(state.words) == 0 &&
				!state.redirectTarget &&
				(closeKind == "}" || closeKind == "nofork") &&
				len(state.structures) == 0 &&
				(sharedHeredocs != nil || len(*state.heredocs) == 0) &&
				(closeKind == "nofork" || matchBraceCloseAhead(input, index+1)) {
				return state.closeBashList(index)
			}
			if ch == '}' {
				if len(state.structures) > 0 {
					return opaqueRes("compound-command")
				}
				return opaqueRes("invalid-structure")
			}
			step, ok, opq := scanBashCommandStart(state, index, depth, ctx)
			if opq != "" {
				return opaqueRes(opq)
			}
			if ok {
				index = step
				continue
			}
		}

		if ch == '\\' && index+1 >= len(input) {
			return opaqueRes("unterminated-escape")
		}
		if !state.assignmentWord && (ch == '\'' || ch == '"' || ch == '\\' || (ch == '$' && index+1 < len(input) && (input[index+1] == '\'' || input[index+1] == '"'))) {
			state.assignmentHeadUnsafe = true
		}
		stTop := state.topStructure()
		inCasePattern := stTop != nil && stTop.phase == "pattern"
		isArray := (ch == '=' || ch == '(') &&
			state.assignmentWord &&
			len(state.text.word) > 1 &&
			strings.HasSuffix(state.text.word, "=") &&
			!strings.HasSuffix(state.text.word, "==") &&
			(state.commandWordIndex < 0 || (state.commandWordIndex < len(state.rawWords) && bashAssignDecls[state.rawWords[state.commandWordIndex]]))

		if ch == '=' && (!state.wordStarted || isArray) && index+1 < len(input) && input[index+1] == '(' {
			end, opq := scanBashNested(input, index+2, depth, ctx, &state.nestedCommands, ")", nil)
			if opq != "" {
				return opaqueRes(opq)
			}
			state.wordStarted = true
			state.text.word += input[index : end+1]
			index = end
			state.wordEnd = index + 1
			continue
		}

		if strings.IndexByte("\\$'\"`<>", ch) >= 0 {
			allowBracket := !state.assignmentWord && state.commandWordIndex >= 0 && (len(state.rawWords) == 0 || !bashDecls[state.rawWords[0]])
			unit, ok, opq := scanBashUnit(input, index, depth, ctx, &state.nestedCommands, "word", allowBracket, &state.text)
			if opq != "" {
				return opaqueRes(opq)
			}
			if ok {
				state.wordStarted = true
				index = unit
				state.wordEnd = index + 1
				continue
			}
		}

		if ch == '[' && !inCasePattern && !state.assignmentWord && !state.assignmentHeadUnsafe && state.commandWordIndex < 0 && reIdentExact.MatchString(state.text.word) {
			var subCmds []rawCommand
			end, opq := scanBashSubscript(input, index+1, depth, ctx, &subCmds, spanAssignSubscript, &bashText{})
			if opq != "" {
				return opaqueRes(opq)
			}
			assign, opq2 := bashOperator(input, end+1, []string{"+=", "="})
			if opq2 != "" {
				return opaqueRes(opq2)
			}
			if assign != "" {
				if ctx.dialect == "posix" && strings.ContainsAny(input[index+1:end], "$`") {
					return opaqueRes("invalid-structure")
				}
				state.nestedCommands = append(state.nestedCommands, subCmds...)
				state.assignmentWord = true
				state.text.word += input[index : end+1]
				index = end
				state.wordEnd = index + 1
				continue
			}
		}

		if ch == '(' && (isArray || ((inCasePattern || ctx.dialect == "bash") && len(state.text.word) > 0 && strings.IndexByte("?*+@!", state.text.word[len(state.text.word)-1]) >= 0)) {
			mode := "pattern"
			if isArray {
				mode = "array"
			}
			end, opq := scanBashArrayOrPattern(input, index, depth+1, ctx, &state.nestedCommands, mode)
			if opq != "" {
				return opaqueRes(opq)
			}
			if bashCrossesHeredoc(state, index, end) {
				return opaqueRes("heredoc")
			}
			if isArray && end+1 < len(input) && strings.IndexByte(" \t\n;&|<>)", input[end+1]) < 0 {
				return opaqueRes("invalid-structure")
			}
			state.wordStarted = true
			state.text.word += input[index : end+1]
			index = end
			state.wordEnd = index + 1
			continue
		}

		if ch == '#' && !state.wordStarted {
			nl := strings.IndexByte(input[index:], '\n')
			if nl < 0 {
				break
			}
			index = index + nl - 1
			continue
		}

		if strings.IndexByte("<>&|;\n", ch) >= 0 {
			step, opq := scanBashOperatorOrSeparator(state, index, depth, ctx)
			if opq != "" {
				return opaqueRes(opq)
			}
			index = step
			continue
		}

		if inCasePattern && ch == ')' {
			state.finishBashWord()
			index--
			continue
		}
		if ch == ')' {
			if closeKind != ")" || len(state.structures) > 0 || (sharedHeredocs == nil && len(*state.heredocs) > 0) {
				return opaqueRes("compound-command")
			}
			return state.closeBashList(index)
		}

		if ch == '(' && ctx.dialect == "zsh" && state.wordStarted && !inCasePattern {
			if m := reZshGlobQual.FindString(input[index:]); m != "" && matchBraceCloseAhead(input, index+len(m)) {
				end := index + len(m) - 1
				bashAppend(&state.text, m)
				index = end
				state.wordEnd = index + 1
				continue
			}
		}
		if ch == '(' {
			if state.wordStarted {
				return opaqueRes("dynamic-execution")
			}
			return opaqueRes("compound-command")
		}
		if ch != ' ' && ch != '\t' && ch != '\n' {
			r, _ := runeAt(input, index)
			if isUnicodeSpace(r) {
				return opaqueRes("invalid-structure")
			}
		}
		if ch == ' ' || ch == '\t' {
			state.finishBashWord()
			continue
		}
		state.wordStarted = true
		if ch == '=' && !state.assignmentWord && !state.assignmentHeadUnsafe && reAssignHead.MatchString(state.text.word) {
			state.assignmentWord = true
		}
		bashAppend(&state.text, string(ch))
		state.wordEnd = index + 1
	}

	if closeKind != "" {
		if closeKind == ")" {
			return opaqueRes("command-substitution")
		}
		return opaqueRes("invalid-structure")
	}
	if len(*state.heredocs) > 0 {
		return opaqueRes("heredoc")
	}
	return state.closeBashList(len(input))
}

func scanBashOperatorOrSeparator(state *bashState, index, depth int, ctx *bashContext) (int, string) {
	input := state.input
	ch := input[index]
	var redirect string
	var opq string
	if ch == '<' || ch == '>' || ch == '&' {
		redirect, opq = bashOperator(input, index, bashRedirects)
		if opq != "" {
			return 0, opq
		}
	}
	caseHead := state.topStructure()
	if redirect != "" && caseHead != nil && caseHead.kind == "case" && caseHead.phase != "body" {
		return 0, "invalid-redirect"
	}
	if redirect != "" {
		state.hasRedirect = true
		if state.commandStart < 0 {
			state.commandStart = state.wordStart
		}
		if state.redirectTarget {
			state.setInvalid("invalid-redirect")
		}
		fdPrefix := state.wordStarted && !state.assignmentHeadUnsafe && reFdPrefix.MatchString(state.text.word)
		if fdPrefix {
			state.text.word = ""
			state.text.literal = ""
			state.text.output = ""
			state.wordStarted = false
		} else {
			state.finishBashWord()
		}
		if strings.HasPrefix(redirect, "&") && ctx.dialect == "posix" && state.ampersandRedirectWords < 0 {
			state.ampersandRedirectWords = len(state.words)
		}
		if state.redirectWordCount < 0 && state.commandWordIndex >= 0 {
			state.redirectWordCount = len(state.words)
		}
		if redirect == "<<" || redirect == "<<-" {
			delim, ok := bashHeredocDelimiter(input, index+len(redirect), redirect == "<<-", ctx.dialect)
			if !ok {
				return 0, "invalid-redirect"
			}
			state.hasFileRedirect = true
			if state.redirectPrefixEnd < 0 {
				after := index + len(redirect)
				if after < len(input) && (input[after] == ' ' || input[after] == '\t') {
					state.redirectPrefixEnd = after
				} else {
					state.redirectPrefixEnd = delim.end + 1
				}
			}
			*state.heredocs = append(*state.heredocs, delim.hd)
			state.wordEnd = delim.end + 1
			state.redirectTarget = false
			state.dupRedirect = false
			return delim.end, ""
		}
		after := index + len(redirect)
		if after < len(input) && (input[after] == ' ' || input[after] == '\t' || input[after] == '\n') && state.redirectPrefixEnd < 0 {
			state.redirectPrefixEnd = after
		}
		state.redirectTarget = true
		state.dupRedirect = redirect == "<&" || redirect == ">&"
		state.hereString = redirect == "<<<"
		return index + len(redirect) - 1, ""
	}

	if st := state.topStructure(); st != nil && st.phase == "pattern" && ch == '|' {
		state.finishBashWord()
		return index - 1, ""
	}
	st := state.topStructure()
	caseBody := st != nil && st.kind == "case" && st.phase == "body"
	ops := bashListOperators
	if ctx.dialect == "zsh" {
		if caseBody {
			ops = zshCaseOperators
		} else {
			ops = zshListOperators
		}
	} else if caseBody {
		ops = bashCaseOperators
	}
	operator, opq2 := bashOperator(input, index, ops)
	if opq2 != "" {
		return 0, opq2
	}
	sep := operator
	if sep == "" {
		sep = string(ch)
	}
	if caseBody && strings.HasPrefix(sep, ";") && len(sep) > 1 {
		if !state.endBashList() {
			return 0, "invalid-structure"
		}
		st.phase = "pattern"
		st.patternStarted = false
		return index + len(sep) - 1, ""
	}
	if st != nil && st.kind == "case" && (st.phase == "header" || st.phase == "pattern") {
		if sep != "\n" {
			return 0, "compound-command"
		}
		if st.phase == "pattern" && (state.wordStarted || len(state.words) > 0) {
			return 0, "compound-command"
		}
		state.finishBashWord()
		return readBashHeredocs(state, index, depth, ctx)
	}
	if st != nil && (st.kind == "for" || st.kind == "repeat") && (st.phase == "header" || st.phase == "do") {
		if sep != ";" && sep != "\n" {
			return 0, "compound-command"
		}
		if st.phase == "header" && !st.sawIn && !state.wordStarted && len(state.words) == 0 {
			return 0, "compound-command"
		}
	}
	if sep == "\n" && !state.pending() {
		return readBashHeredocs(state, index, depth, ctx)
	}
	if sep == ";" && ctx.dialect == "zsh" && !state.pending() && !state.dangling {
		return index, ""
	}
	state.finishBashCommand(true, sep == "\n")
	if st != nil && st.kind == "for" && st.phase == "header" {
		st.phase = "do"
	}
	state.dangling = !(sep == ";" || sep == "\n" || (strings.HasPrefix(sep, "&") && sep != "&&"))
	if sep == "\n" && len(*state.heredocs) > 0 {
		return index - 1, ""
	}
	return index + len(sep) - 1, ""
}

func readBashHeredocs(state *bashState, index, depth int, ctx *bashContext) (int, string) {
	end := index
	pending := *state.heredocs
	*state.heredocs = nil
	for _, hd := range pending {
		body, ok := bashHeredocBody(state.input, end+1, hd)
		if !ok {
			return 0, "heredoc"
		}
		if hd.commandIdx >= 0 && hd.commandIdx < len(state.commands) && hd.hasStart {
			state.commands[hd.commandIdx].resource = strings.TrimSpace(state.input[hd.start:body.end])
		}
		text := &bashText{}
		if hd.quoted {
			text.word = body.source
			text.literal = body.source
		} else {
			_, opq := scanBashSpan(body.source, 0, depth, ctx, &state.commands, spanHeredoc, true, text)
			if opq != "" {
				return 0, opq
			}
		}
		if hd.binding {
			bashEvaluatesExpansion(text, "deferred", ctx)
		}
		end = body.end
	}
	return end, ""
}

func bashCrossesHeredoc(state *bashState, start, end int) bool {
	return len(*state.heredocs) > 0 && strings.Contains(state.input[start:end], "\n")
}

func scanBashCommandStart(state *bashState, index, depth int, ctx *bashContext) (int, bool, string) {
	input := state.input
	ch := input[index]
	st := state.topStructure()

	if st != nil && st.phase == "pattern" && !st.patternStarted && len(state.words) == 0 && ch == '(' {
		st.patternStarted = true
		return index, true, ""
	}
	if st != nil && st.phase == "pattern" && ch == '|' {
		if len(state.words) == 0 {
			return 0, false, "compound-command"
		}
		state.finishBashWord()
		st.patternStarted = true
		return index, true, ""
	}
	if st != nil && st.phase == "pattern" && ch == ')' {
		if len(state.words) == 0 {
			return 0, false, "compound-command"
		}
		state.finishBashCommand(false, false)
		st.phase = "body"
		st.count = 0
		return index, true, ""
	}
	if st != nil && st.kind == "for" && st.phase == "header" && ch == '(' && (index+1 >= len(input) || input[index+1] != '(') {
		end, opq := scanBashArrayOrPattern(input, index, depth+1, ctx, &state.nestedCommands, "array")
		if opq != "" {
			return 0, false, opq
		}
		if bashCrossesHeredoc(state, index, end) {
			return 0, false, "heredoc"
		}
		state.finishBashCommand(false, false)
		st.phase = "do"
		st.parenthesized = true
		if !matchDoAhead(input, end+1) {
			state.structures = state.structures[:len(state.structures)-1]
		}
		return end, true, ""
	}
	if st != nil && st.kind == "repeat" && st.phase == "do" && ch != '\n' && ch != '#' && ch != ';' {
		if tok := matchIdentToken(input, index); tok != "do" {
			state.structures = state.structures[:len(state.structures)-1]
		}
	}

	kwStep, kwOk, kwOpq := scanBashKeyword(state, index, depth, ctx)
	if kwOpq != "" {
		return 0, false, kwOpq
	}
	if kwOk {
		return kwStep, true, ""
	}

	st = state.topStructure()
	if st != nil && st.kind == "for" && st.phase == "do" && ch != '\n' && ch != '#' && ch != ';' {
		if ch != '{' || !matchSpaceContAhead(input, index+1) {
			return 0, false, "compound-command"
		}
		state.structures = state.structures[:len(state.structures)-1]
	}

	atStart := state.atCommandStart()
	if atStart && ch == '(' {
		if fl := bashFunctionHeadLength(input, index); fl > 0 {
			return index + fl - 1, true, ""
		}
	}
	if atStart && ch == '!' && matchNegationAhead(input, index+1) {
		return index, true, ""
	}

	forHeader := st != nil && st.kind == "for" && st.phase == "header"
	var compoundOpen string
	if (atStart || forHeader) && (ch == '(' || ch == '[') {
		var opq string
		compoundOpen, opq = bashOperator(input, index, []string{"((", "[["})
		if opq != "" {
			return 0, false, opq
		}
	}
	if compoundOpen == "((" {
		if forHeader && len(state.words) > 0 {
			return 0, false, "compound-command"
		}
		sp := spanArithmetic
		if forHeader {
			sp = spanForArithmetic
		}
		end, closed, opq := scanBashArithmetic(input, index+2, depth, ctx, &state.commands, sp)
		if opq != "" {
			return 0, false, opq
		}
		if closed {
			if bashCrossesHeredoc(state, index, end) {
				return 0, false, "heredoc"
			}
			if !forHeader && ctx.dialect == "posix" {
				sub := scanBash(input, index+1, depth+1, ctx, ")", nil, nil)
				if sub.opaque {
					return 0, false, sub.reason
				}
				if sub.end != end {
					return 0, false, "compound-command"
				}
				seen := make(map[string]bool, len(state.commands))
				for _, c := range state.commands {
					seen[bashCommandKey(c)] = true
				}
				for _, c := range sub.commands {
					if !seen[bashCommandKey(c)] {
						state.commands = append(state.commands, c)
					}
				}
			}
			if forHeader {
				st.phase = "do"
				st.sawIn = true
			} else {
				state.bashStatement()
				state.compoundEnd = true
			}
			return end, true, ""
		}
		if forHeader {
			return 0, false, "invalid-structure"
		}
	}

	if atStart && (ch == '(' || (ch == '{' && matchSpaceContAhead(input, index+1))) {
		closeCh := ")"
		if ch == '{' {
			closeCh = "}"
		}
		group := scanBash(input, index+1, depth+1, ctx, closeCh, state.heredocs, nil)
		if group.opaque {
			return 0, false, group.reason
		}
		if strings.TrimSpace(input[index+1:group.end]) == "" {
			return 0, false, "invalid-structure"
		}
		state.commands = append(state.commands, group.commands...)
		state.bashStatement()
		state.compoundEnd = true
		return group.end, true, ""
	}

	if atStart && compoundOpen == "[[" && matchSpaceContAhead(input, index+2) {
		end, opq := scanBashConditional(input, index+2, depth, ctx, &state.commands)
		if opq != "" {
			return 0, false, opq
		}
		if bashCrossesHeredoc(state, index, end) {
			return 0, false, "heredoc"
		}
		state.bashStatement()
		state.compoundEnd = true
		return end, true, ""
	}

	return 0, false, ""
}

func bashCommandKey(c rawCommand) string {
	return c.resource + "\x00" + strings.Join(c.words, "\x01")
}

func scanBashKeyword(state *bashState, index, depth int, ctx *bashContext) (int, bool, string) {
	input := state.input
	ch := input[index]
	if !((ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') || ch == '_') {
		return 0, false, ""
	}
	st := state.topStructure()
	tok := matchIdentToken(input, index)
	end := index + len(tok) - 1

	if st != nil && st.kind == "case" && st.phase == "header" && tok == "in" {
		if len(state.words) != 1 || state.hasRedirect {
			return 0, false, "compound-command"
		}
		state.finishBashCommand(false, false)
		st.phase = "pattern"
		st.patternStarted = false
		return end, true, ""
	}
	if st != nil && st.kind == "for" && (st.phase == "header" || st.phase == "do") && !st.sawIn && !st.parenthesized && tok == "in" && (st.phase == "do" || len(state.words) >= 1) {
		st.sawIn = true
		st.phase = "header"
		return end, true, ""
	}
	if st != nil && st.phase == "pattern" && !st.patternStarted && len(state.words) == 0 && tok == "esac" {
		state.structures = state.structures[:len(state.structures)-1]
		state.bashStatement()
		state.compoundEnd = true
		return end, true, ""
	}
	if st != nil && st.kind == "for" && st.phase == "header" && !st.sawIn && len(state.words) == 1 && !state.hasRedirect && tok == "do" {
		state.finishBashCommand(false, false)
		st.phase = "do"
	}

	inHeader := state.bashInHeader()
	if (tok == "then" || tok == "elif" || tok == "else" || tok == "fi" || tok == "do" || tok == "done" || tok == "esac") &&
		len(state.words) == 0 && !state.redirectTarget && (!inHeader || (tok == "do" && st != nil && st.phase == "do")) {
		if (state.hasRedirect && ctx.dialect != "zsh") || !state.endBashList() || st == nil {
			return 0, false, "compound-command"
		}
		switch tok {
		case "then":
			if st.kind != "if" || st.phase != "condition" || st.count == 0 {
				return 0, false, "compound-command"
			}
			st.phase = "body"
			st.count = 0
			return end, true, ""
		case "elif", "else":
			if st.kind != "if" || st.phase != "body" || st.count == 0 || st.sawElse {
				return 0, false, "compound-command"
			}
			if tok == "elif" {
				st.phase = "condition"
			} else {
				st.phase = "body"
				st.sawElse = true
			}
			st.count = 0
			return end, true, ""
		case "do":
			if (st.kind != "for" && st.kind != "while" && st.kind != "until" && st.kind != "repeat") ||
				(st.phase != "condition" && st.phase != "do") ||
				(st.kind != "for" && st.kind != "repeat" && st.count == 0) {
				return 0, false, "compound-command"
			}
			st.phase = "body"
			st.count = 0
			return end, true, ""
		case "fi":
			if st.kind != "if" || st.phase != "body" || st.count == 0 {
				return 0, false, "compound-command"
			}
		case "done":
			if (st.kind != "for" && st.kind != "while" && st.kind != "until" && st.kind != "repeat") || st.phase != "body" || st.count == 0 {
				return 0, false, "compound-command"
			}
		case "esac":
			if st.kind != "case" || st.phase == "header" {
				return 0, false, "compound-command"
			}
		}
		state.structures = state.structures[:len(state.structures)-1]
		state.bashStatement()
		state.compoundEnd = true
		return end, true, ""
	}

	if !state.atCommandStart() {
		return 0, false, ""
	}
	if defLen := bashFunctionHeadLength(input, index); defLen > 0 {
		return index + defLen - 1, true, ""
	}
	if tok == "if" || tok == "while" || tok == "until" || tok == "for" || tok == "select" || tok == "case" || (tok == "repeat" && ctx.dialect != "bash") {
		if depth+len(state.structures) >= shellMaxSubstitutionDepth {
			return 0, false, "compound-command"
		}
		kind := tok
		if tok == "select" {
			kind = "for"
		}
		phase := "condition"
		if tok == "for" || tok == "select" || tok == "case" || tok == "repeat" {
			phase = "header"
		}
		state.structures = append(state.structures, &bashStructure{kind: kind, phase: phase})
		state.dangling = false
		return end, true, ""
	}
	if tok == "coproc" {
		if n := matchCoprocAhead(input, index); n > 0 {
			return index + n - 1, true, ""
		}
	}
	if tok == "time" {
		if n := matchTimeAhead(input, index); n > 0 {
			return index + n - 1, true, ""
		}
	}
	return 0, false, ""
}

func bashFunctionHeadLength(input string, start int) int {
	sub := reFuncHead.FindStringSubmatch(input[start:])
	if len(sub) == 0 {
		return 0
	}
	hasFuncKw := sub[1] != ""
	name := sub[2]
	hasParens := sub[3] != ""
	if hasFuncKw {
		if name == "" {
			return 0
		}
	} else {
		if !hasParens || bashNonFuncKeywords[name] {
			return 0
		}
	}
	after := start + len(sub[0])
	if !matchFunctionBodyAhead(input, after) {
		return 0
	}
	return len(sub[0]) - len(sub[4])
}

func scanBashUnit(input string, index, depth int, ctx *bashContext, commands *[]rawCommand, mode string, allowBracket bool, text *bashText) (int, bool, string) {
	ch := input[index]
	var next byte
	if index+1 < len(input) {
		next = input[index+1]
	}
	if ch == '\\' {
		if mode == "quoted" && next != '$' && next != '`' && next != '"' && next != '\\' && next != '\n' {
			return 0, false, ""
		}
		if text != nil && next != '\n' && index+1 < len(input) {
			bashAppend(text, input[index+1:index+2])
		}
		return index + 1, true, ""
	}
	if ch == '$' && ctx.dialect != "bash" && zshEvaluates(input, index) {
		return 0, false, "dynamic-execution"
	}
	if ch == '$' && ctx.dialect != "bash" && (mode == "word" || mode == "quoted") {
		if m := reZshSubscript.FindString(input[index:]); m != "" {
			bracket := index + len(m)
			subText := &bashText{}
			sp := spanSubscript
			if mode == "quoted" {
				sp = spanQuotedSubscript
			}
			end, opq := scanBashSubscript(input, bracket, depth, ctx, commands, sp, subText)
			if opq != "" {
				return 0, false, opq
			}
			if text != nil {
				text.word += input[index:bracket] + subText.word + "]"
			}
			return end, true, ""
		}
	}

	var opener string
	var opq string
	if ch == '$' {
		opener, opq = bashOperator(input, index, []string{"$$", "$((", "$(", "${", "$[", "$'", `$"`})
	} else if mode == "word" && (ch == '<' || ch == '>') {
		opener, opq = bashOperator(input, index, []string{string(ch) + "("})
	}
	if opq != "" {
		return 0, false, opq
	}
	if opener == "$$" {
		qStart := skipLineCont(input, index+2)
		if qStart < len(input) && input[qStart] == '\'' {
			nextQ := strings.IndexByte(input[qStart+1:], '\'')
			if nextQ < 0 {
				return 0, false, "unterminated-quote"
			}
			nextQ += qStart + 1
			if strings.Contains(input[qStart+1:nextQ], `\`) && strings.IndexByte(input[nextQ+1:], '\'') >= 0 {
				return 0, false, "unterminated-quote"
			}
		}
		if text != nil {
			text.word += "$$"
		}
		return index + 1, true, ""
	}
	if mode == "word" && opener == "$'" {
		val, end, opq := bashAnsiQuote(input, index+1, ctx.dialect, true)
		if opq != "" {
			return 0, false, opq
		}
		firstQ := strings.IndexByte(input[index+2:], '\'')
		if firstQ >= 0 {
			firstQ += index + 2
		}
		if end != firstQ {
			if (ctx.dialect != "bash" && index >= 2 && input[index-2] == '$') ||
				(ctx.dialect == "posix" && (nextQuoteBefore(input, firstQ+1, end) || hasDashAnsiConflict(input[firstQ+1:]))) {
				return 0, false, "unterminated-quote"
			}
		}
		if text != nil {
			bashAppend(text, val)
		}
		return end, true, ""
	}
	if mode == "arithmetic" && opener == "$'" {
		val, end, opq := bashAnsiQuote(input, index+1, ctx.dialect, true)
		firstQ := strings.IndexByte(input[index+2:], '\'')
		if firstQ >= 0 {
			firstQ += index + 2
		}
		if opq != "" || end != firstQ || strings.ContainsAny(val, `()[];"}`) {
			return 0, false, "invalid-structure"
		}
		if text != nil {
			bashAppend(text, val)
		}
		spEnd, spOpq := scanBashSpan(input, index+2, depth, ctx, commands, spanArithQuote, allowBracket, text)
		if spOpq != "" {
			return 0, false, spOpq
		}
		return spEnd, true, ""
	}
	if mode == "word" && ch == '\'' {
		end := strings.IndexByte(input[index+1:], '\'')
		if end < 0 {
			return 0, false, "unterminated-quote"
		}
		end += index + 1
		if text != nil {
			bashAppend(text, input[index+1:end])
		}
		return end, true, ""
	}
	if mode == "arithmetic" && ch == '\'' {
		end, opq := scanBashSpan(input, index+1, depth, ctx, commands, spanArithQuote, allowBracket, text)
		if opq != "" {
			return 0, false, opq
		}
		return end, true, ""
	}
	if mode == "word" && opener == `$"` {
		end, opq := scanBashSpan(input, index+2, depth, ctx, commands, spanDouble, allowBracket, text)
		if opq != "" {
			return 0, false, opq
		}
		return end, true, ""
	}
	if mode != "quoted" && ch == '"' {
		sp := spanDouble
		if mode == "arithmetic" {
			sp = spanArithDouble
		}
		end, opq := scanBashSpan(input, index+1, depth, ctx, commands, sp, allowBracket, text)
		if opq != "" {
			return 0, false, opq
		}
		return end, true, ""
	}

	hasEnd := false
	end := 0
	if opener == "<(" || opener == ">(" {
		end, opq = scanBashNested(input, index+2, depth, ctx, commands, ")", nil)
		if opq != "" {
			return 0, false, opq
		}
		hasEnd = true
	} else if (opener != "" && opener != "$'" && opener != `$"`) || ch == '`' {
		end, opq = scanBashDollarOrBacktick(input, index, depth, ctx, commands, mode != "word", allowBracket, text)
		if opq != "" {
			return 0, false, opq
		}
		hasEnd = true
	}
	if !hasEnd && ch == '$' && index+1 < len(input) && reDollarSingle.MatchString(input[index+1:index+2]) {
		if text != nil {
			text.word += "$"
		}
		return index, true, ""
	}
	if hasEnd {
		if text != nil {
			text.word += input[index : end+1]
		}
		return end, true, ""
	}
	return 0, false, ""
}

func nextQuoteBefore(input string, from, limit int) bool {
	if from > len(input) {
		return false
	}
	idx := strings.IndexByte(input[from:], '\'')
	return idx >= 0 && from+idx < limit
}

func hasDashAnsiConflict(s string) bool {
	return strings.ContainsAny(s, "#\"\n") || strings.Contains(s, `\'`)
}

func zshEvaluates(input string, index int) bool {
	at := index + 1
	if strings.HasPrefix(input[at:], "{\\\n") {
		return true
	}
	if at+1 < len(input) && input[at] == '{' && input[at+1] == '(' {
		end, ok := matchZshSafeFlags(input, index)
		if !ok {
			return true
		}
		at = end
	}
	if at < len(input) && input[at] == '{' {
		at++
	}
	return reZshGlobMod.MatchString(input[at:])
}

// matchZshSafeFlags implements ZSH_SAFE_FLAGS_RE without PCRE backreferences.
func matchZshSafeFlags(input string, index int) (int, bool) {
	if !strings.HasPrefix(input[index:], "${(") {
		return 0, false
	}
	i := index + 3
	for i < len(input) {
		ch := input[i]
		if ch == ')' {
			return i + 1, true
		}
		if ch == 'q' {
			if i+1 < len(input) && input[i+1] == '+' {
				i += 2
				continue
			}
			return 0, false
		}
		if ch == 'j' || ch == 's' {
			if i+1 >= len(input) {
				return 0, false
			}
			delim := input[i+1]
			if strings.IndexByte("({[<\\", delim) >= 0 {
				return 0, false
			}
			i += 2
			for i < len(input) && input[i] != delim {
				if input[i] == ')' {
					return 0, false
				}
				i++
			}
			if i >= len(input) {
				return 0, false
			}
			i++
			continue
		}
		if strings.IndexByte("@AaBbCcDEfFikLMmNnOopPqStUuVvWwXZz0-", ch) >= 0 {
			i++
			continue
		}
		return 0, false
	}
	return 0, false
}

// zshFlagsContainP checks whether safe Zsh flags at `${(...)}` include `P` outside s/j args.
func zshFlagsContainP(input string, start int) bool {
	end, ok := matchZshSafeFlags(input, start)
	if !ok {
		return false
	}
	i := start + 3
	for i < end-1 {
		ch := input[i]
		if ch == 'j' || ch == 's' {
			delim := input[i+1]
			i += 2
			for i < end-1 && input[i] != delim {
				i++
			}
			i++
			continue
		}
		if ch == 'P' {
			return true
		}
		i++
	}
	return false
}

func bashAppend(text *bashText, val string) {
	text.word += val
	text.literal += val
}

func bashEvaluatesExpansion(text *bashText, evaluation string, ctx *bashContext) bool {
	combined := text.literal + " " + text.output
	hasExpansion := reBashExpansion.MatchString(combined)
	hasEscape := reBashEscape.MatchString(combined)
	if hasExpansion || hasEscape || strings.ContainsAny(text.literal, "$`") {
		ctx.boundDollar = true
	}
	if hasExpansion || hasEscape || strings.ContainsAny(text.literal, "({`") {
		ctx.boundOpen = true
	}
	if hasExpansion || hasEscape || strings.TrimSpace(text.output) != "" || strings.Contains(combined, "[") {
		ctx.boundBracket = true
	}
	if evaluation == "deferred" {
		return false
	}
	if strings.Contains(text.word, "[") || strings.Contains(combined, "[") {
		ctx.sinkBracket = true
	}
	if evaluation == "arithmetic" {
		if hasArithVariableSink(text.word) {
			ctx.variableSink = true
		}
		return hasExpansion
	}
	if strings.Contains(text.word, "$") || strings.Contains(combined, "[") {
		ctx.variableSink = true
	}
	return strings.Contains(combined, "[") && hasExpansion
}

// hasArithVariableSink mirrors /[A-Za-z_]|(?:\$(?![?#!-]|\$(?!\[)))/.
func hasArithVariableSink(word string) bool {
	for i := 0; i < len(word); i++ {
		ch := word[i]
		if (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') || ch == '_' {
			return true
		}
		if ch == '$' {
			if i+1 >= len(word) {
				return true
			}
			nxt := word[i+1]
			if nxt == '?' || nxt == '#' || nxt == '!' || nxt == '-' {
				continue
			}
			if nxt == '$' {
				if i+2 < len(word) && word[i+2] == '[' {
					return true
				}
				continue
			}
			return true
		}
	}
	return false
}

func scanBashSubscript(input string, start, depth int, ctx *bashContext, commands *[]rawCommand, sp bashSpan, text *bashText) (int, string) {
	end, opq := scanBashSpan(input, start, depth, ctx, commands, sp, false, text)
	if opq != "" {
		return 0, opq
	}
	ctx.sinkBracket = true
	if bashEvaluatesExpansion(text, "arithmetic", ctx) {
		return 0, "dynamic-execution"
	}
	return end, ""
}

func scanBashSpan(input string, start, depth int, ctx *bashContext, commands *[]rawCommand, sp bashSpan, allowBracket bool, text *bashText) (int, string) {
	nesting := 0
	for index := start; index < len(input); index++ {
		ctx.remaining--
		if ctx.remaining < 0 {
			return 0, "invalid-structure"
		}
		ch := input[index]
		if sp.close != 0 && ch == sp.close && nesting == 0 {
			return index, ""
		}
		if strings.IndexByte(sp.reject, ch) >= 0 {
			prev := byte(0)
			if index > 0 {
				prev = input[index-1]
			}
			if !(ch == '#' && ((prev >= '0' && prev <= '9') || prev == '$')) {
				return 0, "invalid-structure"
			}
		}
		if sp.open != 0 && ch == sp.open {
			nesting++
			if nesting+depth > shellMaxSubstitutionDepth {
				return 0, "invalid-structure"
			}
		}
		if sp.close != 0 && ch == sp.close {
			nesting--
		}
		var unit int
		var ok bool
		var opq string
		if (sp.open == 0 || ch != sp.open) && (sp.close == 0 || ch != sp.close) {
			unit, ok, opq = scanBashUnit(input, index, depth, ctx, commands, sp.mode, allowBracket, text)
			if opq != "" {
				return 0, opq
			}
		}
		if ok {
			index = unit
		} else if ch == '\\' && index+1 < len(input) && ((sp.open != 0 && input[index+1] == sp.open) || (sp.close != 0 && input[index+1] == sp.close)) {
			if text != nil {
				bashAppend(text, input[index:index+2])
			}
			index++
		} else if text != nil {
			bashAppend(text, string(ch))
		}
	}
	if sp.close != 0 {
		return 0, "unterminated-quote"
	}
	return len(input), ""
}

func scanBashNested(input string, start, depth int, ctx *bashContext, commands *[]rawCommand, closeKind string, text *bashText) (int, string) {
	nested := scanBash(input, start, depth+1, ctx, closeKind, nil, text)
	if nested.opaque {
		return 0, nested.reason
	}
	*commands = append(*commands, nested.commands...)
	return nested.end, ""
}

func bashOperator(input string, index int, operators []string) (string, string) {
	var buf [3]byte
	n := 0
	for cursor := index; n < 3 && cursor < len(input); cursor++ {
		if cursor+1 < len(input) && input[cursor] == '\\' && input[cursor+1] == '\n' {
			cursor++
			continue
		}
		buf[n] = input[cursor]
		n++
	}
	text := string(buf[:n])
	for _, cand := range operators {
		if strings.HasPrefix(text, cand) {
			if !strings.HasPrefix(input[index:], cand) {
				return "", "invalid-structure"
			}
			return cand, ""
		}
	}
	return "", ""
}

func scanBashDollarOrBacktick(input string, start, depth int, ctx *bashContext, commands *[]rawCommand, quoted, allowBracket bool, text *bashText) (int, string) {
	if depth >= shellMaxSubstitutionDepth {
		return 0, "command-substitution"
	}
	if input[start] == '`' {
		return scanBashBacktick(input, start, depth+1, ctx, commands, quoted, text)
	}
	if strings.HasPrefix(input[start:], "$((") {
		end, closed, opq := scanBashArithmetic(input, start+3, depth+1, ctx, commands, spanArithmetic)
		if opq != "" {
			return 0, opq
		}
		if closed {
			return end, ""
		}
	}
	if strings.HasPrefix(input[start:], "$(") {
		return scanBashNested(input, start+2, depth, ctx, commands, ")", text)
	}
	if m := reNoforkOpen.FindString(input[start:]); m != "" {
		return scanBashNested(input, start+len(m), depth, ctx, commands, "nofork", text)
	}
	if strings.HasPrefix(input[start:], "${") {
		param := &bashText{}
		end, opq := scanBashParameter(input, start+2, depth+1, ctx, commands, quoted, param)
		if opq != "" {
			return 0, opq
		}
		indirect := reIndirectBang.MatchString(input[start+2:]) ||
			(ctx.dialect != "bash" && start+2 < len(input) && input[start+2] == '(' && zshFlagsContainP(input, start))
		if indirect {
			ctx.variableSink = true
			if bashEvaluatesExpansion(param, "binding", ctx) {
				return 0, "dynamic-execution"
			}
		}
		if text != nil {
			text.literal += param.literal
			text.output += param.output
		}
		return end, ""
	}
	if !allowBracket && ctx.dialect == "posix" {
		return 0, "command-substitution"
	}
	expr := &bashText{}
	end, opq := scanBashSpan(input, start+2, depth+1, ctx, commands, spanBracketArith, true, expr)
	if opq != "" {
		return 0, opq
	}
	if bashEvaluatesExpansion(expr, "arithmetic", ctx) {
		return 0, "dynamic-execution"
	}
	return end, ""
}

func scanBashArithmetic(input string, start, depth int, ctx *bashContext, commands *[]rawCommand, sp bashSpan) (int, bool, string) {
	var arithCmds []rawCommand
	text := &bashText{}
	end, opq := scanBashSpan(input, start, depth, ctx, &arithCmds, sp, true, text)
	if opq != "" {
		return 0, false, "invalid-structure"
	}
	cl, opq2 := bashOperator(input, end, []string{"))"})
	if opq2 != "" {
		return 0, false, opq2
	}
	if cl == "" {
		return 0, false, ""
	}
	if bashEvaluatesExpansion(text, "arithmetic", ctx) {
		return 0, false, "dynamic-execution"
	}
	*commands = append(*commands, arithCmds...)
	return end + 1, true, ""
}

func scanBashBacktick(input string, start, depth int, ctx *bashContext, commands *[]rawCommand, quoted bool, text *bashText) (int, string) {
	var source strings.Builder
	for index := start + 1; index < len(input); index++ {
		ctx.remaining--
		if ctx.remaining < 0 {
			return 0, "invalid-structure"
		}
		if input[index] == '`' {
			inner := scanBash(source.String(), 0, depth, ctx, "", nil, text)
			if inner.opaque {
				return 0, "command-substitution"
			}
			*commands = append(*commands, inner.commands...)
			return index, ""
		}
		var next byte
		if index+1 < len(input) {
			next = input[index+1]
		}
		if input[index] == '\\' && (next == '$' || next == '`' || next == '\\' || next == '\n' || (quoted && next == '"')) {
			index++
			if next != '\n' {
				source.WriteByte(next)
			}
			continue
		}
		source.WriteByte(input[index])
	}
	return 0, "command-substitution"
}

func scanBashParameter(input string, start, depth int, ctx *bashContext, commands *[]rawCommand, quoted bool, text *bashText) (int, string) {
	nameStart := start + len(reParamPrefix.FindString(input[start:]))
	colon := -1
	if m := reParamName.FindString(input[nameStart:]); m != "" {
		colon = nameStart + len(m)
	}
	name := ""
	if colon > nameStart {
		name = strings.ReplaceAll(input[nameStart:colon], "\\\n", "")
	}
	if ctx.dialect != "bash" {
		if reParamNullCmd.MatchString(name) {
			return 0, "dynamic-execution"
		}
		if reParamZshSpecial.MatchString(name) && colon >= 0 && colon < len(input) && strings.IndexByte("[=:", input[colon]) >= 0 {
			return 0, "dynamic-execution"
		}
	}
	if name == "PS4" {
		ctx.evalSink = true
	}
	evaluation := ""
	wordOffset := 0
	literalOffset := 0
	for index := start; index < len(input); index++ {
		ctx.remaining--
		if ctx.remaining < 0 {
			return 0, "invalid-structure"
		}
		ch := input[index]
		if ch == '}' {
			if evaluation != "" {
				sub := &bashText{
					word:    text.word[wordOffset:],
					literal: text.literal[literalOffset:],
					output:  text.output,
				}
				if bashEvaluatesExpansion(sub, evaluation, ctx) {
					return 0, "dynamic-execution"
				}
			}
			return index, ""
		}
		if index == colon && evaluation == "" {
			var next byte
			if index+1 < len(input) {
				next = input[index+1]
			}
			if ch == ':' && next != '-' && next != '=' && next != '?' && next != '+' {
				evaluation = "arithmetic"
			}
			if ch == '=' || (ch == ':' && next == '=') {
				evaluation = "deferred"
			}
			if evaluation != "" {
				wordOffset = len(text.word)
				literalOffset = len(text.literal)
			}
		}
		if ch == '@' && reParamPrompt.MatchString(input[index:]) {
			return 0, "dynamic-execution"
		}
		if !quoted && ctx.dialect != "bash" && ch == '(' && index > start {
			return 0, "dynamic-execution"
		}
		if quoted && ch == '\'' && index > 0 && input[index-1] == '$' {
			val, _, opq := bashAnsiQuote(input, index, ctx.dialect, true)
			if opq != "" {
				return 0, opq
			}
			text.literal += val
		}
		subscript := index == colon && ch == '['
		var unit int
		var ok bool
		var opq string
		if subscript {
			unit, opq = scanBashSubscript(input, index+1, depth, ctx, commands, spanSubscript, &bashText{})
			ok = opq == ""
		} else if quoted && ch == '\'' {
			unit, opq = scanBashSpan(input, index+1, depth, ctx, commands, spanParameterQuote, false, text)
			ok = opq == ""
		} else if quoted && ch == '"' {
			unit, opq = scanBashSpan(input, index+1, depth, ctx, commands, spanDouble, false, text)
			ok = opq == ""
		} else {
			m := "word"
			if quoted {
				m = "quoted"
			}
			unit, ok, opq = scanBashUnit(input, index, depth, ctx, commands, m, false, text)
		}
		if opq != "" {
			return 0, opq
		}
		if quoted && ok && strings.HasPrefix(input[index:], "$(") && strings.Contains(input[index:unit+1], "}") {
			return 0, "command-substitution"
		}
		if subscript || (index == nameStart && strings.HasPrefix(input[index:], "${") && ok) {
			colon = skipLineCont(input, unit+1)
		}
		if ok {
			index = unit
		} else {
			bashAppend(text, string(ch))
		}
	}
	return 0, "command-substitution"
}

func scanBashConditional(input string, start, depth int, ctx *bashContext, commands *[]rawCommand) (int, string) {
	var words []bashText
	text := bashText{}
	wordStarted := false
	hasWord := false
	parenDepth := 0
	patternParenDepth := 0
	flushWord := func() {
		if !hasWord {
			return
		}
		words = append(words, text)
		text = bashText{}
		hasWord = false
	}
	for index := start; index < len(input); index++ {
		ctx.remaining--
		if ctx.remaining < 0 {
			return 0, "invalid-structure"
		}
		ch := input[index]
		if ch == '\\' && index+1 < len(input) && input[index+1] == '\n' {
			index++
			continue
		}
		if !wordStarted {
			flushWord()
		}
		if !wordStarted && ch == ']' {
			cl, opq := bashOperator(input, index, []string{"]]"})
			if opq != "" {
				return 0, opq
			}
			if cl != "" && matchBraceCloseAhead(input, index+2) {
				if parenDepth != 0 {
					return 0, "invalid-structure"
				}
				for at := range words {
					prevW := ""
					if at > 0 {
						prevW = words[at-1].word
					}
					nextW := ""
					if at+1 < len(words) {
						nextW = words[at+1].word
					}
					if prevW == "-v" && bashEvaluatesExpansion(&words[at], "binding", ctx) {
						return 0, "dynamic-execution"
					}
					if ((ctx.dialect != "bash" && prevW == "-t") || bashArithCmp[prevW] || bashArithCmp[nextW]) &&
						bashEvaluatesExpansion(&words[at], "arithmetic", ctx) {
						return 0, "dynamic-execution"
					}
				}
				return index + 1, ""
			}
		}
		if !wordStarted && ch == '#' {
			nl := strings.IndexByte(input[index:], '\n')
			if nl < 0 {
				return 0, "invalid-structure"
			}
			index += nl
			continue
		}
		if ch == ' ' || ch == '\t' || ch == '\n' {
			if patternParenDepth == 0 {
				wordStarted = false
			}
			continue
		}
		if ch == ';' {
			return 0, "invalid-structure"
		}
		if ch == '(' || ch == ')' {
			if ch == ')' && parenDepth == 0 {
				return 0, "invalid-structure"
			}
			lastW := ""
			if len(words) > 0 {
				lastW = words[len(words)-1].word
			}
			inPat := patternParenDepth > 0 || (ch == '(' && (lastW == "=" || lastW == "==" || lastW == "!=" || lastW == "=~"))
			if ch == '(' {
				parenDepth++
			} else {
				parenDepth--
			}
			if inPat {
				if ch == '(' {
					patternParenDepth++
				} else {
					patternParenDepth--
				}
				wordStarted = true
				hasWord = true
				bashAppend(&text, string(ch))
				continue
			}
			flushWord()
			words = append(words, bashText{word: string(ch)})
			wordStarted = false
			continue
		}
		unit, ok, opq := scanBashUnit(input, index, depth, ctx, commands, "word", true, &text)
		if opq != "" {
			return 0, opq
		}
		if ok {
			index = unit
		}
		if !ok && patternParenDepth == 0 && strings.IndexByte("&|<>", ch) >= 0 {
			flushWord()
			words = append(words, bashText{word: string(ch)})
			wordStarted = false
			continue
		}
		wordStarted = true
		hasWord = true
		if !ok {
			bashAppend(&text, string(ch))
		}
	}
	return 0, "invalid-structure"
}

func scanBashArrayOrPattern(input string, start, depth int, ctx *bashContext, commands *[]rawCommand, mode string) (int, string) {
	if depth > shellMaxSubstitutionDepth {
		return 0, "command-substitution"
	}
	var text *bashText
	if mode == "array" {
		text = &bashText{}
	}
	wordStarted := false
	for index := start + 1; index < len(input); index++ {
		ctx.remaining--
		if ctx.remaining < 0 {
			return 0, "invalid-structure"
		}
		ch := input[index]
		if ch == '\\' && index+1 < len(input) && input[index+1] == '\n' {
			index++
			continue
		}
		if text != nil && (ch == ')' || ch == ' ' || ch == '\t' || ch == '\n') {
			bashEvaluatesExpansion(text, "deferred", ctx)
			text.literal = ""
			text.output = ""
		}
		if ch == ')' {
			return index, ""
		}
		if mode == "array" && !wordStarted && ch == '#' {
			nl := strings.IndexByte(input[index:], '\n')
			if nl < 0 {
				return 0, "command-substitution"
			}
			index += nl
			continue
		}
		if ch == ' ' || ch == '\t' || (mode == "array" && ch == '\n') {
			wordStarted = false
			continue
		}
		if mode == "array" && wordStarted && ch == '(' && ctx.dialect == "zsh" {
			if m := reZshGlobQual.FindString(input[index:]); m != "" && matchBraceCloseAhead(input, index+len(m)) {
				if text != nil {
					text.literal += m
				}
				index += len(m) - 1
				continue
			}
		}
		if ch == '\n' || ch == ';' || ch == '&' || (mode == "array" && (ch == '|' || ch == '(')) {
			return 0, "command-substitution"
		}
		wordStarted = true
		var unit int
		var ok bool
		var opq string
		if mode == "array" && ch == '=' && index+1 < len(input) && input[index+1] == '(' {
			unit, opq = scanBashNested(input, index+2, depth, ctx, commands, ")", nil)
			ok = opq == ""
		} else if ch == '(' {
			unit, opq = scanBashArrayOrPattern(input, index, depth+1, ctx, commands, mode)
			ok = opq == ""
		} else if ch == '[' {
			unit, opq = scanBashSubscript(input, index+1, depth, ctx, commands, spanSubscript, &bashText{})
			ok = opq == ""
		} else {
			unit, ok, opq = scanBashUnit(input, index, depth, ctx, commands, "word", false, text)
		}
		if opq != "" {
			return 0, opq
		}
		if ok {
			index = unit
		} else if text != nil {
			text.literal += string(ch)
		}
	}
	return 0, "command-substitution"
}

func bashAnsiQuote(input string, start int, dialect string, allowUnicode bool) (string, int, string) {
	var val strings.Builder
	for index := start + 1; index < len(input); index++ {
		if input[index] == '\'' {
			return val.String(), index, ""
		}
		if input[index] != '\\' {
			val.WriteByte(input[index])
			continue
		}
		index++
		if index >= len(input) {
			break
		}
		esc := input[index]
		if mapped, ok := bashAnsiEscapes[esc]; ok {
			val.WriteString(mapped)
			continue
		}
		var digits string
		octal := false
		switch {
		case esc == 'x':
			digits = reHex2.FindString(input[index+1:])
		case allowUnicode && esc == 'u':
			digits = reHex4.FindString(input[index+1:])
		case allowUnicode && esc == 'U':
			digits = reHex8.FindString(input[index+1:])
		case esc >= '0' && esc <= '7':
			digits = reOct3.FindString(input[index:])
			octal = true
		}
		if digits != "" {
			base := 16
			if octal {
				base = 8
			}
			pt := parseIntBase(digits, base)
			if pt <= 0 || pt > 0x10ffff || (pt >= 0xd800 && pt <= 0xdfff) {
				return "", 0, "unsupported-escape"
			}
			val.WriteRune(rune(pt))
			if octal {
				index += len(digits) - 1
			} else {
				index += len(digits)
			}
			continue
		}
		if dialect == "posix" ||
			(dialect == "bash" && (esc == 'c' || (!allowUnicode && (esc == 'u' || esc == 'U')))) ||
			(dialect == "zsh" && strings.IndexByte("CMxuU", esc) >= 0) {
			return "", 0, "unsupported-escape"
		}
		if dialect == "bash" {
			val.WriteByte('\\')
		}
		val.WriteByte(esc)
	}
	return "", 0, "unterminated-quote"
}

type heredocDelimResult struct {
	hd  *bashHeredoc
	end int
}

func bashHeredocDelimiter(input string, start int, tabs bool, dialect string) (heredocDelimResult, bool) {
	delimiter := ""
	dashDelimiter := ""
	hasDash := false
	quoted := false
	var quote byte
	end := start
	started := false
	for index := start; index < len(input); index++ {
		ch := input[index]
		if !started && (ch == ' ' || ch == '\t') {
			continue
		}
		if !started && ch == '#' {
			return heredocDelimResult{}, false
		}
		if quote == 0 && strings.IndexByte(" \t\n;&|()<>", ch) >= 0 {
			if !started {
				return heredocDelimResult{}, false
			}
			return heredocDelimResult{
				hd:  &bashHeredoc{delimiter: delimiter, dashDelimiter: dashDelimiter, hasDashDelim: hasDash, quoted: quoted, tabs: tabs, commandIdx: -1},
				end: end,
			}, true
		}
		if quote == 0 && ch == '$' && strings.HasPrefix(input[index+1:], "\\\n") {
			return heredocDelimResult{}, false
		}
		if quote == 0 && strings.HasPrefix(input[index:], "$'") {
			val, qEnd, opq := bashAnsiQuote(input, index+1, dialect, false)
			firstQ := strings.IndexByte(input[index+2:], '\'')
			if firstQ >= 0 {
				firstQ += index + 2
			}
			if opq != "" || qEnd != firstQ {
				return heredocDelimResult{}, false
			}
			if !hasDash {
				dashDelimiter = delimiter
				hasDash = true
			}
			dashDelimiter += "$" + input[index+2:qEnd]
			delimiter += val
			quoted = true
			started = true
			index = qEnd
			end = index
			continue
		}
		if quote == 0 && strings.HasPrefix(input[index:], `$"`) {
			return heredocDelimResult{}, false
		}
		if quote != 0 && ch == quote {
			quote = 0
			end = index
			continue
		}
		if ch == '\\' && quote != '\'' {
			if index+1 >= len(input) {
				return heredocDelimResult{}, false
			}
			next := input[index+1]
			if next == '\n' {
				index++
				continue
			}
			if quote == 0 || next == '$' || next == '`' || next == '"' || next == '\\' {
				quoted = true
				started = true
				index++
				esc := input[index]
				if hasDash {
					dashDelimiter += string(esc)
				}
				delimiter += string(esc)
				end = index
				continue
			}
		}
		if quote == 0 && (ch == '\'' || ch == '"') {
			quote = ch
			quoted = true
			started = true
			end = index
			continue
		}
		if hasDash {
			dashDelimiter += string(ch)
		}
		delimiter += string(ch)
		started = true
		end = index
	}
	if started && quote == 0 {
		return heredocDelimResult{
			hd:  &bashHeredoc{delimiter: delimiter, dashDelimiter: dashDelimiter, hasDashDelim: hasDash, quoted: quoted, tabs: tabs, commandIdx: -1},
			end: end,
		}, true
	}
	return heredocDelimResult{}, false
}

type heredocBodyResult struct {
	source string
	end    int
}

func bashHeredocBody(input string, start int, hd *bashHeredoc) (heredocBodyResult, bool) {
	bodyStart := start
	lineStart := start
	line := ""
	backslashes := 0
	maxLen := len(hd.delimiter)
	if hd.hasDashDelim && len(hd.dashDelimiter) > maxLen {
		maxLen = len(hd.dashDelimiter)
	}
	for index := start; index <= len(input); index++ {
		if index < len(input) && input[index] != '\n' {
			continue
		}
		text := input[start:index]
		if hd.tabs && start == lineStart {
			text = strings.TrimLeft(text, "\t")
		}
		run := 0
		for run < len(text) && text[len(text)-1-run] == '\\' {
			run++
		}
		if run == len(text) {
			backslashes += run
		} else {
			backslashes = run
		}
		continued := !hd.quoted && backslashes%2 == 1 && index < len(input)
		if len(line) <= maxLen {
			if continued {
				line += text[:len(text)-1]
			} else {
				line += text
			}
		}
		if continued {
			backslashes--
			start = index + 1
			continue
		}
		if hd.hasDashDelim && line == hd.dashDelimiter {
			return heredocBodyResult{}, false
		}
		if line == hd.delimiter {
			if start > lineStart && index+1 <= len(input) && strings.Contains(input[index+1:], hd.delimiter) {
				return heredocBodyResult{}, false
			}
			return heredocBodyResult{source: input[bodyStart:lineStart], end: index}, true
		}
		line = ""
		backslashes = 0
		start = index + 1
		lineStart = start
	}
	return heredocBodyResult{}, false
}

// ---- Lookahead helpers replacing sticky JS regexes with lookaheads ----

func skipLineCont(input string, pos int) int {
	for pos+1 < len(input) && input[pos] == '\\' && input[pos+1] == '\n' {
		pos += 2
	}
	return pos
}

func matchIdentToken(input string, start int) string {
	if start >= len(input) {
		return ""
	}
	ch := input[start]
	if !((ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') || ch == '_') {
		return ""
	}
	i := start + 1
	for i < len(input) {
		c := input[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' {
			i++
		} else {
			break
		}
	}
	after := skipLineCont(input, i)
	if after >= len(input) || strings.IndexByte(" \t\n;|&()<>", input[after]) >= 0 {
		return input[start:i]
	}
	return ""
}

func matchBraceCloseAhead(input string, pos int) bool {
	p := skipLineCont(input, pos)
	return p >= len(input) || strings.IndexByte(" \t\n;&|()<>", input[p]) >= 0
}

func matchSpaceContAhead(input string, pos int) bool {
	p := skipLineCont(input, pos)
	return p < len(input) && (input[p] == ' ' || input[p] == '\t' || input[p] == '\n')
}

func matchNegationAhead(input string, pos int) bool {
	p := skipLineCont(input, pos)
	return p < len(input) && (input[p] == ' ' || input[p] == '\t' || input[p] == '\n' || input[p] == '(')
}

func skipBlanksOrCont(input string, pos int) int {
	for pos < len(input) {
		if input[pos] == ' ' || input[pos] == '\t' {
			pos++
		} else if pos+1 < len(input) && input[pos] == '\\' && input[pos+1] == '\n' {
			pos += 2
		} else {
			break
		}
	}
	return pos
}

func matchCompoundAhead(input string, pos int) bool {
	p := pos
	for p < len(input) && input[p] == '!' {
		p = skipBlanksOrCont(input, p+1)
	}
	if p >= len(input) {
		return false
	}
	if input[p] == '{' || input[p] == '(' {
		return true
	}
	if strings.HasPrefix(input[p:], "[[") && matchSpaceContAhead(input, p+2) {
		return true
	}
	for _, kw := range []string{"if", "while", "until", "for", "select", "case", "repeat"} {
		if strings.HasPrefix(input[p:], kw) {
			end := p + len(kw)
			if end >= len(input) || !isWordChar(input[end]) {
				return true
			}
		}
	}
	return false
}

func isWordChar(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '_'
}

func matchCoprocAhead(input string, start int) int {
	if !strings.HasPrefix(input[start:], "coproc") {
		return 0
	}
	p := skipBlanksOrCont(input, start+6)
	if p == start+6 {
		return 0
	}
	if strings.HasPrefix(input[p:], "--") {
		p2 := skipBlanksOrCont(input, p+2)
		if p2 > p+2 {
			p = p2
		}
	}
	if matchCompoundAhead(input, p) {
		return p - start
	}
	if p < len(input) && ((input[p] >= 'A' && input[p] <= 'Z') || (input[p] >= 'a' && input[p] <= 'z') || input[p] == '_') {
		q := p + 1
		for q < len(input) && isWordChar(input[q]) {
			q++
		}
		q2 := skipBlanksOrCont(input, q)
		if q2 > q && matchCompoundAhead(input, q2) {
			return q2 - start
		}
	}
	return 0
}

func matchTimeAhead(input string, start int) int {
	if !strings.HasPrefix(input[start:], "time") {
		return 0
	}
	p := skipBlanksOrCont(input, start+4)
	if p == start+4 {
		return 0
	}
	if strings.HasPrefix(input[p:], "-p") {
		p2 := skipBlanksOrCont(input, p+2)
		if p2 > p+2 {
			p = p2
		}
	}
	if strings.HasPrefix(input[p:], "--") {
		p2 := skipBlanksOrCont(input, p+2)
		if p2 > p+2 {
			p = p2
		}
	}
	if matchCompoundAhead(input, p) {
		return p - start
	}
	return 0
}

func matchFunctionBodyAhead(input string, pos int) bool {
	if pos >= len(input) {
		return false
	}
	if input[pos] == '{' || input[pos] == '(' {
		return true
	}
	if strings.HasPrefix(input[pos:], "[[") && matchSpaceContAhead(input, pos+2) {
		return true
	}
	for _, kw := range []string{"if", "while", "until", "for", "select", "case", "repeat"} {
		if strings.HasPrefix(input[pos:], kw) {
			after := skipLineCont(input, pos+len(kw))
			if after >= len(input) || strings.IndexByte(" \t\n(", input[after]) >= 0 {
				return true
			}
		}
	}
	return false
}

func matchDoAhead(input string, pos int) bool {
	p := pos
	for p < len(input) {
		ch := input[p]
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == ';' {
			p++
			continue
		}
		if ch == '\\' && p+1 < len(input) && input[p+1] == '\n' {
			p += 2
			continue
		}
		if ch == '#' {
			nl := strings.IndexByte(input[p:], '\n')
			if nl < 0 {
				return false
			}
			p += nl + 1
			continue
		}
		break
	}
	if strings.HasPrefix(input[p:], "do") {
		after := skipLineCont(input, p+2)
		if after >= len(input) || strings.IndexByte(" \t\n;{(", input[after]) >= 0 {
			return true
		}
	}
	if p < len(input) && input[p] == '{' && matchSpaceContAhead(input, p+1) {
		return true
	}
	return false
}
