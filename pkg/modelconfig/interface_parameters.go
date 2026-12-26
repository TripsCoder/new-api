package modelconfig

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

const fenglangOfficialPath = "/api/v3/contents/generations/tasks"

// NormalizeFenglangOfficialResolutions canonicalizes documented resolution
// spelling when an existing configuration is switched to the official API.
// Per-binding overrides keep shared configurations on other APIs unchanged.
func NormalizeFenglangOfficialResolutions(document Document) Document {
	if document.Provider != "fenglang_video" {
		return document
	}
	raw, err := ProviderCatalog(document.Provider)
	if err != nil {
		return document
	}
	interfaces, _ := raw.(map[string]any)["interfaces"].(map[string]any)
	document.Bindings = maps.Clone(document.Bindings)
	for model, bindings := range document.Bindings {
		bindings = maps.Clone(bindings)
		document.Bindings[model] = bindings
		for key, binding := range bindings {
			mode := document.Groups[binding.GroupID].Modes[key]
			protocol := binding.Protocol
			if protocol == nil {
				protocol = mode.Protocol
			}
			if protocol == nil {
				continue
			}
			entry, _ := interfaces[protocol.TemplateModel].(map[string]any)
			if entry["path"] != fenglangOfficialPath {
				continue
			}
			rules, _ := entry["modelRules"].(map[string]any)
			rule, _ := rules[model].(map[string]any)
			parameters, _ := rule["parameters"].(map[string]any)
			resolution, _ := parameters["resolution"].(map[string]any)
			allowed, _ := resolution["enum"].([]any)
			if len(allowed) == 0 {
				continue
			}
			canonical := func(value any) any {
				s, ok := value.(string)
				if !ok {
					return value
				}
				for _, option := range allowed {
					if text, ok := option.(string); ok && strings.EqualFold(s, text) {
						return text
					}
				}
				return value
			}
			parameter, exists := mergeParameters(mode.Parameters, binding.Parameters)["resolution"]
			if exists {
				original := parameter
				parameter.Enum = slices.Clone(parameter.Enum)
				for i, value := range parameter.Enum {
					parameter.Enum[i] = canonical(value)
				}
				parameter.Definition = maps.Clone(parameter.Definition)
				if values, ok := parameter.Definition["enum"].([]any); ok {
					values = slices.Clone(values)
					for i, value := range values {
						values[i] = canonical(value)
					}
					parameter.Definition["enum"] = values
				}
				if value, ok := parameter.Definition["default"]; ok {
					parameter.Definition["default"] = canonical(value)
				}
				var value any
				if len(parameter.Default) > 0 && common.Unmarshal(parameter.Default, &value) == nil && !reflect.DeepEqual(value, canonical(value)) {
					if encoded, err := common.Marshal(canonical(value)); err == nil {
						parameter.Default = encoded
					}
				}
				if !reflect.DeepEqual(original, parameter) {
					binding.Parameters = maps.Clone(binding.Parameters)
					if binding.Parameters == nil {
						binding.Parameters = map[string]Parameter{}
					}
					binding.Parameters["resolution"] = parameter
				}
			}
			input, ok := merge(mode.Input, binding.Input)["resolution"]
			if ok && !reflect.DeepEqual(input, canonical(input)) {
				binding.Input = maps.Clone(binding.Input)
				if binding.Input == nil {
					binding.Input = map[string]any{}
				}
				binding.Input["resolution"] = canonical(input)
			}
			bindings[key] = binding
		}
	}
	return document
}

