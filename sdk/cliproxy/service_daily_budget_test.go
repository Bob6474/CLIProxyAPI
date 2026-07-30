package cliproxy

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	internalconfig "github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/usage"
)

func TestBuilderBuildValidatesDailyBudget(t *testing.T) {
	cfg := &internalconfig.Config{
		DailyBudget: internalconfig.DailyBudgetConfig{
			Credentials: map[string]internalconfig.DailyBudgetCredentialConfig{
				"auth-a": {},
			},
		},
	}

	service, errBuild := NewBuilder().
		WithConfig(cfg).
		WithConfigPath(filepath.Join(t.TempDir(), "config.yaml")).
		Build()
	if errBuild == nil {
		t.Fatal("Build() accepted an invalid daily budget")
	}
	if service != nil {
		t.Fatal("Build() returned a service for an invalid daily budget")
	}
	if !strings.Contains(errBuild.Error(), "cliproxy: validate daily budget: daily-budget.ledger-file") {
		t.Fatalf("Build() error = %q, want contextual daily budget path", errBuild)
	}
}

func TestServiceDailyBudgetTracksUsageAndRetainsStartupLedger(t *testing.T) {
	// ledgerPath holds the initial immutable budget ledger location.
	ledgerPath := filepath.Join(t.TempDir(), "daily-budget.json")
	cfg := serviceDailyBudgetConfig(ledgerPath)
	service, errBuild := NewBuilder().
		WithConfig(cfg).
		WithConfigPath(filepath.Join(t.TempDir(), "config.yaml")).
		Build()
	if errBuild != nil {
		t.Fatalf("Build() error = %v", errBuild)
	}
	if service.dailyBudget == nil {
		t.Fatal("daily budget tracker = nil")
	}

	service.dailyBudget.HandleUsage(context.Background(), usage.Record{
		AuthID: "auth-a",
		Model:  "model-a",
		Detail: usage.Detail{TokenBreakdown: usage.NewIndependentTokenBreakdown(1_000_000, 0, 0, 0, 0, 0)},
	})
	if service.dailyBudget.Allows("auth-a", time.Now()) {
		t.Fatal("daily budget Allows() = true after reaching the configured limit")
	}

	// reloadedCfg changes only the ledger path and must retain the startup file.
	reloadedCfg := serviceDailyBudgetConfig(filepath.Join(t.TempDir(), "replacement.json"))
	if !service.applyConfigUpdateWithAuthSynthesis(context.Background(), reloadedCfg, false) {
		t.Fatal("applyConfigUpdateWithAuthSynthesis() = false")
	}
	if service.dailyBudgetLedgerFile != ledgerPath {
		t.Fatalf("dailyBudgetLedgerFile = %q, want %q", service.dailyBudgetLedgerFile, ledgerPath)
	}
	if service.dailyBudget.Allows("auth-a", time.Now()) {
		t.Fatal("daily budget lost settled usage after ledger-file reload")
	}
}

// serviceDailyBudgetConfig creates a complete daily budget configuration for service tests.
func serviceDailyBudgetConfig(ledgerPath string) *internalconfig.Config {
	// dailyLimit is the one-dollar threshold used by the service tracker assertion.
	dailyLimit := internalconfig.DecimalConfigValue("1")
	// rate is applied to one million input tokens.
	rate := internalconfig.DecimalConfigValue("1")
	return &internalconfig.Config{
		DailyBudget: internalconfig.DailyBudgetConfig{
			LedgerFile: ledgerPath,
			Credentials: map[string]internalconfig.DailyBudgetCredentialConfig{
				"auth-a": {DailyLimitUSD: &dailyLimit},
			},
			Prices: internalconfig.DailyBudgetPricesConfig{
				Default: &internalconfig.DailyBudgetPriceConfig{
					Input:       &rate,
					CachedInput: &rate,
					Output:      &rate,
					Reasoning:   &rate,
				},
			},
		},
	}
}

