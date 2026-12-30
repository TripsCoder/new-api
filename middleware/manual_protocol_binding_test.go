package middleware

import (
	"context"
	"fmt"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/pkg/modelconfig"
	adaptor "github.com/QuantumNous/new-api/relay/channel/task/jsplugin"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/schema"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestManualProtocolBindingFullRequestAndDiscoveryAbsence(t *testing.T) {
	cases := []struct {
		name   string
		driver gorm.Dialector
		kind   common.DatabaseType
	}{{"sqlite", sqlite.Open(":memory:"), common.DatabaseTypeSQLite}}
	if dsn := os.Getenv("CHANNEL_CONFIG_TEST_MYSQL_DSN"); dsn != "" {
		require.Contains(t, dsn, "127.0.0.1:33177")
		require.Contains(t, dsn, "/six_config_test")
		cases = append(cases, struct {
			name   string
			driver gorm.Dialector
			kind   common.DatabaseType
		}{"mysql", mysql.Open(dsn), common.DatabaseTypeMySQL})
	}
	if dsn := os.Getenv("CHANNEL_CONFIG_TEST_POSTGRES_DSN"); dsn != "" {
		require.Contains(t, dsn, "port=54377")
		require.Contains(t, dsn, "dbname=six_config_test")
		cases = append(cases, struct {
			name   string
			driver gorm.Dialector
			kind   common.DatabaseType
		}{"postgres", postgres.Open(dsn), common.DatabaseTypePostgreSQL})
	}
	if os.Getenv("CHANNEL_CONFIG_TEST_REQUIRE_THREE") == "1" {
		require.Len(t, cases, 3)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			oldDB := model.DB
			oldRegistry := pluginruntime.DefaultRegistry
			oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
			db, err := gorm.Open(tc.driver, &gorm.Config{Logger: logger.Default.LogMode(logger.Silent), NamingStrategy: schema.NamingStrategy{TablePrefix: fmt.Sprintf("mb%x_", time.Now().UnixNano())}})
			require.NoError(t, err)
			model.DB = db
			common.SetDatabaseTypes(tc.kind, common.DatabaseTypeSQLite)
			pluginruntime.DefaultRegistry = pluginruntime.NewRegistry()
			t.Cleanup(func() {
				require.NoError(t, db.Migrator().DropTable(&model.Ability{}, &model.TaskPlugin{}, &model.ChannelModelConfiguration{}, &model.Channel{}))
				model.DB = oldDB
				pluginruntime.DefaultRegistry = oldRegistry
				common.SetDatabaseTypes(oldMain, oldLog)
			})
			require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.ChannelModelConfiguration{}, &model.Ability{}, &model.TaskPlugin{}))
			source, err := os.ReadFile("../testdata/legacy-plugins/media-providers/dist/paisio_media.plugin.js")
			require.NoError(t, err)
			plugin, err := pluginruntime.DefaultRegistry.Register(string(source), pluginruntime.Options{})
			require.NoError(t, err)
			template := ""
			raw, err := modelconfig.ProviderCatalog("paisio_media")
			require.NoError(t, err)
			for name, raw := range raw.(map[string]any)["models"].(map[string]any) {
				item := raw.(map[string]any)
				modes, _ := item["modes"].(map[string]any)
				if _, ok := modes["text_image"]; ok {
					template = name
					break
				}
			}
			require.NotEmpty(t, template)
			setting := `{"task_plugin_key":"paisio_media"}`
			ch := model.Channel{Id: 431, Type: 61, Status: 1, Models: "future-image", Key: "isolated-no-network", Setting: &setting}
			require.NoError(t, db.Create(&ch).Error)
			document := modelconfig.Empty("paisio_media")
			document.Groups["g"] = modelconfig.Group{Name: "manual", Modes: map[string]modelconfig.Mode{"text_image": {Enabled: true, Input: map[string]any{}, Protocol: &modelconfig.ProtocolBinding{TemplateModel: template, Confirmed: true}}}}
			document.Bindings["future-image"] = map[string]modelconfig.Binding{"text_image": {GroupID: "g"}}
			saved, err := model.SaveChannelModelConfiguration(context.Background(), ch.Id, 1, document, 0)
			require.NoError(t, err)
			router := gin.New()
			reached := false
			router.POST("/v1/images/generations", PinTaskPluginEndpoint(), PrepareTaskPluginEndpoint(), func(c *gin.Context) {
				reached = true
				pin := c.MustGet(pluginruntime.ContextKeyPinnedEndpoint).(pluginruntime.PinnedEndpoint)
				require.Equal(t, plugin, pin.Plugin)
				require.True(t, pin.Candidates[0].ConfigurationBound)
				info := &relaycommon.RelayInfo{TaskRelayInfo: &relaycommon.TaskRelayInfo{}, OriginModelName: "future-image", ChannelMeta: &relaycommon.ChannelMeta{ChannelId: ch.Id, UpstreamModelName: "future-image", ChannelType: 61, ChannelBaseUrl: "https://provider.invalid", ApiKey: "isolated"}}
				require.Nil(t, adaptor.New(plugin).ValidateRequestAndSetAction(c, info))
				body := c.MustGet("task_request").(map[string]any)
				require.Equal(t, template, body["protocolTemplate"])
				c.Status(204)
			})
			// No discovery endpoint exists in the fixture: absence cannot prevent routing.
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest("POST", "/v1/images/generations", strings.NewReader(`{"model":"future-image","prompt":"fixture"}`))
			request.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(recorder, request)
			require.True(t, reached)
			require.Equal(t, 204, recorder.Code, recorder.Body.String())
			current, err := model.GetChannelModelConfiguration(context.Background(), ch.Id, 0)
			require.NoError(t, err)
			require.Equal(t, saved, current)
			require.NoError(t, db.First(&ch, 431).Error)
			require.Equal(t, "isolated-no-network", ch.Key)
			require.Equal(t, "future-image", ch.Models)
			require.Equal(t, 1, ch.Status)
			require.NoError(t, db.Create(&model.TaskPlugin{Key: document.Provider, Version: "2.0.0", Active: true, Enabled: true, Source: "isolated-fixture", SourceHash: "isolated"}).Error)
			saved.Bindings["second-future-image"] = map[string]modelconfig.Binding{"text_image": {GroupID: "g"}}
			saved, err = model.SaveChannelModelConfiguration(context.Background(), ch.Id, 1, saved, saved.Revision, true)
			require.NoError(t, err)
			require.NoError(t, db.First(&ch, 431).Error)
			require.Equal(t, "future-image,second-future-image", ch.Models)
			t.Run("channel protocol", testChannelProtocol)
			require.Equal(t, "isolated-no-network", ch.Key)
			require.Equal(t, 1, ch.Status)
			var ability model.Ability
			require.NoError(t, db.Where("channel_id = ? AND model = ?", ch.Id, "second-future-image").First(&ability).Error)
			require.True(t, ability.Enabled)
			saved, err = model.SaveChannelModelConfiguration(context.Background(), ch.Id, 1, saved, saved.Revision, true)
			require.NoError(t, err)
			require.NoError(t, db.First(&ch, 431).Error)
			require.Equal(t, "future-image,second-future-image", ch.Models)

		})
	}
}

