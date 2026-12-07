package pigopencode

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Faithful port of OpenCode v2.4.3 packages/core/src/shell/scan.ts:1838-2585 (PowerShell scanner).

var (
	rePSInvalidUnicode = regexp.MustCompile("[\x00\u0085\u2013-\u2015\u2018-\u201e\ufeff]")
	rePSParamColon     = regexp.MustCompile(`^-[\p{L}\p{Nl}_?][\p{L}\p{Nl}\d_?-]*:$`)
	rePSMergeRedirect  = regexp.MustCompile(`^\d>&`)
	rePSForeach        = regexp.MustCompile(`(?is)^foreach\s*\(`)
	rePSParam          = regexp.MustCompile(`(?is)^param\s*\(`)
	rePSAtOpener       = regexp.MustCompile(`^[({'"\p{L}\p{Nl}\d_?]`)
	rePSIndexableVar   = regexp.MustCompile(`^(?::[\p{L}\p{Nl}\d_?]+|[\p{L}\p{Nl}\d_][\p{L}\p{Nl}\d_?]*)`)
	rePSHereHeader     = regexp.MustCompile(`^@['"][^\S\r\n]*(?:\r\n|\r|\n)`)
	rePSUnicodeEscape  = regexp.MustCompile(`(?i)^u\{([0-9a-f]{1,6})\}`)
	rePSRedirectValid  = regexp.MustCompile(`^(?:(?:[1-6]|\*)?>>?|[2-6*]>&1)$`)
	rePSWordBracket    = regexp.MustCompile("^[\x5fp{L}\\p{Nl}_][\\p{L}\\p{Nl}\\d_.#+`\\\\]*$")
	rePSIdentWord      = regexp.MustCompile(`^[\p{L}\p{Nl}\d_]`)
	rePSVarChar        = regexp.MustCompile(`^[\p{L}\p{Nl}\d_:?]`)
	rePSMemberChar     = regexp.MustCompile(`^[\p{L}\p{Nl}\d_]`)
	rePSNonSpace       = regexp.MustCompile(`\S`)
	rePSNumberExpr     = regexp.MustCompile(`(?i)^!*[+-]?(?:0[xX][\da-fA-F]+|0[bB][01]+|(?:\d+(?:\.\d*)?|\.\d+)(?:[eE][+-]?\d+)?)(?:[dDlLnN]|[uU][sSyYlL]?|[sSyY])?(?:[kKmMgGtTpP][bB])?`)
	rePSOpWord         = regexp.MustCompile(`(?i)^-(?:not|bnot|join|[ic]?split)`)
	rePSVarExpr        = regexp.MustCompile(`^!*(?:\+\+|--|[+-])?\$`)
	rePSVarNameTail    = regexp.MustCompile(`^(?::[\p{L}\p{Nl}\d_?]+|[\p{L}\p{Nl}\d_][\p{L}\p{Nl}\d_?]*(?::[\p{L}\p{Nl}\d_?]+)?)`)
)

func init() {
	// Fix rePSWordBracket cleanly (avoid literal \x5f typo).
	rePSWordBracket = regexp.MustCompile("^([\\p{L}\\p{Nl}_][\\p{L}\\p{Nl}\\d_.#+`\\\\]*)$")
}

var psEscapes = map[byte]string{
	'0': "\x00",
	'a': "\x07",
	'b': "\b",
	'e': "\x1b",
	'f': "\f",
	'n': "\n",
	'r': "\r",
	't': "\t",
	'v': "\v",
}

func scanPowerShell(input string) rawScanResult {
	if len(input) > shellMaxInputLength {
		return opaqueRes("invalid-structure")
	}
	if rePSInvalidUnicode.MatchString(input) {
		return opaqueRes("invalid-structure")
	}
	budget := shellMaxInputLength * shellMaxSubstitutionDepth
	res := scanPowerShellList(input, 0, 0, &budget, 0, "", nil)
	if res.opaque {
		return res
	}
	return rawScanResult{commands: res.commands}
}

