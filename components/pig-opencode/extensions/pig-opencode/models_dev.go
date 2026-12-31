package pigopencode

import (
	"context"
	_ "embed"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Pi-in-Go/PiG/extensions/sdk"
)

//go:embed models_dev_fallback.json
var modelsDevFallbackJSON []byte

const (
	modelsDevDefaultURL = "https://models.dev/api.json"
	modelsDevCacheTTL   = 24 * time.Hour
)

// deprecatedModelsDevAliases matches upstream packages/core/src/plugin/models-dev.ts:
// deprecated provider aliases filtered out of the models.dev catalog.
var deprecatedModelsDevAliases = map[string]bool{
	"azure-cognitive-services": true,
	"google-vertex-anthropic":  true,
}

// bedrockInferenceProfileOnlyModels lists the 19 Bedrock models that require an
// inference profile ARN rather than direct foundation model invocation
// (matching upstream packages/core/src/plugin/models-dev.ts).
var bedrockInferenceProfileOnlyModels = map[string]bool{
	"anthropic.claude-3-5-haiku-20241022-v1:0":  true,
	"anthropic.claude-3-5-sonnet-20241022-v2:0": true,
	"anthropic.claude-3-7-sonnet-20250219-v1:0": true,
	"anthropic.claude-haiku-4-5-20251001-v1:0":  true,
	"anthropic.claude-opus-4-1-20250805-v1:0":   true,
	"anthropic.claude-opus-4-20250514-v1:0":     true,
	"anthropic.claude-opus-4-5-20251101-v1:0":   true,
	"anthropic.claude-sonnet-4-20250514-v1:0":   true,
	"anthropic.claude-sonnet-4-5-20250929-v1:0": true,
	"amazon.nova-lite-v1:0":                     true,
	"amazon.nova-micro-v1:0":                    true,
	"amazon.nova-premier-v1:0":                  true,
	"amazon.nova-pro-v1:0":                      true,
	"deepseek.r1-v1:0":                          true,
	"meta.llama3-1-405b-instruct-v1:0":          true,
	"meta.llama3-2-11b-instruct-v1:0":           true,
	"meta.llama3-2-90b-instruct-v1:0":           true,
	"meta.llama3-3-70b-instruct-v1:0":           true,
	"meta.llama4-maverick-17b-instruct-v1:0":    true,
}

// ModelsDevServiceEntry is a single provider entry from models.dev published
// to the frontend connect dialog and used by the models.dev catalog plugin.
type ModelsDevServiceEntry struct {
	ID   string   `json:"id"`
	Name string   `json:"name"`
	Env  []string `json:"env,omitempty"`
	API  string   `json:"api,omitempty"`
}

// ModelsDevProvider is a full provider record decoded from models.dev/api.json.
type ModelsDevProvider struct {
	ID     string                    `json:"id"`
	Name   string                    `json:"name"`
	Env    []string                  `json:"env,omitempty"`
	API    string                    `json:"api,omitempty"`
	NPM    string                    `json:"npm,omitempty"`
	Models map[string]ModelsDevModel `json:"models,omitempty"`
}

// ModelsDevModel is a model record from models.dev/api.json.
type ModelsDevModel struct {
	ID                   string `json:"id"`
	Name                 string `json:"name"`
	Family               string `json:"family,omitempty"`
	ReleaseDate          string `json:"release_date,omitempty"`
	InferenceProfileOnly bool   `json:"inference_profile_only,omitempty"`
}

var modelsDevCacheMu sync.Mutex

// ModelsDevCachePath returns the upstream cache file path:
// $XDG_CACHE_HOME/opencode/models.json (or ~/.cache/opencode/models.json).
func ModelsDevCachePath() string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CACHE_HOME")); xdg != "" {
		return filepath.Join(xdg, "opencode", "models.json")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".cache", "opencode", "models.json")
}

// IsBedrockInferenceProfileOnly reports whether a Bedrock model ID requires an
// inference profile per upstream opencode.models.dev.
func IsBedrockInferenceProfileOnly(modelID string) bool {
	return bedrockInferenceProfileOnlyModels[strings.TrimSpace(modelID)]
}

