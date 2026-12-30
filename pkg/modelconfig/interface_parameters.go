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

// NormalizeFenglangResolutions preserves the existing entry for saved Fenglang
// drafts. Muse also needs binding-local constraints for old generic templates.
// Never write these changes into shared groups or the caller's draft.
func NormalizeFenglangResolutions(document Document) Document {
	if document.Provider != "fenglang_video" {
		return document
	}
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
			if model == "muse" && protocol != nil {
				binding = normalizeFenglangMuse(binding, mode, key, protocol)
				bindings[key] = binding
			}
			allowed := fenglangResolutionOptions(document.Provider, model, protocol)
			if len(allowed) == 0 {
				continue
			}
			parameter, exists := mergeParameters(mode.Parameters, binding.Parameters)["resolution"]
			if exists {
				original := parameter
				parameter.Enum = slices.Clone(parameter.Enum)
				for i, value := range parameter.Enum {
					parameter.Enum[i] = canonicalFenglangResolution(value, allowed)
				}
				parameter.Definition = maps.Clone(parameter.Definition)
				if values, ok := parameter.Definition["enum"].([]any); ok {
					values = slices.Clone(values)
					for i, value := range values {
						values[i] = canonicalFenglangResolution(value, allowed)
					}
					parameter.Definition["enum"] = values
				}
				if value, ok := parameter.Definition["default"]; ok {
					parameter.Definition["default"] = canonicalFenglangResolution(value, allowed)
				}
				var value any
				if len(parameter.Default) > 0 && common.Unmarshal(parameter.Default, &value) == nil && !reflect.DeepEqual(value, canonicalFenglangResolution(value, allowed)) {
					if encoded, err := common.Marshal(canonicalFenglangResolution(value, allowed)); err == nil {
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
			if ok && !reflect.DeepEqual(input, canonicalFenglangResolution(input, allowed)) {
				binding.Input = maps.Clone(binding.Input)
				if binding.Input == nil {
					binding.Input = map[string]any{}
				}
				binding.Input["resolution"] = canonicalFenglangResolution(input, allowed)
			}
			bindings[key] = binding
		}
	}
	return document
}

// Legacy Muse bindings used the generic site template. Restrict the binding,
// never its shared group, and keep prices and historical revisions intact.
func normalizeFenglangMuse(binding Binding, mode Mode, key string, protocol *ProtocolBinding) Binding {
	contract, err := InterfaceContract("fenglang_video", protocol.TemplateModel, "muse")
	if err != nil || contract["path"] != "/open/v1/videos" {
		return binding
	}
	if key == "frames" {
		disabled := false
		binding.Enabled = &disabled
		return binding
	}
	caps := binding.Capabilities
	if caps == nil {
		caps = mode.Capabilities
	}
	if caps != nil && caps.LastFrame {
		copy := *caps
		copy.LastFrame = false
		binding.Capabilities = &copy
	}
	mapping := maps.Clone(binding.Mapping)
	if mapping == nil {
		mapping = map[string]string{}
	}
	for _, field := range []string{"last_frame", "end_image_url", "first_last_frame"} {
		mapping[field] = "@reject"
	}
	binding.Mapping = mapping
	rules, _ := contract["parameters"].(map[string]any)
	fields := mergeParameters(mode.Parameters, binding.Parameters)
	binding.Parameters = maps.Clone(binding.Parameters)
	if binding.Parameters == nil {
		binding.Parameters = map[string]Parameter{}
	}
	for _, name := range []string{"mode", "aspect_ratio"} {
		if field, ok := fields[name]; ok && len(field.Enum) == 0 && !UnrestrictedValueLimits(field) {
			rule, _ := rules[name].(map[string]any)
			choices, _ := rule["enum"].([]any)
			field.Enum = slices.Clone(choices)
			binding.Parameters[name] = field
		}
	}
	if _, exists := fields["video_durations"]; !exists && (key == "mixed_ref" || key == "video_ref") {
		rule, _ := rules["video_durations"].(map[string]any)
		definition, _ := rule["definition"].(map[string]any)
		binding.Parameters["video_durations"] = Parameter{Type: "array", Definition: maps.Clone(definition)}
	}
	return binding
}

func fenglangResolutionOptions(provider, model string, protocol *ProtocolBinding) []any {
	if provider != "fenglang_video" || protocol == nil {
		return nil
	}
	contract, err := InterfaceContract(provider, protocol.TemplateModel, model)
	if err != nil || contract["path"] != fenglangOfficialPath && contract["path"] != "/open/v1/videos" {
		return nil
	}
	if options := resolutionEnum(contract); len(options) > 0 || contract["path"] != "/open/v1/videos" {
		return options
	}
	// Account models without their own rule use the common video interface.
	// Its reviewed wire spellings are aliases only. Never copy other models'
	// options into the saved enum or skip the selected binding's validation.
	rules, _ := contract["modelRules"].(map[string]any)
	var spellings []any
	for _, raw := range rules {
		rule, _ := raw.(map[string]any)
		spellings = append(spellings, resolutionEnum(rule)...)
	}
	return spellings
}

func resolutionEnum(contract map[string]any) []any {
	parameters, _ := contract["parameters"].(map[string]any)
	resolution, _ := parameters["resolution"].(map[string]any)
	values, _ := resolution["enum"].([]any)
	return values
}

func canonicalFenglangResolution(value any, allowed []any) any {
	text, ok := value.(string)
	if !ok {
		return value
	}
	for _, option := range allowed {
		if candidate, ok := option.(string); ok && strings.EqualFold(text, candidate) {
			return candidate
		}
	}
	return value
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
			if document.Provider == "fenglang_video" && model == "muse" && protocol != nil {
				binding = normalizeFenglangMuse(binding, mode, key, protocol)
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