// Only the new interface flow canonicalizes its documented aliases before the
// existing send/reject/ignore policy, so an alias cannot bypass that policy.
func normalizeInterfaceAliases(input map[string]any, parameters map[string]Parameter) (map[string]any, error) {
	result := cloneMap(input)
	if images, exists := parameters["images"]; exists {
		metadata, _ := images.Definition["x-channel-parameter"].(map[string]any)
		encoding, _ := metadata["frameEncoding"].(map[string]any)
		first, firstOK := result["start_image_url"]
		last, lastOK := result["end_image_url"]
		if len(encoding) > 0 && (firstOK || lastOK) {
			if _, ok := result["images"]; ok {
				return nil, fmt.Errorf("frame controls conflict with reference images")
			}
			if !firstOK && encoding["requiresFirstForLast"] == true {
				return nil, fmt.Errorf("a documented last frame requires a first frame")
			}
			role, _ := encoding["roleField"].(string)
			refs := []any{}
			if firstOK {
				refs = append(refs, map[string]any{"url": first, role: encoding["firstRole"]})
			}
			if lastOK {
				refs = append(refs, map[string]any{"url": last, role: encoding["lastRole"]})
			}
			result["images"] = refs
			delete(result, "start_image_url")
			delete(result, "end_image_url")
		}
	}
	if _, flag := parameters["first_last_frame"]; flag {
		first, firstOK := result["start_image_url"]
		last, lastOK := result["end_image_url"]
		if firstOK || lastOK {
			if _, exists := result["images"]; exists {
				return nil, fmt.Errorf("frame controls conflict with reference images")
			}
			if !firstOK {
				return nil, fmt.Errorf("the documented frame array requires a first frame")
			}
			refs := []any{first}
			if lastOK {
				refs = append(refs, last)
			}
			result["images"] = refs
			result["first_last_frame"] = true
			delete(result, "start_image_url")
			delete(result, "end_image_url")
		}
	}
	for field, parameter := range parameters {
		for _, alias := range parameterAliases(field, parameter) {
			value, present := result[alias]
			if !present {
				continue
			}
			if field == "images" || field == "videos" || field == "audios" {
				if _, ok := value.([]any); !ok {
					value = []any{value}
				}
			}
			if alias == "extra_images" {
				prior, _ := result[field].([]any)
				result[field] = append(prior, value.([]any)...)
				delete(result, alias)
				continue
			}
			if prior, ok := result[field]; ok && !reflect.DeepEqual(prior, value) && !(field == "seconds" && fmt.Sprint(prior) == fmt.Sprint(value)) {
				return nil, fmt.Errorf("conflicting documented aliases for %s", field)
			}
			result[field] = value
			delete(result, alias)
		}
	}
	return result, nil
}

func parameterAliases(field string, parameter Parameter) []string {
	aliases := []string{}
	meta, _ := parameter.Definition["x-channel-parameter"].(map[string]any)
	vendorFields, _ := meta["vendorFields"].([]any)
	for _, raw := range vendorFields {
		if name, ok := raw.(string); ok && !strings.ContainsAny(name, ".[]") && name != field {
			aliases = append(aliases, name)
		}
	}
	switch field {
	case "seconds":
		aliases = append(aliases, "duration", "duration_seconds")
	case "aspect_ratio":
		aliases = append(aliases, "ratio", "aspectRatio")
	case "image":
		aliases = append(aliases, "first_frame", "start_image_url")
	case "start_image_url":
		aliases = append(aliases, "first_frame")
	case "last_frame":
		aliases = append(aliases, "end_image_url")
	case "end_image_url":
		aliases = append(aliases, "last_frame")
	}
	return aliases
}

// InterfaceContract projects documentation for an actual model, without ever
// adding that model to discovery, routing, billing or an enabled channel.
func InterfaceContract(provider, id, model string) (map[string]any, error) {
	raw, err := ProviderCatalog(provider)
	if err != nil {
		return nil, err
	}
	interfaces, _ := raw.(map[string]any)["interfaces"].(map[string]any)
	entry, ok := interfaces[id].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("documented parameter interface not found")
	}
	rules, _ := entry["modelRules"].(map[string]any)
	if specific, ok := rules[model].(map[string]any); ok {
		return specific, nil
	}
	return entry, nil
}

