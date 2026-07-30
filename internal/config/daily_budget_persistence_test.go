package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSaveConfigPreserveCommentsPrunesRemovedDailyBudgetEntries verifies UI deletions reach YAML.
func TestSaveConfigPreserveCommentsPrunesRemovedDailyBudgetEntries(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	content := `daily-budget:
  ledger-file: daily-budget.json
  credentials:
    auth-a:
      daily-limit-usd: "10"
  prices:
    default:
      input: "1"
      cached-input: "1"
      output: "1"
      reasoning: "1"
    models:
      old-model:
        input: "1"
        cached-input: "1"
        output: "1"
        reasoning: "1"
`
	if errWrite := os.WriteFile(configPath, []byte(content), 0o600); errWrite != nil {
		t.Fatalf("write config: %v", errWrite)
	}
	cfg, errParse := LoadConfig(configPath)
	if errParse != nil {
		t.Fatalf("load config: %v", errParse)
	}
	cfg.DailyBudget.Credentials = map[string]DailyBudgetCredentialConfig{}
	cfg.DailyBudget.Prices.Models = map[string]DailyBudgetPriceConfig{}
	if errSave := SaveConfigPreserveComments(configPath, cfg); errSave != nil {
		t.Fatalf("save config: %v", errSave)
	}
	saved, errRead := os.ReadFile(configPath)
	if errRead != nil {
		t.Fatalf("read saved config: %v", errRead)
	}
	for _, removed := range []string{"auth-a", "old-model"} {
		if strings.Contains(string(saved), removed) {
			t.Fatalf("saved config still contains removed %q:\n%s", removed, saved)
		}
	}
}
