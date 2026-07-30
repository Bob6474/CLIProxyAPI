package budget

import (
	"context"
	"math/big"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/usage"
)

// testConfig creates a complete runtime configuration for one credential.
func testConfig(path string) Config {
	return Config{
		LedgerFile: path,
		Credentials: map[string]CredentialConfig{
			"auth-a": {DailyLimitUSD: "100"},
		},
		Prices: PricesConfig{
			Default: PriceConfig{Input: "1", CachedInput: "2", Output: "3", Reasoning: "4"},
			Models: map[string]PriceConfig{
				"exact-model": {Input: "5", CachedInput: "6", Output: "7", Reasoning: "8"},
			},
		},
	}
}

// completeRecord returns a canonical record covering every billable bucket.
func completeRecord(model string) usage.Record {
	return usage.Record{
		AuthID: "auth-a",
		Model:  model,
		Detail: usage.Detail{TokenBreakdown: usage.NewIndependentTokenBreakdown(1_000_000, 1_000_000, 1_000_000, 1_000_000, 1_000_000, 0)},
	}
}

func TestTrackerChargesFourBucketsUsingExactModelPrice(t *testing.T) {
	ledgerPath := filepath.Join(t.TempDir(), "budget.json")
	tracker, errTracker := NewTracker(testConfig(ledgerPath))
	if errTracker != nil {
		t.Fatalf("NewTracker() error = %v", errTracker)
	}
	tracker.HandleUsage(context.Background(), completeRecord("exact-model"))

	stored, errLoad := loadLedger(ledgerPath)
	if errLoad != nil {
		t.Fatalf("loadLedger() error = %v", errLoad)
	}
	if len(stored.Entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(stored.Entries))
	}
	entry := stored.Entries[0]
	if entry.InputTokens != 2_000_000 || entry.CachedInputTokens != 1_000_000 || entry.OutputTokens != 1_000_000 || entry.ReasoningTokens != 1_000_000 {
		t.Fatalf("entry token buckets = %+v", entry)
	}
	if entry.CostUSD != "31" || entry.DailyTotalUSD != "31" {
		t.Fatalf("entry costs = %q, %q; want 31, 31", entry.CostUSD, entry.DailyTotalUSD)
	}
}

func TestTrackerFallsBackToDefaultAndPreservesDecimalPrecision(t *testing.T) {
	ledgerPath := filepath.Join(t.TempDir(), "budget.json")
	cfg := testConfig(ledgerPath)
	cfg.Prices.Default = PriceConfig{Input: ".1", CachedInput: "0", Output: "0", Reasoning: "0"}
	tracker, errTracker := NewTracker(cfg)
	if errTracker != nil {
		t.Fatalf("NewTracker() error = %v", errTracker)
	}
	record := usage.Record{
		AuthID: "auth-a",
		Model:  "exact-model ",
		Detail: usage.Detail{TokenBreakdown: usage.NewIndependentTokenBreakdown(1, 0, 0, 0, 0, 0)},
	}
	tracker.HandleUsage(context.Background(), record)

	stored, errLoad := loadLedger(ledgerPath)
	if errLoad != nil {
		t.Fatalf("loadLedger() error = %v", errLoad)
	}
	if got := stored.Entries[0].CostUSD; got != "1/10000000" {
		t.Fatalf("default exact cost = %q, want 1/10000000", got)
	}
}

func TestTrackerSkipsInvalidAndIncompleteUsage(t *testing.T) {
	ledgerPath := filepath.Join(t.TempDir(), "budget.json")
	tracker, errTracker := NewTracker(testConfig(ledgerPath))
	if errTracker != nil {
		t.Fatalf("NewTracker() error = %v", errTracker)
	}
	invalidRecords := []usage.Record{
		{AuthID: "", Model: "model", Detail: usage.Detail{TokenBreakdown: usage.NewIndependentTokenBreakdown(1, 0, 0, 0, 0, 0)}},
		{AuthID: "auth-a", Model: "", Detail: usage.Detail{TokenBreakdown: usage.NewIndependentTokenBreakdown(1, 0, 0, 0, 0, 0)}},
		{AuthID: "auth-a", Model: "model", Detail: usage.Detail{TokenBreakdown: usage.NewUnclassifiedTokenBreakdown(1)}},
		{AuthID: "auth-a", Model: "model", Detail: usage.Detail{TokenBreakdown: usage.NewIndependentTokenBreakdown(0, 0, 0, 0, 0, 0)}},
	}
	for _, record := range invalidRecords {
		tracker.HandleUsage(context.Background(), record)
	}
	if _, errStat := os.Stat(ledgerPath); !os.IsNotExist(errStat) {
		t.Fatalf("ledger exists after skipped records: %v", errStat)
	}
}

