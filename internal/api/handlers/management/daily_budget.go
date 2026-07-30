package management

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"sort"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

// dailyBudgetPriceResponse contains editable token price values.
type dailyBudgetPriceResponse struct {
	Input       string `json:"input"`
	CachedInput string `json:"cached_input"`
	Output      string `json:"output"`
	Reasoning   string `json:"reasoning"`
}

// dailyBudgetCredentialResponse contains a safe credential reference and its budget settings.
type dailyBudgetCredentialResponse struct {
	AuthIndex     string `json:"auth_index"`
	Active        bool   `json:"active"`
	Enabled       bool   `json:"enabled"`
	DailyLimitUSD string `json:"daily_limit_usd"`
}

// dailyBudgetModelPriceOverrideResponse contains a model-specific price override.
type dailyBudgetModelPriceOverrideResponse struct {
	ModelID string `json:"model_id"`
	dailyBudgetPriceResponse
}

// dailyBudgetAvailableModelResponse contains a model that can be selected for an override.
type dailyBudgetAvailableModelResponse struct {
	ModelID   string `json:"model_id"`
	ModelName string `json:"model_name,omitempty"`
}

// dailyBudgetResponse contains the safe editable daily budget projection.
type dailyBudgetResponse struct {
	Revision        string                                  `json:"revision"`
	RestartRequired bool                                    `json:"restart_required"`
	Credentials     []dailyBudgetCredentialResponse         `json:"credentials"`
	Default         dailyBudgetPriceResponse                `json:"default"`
	Models          []dailyBudgetModelPriceOverrideResponse `json:"models"`
	AvailableModels []dailyBudgetAvailableModelResponse     `json:"available_models"`
}

// dailyBudgetCredentialRequest contains one credential's requested budget state.
type dailyBudgetCredentialRequest struct {
	AuthIndex     string `json:"auth_index"`
	Enabled       bool   `json:"enabled"`
	DailyLimitUSD string `json:"daily_limit_usd"`
}

// dailyBudgetModelPriceOverrideRequest contains one requested model price override.
type dailyBudgetModelPriceOverrideRequest struct {
	ModelID string `json:"model_id"`
	dailyBudgetPriceResponse
}

// dailyBudgetPutRequest contains a complete editable daily budget update.
type dailyBudgetPutRequest struct {
	Revision    string                                 `json:"revision"`
	Credentials []dailyBudgetCredentialRequest         `json:"credentials"`
	Default     dailyBudgetPriceResponse               `json:"default"`
	Models      []dailyBudgetModelPriceOverrideRequest `json:"models"`
}

// GetDailyBudget returns the editable, non-sensitive daily budget configuration.
func (h *Handler) GetDailyBudget(c *gin.Context) {
	if h == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "handler not initialized"})
		return
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cfg == nil {
		c.JSON(http.StatusOK, emptyDailyBudgetResponse())
		return
	}
	c.JSON(http.StatusOK, newDailyBudgetResponse(h.cfg, h.authManager, false))
}

// PutDailyBudget validates, persists, and asynchronously applies a daily budget configuration.
func (h *Handler) PutDailyBudget(c *gin.Context) {
	if h == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "handler not initialized"})
		return
	}

	request, errDecode := decodeDailyBudgetPutRequest(c)
	if errDecode != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": errDecode.Error()})
		return
	}
	if errValidate := validateDailyBudgetPutRequest(request); errValidate != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": errValidate.Error()})
		return
	}

	h.mu.Lock()
	if h.cfg == nil || h.authManager == nil {
		h.mu.Unlock()
		c.JSON(http.StatusConflict, gin.H{"error": "daily budget configuration is unavailable"})
		return
	}
	current := newDailyBudgetResponse(h.cfg, h.authManager, false)
	if request.Revision != current.Revision {
		h.mu.Unlock()
		c.JSON(http.StatusConflict, gin.H{"error": "daily budget configuration has changed", "revision": current.Revision})
		return
	}

	auths, errAuths := dailyBudgetAuthsByIndex(h.authManager)
	if errAuths != nil {
		h.mu.Unlock()
		c.JSON(http.StatusConflict, gin.H{"error": errAuths.Error()})
		return
	}
	for _, credential := range request.Credentials {
		if _, ok := auths[credential.AuthIndex]; !ok {
			h.mu.Unlock()
			c.JSON(http.StatusNotFound, gin.H{"error": fmt.Sprintf("credential %q was not found", credential.AuthIndex)})
			return
		}
	}

	candidate := h.cfg.CloneForRuntime()
	candidate.DailyBudget.Credentials = updatedDailyBudgetCredentials(candidate.DailyBudget.Credentials, auths, request.Credentials)
	candidate.DailyBudget.Prices = dailyBudgetPricesFromRequest(request)
	createdLedger := len(candidate.DailyBudget.Credentials) > 0 && strings.TrimSpace(candidate.DailyBudget.LedgerFile) == ""
	if createdLedger {
		candidate.DailyBudget.LedgerFile = defaultDailyBudgetLedgerFile(h.configFilePath)
	}
	if errValidate := candidate.ValidateDailyBudget(); errValidate != nil {
		h.mu.Unlock()
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": errValidate.Error()})
		return
	}
	if errSave := config.SaveConfigPreserveComments(h.configFilePath, candidate); errSave != nil {
		h.mu.Unlock()
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("failed to save config: %v", errSave)})
		return
	}

	h.cfg = candidate
	snapshot := h.reloadSnapshotConfigLocked()
	response := newDailyBudgetResponse(candidate, h.authManager, createdLedger)
	h.mu.Unlock()

	h.reloadConfigAfterManagementSaveAsync(c.Request.Context(), snapshot)
	c.JSON(http.StatusOK, response)
}

