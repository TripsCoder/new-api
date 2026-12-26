package modelconfig

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"testing"
)

func interfaceFixture(t *testing.T) Document {
	t.Helper()
	document := Empty("paisio_media")
	raw, err := ProviderCatalog(document.Provider)
	require.NoError(t, err)
	interfaces := raw.(map[string]any)["interfaces"].(map[string]any)
	for id, raw := range interfaces {
		entry := raw.(map[string]any)
		if entry["path"] != "/v1/videos" {
			continue
		}
		parameters := map[string]Parameter{}
		mapping := map[string]string{}
		for field, raw := range entry["parameters"].(map[string]any) {
			var parameter Parameter
			data, _ := common.Marshal(raw)
			require.NoError(t, common.Unmarshal(data, &parameter))
			membership := parameter.Definition["x-channel-parameter"].(map[string]any)
			if membership["capabilities"].([]any)[0] != "base" {
				continue
			}
			parameters[field] = parameter
			mapping[field] = field
		}
		document.Groups["g"] = Group{Name: "Actual fetched ID", Modes: map[string]Mode{"text_video": {Enabled: true, StrictMapping: true, Input: map[string]any{}, Parameters: parameters, Mapping: mapping}}}
		document.Bindings["actual-fetched-ID"] = map[string]Binding{"text_video": {GroupID: "g", Protocol: &ProtocolBinding{TemplateModel: id, Confirmed: true}}}
		return document
	}
	t.Fatal("missing documented video interface")
	return document
}

func TestFenglangOfficial26FramesRequireDocumentedResolution(t *testing.T) {
	raw, err := ProviderCatalog("fenglang_video")
	require.NoError(t, err)
	interfaces := raw.(map[string]any)["interfaces"].(map[string]any)
	var id string
	for key, value := range interfaces {
		if value.(map[string]any)["path"] == "/api/v3/contents/generations/tasks" {
			id = key
		}
	}
	require.NotEmpty(t, id)
	contract, err := InterfaceContract("fenglang_video", id, "doubao-seedance-2-6-261215")
	require.NoError(t, err)
	data, err := common.Marshal(contract["parameters"])
	require.NoError(t, err)
	parameters := map[string]Parameter{}
	require.NoError(t, common.Unmarshal(data, &parameters))
	resolution := parameters["resolution"]
	require.NotNil(t, resolution.Required)
	require.True(t, *resolution.Required)
	document := Empty("fenglang_video")
	document.Groups["g"] = Group{Modes: map[string]Mode{"frames": {Enabled: true, Parameters: parameters}}}
	document.Bindings["doubao-seedance-2-6-261215"] = map[string]Binding{"frames": {GroupID: "g", Protocol: &ProtocolBinding{TemplateModel: id, Confirmed: true}}}
	require.NoError(t, validateInterfaceParameters(document))
	delete(parameters, "resolution")
	require.ErrorContains(t, validateInterfaceParameters(document), "/frames/resolution: required document rules must be retained")
	parameters["resolution"] = resolution
	delete(parameters, "prompt")
	require.ErrorContains(t, validateInterfaceParameters(document), "/frames/prompt: required document rules must be retained")
}

