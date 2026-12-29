package modelconfig

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestUpstreamOnlyDefaultsIgnoreCallerValues(t *testing.T) {
	for _, tc := range []struct {
		name    string
		value   any
		request map[string]any
	}{
		{"false", false, map[string]any{"generate_audio": true}},
		{"true", true, map[string]any{"generate_audio": false}},
		{"invalid caller value", false, map[string]any{"generate_audio": map[string]any{"bad": true}}},
		{"missing caller value", false, map[string]any{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := unifiedFixture()
			m := doc.Groups["g"].Modes["text_video"]
			var p Parameter
			require.NoError(t, common.UnmarshalJsonStr(`{"type":"boolean","inputPolicy":"upstream_default"}`, &p))
			m.Parameters["generate_audio"] = p
			m.Input = map[string]any{"generate_audio": tc.value}
			doc.Groups["g"].Modes["text_video"] = m
			request := cloneMap(tc.request)
			request["prompt"] = "fixture"
			original := cloneMap(request)
			got, _, _, _, err := ResolveUnified(doc, "dynamic-model", "video_generate", request, false)
			require.NoError(t, err)
			require.Equal(t, tc.value, got["generate_audio"])
			require.Equal(t, original, request)
		})
	}
}

func TestUpstreamOnlyDefaultsRequireExplicitValidScalar(t *testing.T) {
	for _, raw := range []string{
		`{"type":"boolean","inputPolicy":"upstream_default"}`,
		`{"type":"boolean","inputPolicy":"unknown"}`,
		`{"type":"boolean","required":true,"inputPolicy":"upstream_default"}`,
		`{"type":"array","inputPolicy":"upstream_default"}`,
	} {
		doc := unifiedFixture()
		m := doc.Groups["g"].Modes["text_video"]
		var p Parameter
		require.NoError(t, common.UnmarshalJsonStr(raw, &p))
		m.Parameters["generate_audio"] = p
		_, _, _, _, err := ResolveUnified(doc, "dynamic-model", "video_generate", map[string]any{"prompt": "fixture", "generate_audio": true}, false)
		require.Error(t, err, raw)
	}
}

func TestUpstreamOnlyDefaultsRemoveAliasesBeforeValidation(t *testing.T) {
	doc := unifiedFixture()
	m := doc.Groups["g"].Modes["text_video"]
	m.Input = map[string]any{"seconds": float64(6), "seed": float64(0)}
	m.Parameters["seconds"] = Parameter{Type: "integer", InputPolicy: InputPolicyUpstreamDefault}
	m.Parameters["seed"] = Parameter{Type: "integer", InputPolicy: InputPolicyUpstreamDefault}
	doc.Groups["g"].Modes["text_video"] = m
	for _, form := range []bool{false, true} {
		input, _, _, _, err := ResolveUnified(doc, "dynamic-model", "video_generate", map[string]any{"prompt": "fixture", "seconds": 9000, "duration": "bad", "duration_seconds": false, "seed": 12345}, form)
		require.NoError(t, err)
		require.Equal(t, float64(6), input["seconds"])
		require.Equal(t, float64(0), input["seed"])
		require.NotContains(t, input, "duration")
		require.NotContains(t, input, "duration_seconds")
	}
}

func unifiedFixture() Document {
	no := false
	return Document{Format: Format, Provider: "paisio_media", Revision: 10,
		Groups: map[string]Group{"g": {Modes: map[string]Mode{
			"text_video":  {Enabled: true, StrictMapping: true, Protocol: &ProtocolBinding{TemplateModel: "interface:fixture", Confirmed: true}, Parameters: map[string]Parameter{"prompt": {Type: "string", Required: boolPointer(true)}, "seconds": {Type: "integer", Default: json.RawMessage(`5`)}}, Capabilities: &InputCapabilities{}},
			"image_video": {Enabled: true, StrictMapping: true, Protocol: &ProtocolBinding{TemplateModel: "interface:fixture", Confirmed: true}, Parameters: map[string]Parameter{"images": {Type: "array", Required: &no, Definition: map[string]any{"maxItems": float64(9)}}}, Capabilities: &InputCapabilities{Images: true}},
			"video_ref":   {Enabled: true, StrictMapping: true, Protocol: &ProtocolBinding{TemplateModel: "interface:fixture", Confirmed: true}, Parameters: map[string]Parameter{"videos": {Type: "array"}}, Capabilities: &InputCapabilities{Videos: true}},
		}}}, Bindings: map[string]map[string]Binding{"dynamic-model": {"text_video": {GroupID: "g"}, "image_video": {GroupID: "g"}, "video_ref": {GroupID: "g"}}}}
}

