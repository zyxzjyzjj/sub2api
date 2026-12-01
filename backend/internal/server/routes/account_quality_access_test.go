//go:build unit

package routes

import (
	"context"
	"database/sql"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type qualityRouteRepo struct {
	service.AccountQualityRepository
}

func (*qualityRouteRepo) Plans(context.Context, int64) ([]service.AccountQualityPlan, error) {
	return []service.AccountQualityPlan{}, nil
}
func (*qualityRouteRepo) History(context.Context, int64, string) ([]service.AccountQualityRun, error) {
	return []service.AccountQualityRun{}, nil
}
func (*qualityRouteRepo) Detail(context.Context, int64, int64) (*service.AccountQualityRun, error) {
	return nil, sql.ErrNoRows
}

type qualityRouteAccounts struct{ service.AccountRepository }

func (*qualityRouteAccounts) GetByID(_ context.Context, id int64) (*service.Account, error) {
	return &service.Account{ID: id, Platform: "openai", Type: "oauth"}, nil
}

func TestQualityRoutesEnforceReadWriteAndAccountScope(t *testing.T) {
	gin.SetMode(gin.TestMode)
	keys := &scopedRouteKeys{}
	settings := service.NewSettingService(nil, nil)
	settings.SetScopedAdminKeyRepository(keys)
	key, _, err := settings.CreateScopedAdminKey(context.Background(), service.ScopedAdminKeyInput{Name: "quality-read", Enabled: true, Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{"accounts.quality.read"}, GroupIDs: []int64{1}, AccountTypes: []string{"oauth"}}}}}, 9)
	require.NoError(t, err)
	users := service.NewUserService(&scopedRouteUsers{}, nil, nil, nil)
	auth := middleware.NewAdminAuthMiddleware(nil, users, settings, nil)
	h := adminhandler.NewAccountHandler(&scopedRouteAccounts{t: t}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	quality := service.NewAccountQualityService(&qualityRouteRepo{}, &qualityRouteAccounts{}, nil, nil)
	defer quality.Stop()
	h.SetAccountQualityService(quality)
	r := gin.New()
	RegisterAdminRoutes(r.Group("/api/v1"), &handler.Handlers{Admin: &handler.AdminHandlers{Account: h, Setting: adminhandler.NewSettingHandler(settings, nil, nil, nil, nil, nil, nil)}}, auth, middleware.AuditLogMiddleware(func(c *gin.Context) { c.Next() }), middleware.StepUpAuthMiddleware(func(c *gin.Context) { c.Next() }), nil, nil)
	for _, tc := range []struct {
		method, path string
		status       int
	}{{"GET", "/accounts/1/quality", 200}, {"GET", "/accounts/2/quality", 404}, {"GET", "/accounts/3/quality", 404}, {"GET", "/accounts/1/quality/runs/999", 404}, {"GET", "/accounts/quality/metadata", 403}, {"POST", "/accounts/1/quality/run", 403}, {"POST", "/accounts/1/quality/resume", 403}, {"PUT", "/accounts/1/quality/plans/9", 403}} {
		req := httptest.NewRequest(tc.method, "/api/v1/admin"+tc.path, strings.NewReader(`{}`))
		req.Header.Set("x-api-key", key)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, tc.status, w.Code, tc.path+": "+w.Body.String())
		require.NotContains(t, w.Body.String(), "绝不返回")
	}
}