func scanPowerShellList(input string, start, depth int, budget *int, closeChar byte, hash string, skipped map[int]bool) rawScanResult {
	if depth >= shellMaxSubstitutionDepth || *budget < 0 {
		return opaqueRes("invalid-structure")
	}
	var commands []rawCommand
	var nestedCommands []rawCommand
	var words []string
	var rawWords []string
	var wordEnds []int

	initialExpression := hash == "true" || hash == "clause"
	initialClause := ""
	if hash == "clause" || hash == "switch" {
		initialClause = "member"
	}

	segment := start
	word := ""
	started := false
	wordStart := start
	var quote byte
	standalone := false
	expression := initialExpression
	clause := initialClause
	after := ""
	indexable := "" // "", "variable", "closed", "member"
	memberChainStart := -1
	hasMemberAccess := false
	hasFileRedirect := false
	stopParsing := false
	commandEnd := start
	statementHead := true
	invalid := false
	redirectTarget := false
	dangling := false
	invocation := false

	previousWord := func() string {
		if started {
			return word
		}
		if len(words) > 0 {
			return words[len(words)-1]
		}
		return ""
	}
	afterMemberOperator := func() bool {
		pw := previousWord()
		return indexable == "member" && len(pw) > 0 && (pw[len(pw)-1] == '.' || pw[len(pw)-1] == ':')
	}
	resetMember := func() {
		indexable = ""
		memberChainStart = -1
		hasMemberAccess = false
	}

	finishWord := func(end int) {
		if !started {
			return
		}
		lastRaw := ""
		if len(rawWords) > 0 {
			lastRaw = rawWords[len(rawWords)-1]
		}
		if word == "--%" && len(words) > 0 && !expression && clause == "" && !redirectTarget &&
			wordStart < len(input) && input[wordStart] != '\'' && input[wordStart] != '"' &&
			!strings.HasSuffix(lastRaw, ",") && !rePSParamColon.MatchString(lastRaw) {
			stopParsing = true
		}
		if !redirectTarget {
			if len(words) == 0 && !invocation {
				segment = wordStart
			}
			words = append(words, word)
			rawWords = append(rawWords, input[wordStart:end])
			wordEnds = append(wordEnds, end)
			dangling = false
		}
		commandEnd = end
		redirectTarget = false
		word = ""
		started = false
	}

	finishCommand := func(end int, required bool) {
		finishWord(end)
		if len(words) > 0 && ((!expression && clause == "") || hasFileRedirect) {
			we := make([]int, len(wordEnds))
			for i, v := range wordEnds {
				we[i] = v - segment
			}
			commands = append(commands, rawCommand{
				resource:          strings.TrimRightFunc(input[segment:commandEnd], unicode.IsSpace),
				words:             append([]string(nil), words...),
				rawWords:          append([]string(nil), rawWords...),
				wordEnds:          we,
				statementHead:     statementHead && !invocation && !expression && clause == "",
				redirectWordCount: -1,
				redirectPrefixEnd: -1,
			})
		} else if (!expression && clause == "" && invocation) ||
			(required && len(words) == 0 && len(nestedCommands) == 0) ||
			(clause != "" && clause != "member") {
			invalid = true
		}
		if redirectTarget {
			invalid = true
		}
		if len(nestedCommands) > 0 {
			commands = append(commands, nestedCommands...)
			nestedCommands = nestedCommands[:0]
		}
		words = words[:0]
		rawWords = rawWords[:0]
		wordEnds = wordEnds[:0]
		redirectTarget = false
		hasFileRedirect = false
		invocation = false
		expression = initialExpression
		clause = initialClause
		after = ""
		resetMember()
		stopParsing = false
	}

	index := start
	for ; index < len(input); index++ {
		*budget--
		if *budget < 0 {
			return opaqueRes("invalid-structure")
		}
		if skipped[index] {
			continue
		}
		ch := input[index]
		inExpression := expression && !redirectTarget
		atBoundary := !started || (!inExpression && strings.HasSuffix(word, ","))
		if !started {
			wordStart = index
		}
		if stopParsing {
			stop := powerShellStopParsing(input, index, skipped)
			slice := input[index:stop]
			text := strings.TrimSpace(slice)
			if text != "" {
				loc := rePSNonSpace.FindStringIndex(slice)
				if loc != nil {
					wordStart = index + loc[0]
				}
				word = text
				started = true
				finishWord(wordStart + len(text))
			}
			stopParsing = false
			index = stop - 1
			continue
		}

		if quote != 0 {
			nextQuote := index + 1
			for skipped[nextQuote] {
				nextQuote++
			}
			if ch == quote && nextQuote < len(input) && input[nextQuote] == quote {
				word += string(quote)
				index = nextQuote
			} else if ch == quote {
				quote = 0
				if standalone {
					finishWord(index + 1)
					indexable = "closed"
				}
			} else if quote == '"' && ch == '`' {
				val, end, ok := powerShellEscape(input, index, false, skipped)
				if !ok {
					return opaqueRes("unterminated-escape")
				}
				word += val
				index = end
			} else if quote == '"' && ch == '$' && index+1 < len(input) && input[index+1] == '{' {
				end, ok := powerShellBracedVariable(input, index, skipped)
				if !ok {
					return opaqueRes("invalid-structure")
				}
				word += input[index : end+1]
				index = end
			} else if quote == '"' && ch == '$' && index+1 < len(input) && input[index+1] == '(' {
				subSkip, rawEnd, ok := powerShellSubExpression(input, index+2, false, budget, skipped)
				if !ok {
					return opaqueRes("invalid-structure")
				}
				subRes := scanPowerShellList(input, index+2, depth+1, budget, ')', "", subSkip)
				if subRes.opaque {
					return subRes
				}
				nestedCommands = append(nestedCommands, subRes.commands...)
				end := subRes.end
				if rawEnd >= 0 && rawEnd > end {
					end = rawEnd
				}
				word += input[index : end+1]
				index = end
			} else {
				word += string(ch)
			}
			continue
		}

		if ch == '\'' || ch == '"' {
			if !started && len(words) == 0 && !invocation {
				expression = true
			}
			quote = ch
			dynMember := afterMemberOperator()
			standalone = atBoundary || (expression && !redirectTarget) || dynMember
			if dynMember {
				hasMemberAccess = true
			} else if standalone {
				memberChainStart = index
				hasMemberAccess = false
			} else {
				resetMember()
			}
			started = true
			continue
		}

		if ch == '`' {
			val, end, ok := powerShellEscape(input, index, atBoundary || inExpression, skipped)
			if !ok {
				return opaqueRes("unterminated-escape")
			}
			rawSpace := index+1 < len(input) && isSpaceByte(input[index+1])
			if (inExpression || atBoundary) && started && rawSpace {
				finishWord(index)
			} else if !atBoundary || !rawSpace {
				started = true
				if !(indexable == "member" && rePSIdentWord.MatchString(val)) {
					resetMember()
				}
				word += val
			}
			index = end
			continue
		}

		if !started && len(words) > 0 && !expression && clause == "" && !redirectTarget && matchPSStopParsing(input, index) {
			word = "--%"
			started = true
			finishWord(index + 3)
			index += 2
			continue
		}

		if ch == '<' && index+1 < len(input) && input[index+1] == '#' && (atBoundary || inExpression || indexable == "member") {
			memOp := afterMemberOperator()
			if started {
				finishWord(index)
			}
			rel := strings.Index(input[index+2:], "#>")
			if rel < 0 {
				return opaqueRes("invalid-structure")
			}
			if !memOp {
				resetMember()
			}
			index = index + 2 + rel + 1
			continue
		}

		if ch == '#' && (atBoundary || indexable == "member" || (inExpression && !(closeChar == ']' && rePSWordBracket.MatchString(word)))) {
			prev := previousWord()
			memOp := afterMemberOperator()
			if (clause != "" && clause != "member") || strings.HasSuffix(prev, ",") || memOp {
				finishWord(index)
			} else if len(words) > 0 || started || invocation {
				finishCommand(index, false)
			}
			statementHead = !dangling
			nl := strings.IndexAny(input[index:], "\n\r")
			if nl < 0 {
				index = len(input)
				break
			}
			nlPos := index + nl
			if input[nlPos] == '\r' && nlPos+1 < len(input) && input[nlPos+1] == '\n' {
				index = nlPos + 1
			} else {
				index = nlPos
			}
			continue
		}

		if inExpression && started && (ch == '>' || (ch == '*' && index+1 < len(input) && input[index+1] == '>')) {
			finishWord(index)
		}

		if !started && (ch == '>' || ch == '*' || (ch >= '0' && ch <= '9' && (len(words) > 0 || rePSMergeRedirect.MatchString(input[index:])))) {
			redir, valid, found := powerShellRedirect(input, index)
			if found {
				if !valid {
					return opaqueRes("invalid-redirect")
				}
				if redirectTarget || len(words) == 0 || (clause != "" && clause != "member") {
					return opaqueRes("invalid-redirect")
				}
				redirectTarget = !strings.Contains(redir, "&")
				if redirectTarget {
					hasFileRedirect = true
				}
				resetMember()
				index += len(redir) - 1
				commandEnd = index + 1
				continue
			}
		}

		if !started && len(words) == 0 && !invocation && !expression && clause == "" && ch == ':' {
			if n := matchPSLabel(input, index); n > 0 {
				index += n - 1
				continue
			}
		}

		if !started && !invocation && clause == "" && ((len(words) == 0 && !expression) || (len(words) > 0 && allStartWithBracket(words))) && ((ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z')) {
			kw := strings.ToLower(matchPSKeyword(input, index))
			if kw != "" {
				matched := false
				if len(words) > 0 {
					matched = (kw == "param" && rePSParam.MatchString(input[index:])) || kw == "class" || kw == "enum"
				} else {
					matched = (kw == "param" && rePSParam.MatchString(input[index:])) ||
						(kw == "foreach" && rePSForeach.MatchString(input[index:])) ||
						(kw == "until" && after == "do") ||
						((kw == "else" || kw == "elseif") && after == "if") ||
						((kw == "catch" || kw == "finally") && after == "try") ||
						isPSControlKeyword(kw)
				}
				if matched {
					expression = kw == "class" || kw == "enum" || kw == "break" || kw == "continue"
					switch {
					case kw == "using" || kw == "break" || kw == "continue":
						clause = "member"
					case kw == "param" || kw == "until" || (kw == "while" && after == "do"):
						clause = "paren"
					case kw == "do":
						clause = "do"
					case kw == "if" || kw == "elseif":
						clause = "if"
					case kw == "try" || kw == "catch":
						clause = "try"
					case kw == "switch":
						clause = "switch"
					case kw == "class" || kw == "enum":
						clause = "clause"
					default:
						clause = "block"
					}
					after = ""
					index += len(kw) - 1
					continue
				}
				if len(words) == 0 && (kw == "return" || kw == "throw" || kw == "exit") {
					after = ""
					index += len(kw) - 1
					continue
				}
			}
		}

		assign := inExpression && clause == "" && (ch == '=' || (strings.IndexByte("-+*/%", ch) >= 0 && index+1 < len(input) && input[index+1] == '='))
		if assign || (inExpression && closeChar == ')' && !started && matchPSInKeyword(input, index)) {
			if assign {
				finishWord(index)
			}
			words = words[:0]
			rawWords = rawWords[:0]
			wordEnds = wordEnds[:0]
			expression = false
			hasFileRedirect = false
			resetMember()
			if !assign || ch != '=' {
				index++
			}
			continue
		}

		if atBoundary && ch == '@' && (index+1 >= len(input) || !rePSAtOpener.MatchString(input[index+1:])) {
			return opaqueRes("invalid-structure")
		}
		if atBoundary && ch == '@' && index+1 < len(input) && (input[index+1] == '\'' || input[index+1] == '"') {
			if started {
				finishWord(index)
			}
			wordStart = index
			lit := powerShellHereString(input, index, depth, budget, skipped)
			if lit.opaque {
				return lit
			}
			if len(words) == 0 && !invocation {
				expression = true
			}
			nestedCommands = append(nestedCommands, lit.commands...)
			word = lit.reason // carries source string
			started = true
			index = lit.end
			finishWord(index + 1)
			memberChainStart = wordStart
			hasMemberAccess = false
			indexable = "closed"
			continue
		}

		if ch == '$' && index+1 < len(input) && input[index+1] == '{' {
			end, ok := powerShellBracedVariable(input, index, skipped)
			if !ok {
				return opaqueRes("invalid-structure")
			}
			if !started && len(words) == 0 && !invocation && hash != "switch" {
				expression = true
			}
			dynMember := afterMemberOperator()
			if dynMember {
				indexable = "closed"
				hasMemberAccess = true
			} else if atBoundary {
				memberChainStart = index
				hasMemberAccess = false
				indexable = "closed"
			} else {
				resetMember()
			}
			word += input[index : end+1]
			started = true
			index = end
			if expression && !redirectTarget && (index+1 >= len(input) || input[index+1] != '[') {
				finishWord(index + 1)
			}
			continue
		}

		opener := -1
		if (ch == '$' || (atBoundary && ch == '@')) && index+1 < len(input) && input[index+1] == '(' {
			opener = index + 1
		} else if atBoundary && ch == '@' && index+1 < len(input) && input[index+1] == '{' {
			opener = index + 1
		} else if ch == '(' || ch == '{' || (ch == '[' && (inExpression || indexable != "" || (!started && !invocation && (len(words) == 0 || clause == "block" || clause == "try")))) {
			opener = index
		}

		if opener >= 0 {
			tokenIndex := index
			openChar := input[opener]
			dynMemberOpener := afterMemberOperator()
			priorIndexable := indexable != ""
			isMethodCall := ch == '(' && opener == tokenIndex && memberChainStart >= 0 &&
				((indexable == "member" && started && len(word) > 0 && word[len(word)-1] != '.' && word[len(word)-1] != ':') ||
					(indexable == "closed" && !started && hasMemberAccess))
			standaloneBlock := atBoundary || inExpression || ch == '(' || openChar == '{'
			var blockClose byte = '}'
			if openChar == '(' {
				blockClose = ')'
			} else if openChar == '[' {
				blockClose = ']'
			}
			blockHash := ""
			switch {
			case openChar == '[':
				blockHash = "true"
			case ch == '@' && openChar == '{':
				blockHash = "true"
			case clause == "switch" && openChar == '{':
				blockHash = "switch"
			case clause == "clause" && openChar == '{':
				blockHash = "clause"
			case closeChar == ']' && ch == '(' && started:
				blockHash = "clause"
			}
			if started && (ch == '{' || ch == '(' || (ch == '@' && atBoundary)) {
				finishWord(index)
				if stopParsing {
					index--
					continue
				}
				wordStart = index
			}
			if !started && len(words) == 0 && !invocation {
				expression = true
			}
			sub := scanPowerShellList(input, opener+1, depth+1, budget, blockClose, blockHash, skipped)
			if sub.opaque {
				return sub
			}
			nestedCommands = append(nestedCommands, sub.commands...)
			started = true
			word += input[index : sub.end+1]
			index = sub.end
			if isMethodCall && memberChainStart >= 0 {
				finishWord(index + 1)
				callRes := input[memberChainStart : sub.end+1]
				head := input[memberChainStart:opener]
				args := input[opener : sub.end+1]
				nestedCommands = append(nestedCommands, rawCommand{
					resource:          callRes,
					words:             []string{head, args},
					rawWords:          []string{head, args},
					wordEnds:          []int{len(head), len(callRes)},
					redirectWordCount: -1,
					redirectPrefixEnd: -1,
				})
				indexable = "closed"
				hasMemberAccess = false
			} else if openChar == '[' {
				indexable = "closed"
				if !priorIndexable {
					memberChainStart = tokenIndex
				}
				if index+1 >= len(input) || input[index+1] != '[' {
					finishWord(index + 1)
				}
			} else if standaloneBlock {
				finishWord(index + 1)
				indexable = "closed"
				if !dynMemberOpener {
					memberChainStart = tokenIndex
				}
				hasMemberAccess = dynMemberOpener
			}
			if (clause == "paren" && ch == '(') || (clause != "" && clause != "paren" && ch == '{') {
				completed := ""
				if clause == "do" || clause == "if" || clause == "try" {
					completed = clause
				}
				clause = "member"
				finishCommand(index+1, false)
				after = completed
			}
			continue
		}

		if closeChar != 0 && ch == closeChar {
			break
		}
		if ch == '}' || ch == ')' || (ch == ']' && inExpression) {
			return opaqueRes("invalid-structure")
		}
		if !started && len(words) == 0 && ((ch == '&' && (index+1 >= len(input) || input[index+1] != '&')) ||
			(ch == '.' && (index+1 >= len(input) || strings.IndexByte(" \t\r\n\f\v\"'$(),;{|}&", input[index+1]) >= 0))) {
			if invocation {
				return opaqueRes("invalid-structure")
			}
			segment = index
			invocation = true
			after = ""
			continue
		}

		r, rSize := runeAt(input, index)
		if unicode.IsSpace(r) && ch != '\n' && ch != '\r' {
			memOp := afterMemberOperator()
			finishWord(index)
			if !memOp {
				resetMember()
			}
			index += rSize - 1
			continue
		}

		var next byte
		if index+1 < len(input) {
			next = input[index+1]
		}
		sep := ""
		if ch == '\r' && next == '\n' {
			sep = "\r\n"
		} else if (ch == '&' && next == '&') || (ch == '|' && next == '|') {
			sep = input[index : index+2]
		} else if ch == ';' || ch == '|' || ch == '&' || ch == '\n' || ch == '\r' {
			sep = string(ch)
		}
		if sep != "" {
			if closeChar == ']' && (sep == ";" || sep == "|" || sep == "||" || sep == "&&" || sep == "&") {
				return opaqueRes("invalid-structure")
			}
			if sep == "\n" || sep == "\r" || sep == "\r\n" {
				prev := previousWord()
				memOp := afterMemberOperator()
				if (clause != "" && clause != "member") || strings.HasSuffix(prev, ",") || memOp {
					finishWord(index)
					index += len(sep) - 1
					if !memOp {
						resetMember()
					}
					continue
				}
				if !started && len(words) == 0 && !invocation {
					index += len(sep) - 1
					resetMember()
					continue
				}
			}
			req := dangling || (sep != ";" && sep != "\n" && sep != "\r" && sep != "\r\n")
			finishCommand(index, req)
			dangling = sep != ";" && sep != "&" && sep != "\n" && sep != "\r" && sep != "\r\n"
			statementHead = !dangling
			index += len(sep) - 1
			continue
		}

		if !started && len(words) == 0 && !invocation && hash != "switch" && matchPSExpression(input, index) {
			expression = true
		}

		if (atBoundary || afterMemberOperator()) && ch == '$' {
			if index+1 < len(input) && rePSIndexableVar.MatchString(input[index+1:]) {
				if afterMemberOperator() {
					hasMemberAccess = true
				} else {
					memberChainStart = index
					hasMemberAccess = false
				}
				indexable = "variable"
			} else {
				resetMember()
			}
		} else if indexable == "closed" {
			nxt := byte(0)
			if index+1 < len(input) {
				nxt = input[index+1]
			}
			nxt2 := byte(0)
			if index+2 < len(input) {
				nxt2 = input[index+2]
			}
			if (ch == '.' && nxt != '.' && (!isSpaceByte(nxt) || inExpression)) ||
				(!started && ch == ':' && nxt == ':') ||
				(!started && ch == '?' && nxt == '.' && nxt2 != '.' && (!isSpaceByte(nxt2) || inExpression)) {
				indexable = "member"
				hasMemberAccess = true
			} else if !started && ch == '?' && nxt == '[' {
				indexable = "closed"
			} else {
				resetMember()
			}
		} else if indexable == "variable" {
			nxt := byte(0)
			if index+1 < len(input) {
				nxt = input[index+1]
			}
			if (ch == '.' && nxt != '.' && (!isSpaceByte(nxt) || inExpression)) || (ch == ':' && nxt == ':') {
				indexable = "member"
				hasMemberAccess = true
			} else if (ch == '.' && nxt == '.') || !rePSVarChar.MatchString(input[index:index+rSize]) {
				resetMember()
			}
		} else if indexable == "member" {
			nxt := byte(0)
			if index+1 < len(input) {
				nxt = input[index+1]
			}
			nxt2 := byte(0)
			if index+2 < len(input) {
				nxt2 = input[index+2]
			}
			prevC := byte(0)
			if index > 0 {
				prevC = input[index-1]
			}
			if ch == '.' && nxt == '.' {
				resetMember()
			} else if (ch == '.' && (!isSpaceByte(nxt) || inExpression)) ||
				(ch == ':' && (nxt == ':' || prevC == ':')) ||
				(ch == '?' && nxt == '.' && nxt2 != '.') ||
				rePSMemberChar.MatchString(input[index:index+rSize]) {
				indexable = "member"
			} else {
				resetMember()
			}
		}

		after = ""
		started = true
		dangling = false
		word += input[index : index+rSize]
		index += rSize - 1
	}

	if closeChar != 0 && (index >= len(input) || input[index] != closeChar) {
		return opaqueRes("invalid-structure")
	}
	if quote != 0 {
		return opaqueRes("unterminated-quote")
	}
	finishCommand(index, false)
	if redirectTarget || invalid || dangling {
		return opaqueRes("invalid-structure")
	}
	for _, c := range commands {
		if len(c.words) == 0 || c.words[0] == "" {
			return opaqueRes("dynamic-command-name")
		}
	}
	return rawScanResult{commands: commands, end: index}
}

func allStartWithBracket(words []string) bool {
	for _, w := range words {
		if !strings.HasPrefix(w, "[") {
			return false
		}
	}
	return true
}

func isPSControlKeyword(kw string) bool {
	switch kw {
	case "if", "for", "while", "do", "switch", "function", "filter", "workflow",
		"parallel", "sequence", "configuration", "try", "begin", "process", "end",
		"clean", "trap", "class", "enum", "data", "dynamicparam", "using", "break", "continue":
		return true
	}
	return false
}

func matchPSStopParsing(input string, index int) bool {
	if !strings.HasPrefix(input[index:], "--%") {
		return false
	}
	after := index + 3
	return after >= len(input) || strings.IndexByte(" \t\r\n\f\v;|&(){}", input[after]) >= 0
}

func matchPSKeyword(input string, index int) string {
	i := index
	for i < len(input) && ((input[i] >= 'A' && input[i] <= 'Z') || (input[i] >= 'a' && input[i] <= 'z')) {
		i++
	}
	if i == index {
		return ""
	}
	if i >= len(input) || strings.IndexByte(" \t\r\n\f\v&(),;{|}[]", input[i]) >= 0 && input[i] != '[' && input[i] != ']' {
		return input[index:i]
	}
	return ""
}

func matchPSInKeyword(input string, index int) bool {
	if index+2 > len(input) || !strings.EqualFold(input[index:index+2], "in") {
		return false
	}
	after := index + 2
	return after >= len(input) || strings.IndexByte(" \t\r\n\f\v&(),;{|}", input[after]) >= 0
}

func matchPSLabel(input string, index int) int {
	if index+1 >= len(input) || input[index] != ':' {
		return 0
	}
	c := input[index+1]
	if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '_') {
		return 0
	}
	i := index + 2
	for i < len(input) && isWordChar(input[i]) {
		i++
	}
	j := i
	for j < len(input) && isSpaceByte(input[j]) {
		j++
	}
	for _, kw := range []string{"while", "for", "foreach", "do", "switch"} {
		if j+len(kw) <= len(input) && strings.EqualFold(input[j:j+len(kw)], kw) {
			after := j + len(kw)
			if after >= len(input) || strings.IndexByte(" \t\r\n\f\v&(),;{|}", input[after]) >= 0 {
				return i - index
			}
		}
	}
	return 0
}

