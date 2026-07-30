package management

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

func TestGetDailyBudgetModels(t *testing.T) {
	gin.SetMode(gin.TestMode)
	defaultInput := config.DecimalConfigValue("2.50")
	defaultCachedInput := config.DecimalConfigValue("1.25")
	defaultOutput := config.DecimalConfigValue("10.00")
	defaultReasoning := config.DecimalConfigValue("10.00")
	overrideInput := config.DecimalConfigValue("1.00")
	overrideCachedInput := config.DecimalConfigValue("0.50")
	overrideOutput := config.DecimalConfigValue("5.00")
	overrideReasoning := config.DecimalConfigValue("5.00")
	limitA := config.DecimalConfigValue("10.00")
	limitB := config.DecimalConfigValue("20.00")

	cfg := &config.Config{DailyBudget: config.DailyBudgetConfig{
		LedgerFile: "daily-budget.json",
		Credentials: map[string]config.DailyBudgetCredentialConfig{
			"auth-a":        {DailyLimitUSD: &limitA},
			"auth-b":        {DailyLimitUSD: &limitB},
			"disabled-auth": {DailyLimitUSD: &limitA},
		},
		Prices: config.DailyBudgetPricesConfig{
			Default: &config.DailyBudgetPriceConfig{
				Input:       &defaultInput,
				CachedInput: &defaultCachedInput,
				Output:      &defaultOutput,
				Reasoning:   &defaultReasoning,
			},
			Models: map[string]config.DailyBudgetPriceConfig{
				"model-a": {
					Input:       &overrideInput,
					CachedInput: &overrideCachedInput,
					Output:      &overrideOutput,
					Reasoning:   &overrideReasoning,
				},
			},
		},
	}}
	manager := coreauth.NewManager(nil, nil, nil)
	for _, auth := range []*coreauth.Auth{
		{ID: "auth-a", Index: "credential-a", Provider: "claude"},
		{ID: "auth-b", Index: "credential-b", Provider: "claude"},
		{ID: "disabled-auth", Index: "disabled-credential", Provider: "claude", Status: coreauth.StatusDisabled},
		{ID: "without-budget", Index: "credential-without-budget", Provider: "claude"},
	} {
		if _, errRegister := manager.Register(context.Background(), auth); errRegister != nil {
			t.Fatalf("Register(%q) error = %v", auth.ID, errRegister)
		}
	}

	modelRegistry := registry.GetGlobalRegistry()
	for _, authID := range []string{"auth-a", "auth-b", "disabled-auth", "without-budget"} {
		authID := authID
		t.Cleanup(func() { modelRegistry.UnregisterClient(authID) })
	}
	modelRegistry.RegisterClient("auth-a", "claude", []*registry.ModelInfo{
		{ID: "model-b", DisplayName: "Model B"},
		{ID: "model-a", DisplayName: "Model A"},
	})
	modelRegistry.RegisterClient("auth-b", "claude", []*registry.ModelInfo{{ID: "model-a"}})
	modelRegistry.RegisterClient("disabled-auth", "claude", []*registry.ModelInfo{{ID: "disabled-model"}})
	modelRegistry.RegisterClient("without-budget", "claude", []*registry.ModelInfo{{ID: "unbudgeted-model"}})

	h := NewHandlerWithoutConfigFilePath(cfg, manager)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v0/management/daily-budget-models", nil)
	h.GetDailyBudgetModels(ctx)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d body=%s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	var response struct {
		Models []dailyBudgetModelResponse `json:"models"`
	}
	if errDecode := json.Unmarshal(recorder.Body.Bytes(), &response); errDecode != nil {
		t.Fatalf("decode response: %v", errDecode)
	}
	if len(response.Models) != 3 {
		t.Fatalf("models = %#v, want 3 entries", response.Models)
	}

	first := response.Models[0]
	if first.ModelID != "model-a" || first.Credential != "credential-a" || first.DailyLimitUSD != "10.00" {
		t.Fatalf("first model = %+v, want model-a credential-a with limit 10.00", first)
	}
	if first.Price.Source != "model" || first.Price.Input != "1.00" || first.Price.Output != "5.00" {
		t.Fatalf("override price = %+v, want model override", first.Price)
	}
	second := response.Models[1]
	if second.ModelID != "model-a" || second.Credential != "credential-b" || second.DailyLimitUSD != "20.00" {
		t.Fatalf("second model = %+v, want independent credential-b entry", second)
	}
	if second.Price.Source != "model" || second.Price.CachedInput != "0.50" || second.Price.Reasoning != "5.00" {
		t.Fatalf("second override price = %+v, want model override", second.Price)
	}
	third := response.Models[2]
	if third.ModelID != "model-b" || third.Price.Source != "default" || third.Price.Input != "2.50" {
		t.Fatalf("third model = %+v, want default-priced model-b", third)
	}

	var raw map[string]any
	if errDecode := json.Unmarshal(recorder.Body.Bytes(), &raw); errDecode != nil {
		t.Fatalf("decode raw response: %v", errDecode)
	}
	entry := raw["models"].([]any)[0].(map[string]any)
	for _, sensitiveField := range []string{"auth_id", "id", "api_key", "ledger_file", "path"} {
		if _, found := entry[sensitiveField]; found {
			t.Fatalf("response leaked %q: %#v", sensitiveField, entry)
		}
	}
}

func TestGetDailyBudgetModelsReturnsEmptyWithoutManager(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewHandlerWithoutConfigFilePath(&config.Config{}, nil)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v0/management/daily-budget-models", nil)
	h.GetDailyBudgetModels(ctx)

	if recorder.Code != http.StatusOK || recorder.Body.String() != `{"models":[]}` {
		t.Fatalf("response = status %d body %s, want empty model list", recorder.Code, recorder.Body.String())
	}
}