func boolPointer(value bool) *bool { return &value }

func TestUnifiedOptionalFilteringPrecedesValidationAndPreservesPolicies(t *testing.T) {
	doc := unifiedFixture()
	g := doc.Groups["g"]
	m := g.Modes["text_video"]
	m.StrictMapping = false // Interface configuration filters even old permissive documents.
	m.Parameters["seconds"] = Parameter{Type: "integer", Enum: []any{float64(10)}}
	m.Parameters["seed"] = Parameter{Type: "integer"}
	m.Parameters["watermark"] = Parameter{Type: "boolean"}
	m.Parameters["generate_audio"] = Parameter{Type: "boolean", Default: json.RawMessage(`true`)}
	m.Mapping = map[string]string{"generate_audio": "@ignore", "private_note": "@reject"}
	m.Input = map[string]any{"generate_audio": true, "resolution": "stale", "private_note": "stale"}
	g.Modes["text_video"] = m
	doc.Groups["g"] = g
	for _, extra := range []map[string]any{{}, {"resolution": "720p"}, {"resolution": map[string]any{"bad": true}, "unknown": nil}, {"generate_audio": "not a boolean"}} {
		input := map[string]any{"prompt": "fixture", "seconds": float64(10), "seed": float64(0), "watermark": false}
		for field, value := range extra {
			input[field] = value
		}
		before := cloneMap(input)
		got, _, _, used, err := ResolveUnified(doc, "dynamic-model", "video_generate", input, false)
		require.NoError(t, err)
		require.True(t, used)
		require.Equal(t, map[string]any{"prompt": "fixture", "seconds": float64(10), "seed": float64(0), "watermark": false}, got)
		require.Equal(t, before, input)
	}
	for _, extra := range []map[string]any{{"seconds": float64(11)}, {"seconds": "bad"}, {"private_note": false}, {"seconds": float64(10), "duration": float64(11)}} {
		input := map[string]any{"prompt": "fixture"}
		for field, value := range extra {
			input[field] = value
		}
		_, _, _, _, err := ResolveUnified(doc, "dynamic-model", "video_generate", input, false)
		require.Error(t, err)
	}
	doc = unifiedFixture()
	// A field can remain in old parameter metadata after its capability is disabled.
	delete(doc.Bindings["dynamic-model"], "image_video")
	delete(doc.Bindings["dynamic-model"], "video_ref")
	g = doc.Groups["g"]
	m = g.Modes["text_video"]
	m.Parameters["images"] = Parameter{Type: "array"}
	g.Modes["text_video"] = m
	doc.Groups["g"] = g
	got, _, _, _, err := ResolveUnified(doc, "dynamic-model", "video_generate", map[string]any{"prompt": "fixture", "images": "bad ignored image", "start_image_url": false, "image[]": "ignored"}, false)
	require.NoError(t, err)
	require.NotContains(t, got, "images")
	require.NotContains(t, got, "start_image_url")
	require.NotContains(t, got, "image[]")

	doc = unifiedFixture()
	g = doc.Groups["g"]
	m = g.Modes["image_video"]
	m.Parameters["images"] = Parameter{Type: "array", Definition: map[string]any{"x-channel-parameter": map[string]any{"frameEncoding": map[string]any{"roleField": "role", "firstRole": "first", "lastRole": "last", "requiresFirstForLast": true}}}}
	g.Modes["image_video"] = m
	doc.Groups["g"] = g
	for _, input := range []map[string]any{
		{"prompt": "fixture", "images": []any{"ordinary image"}, "start_image_url": false, "end_image_url": "disabled"},
		{"prompt": "fixture", "end_image_url": "disabled"},
	} {
		got, _, _, _, err := ResolveUnified(doc, "dynamic-model", "video_generate", input, false)
		require.NoError(t, err)
		require.NotContains(t, got, "start_image_url")
		require.NotContains(t, got, "end_image_url")
		require.Equal(t, input["images"], got["images"], "disabled frame controls cannot become ordinary images")
	}
}

