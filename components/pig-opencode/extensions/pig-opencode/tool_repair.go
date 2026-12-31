package pigopencode

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
)

const toolInputRepairMaxDepth = 6

// ToolNameAliases maps tool names models carry over from other harnesses to
// OpenCode's canonical tool names (matching upstream opencode.tool.input.repair).
var ToolNameAliases = map[string]string{
	"bash": "shell",
	"Bash": "shell",
}

// ResolveToolAlias returns the canonical OpenCode tool name and whether it was aliased.
func ResolveToolAlias(name string) (string, bool) {
	if target, ok := ToolNameAliases[name]; ok {
		return target, true
	}
	return name, false
}

// FormatToolRepairNotice produces the `<tool-repair>` notice prepended when a
// model invoked an aliased tool name or called a Code Mode tool at top level.
func FormatToolRepairNotice(called, target, expression string, inCodeMode, aliased bool) string {
	var line string
	switch {
	case !inCodeMode:
		line = `There is no "` + called + `" tool, so this ran as "` + target + `". Call "` + target + `" next time.`
	case aliased:
		line = `There is no "` + called + `" tool, so this ran inside execute as ` + expression + `(input). Call it there next time.`
	default:
		line = called + ` is a Code Mode tool, so this ran inside execute as ` + expression + `(input). Call it there next time.`
	}
	return "<tool-repair>\n" + line + "\n</tool-repair>"
}

// RenameShellCwd renames `cwd` to `workdir` for the `shell` tool unless `workdir`
// is already set, matching upstream tool-input-repair.ts (#68184).
func RenameShellCwd(value any) any {
	obj, ok := value.(map[string]any)
	if !ok || obj == nil {
		return value
	}
	cwdVal, hasCwd := obj["cwd"]
	if !hasCwd {
		return value
	}
	if _, hasWorkdir := obj["workdir"]; hasWorkdir {
		return value
	}
	out := make(map[string]any, len(obj))
	for k, v := range obj {
		if k == "cwd" {
			continue
		}
		out[k] = v
	}
	out["workdir"] = cwdVal
	return out
}

// RepairToolInputForTool applies tool-specific pre-repair (e.g. shell `cwd` -> `workdir`)
// followed by RepairToolInput.
func RepairToolInputForTool(toolName string, value any, schema map[string]any) any {
	if toolName == "shell" {
		value = RenameShellCwd(value)
	}
	return RepairToolInput(value, schema)
}

// RepairToolInput repairs common LLM JSON-schema input mistakes matching
// upstream packages/core/src/plugin/tool-input-repair.ts:
//   - Stringified root/nested objects and arrays
//   - Closed objects (additionalProperties: false) stripping unknown keys
//   - Optional null or `{}` placeholders removed on plain single-type properties
//   - Numeric / integer / boolean string coercion
//   - Nullable/anyOf/oneOf single-branch unwrapping
//   - Positional tuple & compatible-item-to-array wrapping
//   - Local `$ref` resolution (`#/$defs/...` and `#/definitions/...`)
func RepairToolInput(value any, schema map[string]any) any {
	if schema == nil {
		return value
	}
	return repairValue(value, schema, schema, 0)
}

