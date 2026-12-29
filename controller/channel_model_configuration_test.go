package controller

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	hostdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/pkg/modelconfig"
	taskplugin "github.com/QuantumNous/new-api/relay/channel/task/jsplugin"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestMonkeyapiImageChannelWorkflow(t *testing.T) {
	db := setupTaskPluginDiscoveryTestDB(t)
	allowPrivateTaskMediaTest(t)
	require.NoError(t, db.AutoMigrate(&model.TaskPlugin{}, &model.ChannelModelConfiguration{}, &model.Option{}))
	const provider, modelName, key = "monkeyapi_image", "gpt-image-1", "monkeyapi-fixture-key"
	source, err := os.ReadFile(filepath.Join("..", "plugin-sources", "monkeyapi-image", "dist", provider+".plugin.js"))
	require.NoError(t, err)
	plugin, err := jsplugin.DefaultRegistry.Register(string(source), jsplugin.Options{Key: provider})
	require.NoError(t, err)
	require.NoError(t, db.Create(&model.TaskPlugin{Key: provider, Version: plugin.Meta.Version, APIVersion: 1,
		Enabled: true, Active: true, Source: model.LongText(source), SourceHash: plugin.SourceSHA256}).Error)
	var largePNG, tinyPNG bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.NoCompression}
	require.NoError(t, encoder.Encode(&largePNG, image.NewNRGBA(image.Rect(0, 0, 640, 640))))
	require.NoError(t, png.Encode(&tinyPNG, image.NewNRGBA(image.Rect(0, 0, 1, 1))))
	encoded := base64.StdEncoding.EncodeToString(largePNG.Bytes())
	require.Greater(t, len(encoded), 1<<20)
	const imageURL = "https://cdn.example/monkeyapi.png"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer "+key, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/models":
			fmt.Fprint(w, `{"data":[{"id":"gpt-image-2"},{"id":"gpt-image-1.5"},{"id":"gpt-image-1"},{"id":"gpt-image-1-mini"},{"id":"dall-e-2"},{"id":"dall-e-3"},{"id":"unreviewed-model"}]}`)
		case "POST /v1/images/generations":
			assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
			var body map[string]any
			if assert.NoError(t, common.DecodeJson(r.Body, &body)) {
				assert.Equal(t, map[string]any{"model": modelName, "prompt": "生成图片", "n": float64(2),
					"size": "1024x1024", "quality": "high", "output_format": "png"}, body)
			}
			fmt.Fprintf(w, `{"created":1710000000,"data":[{"b64_json":%q,"revised_prompt":"A revised prompt"}]}`, encoded)
		case "POST /v1/images/edits":
			if !assert.NoError(t, r.ParseMultipartForm(2<<20)) {
				http.Error(w, "invalid multipart", http.StatusBadRequest)
				return
			}
			defer r.MultipartForm.RemoveAll()
			assert.Equal(t, map[string][]string{"model": {modelName}, "prompt": {"Edit these"}, "n": {"1"},
				"size": {"1024x1024"}, "quality": {"high"}, "output_format": {"png"}}, r.MultipartForm.Value)
			assert.Len(t, r.MultipartForm.File["image[]"], 2)
			assert.Len(t, r.MultipartForm.File["mask"], 1)
			for _, files := range r.MultipartForm.File {
				for _, header := range files {
					assert.Equal(t, "image/png", header.Header.Get("Content-Type"))
					file, openErr := header.Open()
					if assert.NoError(t, openErr) {
						data, readErr := io.ReadAll(file)
						file.Close()
						assert.NoError(t, readErr)
						assert.Equal(t, tinyPNG.Bytes(), data)
					}
				}
			}
			fmt.Fprintf(w, `{"data":[{"url":%q}]}`, imageURL)
		default:
			t.Errorf("unexpected mock upstream request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	baseURL := upstream.URL + "/v1"
	channel := &model.Channel{Type: constant.ChannelTypeTaskPlugin, Name: "Monkeyapi fixture", Key: key,
		BaseURL: &baseURL, Group: "default", Status: common.ChannelStatusManuallyDisabled}
	channel.SetSetting(dto.ChannelSettings{TaskPluginKey: provider})
	require.NoError(t, db.Create(channel).Error)
	call := func(handler gin.HandlerFunc, method, path string, payload []byte) *httptest.ResponseRecorder {
		t.Helper()
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Params = gin.Params{{Key: "id", Value: fmt.Sprint(channel.Id)}}
		c.Set("id", 1)
		c.Request = httptest.NewRequest(method, path, bytes.NewReader(payload))
		c.Request.Header.Set("Content-Type", "application/json")
		handler(c)
		assert.NotContains(t, recorder.Body.String(), key)
		return recorder
	}
	listed := call(FetchUpstreamModels, http.MethodGet, "/api/channel/fetch_models/1", nil)
	var discovered struct {
		Success   bool
		Discovery struct {
			Source string
			Models []struct {
				ID      string
				Adapted bool
			}
		}
	}
	require.NoError(t, common.Unmarshal(listed.Body.Bytes(), &discovered))
	require.True(t, discovered.Success, listed.Body.String())
	assert.Equal(t, "upstream", discovered.Discovery.Source)
	var adapted []string
	for _, item := range discovered.Discovery.Models {
		if item.Adapted {
			adapted = append(adapted, item.ID)
		}
	}
	assert.ElementsMatch(t, []string{"gpt-image-2", "gpt-image-1.5", modelName, "gpt-image-1-mini", "dall-e-2", "dall-e-3"}, adapted)

	const configPath = "/api/channel/1/model-configuration"
	payload, err := os.ReadFile(filepath.Join("testdata", "monkeyapi_image_ui_save.json"))
	require.NoError(t, err)
	saved := call(SaveChannelModelConfiguration, http.MethodPut, configPath, payload)
	require.Contains(t, saved.Body.String(), `"success":true`)
	reopened := call(GetChannelModelConfiguration, http.MethodGet, configPath, nil)
	var readback struct {
		Success bool
		Data    struct {
			Configuration modelconfig.Document
			ChannelModels string
		}
	}
	require.NoError(t, common.Unmarshal(reopened.Body.Bytes(), &readback))
	require.True(t, readback.Success)
	assert.Equal(t, modelName, readback.Data.ChannelModels)
	assert.Equal(t, int64(1), readback.Data.Configuration.Revision)
	bindings := readback.Data.Configuration.Bindings[modelName]
	require.Len(t, bindings, 2)
	for _, binding := range bindings {
		require.NotNil(t, binding.Protocol)
		assert.True(t, binding.Protocol.Confirmed)
		require.NotNil(t, binding.Parameters["prompt"].Required)
		assert.True(t, *binding.Parameters["prompt"].Required)
		assert.Equal(t, true, binding.Parameters["model"].Definition["serverGenerated"])
		assert.Equal(t, "high", binding.Input["quality"])
		assert.Nil(t, binding.Billing)
		assert.Nil(t, binding.Pricing)
		require.NotNil(t, binding.Cost)
		assert.Nil(t, binding.Cost.Amount)
		for _, field := range []string{"n", "size", "quality"} {
			assert.Equal(t, field, binding.Mapping[field])
		}
	}
	assert.Contains(t, bindings["edit_image"].Parameters, "images")
	assert.Contains(t, bindings["edit_image"].Parameters, "mask")
	assert.NotContains(t, bindings["text_image"].Parameters, "images")
	var rejected channelConfigurationSave
	require.NoError(t, common.Unmarshal(payload, &rejected))
	rejected.ExpectedRevision, rejected.ExpectedModels, rejected.AddModels = 1, modelName, nil
	delete(rejected.Configuration.Bindings[modelName]["text_image"].Parameters, "prompt")
	rejectedBody, err := common.Marshal(rejected)
	require.NoError(t, err)
	failed := call(SaveChannelModelConfiguration, http.MethodPut, configPath, rejectedBody)
	assert.Contains(t, failed.Body.String(), `"success":false`)
	assert.Contains(t, failed.Body.String(), "prompt")
	rechecked := call(GetChannelModelConfiguration, http.MethodGet, configPath, nil)
	assert.JSONEq(t, reopened.Body.String(), rechecked.Body.String())
	var ability model.Ability
	require.NoError(t, db.Where("channel_id = ?", channel.Id).First(&ability).Error)
	assert.Equal(t, modelName, ability.Model)
	assert.False(t, ability.Enabled)

	generation := jsplugin.DefaultRegistry.Generation()
	for _, name := range []string{modelName, "gpt-image-2"} {
		_, registeredGlobally := generation.GetByModel(name)
		assert.False(t, registeredGlobally, name)
		_, claimed := generation.LookupEndpoint(http.MethodPost, "/v1/images/generations", name)
		assert.False(t, claimed, name)
	}
	disabledRouter := gin.New()
	disabledRouter.POST("/v1/images/generations", middleware.PinTaskPluginEndpoint(), func(c *gin.Context) {
		_, pinned := c.Get(jsplugin.ContextKeyPinnedEndpoint)
		assert.False(t, pinned, "disabled Monkeyapi channel must leave ordinary image routing available")
		c.Status(http.StatusNoContent)
	})
	disabledRequest := httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader(`{"model":"gpt-image-1","prompt":"probe"}`))
	disabledRequest.Header.Set("Content-Type", "application/json")
	disabledResponse := httptest.NewRecorder()
	disabledRouter.ServeHTTP(disabledResponse, disabledRequest)
	require.Equal(t, http.StatusNoContent, disabledResponse.Code, disabledResponse.Body.String())
	// Enable only the isolated fixture to exercise routing through its saved interfaces.
	require.NoError(t, db.Model(channel).Update("status", common.ChannelStatusEnabled).Error)

	formBytes := &bytes.Buffer{}
	form := multipart.NewWriter(formBytes)
	for field, value := range map[string]string{"model": modelName, "prompt": "Edit these", "n": "1", "size": "1024x1024"} {
		require.NoError(t, form.WriteField(field, value))
	}
	for _, field := range []string{"image[]", "image[]", "mask"} {
		part, err := form.CreatePart(textproto.MIMEHeader{
			"Content-Disposition": {fmt.Sprintf(`form-data; name=%q; filename="source.png"`, field)},
			"Content-Type":        {"image/png"},
		})
		require.NoError(t, err)
		_, err = part.Write(tinyPNG.Bytes())
		require.NoError(t, err)
	}
	require.NoError(t, form.Close())
	for _, test := range []struct {
		path, contentType string
		body              []byte
		want              map[string]any
		wantN             int
	}{
		{"/v1/images/generations", "application/json", []byte(`{"model":"gpt-image-1","prompt":"生成图片","n":2,"size":"1024x1024"}`),
			map[string]any{"b64_json": encoded, "revised_prompt": "A revised prompt"}, 2},
		{"/v1/images/edits", form.FormDataContentType(), formBytes.Bytes(), map[string]any{"url": imageURL}, 1},
	} {
		t.Run(test.path, func(t *testing.T) {
			router := gin.New()
			router.POST(test.path, middleware.PinTaskPluginEndpoint(), middleware.PrepareTaskPluginEndpoint(), func(c *gin.Context) {
				pinned, ok := c.MustGet(jsplugin.ContextKeyPinnedEndpoint).(jsplugin.PinnedEndpoint)
				require.True(t, ok)
				require.Same(t, plugin, pinned.Plugin)
				require.True(t, pinned.Candidates[0].ConfigurationBound)
				deps := pluginProtocolTestDeps()
				deps.downloadImage = func(string) (string, string, error) {
					t.Error("unexpected image download")
					return "", "", fmt.Errorf("network calls are disabled in this fixture")
				}
				// The fixture has no price. Exercise the actual
				// decoder, submit adaptor and response presenter without charging.
				deps.submit = func(c *gin.Context, info *relaycommon.RelayInfo) (*taskSubmissionOutcome, *hostdto.TaskError) {
					info.ChannelMeta = &relaycommon.ChannelMeta{ChannelType: channel.Type, ChannelId: channel.Id,
						ChannelBaseUrl: baseURL, ApiKey: key, UpstreamModelName: modelName, ChannelSetting: channel.GetSetting()}
					adaptor := taskplugin.New(plugin)
					adaptor.Init(info)
					require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))
					facts, err := adaptor.ExtractUsageFactsValidated(c, info)
					require.NoError(t, err)
					assert.EqualValues(t, test.wantN, facts["image_count"])
					body, err := adaptor.BuildRequestBody(c, info)
					require.NoError(t, err)
					response, err := adaptor.DoRequest(c, info, body)
					require.NoError(t, err)
					defer response.Body.Close()
					result, taskErr := adaptor.ParseResponse(c, response, info)
					if taskErr != nil {
						return nil, taskErr
					}
					require.NotNil(t, result.Immediate)
					assert.Equal(t, model.TaskStatusSuccess, result.Immediate.Status)
					assert.EqualValues(t, 1, result.Immediate.UsageFacts["image_count"])
					return &taskSubmissionOutcome{Task: &model.Task{TaskID: "task_monkeyapi_fixture", Platform: constant.TaskPlatform(provider),
						Status: model.TaskStatusSuccess, Data: result.TaskData, SubmitTime: 1710000000}}, nil
				}
				serveTaskPluginImageProtocol(c, pinned, deps)
			})
			request := httptest.NewRequest(http.MethodPost, test.path, bytes.NewReader(test.body))
			request.Header.Set("Content-Type", test.contentType)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			var imageResponse struct {
				Created int64
				Data    []map[string]any
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &imageResponse))
			assert.Equal(t, int64(1710000000), imageResponse.Created)
			assert.Equal(t, []map[string]any{test.want}, imageResponse.Data)
		})
	}
}