func TestUnifiedModelOptionalSubsetsAndValidation(t *testing.T) {
	doc := unifiedFixture()
	for _, refs := range []map[string]any{{}, {"images": []any{"one"}}, {"videos": []any{"video"}}, {"images": []any{"one"}, "videos": []any{"video"}}} {
		input := map[string]any{"prompt": "test"}
		for key, value := range refs {
			input[key] = value
		}
		got, _, _, used, err := ResolveUnified(doc, "dynamic-model", "video_generate", input, false)
		require.NoError(t, err)
		require.True(t, used)
		require.Equal(t, float64(5), got["seconds"])
		require.NotContains(t, got, "start_image_url")
		require.NotContains(t, got, "end_image_url")
	}
	_, _, _, _, err := ResolveUnified(doc, "dynamic-model", "video_generate", map[string]any{}, false)
	require.ErrorContains(t, err, "required parameter prompt")
	_, _, _, _, err = ResolveUnified(doc, "dynamic-model", "video_generate", map[string]any{"prompt": "test", "images": make([]any, 10)}, false)
	require.Error(t, err)
	input, _, _, _, err := ResolveUnified(doc, "dynamic-model", "video_generate", map[string]any{"prompt": "test", "unknown": 1}, false)
	require.NoError(t, err)
	require.NotContains(t, input, "unknown")
}

func TestUnifiedModelPriceAndPolicyConflicts(t *testing.T) {
	doc := unifiedFixture()
	for key, value := range doc.Bindings["dynamic-model"] {
		value.Billing = &Billing{Currency: "USD", Confirmed: true, Expression: `2 * u("request_count")`}
		doc.Bindings["dynamic-model"][key] = value
	}
	_, _, _, err := UnifiedModel(doc, "dynamic-model", "video_generate")
	require.NoError(t, err)
	b := doc.Bindings["dynamic-model"]["video_ref"]
	b.Billing.Expression = `3 * u("request_count")`
	_, _, _, err = UnifiedModel(doc, "dynamic-model", "video_generate")
	require.ErrorContains(t, err, "different saved prices")
	doc = unifiedFixture()
	b = doc.Bindings["dynamic-model"]["video_ref"]
	b.Mapping = map[string]string{"videos": "@reject"}
	doc.Bindings["dynamic-model"]["video_ref"] = b
	_, _, _, _, err = ResolveUnified(doc, "dynamic-model", "video_generate", map[string]any{"prompt": "test", "videos": []any{"video"}}, false)
	require.ErrorContains(t, err, "unsupported parameter videos")
}

func TestUnifiedSavedConfigurationReplay(t *testing.T) {
	path := os.Getenv("UNIFIED_CONFIG_REPLAY_FILE")
	if path == "" {
		t.Skip("explicit local configuration replay only")
	}
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var doc Document
	require.NoError(t, json.Unmarshal(raw, &doc))
	rows := []map[string]any{}
	for model := range doc.Bindings {
		definition, _, used, err := UnifiedModel(doc, model, "video_generate")
		require.NoError(t, err, model)
		require.True(t, used, model)
		cases := []map[string]any{{"prompt": "Isolated fixture only"}}
		if definition.Capabilities != nil {
			combined := map[string]any{"prompt": "Isolated fixture only"}
			for field, supported := range map[string]bool{"images": definition.Capabilities.Images, "videos": definition.Capabilities.Videos, "audios": definition.Capabilities.Audios} {
				if !supported {
					continue
				}
				value := []any{"https://cdn.invalid/fixture"}
				cases = append(cases, map[string]any{"prompt": "Isolated fixture only", field: value})
				combined[field] = value
			}
			if len(combined) > 1 {
				cases = append(cases, combined)
			}
		}
		for _, input := range cases {
			resolved, definition, _, _, err := ResolveUnified(doc, model, "video_generate", input, false)
			require.NoError(t, err, model)
			unrestricted := []string{}
			for field, parameter := range definition.Parameters {
				if UnrestrictedValueLimits(parameter) {
					unrestricted = append(unrestricted, field)
				}
			}
			rows = append(rows, map[string]any{"model": model, "input": resolved, "protocolTemplate": definition.Protocol.TemplateModel, "unrestrictedValueFields": unrestricted})
		}
	}
	if output := os.Getenv("UNIFIED_CONFIG_REPLAY_OUT"); output != "" {
		raw, err = json.Marshal(rows)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(output, raw, 0600))
	}
	t.Logf("resolved %d optional-input subsets across %d saved models", len(rows), len(doc.Bindings))
}

