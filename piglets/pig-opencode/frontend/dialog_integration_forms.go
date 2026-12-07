package frontend

import (
	"strconv"
	"strings"
)

// IntegrationFormEngine runs upstream DialogIntegration's sequential dynamic form
// (`formAnswer` + `active`, `selectAnswer`, `StringChoiceField`, `textAnswer`,
// `multiselectAnswer`, `externalAnswer`) and post-connect completion (`connected`).
//
// Each step pushes/replaces a dialog on `dm`, evaluates `when` (`eq`/`neq`) conditions
// against prior answers, auto-fills `hidden` fields, and aborts the whole flow if
// the user cancels any step.
type IntegrationFormEngine struct {
	DM         *dialogManager
	Title      string
	Fields     []IntegrationFormField
	Answers    map[string]string
	OnComplete func(answers map[string]string, dm *dialogManager) DialogActionResult
	OnCancel   func(dm *dialogManager) DialogActionResult

	visited map[string]bool
}

// Start begins executing the sequential form from the first active (non-hidden) field.
func (e *IntegrationFormEngine) Start() DialogActionResult {
	if e.Answers == nil {
		e.Answers = make(map[string]string)
	}
	if e.visited == nil {
		e.visited = make(map[string]bool)
	}
	return e.advance()
}

func (e *IntegrationFormEngine) advance() DialogActionResult {
	active := EvaluateIntegrationFormFields(e.Fields, e.Answers)
	for _, f := range active {
		if e.visited[f.Key] {
			continue
		}
		e.visited[f.Key] = true
		return e.openField(f)
	}
	if e.OnComplete != nil {
		return e.OnComplete(e.Answers, e.DM)
	}
	return DialogActionResult{Handled: true, Close: true}
}

func (e *IntegrationFormEngine) cancel() DialogActionResult {
	if e.OnCancel != nil {
		return e.OnCancel(e.DM)
	}
	return DialogActionResult{Handled: true, Close: true}
}

func (e *IntegrationFormEngine) openField(f IntegrationFormField) DialogActionResult {
	// Only text/number/integer fields are currently supplied by /connect methods;
	// server-driven select/string_choice/multiselect/external_link schemas are not yet available.
	return e.openTextField(f)
}

// openTextField implements `textAnswer` (text / number / integer) with default prefill,
// optional empty->unset, numeric coercion & validation.
func (e *IntegrationFormEngine) openTextField(f IntegrationFormField) DialogActionResult {
	kind := strings.ToLower(strings.TrimSpace(f.Kind))
	validate := func(v string) string {
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			if f.Required {
				return "Value is required"
			}
			return ""
		}
		if kind == "integer" {
			if _, err := strconv.Atoi(trimmed); err != nil {
				return "Must be an integer"
			}
		} else if kind == "number" {
			if _, err := strconv.ParseFloat(trimmed, 64); err != nil {
				return "Must be a number"
			}
		}
		return ""
	}
	e.DM.Replace(&DialogEntry{
		ID:   "dialog-integration-form-text:" + f.Key,
		Kind: DialogKindPrompt,
		Size: DialogSizeMedium,
		Prompt: &DialogPromptState{
			Title:       f.Label,
			Placeholder: f.Label,
			Value:       f.Default,
			Validate:    validate,
			OnSubmit: func(v string, _ *dialogManager) DialogActionResult {
				trimmed := strings.TrimSpace(v)
				if trimmed == "" && !f.Required {
					delete(e.Answers, f.Key)
				} else {
					e.Answers[f.Key] = trimmed
				}
				return e.advance()
			},
			OnCancel: func(_ *dialogManager) DialogActionResult {
				return e.cancel()
			},
		},
	})
	return DialogActionResult{Handled: true}
}

// CompleteIntegrationConnect implements upstream `connected` post-connect sync:
// shows `Connected <name>` success toast, clears dialog stack, and invokes optional callback.
func CompleteIntegrationConnect(
	dm *dialogManager,
	integrationID, integrationName string,
	onConnected func(integrationID string),
) DialogActionResult {
	name := integrationName
	if name == "" {
		name = humanizeProviderName(integrationID)
	}
	if onConnected != nil {
		onConnected(integrationID)
	}
	return DialogActionResult{
		Handled: true,
		Close:   true,
		Toast: &ToastItem{
			Title:   "Connected " + name,
			Message: "Integration ready",
			Variant: ToastSuccess,
		},
	}
}