// matchPSExpression implements POWERSHELL_EXPRESSION_RE without PCRE lookaheads.
func matchPSExpression(input string, index int) bool {
	s := input[index:]
	if len(s) == 0 {
		return false
	}
	// Branch 1: !*(++|--|[+-])?$(...)
	if m := rePSVarExpr.FindString(s); m != "" {
		rest := s[len(m):]
		if len(rest) > 0 {
			if rest[0] == '{' {
				return true
			}
			if (rest[0] == '?' || rest[0] == '$' || rest[0] == '^') && (len(rest) == 1 || strings.IndexByte(" \t\r\n\f\v;|&(){},#>", rest[1]) >= 0) {
				return true
			}
			if rePSVarNameTail.MatchString(rest) {
				return true
			}
		}
	}
	// Branch 2: ! not followed by letter/Nl/_/./digit
	if s[0] == '!' {
		if len(s) == 1 {
			return true
		}
		r, _ := utf8.DecodeRuneInString(s[1:])
		if !(unicode.IsLetter(r) || unicode.Is(unicode.Nl, r) || r == '_' || r == '.' || (r >= '0' && r <= '9')) {
			return true
		}
	}
	// Branch 3: + not followed by =/letter/Nl/_/./digit
	if s[0] == '+' {
		if len(s) == 1 {
			return true
		}
		r, _ := utf8.DecodeRuneInString(s[1:])
		if !(r == '=' || unicode.IsLetter(r) || unicode.Is(unicode.Nl, r) || r == '_' || r == '.' || (r >= '0' && r <= '9')) {
			return true
		}
	}
	// Branch 4: -- not followed by =
	if strings.HasPrefix(s, "--") && (len(s) == 2 || s[2] != '=') {
		return true
	}
	// Branch 5: - not followed by =/letter/Nl/_/./?
	if s[0] == '-' {
		if len(s) == 1 {
			return true
		}
		r, _ := utf8.DecodeRuneInString(s[1:])
		if !(r == '=' || unicode.IsLetter(r) || unicode.Is(unicode.Nl, r) || r == '_' || r == '.' || r == '?') {
			return true
		}
	}
	// Branch 6: , not followed only by whitespace to end
	if s[0] == ',' && strings.TrimSpace(s[1:]) != "" {
		return true
	}
	// Branch 7: numeric literal
	if m := rePSNumberExpr.FindString(s); m != "" {
		// Reject range operator `1..2` (digit followed by `..`)
		if !strings.Contains(m, "..") && !(strings.HasSuffix(m, ".") && len(s) > len(m) && s[len(m)] == '.') {
			after := len(m)
			if after >= len(s) || strings.IndexByte(" \t\r\n\f\v!#%&()*+,-/.;<=>]|{}", s[after]) >= 0 {
				return true
			}
		}
	}
	// Branch 8: -(not|bnot|join|[ic]?split) not followed by letter/Nl
	if m := rePSOpWord.FindString(s); m != "" {
		if len(s) == len(m) {
			return true
		}
		r, _ := utf8.DecodeRuneInString(s[len(m):])
		if !(unicode.IsLetter(r) || unicode.Is(unicode.Nl, r)) {
			return true
		}
	}
	return false
}

