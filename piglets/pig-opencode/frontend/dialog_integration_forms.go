package frontend

import (
	"fmt"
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
	switch strings.ToLower(strings.TrimSpace(f.Kind)) {
	case "boolean":
		return e.openSelectField(f, []string{"Yes", "No"}, true)
	case "select":
		return e.openSelectField(f, f.Options, false)
	case "string_choice":
		return e.openStringChoiceField(f)
	case "multiselect":
		return e.openMultiselectField(f)
	case "external_link":
		return e.openExternalLinkField(f)
	default: // "text", "number", "integer"
		return e.openTextField(f)
	}
}

// openSelectField implements `selectAnswer`: Yes/No ordering by default for booleans,
// option descriptions, and optional `Skip` item when !field.Required.
func (e *IntegrationFormEngine) openSelectField(f IntegrationFormField, choices []string, isBool bool) DialogActionResult {
	opts := make([]DialogSelectOption, 0, len(choices)+1)
	for _, ch := range choices {
		val := ch
		if isBool {
			if strings.EqualFold(ch, "Yes") {
				val = "true"
			} else {
				val = "false"
			}
		}
		vCopy := val
		opts = append(opts, DialogSelectOption{
			Value: vCopy,
			Title: ch,
			OnSelect: func(_ *dialogManager) DialogActionResult {
				e.Answers[f.Key] = vCopy
				return e.advance()
			},
		})
	}
	if !f.Required {
		opts = append(opts, DialogSelectOption{
			Value: "__skip__",
			Title: "Skip",
			OnSelect: func(_ *dialogManager) DialogActionResult {
				delete(e.Answers, f.Key)
				return e.advance()
			},
		})
	}
	title := f.Label
	if title == "" {
		title = e.Title
	}
	e.DM.ReplaceSelect(DialogSelectConfig{
		ID:      "dialog-integration-form-select:" + f.Key,
		Title:   title,
		Size:    DialogSizeMedium,
		Current: f.Default,
		Options: opts,
		OnCancel: func(_ *dialogManager) DialogActionResult {
			return e.cancel()
		},
	})
	return DialogActionResult{Handled: true}
}