// decodeDailyBudgetPutRequest decodes exactly one strict JSON request object.
func decodeDailyBudgetPutRequest(c *gin.Context) (dailyBudgetPutRequest, error) {
	var request dailyBudgetPutRequest
	decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if errDecode := decoder.Decode(&request); errDecode != nil {
		return dailyBudgetPutRequest{}, fmt.Errorf("invalid request: %w", errDecode)
	}
	if errTrailing := decoder.Decode(&struct{}{}); errTrailing != io.EOF {
		return dailyBudgetPutRequest{}, fmt.Errorf("invalid request: multiple JSON values")
	}
	return request, nil
}

// validateDailyBudgetPutRequest validates resource-specific identifiers before configuration validation.
func validateDailyBudgetPutRequest(request dailyBudgetPutRequest) error {
	if strings.TrimSpace(request.Revision) == "" {
		return fmt.Errorf("revision is required")
	}
	credentialIndexes := make(map[string]struct{}, len(request.Credentials))
	for _, credential := range request.Credentials {
		if strings.TrimSpace(credential.AuthIndex) == "" {
			return fmt.Errorf("credential auth_index is required")
		}
		if _, exists := credentialIndexes[credential.AuthIndex]; exists {
			return fmt.Errorf("credential auth_index %q is duplicated", credential.AuthIndex)
		}
		credentialIndexes[credential.AuthIndex] = struct{}{}
	}
	modelIDs := make(map[string]struct{}, len(request.Models))
	for _, model := range request.Models {
		if strings.TrimSpace(model.ModelID) == "" || strings.TrimSpace(model.ModelID) != model.ModelID {
			return fmt.Errorf("model_id is required and cannot have surrounding whitespace")
		}
		if _, exists := modelIDs[model.ModelID]; exists {
			return fmt.Errorf("model_id %q is duplicated", model.ModelID)
		}
		modelIDs[model.ModelID] = struct{}{}
	}
	return nil
}

// dailyBudgetAuthsByIndex builds the safe credential reference lookup used by the management resource.
func dailyBudgetAuthsByIndex(manager *coreauth.Manager) (map[string]*coreauth.Auth, error) {
	auths := make(map[string]*coreauth.Auth)
	for _, auth := range manager.List() {
		if auth == nil || strings.TrimSpace(auth.ID) == "" {
			continue
		}
		index := lockedAuthIndex(auth)
		if index == "" {
			continue
		}
		if _, exists := auths[index]; exists {
			return nil, fmt.Errorf("credential reference %q is duplicated", index)
		}
		auths[index] = auth
	}
	return auths, nil
}

// updatedDailyBudgetCredentials applies visible credential changes while retaining orphaned settings.
func updatedDailyBudgetCredentials(current map[string]config.DailyBudgetCredentialConfig, auths map[string]*coreauth.Auth, requests []dailyBudgetCredentialRequest) map[string]config.DailyBudgetCredentialConfig {
	credentials := make(map[string]config.DailyBudgetCredentialConfig, len(current)+len(requests))
	managedAuthIDs := make(map[string]struct{}, len(auths))
	for _, auth := range auths {
		managedAuthIDs[auth.ID] = struct{}{}
	}
	for authID, credential := range current {
		if _, managed := managedAuthIDs[authID]; !managed {
			credentials[authID] = credential
		}
	}
	for _, request := range requests {
		auth := auths[request.AuthIndex]
		if !request.Enabled {
			continue
		}
		credentials[auth.ID] = config.DailyBudgetCredentialConfig{DailyLimitUSD: dailyBudgetDecimalValue(request.DailyLimitUSD)}
	}
	return credentials
}

// dailyBudgetPricesFromRequest converts safe JSON fields into the internal configuration shape.
func dailyBudgetPricesFromRequest(request dailyBudgetPutRequest) config.DailyBudgetPricesConfig {
	prices := config.DailyBudgetPricesConfig{
		Default: dailyBudgetPriceFromResponse(request.Default),
		Models:  make(map[string]config.DailyBudgetPriceConfig, len(request.Models)),
	}
	for _, model := range request.Models {
		prices.Models[model.ModelID] = *dailyBudgetPriceFromResponse(model.dailyBudgetPriceResponse)
	}
	return prices
}