func TestFenglangOfficialResolutionAndModelID(t *testing.T) {
	raw, err := ProviderCatalog("fenglang_video")
	require.NoError(t, err)
	var official, open string
	for id, value := range raw.(map[string]any)["interfaces"].(map[string]any) {
		switch value.(map[string]any)["path"] {
		case fenglangOfficialPath:
			official = id
		case "/open/v1/videos":
			open = id
		}
	}
	require.NotEmpty(t, official)
	require.NotEmpty(t, open)
	const model = "doubao-seedance-2-6-261215"
	contract, err := InterfaceContract("fenglang_video", official, model)
	require.NoError(t, err)
	data, err := common.Marshal(contract["parameters"])
	require.NoError(t, err)
	parameters := map[string]Parameter{}
	require.NoError(t, common.Unmarshal(data, &parameters))
	resolution := parameters["resolution"]
	resolution.Enum = []any{"720P", "1080P"}
	resolution.Definition["enum"] = []any{"720P", "1080P"}
	resolution.Default = []byte(`"720P"`)
	parameters["resolution"] = resolution
	document := Empty("fenglang_video")
	document.Groups["shared"] = Group{Modes: map[string]Mode{"frames": {
		Enabled: true, Parameters: parameters, Input: map[string]any{"resolution": "1080P"},
	}}}
	document.Bindings[model] = map[string]Binding{"frames": {GroupID: "shared", Protocol: &ProtocolBinding{TemplateModel: official, Confirmed: true}}}
	require.ErrorContains(t, validateInterfaceParameters(document), "invalid option for parameter resolution")
	document.Bindings["seedance-2.6-flash"] = map[string]Binding{"frames": {GroupID: "shared", Protocol: &ProtocolBinding{TemplateModel: open, Confirmed: true}}}
	normalized := NormalizeFenglangOfficialResolutions(document)
	require.Equal(t, "1080p", normalized.Bindings[model]["frames"].Input["resolution"])
	require.Equal(t, []any{"720p", "1080p"}, normalized.Bindings[model]["frames"].Parameters["resolution"].Enum)
	require.JSONEq(t, `"720p"`, string(normalized.Bindings[model]["frames"].Parameters["resolution"].Default))
	require.Equal(t, "1080P", document.Groups["shared"].Modes["frames"].Input["resolution"])
	require.Empty(t, normalized.Bindings["seedance-2.6-flash"]["frames"].Parameters)
	delete(normalized.Bindings, "seedance-2.6-flash")
	require.NoError(t, validateInterfaceParameters(normalized))
	normalized.Bindings["seedance-2.6-flash"] = map[string]Binding{"frames": {GroupID: "shared", Protocol: &ProtocolBinding{TemplateModel: official, Confirmed: true}}}
	require.ErrorContains(t, validateInterfaceParameters(normalized), "no documented model ID")
}

func TestInterfaceAliasesRespectTheSameOptionalPolicy(t *testing.T) {
	document := interfaceFixture(t)
	require.NoError(t, Validate(document))
	request := map[string]any{"prompt": "fixture", "duration": float64(6)}
	input, _, err := Resolve(document, "actual-fetched-ID", "text_video", request)
	require.NoError(t, err)
	require.Equal(t, float64(6), input["seconds"])
	require.NotContains(t, input, "duration")
	mode := document.Groups["g"].Modes["text_video"]
	mode.Mapping["seconds"] = "@ignore"
	input, _, err = Resolve(document, "actual-fetched-ID", "text_video", request)
	require.NoError(t, err)
	require.NotContains(t, input, "seconds")
	mode.Mapping["seconds"] = "@reject"
	_, _, err = Resolve(document, "actual-fetched-ID", "text_video", request)
	require.ErrorContains(t, err, "unsupported parameter seconds")
}

func TestInterfaceSaveProtectsRequiredFieldsAndDocumentCandidates(t *testing.T) {
	document := interfaceFixture(t)
	mode := document.Groups["g"].Modes["text_video"]
	mode.Mapping["prompt"] = "@ignore"
	require.ErrorContains(t, Validate(document), "required document rules")
	mode.Mapping["prompt"] = "prompt"
	parameter := mode.Parameters["aspect_ratio"]
	parameter.Enum = []any{"99:1"}
	mode.Parameters["aspect_ratio"] = parameter
	require.ErrorContains(t, Validate(document), "candidate exceeds documentation")
}

func TestDocumentedTypedFrameReferencesRemainOneCapability(t *testing.T) {
	parameters := map[string]Parameter{"images": {Definition: map[string]any{"x-channel-parameter": map[string]any{"frameEncoding": map[string]any{"roleField": "type", "firstRole": "first_frame", "lastRole": "end_frame", "requiresFirstForLast": true}}}}}
	input, err := normalizeInterfaceAliases(map[string]any{"start_image_url": "https://media.example/first.png", "end_image_url": "https://media.example/last.png"}, parameters)
	require.NoError(t, err)
	references := input["images"].([]any)
	require.Equal(t, "first_frame", references[0].(map[string]any)["type"])
	require.Equal(t, "end_frame", references[1].(map[string]any)["type"])
	require.Equal(t, "frames", InferMode("video_generate", input))
	_, err = normalizeInterfaceAliases(map[string]any{"end_image_url": "https://media.example/last.png"}, parameters)
	require.ErrorContains(t, err, "requires a first frame")
}
