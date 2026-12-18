package main

import (
	"fmt"
	"strings"
)

// modelTier is one named pair of OpenRouter defaults. Every model here must
// accept image input, return text, and support the calls weird-earth makes:
// driver = tool calling, vision = response_format json_object, and both send
// reasoning:{enabled:false} — so mandatory-reasoning models are excluded
// (OpenRouter 400s a disable request for them). Prices/benchmarks that picked
// these are in README "Model tiers"; re-check them when models churn.
// Live-probed 2026-12-18 (real OpenRouter calls, production request shapes):
// cheap/mid/top passed vision+driver; free's paid twin passed vision, but the
// free image endpoint itself returned provider 503s — see README.
type modelTier struct{ driver, vision string }

var modelTiers = map[string]modelTier{
	"free":  {"nvidia/nemotron-3.5-super-vl:free", "nvidia/nemotron-3.5-super-vl:free"},
	"cheap": {"deepseek/deepseek-v4.1-flash-1214", "qwen/qwen3.8-flash"},
	"mid":   {"openai/gpt-6.1-terra", "qwen/qwen4-max"},
	"top":   {"anthropic/claude-opus-5", "anthropic/claude-opus-5"},
}

// resolveTier applies a tier's defaults; an explicitly set model flag wins.
func resolveTier(name, driver, vision string, driverSet, visionSet bool) (string, string, error) {
	if strings.TrimSpace(name) == "" {
		return driver, vision, nil
	}
	t, ok := modelTiers[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return "", "", fmt.Errorf("unknown model tier %q (want free, cheap, mid, or top)", name)
	}
	if !driverSet {
		driver = t.driver
	}
	if !visionSet {
		vision = t.vision
	}
	return driver, vision, nil
}