// openStringChoiceField implements `StringChoiceField`: numbered choice list +
// `Type your own answer` inline prompt + optional `Skip` when !field.Required.
func (e *IntegrationFormEngine) openStringChoiceField(f IntegrationFormField) DialogActionResult {
	opts := make([]DialogSelectOption, 0, len(f.Options)+2)
	for i, ch := range f.Options {
		chCopy := ch
		opts = append(opts, DialogSelectOption{
			Value: chCopy,
			Title: fmt.Sprintf("%d. %s", i+1, chCopy),
			OnSelect: func(_ *dialogManager) DialogActionResult {
				e.Answers[f.Key] = chCopy
				return e.advance()
			},
		})
	}
	opts = append(opts, DialogSelectOption{
		Value: "__custom__",
		Title: "Type your own answer",
		OnSelect: func(_ *dialogManager) DialogActionResult {
			e.DM.Push(&DialogEntry{
				ID:   "dialog-integration-form-custom:" + f.Key,
				Kind: DialogKindPrompt,
				Size: DialogSizeMedium,
				Prompt: &DialogPromptState{
					Title:       f.Label,
					Placeholder: "Type your own answer",
					Value:       f.Default,
					Validate: func(v string) string {
						if f.Required && strings.TrimSpace(v) == "" {
							return "Value is required"
						}
						return ""
					},
					OnSubmit: func(v string, dm *dialogManager) DialogActionResult {
						dm.Pop()
						trimmed := strings.TrimSpace(v)
						if trimmed != "" {
							e.Answers[f.Key] = trimmed
						}
						return e.advance()
					},
					OnCancel: func(_ *dialogManager) DialogActionResult {
						// Escape returns from custom input back to the choice list.
						return DialogActionResult{Handled: true, Close: true}
					},
				},
			})
			return DialogActionResult{Handled: true}
		},
	})
	if !f.Required {
		opts = append(opts, DialogSelectOption{
			Value: "__skip__",
			Title: "Skip",
			OnSelect: func(_ *dialogManager) DialogActionResult {
				delete(e.Answers, f.Key)
				return e.advance()
			},
		})
	}
	e.DM.ReplaceSelect(DialogSelectConfig{
		ID:      "dialog-integration-form-string-choice:" + f.Key,
		Title:   f.Label,
		Size:    DialogSizeMedium,
		Options: opts,
		OnCancel: func(_ *dialogManager) DialogActionResult {
			return e.cancel()
		},
	})
	return DialogActionResult{Handled: true}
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

// openMultiselectField implements `multiselectAnswer`: [x]/[ ] toggle list, maxItems
// disabling, custom answer prompt, and Continue row gated on validation.
func (e *IntegrationFormEngine) openMultiselectField(f IntegrationFormField) DialogActionResult {
	selected := make(map[string]bool)
	var customItems []string
	var selState *DialogSelectState

	countSelected := func() int {
		n := 0
		for _, ok := range selected {
			if ok {
				n++
			}
		}
		return n
	}

	var rebuild func() []DialogSelectOption
	rebuild = func() []DialogSelectOption {
		allChoices := append([]string(nil), f.Options...)
		allChoices = append(allChoices, customItems...)
		nSel := countSelected()
		atMax := f.MaxItems > 0 && nSel >= f.MaxItems

		opts := make([]DialogSelectOption, 0, len(allChoices)+2)
		for _, ch := range allChoices {
			chCopy := ch
			checked := selected[chCopy]
			box := "[ ] "
			if checked {
				box = "[x] "
			}
			opts = append(opts, DialogSelectOption{
				Value:    chCopy,
				Title:    box + chCopy,
				Disabled: !checked && atMax,
				OnSelect: func(_ *dialogManager) DialogActionResult {
					if selected[chCopy] {
						delete(selected, chCopy)
					} else if f.MaxItems <= 0 || countSelected() < f.MaxItems {
						selected[chCopy] = true
					}
					if selState != nil {
						selState.SetOptions(rebuild())
					}
					return DialogActionResult{Handled: true}
				},
			})
		}
		opts = append(opts, DialogSelectOption{
			Value:    "__custom__",
			Title:    "Type your own answer",
			Disabled: atMax,
			OnSelect: func(_ *dialogManager) DialogActionResult {
				e.DM.Push(&DialogEntry{
					ID:   "dialog-integration-form-multi-custom:" + f.Key,
					Kind: DialogKindPrompt,
					Size: DialogSizeMedium,
					Prompt: &DialogPromptState{
						Title:       "Custom value",
						Placeholder: "Type your own answer",
						OnSubmit: func(v string, dm *dialogManager) DialogActionResult {
							trimmed := strings.TrimSpace(v)
							if trimmed != "" {
								customItems = append(customItems, trimmed)
								selected[trimmed] = true
							}
							dm.Pop()
							if selState != nil {
								selState.SetOptions(rebuild())
							}
							return DialogActionResult{Handled: true}
						},
					},
				})
				return DialogActionResult{Handled: true}
			},
		})
		valid := !f.Required || nSel > 0
		contDesc := ""
		if !valid {
			contDesc = "Select at least one option"
		}
		opts = append(opts, DialogSelectOption{
			Value:       "__continue__",
			Title:       "Continue",
			Description: contDesc,
			Disabled:    !valid,
			OnSelect: func(_ *dialogManager) DialogActionResult {
				if !valid {
					return DialogActionResult{Handled: true}
				}
				var chosen []string
				for _, ch := range allChoices {
					if selected[ch] {
						chosen = append(chosen, ch)
					}
				}
				e.Answers[f.Key] = strings.Join(chosen, ",")
				return e.advance()
			},
		})
		return opts
	}

	selState = e.DM.ReplaceSelect(DialogSelectConfig{
		ID:                "dialog-integration-form-multiselect:" + f.Key,
		Title:             f.Label,
		Size:              DialogSizeMedium,
		PreserveSelection: true,
		Options:           rebuild(),
		OnCancel: func(_ *dialogManager) DialogActionResult {
			return e.cancel()
		},
	})
	return DialogActionResult{Handled: true}
}

// openExternalLinkField implements `externalAnswer`: `Open link` / `Open link again` +
// `I finished` (disabled until the link has been opened at least once).
func (e *IntegrationFormEngine) openExternalLinkField(f IntegrationFormField) DialogActionResult {
	opened := false
	var selState *DialogSelectState
	var rebuild func() []DialogSelectOption
	rebuild = func() []DialogSelectOption {
		openLabel := "Open link"
		if opened {
			openLabel = "Open link again"
		}
		return []DialogSelectOption{
			{
				Value:       "__open__",
				Title:       openLabel,
				Description: f.Default,
				OnSelect: func(_ *dialogManager) DialogActionResult {
					opened = true
					if selState != nil {
						selState.SetOptions(rebuild())
					}
					return DialogActionResult{
						Handled: true,
						Toast: &ToastItem{
							Message: "Opened " + f.Default,
							Variant: ToastInfo,
						},
					}
				},
			},
			{
				Value:    "__done__",
				Title:    "I finished",
				Disabled: !opened,
				OnSelect: func(_ *dialogManager) DialogActionResult {
					if !opened {
						return DialogActionResult{Handled: true}
					}
					e.Answers[f.Key] = "opened"
					return e.advance()
				},
			},
		}
	}
	selState = e.DM.ReplaceSelect(DialogSelectConfig{
		ID:                "dialog-integration-form-external:" + f.Key,
		Title:             f.Label,
		Size:              DialogSizeMedium,
		PreserveSelection: true,
		Options:           rebuild(),
		OnCancel: func(_ *dialogManager) DialogActionResult {
			return e.cancel()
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
