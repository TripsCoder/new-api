package modelconfig

import (
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
)

// UnifiedModel resolves the saved interface configuration by model, not by the
// optional references in one request. Modes remain an editing/history format.
// Conflicting saved rules are reported rather than picking a map iteration's
// price, default, mapping or constraint.
func UnifiedModel(document Document, model, operation string) (Mode, string, bool, error) {
	document = NormalizeFenglangResolutions(document)
	keys := make([]string, 0, len(document.Bindings[model]))
	for key := range document.Bindings[model] {
		if strings.HasSuffix(key, "image") == (operation == "image_generate" || operation == "image_edit") {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	result := Mode{Enabled: true, Input: map[string]any{}, Parameters: map[string]Parameter{}, Mapping: map[string]string{}}
	selected := ""
	for _, key := range keys {
		binding := document.Bindings[model][key]
		value, exists := document.Groups[binding.GroupID].Modes[key]
		if !exists || !value.Enabled || binding.Enabled != nil && !*binding.Enabled {
			continue
		}
		if binding.Protocol != nil {
			value.Protocol = binding.Protocol
		}
		if value.Protocol == nil || !strings.HasPrefix(value.Protocol.TemplateModel, "interface:") {
			return Mode{}, "", false, nil
		}
		if binding.Capabilities != nil {
			value.Capabilities = binding.Capabilities
		}
		if binding.Billing != nil {
			value.Billing = binding.Billing
		}
		if binding.Cost != nil {
			value.Cost = *binding.Cost
		}
		if selected == "" {
			result.Protocol, result.Cost = value.Protocol, value.Cost
			selected = key
		}
		if !reflect.DeepEqual(result.Protocol, value.Protocol) {
			return Mode{}, "", true, errors.New("model has conflicting configured interfaces")
		}
		if value.Billing != nil && value.Billing.Confirmed {
			if result.Billing != nil && (result.Billing.Currency != value.Billing.Currency || strings.TrimSpace(result.Billing.Expression) != strings.TrimSpace(value.Billing.Expression)) {
				return Mode{}, "", true, errors.New("model has different saved prices; confirm one model price before calling")
			}
			result.Billing = value.Billing
		}
		for field, parameter := range mergeParameters(value.Parameters, binding.Parameters) {
			if old, ok := result.Parameters[field]; ok && !reflect.DeepEqual(old, parameter) {
				return Mode{}, "", true, fmt.Errorf("model has conflicting saved parameter %s", field)
			}
			result.Parameters[field] = parameter
		}
		for field, value := range merge(value.Input, binding.Input) {
			if old, ok := result.Input[field]; ok && !reflect.DeepEqual(old, value) {
				return Mode{}, "", true, fmt.Errorf("model has conflicting saved default %s", field)
			}
			result.Input[field] = value
		}
		mapping := map[string]string{}
		for from, to := range value.Mapping {
			mapping[from] = to
		}
		for from, to := range binding.Mapping {
			mapping[from] = to
		}
		for from, to := range mapping {
			if old, ok := result.Mapping[from]; ok && old != to {
				return Mode{}, "", true, fmt.Errorf("model has conflicting saved mapping %s", from)
			}
			result.Mapping[from] = to
		}
		result.StrictMapping = result.StrictMapping || value.StrictMapping
		if c := value.Capabilities; c != nil {
			if result.Capabilities == nil {
				result.Capabilities = &InputCapabilities{}
			}
			result.Capabilities.Images = result.Capabilities.Images || c.Images
			result.Capabilities.Videos = result.Capabilities.Videos || c.Videos
			result.Capabilities.Audios = result.Capabilities.Audios || c.Audios
			result.Capabilities.FirstFrame = result.Capabilities.FirstFrame || c.FirstFrame
			result.Capabilities.LastFrame = result.Capabilities.LastFrame || c.LastFrame
		}
	}
	return result, selected, selected != "", nil
}

func ResolveUnified(document Document, model, operation string, request map[string]any, form bool) (map[string]any, Mode, string, bool, error) {
	definition, mode, unified, err := UnifiedModel(document, model, operation)
	if err != nil || !unified {
		return nil, definition, mode, unified, err
	}
	// Reuse the existing explicit default, policy, type and schema validator.
	scoped := Document{Format: Format, RejectUnknownFields: document.RejectUnknownFields, Provider: document.Provider, Revision: document.Revision,
		Groups:   map[string]Group{"unified": {Modes: map[string]Mode{mode: definition}}},
		Bindings: map[string]map[string]Binding{model: {mode: {GroupID: "unified"}}}}
	input, resolved, err := Resolve(scoped, model, mode, request, form)
	return input, resolved, mode, true, err
}

// InputContract is a projection of the configured request, never a full
// configuration or a price quote. No default values or credentials are exposed.
type InputContract struct {
	Interface     string                `json:"interface"`
	Fields        map[string]InputField `json:"fields"`
	UnknownFields string                `json:"unknownFields"`
	References    *InputCapabilities    `json:"references,omitempty"`
}

type InputField struct {
	Type     string   `json:"type,omitempty"`
	Required bool     `json:"required"`
	Policy   string   `json:"policy"`
	Choices  []any    `json:"choices,omitempty"`
	Minimum  *float64 `json:"minimum,omitempty"`
	Maximum  *float64 `json:"maximum,omitempty"`
	Aliases  []string `json:"aliases,omitempty"`
}

// InputContracts reports the same model-level union used by ResolveUnified.
// A partial legacy overlay is not a complete declaration of plugin support.
func (d Document) InputContracts(model string) (map[string]InputContract, error) {
	contracts := map[string]InputContract{}
	for _, op := range []string{"video_generate", "image_generate"} {
		def, _, ok, err := UnifiedModel(d, model, op)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		c := InputContract{Interface: def.Protocol.TemplateModel, Fields: map[string]InputField{}, UnknownFields: "filter", References: def.Capabilities}
		if d.RejectUnknownFields {
			c.UnknownFields = "reject"
		}
		for key, p := range def.Parameters {
			if key == "model" || p.Definition["serverGenerated"] == true {
				continue
			}
			if UnrestrictedValueLimits(p) {
				p = withoutValueLimits(p)
			}
			field := InputField{Type: p.Type, Policy: "accept", Required: p.Required != nil && *p.Required, Choices: p.Enum, Minimum: p.Minimum, Maximum: p.Maximum}
			_, hasDefault := getPath(def.Input, key)
			if hasDefault || len(p.Default) > 0 {
				field.Required = false
			}
			if p.InputPolicy == InputPolicyUpstreamDefault {
				field = InputField{Policy: "upstream_default"}
			} else {
				field.Aliases = parameterAliases(key, p)
			}
			c.Fields[key] = field
		}
		def.applyCapabilityPolicy(def.Mapping)
		for key, target := range def.Mapping {
			switch target {
			case "@ignore", "@reject":
				c.Fields[key] = InputField{Policy: strings.TrimPrefix(target, "@")}
			default:
				if _, exists := c.Fields[key]; !exists {
					c.Fields[key] = InputField{Policy: "mapped"}
				}
			}
		}
		if extra, exists := d.ExtraFields[model]; exists && extra.TemplateModel == c.Interface {
			if err := d.checkFields(model, extra, true); err != nil {
				return nil, err
			}
			for key, kind := range extra.Fields {
				c.Fields[key] = InputField{Type: kind, Policy: "extension"}
			}
		}
		family := strings.TrimSuffix(op, "_generate")
		contracts[family] = c
	}
	if len(contracts) == 0 {
		return nil, errors.New("no unified interface configured for this model")
	}
	return contracts, nil
}