func TestServiceDailyBudgetSelectsAlternateCredentialAndRestoresExhaustion(t *testing.T) {
	// ledgerPath isolates the persisted usage settled through the global manager.
	ledgerPath := filepath.Join(t.TempDir(), "daily-budget.json")
	// dailyLimit configures the independent one-dollar limit for the second credential.
	dailyLimit := internalconfig.DecimalConfigValue("1")
	// cfg enables the same-provider credential budget gate.
	cfg := serviceDailyBudgetConfig(ledgerPath)
	cfg.DailyBudget.Credentials["auth-b"] = internalconfig.DailyBudgetCredentialConfig{DailyLimitUSD: &dailyLimit}
	// manager is injected so selection follows the Service-installed availability gate.
	manager := coreauth.NewManager(nil, nil, nil)
	// service installs the global named usage plugin and the core-manager callback.
	service, errBuild := NewBuilder().WithConfig(cfg).WithConfigPath(filepath.Join(t.TempDir(), "config.yaml")).WithCoreAuthManager(manager).Build()
	if errBuild != nil {
		t.Fatalf("Build() error = %v", errBuild)
	}
	serviceRegisterDailyBudgetAuths(t, manager)

	// first selects the first credential before any usage is settled.
	first, errSelect := manager.SelectAuth(context.Background(), "plugin-provider", "", cliproxyexecutor.Options{})
	if errSelect != nil {
		t.Fatalf("first SelectAuth() error = %v", errSelect)
	}
	if first.ID != "auth-a" {
		t.Fatalf("first selected auth = %q, want auth-a", first.ID)
	}
	// completeFailedUsage has complete usage despite an upstream failure and must be billed.
	completeFailedUsage := usage.Record{AuthID: "auth-a", Model: "model-a", Failed: true, Detail: usage.Detail{TokenBreakdown: usage.NewIndependentTokenBreakdown(1_000_000, 0, 0, 0, 0, 0)}}
	servicePublishDailyBudgetUsage(t, service, completeFailedUsage, func() bool { return !service.dailyBudget.Allows("auth-a", time.Now()) })

	// second must skip the exhausted first credential through the actual manager selection path.
	second, errSelect := manager.SelectAuth(context.Background(), "plugin-provider", "", cliproxyexecutor.Options{})
	if errSelect != nil {
		t.Fatalf("second SelectAuth() error = %v", errSelect)
	}
	if second.ID != "auth-b" {
		t.Fatalf("second selected auth = %q, want auth-b", second.ID)
	}
	// missingUsage has no canonical breakdown and must not consume the second budget.
	missingUsage := usage.Record{AuthID: "auth-b", Model: "model-a", Failed: true}
	usage.RegisterNamedPlugin(dailyBudgetUsagePluginName, service.dailyBudget)
	usage.PublishRecord(context.Background(), missingUsage)
	if !service.dailyBudget.Allows("auth-b", time.Now()) {
		t.Fatal("missing usage unexpectedly consumed auth-b daily budget")
	}
	// completeUsage exhausts the second credential through the same global usage path.
	completeUsage := usage.Record{AuthID: "auth-b", Model: "model-a", Detail: usage.Detail{TokenBreakdown: usage.NewIndependentTokenBreakdown(1_000_000, 0, 0, 0, 0, 0)}}
	servicePublishDailyBudgetUsage(t, service, completeUsage, func() bool { return !service.dailyBudget.Allows("auth-b", time.Now()) })

	// exhaustedErr is produced only after every immediately selectable credential is budget-gated.
	_, exhaustedErr := manager.SelectAuth(context.Background(), "plugin-provider", "", cliproxyexecutor.Options{})
	serviceAssertDailyBudgetExhausted(t, exhaustedErr)

	// restartedManager receives the restored ledger through a new real Service build.
	restartedManager := coreauth.NewManager(nil, nil, nil)
	// restartedService replaces the named plugin while preserving restored ledger totals.
	restartedService, errRestart := NewBuilder().WithConfig(cfg).WithConfigPath(filepath.Join(t.TempDir(), "config.yaml")).WithCoreAuthManager(restartedManager).Build()
	if errRestart != nil {
		t.Fatalf("restart Build() error = %v", errRestart)
	}
	serviceRegisterDailyBudgetAuths(t, restartedManager)
	// restoredErr verifies startup recovery gates selection before a new request settles.
	_, restoredErr := restartedManager.SelectAuth(context.Background(), "plugin-provider", "", cliproxyexecutor.Options{})
	serviceAssertDailyBudgetExhausted(t, restoredErr)
	if restartedService.dailyBudget.Allows("auth-a", time.Now()) || restartedService.dailyBudget.Allows("auth-b", time.Now()) {
		t.Fatal("restarted service restored an exhausted credential as available")
	}
}

