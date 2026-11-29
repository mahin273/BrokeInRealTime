package aggregator

import (
	"testing"
	"time"

	"github.com/mahin273/BrokeInRealTime/internal/config"
	"github.com/mahin273/BrokeInRealTime/internal/parser"
)

func TestAggregatorIngestAndSnapshot(t *testing.T) {
	cfg := config.DefaultConfig()
	agg := NewAggregator(cfg)

	now := time.Now()

	// Ingest CLI event: 10k in, 40k cache, 1k out
	agg.IngestEvent(parser.TokenEvent{
		ID:              "cli-1",
		ConversationID:  "c-1",
		StepIndex:       1,
		OriginSource:    "CLI",
		Model:           "gemini-3.8-flash",
		InputTokens:     10000,
		CacheReadTokens: 40000,
		OutputTokens:    1000,
		TotalTokens:     51000,
		CacheRatio:      80.0,
		IncrementalCost: 0.0036,
		RawCost:         0.0081,
		CacheSavings:    0.0045,
		CreatedAt:       now,
		ToolSummary:     "run_command",
	})

	// Ingest APP event: 20k in, 0 cache, 500 out
	agg.IngestEvent(parser.TokenEvent{
		ID:              "app-1",
		ConversationID:  "c-2",
		StepIndex:       2,
		OriginSource:    "APP",
		Model:           "gemini-3.8-flash",
		InputTokens:     20000,
		CacheReadTokens: 0,
		OutputTokens:    500,
		TotalTokens:     20500,
		CacheRatio:      0.0,
		IncrementalCost: 0.0033,
		RawCost:         0.0033,
		CacheSavings:    0.0,
		CreatedAt:       now,
	})

	snap := agg.Snapshot()

	if snap.AllTimeTokens != 71500 {
		t.Errorf("expected 71500 all time tokens, got %d", snap.AllTimeTokens)
	}
	if snap.AllTimeInput != 30000 {
		t.Errorf("expected 30000 all time input tokens, got %d", snap.AllTimeInput)
	}
	if snap.AllTimeCached != 40000 {
		t.Errorf("expected 40000 all time cached tokens, got %d", snap.AllTimeCached)
	}
	if snap.TotalTokens != 20500 && snap.TotalTokens != 51000 {
		t.Errorf("expected active session tokens, got %d", snap.TotalTokens)
	}
	if snap.CliTokens != 51000 {
		t.Errorf("expected 51000 CLI tokens, got %d", snap.CliTokens)
	}
	if snap.AppTokens != 20500 {
		t.Errorf("expected 20500 APP tokens, got %d", snap.AppTokens)
	}
	if len(snap.RecentEvents) != 2 {
		t.Errorf("expected 2 recent events, got %d", len(snap.RecentEvents))
	}
	if len(snap.Throughput60s) != 60 {
		t.Errorf("expected 60 throughput slots, got %d", len(snap.Throughput60s))
	}

	// Verify tool breakdown
	snapForC1 := agg.SnapshotForSession("c-1")
	if len(snapForC1.ToolStats) == 0 {
		t.Errorf("expected tool stats for c-1, got 0")
	} else if snapForC1.ToolStats[0].Name != "run_command" {
		t.Errorf("expected run_command tool stat, got %s", snapForC1.ToolStats[0].Name)
	}

	// Verify sessions list
	sessions := agg.GetSessionsList()
	if len(sessions) < 2 {
		t.Errorf("expected at least 2 sessions, got %d", len(sessions))
	}

	// Verify Multi-Horizon Consumption Summary
	cons := agg.GetConsumptionSummary()
	if cons.AllTime.TotalTokens != 71500 {
		t.Errorf("expected 71500 all time tokens in consumption, got %d", cons.AllTime.TotalTokens)
	}
	if cons.Today.TotalTokens != 71500 {
		t.Errorf("expected 71500 today tokens, got %d", cons.Today.TotalTokens)
	}
	if cons.ThisMonth.TotalTokens != 71500 {
		t.Errorf("expected 71500 this month tokens, got %d", cons.ThisMonth.TotalTokens)
	}
	if len(cons.Daily) != 1 {
		t.Errorf("expected 1 daily entry, got %d", len(cons.Daily))
	}
	if len(cons.Monthly) != 1 {
		t.Errorf("expected 1 monthly entry, got %d", len(cons.Monthly))
	}
	if cons.AllTime.TurnCount != 2 {
		t.Errorf("expected 2 turns in consumption summary, got %d", cons.AllTime.TurnCount)
	}
}

func TestMultiModelSessionCostAndDiscovery(t *testing.T) {
	cfg := config.DefaultConfig()
	agg := NewAggregator(cfg)

	now := time.Now()
	costH, rawH, saveH, matchedH := cfg.CalculateCostWithMatch("gemini-4-hydrogen-high", 1000000, 1000000, 1000000)
	if !matchedH {
		t.Fatalf("expected gemini-4-hydrogen-high to match")
	}

	agg.IngestEvent(parser.TokenEvent{
		ID:              "h-1",
		ConversationID:  "c-hydro",
		StepIndex:       1,
		OriginSource:    "APP",
		Model:           "gemini-4-hydrogen-high",
		InputTokens:     1000000,
		CacheReadTokens: 1000000,
		OutputTokens:    1000000,
		TotalTokens:     3000000,
		IncrementalCost: costH,
		RawCost:         rawH,
		CacheSavings:    saveH,
		CreatedAt:       now,
	})

	agg.IngestEvent(parser.TokenEvent{
		ID:              "u-1",
		ConversationID:  "c-hydro",
		StepIndex:       2,
		OriginSource:    "APP",
		Model:           "gemini-future-unknown",
		InputTokens:     1000,
		CacheReadTokens: 0,
		OutputTokens:    100,
		TotalTokens:     1100,
		IncrementalCost: 0.00021,
		RawCost:         0.00021,
		CacheSavings:    0,
		CreatedAt:       now.Add(time.Second),
		IsUnpricedModel: true,
	})

	snap := agg.SnapshotForSession("c-hydro")
	expectedCost := costH + 0.00021
	if snap.TotalCost < expectedCost-0.0001 || snap.TotalCost > expectedCost+0.0001 {
		t.Errorf("expected session TotalCost %.5f (preserving per-model cost), got %.5f", expectedCost, snap.TotalCost)
	}
	if len(snap.DiscoveredModels) != 1 || snap.DiscoveredModels[0] != "gemini-4-hydrogen" {
		t.Errorf("expected discovered_models [gemini-4-hydrogen], got %v", snap.DiscoveredModels)
	}
	if len(snap.UnpricedModels) != 1 || snap.UnpricedModels[0] != "gemini-future-unknown" {
		t.Errorf("expected unpriced_models [gemini-future-unknown], got %v", snap.UnpricedModels)
	}

	cat := agg.GetPricingCatalog()
	if _, ok := cat.Models["gemini-4-hydrogen"]; !ok {
		t.Errorf("expected gemini-4-hydrogen in pricing catalog")
	}
}
