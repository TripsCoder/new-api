package jsplugin

import (
	"errors"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/modelconfig"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"maps"
	"strings"
)

const channelConfigurationPinKey = "channel_model_configuration_pin"

type requestConfigurationPin struct {
	// Keep the input of the most recent overlay so it can be undone before
	// the next final decoder. Each channel revision remains pinned separately.
	Original  map[string]any
	Documents map[int]*modelconfig.Document
	Applied   bool
}

func copyNormalizedRequest(value any) (map[string]any, error) {
	raw, err := common.Marshal(jsonValue(value))
	if err != nil {
		return nil, err
	}
	var result map[string]any
	if err = common.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	if result == nil {
		return nil, errors.New("invalid normalized task request")
	}
	return result, nil
}
func (a *TaskAdaptor) applyChannelModelConfiguration(c *gin.Context, info *relaycommon.RelayInfo) error {
	a.extraFields = nil
	if !modelconfig.SupportedProvider(a.plugin.Meta.Key) || info.ChannelId <= 0 {
		return nil
	}
	// This member is host-owned. A legacy caller must not inject it, even
	// when the channel has no saved configuration.
	if raw, exists := c.Get("task_request"); exists {
		if body, ok := raw.(map[string]any); ok {
			body = maps.Clone(body)
			delete(body, "protocolTemplate")
			delete(body, "manualInterfaceFields")
			c.Set("task_request", body)
		}
	}
	var pin *requestConfigurationPin
	if value, exists := c.Get(channelConfigurationPinKey); exists {
		var ok bool
		pin, ok = value.(*requestConfigurationPin)
		if !ok || pin == nil {
			return errors.New("invalid channel configuration pin")
		}
	} else {
		pin = &requestConfigurationPin{Documents: map[int]*modelconfig.Document{}}
		c.Set(channelConfigurationPinKey, pin)
	}
	document, seen := pin.Documents[info.ChannelId]
	if !seen {
		if model.DB == nil {
			return nil
		}
		loaded, err := model.GetChannelModelConfiguration(c.Request.Context(), info.ChannelId, 0)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			pin.Documents[info.ChannelId] = nil
			return nil
		}
		if err != nil {
			return err
		}
		document = &loaded
		pin.Documents[info.ChannelId] = document
	}
	// No configuration means no request conversion/copying. This matters for
	// ordinary image calls carrying large data URLs or multipart file references.
	if document == nil {
		return nil
	}
	if document.Provider != a.plugin.Meta.Key {
		return errors.New("channel configuration provider does not match the selected plugin")
	}
	raw, present := c.Get("task_request")
	if !present {
		return errors.New("normalized task request is missing")
	}
	normalized, ok := raw.(map[string]any)
	if !ok {
		var err error
		normalized, err = copyNormalizedRequest(raw)
		if err != nil {
			return err
		}
	}
	selected := info.OriginModelName
	if _, exists := document.Bindings[selected]; !exists {
		selected = info.UpstreamModelName
	}
	if _, exists := document.Bindings[selected]; !exists {
		canonical := modelconfig.CanonicalReviewedModelName(document.Provider, info.UpstreamModelName)
		for candidate := range document.Bindings {
			if modelconfig.CanonicalReviewedModelName(document.Provider, candidate) == canonical {
				selected = candidate
				break
			}
		}
	}
	// A standalone release owns the entire request. Only a pre-existing
	// channel price may override the normal plugin billing configuration.
	if len(a.plugin.Meta.ParameterInterfaces) == 0 && !modelconfig.LegacyParameterVersion(a.plugin.Meta.Key, a.plugin.Meta.Version) {
		operation, _ := normalized["operation"].(string)
		input, _ := normalized["input"].(map[string]any)
		// The official registry requires the same spelling as the built-in
		// MiniMax driver. Historical XCM prices use the vendor spelling.
		if _, ok := document.Bindings[selected]; !ok && document.Provider == "xcmapi_media" && selected == "MiniMax-H3" {
			selected = "minimax-h3"
		}
		price, mode, err := modelconfig.SavedPricing(*document, selected, operation, input, normalized["uploads"])
		if err != nil {
			return err
		}
		if mode == "" || (!price.Cost.Confirmed && (price.Billing == nil || !price.Billing.Confirmed)) {
			return nil
		}
		pin.Original = normalized
		pin.Applied = true
		c.Set(modelconfig.ContextKeyPricingTime, a.submissionTime)
		c.Set(modelconfig.ContextKeyRevision, document.Revision)
		c.Set(modelconfig.ContextKeyResolvedMode, modelconfig.ResolvedMode{PricingTimestamp: a.submissionTime, Revision: document.Revision, Model: selected, Mode: mode, Definition: price})
		return nil
	}
	// Manual contracts can be staged while a legacy version remains active.
	// They must not change or disable its existing request/price behavior.
	if !modelconfig.ReviewedProviderPluginVersion(a.plugin.Meta.Key, a.plugin.Meta.Version) {
		for mode, binding := range document.Bindings[selected] {
			if binding.Protocol != nil || document.Groups[binding.GroupID].Modes[mode].Protocol != nil {
				return nil
			}
		}
	}
	scoped := document.WithInterfaces(a.plugin.Meta.ParameterInterfaces)
	form := strings.HasPrefix(c.ContentType(), "multipart/") || c.ContentType() == "application/x-www-form-urlencoded"
	prepared, err := scoped.PrepareRequest(selected, normalized, form, false, a.plugin.Meta.Version)
	if err != nil {
		return err
	}
	if prepared.Body == nil {
		return nil
	}
	if a.plugin.Meta.PreservesJSONOrder() {
		return errors.New("channel configuration is not supported by JSON-order-preserving task plugins")
	}
	a.extraFields = prepared.Extra
	body, definition, mode := prepared.Body, prepared.Definition, prepared.Mode
	pin.Original = normalized
	pin.Applied = true
	c.Set("task_request", body)
	c.Set(modelconfig.ContextKeyPricingTime, a.submissionTime)
	c.Set(modelconfig.ContextKeyRevision, document.Revision)
	c.Set(modelconfig.ContextKeyResolvedMode, modelconfig.ResolvedMode{PricingTimestamp: a.submissionTime, Revision: document.Revision, Model: selected, Mode: mode, Definition: definition})
	return nil
}

