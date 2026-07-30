// Package budget tracks exact per-credential daily usage costs.
package budget

import (
	"fmt"
	"math/big"
	"regexp"
	"strings"
)

// Config is the runtime daily-budget configuration independent of internal/config.
type Config struct {
	// LedgerFile stores the JSON ledger path.
	LedgerFile string
	// Credentials maps AuthIDs to their optional daily spending limits.
	Credentials map[string]CredentialConfig
	// Prices contains the default and model-specific token prices.
	Prices PricesConfig
}

// CredentialConfig configures the daily limit for one AuthID.
type CredentialConfig struct {
	// DailyLimitUSD is an optional non-negative decimal USD limit.
	DailyLimitUSD string
}

// PricesConfig contains price definitions in USD per one million tokens.
type PricesConfig struct {
	// Default is the fallback price for unmatched final upstream models.
	Default PriceConfig
	// Models maps exact final upstream model names to prices.
	Models map[string]PriceConfig
}

// PriceConfig contains the four token-bucket prices as decimal text.
type PriceConfig struct {
	// Input is the price for uncached input and cache-write tokens.
	Input string
	// CachedInput is the price for cache-read input tokens.
	CachedInput string
	// Output is the price for non-reasoning output tokens.
	Output string
	// Reasoning is the price for reasoning output tokens.
	Reasoning string
}

// snapshot is the immutable compiled configuration used while settling usage.
type snapshot struct {
	limits map[string]*big.Rat
	prices prices
}

// prices contains the compiled default and model-specific prices.
type prices struct {
	defaultPrice price
	models       map[string]price
}

// price contains exact prices for the four canonical token buckets.
type price struct {
	input       *big.Rat
	cachedInput *big.Rat
	output      *big.Rat
	reasoning   *big.Rat
}

// decimalPattern accepts non-negative, non-exponent decimal literals.
var decimalPattern = regexp.MustCompile(`^[+]?(?:\d+(?:\.\d*)?|\.\d+)$`)

// compileConfig validates and compiles decimal configuration into an immutable snapshot.
func compileConfig(cfg Config) (*snapshot, error) {
	compiled := &snapshot{
		limits: make(map[string]*big.Rat, len(cfg.Credentials)),
		prices: prices{models: make(map[string]price, len(cfg.Prices.Models))},
	}
	if len(cfg.Credentials) == 0 {
		return compiled, nil
	}
	if strings.TrimSpace(cfg.LedgerFile) == "" {
		return nil, fmt.Errorf("daily budget ledger file is required")
	}

	var errDefault error
	compiled.prices.defaultPrice, errDefault = compilePrice(cfg.Prices.Default, "default")
	if errDefault != nil {
		return nil, errDefault
	}
	for model, rawPrice := range cfg.Prices.Models {
		if strings.TrimSpace(model) == "" {
			return nil, fmt.Errorf("daily budget model must not be empty")
		}
		compiledPrice, errPrice := compilePrice(rawPrice, "model "+model)
		if errPrice != nil {
			return nil, errPrice
		}
		compiled.prices.models[model] = compiledPrice
	}
	for authID, credential := range cfg.Credentials {
		if strings.TrimSpace(authID) == "" {
			return nil, fmt.Errorf("daily budget AuthID must not be empty")
		}
		if credential.DailyLimitUSD == "" {
			compiled.limits[authID] = nil
			continue
		}
		limit, errLimit := parseDecimal(credential.DailyLimitUSD, "daily limit for "+authID)
		if errLimit != nil {
			return nil, errLimit
		}
		compiled.limits[authID] = limit
	}
	return compiled, nil
}

// compilePrice validates and compiles all required price dimensions.
func compilePrice(raw PriceConfig, name string) (price, error) {
	input, errInput := parseDecimal(raw.Input, name+" input price")
	if errInput != nil {
		return price{}, errInput
	}
	cachedInput, errCachedInput := parseDecimal(raw.CachedInput, name+" cached-input price")
	if errCachedInput != nil {
		return price{}, errCachedInput
	}
	output, errOutput := parseDecimal(raw.Output, name+" output price")
	if errOutput != nil {
		return price{}, errOutput
	}
	reasoning, errReasoning := parseDecimal(raw.Reasoning, name+" reasoning price")
	if errReasoning != nil {
		return price{}, errReasoning
	}
	return price{input: input, cachedInput: cachedInput, output: output, reasoning: reasoning}, nil
}

// parseDecimal parses a non-negative decimal literal without loss of precision.
func parseDecimal(raw, name string) (*big.Rat, error) {
	if !decimalPattern.MatchString(raw) {
		return nil, fmt.Errorf("%s must be a non-negative decimal number", name)
	}
	parsed, okParsed := new(big.Rat).SetString(raw)
	if !okParsed || parsed.Sign() < 0 {
		return nil, fmt.Errorf("%s must be a non-negative decimal number", name)
	}
	return parsed, nil
}

// forModel returns the exact matching model price or the configured default.
func (p prices) forModel(model string) price {
	if matched, okMatched := p.models[model]; okMatched {
		return matched
	}
	return p.defaultPrice
}