func TestTrackerRestoresCurrentDayTotalsAndAllowsNaturalOverage(t *testing.T) {
	ledgerPath := filepath.Join(t.TempDir(), "budget.json")
	cfg := testConfig(ledgerPath)
	cfg.Credentials["auth-a"] = CredentialConfig{DailyLimitUSD: "1"}
	first, errFirst := NewTracker(cfg)
	if errFirst != nil {
		t.Fatalf("NewTracker() error = %v", errFirst)
	}
	first.HandleUsage(context.Background(), usage.Record{
		AuthID: "auth-a",
		Model:  "fallback",
		Detail: usage.Detail{TokenBreakdown: usage.NewIndependentTokenBreakdown(1_000_000, 0, 0, 0, 0, 0)},
	})
	first.HandleUsage(context.Background(), usage.Record{
		AuthID: "auth-a",
		Model:  "fallback",
		Detail: usage.Detail{TokenBreakdown: usage.NewIndependentTokenBreakdown(1, 0, 0, 0, 0, 0)},
	})
	if first.Allows("auth-a", time.Now()) {
		t.Fatal("Allows() = true after natural overage")
	}
	if !first.Allows("auth-a", time.Now().AddDate(0, 0, 1)) {
		t.Fatal("Allows() = false for a new local date")
	}

	restored, errRestored := NewTracker(cfg)
	if errRestored != nil {
		t.Fatalf("NewTracker() restore error = %v", errRestored)
	}
	if restored.Allows("auth-a", time.Now()) {
		t.Fatal("restored Allows() = true after reaching limit")
	}
}

func TestTrackerApplyConfigDoesNotRepriceSettlements(t *testing.T) {
	ledgerPath := filepath.Join(t.TempDir(), "budget.json")
	cfg := testConfig(ledgerPath)
	tracker, errTracker := NewTracker(cfg)
	if errTracker != nil {
		t.Fatalf("NewTracker() error = %v", errTracker)
	}
	record := usage.Record{AuthID: "auth-a", Model: "fallback", Detail: usage.Detail{TokenBreakdown: usage.NewIndependentTokenBreakdown(1_000_000, 0, 0, 0, 0, 0)}}
	tracker.HandleUsage(context.Background(), record)
	updated := cfg
	updated.Prices.Default.Input = "2"
	if errApply := tracker.ApplyConfig(updated); errApply != nil {
		t.Fatalf("ApplyConfig() error = %v", errApply)
	}
	tracker.HandleUsage(context.Background(), record)
	stored, errLoad := loadLedger(ledgerPath)
	if errLoad != nil {
		t.Fatalf("loadLedger() error = %v", errLoad)
	}
	if stored.Entries[0].CostUSD != "1" || stored.Entries[1].CostUSD != "2" || stored.Entries[1].DailyTotalUSD != "3" {
		t.Fatalf("reload entries = %+v", stored.Entries)
	}
}

func TestTrackerRetriesPersistenceAndSerializesConcurrentSettlements(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "later")
	ledgerPath := filepath.Join(directory, "budget.json")
	cfg := testConfig(ledgerPath)
	tracker, errTracker := NewTracker(cfg)
	if errTracker != nil {
		t.Fatalf("NewTracker() error = %v", errTracker)
	}
	record := usage.Record{AuthID: "auth-a", Model: "fallback", Detail: usage.Detail{TokenBreakdown: usage.NewIndependentTokenBreakdown(100_000, 0, 0, 0, 0, 0)}}
	tracker.HandleUsage(context.Background(), record)
	if tracker.LastPersistenceError() == nil {
		t.Fatal("LastPersistenceError() = nil after unavailable directory")
	}
	if errMkdir := os.Mkdir(directory, 0o700); errMkdir != nil {
		t.Fatalf("Mkdir() error = %v", errMkdir)
	}

	const workers = 19
	var workersGroup sync.WaitGroup
	for range workers {
		workersGroup.Add(1)
		go func() {
			defer workersGroup.Done()
			tracker.HandleUsage(context.Background(), record)
		}()
	}
	workersGroup.Wait()
	if errPersist := tracker.LastPersistenceError(); errPersist != nil {
		t.Fatalf("LastPersistenceError() = %v after retry", errPersist)
	}
	stored, errLoad := loadLedger(ledgerPath)
	if errLoad != nil {
		t.Fatalf("loadLedger() error = %v", errLoad)
	}
	if len(stored.Entries) != workers+1 {
		t.Fatalf("entries = %d, want %d", len(stored.Entries), workers+1)
	}
	expected := big.NewRat(int64(workers+1), 10)
	if stored.Entries[len(stored.Entries)-1].DailyTotalUSD != expected.RatString() {
		t.Fatalf("daily total = %q, want %q", stored.Entries[len(stored.Entries)-1].DailyTotalUSD, expected.RatString())
	}
}