// ParseModelsDevCatalog decodes a models.dev/api.json payload, filtering out
// deprecated aliases and marking Bedrock inference-profile-only models.
func ParseModelsDevCatalog(raw []byte) (map[string]ModelsDevProvider, []ModelsDevServiceEntry, error) {
	var parsed map[string]ModelsDevProvider
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, nil, err
	}
	filtered := make(map[string]ModelsDevProvider, len(parsed))
	services := make([]ModelsDevServiceEntry, 0, len(parsed))
	for pid, prov := range parsed {
		if deprecatedModelsDevAliases[pid] {
			continue
		}
		if prov.ID == "" {
			prov.ID = pid
		}
		if strings.TrimSpace(prov.Name) == "" {
			prov.Name = pid
		}
		if pid == "amazon-bedrock" && len(prov.Models) > 0 {
			for mid, m := range prov.Models {
				if IsBedrockInferenceProfileOnly(mid) || IsBedrockInferenceProfileOnly(m.ID) {
					m.InferenceProfileOnly = true
					prov.Models[mid] = m
				}
			}
		}
		filtered[pid] = prov
		services = append(services, ModelsDevServiceEntry{
			ID:   prov.ID,
			Name: strings.TrimSpace(prov.Name),
			Env:  prov.Env,
			API:  strings.TrimSpace(prov.API),
		})
	}
	sort.Slice(services, func(i, j int) bool {
		ni := strings.ToLower(services[i].Name)
		nj := strings.ToLower(services[j].Name)
		if ni != nj {
			return ni < nj
		}
		return strings.ToLower(services[i].ID) < strings.ToLower(services[j].ID)
	})
	return filtered, services, nil
}

// FallbackModelsDevServices returns the embedded offline snapshot of the
// models.dev provider directory.
func FallbackModelsDevServices() []ModelsDevServiceEntry {
	var list []ModelsDevServiceEntry
	if err := json.Unmarshal(modelsDevFallbackJSON, &list); err != nil {
		return nil
	}
	out := make([]ModelsDevServiceEntry, 0, len(list))
	for _, item := range list {
		if deprecatedModelsDevAliases[item.ID] {
			continue
		}
		out = append(out, item)
	}
	return out
}

// LoadModelsDevServices loads the models.dev provider directory from cache
// (preferring $XDG_CACHE_HOME/opencode/models.json) and falls back to the
// embedded offline snapshot. When allowFetch is true and the cache is missing
// or stale (and OPENCODE_DISABLE_MODELS_FETCH is not set), it triggers a
// bounded background refresh to populate the cache for subsequent loads.
func LoadModelsDevServices(allowFetch bool) []ModelsDevServiceEntry {
	cachePath := ModelsDevCachePath()
	var services []ModelsDevServiceEntry
	stale := true

	if cachePath != "" {
		if info, err := os.Stat(cachePath); err == nil && info.Size() > 0 {
			if raw, rerr := os.ReadFile(cachePath); rerr == nil {
				if _, parsed, perr := ParseModelsDevCatalog(raw); perr == nil && len(parsed) > 0 {
					services = parsed
					if time.Since(info.ModTime()) < modelsDevCacheTTL {
						stale = false
					}
				}
			}
		}
	}

	if len(services) == 0 {
		services = FallbackModelsDevServices()
	}

	if allowFetch && stale && !modelsDevFetchDisabled() && cachePath != "" {
		go refreshModelsDevCache(modelsDevURL(), cachePath, 5*time.Second)
	}

	return services
}

func modelsDevFetchDisabled() bool {
	for _, key := range []string{
		"OPENCODE_DISABLE_MODELS_FETCH",
		"PIG_OFFLINE",
		"PI_OFFLINE",
		"OPENCODE_OFFLINE",
	} {
		v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
		if v == "1" || v == "true" || v == "yes" || v == "on" {
			return true
		}
	}
	return false
}

func modelsDevURL() string {
	if custom := strings.TrimSpace(os.Getenv("OPENCODE_MODELS_URL")); custom != "" {
		return strings.TrimRight(custom, "/") + "/api.json"
	}
	return modelsDevDefaultURL
}

func refreshModelsDevCache(endpoint, cachePath string, timeout time.Duration) error {
	modelsDevCacheMu.Lock()
	defer modelsDevCacheMu.Unlock()

	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "opencode/2.5.1")
	client := &http.Client{Timeout: timeout}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16*1024*1024))
	if err != nil || len(raw) == 0 {
		return err
	}
	if _, parsed, err := ParseModelsDevCatalog(raw); err != nil || len(parsed) == 0 {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o755); err != nil {
		return err
	}
	return atomicWriteFile(cachePath, raw, 0o644)
}

// formatModelsDevServicesStatus encodes the models.dev directory as compact JSON
// (id + name pairs) for the `opencode:services` status line consumed by the frontend.
func formatModelsDevServicesStatus(services []ModelsDevServiceEntry) string {
	if len(services) == 0 {
		return ""
	}
	type compactEntry struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	compact := make([]compactEntry, 0, len(services))
	for _, s := range services {
		compact = append(compact, compactEntry{ID: s.ID, Name: s.Name})
	}
	raw, err := json.Marshal(compact)
	if err != nil {
		return ""
	}
	return string(raw)
}

// publishModelsDevStatus loads the models.dev directory and publishes
// `opencode:services=<json>` for the frontend `/connect` dialog.
func (s *runtimeState) publishModelsDevStatus(ctx sdk.Context) {
	services := LoadModelsDevServices(true)
	if encoded := formatModelsDevServicesStatus(services); encoded != "" {
		s.safeSetStatus(ctx, "opencode:services", encoded)
	}
}