func TestUnifiedFieldPolicyDistinguishesUnknownFromIgnoredAndDefaults(t *testing.T) {
	doc := unifiedFixture()
	mode := doc.Groups["g"].Modes["text_video"]
	mode.Parameters["camera_lock"] = Parameter{Type: "boolean"}
	mode.Parameters["seed"] = Parameter{Type: "integer"}
	mode.Mapping = map[string]string{"legacy_draft": "@ignore"}
	mode.Input = map[string]any{"retired_default": "unused"}
	doc.Groups["g"].Modes["text_video"] = mode
	input := map[string]any{"prompt": "test", "legacy_draft": true, "camera_lock": false, "seed": 0, "unknown_flag": true}
	got, definition, _, unified, err := ResolveUnified(doc, "dynamic-model", "video_generate", input, false)
	require.NoError(t, err)
	require.True(t, unified)
	require.Equal(t, []string{"unknown_flag"}, definition.FilteredFields)
	require.NotContains(t, got, "unknown_flag")
	require.NotContains(t, got, "retired_default")
	require.NotContains(t, got, "legacy_draft")
	require.Equal(t, false, got["camera_lock"])
	require.EqualValues(t, 0, got["seed"])
	doc.RejectUnknownFields = true
	_, _, _, _, err = ResolveUnified(doc, "dynamic-model", "video_generate", input, false)
	require.ErrorContains(t, err, "unknown_flag")
	delete(input, "unknown_flag")
	_, _, _, _, err = ResolveUnified(doc, "dynamic-model", "video_generate", input, false)
	require.NoError(t, err)
}

func TestInstalledInterfaceScopeAndExtraFieldGuards(t *testing.T) {
	d := unifiedFixture()
	const model = "dynamic-model"
	const id = "interface:fixture"
	declarations := map[string]any{id: map[string]any{"kind": "video", "modes": map[string]any{"text_video": true, "image_video": true, "video_ref": true}, "parameters": map[string]any{
		"prompt": map[string]any{"type": "string"}, "seconds": map[string]any{"type": "integer"}, "images": map[string]any{"type": "array"}, "videos": map[string]any{"type": "array"}, "new_control": map[string]any{"type": "boolean"},
	}}}
	mode := d.Groups["g"].Modes["text_video"]
	mode.Parameters["new_control"] = Parameter{Type: "boolean"}
	d.Groups["g"].Modes["text_video"] = mode
	require.Error(t, Validate(d))
	scoped := d.WithInterfaces(declarations)
	require.NoError(t, Validate(scoped))
	raw, err := common.Marshal(scoped)
	require.NoError(t, err)
	var reloaded Document
	require.NoError(t, common.Unmarshal(raw, &reloaded))
	require.Error(t, Validate(reloaded), "an imported document cannot grant itself an interface")
	scoped.RejectUnknownFields = true
	scoped.ExtraFields = map[string]ModelFields{model: {TemplateModel: id, Fields: map[string]string{"return_last_frame": "boolean"}, Confirmed: true}}
	require.NoError(t, Validate(scoped))
	original := map[string]any{"operation": "video_generate", "input": map[string]any{"prompt": "fixture", "return_last_frame": false, "new_control": false}}
	_, err = scoped.PrepareRequest(model, original, false, false, "2.1.9")
	require.Error(t, err, "Fenglang review must not authorize another provider")
	prepared, err := scoped.PrepareRequest(model, original, false, false, "2.1.7")
	require.NoError(t, err)
	require.Equal(t, false, prepared.Input["new_control"])
	require.NotContains(t, prepared.Input, "return_last_frame")
	require.Equal(t, false, prepared.Extra["return_last_frame"])
	require.Contains(t, original["input"], "return_last_frame")
	for _, bad := range []string{"n", "duration", "quality", "max_tokens", "model", "url", "__proto__", "auth", "callback_url", "images", "config.foo", "new_control", "seconds", "metadata", "prompt", "api_key", "output_count", "batchSize"} {
		spec := scoped.ExtraFields[model]
		spec.Fields = map[string]string{bad: "integer"}
		scoped.ExtraFields[model] = spec
		require.Error(t, Validate(scoped), bad)
	}
	body := map[string]any{"camera_lock": true}
	require.Error(t, ApplyExtraFields(map[string]any{"camera_lock": false}, body, "json", false))
	require.Equal(t, true, body["camera_lock"])
	require.Error(t, ApplyExtraFields(prepared.Extra, body, "multipart", false))
	require.Error(t, ApplyExtraFields(prepared.Extra, body, "json", true))
	require.NoError(t, ApplyExtraFields(prepared.Extra, body, "json", false))
	require.Equal(t, false, body["return_last_frame"])
}
