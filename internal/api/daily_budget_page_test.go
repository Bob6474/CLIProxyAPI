package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
)

func TestDailyBudgetPageAvailability(t *testing.T) {
	gin.SetMode(gin.TestMode)
	server := &Server{cfg: nil}
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/daily-budget.html", nil)
	server.serveDailyBudgetPage(ctx)

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusNotFound)
	}
}

func TestDailyBudgetPageRendersWhenManagementIsAvailable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	server := &Server{cfg: &config.Config{}}
	server.managementRoutesEnabled = atomic.Bool{}
	server.managementRoutesEnabled.Store(true)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/daily-budget.html", nil)
	server.serveDailyBudgetPage(ctx)

	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "每日预算") {
		t.Fatalf("response = status %d body %s, want daily budget page", recorder.Code, recorder.Body.String())
	}
	for _, expected := range []string{"/v0/management/daily-budget", "method: 'PUT'", "保存配置", "模型价格覆盖", "restart_required"} {
		if !strings.Contains(recorder.Body.String(), expected) {
			t.Fatalf("page missing %q: %s", expected, recorder.Body.String())
		}
	}
}

func TestInjectDailyBudgetPageLink(t *testing.T) {
	panel := []byte(`<html><body><nav><a class="nav-item" href="#/quota"><span class="nav-label">额度</span></a></nav></body></html>`)
	injected := string(injectDailyBudgetPageLink(panel))

	for _, expected := range []string{
		`href='/daily-budget.html'`,
		`daily-budget-page-link`,
		`querySelectorAll('a[href]')`,
		`(^|[\/#])quota`,
		`nav,[role="navigation"],[class]`,
	} {
		if !strings.Contains(injected, expected) {
			t.Fatalf("injected panel missing %q: %s", expected, injected)
		}
	}
	if !strings.HasSuffix(injected, `</body></html>`) {
		t.Fatalf("injected panel has invalid tail: %s", injected)
	}
}

func TestInjectDailyBudgetPageLinkKeepsPanelWithoutBodyTag(t *testing.T) {
	panel := []byte(`<html><main>management panel</main></html>`)

	if injected := injectDailyBudgetPageLink(panel); string(injected) != string(panel) {
		t.Fatalf("panel without body tag was modified: %s", injected)
	}
}
