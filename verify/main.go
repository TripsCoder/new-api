// Run from a clean new-api checkout with the plugin dist directory as argument.
// This process only exercises the registry and hooks. It never submits requests.
package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/QuantumNous/new-api/common"
	kit "github.com/QuantumNous/new-api/pkg/jsplugin"
	_ "github.com/QuantumNous/new-api/plugins"
)

type object = map[string]any
type entry struct {
	Key, Version, File, SHA256 string
	Models                     []string
}

func main() {
	if len(os.Args) != 2 {
		panic("expected dist directory")
	}
	root := os.Args[1]
	raw, err := os.ReadFile(filepath.Join(root, "candidates.json"))
	if err != nil {
		panic(err)
	}
	var releases struct{ Plugins []entry }
	if err = common.Unmarshal(raw, &releases); err != nil {
		panic(err)
	}
	if len(releases.Plugins) == 0 {
		panic("no releases")
	}
	registry := kit.DefaultRegistry
	for _, item := range releases.Plugins {
		if !filepath.IsLocal(item.File) {
			panic(item.File)
		}
		source, err := os.ReadFile(filepath.Join(root, item.File))
		if err != nil {
			panic(err)
		}
		plugin, err := registry.Register(string(source), kit.Options{Key: item.Key})
		if err != nil {
			panic(err)
		}
		if err = kit.ValidateV1Meta(plugin.Meta); err != nil {
			panic(err)
		}
		if plugin.Meta.Key != item.Key || plugin.Meta.Version != item.Version || fmt.Sprintf("%x", sha256.Sum256(source)) != item.SHA256 {
			panic("release identity mismatch: " + item.Key)
		}
	}
	if failures := registry.RoutingErrors(); len(failures) > 0 {
		panic(fmt.Sprint(failures))
	}
	failed := false
	for _, item := range releases.Plugins {
		if err := exercise(registry.Generation(), item); err != nil {
			fmt.Println("FAILED", item.Key, err)
			failed = true
		} else {
			fmt.Println("OK", item.Key)
		}
	}
	if failed {
		os.Exit(1)
	}
}

func exercise(gen *kit.RoutingGeneration, item entry) error {
	for _, name := range item.Models {
		routed := false
		for _, path := range []string{"/v1/videos", "/v1/images/generations"} {
			for _, binding := range gen.LookupEndpointCandidates("POST", path, name) {
				if binding.Plugin.Meta.Key == item.Key {
					routed = true
				}
			}
		}
		if !routed {
			return fmt.Errorf("no submission route for %s", name)
		}
	}
	model := item.Models[0]
	protocol, path := "openai_video", "/v1/videos"
	input := object{"prompt": "Fixture", "seconds": 5, "unused_extension": "should-not-escape"}
	base := "https://supplier.example"
	switch item.Key {
	case "fenglang_video":
		model = "doubao-seedance-2-6-261215"
		input["resolution"] = "720p"
		input["generate_audio"] = false
		input["seed"] = 0
	case "newtoken_video":
		input["resolution"] = "720p"
	case "monkeyapi_image", "paisio_media", "cangyuan_media":
		if item.Key == "cangyuan_media" {
			model = "gpt-image-2"
		}
		protocol, path = "openai_image", "/v1/images/generations"
		delete(input, "seconds")
		input["n"] = 1
	case "kuaizi_video":
		base += "/ai-open-platform-api"
		input["resolution"] = "720P"
	case "xcmapi_media":
		model = "MiniMax-H3"
	case "artbox_media":
		model = "Artdance 2.5-720p"
	}
	var p *kit.LoadedPlugin
	for _, binding := range gen.LookupEndpointCandidates("POST", path, model) {
		if binding.Plugin.Meta.Key == item.Key {
			p = binding.Plugin
			break
		}
	}
	if p == nil {
		return fmt.Errorf("no route for %s %s", model, path)
	}
	if err := exerciseSubmit(p, model, protocol, base, input, nil); err != nil {
		return err
	}
	// Exercise channel-selected codecs directly. Only the integration host
	// additionally indexes these models on its standard endpoints.
	switch item.Key {
	case "kuaizi_video", "fenglang_video", "monkeyapi_image", "jianwei_video", "newtoken_video", "xiaoxiao_video":
		const additional = "opaque-873"
		config := object{}
		if item.Key != "kuaizi_video" {
			config["taskProtocolModel"] = object{additional: model}
		}
		raw, err := common.Marshal(config)
		if err != nil {
			return err
		}
		if _, err := p.ValidateChannelConfig(raw); err != nil {
			return err
		}
		return exerciseSubmit(p, additional, protocol, base, input, config)
	}
	return nil
}

func exerciseSubmit(p *kit.LoadedPlugin, model, protocol, base string, input, config object) error {
	input["model"] = model
	op := "generate"
	if protocol == "openai_video" {
		op = "create"
	}
	ctx := context.Background()
	values := object{"operation": op, "model": model, "upstreamModel": model, "publicTaskId": "task_fixture_123456789", "baseUrl": base, "apiKey": "fixture", "files": []any{}, "body": object{"kind": "json", "value": input}}
	var decoded object
	if err := p.Engine.CallPathInto(ctx, &decoded, "protocols", []string{protocol, "decodeRequest"}, values); err != nil {
		return err
	}
	values["config"] = config
	values["requestBody"] = decoded["requestBody"]
	var request, usage object
	if err := p.Engine.CallInto(ctx, &request, "buildSubmitRequest", values); err != nil {
		return err
	}
	if err := p.Engine.CallInto(ctx, &usage, "extractUsage", values); err != nil {
		return err
	}
	if config != nil {
		body, ok := request["body"].(map[string]any)
		if !ok || body["model"] != model {
			return fmt.Errorf("protocol reference replaced the upstream model")
		}
	}
	data, err := common.Marshal(request)
	if err != nil {
		return err
	}
	if request["method"] != "POST" || !strings.HasPrefix(fmt.Sprint(request["url"]), base) || len(usage) == 0 || strings.Contains(string(data), "should-not-escape") {
		return fmt.Errorf("unexpected request URL %v or usage %v", request["url"], usage)
	}
	return nil
}
