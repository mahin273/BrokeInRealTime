package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// TieredRate defines pricing above a certain token context window threshold.
type TieredRate struct {
	Threshold            int64   `json:"threshold"`
	HighInputPerMillion  float64 `json:"high_input_per_million"`
	HighCachePerMillion  float64 `json:"high_cache_per_million"`
	HighOutputPerMillion float64 `json:"high_output_per_million"`
}

// ModelRate defines pricing per 1M tokens.
type ModelRate struct {
	DisplayName      string      `json:"display_name,omitempty"`
	InputPerMillion  float64     `json:"input_per_million"`
	CachePerMillion  float64     `json:"cache_per_million"`
	OutputPerMillion float64     `json:"output_per_million"`
	ContextTiered    *TieredRate `json:"context_tiered,omitempty"`
}

// Config is the full configuration object.
type Config struct {
	Models map[string]ModelRate `json:"models"`
}

// effortSuffixes are Antigravity reasoning-effort / variant suffixes appended to base model IDs.
var effortSuffixes = []string{
	"-xhigh",
	"-high",
	"-medium",
	"-low",
	"-minimal",
	"-thinking",
	"-preview",
	"-latest",
}

// DefaultConfig returns default fallback pricing.
func DefaultConfig() *Config {
	return &Config{
		Models: map[string]ModelRate{
			"gemini-3.8-flash": {
				DisplayName:      "Gemini 3.8 Flash",
				InputPerMillion:  0.15,
				CachePerMillion:  0.0375,
				OutputPerMillion: 0.60,
			},
			"gemini-4-hydrogen": {
				DisplayName:      "Gemini 4 Hydrogen",
				InputPerMillion:  1.50,
				CachePerMillion:  0.075,
				OutputPerMillion: 7.50,
			},
			"gemini-4-carbon": {
				DisplayName:      "Gemini 4 Carbon",
				InputPerMillion:  2.00,
				CachePerMillion:  0.10,
				OutputPerMillion: 10.00,
			},
			"carbon": {
				DisplayName:      "Carbon",
				InputPerMillion:  2.00,
				CachePerMillion:  0.10,
				OutputPerMillion: 10.00,
			},
			"argon": {
				DisplayName:      "Argon",
				InputPerMillion:  1.25,
				CachePerMillion:  0.3125,
				OutputPerMillion: 5.00,
			},
			"gemini-4-argon": {
				DisplayName:      "Gemini 4 Argon",
				InputPerMillion:  1.25,
				CachePerMillion:  0.3125,
				OutputPerMillion: 5.00,
			},
			"gemini-3.8-pro": {
				DisplayName:      "Gemini 3.8 Pro",
				InputPerMillion:  1.25,
				CachePerMillion:  0.3125,
				OutputPerMillion: 5.00,
				ContextTiered: &TieredRate{
					Threshold:            128000,
					HighInputPerMillion:  2.50,
					HighCachePerMillion:  0.6250,
					HighOutputPerMillion: 10.00,
				},
			},
			"gemini-3.1-pro": {
				DisplayName:      "Gemini 3.1 Pro",
				InputPerMillion:  1.25,
				CachePerMillion:  0.3125,
				OutputPerMillion: 5.00,
			},
			"gemini-2.5-flash": {
				DisplayName:      "Gemini 2.5 Flash",
				InputPerMillion:  0.075,
				CachePerMillion:  0.01875,
				OutputPerMillion: 0.30,
			},
			"default": {
				DisplayName:      "Default Fallback",
				InputPerMillion:  0.15,
				CachePerMillion:  0.0375,
				OutputPerMillion: 0.60,
			},
		},
	}
}

// LoadConfig attempts to load configuration from given path, standard paths, or defaults.
func LoadConfig(customPath string) *Config {
	cfg := DefaultConfig()

	candidatePaths := []string{}
	if customPath != "" {
		candidatePaths = append(candidatePaths, customPath)
	}

	// Local directory pricing.json
	candidatePaths = append(candidatePaths, "pricing.json")

	// User home directory ~/.config/brokeinrealtime/pricing.json
	if home, err := os.UserHomeDir(); err == nil {
		candidatePaths = append(candidatePaths, filepath.Join(home, ".config", "brokeinrealtime", "pricing.json"))
	}

	for _, p := range candidatePaths {
		data, err := os.ReadFile(p)
		if err == nil {
			var loaded Config
			if err := json.Unmarshal(data, &loaded); err == nil {
				if loaded.Models != nil {
					for k, v := range loaded.Models {
						lowerKey := strings.ToLower(strings.TrimSpace(k))
						if v.DisplayName == "" {
							if existing, exists := cfg.Models[lowerKey]; exists {
								v.DisplayName = existing.DisplayName
							}
						}
						cfg.Models[lowerKey] = v
					}
				}
				break
			}
		}
	}

	return cfg
}

