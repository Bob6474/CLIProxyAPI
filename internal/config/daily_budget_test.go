package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// validDailyBudgetYAML supplies a complete enabled daily budget configuration.
const validDailyBudgetYAML = `daily-budget:
  ledger-file: ./data/daily-budget.json
  credentials:
    auth-a:
      daily-limit-usd: "10.00"
  prices:
    default:
      input: 2.50
      cached-input: "1.25"
      output: 10
      reasoning: 10
    models:
      gpt-5:
        input: "1.25"
        cached-input: 0.125
        output: "10.00"
        reasoning: 10
`

func TestDailyBudgetValidation(t *testing.T) {
	tests := []struct {
		name  string
		yaml  string
		valid bool
	}{
		{name: "disabled without section", yaml: "{}", valid: true},
		{name: "disabled with empty credentials", yaml: "daily-budget:\n  credentials: {}", valid: true},
		{name: "valid default fallback and model override", yaml: validDailyBudgetYAML, valid: true},
		{name: "missing ledger file", yaml: strings.Replace(validDailyBudgetYAML, "  ledger-file: ./data/daily-budget.json\n", "", 1)},
		{name: "missing default price", yaml: strings.Replace(validDailyBudgetYAML, "    default:\n      input: 2.50\n      cached-input: \"1.25\"\n      output: 10\n      reasoning: 10\n", "", 1)},
		{name: "missing price dimension", yaml: strings.Replace(validDailyBudgetYAML, "      reasoning: 10\n", "", 1)},
		{name: "negative limit", yaml: strings.Replace(validDailyBudgetYAML, "\"10.00\"", "-1", 1)},
		{name: "negative price", yaml: strings.Replace(validDailyBudgetYAML, "input: 2.50", "input: -2.50", 1)},
		{name: "invalid price", yaml: strings.Replace(validDailyBudgetYAML, "input: 2.50", "input: not-a-number", 1)},
		{name: "empty AuthID", yaml: strings.Replace(validDailyBudgetYAML, "    auth-a:", "    \"\":", 1)},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg, errParse := ParseConfigBytes([]byte(test.yaml))
			if test.valid {
				if errParse != nil {
					t.Fatalf("ParseConfigBytes() error = %v", errParse)
				}
				if errValidate := cfg.ValidateDailyBudget(); errValidate != nil {
					t.Fatalf("ValidateDailyBudget() error = %v", errValidate)
				}
				return
			}
			if errParse == nil {
				t.Fatal("ParseConfigBytes() error = nil, want validation error")
			}
		})
	}
}

func TestLoadConfigValidatesDailyBudget(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	if errWrite := os.WriteFile(configPath, []byte(validDailyBudgetYAML), 0o600); errWrite != nil {
		t.Fatalf("write config: %v", errWrite)
	}
	if _, errLoad := LoadConfig(configPath); errLoad != nil {
		t.Fatalf("LoadConfig() error = %v", errLoad)
	}

	invalidConfig := strings.Replace(validDailyBudgetYAML, "  ledger-file: ./data/daily-budget.json\n", "", 1)
	if errWrite := os.WriteFile(configPath, []byte(invalidConfig), 0o600); errWrite != nil {
		t.Fatalf("write invalid config: %v", errWrite)
	}
	if _, errLoad := LoadConfig(configPath); errLoad == nil {
		t.Fatal("LoadConfig() error = nil, want validation error")
	}
}
