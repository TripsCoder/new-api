package jsplugin

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/pkg/modelconfig"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFenglangOfficial26ParametersResolveAndBuildNativeRequest(t *testing.T) {
	source, err := os.ReadFile("../../../../testdata/legacy-plugins/fenglang-video/dist/fenglang_video.plugin.js")
	require.NoError(t, err)
	fixture, err := os.ReadFile("../../../../testdata/legacy-plugins/fenglang-video/fixture.json")
	require.NoError(t, err)
	report, err := pluginruntime.ReplayFixture(t.Context(), string(source), fixture)
	require.NoError(t, err)
	assert.Equal(t, report.Total, report.Passed)
	plugin, err := pluginruntime.CompilePlugin(string(source), pluginruntime.Options{})
	require.NoError(t, err)
	const name = "doubao-seedance-2-6-261215"
	var template string
	for id, definition := range plugin.Meta.ParameterInterfaces {
		if definition.(map[string]any)["path"] == "/api/v3/contents/generations/tasks" {
			template = id
		}
	}
	require.NotEmpty(t, template)
	contract, err := modelconfig.InterfaceContract("fenglang_video", template, name)
	require.NoError(t, err)
	raw, err := common.Marshal(contract["parameters"])
	require.NoError(t, err)
	parameters := map[string]modelconfig.Parameter{}
	require.NoError(t, common.Unmarshal(raw, &parameters))
	document := modelconfig.Empty("fenglang_video")
	document.Groups["official26"] = modelconfig.Group{Modes: map[string]modelconfig.Mode{"text_video": {
		Enabled: true, StrictMapping: true, Parameters: parameters,
		Protocol: &modelconfig.ProtocolBinding{TemplateModel: template, Confirmed: true},
	}}}
	document.Bindings[name] = map[string]modelconfig.Binding{"text_video": {GroupID: "official26"}}
	require.NoError(t, modelconfig.Validate(document))
	for _, tc := range []struct {
		name  string
		input map[string]any
		valid bool
	}{
		{"supplier optional fields omitted", map[string]any{"prompt": "Fixture", "resolution": "720p"}, true},
		{"explicit false and zero", map[string]any{"prompt": "Fixture", "seconds": 4, "resolution": "4k", "aspect_ratio": "16:9", "watermark": false, "priority": 0}, true},
		{"explicit positive duration", map[string]any{"prompt": "Fixture", "seconds": 4, "resolution": "720p", "aspect_ratio": "16:9"}, true},
		{"missing required resolution", map[string]any{"prompt": "Fixture"}, false},
		{"automatic duration rejected", map[string]any{"prompt": "Fixture", "seconds": -1, "resolution": "720p"}, false},
		{"adaptive ratio rejected", map[string]any{"prompt": "Fixture", "resolution": "720p", "aspect_ratio": "adaptive"}, false},
		{"zero duration rejected", map[string]any{"prompt": "Fixture", "seconds": 0, "resolution": "720p"}, false},
		{"short duration rejected", map[string]any{"prompt": "Fixture", "seconds": 3, "resolution": "720p"}, false},
		{"long duration rejected", map[string]any{"prompt": "Fixture", "seconds": 31, "resolution": "720p"}, false},
		{"unsupported resolution rejected", map[string]any{"prompt": "Fixture", "resolution": "480p"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input, _, _, unified, err := modelconfig.ResolveUnified(document, name, "video_generate", tc.input, false)
			if !tc.valid {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.True(t, unified)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
			request := map[string]any{"operation": "video_generate", "input": tc.input}
			scoped := document.WithInterfaces(plugin.Meta.ParameterInterfaces)
			prepared, err := scoped.PrepareRequest(name, request, false, false, plugin.Meta.Version)
			require.NoError(t, err)
			require.Equal(t, template, prepared.Body["protocolTemplate"])
			require.Equal(t, input, prepared.Input)
			preview, err := scoped.PrepareRequest(name, request, false, true, plugin.Meta.Version)
			require.NoError(t, err)
			require.Equal(t, prepared.Body, preview.Body)
			c.Set("task_request", prepared.Body)
			info := &relaycommon.RelayInfo{OriginModelName: name, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: name, ChannelBaseUrl: "https://supplier.example/open/v1", ApiKey: "fixture-only"}, TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
			adaptor := New(plugin)
			adaptor.Init(info)
			require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))
			facts, err := adaptor.ExtractUsageFactsValidated(c, info)
			require.NoError(t, err)
			assert.Greater(t, facts["tokens"].(float64), float64(0))
			body, err := adaptor.BuildRequestBody(c, info)
			require.NoError(t, err)
			wire, err := io.ReadAll(body)
			require.NoError(t, err)
			var decoded map[string]any
			require.NoError(t, common.Unmarshal(wire, &decoded))
			assert.Equal(t, name, decoded["model"])
			if tc.input["seconds"] == nil {
				assert.NotContains(t, decoded, "duration")
				assert.NotContains(t, decoded, "ratio")
			} else {
				assert.Equal(t, float64(tc.input["seconds"].(int)), decoded["duration"])
			}
			assert.Equal(t, tc.input["resolution"], decoded["resolution"])
			if tc.input["watermark"] != nil {
				assert.Equal(t, false, decoded["watermark"])
				assert.Equal(t, float64(0), decoded["priority"])
			}
			url, err := adaptor.BuildRequestURL(info)
			require.NoError(t, err)
			assert.Equal(t, "https://supplier.example/api/v3/contents/generations/tasks", url)
		})
	}
}

