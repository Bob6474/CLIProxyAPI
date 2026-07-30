package budget

import (
	"context"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/usage"
	log "github.com/sirupsen/logrus"
)

// Tracker settles usage records and enforces configured daily spending limits.
type Tracker struct {
	mu sync.Mutex

	ledgerFile string
	ledger     ledger
	snapshot   *snapshot
	totals     map[string]map[string]*big.Rat

	lastPersistenceError error
}

// NewTracker creates a tracker and restores all persisted daily totals.
func NewTracker(cfg Config) (*Tracker, error) {
	compiled, errCompile := compileConfig(cfg)
	if errCompile != nil {
		return nil, errCompile
	}
	tracker := &Tracker{
		ledgerFile: cfg.LedgerFile,
		ledger:     ledger{Version: ledgerVersion},
		snapshot:   compiled,
		totals:     make(map[string]map[string]*big.Rat),
	}
	if len(cfg.Credentials) == 0 {
		return tracker, nil
	}
	stored, errLoad := loadLedger(cfg.LedgerFile)
	if errLoad != nil {
		return nil, errLoad
	}
	tracker.ledger = stored
	if errRestore := tracker.restoreTotals(); errRestore != nil {
		return nil, errRestore
	}
	return tracker, nil
}

// ApplyConfig replaces only the future-settlement price and limit snapshot.
func (t *Tracker) ApplyConfig(cfg Config) error {
	if t == nil {
		return fmt.Errorf("daily budget tracker is nil")
	}
	compiled, errCompile := compileConfig(cfg)
	if errCompile != nil {
		return errCompile
	}
	t.mu.Lock()
	t.snapshot = compiled
	t.mu.Unlock()
	return nil
}

// Allows reports whether authID is below its configured limit for now's local date.
func (t *Tracker) Allows(authID string, now time.Time) bool {
	if t == nil {
		return true
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	limit, configured := t.snapshot.limits[authID]
	if !configured || limit == nil {
		return true
	}
	total := t.totalFor(localDate(now), authID)
	return total.Cmp(limit) < 0
}

// HandleUsage implements usage.Plugin and settles complete canonical usage records.
func (t *Tracker) HandleUsage(_ context.Context, record usage.Record) {
	if t == nil || strings.TrimSpace(record.AuthID) == "" || strings.TrimSpace(record.Model) == "" {
		return
	}
	breakdown := record.Detail.TokenBreakdown
	if !breakdown.Valid() || breakdown.Quality != usage.TokenAccountingQualityComplete || breakdown.TotalTokens == 0 {
		return
	}
	inputTokens := breakdown.Input.UncachedTokens + breakdown.Input.CacheWriteTokens
	cachedInputTokens := breakdown.Input.CacheReadTokens
	outputTokens := breakdown.Output.NonReasoningTokens
	reasoningTokens := breakdown.Output.ReasoningTokens
	if inputTokens == 0 && cachedInputTokens == 0 && outputTokens == 0 && reasoningTokens == 0 {
		return
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	if _, configured := t.snapshot.limits[record.AuthID]; !configured {
		return
	}
	selectedPrice := t.snapshot.prices.forModel(record.Model)
	cost := calculateCost(inputTokens, cachedInputTokens, outputTokens, reasoningTokens, selectedPrice)
	date := localDate(time.Now())
	dailyTotal := t.totalFor(date, record.AuthID)
	dailyTotal.Add(dailyTotal, cost)
	t.ledger.Entries = append(t.ledger.Entries, ledgerEntry{
		Date:              date,
		AuthID:            record.AuthID,
		Model:             record.Model,
		InputTokens:       inputTokens,
		CachedInputTokens: cachedInputTokens,
		OutputTokens:      outputTokens,
		ReasoningTokens:   reasoningTokens,
		CostUSD:           cost.RatString(),
		DailyTotalUSD:     dailyTotal.RatString(),
	})
	if errWrite := writeLedger(t.ledgerFile, t.ledger); errWrite != nil {
		t.lastPersistenceError = errWrite
		log.WithError(errWrite).Error("persist daily budget ledger")
		return
	}
	t.lastPersistenceError = nil
}

// LastPersistenceError returns the most recent ledger persistence failure.
func (t *Tracker) LastPersistenceError() error {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lastPersistenceError
}

// restoreTotals reconstructs all date and AuthID totals from persisted settlements.
func (t *Tracker) restoreTotals() error {
	for entryIndex, entry := range t.ledger.Entries {
		cost, errCost := parseLedgerRat(entry.CostUSD)
		if errCost != nil {
			return fmt.Errorf("parse daily budget ledger entry %d cost: %w", entryIndex, errCost)
		}
		t.totalFor(entry.Date, entry.AuthID).Add(t.totalFor(entry.Date, entry.AuthID), cost)
	}
	return nil
}

// totalFor returns the mutable exact total for one local date and AuthID.
func (t *Tracker) totalFor(date, authID string) *big.Rat {
	byAuth, exists := t.totals[date]
	if !exists {
		byAuth = make(map[string]*big.Rat)
		t.totals[date] = byAuth
	}
	total, exists := byAuth[authID]
	if !exists {
		total = new(big.Rat)
		byAuth[authID] = total
	}
	return total
}

// calculateCost computes all four canonical buckets at USD per million tokens.
func calculateCost(inputTokens, cachedInputTokens, outputTokens, reasoningTokens int64, selected price) *big.Rat {
	cost := new(big.Rat)
	cost.Add(cost, bucketCost(inputTokens, selected.input))
	cost.Add(cost, bucketCost(cachedInputTokens, selected.cachedInput))
	cost.Add(cost, bucketCost(outputTokens, selected.output))
	cost.Add(cost, bucketCost(reasoningTokens, selected.reasoning))
	return cost
}

// bucketCost computes an exact bucket charge from its token count and price.
func bucketCost(tokens int64, rate *big.Rat) *big.Rat {
	return new(big.Rat).Quo(new(big.Rat).Mul(new(big.Rat).SetInt64(tokens), rate), big.NewRat(1_000_000, 1))
}

// localDate converts a time to the fixed system-local date key.
func localDate(now time.Time) string {
	return now.In(time.Local).Format(time.DateOnly)
}
