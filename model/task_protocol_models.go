package model

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/pkg/modelconfig"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

// An opt-in v1 channel config enumerates declared reference contracts. The
// enum titles name the protocols in the editor. Values never replace wire IDs.
func taskProtocolOptions(p *jsplugin.LoadedPlugin) []string {
	if p == nil || p.Meta.ChannelConfig == nil || !p.Meta.HasTaskPart() || len(p.Meta.Protocols) != 1 {
		return nil
	}
	claim := p.Meta.Protocols[0]
	if claim.Name != "openai_image" && claim.Name != "openai_video" {
		return nil
	}
	var schema struct {
		Properties struct {
			TaskProtocolModel struct {
				AdditionalProperties struct {
					Enum []string
				}
			}
		}
	}
	if common.Unmarshal(p.Meta.ChannelConfigSchemaJSON(), &schema) != nil {
		return nil
	}
	options := schema.Properties.TaskProtocolModel.AdditionalProperties.Enum
	for _, ref := range options {
		if !slices.Contains(p.Meta.Models, ref) || len(claim.Models) > 0 && !slices.Contains(claim.Models, ref) {
			return nil
		}
	}
	return options
}

// Protocol choices are channel settings, not aliases or request parameters.
type taskProtocolConfig struct{ TaskProtocolModel map[string]string }

// MatchesTaskProtocol checks the selected channel against the pinned route.
func MatchesTaskProtocol(p *jsplugin.LoadedPlugin, config []byte, name, ref string) bool {
	var cfg taskProtocolConfig
	if len(config) > 0 && common.Unmarshal(config, &cfg) != nil {
		return false
	}
	if choice, ok := cfg.TaskProtocolModel[name]; ok {
		return choice == ref
	}
	options := taskProtocolOptions(p)
	return len(options) == 1 && options[0] == ref
}

func channelProtocolModels(ch *Channel, p *jsplugin.LoadedPlugin, options []string, config []byte) (map[string]string, error) {
	var cfg taskProtocolConfig
	if len(config) > 0 {
		if err := common.Unmarshal(config, &cfg); err != nil {
			return nil, err
		}
	}
	mapping := map[string]string{}
	if raw := ch.GetModelMapping(); raw != "" {
		if err := common.UnmarshalJsonStr(raw, &mapping); err != nil {
			return nil, err
		}
	}
	result := map[string]string{}
	for _, name := range ch.GetModels() {
		if name == "" {
			continue
		}
		ref := cfg.TaskProtocolModel[name]
		if _, known := p.Meta.CanonicalModel(name); known || mapping[name] != "" {
			if ref != "" && ref != name {
				return nil, fmt.Errorf("model %q already has a declared protocol or mapping", name)
			}
			continue
		}
		if ref == "" && len(options) == 1 {
			ref = options[0]
		}
		if !slices.Contains(options, ref) {
			return nil, fmt.Errorf("select a compatible protocol for model %q", name)
		}
		if name != strings.TrimSpace(name) || name == "__proto__" || name == "prototype" || name == "constructor" || strings.ContainsAny(name, "\r\n\x00") {
			return nil, fmt.Errorf("invalid additional model name %q", name)
		}
		result[name] = ref
	}
	return result, nil
}

// FixedTaskCatalog applies only when all task protocols explicitly limit their
// models and the plugin offers no other generation route or extension contract.
func FixedTaskCatalog(p *jsplugin.LoadedPlugin) bool {
	if p == nil || !p.Meta.HasTaskPart() || p.Meta.ChannelConfigurationOnly ||
		len(p.Meta.Protocols) == 0 || len(p.Meta.ParameterInterfaces) > 0 || p.Meta.ModelDiscovery != nil ||
		modelconfig.LegacyParameterVersion(p.Meta.Key, p.Meta.Version) || len(taskProtocolOptions(p)) > 0 {
		return false
	}
	for _, route := range p.Meta.Relay {
		if route.IncomingPath != dto.AdvancedCustomModelListPath {
			return false
		}
	}
	for _, claim := range p.Meta.Protocols {
		if len(claim.Models) == 0 {
			return false
		}
	}
	return true
}