func TestFenglangOfficialTokenReservationAndPollingSettlement(t *testing.T) {
	source, err := os.ReadFile("../../../../testdata/legacy-plugins/fenglang-video/dist/fenglang_video.plugin.js")
	require.NoError(t, err)
	plugin, err := pluginruntime.CompilePlugin(string(source), pluginruntime.Options{})
	require.NoError(t, err)
	var template string
	for id, definition := range plugin.Meta.ParameterInterfaces {
		if definition.(map[string]any)["path"] == "/api/v3/contents/generations/tasks" {
			template = id
		}
	}
	require.NotEmpty(t, template)
	const name = "doubao-seedance-2-5-260628"
	schema, _ := plugin.Meta.UsageForModels(name)
	assert.Contains(t, schema, "tokens")
	assert.NotContains(t, schema, "seconds")
	const expression = `tier("fixture", u("tokens") * 2 / 1000000)`
	require.True(t, billing_setting.TaskExprCompatible(expression, schema))
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
	c.Set("task_request", map[string]any{"operation": "video_generate", "protocolTemplate": template, "input": map[string]any{"prompt": "Fixture", "seconds": 4, "resolution": "720p"}})
	info := &relaycommon.RelayInfo{OriginModelName: name, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: name, ChannelBaseUrl: "https://supplier.example/open/v1", ApiKey: "fixture-only"}, TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
	adaptor := New(plugin)
	adaptor.Init(info)
	require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))
	facts, err := adaptor.ExtractUsageFactsValidated(c, info)
	require.NoError(t, err)
	assert.Equal(t, float64(86400), facts["tokens"])
	state, err := common.Marshal(map[string]string{"protocolTemplate": template})
	require.NoError(t, err)
	task := &model.Task{TaskID: "task_fixture", Properties: model.Properties{OriginModelName: name, UpstreamModelName: name}, PrivateData: model.TaskPrivateData{UpstreamTaskID: "private_fixture", PluginState: state}}
	result, err := adaptor.ParseTaskResult(task, &http.Response{StatusCode: http.StatusOK, Header: make(http.Header)}, []byte(`{"status":"succeeded","content":{"video_url":"https://media.example/video.mp4"},"usage":{"total_tokens":1000,"completion_tokens":900}}`))
	require.NoError(t, err)
	assert.Equal(t, "SUCCESS", result.Status)
	assert.Equal(t, float64(1000), result.UsageFacts["tokens"])
	for key, value := range result.UsageFacts {
		facts[key] = value
	}
	assert.Equal(t, "720p", facts["resolution"])
	assert.Equal(t, "none", facts["video_input"])
	cost, _, err := billingexpr.RunExprWithRequest(expression, billingexpr.TokenParams{}, billingexpr.RequestInput{Usage: facts})
	require.NoError(t, err)
	assert.InDelta(t, .002, cost, 1e-12)
}

func TestFenglangResolutionUsageRunsSavedTieredExpression(t *testing.T) {
	source, err := os.ReadFile("../../../../testdata/legacy-plugins/fenglang-video/dist/fenglang_video.plugin.js")
	require.NoError(t, err)
	plugin, err := pluginruntime.CompilePlugin(string(source), pluginruntime.Options{})
	require.NoError(t, err)
	const expression = `lower(string(u("resolution"))) == "480p" ? tier("480p", 0.145 * u("seconds")) : lower(string(u("resolution"))) == "720p" ? tier("720p", 0.187 * u("seconds")) : nil`
	schema, _ := plugin.Meta.UsageForModels("seedance-2.0-mini")
	require.True(t, billing_setting.TaskExprCompatible(expression, schema))
	var template string
	for key, definition := range plugin.Meta.ParameterInterfaces {
		if definition.(map[string]any)["path"] == "/open/v1/videos" {
			template = key
		}
	}
	require.NotEmpty(t, template)
	for _, tc := range []struct {
		resolution string
		seconds    int
		unit       float64
	}{{"480p", 4, .145}, {"720p", 4, .187}, {"480p", 15, .145}, {"720p", 15, .187}} {
		t.Run(tc.resolution+" duration", func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
			c.Set("task_request", map[string]any{"operation": "video_generate", "protocolTemplate": template, "input": map[string]any{"prompt": "Fixture", "seconds": tc.seconds, "resolution": tc.resolution}})
			info := &relaycommon.RelayInfo{OriginModelName: "seedance-2.0-mini", ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "seedance-2.0-mini", ChannelBaseUrl: "https://supplier.example/open/v1", ApiKey: "fixture-only"}, TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
			adaptor := New(plugin)
			adaptor.Init(info)
			require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))
			facts, err := adaptor.ExtractUsageFactsValidated(c, info)
			require.NoError(t, err)
			require.Equal(t, tc.resolution, facts["resolution"])
			require.Equal(t, float64(tc.seconds), facts["seconds"])
			require.Equal(t, float64(1), facts["request_count"])
			cost, trace, err := billingexpr.RunExprWithRequest(expression, billingexpr.TokenParams{}, billingexpr.RequestInput{Usage: facts})
			require.NoError(t, err)
			require.InDelta(t, tc.unit*float64(tc.seconds), cost, 1e-12)
			require.Equal(t, tc.resolution, trace.MatchedTier)
			// Reproduce the old hook's missing dimension: it must fail, never bill zero.
			delete(facts, "resolution")
			_, _, err = billingexpr.RunExprWithRequest(expression, billingexpr.TokenParams{}, billingexpr.RequestInput{Usage: facts})
			require.Error(t, err)
		})
	}
}
