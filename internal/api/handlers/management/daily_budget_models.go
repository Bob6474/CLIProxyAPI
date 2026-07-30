package management

import (
	"net/http"
	"sort"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

// dailyBudgetModelPriceResponse contains the token price values used for a model.
type dailyBudgetModelPriceResponse struct {
	Input       string `json:"input"`
	CachedInput string `json:"cached_input"`
	Output      string `json:"output"`
	Reasoning   string `json:"reasoning"`
	Source      string `json:"source"`
}

// dailyBudgetModelResponse contains one enabled credential and model daily budget configuration.
type dailyBudgetModelResponse struct {
	ModelID       string                        `json:"model_id"`
	ModelName     string                        `json:"model_name,omitempty"`
	Credential    string                        `json:"credential"`
	DailyLimitUSD string                        `json:"daily_limit_usd"`
	Price         dailyBudgetModelPriceResponse `json:"price"`
}

// GetDailyBudgetModels returns configured daily budgets for currently registered credential models.
func (h *Handler) GetDailyBudgetModels(c *gin.Context) {
	if h == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "handler not initialized"})
		return
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	cfg := h.cfg
	manager := h.authManager
	if cfg == nil || manager == nil {
		c.JSON(http.StatusOK, gin.H{"models": []dailyBudgetModelResponse{}})
		return
	}

	models := make([]dailyBudgetModelResponse, 0)
	for _, auth := range manager.List() {
		if auth == nil || auth.Disabled || auth.Status == coreauth.StatusDisabled || !hasDailyBudgetCredential(cfg.DailyBudget, auth.ID) {
			continue
		}
		credential := strings.TrimSpace(auth.EnsureIndex())
		if credential == "" {
			continue
		}
		for _, model := range registry.GetGlobalRegistry().GetModelsForClient(auth.ID) {
			if model == nil || strings.TrimSpace(model.ID) == "" {
				continue
			}
			price, source := dailyBudgetPriceForModel(cfg.DailyBudget.Prices, model.ID)
			if price == nil {
				continue
			}
			models = append(models, dailyBudgetModelResponse{
				ModelID:       model.ID,
				ModelName:     dailyBudgetModelName(model),
				Credential:    credential,
				DailyLimitUSD: dailyBudgetDecimalString(cfg.DailyBudget.Credentials[auth.ID].DailyLimitUSD),
				Price: dailyBudgetModelPriceResponse{
					Input:       dailyBudgetDecimalString(price.Input),
					CachedInput: dailyBudgetDecimalString(price.CachedInput),
					Output:      dailyBudgetDecimalString(price.Output),
					Reasoning:   dailyBudgetDecimalString(price.Reasoning),
					Source:      source,
				},
			})
		}
	}

	sort.Slice(models, func(i, j int) bool {
		if models[i].ModelID == models[j].ModelID {
			return models[i].Credential < models[j].Credential
		}
		return models[i].ModelID < models[j].ModelID
	})
	c.JSON(http.StatusOK, gin.H{"models": models})
}

// hasDailyBudgetCredential reports whether a credential has daily budget configuration.
func hasDailyBudgetCredential(budget config.DailyBudgetConfig, authID string) bool {
	_, ok := budget.Credentials[authID]
	return ok
}

// dailyBudgetPriceForModel selects a model override before the configured default price.
func dailyBudgetPriceForModel(prices config.DailyBudgetPricesConfig, modelID string) (*config.DailyBudgetPriceConfig, string) {
	if price, ok := prices.Models[modelID]; ok {
		return &price, "model"
	}
	if prices.Default != nil {
		return prices.Default, "default"
	}
	return nil, ""
}

// dailyBudgetDecimalString converts an optional decimal setting to its display value.
func dailyBudgetDecimalString(value *config.DecimalConfigValue) string {
	if value == nil {
		return ""
	}
	return string(*value)
}

// dailyBudgetModelName selects the configured display name when available.
func dailyBudgetModelName(model *registry.ModelInfo) string {
	if model == nil {
		return ""
	}
	if displayName := strings.TrimSpace(model.DisplayName); displayName != "" {
		return displayName
	}
	return strings.TrimSpace(model.Name)
}