func TestMonkeyapiUpscaleConfiguration(t *testing.T) {
	db := setupTaskPluginDiscoveryTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.TaskPlugin{}, &model.ChannelModelConfiguration{}, &model.Option{}))
	const provider = "monkeyapi_image"
	const sample = "gpt-image-2.6-flare-超分"
	models := []string{"gpt-image-2-超分", "gpt-image-2.5-超分", "gpt-image-2.5-flare-超分", "gpt-image-2.5-sunburst-超分",
		"gpt-image-2.6-超分", sample, "gpt-image-2.6-sunburst-超分"}
	source, err := os.ReadFile(filepath.Join("..", "plugin-sources", "monkeyapi-image", "dist", provider+".plugin.js"))
	require.NoError(t, err)
	plugin, err := jsplugin.DefaultRegistry.Register(string(source), jsplugin.Options{Key: provider})
	require.NoError(t, err)
	require.NoError(t, db.Create(&model.TaskPlugin{Key: provider, Version: plugin.Meta.Version, APIVersion: 1,
		Enabled: true, Active: true, Source: model.LongText(source), SourceHash: plugin.SourceSHA256}).Error)
	baseURL := "https://image-provider.invalid"
	channel := &model.Channel{Type: constant.ChannelTypeTaskPlugin, Name: "Monkeyapi discovery fixture", Key: "fixture-key",
		BaseURL: &baseURL, Group: "default", Status: common.ChannelStatusManuallyDisabled}
	channel.SetSetting(dto.ChannelSettings{TaskPluginKey: provider})
	require.NoError(t, db.Create(channel).Error)
	for _, name := range models {
		assert.True(t, taskPluginAdaptsChannelModel(channel, plugin.Meta, name), name)
	}
	assert.False(t, taskPluginAdaptsChannelModel(channel, plugin.Meta, "gpt-image-2.7-超分"))

	const configPath = "/api/channel/1/model-configuration"
	call := func(handler gin.HandlerFunc, method, path string, payload any) []byte {
		t.Helper()
		raw, err := common.Marshal(payload)
		require.NoError(t, err)
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Params = gin.Params{{Key: "id", Value: fmt.Sprint(channel.Id)}}
		c.Set("id", 1)
		c.Request = httptest.NewRequest(method, path, bytes.NewReader(raw))
		c.Request.Header.Set("Content-Type", "application/json")
		handler(c)
		return recorder.Body.Bytes()
	}

	payload, err := os.ReadFile(filepath.Join("testdata", "monkeyapi_upscale_ui_save.json"))
	require.NoError(t, err)
	var request channelConfigurationSave
	require.NoError(t, common.Unmarshal(payload, &request))
	binding := request.Configuration.Bindings[sample]
	require.Len(t, binding, 1)
	request.AddModels = models
	for _, name := range models {
		request.Configuration.Bindings[name] = binding
	}
	saved := call(SaveChannelModelConfiguration, http.MethodPut, configPath, request)
	require.Contains(t, string(saved), `"success":true`)
	var response struct {
		Success bool
		Data    struct {
			Configuration modelconfig.Document
			ChannelModels string
		}
	}
	reopened := call(GetChannelModelConfiguration, http.MethodGet, configPath, nil)
	require.NoError(t, common.Unmarshal(reopened, &response))
	require.True(t, response.Success, string(reopened))
	assert.Equal(t, int64(1), response.Data.Configuration.Revision)
	assert.ElementsMatch(t, models, strings.Split(response.Data.ChannelModels, ","))
	var routes []model.Ability
	require.NoError(t, db.Where("channel_id = ?", channel.Id).Find(&routes).Error)
	require.Len(t, routes, len(models))
	for _, route := range routes {
		assert.False(t, route.Enabled)
	}
	for _, name := range models {
		config := response.Data.Configuration
		require.Len(t, config.Bindings[name], 1)
		saved := config.Bindings[name]["text_image"]
		require.NotNil(t, saved.Protocol)
		require.True(t, saved.Protocol.Confirmed)
		assert.Nil(t, saved.Billing)
		assert.Nil(t, saved.Pricing)
		check := gin.H{"configuration": config, "model": name, "mode": "text_image", "input": gin.H{"prompt": "图片测试"}}
		raw := call(CheckChannelModelConfiguration, http.MethodPost, configPath+"/check", check)
		require.Contains(t, string(raw), `"actualCall":false`, name)
		var checked struct {
			Data struct {
				Request struct {
					URL  string
					Body map[string]any
				}
			}
		}
		require.NoError(t, common.Unmarshal(raw, &checked))
		assert.Equal(t, baseURL+"/v1/images/generations", checked.Data.Request.URL)
		assert.Equal(t, map[string]any{"model": name, "prompt": "图片测试"}, checked.Data.Request.Body)
	}
}

func TestXiaoxiaoVideoChannelWorkflow(t *testing.T) {
	for _, test := range []struct{ model, fixture, primaryMode string }{
		{"h3-video", "xiaoxiao_video_ui_save.json", "text_video"},
		{"h3-video-flex", "xiaoxiao_video_ui_save.json", "text_video"},
		{"h3-video-prism", "xiaoxiao_video_ui_save.json", "text_video"},
		{"h3-video-frames", "xiaoxiao_video_frames_ui_save.json", "frames"},
		{"H3满血版", "xiaoxiao_unified_video_ui_save.json", "text_video"},
		{"magi-2", "xiaoxiao_unified_video_ui_save.json", "text_video"},
	} {
		t.Run(test.model, func(t *testing.T) {
			testXiaoxiaoVideoChannelWorkflow(t, test.model, test.fixture, test.primaryMode)
		})
	}
}