// A release checkout can additionally supply the real two-protocol driver.
// The normal host suite uses only a minimal self-contained v1 fixture.
func testChannelProtocol(t *testing.T) {
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		var version string
		require.NoError(t, model.DB.Raw("SELECT sqlite_version()").Scan(&version).Error)
		t.Log("SQLite", version)
	}
	const name = "custom-873"
	source := `
export const meta={apiVersion:1,key:"fenglang_video",name:"Video",version:"2.3.0",author:{name:"Test"},
  fetchMode:"per_task",models:["seedance-2.5","doubao-seedance-2-6-261215"],protocols:["openai_video"],
  channelConfig:{type:"object",properties:{taskProtocolModel:{type:"object",title:"Protocol",additionalProperties:{type:"string",title:"Protocol",enum:["seedance-2.5","doubao-seedance-2-6-261215"]}}}},
  usageSchema:{seconds:{type:"number",unit:"second",description:{en:"Video generation unit price",zh:"视频生成单价"}}},
  usageProfiles:[{models:["doubao-seedance-2-6-261215"],examples:[{label:"Sample",facts:{tokens:500}}],schema:{tokens:{type:"number",unit:"token",description:{en:"Video generation token unit price",zh:"视频生成 Token 单价"}}}}]}
export const protocols={openai_video:{decodeRequest(ctx){return {kind:"submit",model:ctx.model,action:"video_generate",requestBody:{operation:"video_generate",input:ctx.body.value}}},render(){return {}}}}
export function buildSubmitRequest(ctx){return {method:"POST",url:ctx.baseUrl+"/videos",body:{model:ctx.upstreamModel,duration:ctx.requestBody.input.duration}}}
export function extractUsage(ctx){if(!ctx.config.taskProtocolModel[ctx.model])throw new Error("missing config");return {tokens:ctx.requestBody.input.duration*100}}
export function parseSubmitResponse(){return {}}
export function buildQueryRequest(){return {}}
export function parseTaskResult(){return {}}
export function listArtifacts(){return []}
export function buildContentRequest(){return {}}
`
	if file := os.Getenv("CHANNEL_PROTOCOL_TEST_DRIVER"); file != "" {
		raw, err := os.ReadFile(file)
		require.NoError(t, err)
		source = string(raw)
	}
	p, err := pluginruntime.DefaultRegistry.Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	setting := `{"task_plugin_key":"fenglang_video"}`
	ch := model.Channel{Id: 432, Type: 61, Group: "default", Models: name, Status: 1, Setting: &setting, Key: "fixture", OtherSettings: `{"plugin_config":{"taskProtocolModel":{"custom-873":"doubao-seedance-2-6-261215"}}}`}
	require.Error(t, model.ValidateTaskProtocolModels(&ch, p, nil))
	cfg, err := p.ValidateChannelConfig(ch.GetOtherSettings().PluginConfig)
	require.NoError(t, err)
	require.NoError(t, model.ValidateTaskProtocolModels(&ch, p, cfg))
	require.NoError(t, model.DB.Create(&ch).Error)
	competing := ch
	competing.Id = 433
	require.NoError(t, model.ValidateTaskProtocolModels(&competing, p, cfg))
	require.ErrorContains(t, model.ValidateTaskProtocolModels(&competing, p, []byte(`{"taskProtocolModel":{"custom-873":"seedance-2.5"}}`)), "same protocol")
	require.NoError(t, model.DB.First(&ch, 432).Error)
	require.JSONEq(t, string(cfg), string(ch.GetOtherSettings().PluginConfig))
	model.InitChannelCache()
	require.NotContains(t, p.Meta.Models, name)
	require.Empty(t, model.TaskRoutingGeneration().LookupEndpointCandidates("POST", "/v1/videos", "seedance-2.99"))
	pricing := func(expr string) error {
		return model.ValidateModelPricing(name, model.PricingValues{billing_setting.PluginBillingExprOption: map[string]any{"fenglang_video": expr}})
	}
	require.NoError(t, pricing(`u("tokens") * 2`))
	require.Error(t, pricing(`u("seconds") * 2`))
	router := gin.New()
	router.POST("/v1/videos", PinTaskPluginEndpoint(), PrepareTaskPluginEndpoint(), func(c *gin.Context) {
		pin := c.MustGet(pluginruntime.ContextKeyPinnedEndpoint).(pluginruntime.PinnedEndpoint)
		require.Equal(t, name, pin.Model)
		info := &relaycommon.RelayInfo{TaskRelayInfo: &relaycommon.TaskRelayInfo{}, OriginModelName: name, ChannelMeta: &relaycommon.ChannelMeta{ChannelId: ch.Id, ChannelOtherSettings: ch.GetOtherSettings(), UpstreamModelName: name, ChannelType: 61, ChannelBaseUrl: "https://supplier.example", ApiKey: "fixture"}}
		selected := info.ChannelOtherSettings.PluginConfig
		info.ChannelOtherSettings.PluginConfig = []byte(`{"taskProtocolModel":{"custom-873":"seedance-2.5"}}`)
		require.NotNil(t, adaptor.New(pin.Plugin).ValidateRequestAndSetAction(c, info))
		info.ChannelOtherSettings.PluginConfig = selected
		a := adaptor.New(pin.Plugin)
		a.Init(info)
		require.Nil(t, a.ValidateRequestAndSetAction(c, info))
		usage, err := a.ExtractUsageFactsValidated(c, info)
		require.NoError(t, err)
		require.Contains(t, usage, "tokens")
		body, err := a.BuildRequestBody(c, info)
		require.NoError(t, err)
		var sent map[string]any
		require.NoError(t, common.DecodeJson(body, &sent))
		require.Equal(t, name, sent["model"])
		require.EqualValues(t, 5, sent["duration"])
		require.NotContains(t, sent, "taskProtocolModel")
		c.Status(204)
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/videos", strings.NewReader(`{"model":"custom-873","prompt":"fixture","resolution":"720p","duration":5,"taskProtocolModel":"seedance-2.5"}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)
	require.Equal(t, 204, rec.Code, rec.Body.String())
	require.NoError(t, model.DB.Model(&ch).Update("settings", `{"plugin_config":{"taskProtocolModel":{"custom-873":"seedance-2.5"}}}`).Error)
	model.InitChannelCache()
	require.NoError(t, pricing(`u("seconds") * 2`))
	require.Error(t, pricing(`u("tokens") * 2`))
	require.NoError(t, model.DB.Model(&ch).Update("status", 2).Error)
	model.InitChannelCache()
	require.Empty(t, model.TaskRoutingGeneration().LookupEndpointCandidates("POST", "/v1/videos", name))
}