// Undo only our previous overlay before the next final plugin decoder runs.
// A new decoder's private request must never be replaced afterwards.
func restoreChannelConfigurationInput(c *gin.Context) error {
	value, exists := c.Get(channelConfigurationPinKey)
	if !exists {
		return nil
	}
	pin, ok := value.(*requestConfigurationPin)
	if !ok || pin == nil {
		return errors.New("invalid channel configuration pin")
	}
	if !pin.Applied {
		return nil
	}
	c.Set("task_request", pin.Original)
	c.Set(modelconfig.ContextKeyRevision, int64(0))
	c.Set(modelconfig.ContextKeyPricingTime, int64(0))
	c.Set(modelconfig.ContextKeyResolvedMode, nil)
	c.Set(modelconfig.ContextKeyUpstreamCost, nil)
	pin.Applied = false
	return nil
}

// PinChannelModelConfiguration freezes a validated saved configuration for an
// administrative real test before normal relay validation and billing begin.
func PinChannelModelConfiguration(c *gin.Context, channelID int, document modelconfig.Document) error {
	if c == nil || channelID <= 0 || document.Revision <= 0 {
		return errors.New("invalid saved configuration pin")
	}
	if err := modelconfig.Validate(document); err != nil {
		return err
	}
	raw, err := common.Marshal(document)
	if err != nil {
		return err
	}
	var frozen modelconfig.Document
	if err = common.Unmarshal(raw, &frozen); err != nil {
		return err
	}
	c.Set(channelConfigurationPinKey, &requestConfigurationPin{Documents: map[int]*modelconfig.Document{channelID: &frozen}})
	return nil
}
