package budget

import (
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
)

// ledgerVersion identifies the on-disk JSON ledger format.
const ledgerVersion = 1

// ledger persists all settled usage records.
type ledger struct {
	Version int           `json:"version"`
	Entries []ledgerEntry `json:"entries"`
}

// ledgerEntry is one exact daily-budget settlement.
type ledgerEntry struct {
	Date              string `json:"date"`
	AuthID            string `json:"auth_id"`
	Model             string `json:"model"`
	InputTokens       int64  `json:"input_tokens"`
	CachedInputTokens int64  `json:"cached_input_tokens"`
	OutputTokens      int64  `json:"output_tokens"`
	ReasoningTokens   int64  `json:"reasoning_tokens"`
	CostUSD           string `json:"cost_usd"`
	DailyTotalUSD     string `json:"daily_total_usd"`
}

// loadLedger reads a ledger or returns a new empty ledger when it does not exist.
func loadLedger(path string) (ledger, error) {
	contents, errRead := os.ReadFile(path)
	if os.IsNotExist(errRead) {
		return ledger{Version: ledgerVersion}, nil
	}
	if errRead != nil {
		return ledger{}, fmt.Errorf("read daily budget ledger: %w", errRead)
	}
	var stored ledger
	if errDecode := json.Unmarshal(contents, &stored); errDecode != nil {
		return ledger{}, fmt.Errorf("decode daily budget ledger: %w", errDecode)
	}
	if stored.Version != ledgerVersion {
		return ledger{}, fmt.Errorf("unsupported daily budget ledger version %d", stored.Version)
	}
	for entryIndex, entry := range stored.Entries {
		if errEntry := validateLedgerEntry(entry); errEntry != nil {
			return ledger{}, fmt.Errorf("invalid daily budget ledger entry %d: %w", entryIndex, errEntry)
		}
	}
	return stored, nil
}

// validateLedgerEntry ensures a persisted record can safely restore a total.
func validateLedgerEntry(entry ledgerEntry) error {
	if entry.Date == "" || entry.AuthID == "" || entry.Model == "" {
		return fmt.Errorf("date, AuthID, and model are required")
	}
	if entry.InputTokens < 0 || entry.CachedInputTokens < 0 || entry.OutputTokens < 0 || entry.ReasoningTokens < 0 {
		return fmt.Errorf("token buckets must be non-negative")
	}
	if _, errCost := parseLedgerRat(entry.CostUSD); errCost != nil {
		return fmt.Errorf("cost: %w", errCost)
	}
	if _, errTotal := parseLedgerRat(entry.DailyTotalUSD); errTotal != nil {
		return fmt.Errorf("daily total: %w", errTotal)
	}
	return nil
}

// parseLedgerRat parses an exact rational value persisted by the tracker.
func parseLedgerRat(raw string) (*big.Rat, error) {
	parsed, okParsed := new(big.Rat).SetString(raw)
	if !okParsed || parsed.Sign() < 0 {
		return nil, fmt.Errorf("must be a non-negative rational number")
	}
	return parsed, nil
}

// writeLedger atomically replaces the ledger using a unique adjacent temporary file.
func writeLedger(path string, stored ledger) error {
	directory := filepath.Dir(path)
	temporary, errTemporary := os.CreateTemp(directory, filepath.Base(path)+".tmp-*")
	if errTemporary != nil {
		return fmt.Errorf("create daily budget ledger temporary file: %w", errTemporary)
	}
	encoder := json.NewEncoder(temporary)
	encoder.SetIndent("", "  ")
	if errEncode := encoder.Encode(stored); errEncode != nil {
		if errClose := temporary.Close(); errClose != nil {
			return fmt.Errorf("encode daily budget ledger: %w (also close temporary file: %v)", errEncode, errClose)
		}
		return fmt.Errorf("encode daily budget ledger: %w", errEncode)
	}
	if errClose := temporary.Close(); errClose != nil {
		return fmt.Errorf("close daily budget ledger temporary file: %w", errClose)
	}
	if errRename := os.Rename(temporary.Name(), path); errRename != nil {
		return fmt.Errorf("replace daily budget ledger: %w", errRename)
	}
	return nil
}