// ResolveRate matches an observed model identifier against configured pricing models.
// It checks exact matches, strips reasoning-effort suffixes (e.g. "-high", "-xhigh"),
// and falls back to longest dash-delimited prefix match before returning the "default" rate.
func (c *Config) ResolveRate(model string) (canonical string, rate ModelRate, matched bool) {
	norm := strings.ToLower(strings.TrimSpace(model))
	if norm == "" {
		if def, ok := c.Models["default"]; ok {
			return "default", def, false
		}
		return "default", ModelRate{}, false
	}

	if r, ok := c.Models[norm]; ok {
		return norm, r, true
	}

	// Strip known effort/variant suffixes iteratively (e.g. model-preview-high -> model).
	trimmed := norm
	for {
		stripped := false
		for _, suffix := range effortSuffixes {
			if strings.HasSuffix(trimmed, suffix) {
				trimmed = strings.TrimSuffix(trimmed, suffix)
				stripped = true
				if r, ok := c.Models[trimmed]; ok {
					return trimmed, r, true
				}
				break
			}
		}
		if !stripped {
			break
		}
	}

	// Longest dash-delimited prefix match (e.g. "gemini-4-hydrogen-001" -> "gemini-4-hydrogen").
	keys := make([]string, 0, len(c.Models))
	for k := range c.Models {
		if k != "default" && k != "" {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if len(keys[i]) != len(keys[j]) {
			return len(keys[i]) > len(keys[j])
		}
		return keys[i] < keys[j]
	})
	for _, k := range keys {
		if strings.HasPrefix(norm, k+"-") {
			return k, c.Models[k], true
		}
	}

	if def, ok := c.Models["default"]; ok {
		return "default", def, false
	}
	return "default", ModelRate{}, false
}

// CalculateCost computes total theoretical dollar cost for the given token metrics and model.
func (c *Config) CalculateCost(model string, inputTokens, cacheTokens, outputTokens int64) (totalCost, rawCost, cacheSavings float64) {
	totalCost, rawCost, cacheSavings, _ = c.CalculateCostWithMatch(model, inputTokens, cacheTokens, outputTokens)
	return totalCost, rawCost, cacheSavings
}

// CalculateCostWithMatch computes dollar cost and reports whether the model matched a configured pricing rule.
func (c *Config) CalculateCostWithMatch(model string, inputTokens, cacheTokens, outputTokens int64) (totalCost, rawCost, cacheSavings float64, matched bool) {
	_, rate, matched := c.ResolveRate(model)

	totalPrompt := inputTokens + cacheTokens
	inRate := rate.InputPerMillion
	cacheRate := rate.CachePerMillion
	outRate := rate.OutputPerMillion

	if rate.ContextTiered != nil && totalPrompt > rate.ContextTiered.Threshold {
		inRate = rate.ContextTiered.HighInputPerMillion
		cacheRate = rate.ContextTiered.HighCachePerMillion
		outRate = rate.ContextTiered.HighOutputPerMillion
	}

	// Cost if all tokens had been fresh input
	rawCost = (float64(totalPrompt)/1000000.0)*inRate + (float64(outputTokens)/1000000.0)*outRate

	// Actual discounted cost with caching
	actualInputCost := (float64(inputTokens) / 1000000.0) * inRate
	actualCacheCost := (float64(cacheTokens) / 1000000.0) * cacheRate
	actualOutputCost := (float64(outputTokens) / 1000000.0) * outRate

	totalCost = actualInputCost + actualCacheCost + actualOutputCost
	cacheSavings = rawCost - totalCost
	if cacheSavings < 0 {
		cacheSavings = 0
	}
	return totalCost, rawCost, cacheSavings, matched
}

// GetAntigravityDir resolves the base ~/.gemini/antigravity directory.
func GetAntigravityDir(override string) string {
	if override != "" {
		return override
	}
	if env := os.Getenv("ANTIGRAVITY_DATA_DIR"); env != "" {
		return env
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	return filepath.Join(home, ".gemini", "antigravity")
}