func powerShellEscape(input string, start int, lineContinuation bool, skipped map[int]bool) (string, int, bool) {
	next := start + 1
	for skipped[next] {
		next++
	}
	if next >= len(input) {
		return "", 0, false
	}
	ch := input[next]
	if ch == '\r' || ch == '\n' {
		if lineContinuation && ch == '\r' && next+1 < len(input) && input[next+1] == '\n' {
			return "\r\n", next + 1, true
		}
		return string(ch), next, true
	}
	if ch == 'u' && next+1 < len(input) && input[next+1] == '{' {
		sub := rePSUnicodeEscape.FindStringSubmatch(input[next:])
		if len(sub) < 2 {
			return "", 0, false
		}
		cp := parseIntBase(sub[1], 16)
		if cp < 0 || cp > 0x10ffff {
			return "", 0, false
		}
		return string(rune(cp)), next + len(sub[0]) - 1, true
	}
	if mapped, ok := psEscapes[ch]; ok {
		return mapped, next, true
	}
	return string(ch), next, true
}

func powerShellBracedVariable(input string, start int, skipped map[int]bool) (int, bool) {
	for index := start + 2; index < len(input); index++ {
		if skipped[index] {
			continue
		}
		if input[index] == '`' {
			_, end, ok := powerShellEscape(input, index, false, skipped)
			if !ok {
				return 0, false
			}
			index = end
			continue
		}
		if input[index] == '}' {
			if index > start+2 {
				return index, true
			}
			return 0, false
		}
	}
	return 0, false
}