func repairValue(value any, schema, root map[string]any, depth int) any {
	if depth > toolInputRepairMaxDepth || schema == nil {
		return value
	}
	if ref, ok := schema["$ref"].(string); ok && ref != "" {
		if target := resolveLocalRef(ref, root); target != nil {
			return repairValue(value, target, root, depth+1)
		}
		return value
	}

	if types, ok := schema["type"].([]any); ok {
		if value == nil && sliceContainsString(types, "null") {
			return value
		}
		if sliceContainsString(types, jsonTypeOf(value)) {
			return value
		}
		var nonNull []string
		for _, t := range types {
			if s, ok := t.(string); ok && s != "null" {
				nonNull = append(nonNull, s)
			}
		}
		if len(nonNull) == 1 {
			next := cloneMapShallow(schema)
			next["type"] = nonNull[0]
			return repairValue(value, next, root, depth+1)
		}
		return value
	}

	typeStr, hasType := schema["type"].(string)
	if !hasType {
		_, hasAny := schema["anyOf"].([]any)
		_, hasOne := schema["oneOf"].([]any)
		if hasAny && hasOne {
			return value
		}
		var branches []any
		if b, ok := schema["anyOf"].([]any); ok {
			branches = b
		} else if b, ok := schema["oneOf"].([]any); ok {
			branches = b
		}
		if len(branches) == 0 || value == nil {
			return value
		}
		valType := jsonTypeOf(value)
		var candidates []map[string]any
		for _, b := range branches {
			bm, ok := b.(map[string]any)
			if !ok {
				return value
			}
			bt, _ := bm["type"].(string)
			if bt == valType {
				return value
			}
			if bt != "null" {
				candidates = append(candidates, bm)
			}
		}
		if len(candidates) == 1 {
			return repairValue(value, candidates[0], root, depth+1)
		}
		return value
	}

	switch typeStr {
	case "number", "integer":
		s, ok := value.(string)
		if !ok || strings.TrimSpace(s) == "" {
			return value
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return value
		}
		if typeStr == "integer" && math.Trunc(f) != f {
			return value
		}
		return f
	case "boolean":
		if s, ok := value.(string); ok {
			if s == "true" {
				return true
			}
			if s == "false" {
				return false
			}
		}
		return value
	case "object":
		return repairObject(value, schema, root, depth)
	case "array":
		return repairArray(value, schema, root, depth)
	default:
		return value
	}
}

func repairObject(value any, schema, root map[string]any, depth int) any {
	parsed := value
	if s, ok := value.(string); ok {
		var dec any
		if err := json.Unmarshal([]byte(s), &dec); err == nil {
			parsed = dec
		}
	}
	obj, ok := parsed.(map[string]any)
	if !ok || obj == nil {
		return value
	}

	props, _ := schema["properties"].(map[string]any)
	reqSet := make(map[string]bool)
	missingRequired := false
	if reqs, ok := schema["required"].([]any); ok {
		for _, r := range reqs {
			if rs, ok := r.(string); ok {
				reqSet[rs] = true
				if _, exists := obj[rs]; !exists {
					missingRequired = true
				}
			}
		}
	}
	_, patterned := schema["patternProperties"].(map[string]any)
	_, hasAll := schema["allOf"].([]any)
	_, hasAny := schema["anyOf"].([]any)
	_, hasOne := schema["oneOf"].([]any)
	composed := hasAll || hasAny || hasOne
	addlBool, addlIsBool := schema["additionalProperties"].(bool)
	addlSchema, _ := schema["additionalProperties"].(map[string]any)

	out := make(map[string]any, len(obj))
	for k, v := range obj {
		out[k] = v
	}

	for key, current := range obj {
		propRaw, declared := props[key]
		var prop map[string]any
		if declared {
			prop, _ = propRaw.(map[string]any)
		} else if !patterned {
			prop = addlSchema
		}

		if !declared && addlIsBool && !addlBool && !patterned && !composed && !missingRequired {
			delete(out, key)
			continue
		}
		if prop == nil {
			continue
		}

		propType, hasPropType := prop["type"].(string)
		plain := hasPropType && propType != "null" && !composed && !hasAnyKeyword(prop, "anyOf", "oneOf", "allOf", "enum", "const", "$ref", "nullable")
		isEmptyObjPlaceholder := false
		if cm, ok := current.(map[string]any); ok && len(cm) == 0 && propType != "object" {
			isEmptyObjPlaceholder = true
		}
		if declared && !reqSet[key] && plain && (current == nil || isEmptyObjPlaceholder) {
			delete(out, key)
			continue
		}

		out[key] = repairValue(current, prop, root, depth+1)
	}
	return out
}

