package modelconfig

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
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

func TestFenglangMuseSharedTemplateCompatibility(t *testing.T) {
	const template = "interface:86f3f84ab8539ca5"
	d := Empty("fenglang_video")
	p := &ProtocolBinding{Confirmed: true, TemplateModel: template}
	required := true
	caps := &InputCapabilities{FirstFrame: true, LastFrame: true, Images: true, Videos: true}
	mode := Mode{Enabled: true, Protocol: p, Capabilities: caps, Parameters: map[string]Parameter{
		"prompt": {Type: "string", Required: &required}, "aspect_ratio": {Type: "string"},
		"videos": {Type: "array"}, "mode": {Type: "string"},
	}}
	d.Groups["shared"] = Group{Modes: map[string]Mode{"mixed_ref": mode, "frames": {
		Enabled: true, Protocol: p, Capabilities: caps, Parameters: map[string]Parameter{
			"prompt": {Type: "string", Required: &required}, "start_image_url": {Type: "string"}, "end_image_url": {Type: "string"},
		},
	}}}
	bindings := map[string]Binding{"mixed_ref": {GroupID: "shared"}, "frames": {GroupID: "shared"}}
	d.Bindings["muse"], d.Bindings["other"] = bindings, bindings
	require.NoError(t, Validate(d))
	checked, err := InputCheckDocument(d, "muse")
	require.NoError(t, err)
	for _, field := range []string{"last_frame", "end_image_url", "aspect_ratio", "mode"} {
		v := map[string]any{"prompt": "test", field: "https://media.example/b.png"}
		if field == "aspect_ratio" {
			v[field] = "adaptive"
		} else if field == "mode" {
			v[field] = "firstlast"
		}
		_, _, _, _, err = ResolveUnified(checked, "muse", "video_generate", v, false)
		assert.Error(t, err, field)
	}
	input, _, _, _, err := ResolveUnified(d, "muse", "video_generate", map[string]any{
		"prompt": "test", "videos": []any{"https://media.example/a.mp4"}, "video_durations": []any{12.5},
	}, false)
	require.NoError(t, err)
	assert.Equal(t, []any{12.5}, input["video_durations"])
	input, _, _, _, err = ResolveUnified(d, "other", "video_generate", map[string]any{
		"prompt": "test", "start_image_url": "https://media.example/a.png", "end_image_url": "https://media.example/b.png", "aspect_ratio": "adaptive",
	}, false)
	require.NoError(t, err)
	assert.Equal(t, "adaptive", input["aspect_ratio"])
	assert.Equal(t, "https://media.example/b.png", input["end_image_url"])
	assert.Nil(t, d.Bindings["muse"]["frames"].Enabled)
	assert.True(t, caps.LastFrame)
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
	normalized := NormalizeFenglangResolutions(document)
	require.Equal(t, "1080p", normalized.Bindings[model]["frames"].Input["resolution"])
	require.Equal(t, []any{"720p", "1080p"}, normalized.Bindings[model]["frames"].Parameters["resolution"].Enum)
	require.JSONEq(t, `"720p"`, string(normalized.Bindings[model]["frames"].Parameters["resolution"].Default))
	require.Equal(t, "1080P", document.Groups["shared"].Modes["frames"].Input["resolution"])
	require.Equal(t, []any{"720p", "1080p"}, normalized.Bindings["seedance-2.6-flash"]["frames"].Parameters["resolution"].Enum)
	delete(normalized.Bindings, "seedance-2.6-flash")
	require.NoError(t, validateInterfaceParameters(normalized))
	normalized.Bindings["seedance-2.6-flash"] = map[string]Binding{"frames": {GroupID: "shared", Protocol: &ProtocolBinding{TemplateModel: official, Confirmed: true}}}
	require.ErrorContains(t, validateInterfaceParameters(normalized), "no documented model ID")
}