func powerShellSubExpression(input string, start int, hereString bool, budget *int, skipped map[int]bool) (map[int]bool, int, bool) {
	nextSkipped := make(map[int]bool, len(skipped))
	for k, v := range skipped {
		if v {
			nextSkipped[k] = true
		}
	}
	depth := 1
	rawEnd := -1
	for index := start; index < len(input); index++ {
		*budget--
		if *budget < 0 {
			return nil, -1, false
		}
		if nextSkipped[index] {
			continue
		}
		ch := input[index]
		if ch == '(' {
			depth++
		} else if ch == ')' {
			depth--
			if depth == 0 && rawEnd < 0 {
				rawEnd = index
			}
		} else if !hereString && (ch == '"' || ch == '`') {
			next := index + 1
			for nextSkipped[next] {
				next++
			}
			if next < len(input) && input[next] == '"' {
				nextSkipped[index] = true
				index = next
			}
		}
	}
	return nextSkipped, rawEnd, true
}

func powerShellStopParsing(input string, start int, skipped map[int]bool) int {
	quoted := false
	for index := start; index < len(input); index++ {
		if skipped[index] {
			continue
		}
		ch := input[index]
		if ch == '"' {
			quoted = !quoted
		}
		if ch == '\r' || ch == '\n' || (!quoted && (ch == '|' || (ch == '&' && index+1 < len(input) && input[index+1] == '&'))) {
			return index
		}
	}
	return len(input)
}

