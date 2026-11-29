package config

import (
	"math"
	"testing"
)

func TestDefaultConfigCostCalculation(t *testing.T) {
	cfg := DefaultConfig()

	// Test Gemini 3.8 Flash:
	// input: 1M tokens ($0.15)
	// cache: 1M tokens ($0.0375)
	// output: 1M tokens ($0.60)
	// total = 0.15 + 0.0375 + 0.60 = 0.7875
	// rawCost = 2M * 0.15 + 1M * 0.60 = 0.30 + 0.60 = 0.90
	// savings = 0.90 - 0.7875 = 0.1125
	totalCost, rawCost, savings := cfg.CalculateCost("gemini-3.8-flash", 1000000, 1000000, 1000000)

	expectedTotal := 0.7875
	expectedRaw := 0.90
	expectedSavings := 0.1125

	if math.Abs(totalCost-expectedTotal) > 0.0001 {
		t.Errorf("expected totalCost %f, got %f", expectedTotal, totalCost)
	}
	if math.Abs(rawCost-expectedRaw) > 0.0001 {
		t.Errorf("expected rawCost %f, got %f", expectedRaw, rawCost)
	}
	if math.Abs(savings-expectedSavings) > 0.0001 {
		t.Errorf("expected savings %f, got %f", expectedSavings, savings)
	}
}

func TestTieredPricing(t *testing.T) {
	cfg := DefaultConfig()

	// Test Gemini 3.8 Pro with > 128k prompt tokens
	// 200k input, 0 cache, 10k output
	// rate > 128k: $2.50 / 1M input, $10.00 / 1M output
	// input: (200k/1M)*2.50 = 0.50
	// output: (10k/1M)*10.00 = 0.10
	// total = 0.60
	totalCost, _, _ := cfg.CalculateCost("gemini-3.8-pro", 200000, 0, 10000)

	expectedTotal := 0.60
	if math.Abs(totalCost-expectedTotal) > 0.0001 {
		t.Errorf("expected tiered totalCost %f, got %f", expectedTotal, totalCost)
	}

	// Test Argon: 100k input ($0.125), 400k cache ($0.125), 10k output ($0.05) = $0.30
	argonCost, _, _ := cfg.CalculateCost("argon", 100000, 400000, 10000)
	expectedArgon := 0.30
	if math.Abs(argonCost-expectedArgon) > 0.0001 {
		t.Errorf("expected argon cost %f, got %f", expectedArgon, argonCost)
	}
}

func TestModelResolutionAndVariants(t *testing.T) {
	cfg := DefaultConfig()

	cases := []struct {
		input     string
		canonical string
		matched   bool
	}{
		{"gemini-3.8-flash-high", "gemini-3.8-flash", true},
		{"gemini-4-hydrogen-medium", "gemini-4-hydrogen", true},
		{"gemini-4-hydrogen-high", "gemini-4-hydrogen", true},
		{"gemini-4-hydrogen-xhigh", "gemini-4-hydrogen", true},
		{"GEMINI-4-CARBON-PREVIEW-HIGH", "gemini-4-carbon", true},
		{"gemini-4-hydrogen-001", "gemini-4-hydrogen", true},
		{"gemini-99-quantum-high", "default", false},
		{"", "default", false},
	}

	for _, tc := range cases {
		gotKey, _, gotMatched := cfg.ResolveRate(tc.input)
		if gotKey != tc.canonical || gotMatched != tc.matched {
			t.Errorf("ResolveRate(%q) = (%q, %v), want (%q, %v)", tc.input, gotKey, gotMatched, tc.canonical, tc.matched)
		}
	}

	// Verify gemini-4-hydrogen-high prices as gemini-4-hydrogen ($1.50 in, $0.075 cache, $7.50 out)
	cost, _, _, matched := cfg.CalculateCostWithMatch("gemini-4-hydrogen-high", 1000000, 1000000, 1000000)
	if !matched {
		t.Fatalf("expected gemini-4-hydrogen-high to match configured model")
	}
	expected := 1.50 + 0.075 + 7.50
	if math.Abs(cost-expected) > 0.0001 {
		t.Errorf("expected %f, got %f", expected, cost)
	}
}
