package modelconfig

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"sort"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

// ModelFields is a per-model exception for optional, non-metered scalar JSON
// members. It cannot change URLs, nested data, files, or plugin-owned fields.
type ModelFields struct {
	TemplateModel string            `json:"templateModel"`
	Fields        map[string]string `json:"fields"`
	Confirmed     bool              `json:"confirmed"`
}

var extraFieldName = regexp.MustCompile("^[a-zA-Z][a-zA-Z0-9_]{0,63}$")
var protectedField = regexp.MustCompile("(?i)(" +
	"^(n|num|id|key|mode|size|length|fps|steps|seed|user|input|output|body|config|action|operation|tools?|data|payload|params|extra|samples?|variants?)$|" +
	"num_|model|prompt|batch|count|quantity|duration|second|resolution|quality|ratio|width|height|frame|audio|video|image|price|tier|cost|credit|usage|quota|bill|token|" +
	"auth|credential|secret|password|api_?key|callback|webhook|endpoint|redirect|url|host|proxy|header|cookie|path|file|metadata|parameters|stream|protocol|template|interface|unrestricted|request_?id|signature)")

func (d Document) validateExtraFields(confirm bool) error {
	for model, spec := range d.ExtraFields {
		if err := d.checkFields(model, spec, confirm); err != nil {
			return fmt.Errorf("%s: %w", model, err)
		}
	}
	return nil
}

func (d Document) checkFields(model string, spec ModelFields, confirm bool) error {
	if !strings.HasPrefix(spec.TemplateModel, "interface:") || len(spec.Fields) == 0 || len(spec.Fields) > 32 || (confirm && !spec.Confirmed) {
		return errors.New("confirm 1 to 32 optional non-billable fields for the selected interface")
	}
	rule, err := d.interfaceContract(spec.TemplateModel, model)
	if err != nil {
		return err
	}
	rules, _ := rule["parameters"].(map[string]any)
	if rules == nil {
		return errors.New("missing interface parameter declarations")
	}
	for field, kind := range spec.Fields {
		// return_last_frame controls an additional result on supported upstreams;
		// it is not a frame count or a reference input.
		if !extraFieldName.MatchString(field) || blocked.MatchString(field) || protectedField.MatchString(field) && !(field == "return_last_frame" && kind == "boolean") {
			return fmt.Errorf("reserved extension field %.64q", field)
		}
		switch kind {
		case "boolean", "integer", "number", "string":
		default:
			return fmt.Errorf("unsupported type for %s", field)
		}
		if _, exists := rules[field]; exists {
			return fmt.Errorf("%s is now declared by the plugin; use its parameter settings", field)
		}
	}
	matched := false
	for key, b := range d.Bindings[model] {
		m := d.Groups[b.GroupID].Modes[key]
		protocol := m.Protocol
		if b.Protocol != nil {
			protocol = b.Protocol
		}
		if protocol == nil || protocol.TemplateModel != spec.TemplateModel {
			continue
		}
		matched = true
		for field := range spec.Fields {
			for _, params := range []map[string]Parameter{m.Parameters, b.Parameters} {
				if _, exists := params[field]; exists {
					return fmt.Errorf("extension field %s already configured", field)
				}
				for key, p := range params {
					for _, alias := range parameterAliases(key, p) {
						if field == alias {
							return fmt.Errorf("extension field %s is an existing alias", field)
						}
					}
				}
			}
			for _, defaults := range []map[string]any{m.Input, b.Input} {
				if _, exists := defaults[field]; exists {
					return fmt.Errorf("extension field %s conflicts with a default", field)
				}
			}
			for _, mapping := range []map[string]string{m.Mapping, b.Mapping} {
				for from, to := range mapping {
					if from == field || to == field || strings.HasPrefix(from, field+".") || strings.HasPrefix(to, field+".") {
						return fmt.Errorf("extension field %s conflicts with a mapping", field)
					}
				}
			}
		}
	}
	if !matched {
		return errors.New("extension fields require a matching model interface")
	}
	return nil
}

// PreparedRequest is shared by the offline check and the live task adaptor.
// Extra fields never enter a strict plugin's decoder input a second time.
type PreparedRequest struct {
	Body       map[string]any
	Input      map[string]any
	Mode       string
	Definition Mode
	Extra      map[string]any
	Unified    bool
}

