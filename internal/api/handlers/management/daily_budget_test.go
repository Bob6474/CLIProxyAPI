package management

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

// TestDailyBudgetPutCreatesDefaultLedgerAndReloads verifies first-time configuration without YAML edits.
func TestDailyBudgetPutCreatesDefaultLedgerAndReloads(t *testing.T) {
	gin.SetMode(gin.TestMode)
	manager := coreauth.NewManager(nil, nil, nil)
	auth := &coreauth.Auth{ID: "secret-auth-id", Index: "credential-a", Provider: "claude"}
	if _, errRegister := manager.Register(context.Background(), auth); errRegister != nil {
		t.Fatalf("register auth: %v", errRegister)
	}
	h := NewHandler(&config.Config{}, writeTestConfigFile(t), manager)
	reloads, _ := captureConfigReload(h)

	initial := getDailyBudgetResponse(t, h)
	payload := `{"revision":"` + initial.Revision + `","credentials":[{"auth_index":"credential-a","enabled":true,"daily_limit_usd":"10.00"}],"default":{"input":"2.50","cached_input":"1.25","output":"10.00","reasoning":"10.00"},"models":[{"model_id":"model-a","input":"1.00","cached_input":"0.50","output":"5.00","reasoning":"5.00"}]}`
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPut, "/v0/management/daily-budget", strings.NewReader(payload))
	ctx.Request.Header.Set("Content-Type", "application/json")
	h.PutDailyBudget(ctx)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	var response dailyBudgetResponse
	if errDecode := json.Unmarshal(recorder.Body.Bytes(), &response); errDecode != nil {
		t.Fatalf("decode response: %v", errDecode)
	}
	if !response.RestartRequired {
		t.Fatal("restart_required = false, want true after first ledger initialization")
	}
	if strings.Contains(recorder.Body.String(), "daily-budget.json") || strings.Contains(recorder.Body.String(), "secret-auth-id") {
		t.Fatalf("response exposed a private path or AuthID: %s", recorder.Body.String())
	}
	if h.cfg.DailyBudget.LedgerFile == "" || h.cfg.DailyBudget.Credentials[auth.ID].DailyLimitUSD == nil {
		t.Fatalf("daily budget was not persisted in memory: %+v", h.cfg.DailyBudget)
	}
	if h.cfg.DailyBudget.Prices.Models["model-a"].Output == nil {
		t.Fatalf("model override was not saved: %+v", h.cfg.DailyBudget.Prices.Models)
	}
	reloaded := waitForAsyncReload(t, reloads)
	if reloaded.DailyBudget.Credentials[auth.ID].DailyLimitUSD == nil {
		t.Fatalf("reload snapshot did not include credential configuration: %+v", reloaded.DailyBudget)
	}
}

// TestDailyBudgetPutRejectsStaleRevision verifies concurrent writes do not overwrite newer settings.
func TestDailyBudgetPutRejectsStaleRevision(t *testing.T) {
	gin.SetMode(gin.TestMode)
	manager := coreauth.NewManager(nil, nil, nil)
	h := NewHandler(&config.Config{}, writeTestConfigFile(t), manager)
	payload := `{"revision":"stale","credentials":[],"default":{"input":"","cached_input":"","output":"","reasoning":""},"models":[]}`
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPut, "/v0/management/daily-budget", strings.NewReader(payload))
	h.PutDailyBudget(ctx)

	if recorder.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusConflict, recorder.Body.String())
	}
	if h.cfg.DailyBudget.LedgerFile != "" || len(h.cfg.DailyBudget.Credentials) != 0 || h.cfg.DailyBudget.Prices.Default != nil {
		t.Fatalf("stale request changed daily budget: %+v", h.cfg.DailyBudget)
	}
}

// TestDailyBudgetPutRejectsInvalidPrice verifies the configured decimal validation remains authoritative.
func TestDailyBudgetPutRejectsInvalidPrice(t *testing.T) {
	gin.SetMode(gin.TestMode)
	manager := coreauth.NewManager(nil, nil, nil)
	auth := &coreauth.Auth{ID: "auth-a", Index: "credential-a", Provider: "claude"}
	if _, errRegister := manager.Register(context.Background(), auth); errRegister != nil {
		t.Fatalf("register auth: %v", errRegister)
	}
	h := NewHandler(&config.Config{}, writeTestConfigFile(t), manager)
	initial := getDailyBudgetResponse(t, h)
	payload := `{"revision":"` + initial.Revision + `","credentials":[{"auth_index":"credential-a","enabled":true}],"default":{"input":"-1","cached_input":"1","output":"1","reasoning":"1"},"models":[]}`
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPut, "/v0/management/daily-budget", strings.NewReader(payload))
	h.PutDailyBudget(ctx)

	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusUnprocessableEntity, recorder.Body.String())
	}
	if len(h.cfg.DailyBudget.Credentials) != 0 {
		t.Fatalf("invalid request changed credentials: %+v", h.cfg.DailyBudget.Credentials)
	}
}

// TestGetDailyBudgetDoesNotExposePrivateConfiguration verifies the editable projection remains safe.
func TestGetDailyBudgetDoesNotExposePrivateConfiguration(t *testing.T) {
	gin.SetMode(gin.TestMode)
	limit := config.DecimalConfigValue("10")
	price := config.DecimalConfigValue("1")
	cfg := &config.Config{DailyBudget: config.DailyBudgetConfig{
		LedgerFile: "/private/daily-budget.json",
		Credentials: map[string]config.DailyBudgetCredentialConfig{
			"secret-auth-id": {DailyLimitUSD: &limit},
		},
		Prices: config.DailyBudgetPricesConfig{Default: &config.DailyBudgetPriceConfig{Input: &price, CachedInput: &price, Output: &price, Reasoning: &price}},
	}}
	manager := coreauth.NewManager(nil, nil, nil)
	auth := &coreauth.Auth{ID: "secret-auth-id", Index: "credential-a", Provider: "claude"}
	if _, errRegister := manager.Register(context.Background(), auth); errRegister != nil {
		t.Fatalf("register auth: %v", errRegister)
	}
	h := NewHandlerWithoutConfigFilePath(cfg, manager)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v0/management/daily-budget", nil)
	h.GetDailyBudget(ctx)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
	for _, privateValue := range []string{"secret-auth-id", "/private/daily-budget.json", "ledger_file", "auth_id"} {
		if strings.Contains(recorder.Body.String(), privateValue) {
			t.Fatalf("response exposed %q: %s", privateValue, recorder.Body.String())
		}
	}
	if !strings.Contains(recorder.Body.String(), "credential-a") {
		t.Fatalf("response did not expose safe credential reference: %s", recorder.Body.String())
	}
}

// getDailyBudgetResponse fetches the current editable resource for a handler test.
func getDailyBudgetResponse(t *testing.T, h *Handler) dailyBudgetResponse {
	t.Helper()
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v0/management/daily-budget", nil)
	h.GetDailyBudget(ctx)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want %d", recorder.Code, http.StatusOK)
	}
	var response dailyBudgetResponse
	if errDecode := json.Unmarshal(recorder.Body.Bytes(), &response); errDecode != nil {
		t.Fatalf("decode response: %v", errDecode)
	}
	return response
}