func repairArray(value any, schema, root map[string]any, depth int) any {
	parsed := value
	if s, ok := value.(string); ok {
		var dec any
		if err := json.Unmarshal([]byte(s), &dec); err == nil {
			parsed = dec
		}
	}

	var tuple []any
	if pi, ok := schema["prefixItems"].([]any); ok {
		tuple = pi
	} else if it, ok := schema["items"].([]any); ok {
		tuple = it
	}

	if arr, ok := parsed.([]any); ok {
		out := make([]any, len(arr))
		for i, item := range arr {
			var member map[string]any
			if tuple != nil {
				if i < len(tuple) {
					member, _ = tuple[i].(map[string]any)
				} else if _, hasPrefix := schema["prefixItems"].([]any); hasPrefix {
					member, _ = schema["items"].(map[string]any)
				} else {
					member, _ = schema["additionalItems"].(map[string]any)
				}
			} else {
				member, _ = schema["items"].(map[string]any)
			}
			if member != nil {
				out[i] = repairValue(item, member, root, depth+1)
			} else {
				out[i] = item
			}
		}
		return out
	}

	if tuple != nil {
		return value
	}
	itemSchema, ok := schema["items"].(map[string]any)
	if !ok {
		return value
	}
	repaired := repairValue(value, itemSchema, root, depth+1)
	itemType, _ := itemSchema["type"].(string)
	if isCompatibleWithType(repaired, itemType) {
		return []any{repaired}
	}
	return value
}

func resolveLocalRef(ref string, root map[string]any) map[string]any {
	var defs map[string]any
	var key string
	switch {
	case strings.HasPrefix(ref, "#/$defs/"):
		defs, _ = root["$defs"].(map[string]any)
		key = strings.TrimPrefix(ref, "#/$defs/")
	case strings.HasPrefix(ref, "#/definitions/"):
		defs, _ = root["definitions"].(map[string]any)
		key = strings.TrimPrefix(ref, "#/definitions/")
	default:
		return nil
	}
	if defs == nil || strings.Contains(key, "/") {
		return nil
	}
	key = strings.ReplaceAll(strings.ReplaceAll(key, "~1", "/"), "~0", "~")
	target, _ := defs[key].(map[string]any)
	return target
}

func jsonTypeOf(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case float64, int, int64:
		return "number"
	case string:
		return "string"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	default:
		return ""
	}
}

func isCompatibleWithType(v any, t string) bool {
	switch t {
	case "object":
		_, ok := v.(map[string]any)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "integer":
		if f, ok := v.(float64); ok {
			return !math.IsNaN(f) && !math.IsInf(f, 0) && math.Trunc(f) == f
		}
		_, ok := v.(int)
		return ok
	case "number":
		if f, ok := v.(float64); ok {
			return !math.IsNaN(f) && !math.IsInf(f, 0)
		}
		_, ok := v.(int)
		return ok
	case "string":
		_, ok := v.(string)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	default:
		return false
	}
}

func sliceContainsString(s []any, target string) bool {
	for _, item := range s {
		if str, ok := item.(string); ok && str == target {
			return true
		}
	}
	return false
}

func hasAnyKeyword(m map[string]any, keys ...string) bool {
	for _, k := range keys {
		if _, ok := m[k]; ok {
			return true
		}
	}
	return false
}

func cloneMapShallow(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// ForkNoticeText is the exact upstream `<fork-notice>` synthetic prompt
// (packages/core/src/plugin/fork-notice.ts).
const ForkNoticeText = `<fork-notice>
This conversation is a fork of another conversation, copied up to the previous message. The original conversation keeps going on its own and may be active right now, as may other forks of it.
- Work started before the fork belongs to the original: background subagents, background shells, schedules, and follow-ups promised there. Their results and notifications go to the original, never here, and you can't continue those subagents. Don't wait for them, redo them, or report their results as yours; if it matters, check what already happened (files, git, PRs, CI).
- Files, repositories, branches and external services are shared with the original. Before changing something the original was working on (its uncommitted changes, branches, worktrees, PRs, deploys, messages), check its current state, and put work that diverges from it on a new branch or worktree.
- Otherwise work normally: new tasks need no extra checks, branches or questions.
- If it's unclear whether this fork or the original should do something, ask.
</fork-notice>`