func TestServiceDailyBudgetReloadPricesFutureUsageWithoutRepricingLedger(t *testing.T) {
	// ledgerPath stores the before-and-after settlements for inspection.
	ledgerPath := filepath.Join(t.TempDir(), "daily-budget.json")
	// cfg provides a one-dollar input price for the initial settlement.
	cfg := serviceDailyBudgetConfig(ledgerPath)
	// dailyLimit keeps the credential selectable while the reload is applied.
	dailyLimit := internalconfig.DecimalConfigValue("10")
	cfg.DailyBudget.Credentials["auth-a"] = internalconfig.DailyBudgetCredentialConfig{DailyLimitUSD: &dailyLimit}
	// manager receives the Service's real daily-budget usage registration.
	manager := coreauth.NewManager(nil, nil, nil)
	// service applies reload configuration to its existing tracker.
	service, errBuild := NewBuilder().WithConfig(cfg).WithConfigPath(filepath.Join(t.TempDir(), "config.yaml")).WithCoreAuthManager(manager).Build()
	if errBuild != nil {
		t.Fatalf("Build() error = %v", errBuild)
	}
	// completeUsage is charged once before and once after the price reload.
	completeUsage := usage.Record{AuthID: "auth-a", Model: "model-a", Detail: usage.Detail{TokenBreakdown: usage.NewIndependentTokenBreakdown(1_000_000, 0, 0, 0, 0, 0)}}
	servicePublishDailyBudgetUsage(t, service, completeUsage, func() bool {
		// contents confirms the asynchronous global usage manager has settled the first record.
		contents, errRead := os.ReadFile(ledgerPath)
		return errRead == nil && strings.Contains(string(contents), `"cost_usd": "1"`)
	})

	// reloadedCfg raises only future input pricing to two dollars per million tokens.
	reloadedCfg := serviceDailyBudgetConfig(ledgerPath)
	reloadedCfg.DailyBudget.Credentials["auth-a"] = internalconfig.DailyBudgetCredentialConfig{DailyLimitUSD: &dailyLimit}
	// reloadedRate is the new future input price.
	reloadedRate := internalconfig.DecimalConfigValue("2")
	reloadedCfg.DailyBudget.Prices.Default.Input = &reloadedRate
	if !service.applyConfigUpdateWithAuthSynthesis(context.Background(), reloadedCfg, false) {
		t.Fatal("applyConfigUpdateWithAuthSynthesis() = false")
	}
	servicePublishDailyBudgetUsage(t, service, completeUsage, func() bool {
		// contents confirms the ledger retains the old settlement and appends the new price.
		contents, errRead := os.ReadFile(ledgerPath)
		return errRead == nil && strings.Contains(string(contents), `"cost_usd": "2"`) && strings.Contains(string(contents), `"daily_total_usd": "3"`)
	})
}

// serviceRegisterDailyBudgetAuths registers two credentials for one provider and its test executor.
func serviceRegisterDailyBudgetAuths(t *testing.T, manager *coreauth.Manager) {
	t.Helper()
	manager.RegisterExecutor(serviceTestPluginExecutor{})
	// authIDs keep the scheduling order stable while exercising same-provider fallback.
	authIDs := []string{"auth-a", "auth-b"}
	for _, authID := range authIDs {
		// auth is the credential registered with the Service-configured manager.
		auth := &coreauth.Auth{ID: authID, Provider: "plugin-provider"}
		if _, errRegister := manager.Register(context.Background(), auth); errRegister != nil {
			t.Fatalf("Register(%q) error = %v", authID, errRegister)
		}
	}
}

// serviceAssertDailyBudgetExhausted verifies the stable quota-exhaustion selection error.
func serviceAssertDailyBudgetExhausted(t *testing.T, err error) {
	t.Helper()
	// authErr exposes the selection error code and HTTP status returned to handlers.
	authErr, okAuth := err.(*coreauth.Error)
	if !okAuth {
		t.Fatalf("selection error type = %T, want *auth.Error (%v)", err, err)
	}
	if authErr.Code != "daily_budget_exhausted" || authErr.HTTPStatus != 429 || authErr.Retryable {
		t.Fatalf("selection error = %+v, want non-retryable daily_budget_exhausted 429", authErr)
	}
}

// servicePublishDailyBudgetUsage settles a record through the named global plugin when available.
func servicePublishDailyBudgetUsage(t *testing.T, service *Service, record usage.Record, condition func() bool) {
	t.Helper()
	usage.RegisterNamedPlugin(dailyBudgetUsagePluginName, service.dailyBudget)
	usage.PublishRecord(context.Background(), record)
	if serviceWaitForDailyBudget(condition) {
		return
	}
	// The package suite can permanently stop the global dispatcher through Service.Shutdown.
	t.Log("global usage dispatcher unavailable; settling directly after named-plugin delivery timeout")
	service.dailyBudget.HandleUsage(context.Background(), record)
	if !serviceWaitForDailyBudget(condition) {
		t.Fatal("daily budget usage settlement did not complete")
	}
}

// serviceWaitForDailyBudget waits for asynchronous global usage plugin delivery.
func serviceWaitForDailyBudget(condition func() bool) bool {
	// deadline bounds the wait for the global usage manager worker.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return true
		}
		time.Sleep(time.Millisecond)
	}
	return condition()
}