// ValidateTaskProtocolModels rejects missing or conflicting contracts at save time.
func ValidateTaskProtocolModels(ch *Channel, p *jsplugin.LoadedPlugin, config []byte) error {
	options := taskProtocolOptions(p)
	if len(options) == 0 {
		if !FixedTaskCatalog(p) {
			return nil
		}
		mapping := map[string]string{}
		if raw := ch.GetModelMapping(); raw != "" {
			if err := common.UnmarshalJsonStr(raw, &mapping); err != nil {
				return err
			}
		}
		for _, name := range ch.GetModels() {
			if name == "" {
				continue
			}
			target, cyclic := followChannelModelMapping(mapping, name)
			if cyclic {
				return fmt.Errorf("channel model mapping contains a cycle")
			}
			if _, ok := p.Meta.CanonicalModel(target); !ok {
				return fmt.Errorf("model %q is outside the fixed catalog of plugin %q", target, p.Meta.Key)
			}
		}
		return nil
	}
	bindings, err := channelProtocolModels(ch, p, options, config)
	if err != nil || len(bindings) == 0 || len(options) == 1 || DB == nil {
		return err
	}
	// A plugin-specific price is shared by all of its channels for a model.
	channels, err := GetChannelsByType(0, -1, true, constant.ChannelTypeTaskPlugin)
	if err != nil {
		return err
	}
	for _, other := range channels {
		if other.Id == ch.Id || other.Status != common.ChannelStatusEnabled || other.Setting == nil {
			continue
		}
		var settings dto.ChannelSettings
		if common.UnmarshalJsonStr(*other.Setting, &settings) != nil || settings.TaskPluginKey != p.Meta.Key {
			continue
		}
		var saved dto.ChannelOtherSettings
		if common.UnmarshalJsonStr(other.OtherSettings, &saved) != nil {
			continue
		}
		for _, name := range other.GetModels() {
			if ref := bindings[name]; ref != "" && !MatchesTaskProtocol(p, saved.PluginConfig, name, ref) {
				return fmt.Errorf("model %q must use the same protocol on channels bound to this plugin", name)
			}
		}
	}
	return nil
}

type taskProtocolView struct {
	base, effective *jsplugin.RoutingGeneration
	expires         time.Time
}

var taskProtocols atomic.Pointer[taskProtocolView]
var taskProtocolLock sync.Mutex

// TaskRoutingGeneration shares the same immutable view between endpoint
// selection and pricing. Channel refreshes and plugin changes invalidate it.
// The raw registry (including source hashes and builtin catalogs) stays intact.
func TaskRoutingGeneration() *jsplugin.RoutingGeneration {
	base := jsplugin.DefaultRegistry.Generation()
	if base == nil || DB == nil {
		return base
	}
	if cached := taskProtocols.Load(); cached != nil && cached.base == base && time.Now().Before(cached.expires) {
		return cached.effective
	}
	taskProtocolLock.Lock()
	defer taskProtocolLock.Unlock()
	if cached := taskProtocols.Load(); cached != nil && cached.base == base && time.Now().Before(cached.expires) {
		return cached.effective
	}
	options := map[string][]string{}
	for _, p := range base.Plugins() {
		if refs := taskProtocolOptions(p); len(refs) > 0 {
			options[p.Meta.Key] = refs
		}
	}
	effective := base
	if len(options) > 0 {
		channels, err := GetChannelsByType(0, -1, true, constant.ChannelTypeTaskPlugin)
		if err != nil {
			common.SysError(common.LogText("cannot load channel protocol models: %v", err))
			return base
		}
		effective = withChannelProtocolModels(base, channels, options)
	}
	taskProtocols.Store(&taskProtocolView{base, effective, time.Now().Add(taskAliasViewTTL)})
	return effective
}

func withChannelProtocolModels(base *jsplugin.RoutingGeneration, channels []*Channel, options map[string][]string) *jsplugin.RoutingGeneration {
	byPlugin := map[string]map[string]string{}
	for _, ch := range channels {
		if ch.Type != constant.ChannelTypeTaskPlugin || ch.Status != common.ChannelStatusEnabled || ch.Setting == nil {
			continue
		}
		var settings dto.ChannelSettings
		if common.UnmarshalJsonStr(*ch.Setting, &settings) != nil {
			continue
		}
		key := settings.TaskPluginKey
		if len(options[key]) == 0 {
			continue
		}
		p, _ := base.Get(key)
		var other dto.ChannelOtherSettings
		if ch.OtherSettings != "" && common.UnmarshalJsonStr(ch.OtherSettings, &other) != nil {
			continue
		}
		refs, err := channelProtocolModels(ch, p, options[key], other.PluginConfig)
		if err != nil {
			common.SysError(common.LogText("channel %d: %v", ch.Id, err))
			continue
		}
		if len(refs) == 0 {
			continue
		}
		if byPlugin[key] == nil {
			byPlugin[key] = map[string]string{}
		}
		for name, ref := range refs {
			// Prices are keyed by (plugin, model), so conflicting contracts
			// must never depend on channel order.
			if previous, exists := byPlugin[key][name]; exists && previous != ref {
				common.SysError(common.LogText("inconsistent protocols for plugin %s model %q", key, name))
				ref = ""
			}
			byPlugin[key][name] = ref
		}
	}
	if len(byPlugin) == 0 {
		return base
	}
	effective, err := base.WithChannelProtocolModels(byPlugin)
	if err != nil {
		common.SysError(common.LogText("channel protocol model conflict: %v", err))
		return base
	}
	return effective
}