func powerShellHereString(input string, start, depth int, budget *int, skipped map[int]bool) rawScanResult {
	header := rePSHereHeader.FindString(input[start:])
	if header == "" {
		return opaqueRes("unterminated-quote")
	}
	quote := input[start+1]
	body := start + len(header)
	var commands []rawCommand
	lineStart := true
	for index := body; index < len(input); index++ {
		*budget--
		if *budget < 0 {
			return opaqueRes("invalid-structure")
		}
		if skipped[index] {
			continue
		}
		if lineStart && input[index] == quote && index+1 < len(input) && input[index+1] == '@' {
			end := index
			if index > body && index >= 2 && input[index-1] == '\n' && input[index-2] == '\r' {
				end = index - 2
			} else if index > body {
				end = index - 1
			}
			return rawScanResult{
				commands: commands,
				reason:   input[body:end], // source string
				end:      index + 1,
			}
		}
		if quote == '"' {
			if input[index] == '`' {
				_, end, ok := powerShellEscape(input, index, false, skipped)
				if !ok {
					return opaqueRes("unterminated-escape")
				}
				index = end
				lineStart = false
				continue
			}
			if input[index] == '$' && index+1 < len(input) && input[index+1] == '{' {
				end, ok := powerShellBracedVariable(input, index, skipped)
				if !ok {
					return opaqueRes("invalid-structure")
				}
				index = end
				lineStart = false
				continue
			}
			if input[index] == '$' && index+1 < len(input) && input[index+1] == '(' {
				subSkip, rawEnd, ok := powerShellSubExpression(input, index+2, true, budget, skipped)
				if !ok {
					return opaqueRes("invalid-structure")
				}
				subRes := scanPowerShellList(input, index+2, depth+1, budget, ')', "", subSkip)
				if subRes.opaque {
					return subRes
				}
				commands = append(commands, subRes.commands...)
				end := subRes.end
				if rawEnd >= 0 && rawEnd > end {
					end = rawEnd
				}
				index = end
				lineStart = false
				continue
			}
		}
		lineStart = input[index] == '\r' || input[index] == '\n'
	}
	return opaqueRes("unterminated-quote")
}

func powerShellRedirect(input string, index int) (string, bool, bool) {
	cursor := index
	if cursor < len(input) && input[cursor] == '*' {
		cursor++
	} else {
		for cursor < len(input) && input[cursor] >= '0' && input[cursor] <= '9' {
			cursor++
		}
	}
	if cursor >= len(input) || input[cursor] != '>' {
		return "", false, false
	}
	cursor++
	if cursor < len(input) && input[cursor] == '>' {
		cursor++
	}
	if cursor < len(input) && input[cursor] == '&' {
		cursor++
		for cursor < len(input) && input[cursor] >= '0' && input[cursor] <= '9' {
			cursor++
		}
	}
	redir := input[index:cursor]
	return redir, rePSRedirectValid.MatchString(redir), true
}