func testXiaoxiaoVideoChannelWorkflow(t *testing.T, modelName, fixture, primaryMode string) {
	unified := modelName == "H3满血版" || modelName == "magi-2"
	db := setupTaskPluginDiscoveryTestDB(t)
	allowPrivateTaskMediaTest(t)
	require.NoError(t, db.AutoMigrate(&model.Task{}, &model.TaskPlugin{}, &model.ChannelModelConfiguration{}, &model.Option{}))
	const provider, fixtureKey, upstreamID = "xiaoxiao_video", "fixture-key", "task_xiaoxiao_upstream"
	const firstFrame, lastFrame = "https://media.example/first.png", "https://media.example/last.png"
	const imageRef, videoRef, audioRef = "https://media.example/ref.png", "https://media.example/ref.mp4", "https://media.example/ref.mp3"
	source, err := os.ReadFile(filepath.Join("..", "plugin-sources", "xiaoxiao-video", "dist", provider+".plugin.js"))
	require.NoError(t, err)
	plugin, err := jsplugin.DefaultRegistry.Register(string(source), jsplugin.Options{Key: provider})
	require.NoError(t, err)
	require.NoError(t, db.Create(&model.TaskPlugin{Key: provider, Version: plugin.Meta.Version, APIVersion: 1,
		Enabled: true, Active: true, Source: model.LongText(source), SourceHash: plugin.SourceSHA256}).Error)
	clip, err := os.ReadFile(filepath.Join("testdata", "xiaoxiao_video_sample.mp4"))
	require.NoError(t, err)
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/result.mp4", r.URL.Path)
		assert.Empty(t, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(clip)
	}))
	defer cdn.Close()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer "+fixtureKey, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/models":
			fmt.Fprint(w, `{"data":[{"id":"h3-video"},{"id":"h3-video-flex"},{"id":"h3-video-prism"},{"id":"h3-video-frames"},{"id":"H3满血版"},{"id":"magi-2"},{"id":"gpt-image-2c"}]}`)
		case "POST /v1/videos":
			var body map[string]any
			if assert.NoError(t, common.DecodeJson(r.Body, &body)) {
				imageField := "input_reference"
				if unified {
					imageField = "images"
				}
				assert.Equal(t, map[string]any{
					"model": modelName, "prompt": "Test clip", "duration": float64(6), "resolution": "720p", "output_count": float64(1),
					"aspect_ratio": "16:9", "generate_audio": false, imageField: []any{imageRef}, "reference_video": videoRef,
					"reference_audio": audioRef, "first_frame": firstFrame, "last_frame": lastFrame,
				}, body)
			}
			w.WriteHeader(http.StatusAccepted)
			fmt.Fprintf(w, `{"id":%q,"status":"queued"}`, upstreamID)
		case "GET /v1/videos/" + upstreamID:
			urlField := "url"
			if unified {
				urlField = "video_url"
			}
			fmt.Fprintf(w, `{"id":%q,"status":"completed",%q:%q}`, upstreamID, urlField, cdn.URL+"/result.mp4")
		default:
			t.Errorf("unexpected upstream request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	channel := &model.Channel{Type: constant.ChannelTypeTaskPlugin, Name: "Fixture", Key: fixtureKey, BaseURL: &upstream.URL,
		Group: "default", Status: common.ChannelStatusManuallyDisabled}
	channel.SetSetting(dto.ChannelSettings{TaskPluginKey: provider})
	require.NoError(t, db.Create(channel).Error)
	call := func(handler gin.HandlerFunc, method, path string, data []byte) *httptest.ResponseRecorder {
		t.Helper()
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Params = gin.Params{{Key: "id", Value: fmt.Sprint(channel.Id)}}
		c.Set("id", 1)
		c.Request = httptest.NewRequest(method, path, bytes.NewReader(data))
		c.Request.Header.Set("Content-Type", "application/json")
		handler(c)
		assert.NotContains(t, recorder.Body.String(), fixtureKey)
		return recorder
	}
	listed := call(FetchUpstreamModels, http.MethodGet, "/api/channel/fetch_models/1", nil)
	var discovered struct {
		Success   bool `json:"success"`
		Discovery struct {
			Source string `json:"source"`
			Models []struct {
				ID      string `json:"id"`
				Adapted bool   `json:"adapted"`
			} `json:"models"`
		} `json:"discovery"`
	}
	require.NoError(t, common.Unmarshal(listed.Body.Bytes(), &discovered))
	require.True(t, discovered.Success, listed.Body.String())
	assert.Equal(t, "upstream", discovered.Discovery.Source)
	var adapted []string
	for _, item := range discovered.Discovery.Models {
		if item.Adapted {
			adapted = append(adapted, item.ID)
		}
	}
	assert.ElementsMatch(t, []string{"h3-video", "h3-video-flex", "h3-video-prism", "h3-video-frames", "H3满血版", "magi-2"}, adapted)

	const configPath = "/api/channel/1/model-configuration"
	payload, err := os.ReadFile(filepath.Join("testdata", fixture))
	require.NoError(t, err)
	if modelName == "h3-video-flex" || modelName == "h3-video-prism" || modelName == "magi-2" {
		// The UI test checks that all three non-Frames models emit the same
		// save payload apart from their exact model ID.
		var envelope channelConfigurationSave
		require.NoError(t, common.Unmarshal(payload, &envelope))
		envelope.AddModels = []string{modelName}
		fixtureModel := "h3-video"
		if unified {
			fixtureModel = "H3满血版"
		}
		envelope.Configuration.Bindings[modelName] = envelope.Configuration.Bindings[fixtureModel]
		delete(envelope.Configuration.Bindings, fixtureModel)
		payload, err = common.Marshal(envelope)
		require.NoError(t, err)
	}
	saved := call(SaveChannelModelConfiguration, http.MethodPut, configPath, payload)
	require.Contains(t, saved.Body.String(), `"success":true`)
	reopened := call(GetChannelModelConfiguration, http.MethodGet, configPath, nil)
	var response struct {
		Success bool `json:"success"`
		Data    struct {
			Configuration modelconfig.Document `json:"configuration"`
			ChannelModels string               `json:"channelModels"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(reopened.Body.Bytes(), &response))
	require.True(t, response.Success, reopened.Body.String())
	readback := response.Data.Configuration
	assert.Equal(t, int64(1), readback.Revision)
	assert.Equal(t, modelName, response.Data.ChannelModels)
	assert.Equal(t, "720p", readback.Groups["dialog-0"].Modes[primaryMode].Input["resolution"])
	assert.Equal(t, `2 * u("seconds")`, readback.Bindings[modelName][primaryMode].Billing.Expression)
	var route model.Ability
	require.NoError(t, db.Where("channel_id = ?", channel.Id).First(&route).Error)
	assert.Equal(t, modelName, route.Model)
	assert.False(t, route.Enabled)
	input := map[string]any{
		"prompt": "Test clip", "duration": 6, "aspect_ratio": "16:9", "generate_audio": false,
		"images": []string{imageRef}, "videos": []string{videoRef}, "audios": []string{audioRef},
		"start_image_url": firstFrame, "end_image_url": lastFrame,
	}
	check, err := common.Marshal(gin.H{"configuration": readback, "model": modelName, "mode": "frames", "input": input})
	require.NoError(t, err)
	checked := call(CheckChannelModelConfiguration, http.MethodPost, configPath+"/check", check)
	require.Contains(t, checked.Body.String(), `"actualCall":false`)
	assert.Contains(t, checked.Body.String(), `"duration":6`)
	assert.Contains(t, checked.Body.String(), `"generate_audio":false`)
	for _, reference := range []string{firstFrame, lastFrame, imageRef, videoRef, audioRef} {
		assert.Contains(t, checked.Body.String(), reference)
	}
	if modelName == "h3-video-frames" {
		require.Len(t, readback.Bindings[modelName], 1)
		capabilities := readback.Bindings[modelName]["frames"].Capabilities
		require.NotNil(t, capabilities)
		assert.True(t, capabilities.Images && capabilities.Videos && capabilities.Audios)
		withoutAudio := readback
		withoutAudio.Bindings = maps.Clone(readback.Bindings)
		withoutAudio.Bindings[modelName] = maps.Clone(readback.Bindings[modelName])
		binding := withoutAudio.Bindings[modelName]["frames"]
		limits := *binding.Capabilities
		limits.Audios = false
		binding.Capabilities = &limits
		withoutAudio.Bindings[modelName]["frames"] = binding
		check, err := common.Marshal(gin.H{"configuration": withoutAudio, "model": modelName, "mode": "frames", "input": input})
		require.NoError(t, err)
		filtered := call(CheckChannelModelConfiguration, http.MethodPost, configPath+"/check", check)
		require.Contains(t, filtered.Body.String(), `"actualCall":false`)
		assert.NotContains(t, filtered.Body.String(), audioRef)
		assert.Contains(t, filtered.Body.String(), videoRef)
		for _, sample := range []struct {
			seconds int
			tail    string
			want    string
		}{
			{seconds: 15, tail: lastFrame, want: `"actualCall":false`},
			{seconds: 16, tail: lastFrame, want: "seconds"},
			{seconds: 3, tail: lastFrame, want: "seconds"},
			{seconds: 15, want: "h3-video-frames 至少需要 first_frame 或 last_frame"},
		} {
			referenceInput := maps.Clone(input)
			referenceInput["duration"] = sample.seconds
			delete(referenceInput, "start_image_url")
			delete(referenceInput, "end_image_url")
			if sample.tail != "" {
				referenceInput["end_image_url"] = sample.tail
			}
			check, err := common.Marshal(gin.H{"configuration": readback, "model": modelName, "mode": "frames", "input": referenceInput})
			require.NoError(t, err)
			checked := call(CheckChannelModelConfiguration, http.MethodPost, configPath+"/check", check)
			if sample.want != `"actualCall":false` {
				assert.Contains(t, checked.Body.String(), `"success":false`)
			}
			assert.Contains(t, checked.Body.String(), sample.want)
		}
	}

	// Use the runtime adaptor against the same saved channel, then the actual artifact handler.
	adaptor := taskplugin.New(plugin)
	info := &relaycommon.RelayInfo{OriginModelName: modelName, ChannelMeta: &relaycommon.ChannelMeta{
		ChannelType: channel.Type, ChannelId: channel.Id, ChannelBaseUrl: upstream.URL, ApiKey: fixtureKey,
		UpstreamModelName: modelName, ChannelSetting: channel.GetSetting(),
	}, TaskRelayInfo: &relaycommon.TaskRelayInfo{Action: "video_generate"}}
	adaptor.Init(info)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
	ctx.Request.Header.Set("Content-Type", "application/json")
	var intent struct {
		RequestBody map[string]any `json:"requestBody"`
	}
	require.NoError(t, plugin.Engine.CallPathInto(t.Context(), &intent, "protocols", []string{"openai_video", "decodeRequest"}, gin.H{
		"model": modelName, "body": gin.H{"kind": "json", "value": input},
	}))
	ctx.Set("task_request", intent.RequestBody)
	require.Nil(t, adaptor.ValidateRequestAndSetAction(ctx, info))
	requestBody, err := adaptor.BuildRequestBody(ctx, info)
	require.NoError(t, err)
	upstreamResponse, err := adaptor.DoRequest(ctx, info, requestBody)
	require.NoError(t, err)
	defer upstreamResponse.Body.Close()
	submitted, relayError := adaptor.ParseResponse(ctx, upstreamResponse, info)
	require.Nil(t, relayError)
	require.Equal(t, upstreamID, submitted.UpstreamTaskID)
	facts, err := adaptor.ExtractUsageFactsValidated(ctx, info)
	require.NoError(t, err)
	assert.EqualValues(t, 6, facts["seconds"])
	assert.EqualValues(t, 6, facts["billable_seconds"])
	assert.Equal(t, "720p", facts["resolution"])

	owner := model.User{Id: 11, Username: "xiaoxiao-fixture", Status: common.UserStatusEnabled, Group: "default"}
	require.NoError(t, db.Create(&owner).Error)
	task := &model.Task{TaskID: "task_xiaoxiao_fixture", UserId: owner.Id, ChannelId: channel.Id, Platform: constant.TaskPlatform(provider),
		Action: "video_generate", Status: model.TaskStatusQueued, Data: submitted.TaskData, SubmitTime: common.GetTimestamp(),
		Properties: model.Properties{OriginModelName: modelName, UpstreamModelName: modelName},
		PrivateData: model.TaskPrivateData{UpstreamTaskID: upstreamID, Key: fixtureKey, Execution: &model.TaskExecutionSnapshot{
			TaskPlugin: &model.TaskPluginSnapshot{Key: provider, Version: plugin.Meta.Version, APIVersion: 1, SourceSHA256: plugin.SourceSHA256},
		}},
	}
	require.NoError(t, db.Create(task).Error)
	oldGetter := service.GetTaskAdaptorFunc
	service.GetTaskAdaptorFunc = func(constant.TaskPlatform) service.TaskPollingAdaptor { return taskplugin.New(plugin) }
	t.Cleanup(func() { service.GetTaskAdaptorFunc = oldGetter })
	require.NoError(t, service.UpdateVideoTasks(t.Context(), task.Platform,
		map[int][]string{channel.Id: {upstreamID}}, map[string]*model.Task{upstreamID: task}))
	require.NoError(t, db.First(task, task.ID).Error)
	require.Equal(t, model.TaskStatus(model.TaskStatusSuccess), task.Status)
	content := httptest.NewRecorder()
	artifactCtx, _ := gin.CreateTestContext(content)
	artifactCtx.Set(middleware.TaskArtifactAccessContextKey, true)
	artifactCtx.Params = gin.Params{{Key: "key", Value: task.TaskID}, {Key: "artifact_key", Value: "video"}}
	artifactCtx.Request = httptest.NewRequest(http.MethodGet, "/v1/tasks/"+task.TaskID+"/artifacts/video/content", nil)
	TaskArtifactContent(artifactCtx)
	require.Equal(t, http.StatusOK, content.Code, content.Body.String())
	assert.Equal(t, "video/mp4", content.Header().Get("Content-Type"))
	download := filepath.Join(t.TempDir(), "result.mp4")
	require.NoError(t, os.WriteFile(download, content.Body.Bytes(), 0600))
	stored, err := os.ReadFile(download)
	require.NoError(t, err)
	assert.Equal(t, clip, stored)
}

func TestJianweiVideoChannelWorkflow(t *testing.T) {
	db := setupTaskPluginDiscoveryTestDB(t)
	tlsVerify := common.TLSInsecureSkipVerify
	common.TLSInsecureSkipVerify = true
	t.Cleanup(func() {
		common.TLSInsecureSkipVerify = tlsVerify
		service.InitHttpClient()
	})
	allowPrivateTaskMediaTest(t)
	require.NoError(t, db.AutoMigrate(&model.Task{}, &model.TaskPlugin{}, &model.ChannelModelConfiguration{}, &model.Option{}))
	const provider, name, key = "jianwei_video", "seedance_v2.5", "jianwei-fixture-key"
	const upstreamID, taskID = "vid_jianwei_fixture", "task_jianwei_fixture"
	const imageRef, videoRef, audioRef = "https://media.example/i.png?sig=example", "https://media.example/v.mp4", "https://media.example/a.mp3"
	source, err := os.ReadFile(filepath.Join("..", "plugin-sources", "jianwei-video", "dist", provider+".plugin.js"))
	require.NoError(t, err)
	plugin, err := jsplugin.DefaultRegistry.Register(string(source), jsplugin.Options{Key: provider})
	require.NoError(t, err)
	require.NoError(t, db.Create(&model.TaskPlugin{Key: provider, Version: plugin.Meta.Version, APIVersion: 1,
		Enabled: true, Active: true, Source: model.LongText(source), SourceHash: plugin.SourceSHA256}).Error)
	clip, err := os.ReadFile(filepath.Join("testdata", "xiaoxiao_video_sample.mp4"))
	require.NoError(t, err)
	cdn := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Empty(t, r.Header.Get("Authorization"))
		if r.URL.Path == "/download" {
			http.Redirect(w, r, "/result.mp4?signature=fresh", http.StatusFound)
			return
		}
		assert.Equal(t, "/result.mp4", r.URL.Path)
		assert.Equal(t, "fresh", r.URL.Query().Get("signature"))
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(clip)
	}))
	defer cdn.Close()

	var submittedKeys []string
	polls := 0
	wantBody := map[string]any{"model": name, "prompt": "参考@图片1和@视频1", "seconds": float64(10),
		"ratio": "16:9", "resolution": "1080p", "face_privacy": false, "billing_mode": "per_video", "max_cost": float64(0),
		"files": []any{map[string]any{"url": imageRef}, map[string]any{"url": videoRef}, map[string]any{"url": audioRef}}}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer "+key, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/models":
			fmt.Fprint(w, `{"data":[{"id":"seedance_v2.5","default_seconds":30,"resolutions":["720p","1080p"],"supported_seconds":[10,30],"prices":{"1080p":{"per_video":2,"per_second":null}}},{"id":"seedance_v2.5_full"},{"id":"seedance_v2.0_fast"},{"id":"fh-magi2"},{"id":"vm-magi2"},{"id":"unreviewed-video"}]}`)
		case "POST /v1/videos":
			submittedKeys = append(submittedKeys, r.Header.Get("Idempotency-Key"))
			assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
			var body map[string]any
			if assert.NoError(t, common.DecodeJson(r.Body, &body)) {
				assert.Equal(t, wantBody, body)
			}
			w.WriteHeader(http.StatusAccepted)
			fmt.Fprintf(w, `{"id":%q,"status":"processing","requested_seconds":10}`, upstreamID)
		case "GET /v1/videos/" + upstreamID:
			polls++
			switch polls {
			case 1:
				fmt.Fprintf(w, `{"id":%q,"status":"processing"}`, upstreamID)
			case 2:
				fmt.Fprintf(w, `{"id":%q,"status":"completed","seconds":8,"content_url":%q}`, upstreamID, cdn.URL+"/result.mp4?signature=stale")
			default:
				fmt.Fprintf(w, `{"id":%q,"status":"completed","seconds":8,"content_url":%q}`, upstreamID, cdn.URL+"/download")
			}
		default:
			t.Errorf("unexpected upstream request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	channel := &model.Channel{Type: constant.ChannelTypeTaskPlugin, Name: "Jianwei fixture", Key: key, BaseURL: &upstream.URL,
		Group: "default", Status: common.ChannelStatusManuallyDisabled}
	channel.SetSetting(dto.ChannelSettings{TaskPluginKey: provider})
	require.NoError(t, db.Create(channel).Error)
	call := func(handler gin.HandlerFunc, method, path string, payload []byte) []byte {
		t.Helper()
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Params = gin.Params{{Key: "id", Value: fmt.Sprint(channel.Id)}}
		c.Set("id", 1)
		c.Request = httptest.NewRequest(method, path, bytes.NewReader(payload))
		c.Request.Header.Set("Content-Type", "application/json")
		handler(c)
		assert.NotContains(t, recorder.Body.String(), key)
		return recorder.Body.Bytes()
	}
	var discovery struct {
		Success   bool `json:"success"`
		Discovery struct {
			Source string `json:"source"`
			Models []struct {
				ID      string `json:"id"`
				Adapted bool   `json:"adapted"`
			} `json:"models"`
		} `json:"discovery"`
	}
	listed := call(FetchUpstreamModels, http.MethodGet, "/api/channel/fetch_models/1", nil)
	require.NoError(t, common.Unmarshal(listed, &discovery))
	require.True(t, discovery.Success, string(listed))
	assert.Equal(t, "upstream", discovery.Discovery.Source)
	require.Len(t, discovery.Discovery.Models, 6)
	for _, item := range discovery.Discovery.Models {
		assert.Equal(t, item.ID != "unreviewed-video", item.Adapted, item.ID)
	}
	const configPath = "/api/channel/1/model-configuration"
	payload, err := os.ReadFile(filepath.Join("testdata", "jianwei_video_ui_save.json"))
	require.NoError(t, err)
	require.Contains(t, string(call(SaveChannelModelConfiguration, http.MethodPut, configPath, payload)), `"success":true`)
	var configuration struct {
		Success bool `json:"success"`
		Data    struct {
			Configuration modelconfig.Document `json:"configuration"`
			ChannelModels string               `json:"channelModels"`
		} `json:"data"`
	}
	reopened := call(GetChannelModelConfiguration, http.MethodGet, configPath, nil)
	require.NoError(t, common.Unmarshal(reopened, &configuration))
	require.True(t, configuration.Success, string(reopened))
	readback := configuration.Data.Configuration
	assert.Equal(t, int64(1), readback.Revision)
	assert.Equal(t, name, configuration.Data.ChannelModels)
	binding := readback.Bindings[name]["mixed_ref"]
	require.NotNil(t, binding.Protocol)
	assert.True(t, binding.Protocol.Confirmed)
	assert.Nil(t, binding.Billing)
	shared := readback.Groups[binding.GroupID].Modes["mixed_ref"]
	assert.Equal(t, "resolution", shared.Mapping["resolution"])
	assert.Equal(t, "max_cost", shared.Mapping["max_cost"])
	assert.Equal(t, []any{"720p", "1080p", "2k", "4k"}, shared.Parameters["resolution"].Definition["enum"])
	assert.Equal(t, "boolean", shared.Parameters["face_privacy"].Definition["type"])
	var route model.Ability
	require.NoError(t, db.Where("channel_id = ?", channel.Id).First(&route).Error)
	assert.Equal(t, name, route.Model)
	assert.False(t, route.Enabled)

	var rejected channelConfigurationSave
	require.NoError(t, common.Unmarshal(payload, &rejected))
	rejected.AddModels = nil
	rejected.ExpectedModels = name
	rejected.ExpectedRevision = readback.Revision
	textMode := rejected.Configuration.Bindings[name]["text_video"]
	delete(rejected.Configuration.Groups[textMode.GroupID].Modes["text_video"].Parameters, "prompt")
	rejectedPayload, err := common.Marshal(rejected)
	require.NoError(t, err)
	assert.Contains(t, string(call(SaveChannelModelConfiguration, http.MethodPut, configPath, rejectedPayload)), "required document rules must be retained")
	require.NoError(t, common.Unmarshal(call(GetChannelModelConfiguration, http.MethodGet, configPath, nil), &configuration))
	assert.Equal(t, readback.Revision, configuration.Data.Configuration.Revision)
	require.NoError(t, db.Where("channel_id = ? AND model = ?", channel.Id, name).First(&route).Error)
	assert.False(t, route.Enabled)

	input := gin.H{"prompt": "参考@图片1和@视频1", "duration": 10, "aspect_ratio": "16:9",
		"input_reference": imageRef, "reference_video": videoRef, "reference_audio": audioRef,
		"face_privacy": false, "resolution": "1080p", "max_cost": 0}
	check, err := common.Marshal(gin.H{"configuration": readback, "model": name, "mode": "mixed_ref", "input": input})
	require.NoError(t, err)
	var preview struct {
		Success bool `json:"success"`
		Data    struct {
			ActualCall bool `json:"actualCall"`
			Request    struct {
				URL  string         `json:"url"`
				Body map[string]any `json:"body"`
			} `json:"request"`
		} `json:"data"`
	}
	checked := call(CheckChannelModelConfiguration, http.MethodPost, configPath+"/check", check)
	require.NoError(t, common.Unmarshal(checked, &preview))
	require.True(t, preview.Success, string(checked))
	assert.False(t, preview.Data.ActualCall)
	assert.Equal(t, upstream.URL+"/v1/videos", preview.Data.Request.URL)
	assert.Equal(t, wantBody, preview.Data.Request.Body)

	for _, scenario := range []struct {
		seconds     int
		billingMode string
		rejection   string
	}{
		{seconds: 9, rejection: "当前密钥允许的时长"},
		{seconds: 10, billingMode: "per_second", rejection: "未开放该分辨率的 per_second"},
		{seconds: 10},
	} {
		adaptor := taskplugin.New(plugin)
		info := &relaycommon.RelayInfo{OriginModelName: name, ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: channel.Type, ChannelId: channel.Id, ChannelBaseUrl: upstream.URL, ApiKey: key,
			UpstreamModelName: name, ChannelSetting: channel.GetSetting(),
		}, TaskRelayInfo: &relaycommon.TaskRelayInfo{Action: "video_generate", PublicTaskID: taskID}}
		adaptor.Init(info)
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
		ctx.Request.Header.Set("Content-Type", "application/json")
		var intent struct {
			RequestBody map[string]any `json:"requestBody"`
		}
		requestInput := maps.Clone(input)
		requestInput["duration"] = scenario.seconds
		if scenario.billingMode != "" {
			requestInput["billing_mode"] = scenario.billingMode
		}
		require.NoError(t, plugin.Engine.CallPathInto(t.Context(), &intent, "protocols", []string{"openai_video", "decodeRequest"}, gin.H{
			"model": name, "body": gin.H{"kind": "json", "value": requestInput},
		}))
		ctx.Set("task_request", intent.RequestBody)
		validation := adaptor.ValidateRequestAndSetAction(ctx, info)
		if scenario.rejection != "" {
			require.NotNil(t, validation)
			assert.Contains(t, validation.Message, scenario.rejection)
			continue
		}
		require.Nil(t, validation)
		body, err := adaptor.BuildRequestBody(ctx, info)
		require.NoError(t, err)
		response, err := adaptor.DoRequest(ctx, info, body)
		require.NoError(t, err)
		submitted, relayError := adaptor.ParseResponse(ctx, response, info)
		response.Body.Close()
		require.Nil(t, relayError)
		require.Equal(t, upstreamID, submitted.UpstreamTaskID)

		owner := model.User{Id: 11, Username: "jianwei-fixture", Status: common.UserStatusEnabled, Group: "default"}
		require.NoError(t, db.Create(&owner).Error)
		task := &model.Task{TaskID: taskID, UserId: owner.Id, ChannelId: channel.Id, Platform: constant.TaskPlatform(provider),
			Action: "video_generate", Status: model.TaskStatusQueued, Data: submitted.TaskData, SubmitTime: common.GetTimestamp(),
			Properties: model.Properties{OriginModelName: name, UpstreamModelName: name},
			PrivateData: model.TaskPrivateData{UpstreamTaskID: upstreamID, Key: key, PluginState: submitted.PluginState, Execution: &model.TaskExecutionSnapshot{
				TaskPlugin: &model.TaskPluginSnapshot{Key: provider, Version: plugin.Meta.Version, APIVersion: 1, SourceSHA256: plugin.SourceSHA256},
			}},
		}
		require.NoError(t, db.Create(task).Error)
		oldGetter := service.GetTaskAdaptorFunc
		service.GetTaskAdaptorFunc = func(constant.TaskPlatform) service.TaskPollingAdaptor { return taskplugin.New(plugin) }
		t.Cleanup(func() { service.GetTaskAdaptorFunc = oldGetter })
		for _, status := range []model.TaskStatus{model.TaskStatusInProgress, model.TaskStatusSuccess} {
			require.NoError(t, service.UpdateVideoTasks(t.Context(), task.Platform,
				map[int][]string{channel.Id: {upstreamID}}, map[string]*model.Task{upstreamID: task}))
			require.NoError(t, db.First(task, task.ID).Error)
			require.Equal(t, status, task.Status)
		}
		content := httptest.NewRecorder()
		artifactCtx, _ := gin.CreateTestContext(content)
		artifactCtx.Set(middleware.TaskArtifactAccessContextKey, true)
		artifactCtx.Params = gin.Params{{Key: "key", Value: taskID}, {Key: "artifact_key", Value: "video"}}
		artifactCtx.Request = httptest.NewRequest(http.MethodGet, "/v1/tasks/"+taskID+"/artifacts/video/content", nil)
		TaskArtifactContent(artifactCtx)
		require.Equal(t, http.StatusOK, content.Code, content.Body.String())
		assert.Equal(t, "video/mp4", content.Header().Get("Content-Type"))
		download := filepath.Join(t.TempDir(), "result.mp4")
		require.NoError(t, os.WriteFile(download, content.Body.Bytes(), 0600))
		stored, err := os.ReadFile(download)
		require.NoError(t, err)
		assert.Equal(t, clip, stored)
	}
	assert.Equal(t, []string{taskID}, submittedKeys)
}

func TestPaisioArkChannelWorkflow(t *testing.T) {
	testSeedanceArkChannelWorkflow(t, seedanceArkFixture{
		provider: "paisio_media", sourceDirectory: "media-providers",
		saveFixture: "paisio_ark_ui_save.json", legacyModel: "video-pro-720p", processingStatus: "running",
		videoReference: "asset://asset-00000000-0000-4000-8000-000000000001",
		completionData: `"billing":{"status":"pending_usage"}`,
	})
}

func TestNewTokenVideoChannelWorkflow(t *testing.T) {
	testSeedanceArkChannelWorkflow(t, seedanceArkFixture{
		provider: "newtoken_video", sourceDirectory: "newtoken-video",
		saveFixture: "newtoken_video_ui_save.json", processingStatus: "processing",
		videoReference: "asset://ast-newtoken-fixture",
		completionData: `"usage":{"total_tokens":412345,"completion_tokens":412345},"group_ratio":1.5`,
	})
}

type seedanceArkFixture struct {
	provider, sourceDirectory, saveFixture, legacyModel, processingStatus, videoReference, completionData string
}

func testSeedanceArkChannelWorkflow(t *testing.T, fixture seedanceArkFixture) {
	t.Helper()
	db := setupTaskPluginDiscoveryTestDB(t)
	tlsVerify := common.TLSInsecureSkipVerify
	common.TLSInsecureSkipVerify = true
	service.InitHttpClient()
	t.Cleanup(func() {
		common.TLSInsecureSkipVerify = tlsVerify
		service.InitHttpClient()
	})
	allowPrivateTaskMediaTest(t)
	require.NoError(t, db.AutoMigrate(&model.Task{}, &model.TaskPlugin{}, &model.ChannelModelConfiguration{}, &model.Option{}))
	const modelName, key = "doubao-seedance-2-5-260628", "seedance-fixture-key"
	const arkPath = "/api/v3/contents/generations/tasks"
	const publicID, upstreamID = "task_seedance_ark_fixture", "ultra720_seedance_upstream_fixture"
	const image = "https://media.example/ref.png"
	provider, legacyModel, video := fixture.provider, fixture.legacyModel, fixture.videoReference
	arkModels := []string{modelName, "doubao-seedance-2-5-flash-261115", "doubao-seedance-2-0-260128",
		"doubao-seedance-2-0-fast-260128", "doubao-seedance-2-0-mini-260615"}

	source, err := os.ReadFile(filepath.Join("..", "plugin-sources", fixture.sourceDirectory, "dist", provider+".plugin.js"))
	require.NoError(t, err)
	plugin, err := jsplugin.DefaultRegistry.Register(string(source), jsplugin.Options{Key: provider})
	require.NoError(t, err)
	require.NoError(t, db.Create(&model.TaskPlugin{Key: provider, Version: plugin.Meta.Version, APIVersion: 1,
		Enabled: true, Active: true, Source: model.LongText(source), SourceHash: plugin.SourceSHA256}).Error)
	clip, err := os.ReadFile(filepath.Join("testdata", "xiaoxiao_video_sample.mp4"))
	require.NoError(t, err)
	cdn := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Empty(t, r.Header.Get("Authorization"))
		assert.Equal(t, "/result.mp4", r.URL.Path)
		assert.Equal(t, "sig=a%2Bb&expires=2000000000", r.URL.RawQuery)
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(clip)
	}))
	defer cdn.Close()
	signedURL := cdn.URL + "/result.mp4?sig=a%2Bb&expires=2000000000"

	sent, polls := 0, 0
	input := gin.H{
		"prompt": "fixture video", "duration": 8, "aspect_ratio": "16:9",
		"images": []string{image}, "videos": []string{video}, "resolution": "1080p",
		"seed": 0, "generate_audio": false, "output_format": "mp4", "omni_reference_task_type": "reference",
	}
	want := map[string]any{
		"model": modelName, "duration": float64(8), "resolution": "1080p", "ratio": "16:9",
		"seed": float64(0), "generate_audio": false, "output_format": "mp4", "omni_reference_task_type": "reference",
		"content": []any{
			map[string]any{"type": "text", "text": "fixture video"},
			map[string]any{"type": "image_url", "image_url": map[string]any{"url": image}, "role": "reference_image"},
			map[string]any{"type": "video_url", "video_url": map[string]any{"url": video}, "role": "reference_video"},
		},
	}
	if provider == "newtoken_video" {
		input["priority"], input["watermark"], input["return_last_frame"] = 0, false, false
		want["priority"], want["watermark"], want["return_last_frame"] = float64(0), false, false
	}
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer "+key, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/models":
			models := []map[string]string{{"id": "fixture-unreviewed"}}
			if legacyModel != "" {
				models = append(models, map[string]string{"id": legacyModel})
			}
			for _, id := range arkModels {
				models = append(models, map[string]string{"id": id})
			}
			data, err := common.Marshal(gin.H{"data": models})
			assert.NoError(t, err)
			_, _ = w.Write(data)
		case "POST " + arkPath:
			sent++
			var body map[string]any
			if assert.NoError(t, common.DecodeJson(r.Body, &body)) {
				assert.Equal(t, want, body)
			}
			fmt.Fprintf(w, `{"id":%q}`, upstreamID)
		case "GET " + arkPath + "/" + upstreamID:
			polls++
			if polls == 1 {
				fmt.Fprintf(w, `{"id":%q,"model":%q,"status":%q}`, upstreamID, modelName, fixture.processingStatus)
				return
			}
			fmt.Fprintf(w, `{"id":%q,"model":%q,"status":"succeeded","content":{"video_url":%q},%s}`,
				upstreamID, modelName, signedURL, fixture.completionData)
		default:
			t.Errorf("unexpected fixture request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	channel := &model.Channel{Type: constant.ChannelTypeTaskPlugin, Name: provider + " fixture", Key: key, BaseURL: &upstream.URL,
		Group: "default", Models: legacyModel, Status: common.ChannelStatusManuallyDisabled}
	channel.SetSetting(dto.ChannelSettings{TaskPluginKey: provider})
	require.NoError(t, db.Create(channel).Error)
	call := func(handler gin.HandlerFunc, method, path string, payload []byte) []byte {
		t.Helper()
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Params = gin.Params{{Key: "id", Value: fmt.Sprint(channel.Id)}}
		c.Set("id", 1)
		c.Request = httptest.NewRequest(method, path, bytes.NewReader(payload))
		c.Request.Header.Set("Content-Type", "application/json")
		handler(c)
		assert.NotContains(t, recorder.Body.String(), key)
		return recorder.Body.Bytes()
	}
	var discovery struct {
		Success   bool `json:"success"`
		Discovery struct {
			Source string `json:"source"`
			Models []struct {
				ID      string `json:"id"`
				Adapted bool   `json:"adapted"`
			} `json:"models"`
		} `json:"discovery"`
	}
	listed := call(FetchUpstreamModels, http.MethodGet, "/api/channel/fetch_models/1", nil)
	require.NoError(t, common.Unmarshal(listed, &discovery))
	require.True(t, discovery.Success, string(listed))
	assert.Equal(t, "upstream", discovery.Discovery.Source)
	expected := map[string]bool{"fixture-unreviewed": false}
	wantModels := []string{modelName}
	if legacyModel != "" {
		expected[legacyModel] = true
		wantModels = append(wantModels, legacyModel)
	}
	for _, id := range arkModels {
		expected[id] = true
	}
	gathered := map[string]bool{}
	for _, item := range discovery.Discovery.Models {
		gathered[item.ID] = item.Adapted
	}
	assert.Equal(t, expected, gathered)

	const configPath = "/api/channel/1/model-configuration"
	payload, err := os.ReadFile(filepath.Join("testdata", fixture.saveFixture))
	require.NoError(t, err)
	require.Contains(t, string(call(SaveChannelModelConfiguration, http.MethodPut, configPath, payload)), `"success":true`)
	var reopened struct {
		Success bool `json:"success"`
		Data    struct {
			Configuration modelconfig.Document `json:"configuration"`
			ChannelModels string               `json:"channelModels"`
		}
	}
	saved := call(GetChannelModelConfiguration, http.MethodGet, configPath, nil)
	require.NoError(t, common.Unmarshal(saved, &reopened))
	require.True(t, reopened.Success, string(saved))
	readback := reopened.Data.Configuration
	assert.Equal(t, int64(1), readback.Revision)
	assert.ElementsMatch(t, wantModels, strings.Split(reopened.Data.ChannelModels, ","))
	binding := readback.Bindings[modelName]["video_ref"]
	require.NotNil(t, binding.Protocol)
	assert.True(t, binding.Protocol.Confirmed)
	assert.Nil(t, binding.Billing)
	mode := readback.Groups[binding.GroupID].Modes["video_ref"]
	assert.Equal(t, []any{"480p", "720p", "1080p", "4k"}, mode.Parameters["resolution"].Definition["enum"])
	assert.Equal(t, "output_format", mode.Mapping["output_format"])
	if provider == "newtoken_video" {
		require.NotNil(t, mode.Parameters["resolution"].Required)
		assert.True(t, *mode.Parameters["resolution"].Required)
		assert.Equal(t, "priority", mode.Mapping["priority"])
		assert.Equal(t, "omni_reference_task_type", mode.Mapping["omni_reference_task_type"])
		frames := readback.Bindings[modelName]["frames"]
		assert.True(t, frames.Capabilities.FirstFrame && frames.Capabilities.LastFrame)
		assert.Contains(t, readback.Groups[frames.GroupID].Modes["frames"].Parameters, "start_image_url")
		assert.Contains(t, readback.Groups[frames.GroupID].Modes["frames"].Parameters, "end_image_url")
	}
	var route model.Ability
	require.NoError(t, db.Where("channel_id = ? AND model = ?", channel.Id, modelName).First(&route).Error)
	assert.False(t, route.Enabled)
	var rejected channelConfigurationSave
	require.NoError(t, common.Unmarshal(payload, &rejected))
	rejected.AddModels = nil
	rejected.ExpectedModels = reopened.Data.ChannelModels
	rejected.ExpectedRevision = readback.Revision
	delete(rejected.Configuration.Groups[binding.GroupID].Modes["video_ref"].Parameters, "prompt")
	badPayload, err := common.Marshal(rejected)
	require.NoError(t, err)
	assert.Contains(t, string(call(SaveChannelModelConfiguration, http.MethodPut, configPath, badPayload)), "required document rules must be retained")
	require.NoError(t, common.Unmarshal(call(GetChannelModelConfiguration, http.MethodGet, configPath, nil), &reopened))
	assert.Equal(t, readback.Revision, reopened.Data.Configuration.Revision)

	adaptor := taskplugin.New(plugin)
	info := &relaycommon.RelayInfo{OriginModelName: modelName, ChannelMeta: &relaycommon.ChannelMeta{
		ChannelType: channel.Type, ChannelId: channel.Id, ChannelBaseUrl: upstream.URL, ApiKey: key,
		UpstreamModelName: modelName, ChannelSetting: channel.GetSetting(),
	}, TaskRelayInfo: &relaycommon.TaskRelayInfo{Action: "video_generate", PublicTaskID: publicID}}
	adaptor.Init(info)
	decode := func(input gin.H) *gin.Context {
		t.Helper()
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
		ctx.Request.Header.Set("Content-Type", "application/json")
		var intent struct {
			RequestBody map[string]any `json:"requestBody"`
		}
		require.NoError(t, plugin.Engine.CallPathInto(t.Context(), &intent, "protocols", []string{"openai_video", "decodeRequest"}, gin.H{
			"model": modelName, "body": gin.H{"kind": "json", "value": input},
		}))
		ctx.Set("task_request", intent.RequestBody)
		return ctx
	}
	if provider == "newtoken_video" {
		for _, tc := range []struct {
			input gin.H
			want  []map[string]any
		}{
			{input: gin.H{"prompt": "fixture video", "resolution": "720p"},
				want: []map[string]any{{"type": "text", "text": "fixture video"}}},
			{input: gin.H{"prompt": "fixture video", "resolution": "720p", "first_frame": image, "last_frame": "asset://ast-fixture-frame"},
				want: []map[string]any{
					{"type": "text", "text": "fixture video"},
					{"type": "image_url", "image_url": map[string]any{"url": image}, "role": "first_frame"},
					{"type": "image_url", "image_url": map[string]any{"url": "asset://ast-fixture-frame"}, "role": "last_frame"},
				}},
		} {
			ctx := decode(tc.input)
			requestAdaptor := taskplugin.New(plugin)
			requestAdaptor.Init(info)
			require.Nil(t, requestAdaptor.ValidateRequestAndSetAction(ctx, info))
			body, err := requestAdaptor.BuildRequestBody(ctx, info)
			require.NoError(t, err)
			var converted struct {
				Content []map[string]any `json:"content"`
			}
			require.NoError(t, common.DecodeJson(body, &converted))
			assert.Equal(t, tc.want, converted.Content)
		}
	}
	ctx := decode(input)
	require.Nil(t, adaptor.ValidateRequestAndSetAction(ctx, info))
	body, err := adaptor.BuildRequestBody(ctx, info)
	require.NoError(t, err)
	response, err := adaptor.DoRequest(ctx, info, body)
	require.NoError(t, err)
	submitted, taskErr := adaptor.ParseResponse(ctx, response, info)
	response.Body.Close()
	require.Nil(t, taskErr)
	require.Equal(t, upstreamID, submitted.UpstreamTaskID)

	owner := model.User{Id: 11, Username: "seedance-ark-fixture", Status: common.UserStatusEnabled, Group: "default"}
	require.NoError(t, db.Create(&owner).Error)
	task := &model.Task{TaskID: publicID, UserId: owner.Id, ChannelId: channel.Id, Platform: constant.TaskPlatform(provider),
		Action: "video_generate", Status: model.TaskStatusQueued, Data: submitted.TaskData, SubmitTime: common.GetTimestamp(),
		Properties: model.Properties{OriginModelName: modelName, UpstreamModelName: modelName},
		PrivateData: model.TaskPrivateData{UpstreamTaskID: upstreamID, Key: key, PluginState: submitted.PluginState,
			Execution: &model.TaskExecutionSnapshot{TaskPlugin: &model.TaskPluginSnapshot{
				Key: provider, Version: plugin.Meta.Version, APIVersion: 1, SourceSHA256: plugin.SourceSHA256,
			}},
		},
	}
	require.NoError(t, db.Create(task).Error)
	oldGetter := service.GetTaskAdaptorFunc
	service.GetTaskAdaptorFunc = func(constant.TaskPlatform) service.TaskPollingAdaptor { return taskplugin.New(plugin) }
	t.Cleanup(func() { service.GetTaskAdaptorFunc = oldGetter })
	for _, status := range []model.TaskStatus{model.TaskStatusInProgress, model.TaskStatusSuccess} {
		require.NoError(t, service.UpdateVideoTasks(t.Context(), task.Platform,
			map[int][]string{channel.Id: {upstreamID}}, map[string]*model.Task{upstreamID: task}))
		require.NoError(t, db.First(task, task.ID).Error)
		require.Equal(t, status, task.Status)
	}
	if provider == "newtoken_video" {
		rendered, err := adaptor.ConvertToOpenAIVideo(task)
		require.NoError(t, err)
		var public struct {
			Usage map[string]int64 `json:"usage"`
		}
		require.NoError(t, common.Unmarshal(rendered, &public))
		assert.Equal(t, map[string]int64{"total_tokens": 412345}, public.Usage)
	}
	content := httptest.NewRecorder()
	artifactCtx, _ := gin.CreateTestContext(content)
	artifactCtx.Set(middleware.TaskArtifactAccessContextKey, true)
	artifactCtx.Params = gin.Params{{Key: "key", Value: publicID}, {Key: "artifact_key", Value: "video"}}
	artifactCtx.Request = httptest.NewRequest(http.MethodGet, "/v1/tasks/"+publicID+"/artifacts/video/content", nil)
	TaskArtifactContent(artifactCtx)
	require.Equal(t, http.StatusOK, content.Code, content.Body.String())
	assert.Equal(t, "video/mp4", content.Header().Get("Content-Type"))
	file := filepath.Join(t.TempDir(), "result.mp4")
	require.NoError(t, os.WriteFile(file, content.Body.Bytes(), 0600))
	actual, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.Equal(t, clip, actual)
	assert.Equal(t, 1, sent)
}

func TestReviewedVideoUIModelConfigurationSave(t *testing.T) {
	testReviewedVideoUIModelConfigurationSave(t, false)
}

func TestReviewedFenglangUnlistedCorpUIModelConfigurationSave(t *testing.T) {
	testReviewedVideoUIModelConfigurationSave(t, true)
}

func TestReviewedKuaiziUIModelConfigurationSave(t *testing.T) {
	previousDB, previousRegistry, previousCache := model.DB, jsplugin.DefaultRegistry, common.MemoryCacheEnabled
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	model.DB, jsplugin.DefaultRegistry, common.MemoryCacheEnabled = db, jsplugin.NewRegistry(), false
	t.Cleanup(func() {
		model.DB, jsplugin.DefaultRegistry, common.MemoryCacheEnabled = previousDB, previousRegistry, previousCache
	})
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.ChannelModelConfiguration{}, &model.TaskPlugin{}, &model.Ability{}))
	const provider = "kuaizi_video"
	source, err := os.ReadFile(filepath.Join("..", "plugin-sources", "kuaizi-video", "dist", provider+".plugin.js"))
	require.NoError(t, err)
	compiled, err := jsplugin.DefaultRegistry.Register(string(source), jsplugin.Options{Key: provider})
	require.NoError(t, err)
	require.NoError(t, db.Create(&model.TaskPlugin{
		Key: provider, Version: compiled.Meta.Version, APIVersion: 1, Enabled: true,
		Active: true, Source: model.LongText(source), SourceHash: compiled.SourceSHA256,
	}).Error)
	for _, sample := range []struct{ model, fixture string }{
		{"wan3.0-video", "kuaizi_standard_ui_save.json"},
		{"wan3.0-video-prime", "kuaizi_prime_ui_save.json"},
	} {
		t.Run(sample.model, func(t *testing.T) {
			payload, err := os.ReadFile(filepath.Join("testdata", sample.fixture))
			require.NoError(t, err)
			var ui channelConfigurationSave
			require.NoError(t, common.Unmarshal(payload, &ui))
			setting, baseURL := `{"task_plugin_key":"kuaizi_video"}`, compiled.Meta.BaseURL
			channel := model.Channel{Type: 61, Name: sample.model, Setting: &setting, BaseURL: &baseURL, Key: "fixture-only", Group: "default", Status: 2}
			require.NoError(t, db.Create(&channel).Error)
			call := func(handler gin.HandlerFunc, data []byte) *httptest.ResponseRecorder {
				recorder := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(recorder)
				c.Params = gin.Params{{Key: "id", Value: fmt.Sprint(channel.Id)}}
				c.Set("id", 1)
				c.Request = httptest.NewRequest("PUT", "/api/channel/model-configuration", bytes.NewReader(data))
				c.Request.Header.Set("Content-Type", "application/json")
				handler(c)
				assert.NotContains(t, recorder.Body.String(), channel.Key)
				return recorder
			}
			saved := call(SaveChannelModelConfiguration, payload)
			require.Contains(t, saved.Body.String(), `"success":true`)
			readback, err := model.GetChannelModelConfiguration(context.Background(), channel.Id, 0)
			require.NoError(t, err)
			assert.Equal(t, int64(1), readback.Revision)
			assert.Equal(t, ui.Configuration.Groups, readback.Groups)
			mode := readback.Groups["dialog-0"].Modes["text_video"]
			assert.Equal(t, "720P", mode.Input["resolution"])
			assert.Equal(t, []any{"720P", "1080P"}, mode.Parameters["resolution"].Enum)
			assert.Equal(t, "resolution", mode.Mapping["resolution"])
			assert.False(t, *mode.Parameters["model"].Required)
			assert.False(t, *mode.Parameters["prompt"].Required)
			assert.Equal(t, `2 * u("seconds")`, readback.Bindings[sample.model]["text_video"].Billing.Expression)
			require.NoError(t, db.First(&channel, channel.Id).Error)
			assert.Equal(t, sample.model, channel.Models)
			var routes []model.Ability
			require.NoError(t, db.Where("channel_id = ?", channel.Id).Find(&routes).Error)
			require.Len(t, routes, 1)
			assert.Equal(t, sample.model, routes[0].Model)
			assert.False(t, routes[0].Enabled)
			reopened := call(GetChannelModelConfiguration, nil)
			require.Contains(t, reopened.Body.String(), `"success":true`)
			assert.Contains(t, reopened.Body.String(), `"revision":1`)
			assert.Contains(t, reopened.Body.String(), "video-generation/video-synthesis")
			check, err := common.Marshal(map[string]any{
				"configuration": readback, "model": sample.model, "mode": "video_ref",
				"input": map[string]any{
					"videos":  []string{"https://media.example/reference.mp4"},
					"seconds": -1, "generate_audio": false, "seed": 0,
				},
			})
			require.NoError(t, err)
			checked := call(CheckChannelModelConfiguration, check)
			require.Contains(t, checked.Body.String(), `"actualCall":false`)
			assert.Contains(t, checked.Body.String(), `"type":"reference_video"`)
			assert.Contains(t, checked.Body.String(), `"duration":-1`)
			assert.Contains(t, checked.Body.String(), `"resolution":"720P"`)
			assert.Contains(t, checked.Body.String(), `"audio":false`)
			assert.Contains(t, checked.Body.String(), `"seed":0`)
			assert.NotContains(t, checked.Body.String(), `"Authorization"`)
			// 4K cannot be saved even with a current revision and route snapshot.
			ui.Configuration, ui.ExpectedRevision = readback, 1
			ui.ExpectedModels, ui.AddModels = sample.model, []string{}
			resolution := mode.Parameters["resolution"]
			resolution.Enum = []any{"4K"}
			mode.Parameters["resolution"] = resolution
			delete(mode.Input, "resolution")
			invalid, err := common.Marshal(ui)
			require.NoError(t, err)
			assert.Contains(t, call(SaveChannelModelConfiguration, invalid).Body.String(), `"success":false`)
			current, err := model.GetChannelModelConfiguration(context.Background(), channel.Id, 0)
			require.NoError(t, err)
			assert.Equal(t, int64(1), current.Revision)
			require.NoError(t, db.First(&channel, channel.Id).Error)
			assert.Equal(t, sample.model, channel.Models)

			const imageData = "data:image/png;base64,AAAA"
			checkMedia := func(configuration modelconfig.Document, mode string, input map[string]any) string {
				body, err := common.Marshal(map[string]any{
					"configuration": configuration, "model": sample.model, "mode": mode, "input": input,
				})
				require.NoError(t, err)
				return call(CheckChannelModelConfiguration, body).Body.String()
			}
			frames := map[string]any{"start_image_url": imageData, "end_image_url": imageData}
			require.Contains(t, checkMedia(current, "frames", frames), `"actualCall":false`, "fresh editor fixture accepts Base64")
			binding := current.Bindings[sample.model]["frames"]
			require.NotNil(t, binding.Protocol)
			reference, err := modelconfig.InterfaceContract(provider, binding.Protocol.TemplateModel, sample.model)
			require.NoError(t, err)
			fields := reference["parameters"].(map[string]any)
			setMediaPatterns := func(configuration modelconfig.Document, legacy bool) {
				for _, mode := range configuration.Groups[binding.GroupID].Modes {
					for _, field := range []string{"start_image_url", "end_image_url", "images"} {
						parameter, exists := mode.Parameters[field]
						if !exists {
							continue
						}
						definition := fields[field].(map[string]any)["definition"].(map[string]any)
						saved := parameter.Definition
						if field == "images" {
							definition = definition["items"].(map[string]any)
							saved = saved["items"].(map[string]any)
						}
						saved["pattern"] = definition["pattern"]
						if legacy {
							saved["pattern"] = "^https?://"
						}
					}
				}
			}
			setMediaPatterns(current, true)
			ui.Configuration = current
			legacy, err := common.Marshal(ui)
			require.NoError(t, err)
			require.Contains(t, call(SaveChannelModelConfiguration, legacy).Body.String(), `"success":true`)
			current, err = model.GetChannelModelConfiguration(context.Background(), channel.Id, 0)
			require.NoError(t, err)
			require.Equal(t, int64(2), current.Revision)
			assert.Contains(t, checkMedia(current, "frames", frames), `"success":false`, "saved legacy URL rules still apply")
			setMediaPatterns(current, false)
			ui.Configuration, ui.ExpectedRevision = current, current.Revision
			updated, err := common.Marshal(ui)
			require.NoError(t, err)
			require.Contains(t, call(SaveChannelModelConfiguration, updated).Body.String(), `"success":true`)
			refreshed, err := model.GetChannelModelConfiguration(context.Background(), channel.Id, 0)
			require.NoError(t, err)
			assert.Equal(t, int64(3), refreshed.Revision)
			assert.Equal(t, current.Groups, refreshed.Groups)
			assert.Equal(t, current.Bindings, refreshed.Bindings)
			checkedFrames := checkMedia(refreshed, "frames", frames)
			require.Contains(t, checkedFrames, `"actualCall":false`)
			assert.Contains(t, checkedFrames, `"type":"first_frame","url":"`+imageData+`"`)
			assert.Contains(t, checkedFrames, `"type":"last_frame","url":"`+imageData+`"`)
			checkedImages := checkMedia(refreshed, "image_video", map[string]any{"images": []string{imageData}})
			require.Contains(t, checkedImages, `"actualCall":false`)
			assert.Contains(t, checkedImages, `"type":"reference_image","url":"`+imageData+`"`)
		})
	}
}

func testReviewedVideoUIModelConfigurationSave(t *testing.T, corporate bool) {
	t.Helper()
	previousDB, previousRegistry, previousCache := model.DB, jsplugin.DefaultRegistry, common.MemoryCacheEnabled
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	model.DB, jsplugin.DefaultRegistry, common.MemoryCacheEnabled = db, jsplugin.NewRegistry(), false
	t.Cleanup(func() {
		model.DB, jsplugin.DefaultRegistry, common.MemoryCacheEnabled = previousDB, previousRegistry, previousCache
	})
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.ChannelModelConfiguration{}, &model.TaskPlugin{}, &model.Ability{}))
	raw, err := os.ReadFile(filepath.Join("testdata", "reviewed_video_ui_documents.json"))
	require.NoError(t, err)
	fixtures := map[string]modelconfig.Document{}
	require.NoError(t, common.Unmarshal(raw, &fixtures))
	for index, provider := range []string{"aotian_video", "fenglang_video", "apipath_video"} {
		if corporate && provider != "fenglang_video" {
			continue
		}
		t.Run(provider, func(t *testing.T) {
			document := fixtures[provider]
			require.Len(t, document.Bindings, 1)
			var name string
			for key := range document.Bindings {
				name = key
			}
			setting, err := common.Marshal(map[string]string{"task_plugin_key": provider})
			require.NoError(t, err)
			settingText := string(setting)
			channel := model.Channel{Id: index + 1, Type: 61, Name: "isolated UI save", Setting: &settingText, Key: "fixture-only-private-key", Models: "existing", Group: "default", Status: 2}
			require.NoError(t, db.Create(&channel).Error)
			require.NoError(t, db.Create(&model.Ability{ChannelId: channel.Id, Model: "existing", Group: "default", Enabled: false}).Error)
			require.NoError(t, db.Create(&model.TaskPlugin{Key: provider, Version: "2.1.0", APIVersion: 1, Active: true, Enabled: true}).Error)
			call := func(draft modelconfig.Document) *httptest.ResponseRecorder {
				payload, err := common.Marshal(channelConfigurationSave{Configuration: draft, AddModels: []string{name}, ExpectedModels: "existing"})
				require.NoError(t, err)
				recorder := httptest.NewRecorder()
				ctx, _ := gin.CreateTestContext(recorder)
				ctx.Params = gin.Params{{Key: "id", Value: fmt.Sprint(channel.Id)}}
				ctx.Set("id", 1)
				ctx.Request = httptest.NewRequest("PUT", "/api/channel/"+fmt.Sprint(channel.Id)+"/model-configuration", bytes.NewReader(payload))
				ctx.Request.Header.Set("Content-Type", "application/json")
				SaveChannelModelConfiguration(ctx)
				assert.NotContains(t, recorder.Body.String(), "fixture-only-private-key")
				return recorder
			}
			encoded, err := common.Marshal(document)
			require.NoError(t, err)
			for _, change := range []string{"remove prompt", "optional prompt", "ignore prompt", "spoof generated prompt"} {
				invalid := modelconfig.Document{}
				require.NoError(t, common.Unmarshal(encoded, &invalid))
				mode := invalid.Groups["actual-ui"].Modes["audio_ref"]
				parameter := mode.Parameters["prompt"]
				optional := false
				switch change {
				case "remove prompt":
					delete(mode.Parameters, "prompt")
				case "ignore prompt":
					mode.Mapping["prompt"] = "@ignore"
				default:
					parameter.Required = &optional
					if change == "spoof generated prompt" {
						parameter.Definition["serverGenerated"] = true
					}
					mode.Parameters["prompt"] = parameter
				}
				rejected := call(invalid)
				assert.Contains(t, rejected.Body.String(), `"success":false`, change)
				assert.Contains(t, rejected.Body.String(), "/prompt: required document rules must be retained", change)
			}
			accepted := call(document)
			var response struct {
				Success bool                 `json:"success"`
				Data    modelconfig.Document `json:"data"`
			}
			require.NoError(t, common.Unmarshal(accepted.Body.Bytes(), &response))
			require.True(t, response.Success, accepted.Body.String())
			assert.Equal(t, int64(1), response.Data.Revision)
			saved, err := model.GetChannelModelConfiguration(context.Background(), channel.Id, 0)
			require.NoError(t, err)
			assert.False(t, *saved.Groups["actual-ui"].Modes["audio_ref"].Parameters["model"].Required)
			require.NoError(t, db.First(&channel, channel.Id).Error)
			assert.Equal(t, "existing,"+name, channel.Models)
			assert.Equal(t, "fixture-only-private-key", channel.Key)
			assert.Equal(t, 2, channel.Status)
			var abilities []model.Ability
			require.NoError(t, db.Where("channel_id = ?", channel.Id).Find(&abilities).Error)
			assert.Len(t, abilities, 2)
			if provider != "apipath_video" && provider != "fenglang_video" {
				return
			}
			// Unlike the projection fixture above, this envelope is captured from
			// the real five-stage dialog's Save action and production API serializer.
			fixtureName, sourceFolder := "apipath_video_ui_save.json", "apipath-video"
			if provider == "fenglang_video" {
				fixtureName, sourceFolder, name = "fenglang_official_ui_save.json", "fenglang-video", "doubao-seedance-2-5-260628"
				if corporate {
					fixtureName, name = "fenglang_corp_ui_save.json", name+"-corp"
				}
			}
			serialized, err := os.ReadFile(filepath.Join("testdata", fixtureName))
			require.NoError(t, err)
			var ui channelConfigurationSave
			require.NoError(t, common.Unmarshal(serialized, &ui))
			if provider == "fenglang_video" {
				// The parameter editor can narrow required resolution choices and
				// explicitly supply a default without making the field optional.
				for _, mode := range ui.Configuration.Groups["dialog-0"].Modes {
					resolution := mode.Parameters["resolution"]
					resolution.Enum = []any{"720p", "1080p"}
					mode.Parameters["resolution"] = resolution
					mode.Input["resolution"] = "720p"
				}
				serialized, err = common.Marshal(ui)
				require.NoError(t, err)
			}
			source, err := os.ReadFile(filepath.Join("..", "plugin-sources", sourceFolder, "dist", provider+".plugin.js"))
			require.NoError(t, err)
			compiled, err := jsplugin.DefaultRegistry.Register(string(source), jsplugin.Options{})
			require.NoError(t, err)
			require.NoError(t, db.Model(&model.TaskPlugin{}).Where("key = ?", provider).Updates(map[string]any{"source": string(source), "source_hash": compiled.SourceSHA256, "version": compiled.Meta.Version}).Error)
			channel.Id += 100
			channel.Models = ""
			require.NoError(t, db.Create(&channel).Error)
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Params = gin.Params{{Key: "id", Value: fmt.Sprint(channel.Id)}}
			ctx.Set("id", 1)
			ctx.Request = httptest.NewRequest("PUT", "/api/channel/configuration", bytes.NewReader(serialized))
			ctx.Request.Header.Set("Content-Type", "application/json")
			SaveChannelModelConfiguration(ctx)
			if corporate && provider == "fenglang_video" {
				// The old serialized draft remains available, but a new save must
				// not activate an ID absent from the current supplier model list.
				require.Contains(t, recorder.Body.String(), `"success":false`)
				require.Contains(t, recorder.Body.String(), "no documented model ID")
				var savedCount int64
				require.NoError(t, db.Model(&model.ChannelModelConfiguration{}).Where("channel_id = ?", channel.Id).Count(&savedCount).Error)
				assert.Zero(t, savedCount)
				require.NoError(t, db.First(&channel, channel.Id).Error)
				assert.Empty(t, channel.Models)
				assert.Equal(t, "fixture-only-private-key", channel.Key)
				return
			}
			require.Contains(t, recorder.Body.String(), `"success":true`)
			readback, err := model.GetChannelModelConfiguration(context.Background(), channel.Id, 0)
			require.NoError(t, err)
			assert.Equal(t, int64(1), readback.Revision)
			assert.Equal(t, ui.Configuration.Groups, readback.Groups)
			if provider == "fenglang_video" {
				assert.Equal(t, `2 * u("tokens") / 1000000`, readback.Bindings[name]["text_video"].Billing.Expression)
				assert.True(t, *readback.Groups["dialog-0"].Modes["text_video"].Parameters["resolution"].Required)
				assert.False(t, *readback.Groups["dialog-0"].Modes["text_video"].Parameters["model"].Required)
			}
			expectedBindings, err := common.Marshal(ui.Configuration.Bindings)
			require.NoError(t, err)
			actualBindings, err := common.Marshal(readback.Bindings)
			require.NoError(t, err)
			assert.JSONEq(t, string(expectedBindings), string(actualBindings))
			input, _, _, unified, err := modelconfig.ResolveUnified(readback, name, "video_generate", map[string]any{"prompt": "Offline fixture", "seconds": 5, "resolution": "720p"}, false)
			require.NoError(t, err)
			require.True(t, unified)
			assert.EqualValues(t, 5, input["seconds"])
			assert.Equal(t, "720p", input["resolution"])
			if provider == "fenglang_video" {
				withDefault, _, _, _, err := modelconfig.ResolveUnified(readback, name, "video_generate", map[string]any{"prompt": "Offline fixture", "seconds": 5}, false)
				require.NoError(t, err)
				assert.Equal(t, "720p", withDefault["resolution"])
				_, _, _, _, err = modelconfig.ResolveUnified(readback, name, "video_generate", map[string]any{"prompt": "Offline fixture", "seconds": 5, "resolution": "480p"}, false)
				require.Error(t, err)
			}
			require.NoError(t, db.First(&channel, channel.Id).Error)
			assert.Equal(t, name, channel.Models)
			// Reopen through the production read handler, including installed
			// plugin/catalog compatibility, rather than a mocked successful save.
			reopened := httptest.NewRecorder()
			get, _ := gin.CreateTestContext(reopened)
			get.Params = ctx.Params
			get.Request = httptest.NewRequest("GET", "/api/channel/configuration", nil)
			GetChannelModelConfiguration(get)
			require.Contains(t, reopened.Body.String(), `"success":true`)
			assert.Contains(t, reopened.Body.String(), `"revision":1`)
			assert.NotContains(t, reopened.Body.String(), channel.Key)
			// A rejected edit after the successful save cannot advance the revision
			// or alter routing, even when the UI carries a current concurrency token.
			ui.ExpectedRevision, ui.Configuration.Revision = 1, 1
			ui.ExpectedModels, ui.AddModels = name, []string{}
			textMode := ui.Configuration.Groups["dialog-0"].Modes["text_video"]
			textMode.Mapping["prompt"] = "@ignore"
			rejectedPayload, err := common.Marshal(ui)
			require.NoError(t, err)
			rejectedRecorder := httptest.NewRecorder()
			reject, _ := gin.CreateTestContext(rejectedRecorder)
			reject.Params = ctx.Params
			reject.Set("id", 1)
			reject.Request = httptest.NewRequest("PUT", "/api/channel/configuration", bytes.NewReader(rejectedPayload))
			reject.Request.Header.Set("Content-Type", "application/json")
			SaveChannelModelConfiguration(reject)
			require.Contains(t, rejectedRecorder.Body.String(), `"success":false`)
			if provider == "fenglang_video" {
				textMode.Mapping["prompt"] = "prompt"
				textMode.Mapping["resolution"] = "@ignore"
				invalidResolution, err := common.Marshal(ui)
				require.NoError(t, err)
				resolutionRecorder := httptest.NewRecorder()
				resolutionContext, _ := gin.CreateTestContext(resolutionRecorder)
				resolutionContext.Params = ctx.Params
				resolutionContext.Set("id", 1)
				resolutionContext.Request = httptest.NewRequest("PUT", "/api/channel/configuration", bytes.NewReader(invalidResolution))
				resolutionContext.Request.Header.Set("Content-Type", "application/json")
				SaveChannelModelConfiguration(resolutionContext)
				assert.Contains(t, resolutionRecorder.Body.String(), `"success":false`)
				assert.Contains(t, resolutionRecorder.Body.String(), "/resolution: required document rules must be retained")
			}
			unchanged, err := model.GetChannelModelConfiguration(context.Background(), channel.Id, 0)
			require.NoError(t, err)
			assert.Equal(t, readback, unchanged)
			require.NoError(t, db.First(&channel, channel.Id).Error)
			assert.Equal(t, name, channel.Models)
		})
	}
}

func TestChannelModelConfigurationReviewedPluginVersion(t *testing.T) {
	previous := model.DB
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	model.DB = db
	t.Cleanup(func() { model.DB = previous })
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.TaskPlugin{}))
	setting := `{"task_plugin_key":"yuxibox_media"}`
	baseURL := "https://yuxibox.cn"
	require.NoError(t, db.Create(&model.Channel{Id: 1, Type: 61, Name: "version regression", Setting: &setting, BaseURL: &baseURL, Key: "secret-must-not-appear", Status: 1}).Error)
	source, err := os.ReadFile(filepath.Join("..", "plugin-sources", "media-providers", "dist", "yuxibox_media.plugin.js"))
	require.NoError(t, err)
	compiled, err := jsplugin.CompilePlugin(string(source), jsplugin.Options{Key: "yuxibox_media"})
	require.NoError(t, err)
	require.Equal(t, "2.1.5", compiled.Meta.Version)
	plugin := model.TaskPlugin{Key: "yuxibox_media", APIVersion: 1, Version: compiled.Meta.Version, Source: model.LongText(source), Active: true, Enabled: true}
	require.NoError(t, db.Create(&plugin).Error)
	name := "seedance-2.0（YX）"
	contract, err := modelconfig.InterfaceContract("yuxibox_media", "interface:cd545ac5f694b3b2", name)
	require.NoError(t, err)
	parameters := map[string]modelconfig.Parameter{}
	raw, err := common.Marshal(contract["parameters"])
	require.NoError(t, err)
	require.NoError(t, common.Unmarshal(raw, &parameters))
	mapping := map[string]string{}
	for field := range parameters {
		mapping[field] = field
	}
	draft := modelconfig.Empty("yuxibox_media")
	draft.Groups["g"] = modelconfig.Group{Modes: map[string]modelconfig.Mode{"text_video": {Enabled: true, StrictMapping: true, Input: map[string]any{}, Parameters: parameters, Mapping: mapping}}}
	draft.Bindings[name] = map[string]modelconfig.Binding{"text_video": {GroupID: "g", Protocol: &modelconfig.ProtocolBinding{TemplateModel: "interface:cd545ac5f694b3b2"}}}
	for _, version := range []string{"2.1.5", "2.1.99"} {
		t.Run(version, func(t *testing.T) {
			fixture := strings.ReplaceAll(string(source), `"2.1.5"`, `"`+version+`"`)
			require.NoError(t, db.Model(&plugin).Updates(map[string]any{"version": version, "source": fixture}).Error)
			raw, err := common.Marshal(map[string]any{"configuration": draft, "model": name, "mode": "text_video", "input": map[string]any{"model": name, "prompt": "offline version regression"}})
			require.NoError(t, err)
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Params = gin.Params{{Key: "id", Value: "1"}}
			c.Request = httptest.NewRequest("POST", "/api/channel/1/model-configuration/check", bytes.NewReader(raw))
			c.Request.Header.Set("Content-Type", "application/json")
			CheckChannelModelConfiguration(c)
			var response map[string]any
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
			require.NotContains(t, recorder.Body.String(), "secret-must-not-appear")
			if version == "2.1.5" {
				require.Equal(t, true, response["success"], response)
				data := response["data"].(map[string]any)
				require.Equal(t, false, data["actualCall"])
				require.Contains(t, recorder.Body.String(), name)
				return
			}
			require.Equal(t, false, response["success"], response)
			params := response["message_params"].(map[string]any)
			require.Equal(t, "plugin_version", params["field"])
			require.Equal(t, version, params["version"])
			require.Equal(t, name, params["model"])
			require.Contains(t, response["message_key"], "update the host and plugin to compatible versions")
			require.NotContains(t, response["message_key"], "select a documented interface")
		})
	}
	for _, version := range []string{"2.0.0", "2.0.1", "2.0.2", "2.1.0", "2.1.1", "2.1.2", "2.1.3", "2.1.4", "2.1.5", "2.1.6", "2.1.7"} {
		require.True(t, modelconfig.ReviewedPluginVersion(version), version)
	}
	for _, version := range []string{"", "1.0.0", "2.1.8", "3.0.0", "2.1.4-preview", "2.1.6-beta.1", "2.1.7-beta.1"} {
		require.False(t, modelconfig.ReviewedPluginVersion(version), version)
	}
}

func TestChannelModelConfigurationControllerBoundary(t *testing.T) {
	previous := model.DB
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	model.DB = db
	t.Cleanup(func() { model.DB = previous })
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.ChannelModelConfiguration{}, &model.TaskPlugin{}))
	setting := `{"task_plugin_key":"paisio_media"}`
	require.NoError(t, db.Create(&model.Channel{Id: 1, Type: 61, Name: "isolated", Setting: &setting, Key: "isolated-secret-must-not-appear", Models: "existing", Status: 1}).Error)
	document := modelconfig.Empty("paisio_media")
	document.Groups["g"] = modelconfig.Group{Name: "group", Modes: map[string]modelconfig.Mode{"text_image": {Enabled: true, Input: map[string]any{"n": float64(1)}}}}
	document.Bindings["m"] = map[string]modelconfig.Binding{"text_image": {GroupID: "g"}}
	call := func(handler gin.HandlerFunc, payload any) *httptest.ResponseRecorder {
		raw, marshalErr := common.Marshal(payload)
		require.NoError(t, marshalErr)
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Params = gin.Params{{Key: "id", Value: "1"}}
		c.Set("id", 1)
		c.Request = httptest.NewRequest("POST", "/api/channel/1/model-configuration", bytes.NewReader(raw))
		c.Request.Header.Set("Content-Type", "application/json")
		handler(c)
		require.NotContains(t, recorder.Body.String(), "isolated-secret-must-not-appear")
		return recorder
	}
	saved := call(SaveChannelModelConfiguration, channelConfigurationSave{Configuration: document})
	require.Contains(t, saved.Body.String(), `"revision":1`)
	conflict := call(SaveChannelModelConfiguration, channelConfigurationSave{Configuration: document})
	require.Equal(t, 409, conflict.Code)
	restored := call(RestoreChannelModelConfiguration, map[string]any{"revision": 1, "expectedRevision": 1})
	require.Contains(t, restored.Body.String(), `"revision":2`)
	require.NoError(t, db.Create(&model.TaskPlugin{Key: "paisio_media", APIVersion: 1, Version: "1.0.0", Active: true, Enabled: true, Source: model.LongText(`
 export const meta={apiVersion:1,key:"paisio_media",name:"Boundary test",version:"1.0.0",author:{name:"test"},models:["m"],fetchMode:"per_task",protocols:[{name:"openai_image",models:["m"]}]};
 export const protocols={openai_image:{decodeRequest:function(ctx){return {requestBody:{operation:"image_generate",input:ctx.body.value,uploads:[]}}},render:function(){return {data:[]}}}};
 export function buildSubmitRequest(ctx){return {url:ctx.baseUrl+"/v1/images/generations",method:"POST",headers:{Authorization:"Bearer "+ctx.apiKey},body:ctx.requestBody.input};}
 export function parseSubmitResponse(){return {taskId:"test"}};export function buildQueryRequest(){return {url:"https://example.com"}};export function parseTaskResult(){return {status:"UNKNOWN"}};
 `)}).Error)
	fixture, fixtureErr := model.GetTaskPluginVersion("paisio_media", "")
	require.NoError(t, fixtureErr)
	_, fixtureErr = jsplugin.NewRegistry().Register(string(fixture.Source), jsplugin.Options{Key: "paisio_media"})
	require.NoError(t, fixtureErr)
	checked := call(CheckChannelModelConfiguration, map[string]any{"configuration": document, "model": "m", "mode": "text_image", "input": map[string]any{"prompt": "fixture"}})
	require.Contains(t, checked.Body.String(), `"actualCall":false`)
	mismatch := call(CheckChannelModelConfiguration, map[string]any{"configuration": document, "model": "m", "mode": "frames", "input": map[string]any{"prompt": "fixture"}})
	require.Contains(t, mismatch.Body.String(), `"success":false`)
	require.NotContains(t, mismatch.Body.String(), `"actualCall":false`)

	require.NotContains(t, checked.Body.String(), "configuration-check-placeholder")
	require.NotContains(t, checked.Body.String(), "Authorization")
	var row model.Channel
	require.NoError(t, db.First(&row, 1).Error)
	require.Equal(t, "isolated-secret-must-not-appear", row.Key)
	require.Equal(t, "existing", row.Models)
	// Metadata and offline request checking must consume the same installed
	// interface contract, without publishing its example model list.
	source, err := os.ReadFile(filepath.Join("..", "plugin-sources", "media-providers", "dist", "paisio_media.plugin.js"))
	require.NoError(t, err)
	compiled, err := jsplugin.CompilePlugin(string(source), jsplugin.Options{Key: "paisio_media"})
	require.NoError(t, err)
	require.NoError(t, db.Model(&model.TaskPlugin{}).Where("id = ?", fixture.Id).Updates(map[string]any{"version": compiled.Meta.Version, "source": string(source), "source_hash": compiled.SourceSHA256}).Error)
	previousRegistry := jsplugin.DefaultRegistry
	jsplugin.DefaultRegistry = jsplugin.NewRegistry()
	t.Cleanup(func() { jsplugin.DefaultRegistry = previousRegistry })
	_, err = jsplugin.DefaultRegistry.Register(string(source), jsplugin.Options{Key: "paisio_media"})
	require.NoError(t, err)
	options := call(GetTaskPluginOptions, nil)
	require.Contains(t, options.Body.String(), `"requiresModelDiscovery":true`)
	response := call(GetChannelModelConfiguration, nil)
	require.Contains(t, response.Body.String(), `"models":{}`)
	require.Contains(t, response.Body.String(), `"interfaces":{`)
	for id, raw := range compiled.Meta.ParameterInterfaces {
		entry := raw.(map[string]any)
		if entry["path"] != "/v1/videos" {
			continue
		}
		draft := modelconfig.Empty("paisio_media")
		parameters := map[string]modelconfig.Parameter{}
		mapping := map[string]string{}
		for field, raw := range entry["parameters"].(map[string]any) {
			data, _ := common.Marshal(raw)
			var parameter modelconfig.Parameter
			require.NoError(t, common.Unmarshal(data, &parameter))
			meta := parameter.Definition["x-channel-parameter"].(map[string]any)
			if meta["capabilities"].([]any)[0] != "base" {
				continue
			}
			parameters[field] = parameter
			mapping[field] = field
		}
		draft.Groups["g"] = modelconfig.Group{Name: "Document request fields", Modes: map[string]modelconfig.Mode{"text_video": {Enabled: true, StrictMapping: true, Input: map[string]any{}, Parameters: parameters, Mapping: mapping}}}
		draft.Bindings["actual-fetched-only"] = map[string]modelconfig.Binding{"text_video": {GroupID: "g", Protocol: &modelconfig.ProtocolBinding{TemplateModel: id, Confirmed: true}}}
		checked = call(CheckChannelModelConfiguration, map[string]any{"configuration": draft, "model": "actual-fetched-only", "mode": "text_video", "input": map[string]any{"prompt": "fixture", "duration": float64(6)}})
		require.Contains(t, checked.Body.String(), `"actualCall":false`)
		require.Contains(t, checked.Body.String(), `"duration":6`)
		require.Contains(t, checked.Body.String(), `actual-fetched-only`)
		draft.ExtraFields = map[string]modelconfig.ModelFields{"actual-fetched-only": {TemplateModel: id, Fields: map[string]string{"camera_lock": "boolean", "camera_offset": "integer"}}}
		checked = call(CheckChannelModelConfiguration, map[string]any{"configuration": draft, "model": "actual-fetched-only", "mode": "text_video", "input": map[string]any{"prompt": "fixture", "duration": float64(6), "camera_lock": false, "camera_offset": float64(0), "unknown_flag": true}})
		var preview struct {
			Success bool
			Data    struct {
				Request        struct{ Body map[string]any }
				FilteredFields []string
			}
		}
		require.NoError(t, common.Unmarshal(checked.Body.Bytes(), &preview))
		require.True(t, preview.Success, checked.Body.String())
		require.Equal(t, false, preview.Data.Request.Body["camera_lock"])
		require.Equal(t, float64(0), preview.Data.Request.Body["camera_offset"])
		require.Equal(t, []string{"unknown_flag"}, preview.Data.FilteredFields)
		require.NotContains(t, preview.Data.Request.Body, "unknown_flag")
		require.ErrorContains(t, modelconfig.Validate(draft), "confirm")
		// A machine-readable capability view must not leak channel settings,
		// prices or other models. Reading it does not add a model to routing.
		spec := draft.ExtraFields["actual-fetched-only"]
		spec.Confirmed = true
		draft.ExtraFields["actual-fetched-only"] = spec
		require.NoError(t, db.Create(&model.Channel{Id: 2, Type: 61, Name: "capability view", Setting: &setting, Key: "isolated-secret-must-not-appear", Models: "existing", Status: 1}).Error)
		_, err = model.SaveChannelModelConfiguration(t.Context(), 2, 1, draft.WithInterfaces(compiled.Meta.ParameterInterfaces), 0)
		require.NoError(t, err)
		view := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(view)
		ctx.Params = gin.Params{{Key: "id", Value: "2"}}
		ctx.Request = httptest.NewRequest("GET", "/api/channel/2/model-configuration?view=capabilities&model=actual-fetched-only", nil)
		GetChannelModelConfiguration(ctx)
		var contract struct {
			Success bool
			Data    struct {
				Inputs   map[string]modelconfig.InputContract
				Revision int64
			}
		}
		require.NoError(t, common.Unmarshal(view.Body.Bytes(), &contract))
		require.True(t, contract.Success, view.Body.String())
		require.Equal(t, int64(1), contract.Data.Revision)
		require.Equal(t, "extension", contract.Data.Inputs["video"].Fields["camera_lock"].Policy)
		require.NotContains(t, view.Body.String(), "isolated-secret")
		require.NotContains(t, view.Body.String(), "billing")
		require.NotContains(t, view.Body.String(), "channelModels")
		draft.ExtraFields = nil
		// Other models and shared modes must not block this model's offline check.
		draft.Bindings["actual-fetched-only"]["text_video"].Protocol.Confirmed = false
		group := draft.Groups["g"]
		group.Modes["text_image"] = modelconfig.Mode{Protocol: &modelconfig.ProtocolBinding{TemplateModel: "other-invalid-interface"}}
		draft.Bindings["other-unconfirmed-model"] = map[string]modelconfig.Binding{"text_image": {GroupID: "g", Protocol: &modelconfig.ProtocolBinding{TemplateModel: "other-invalid-interface"}}}
		check := func(input map[string]any) map[string]any {
			t.Helper()
			result := call(CheckChannelModelConfiguration, map[string]any{"configuration": draft, "model": "actual-fetched-only", "mode": "text_video", "input": input})
			var response map[string]any
			require.NoError(t, common.Unmarshal(result.Body.Bytes(), &response))
			return response
		}
		input := map[string]any{"prompt": "fixture", "duration": float64(6)}
		require.Equal(t, true, check(input)["success"])
		require.False(t, draft.Bindings["actual-fetched-only"]["text_video"].Protocol.Confirmed)
		require.Error(t, modelconfig.Validate(draft))
		draft.Revision = 2
		saveUnconfirmed := call(SaveChannelModelConfiguration, channelConfigurationSave{Configuration: draft, ExpectedRevision: 2})
		require.Contains(t, saveUnconfirmed.Body.String(), `"success":false`)
		require.Contains(t, saveUnconfirmed.Body.String(), `"message_key":"Model {{model}} / field protocol:`)
		var unchanged model.ChannelModelConfiguration
		require.NoError(t, db.Where("channel_id = ?", 1).Order("revision DESC").First(&unchanged).Error)
		require.Equal(t, int64(2), unchanged.Revision)
		var revisions int64
		require.NoError(t, db.Model(&model.ChannelModelConfiguration{}).Where("channel_id = ?", 1).Count(&revisions).Error)
		require.Equal(t, int64(2), revisions)
		// Exercise the actual installed JS codec, not merely Resolve: without the
		// forwarded policy it would still reject 77 outside the documented range.
		parameter := parameters["seconds"]
		parameter.Definition["x-business-allowed-values"] = "unlimited"
		parameters["seconds"] = parameter
		input["duration"] = float64(77)
		unrestricted := check(input)
		require.Equal(t, true, unrestricted["success"], unrestricted)
		data, _ := common.Marshal(unrestricted["data"])
		require.Contains(t, string(data), `"duration":77`)
		// An individual model's explicit restriction overrides the common policy.
		binding := draft.Bindings["actual-fetched-only"]["text_video"]
		binding.Parameters = map[string]modelconfig.Parameter{"seconds": {Type: "integer", Enum: []any{float64(5)}}}
		draft.Bindings["actual-fetched-only"]["text_video"] = binding
		restricted := check(input)
		require.Equal(t, false, restricted["success"])
		require.Equal(t, "seconds", restricted["message_params"].(map[string]any)["field"])
		// Individual no-restrictions also works without the shared flag.
		delete(parameter.Definition, "x-business-allowed-values")
		parameters["seconds"] = parameter
		individual := parameter
		individual.Definition = map[string]any{"type": "integer", "x-business-allowed-values": "unlimited"}
		binding.Parameters["seconds"] = individual
		require.Equal(t, true, check(input)["success"])
		for _, field := range []string{"resolution", "aspect_ration", "unrestrictedValueFields"} {
			input[field] = "client-value"
			filtered := check(input)
			require.Equal(t, true, filtered["success"], filtered)
			data := filtered["data"].(map[string]any)
			require.NotContains(t, data["resolvedInput"], field)
			wire, err := common.Marshal(data["request"])
			require.NoError(t, err)
			require.NotContains(t, string(wire), "client-value")
			delete(input, field)
		}
		delete(input, "prompt")
		require.Equal(t, "prompt", check(input)["message_params"].(map[string]any)["field"])
		input["prompt"], input["duration"] = "fixture", true
		require.Equal(t, false, check(input)["success"])
	}
	require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", 1).Update("type", 1).Error)
	invalid := call(GetChannelModelConfiguration, nil)
	require.Contains(t, invalid.Body.String(), `"success":false`)
}

func TestChannelModelConfigurationUnifiedOptionalSavedInput(t *testing.T) {
	file := os.Getenv("UNIFIED_OPTIONAL_CONFIG_FILE")
	if file == "" {
		t.Skip("explicit saved configuration required for isolated replay")
	}
	raw, err := os.ReadFile(file)
	require.NoError(t, err)
	var doc modelconfig.Document
	require.NoError(t, common.Unmarshal(raw, &doc))
	before, err := common.Marshal(doc)
	require.NoError(t, err)
	previous := model.DB
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	model.DB = db
	t.Cleanup(func() { model.DB = previous })
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.TaskPlugin{}))
	setting, baseURL := `{"task_plugin_key":"paisio_media"}`, "https://provider.invalid"
	require.NoError(t, db.Create(&model.Channel{Id: 13, Type: 61, Name: "isolated optional fixture", Setting: &setting, BaseURL: &baseURL, Key: "never-use-real-credentials", Status: 1}).Error)
	source, err := os.ReadFile(filepath.Join("..", "plugin-sources", "media-providers", "dist", "paisio_media.plugin.js"))
	require.NoError(t, err)
	require.NoError(t, db.Create(&model.TaskPlugin{Key: "paisio_media", APIVersion: 1, Version: "2.1.5", Source: model.LongText(source), Active: true, Enabled: true}).Error)
	name := "seedance2-4-2-fast-720p"
	for _, test := range []struct {
		name  string
		input map[string]any
		ok    bool
	}{
		{"absent", map[string]any{"prompt": "offline fixture", "seconds": 10, "aspect_ratio": "3:4"}, true},
		{"extra", map[string]any{"prompt": "offline fixture", "seconds": 10, "aspect_ratio": "3:4", "resolution": "720p"}, true},
		{"ignored-invalid", map[string]any{"prompt": "offline fixture", "seconds": 10, "aspect_ratio": "3:4", "resolution": map[string]any{"bad": true}, "watermark": false, "unknown": 0}, true},
		{"supported-invalid", map[string]any{"prompt": "offline fixture", "seconds": 11, "aspect_ratio": "3:4"}, false},
		{"required-absent", map[string]any{"seconds": 10}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			raw, err := common.Marshal(map[string]any{"configuration": doc, "model": name, "mode": "text_video", "input": test.input})
			require.NoError(t, err)
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Params = gin.Params{{Key: "id", Value: "13"}}
			c.Request = httptest.NewRequest("POST", "/api/channel/13/model-configuration/check", bytes.NewReader(raw))
			c.Request.Header.Set("Content-Type", "application/json")
			CheckChannelModelConfiguration(c)
			var response map[string]any
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
			require.Equal(t, test.ok, response["success"], response)
			require.NotContains(t, recorder.Body.String(), "never-use-real-credentials")
			if !test.ok {
				return
			}
			data := response["data"].(map[string]any)
			require.Equal(t, false, data["actualCall"])
			input := data["resolvedInput"].(map[string]any)
			require.NotContains(t, input, "resolution")
			require.NotContains(t, input, "watermark")
			require.NotContains(t, input, "unknown")
			body := data["request"].(map[string]any)["body"].(map[string]any)
			require.Equal(t, float64(10), body["duration"])
			require.Equal(t, "3:4", body["aspect_ratio"])
			require.NotContains(t, body, "resolution")
		})
	}
	after, err := common.Marshal(doc)
	require.NoError(t, err)
	require.Equal(t, string(before), string(after))
}
