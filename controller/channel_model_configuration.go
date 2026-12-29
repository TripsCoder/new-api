package controller

import (
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/pkg/modelconfig"
	"github.com/QuantumNous/new-api/plugins"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func modelConfigurationChannel(c *gin.Context) (*model.Channel, string, error) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		return nil, "", errors.New("invalid channel id")
	}
	channel, err := model.GetChannelById(id, false)
	if err != nil {
		return nil, "", err
	}
	var setting struct {
		TaskPluginKey string `json:"task_plugin_key"`
	}
	if channel.Setting != nil {
		if err = common.Unmarshal([]byte(*channel.Setting), &setting); err != nil {
			return nil, "", errors.New("invalid channel settings")
		}
	}
	key := setting.TaskPluginKey
	if channel.Type != 61 || !modelconfig.SupportedProvider(key) {
		return nil, "", errors.New("model configuration is available only for the six reviewed providers")
	}
	return channel, key, nil
}
func GetChannelModelConfiguration(c *gin.Context) {
	channel, key, err := modelConfigurationChannel(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	document, err := model.GetChannelModelConfiguration(c.Request.Context(), channel.Id, 0)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		document = modelconfig.Empty(key)
	} else if err != nil {
		common.ApiError(c, err)
		return
	}
	// Keep the existing channel-read permission. A configuration client may
	// fetch one model without receiving other models, prices or credentials.
	if c.Query("view") == "capabilities" {
		name := c.Query("model")
		if name == "" || document.Provider != key || len(document.Bindings[name]) == 0 {
			common.ApiErrorMsg(c, "Select a configured model and generation mode")
			return
		}
		plugin, err := configurationPlugin(key)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		if plugin == nil || !modelconfig.ReviewedProviderPluginVersion(key, plugin.Meta.Version) || len(plugin.Meta.ParameterInterfaces) == 0 {
			common.ApiErrorMsg(c, "Activate the reviewed version 2 plugin before a real call")
			return
		}
		scoped, err := modelconfig.InputCheckDocument(document.WithInterfaces(plugin.Meta.ParameterInterfaces), name)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		contracts, err := scoped.InputContracts(name)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		common.ApiSuccess(c, gin.H{"model": name, "revision": document.Revision, "pluginVersion": plugin.Meta.Version, "pluginSourceSHA256": plugin.SourceSHA256, "inputs": contracts})
		return
	}
	versions, err := model.ListChannelModelConfigurationVersions(c.Request.Context(), channel.Id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	catalog, err := modelconfig.ProviderCatalog(key)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	// Copy before projecting: the embedded compatibility catalog is immutable.
	raw, err := common.Marshal(catalog)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	var projection map[string]any
	if err = common.Unmarshal(raw, &projection); err != nil {
		common.ApiError(c, err)
		return
	}
	delete(projection, "interfaces")
	pluginVersion := ""
	compiled, err := configurationPlugin(key)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if compiled != nil {
		pluginVersion = compiled.Meta.Version
		if len(compiled.Meta.ParameterInterfaces) > 0 {
			projection["interfaces"] = compiled.Meta.ParameterInterfaces
			projection["models"] = map[string]any{}
		}
	}
	common.ApiSuccess(c, gin.H{"configuration": document, "versions": versions, "catalog": projection, "pluginVersion": pluginVersion, "channelModels": channel.Models})
}

// Use the active source, including during a registry refresh. Never take a
// parameter schema from the editor or another channel's request.
func configurationPlugin(key string) (*jsplugin.LoadedPlugin, error) {
	installed, err := model.GetTaskPluginVersion(key, "")
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && installed.Source == "" && installed.SourceHash == "") {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if compiled, ok := jsplugin.DefaultRegistry.Generation().Get(key); ok && compiled.SourceSHA256 == installed.SourceHash && compiled.Meta.Version == installed.Version {
		return compiled, nil
	}
	return jsplugin.CompilePlugin(string(installed.Source), jsplugin.Options{Key: key})
}

func configurationForSave(d modelconfig.Document) (modelconfig.Document, error) {
	plugin, err := configurationPlugin(d.Provider)
	if err != nil {
		return d, err
	}
	if plugin == nil || len(plugin.Meta.ParameterInterfaces) == 0 {
		if len(d.ExtraFields) > 0 {
			return d, errors.New("activate a plugin with documented interfaces before adding fields")
		}
		return d, nil
	}
	return d.WithInterfaces(plugin.Meta.ParameterInterfaces), nil
}

type channelConfigurationSave struct {
	AddModels        []string             `json:"addModels"`
	RemoveModels     []string             `json:"removeModels"`
	ExpectedModels   string               `json:"expectedModels"`
	AddBoundModels   bool                 `json:"addBoundModels"`
	ExpectedRevision int64                `json:"expectedRevision"`
	Configuration    modelconfig.Document `json:"configuration"`
}

func SaveChannelModelConfiguration(c *gin.Context) {
	channel, key, err := modelConfigurationChannel(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	var request channelConfigurationSave
	if err = c.ShouldBindJSON(&request); err != nil {
		common.ApiErrorMsg(c, "Invalid model configuration JSON")
		return
	}
	if request.Configuration.Provider != key {
		common.ApiErrorMsg(c, "Configuration does not belong to this channel provider")
		return
	}
	request.Configuration, err = configurationForSave(request.Configuration)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	var batch [][]string
	if request.AddModels != nil {
		batch = append(batch, request.AddModels)
	}
	applyRoutes := request.AddModels != nil || request.AddBoundModels
	result, err := model.SaveChannelModelConfigurationRoutes(c.Request.Context(), channel.Id, c.GetInt("id"), request.Configuration, request.ExpectedRevision, applyRoutes, request.RemoveModels, request.ExpectedModels, batch...)
	if errors.Is(err, model.ErrModelConfigurationConflict) {
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "Channel model configuration changed; reload before saving"})
		return
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if applyRoutes || len(request.RemoveModels) > 0 {
		model.InitChannelCache()
	}
	common.ApiSuccess(c, result)
}
func RestoreChannelModelConfiguration(c *gin.Context) {
	channel, key, err := modelConfigurationChannel(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	var request struct {
		Revision         int64 `json:"revision"`
		ExpectedRevision int64 `json:"expectedRevision"`
	}
	if c.ShouldBindJSON(&request) != nil || request.Revision <= 0 {
		common.ApiErrorMsg(c, "Select a saved configuration version")
		return
	}
	document, err := model.GetChannelModelConfiguration(c.Request.Context(), channel.Id, request.Revision)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if document.Provider != key {
		common.ApiErrorMsg(c, "Configuration does not belong to this channel provider")
		return
	}
	document, err = configurationForSave(document)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	result, err := model.SaveChannelModelConfiguration(c.Request.Context(), channel.Id, c.GetInt("id"), document, request.ExpectedRevision)
	if errors.Is(err, model.ErrModelConfigurationConflict) {
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "Channel model configuration changed; reload before saving"})
		return
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, result)
}
func CheckChannelModelConfiguration(c *gin.Context) {
	channel, key, err := modelConfigurationChannel(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	var request struct {
		Configuration modelconfig.Document `json:"configuration"`
		Capabilities  bool                 `json:"capabilities"`
		Model         string               `json:"model"`
		Mode          string               `json:"mode"`
		Input         map[string]any       `json:"input"`
	}
	if c.ShouldBindJSON(&request) != nil {
		common.ApiError(c, modelConfigurationInputError(request.Model, errors.New("Invalid model configuration JSON")))
		return
	}
	if request.Configuration.Provider != key {
		common.ApiError(c, modelConfigurationInputError(request.Model, errors.New("Configuration does not belong to this channel provider")))
		return
	}
	loaded, err := configurationPlugin(key)
	if err == nil && loaded == nil {
		var source string
		source, err = plugins.Source(key)
		if err == nil {
			loaded, err = jsplugin.CompilePlugin(source, jsplugin.Options{Key: key})
		}
	}
	if err != nil {
		common.ApiError(c, modelConfigurationInputError(request.Model, errors.New("Task plugin could not be loaded")))
		return
	}
	request.Configuration, err = modelconfig.InputCheckDocument(request.Configuration.WithInterfaces(loaded.Meta.ParameterInterfaces), request.Model)
	if err != nil {
		common.ApiError(c, modelConfigurationInputError(request.Model, err))
		return
	}
	operation := "video_generate"
	if strings.HasSuffix(request.Mode, "image") {
		operation = "image_generate"
	}
	if request.Mode == "edit_image" {
		operation = "image_edit"
	}
	protocol := "openai_video"
	decodeOperation := "generate"
	if strings.HasSuffix(request.Mode, "image") {
		protocol = "openai_image"
	}
	if request.Mode == "edit_image" {
		decodeOperation = "edit"
	}
	// Match the actual final decoder before applying the channel overlay.
	decoded, err := loaded.Engine.CallPath(c.Request.Context(), "protocols", []string{protocol, "decodeRequest"}, map[string]any{
		"model": request.Model, "upstreamModel": request.Model, "operation": decodeOperation,
		"body": map[string]any{"kind": "json", "value": request.Input},
	})
	if err != nil {
		common.ApiError(c, modelConfigurationInputError(request.Model, err))
		return
	}
	wrapper, ok := decoded.(map[string]any)
	if !ok {
		common.ApiError(c, modelConfigurationInputError(request.Model, errors.New("Invalid task decoder result")))
		return
	}
	body, ok := wrapper["requestBody"].(map[string]any)
	if !ok {
		common.ApiError(c, modelConfigurationInputError(request.Model, errors.New("Invalid task decoder body")))
		return
	}
	original, ok := body["input"].(map[string]any)
	if !ok {
		common.ApiError(c, modelConfigurationInputError(request.Model, errors.New("Invalid decoded task input")))
		return
	}
	body["operation"] = operation
	prepared, err := request.Configuration.PrepareRequest(request.Model, body, false, true, loaded.Meta.Version)
	if err != nil {
		common.ApiError(c, modelConfigurationInputError(request.Model, err))
		return
	}
	if !prepared.Unified && prepared.Mode != request.Mode && !request.Capabilities {
		common.ApiError(c, modelConfigurationInputError(request.Model, errors.New("Input references do not match the selected generation mode")))
		return
	}
	body = prepared.Body
	input, definition, actualMode := prepared.Input, prepared.Definition, prepared.Mode
	// No WithFetcher is installed: hooks cannot send network requests. Real
	// credentials are neither read from the channel nor included in results.
	ctx := map[string]any{"model": request.Model, "upstreamModel": request.Model, "baseUrl": channel.GetBaseURL(), "apiKey": "configuration-check-placeholder", "publicTaskId": "task_configuration_check_0001", "requestBody": body, "files": body["uploads"]}
	var output map[string]any
	err = loaded.Engine.CallInto(c.Request.Context(), &output, "buildSubmitRequest", ctx)
	if err != nil {
		common.ApiError(c, modelConfigurationInputError(request.Model, err))
		return
	}
	bodyType, _ := output["bodyType"].(string)
	if err := modelconfig.ApplyExtraFields(prepared.Extra, output["body"], bodyType, loaded.Meta.PreservesJSONOrder()); err != nil {
		common.ApiError(c, modelConfigurationInputError(request.Model, err))
		return
	}
	for field, value := range prepared.Extra {
		input[field] = value
	}
	delete(output, "headers")
	delete(output, "credentialless")
	mapping := map[string]string{}
	for field, target := range definition.Mapping {
		mapping[field] = target
	}
	if b, ok := request.Configuration.Bindings[request.Model][actualMode]; ok {
		for field, target := range b.Mapping {
			mapping[field] = target
		}
	}
	explicitTargets := map[string]bool{}
	for field := range original {
		target := field
		if mapped, ok := mapping[field]; ok {
			target = mapped
		}
		explicitTargets[target] = true
	}
	defaultsAdded := map[string]any{}
	for field, value := range input {
		if !explicitTargets[field] {
			defaultsAdded[field] = value
		}
	}
	ignored := []string{}
	for field := range original {
		if mapping[field] == "@ignore" {
			ignored = append(ignored, field)
		}
	}
	sort.Strings(ignored)
	common.ApiSuccess(c, gin.H{"kind": "input_check", "pluginVersion": loaded.Meta.Version, "pluginSourceSHA256": loaded.SourceSHA256, "configurationRevision": request.Configuration.Revision, "filteredFields": definition.FilteredFields, "actualCall": false, "message": "Input checked; no request was sent", "request": output, "actualMode": actualMode, "resolvedInput": input, "defaultsAdded": defaultsAdded, "ignoredFields": ignored})
}

func GetChannelModelConfigurationAvailability(c *gin.Context) {
	_, key, err := modelConfigurationChannel(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, service.GetReviewedProviderAvailability(c.Request.Context(), key))
}