func (d Document) PrepareRequest(model string, normalized map[string]any, form, preview bool, version string) (PreparedRequest, error) {
	var out PreparedRequest
	input, ok := normalized["input"].(map[string]any)
	if !ok {
		return out, errors.New("normalized input is missing")
	}
	operation, _ := normalized["operation"].(string)
	hint, _ := normalized["contractMode"].(string)
	if spec, exists := d.ExtraFields[model]; exists {
		// An upgraded plugin can take ownership of a field. Only requests
		// actually using that exception need to wait for its review.
		checked := false
		for field, kind := range spec.Fields {
			v, present := input[field]
			if !present {
				continue
			}
			if !checked {
				if err := d.checkFields(model, spec, !preview); err != nil {
					return out, err
				}
				checked = true
				input = maps.Clone(input)
			}
			if form {
				return out, fmt.Errorf("%s requires a JSON request", field)
			}
			// Native JS decoders can export an integral JSON number as
			// int64. Apply the same JSON number semantics as the live relay.
			if kind == "integer" || kind == "number" {
				switch number := v.(type) {
				case int:
					v = float64(number)
				case int32:
					v = float64(number)
				case int64:
					v = float64(number)
				}
			}
			if err := validateParameter(field, v, Parameter{Type: kind}); err != nil {
				return out, err
			}
			if text, ok := v.(string); ok && len(text) > 4096 {
				return out, fmt.Errorf("%s exceeds 4096 bytes", field)
			}
			if out.Extra == nil {
				out.Extra = map[string]any{}
			}
			out.Extra[field] = v
			delete(input, field)
		}
	}
	effective, def, mode, unified, err := ResolveUnified(d, model, operation, input, form)
	if err != nil {
		return out, err
	}
	if !unified {
		mode, err = InferConfiguredMode(d, model, operation, input, normalized["uploads"], hint)
		if err != nil {
			return out, err
		}
		if _, bound := d.Bindings[model][mode]; !bound {
			if len(out.Extra) > 0 || preview {
				return out, errors.New("no configuration for the requested generation mode")
			}
			return out, nil
		}
		effective, def, err = Resolve(d, model, mode, input, form)
		if err != nil {
			return out, err
		}
	}
	if len(out.Extra) > 0 && (!unified || def.Protocol == nil || def.Protocol.TemplateModel != d.ExtraFields[model].TemplateModel) {
		return out, errors.New("extension fields do not match the selected interface")
	}
	if h := d.contractHint(def.Protocol); h != "" {
		hint = h
	}
	if !unified && InferContractMode(operation, effective, normalized["uploads"], hint) != mode {
		return out, errors.New("configuration changes the generation mode; configure the actual reference mode explicitly")
	}
	body := maps.Clone(normalized)
	body["input"], body["contractMode"] = effective, hint
	delete(body, "protocolTemplate")
	delete(body, "manualInterfaceFields")
	delete(body, "unrestrictedValueFields")
	var unrestricted []string
	for field, p := range def.Parameters {
		if UnrestrictedValueLimits(p) {
			unrestricted = append(unrestricted, field)
		}
	}
	if len(unrestricted) > 0 {
		sort.Strings(unrestricted)
		body["unrestrictedValueFields"] = unrestricted
	}
	if def.Protocol != nil {
		if !ReviewedProviderPluginVersion(d.Provider, version) {
			return out, common.NewMessage("Model {{model}} / field {{field}}: plugin version {{version}} is not supported by this host; update the host and plugin to compatible versions", map[string]any{"model": model, "field": "plugin_version", "version": version})
		}
		if err := d.validateProtocolBinding(mode, def.Protocol, !preview); err != nil {
			return out, err
		}
		body["protocolTemplate"] = def.Protocol.TemplateModel
		if fields := ManualInterfaceFields(def.Protocol); len(fields) > 0 {
			body["manualInterfaceFields"] = fields
		}
	}
	out.Body, out.Input, out.Mode, out.Definition, out.Unified = body, effective, mode, def, unified
	return out, nil
}

// ApplyExtraFields touches only the final JSON object. A plugin which starts
// writing the same key always forces an explicit configuration review.
func ApplyExtraFields(extra map[string]any, body any, bodyType string, ordered bool) error {
	if len(extra) == 0 {
		return nil
	}
	object, ok := body.(map[string]any)
	if !ok || object == nil || ordered || bodyType != "" && bodyType != "json" {
		return errors.New("extension fields require a JSON object from the plugin")
	}
	for field := range extra {
		if _, present := object[field]; present {
			return fmt.Errorf("plugin already supplied %s", field)
		}
	}
	maps.Copy(object, extra)
	return nil
}