func TestFenglangSiteResolutionAliasesPreserveDraftAndLimits(t *testing.T) {
	const template = "interface:86f3f84ab8539ca5"
	for _, sample := range []struct {
		model            string
		values, expected []any
	}{
		{"seedance-2.6", []any{"720P", "1080P", "4K"}, []any{"720p", "1080p", "4k"}},
		{"seedance-2.6-flash", []any{"720P", "1080P"}, []any{"720p", "1080p"}},
		{"pixverse-v7", []any{"480P", "720P", "1080P", "2K"}, []any{"480p", "720p", "1080p", "2k"}},
		{"account-video", []any{"720P", "1080p", "4K"}, []any{"720p", "1080p", "4k"}},
		{"kling-4.5-preview", []any{"480P", "1080P"}, []any{"480p", "1080p"}},
	} {
		t.Run(sample.model, func(t *testing.T) {
			contract, err := InterfaceContract("fenglang_video", template, sample.model)
			require.NoError(t, err)
			raw, err := common.Marshal(contract["parameters"])
			require.NoError(t, err)
			parameters := map[string]Parameter{}
			require.NoError(t, common.Unmarshal(raw, &parameters))
			resolution := parameters["resolution"]
			resolution.Enum = sample.values
			resolution.Definition["enum"] = sample.values
			resolution.Definition["default"] = sample.values[0]
			resolution.Default, err = common.Marshal(sample.values[0])
			require.NoError(t, err)
			parameters["resolution"] = resolution
			draft := Empty("fenglang_video")
			draft.Groups["shared"] = Group{Modes: map[string]Mode{"audio_ref": {
				Enabled: true, Parameters: parameters,
				Input:    map[string]any{"resolution": sample.values[0], "watermark": false, "seed": float64(0)},
				Protocol: &ProtocolBinding{TemplateModel: template, Confirmed: true},
			}}}
			draft.Bindings[sample.model] = map[string]Binding{"audio_ref": {GroupID: "shared"}}
			before, err := common.Marshal(draft)
			require.NoError(t, err)
			normalized := NormalizeFenglangResolutions(draft)
			require.NoError(t, Validate(normalized))
			p := normalized.Bindings[sample.model]["audio_ref"].Parameters["resolution"]
			assert.Equal(t, sample.expected, p.Enum)
			assert.Equal(t, sample.expected, p.Definition["enum"])
			assert.Equal(t, sample.expected[0], p.Definition["default"])
			expectedDefault, err := common.Marshal(sample.expected[0])
			require.NoError(t, err)
			assert.JSONEq(t, string(expectedDefault), string(p.Default))
			assert.Equal(t, sample.expected[0], normalized.Bindings[sample.model]["audio_ref"].Input["resolution"])
			assert.Equal(t, sample.values[0], normalized.Groups["shared"].Modes["audio_ref"].Input["resolution"])
			checked, err := InputCheckDocument(draft, sample.model)
			require.NoError(t, err)
			require.NoError(t, Validate(checked))
			request := map[string]any{"prompt": "fixture", "resolution": "1080P"}
			for _, document := range []Document{draft, normalized} {
				defaulted, _, _, _, err := ResolveUnified(document, sample.model, "video_generate", map[string]any{"prompt": "fixture"}, false)
				require.NoError(t, err)
				assert.Equal(t, sample.expected[0], defaulted["resolution"])
				input, _, _, unified, err := ResolveUnified(document, sample.model, "video_generate", request, false)
				require.NoError(t, err)
				require.True(t, unified)
				assert.Equal(t, "1080p", input["resolution"])
				assert.Equal(t, false, input["watermark"])
				assert.Equal(t, float64(0), input["seed"])
			}
			assert.Equal(t, "1080P", request["resolution"])
			after, err := common.Marshal(draft)
			require.NoError(t, err)
			assert.JSONEq(t, string(before), string(after))
			for _, invalid := range []string{"8K", "720 P"} {
				_, _, _, _, err := ResolveUnified(normalized, sample.model, "video_generate", map[string]any{"prompt": "fixture", "resolution": invalid}, false)
				require.Error(t, err)
			}
			if sample.model == "seedance-2.6-flash" || sample.model == "pixverse-v7" {
				_, _, _, _, err := ResolveUnified(normalized, sample.model, "video_generate", map[string]any{"prompt": "fixture", "resolution": "4K"}, false)
				require.Error(t, err)
			}
			if sample.model == "kling-4.5-preview" {
				for _, invalid := range []string{"720p", "720P"} {
					_, _, _, _, err := ResolveUnified(draft, sample.model, "video_generate", map[string]any{"prompt": "fixture", "resolution": invalid}, false)
					require.Error(t, err)
				}
			}
		})
	}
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
