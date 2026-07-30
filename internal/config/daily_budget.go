package config

import (
	"fmt"
	"math/big"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// DailyBudgetConfig configures per-credential daily spending limits and token prices.
type DailyBudgetConfig struct {
	// LedgerFile is the path to the persisted daily budget ledger.
	LedgerFile string `yaml:"ledger-file" json:"ledger-file"`
	// Credentials maps stable AuthIDs to their daily limit settings.
	Credentials map[string]DailyBudgetCredentialConfig `yaml:"credentials" json:"credentials"`
	// Prices defines default and model-specific token prices.
	Prices DailyBudgetPricesConfig `yaml:"prices" json:"prices"`
}

// DailyBudgetCredentialConfig configures one credential's daily spending limit.
type DailyBudgetCredentialConfig struct {
	// DailyLimitUSD is the optional daily spending limit in US dollars.
	DailyLimitUSD *DecimalConfigValue `yaml:"daily-limit-usd" json:"daily-limit-usd"`
}

// DailyBudgetPricesConfig defines default and model-specific token prices.
type DailyBudgetPricesConfig struct {
	// Default is the required fallback price for unmatched upstream models.
	Default *DailyBudgetPriceConfig `yaml:"default" json:"default"`
	// Models maps final upstream model names to complete price overrides.
	Models map[string]DailyBudgetPriceConfig `yaml:"models" json:"models"`
}

// DailyBudgetPriceConfig defines prices in USD per one million tokens.
type DailyBudgetPriceConfig struct {
	// Input is the price for uncached input tokens and cache writes.
	Input *DecimalConfigValue `yaml:"input" json:"input"`
	// CachedInput is the price for cache-read input tokens.
	CachedInput *DecimalConfigValue `yaml:"cached-input" json:"cached-input"`
	// Output is the price for non-reasoning output tokens.
	Output *DecimalConfigValue `yaml:"output" json:"output"`
	// Reasoning is the price for reasoning output tokens.
	Reasoning *DecimalConfigValue `yaml:"reasoning" json:"reasoning"`
}

// DecimalConfigValue preserves a decimal YAML scalar for runtime compilation.
type DecimalConfigValue string

// decimalConfigPattern accepts non-exponent decimal literals without surrounding whitespace.
var decimalConfigPattern = regexp.MustCompile(`^[+]?(?:\d+(?:\.\d*)?|\.\d+)$`)

// UnmarshalYAML accepts decimal values written as YAML strings or numeric scalars.
func (v *DecimalConfigValue) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind != yaml.ScalarNode || (value.Tag != "!!str" && value.Tag != "!!int" && value.Tag != "!!float") {
		return fmt.Errorf("must be a decimal string or number")
	}
	*v = DecimalConfigValue(value.Value)
	return nil
}

// ValidateDailyBudget validates the daily budget configuration contract.
func (cfg *Config) ValidateDailyBudget() error {
	if cfg == nil || len(cfg.DailyBudget.Credentials) == 0 {
		return nil
	}
	if strings.TrimSpace(cfg.DailyBudget.LedgerFile) == "" {
		return fmt.Errorf("daily-budget.ledger-file is required when credentials are configured")
	}
	if cfg.DailyBudget.Prices.Default == nil {
		return fmt.Errorf("daily-budget.prices.default is required when credentials are configured")
	}
	if errValidate := validateDailyBudgetPrice(cfg.DailyBudget.Prices.Default, "daily-budget.prices.default"); errValidate != nil {
		return errValidate
	}
	for authID, credential := range cfg.DailyBudget.Credentials {
		if strings.TrimSpace(authID) == "" {
			return fmt.Errorf("daily-budget.credentials: AuthID must not be empty")
		}
		if errValidate := validateDailyBudgetDecimal(credential.DailyLimitUSD, "daily-budget.credentials."+authID+".daily-limit-usd", false); errValidate != nil {
			return errValidate
		}
	}
	for model, price := range cfg.DailyBudget.Prices.Models {
		if errValidate := validateDailyBudgetPrice(&price, "daily-budget.prices.models."+model); errValidate != nil {
			return errValidate
		}
	}
	return nil
}

// validateDailyBudgetPrice validates that a price contains every required dimension.
func validateDailyBudgetPrice(price *DailyBudgetPriceConfig, path string) error {
	if price == nil {
		return fmt.Errorf("%s is required", path)
	}
	if errValidate := validateDailyBudgetDecimal(price.Input, path+".input", true); errValidate != nil {
		return errValidate
	}
	if errValidate := validateDailyBudgetDecimal(price.CachedInput, path+".cached-input", true); errValidate != nil {
		return errValidate
	}
	if errValidate := validateDailyBudgetDecimal(price.Output, path+".output", true); errValidate != nil {
		return errValidate
	}
	return validateDailyBudgetDecimal(price.Reasoning, path+".reasoning", true)
}

// validateDailyBudgetDecimal validates a required or optional non-negative decimal value.
func validateDailyBudgetDecimal(value *DecimalConfigValue, path string, required bool) error {
	if value == nil {
		if required {
			return fmt.Errorf("%s is required", path)
		}
		return nil
	}
	literal := string(*value)
	if !decimalConfigPattern.MatchString(literal) {
		return fmt.Errorf("%s must be a decimal number", path)
	}
	parsed, ok := new(big.Rat).SetString(literal)
	if !ok || parsed.Sign() < 0 {
		return fmt.Errorf("%s must be a non-negative decimal number", path)
	}
	return nil
}