// dailyBudgetPriceFromResponse converts decimal strings to their configuration values.
func dailyBudgetPriceFromResponse(price dailyBudgetPriceResponse) *config.DailyBudgetPriceConfig {
	return &config.DailyBudgetPriceConfig{
		Input:       dailyBudgetDecimalValue(price.Input),
		CachedInput: dailyBudgetDecimalValue(price.CachedInput),
		Output:      dailyBudgetDecimalValue(price.Output),
		Reasoning:   dailyBudgetDecimalValue(price.Reasoning),
	}
}

// dailyBudgetDecimalValue converts an optional decimal string into a configuration pointer.
func dailyBudgetDecimalValue(value string) *config.DecimalConfigValue {
	if value == "" {
		return nil
	}
	decimal := config.DecimalConfigValue(value)
	return &decimal
}

// defaultDailyBudgetLedgerFile selects the private ledger file stored beside the server configuration.
func defaultDailyBudgetLedgerFile(configFilePath string) string {
	if strings.TrimSpace(configFilePath) == "" {
		return "daily-budget.json"
	}
	return filepath.Join(filepath.Dir(configFilePath), "daily-budget.json")
}

// emptyDailyBudgetResponse creates an empty resource response with a stable revision.
func emptyDailyBudgetResponse() dailyBudgetResponse {
	response := dailyBudgetResponse{
		Credentials:     []dailyBudgetCredentialResponse{},
		Models:          []dailyBudgetModelPriceOverrideResponse{},
		AvailableModels: []dailyBudgetAvailableModelResponse{},
	}
	response.Revision = dailyBudgetRevision(response)
	return response
}

// newDailyBudgetResponse builds the safe editable resource representation from runtime state.
func newDailyBudgetResponse(cfg *config.Config, manager *coreauth.Manager, restartRequired bool) dailyBudgetResponse {
	response := dailyBudgetResponse{
		RestartRequired: restartRequired,
		Credentials:     []dailyBudgetCredentialResponse{},
		Models:          []dailyBudgetModelPriceOverrideResponse{},
		AvailableModels: []dailyBudgetAvailableModelResponse{},
	}
	if cfg == nil {
		response.Revision = dailyBudgetRevision(response)
		return response
	}
	if cfg.DailyBudget.Prices.Default != nil {
		response.Default = dailyBudgetPriceResponseFromConfig(*cfg.DailyBudget.Prices.Default)
	}
	for modelID, price := range cfg.DailyBudget.Prices.Models {
		response.Models = append(response.Models, dailyBudgetModelPriceOverrideResponse{
			ModelID:                  modelID,
			dailyBudgetPriceResponse: dailyBudgetPriceResponseFromConfig(price),
		})
	}
	sort.Slice(response.Models, func(i, j int) bool { return response.Models[i].ModelID < response.Models[j].ModelID })
	if manager != nil {
		availableModels := make(map[string]dailyBudgetAvailableModelResponse)
		for _, auth := range manager.List() {
			if auth == nil || strings.TrimSpace(auth.ID) == "" {
				continue
			}
			index := lockedAuthIndex(auth)
			if index == "" {
				continue
			}
			credential, configured := cfg.DailyBudget.Credentials[auth.ID]
			response.Credentials = append(response.Credentials, dailyBudgetCredentialResponse{
				AuthIndex:     index,
				Active:        !auth.Disabled && auth.Status != coreauth.StatusDisabled,
				Enabled:       configured,
				DailyLimitUSD: dailyBudgetDecimalString(credential.DailyLimitUSD),
			})
			for _, model := range registry.GetGlobalRegistry().GetModelsForClient(auth.ID) {
				if model == nil || strings.TrimSpace(model.ID) == "" {
					continue
				}
				if _, exists := availableModels[model.ID]; !exists {
					availableModels[model.ID] = dailyBudgetAvailableModelResponse{ModelID: model.ID, ModelName: dailyBudgetModelName(model)}
				}
			}
		}
		for _, model := range availableModels {
			response.AvailableModels = append(response.AvailableModels, model)
		}
	}
	sort.Slice(response.Credentials, func(i, j int) bool { return response.Credentials[i].AuthIndex < response.Credentials[j].AuthIndex })
	sort.Slice(response.AvailableModels, func(i, j int) bool { return response.AvailableModels[i].ModelID < response.AvailableModels[j].ModelID })
	response.Revision = dailyBudgetRevision(response)
	return response
}

// dailyBudgetPriceResponseFromConfig converts internal decimal pointers for safe JSON output.
func dailyBudgetPriceResponseFromConfig(price config.DailyBudgetPriceConfig) dailyBudgetPriceResponse {
	return dailyBudgetPriceResponse{
		Input:       dailyBudgetDecimalString(price.Input),
		CachedInput: dailyBudgetDecimalString(price.CachedInput),
		Output:      dailyBudgetDecimalString(price.Output),
		Reasoning:   dailyBudgetDecimalString(price.Reasoning),
	}
}

// dailyBudgetRevision hashes the visible resource representation for optimistic concurrency control.
func dailyBudgetRevision(response dailyBudgetResponse) string {
	response.Revision = ""
	response.RestartRequired = false
	encoded, errMarshal := json.Marshal(response)
	if errMarshal != nil {
		return ""
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}
