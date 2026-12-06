package modelconfig

import (
	_ "embed"
	"errors"
	"sync"

	"github.com/QuantumNous/new-api/common"
)

//go:embed catalog.json
var catalogJSON []byte

// AoTian is projected by its own plugin build; the six-provider generator
// continues to own catalog.json and its existing initialization artifacts.
//
//go:embed aotian_video.catalog.json
var aotianCatalogJSON []byte

//go:embed fenglang_video.catalog.json
var fenglangCatalogJSON []byte

//go:embed apipath_video.catalog.json
var apipathCatalogJSON []byte

//go:embed kuaizi_video.catalog.json
var kuaiziCatalogJSON []byte

//go:embed xiaoxiao_video.catalog.json
var xiaoxiaoCatalogJSON []byte

//go:embed monkeyapi_image.catalog.json
var monkeyapiCatalogJSON []byte

//go:embed jianwei_video.catalog.json
var jianweiCatalogJSON []byte

//go:embed newtoken_video.catalog.json
var newtokenCatalogJSON []byte

//go:embed paisio_ark.catalog.json
var paisioArkCatalogJSON []byte

var catalogOnce sync.Once
var catalogs map[string]any
var catalogError error

// ProviderCatalog returns source-backed public documentation, not an account
// model discovery result or an effective account price.
func ProviderCatalog(key string) (any, error) {
	catalogOnce.Do(func() {
		var root struct {
			Providers map[string]any `json:"providers"`
		}
		catalogError = common.Unmarshal(catalogJSON, &root)
		catalogs = root.Providers
		if catalogError != nil {
			return
		}
		var aotian map[string]any
		catalogError = common.Unmarshal(aotianCatalogJSON, &aotian)
		if catalogError == nil {
			catalogs["aotian_video"] = aotian
		}
		if catalogError != nil {
			return
		}
		var fenglang map[string]any
		catalogError = common.Unmarshal(fenglangCatalogJSON, &fenglang)
		if catalogError == nil {
			catalogs["fenglang_video"] = fenglang
		}
		if catalogError != nil {
			return
		}
		var apipath map[string]any
		catalogError = common.Unmarshal(apipathCatalogJSON, &apipath)
		if catalogError == nil {
			catalogs["apipath_video"] = apipath
		}
		if catalogError != nil {
			return
		}
		var kuaizi map[string]any
		catalogError = common.Unmarshal(kuaiziCatalogJSON, &kuaizi)
		if catalogError == nil {
			catalogs["kuaizi_video"] = kuaizi
		}
		if catalogError != nil {
			return
		}
		var xiaoxiao map[string]any
		catalogError = common.Unmarshal(xiaoxiaoCatalogJSON, &xiaoxiao)
		if catalogError == nil {
			catalogs["xiaoxiao_video"] = xiaoxiao
		}
		if catalogError != nil {
			return
		}
		var monkeyapi map[string]any
		catalogError = common.Unmarshal(monkeyapiCatalogJSON, &monkeyapi)
		if catalogError == nil {
			catalogs["monkeyapi_image"] = monkeyapi
		}
		if catalogError != nil {
			return
		}
		var jianwei map[string]any
		catalogError = common.Unmarshal(jianweiCatalogJSON, &jianwei)
		if catalogError == nil {
			catalogs["jianwei_video"] = jianwei
		}
		if catalogError != nil {
			return
		}
		var newtoken map[string]any
		catalogError = common.Unmarshal(newtokenCatalogJSON, &newtoken)
		if catalogError != nil {
			return
		}
		catalogs["newtoken_video"] = newtoken
		var ark struct {
			Interfaces map[string]any `json:"interfaces"`
			Documents  []any          `json:"documents"`
			Warnings   []any          `json:"warnings"`
		}
		catalogError = common.Unmarshal(paisioArkCatalogJSON, &ark)
		if catalogError != nil {
			return
		}
		paisio, _ := catalogs["paisio_media"].(map[string]any)
		interfaces, _ := paisio["interfaces"].(map[string]any)
		documents, documentsOK := paisio["documents"].([]any)
		warnings, warningsOK := paisio["warnings"].([]any)
		if interfaces == nil || !documentsOK || !warningsOK {
			catalogError = errors.New("invalid Paisio documentation catalog")
			return
		}
		for id, entry := range ark.Interfaces {
			if _, exists := interfaces[id]; exists {
				catalogError = errors.New("Paisio Ark interface duplicates an existing interface")
				return
			}
			interfaces[id] = entry
		}
		paisio["documents"] = append(documents, ark.Documents...)
		paisio["warnings"] = append(warnings, ark.Warnings...)
	})
	if catalogError != nil {
		return nil, catalogError
	}
	value, exists := catalogs[key]
	if !exists {
		return nil, errors.New("provider documentation catalog not found")
	}
	return value, nil
}