func validateInterfaceParameters(document Document) error {
	for model, bindings := range document.Bindings {
		for key, binding := range bindings {
			mode := document.Groups[binding.GroupID].Modes[key]
			protocol := mode.Protocol
			if binding.Protocol != nil {
				protocol = binding.Protocol
			}
			for _, parameter := range mergeParameters(mode.Parameters, binding.Parameters) {
				if UnrestrictedValueLimits(parameter) && (protocol == nil || !strings.HasPrefix(protocol.TemplateModel, "interface:")) {
					return fmt.Errorf("%s/%s: choose a documented interface before using unrestricted values", model, key)
				}
			}
			if protocol == nil || !strings.HasPrefix(protocol.TemplateModel, "interface:") || !mode.Enabled || binding.Enabled != nil && !*binding.Enabled {
				continue
			}
			contract, err := InterfaceContract(document.Provider, protocol.TemplateModel, model)
			if err != nil {
				return err
			}
			if document.Provider == "fenglang_video" && contract["path"] == fenglangOfficialPath {
				if _, generic := contract["modelRules"]; generic {
					return fmt.Errorf("%s/%s: Fenglang official protocol has no documented model ID; select a documented official model", model, key)
				}
			}
			contract, err = SupplementInterface(contract, protocol)
			if err != nil {
				return err
			}
			modes, _ := contract["modes"].(map[string]any)
			if _, ok := modes[key]; !ok {
				return fmt.Errorf("%s: mode is absent from its documented model constraints", model)
			}
			rules, _ := contract["parameters"].(map[string]any)
			parameters := mergeParameters(mode.Parameters, binding.Parameters)
			mapping := map[string]string{}
			for field, target := range mode.Mapping {
				mapping[field] = target
			}
			for field, target := range binding.Mapping {
				mapping[field] = target
			}
			for field, raw := range rules {
				var expected Parameter
				data, _ := common.Marshal(raw)
				if err := common.Unmarshal(data, &expected); err != nil {
					return err
				}
				meta, _ := expected.Definition["x-channel-parameter"].(map[string]any)
				caps, _ := meta["capabilities"].([]any)
				required := expected.Required != nil && *expected.Required
				requiredIn, _ := meta["requiredIn"].([]any)
				for _, mode := range requiredIn {
					if mode == key {
						required = true
					}
				}
				// The pinned routing model is supplied by the gateway, as in
				// Resolve's request validation. UI drafts correctly make it
				// non-required for callers. Trust only the documented ownership
				// of other generated fields, never a flag added by the draft.
				if field == "model" || expected.Definition["serverGenerated"] == true {
					required = false
				}
				if !required {
					if !slices.Contains(caps, any("base")) && !slices.Contains(caps, any(key)) {
						continue
					}
				}
				actual, exists := parameters[field]
				if required && (!exists || actual.Required == nil || !*actual.Required || strings.HasPrefix(mapping[field], "@")) {
					return fmt.Errorf("%s/%s/%s: required document rules must be retained", model, key, field)
				}
				if !exists {
					continue
				}
				if actual.Definition["x-business-allowed-values"] == "unlimited" && required {
					return fmt.Errorf("%s/%s/%s: required document rules must be retained", model, key, field)
				}
				if UnrestrictedValueLimits(actual) {
					expected = withoutValueLimits(expected)
				}
				for _, candidate := range actual.Enum {
					if err := validateParameter(field, candidate, expected); err != nil {
						return fmt.Errorf("%s/%s: candidate exceeds documentation: %w", model, key, err)
					}
				}
				if expected.Minimum != nil && actual.Minimum != nil && *actual.Minimum < *expected.Minimum || expected.Maximum != nil && actual.Maximum != nil && *actual.Maximum > *expected.Maximum {
					return fmt.Errorf("%s/%s/%s: bounds exceed documentation", model, key, field)
				}
				if len(actual.Default) > 0 {
					var value any
					if err := common.Unmarshal(actual.Default, &value); err != nil {
						return err
					}
					if err := validateParameter(field, value, expected); err != nil {
						return err
					}
				}
			}
			for field := range parameters {
				if _, ok := rules[field]; !ok && mapping[field] != "@ignore" && mapping[field] != "@reject" {
					return fmt.Errorf("%s/%s/%s: field is absent from documentation", model, key, field)
				}
			}
		}
	}
	return nil
}
