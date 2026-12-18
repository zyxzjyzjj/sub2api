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
	policy   *service.AccountQualityPolicy
	saves    int
	restores int
}

func (r *qualityRouteRepo) Policy(_ context.Context, id int64) (*service.AccountQualityPolicy, error) {
	if r.policy != nil {
		return r.policy, nil
	}
	return &service.AccountQualityPolicy{AccountID: id, Phase: "normal"}, nil
}

func (r *qualityRouteRepo) SavePolicy(_ context.Context, p service.AccountQualityPolicy) (*service.AccountQualityPolicy, error) {
	r.saves++
	return &p, nil
}

func (r *qualityRouteRepo) Review(context.Context, int64, int64, bool, string) error { return nil }

func (r *qualityRouteRepo) RestoreQuarantine(context.Context, int64, int64) error {
	r.restores++
	return nil
}

func (*qualityRouteRepo) Plans(context.Context, int64) ([]service.AccountQualityPlan, error) {
	return []service.AccountQualityPlan{}, nil
}

type qualityGroupRouteAdmin struct{ scopedRouteAccounts }

func (*qualityGroupRouteAdmin) ValidateAccountGroupBindings(context.Context, []int64) error {
	return nil
}

func TestQualityQuarantineRoutesRequireAllGroupPermissions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name        string
		permissions []string
		groups      []int64
		original    int64
		status      int
	}{
		{"quality read only", []string{"accounts.quality.read"}, []int64{1, 2, 3}, 2, 403},
		{"quality manage without groups", []string{"accounts.quality.manage"}, []int64{1, 2, 3}, 2, 403},
		{"target outside scope", []string{"accounts.quality.manage", "accounts.groups"}, []int64{1, 2}, 2, 403},
		{"original outside scope", []string{"accounts.quality.manage", "accounts.groups"}, []int64{1, 2, 3}, 4, 403},
		{"all groups allowed", []string{"accounts.quality.manage", "accounts.groups"}, []int64{1, 2, 3}, 2, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			keys := &scopedRouteKeys{}
			settings := service.NewSettingService(nil, nil)
			settings.SetScopedAdminKeyRepository(keys)
			key, _, err := settings.CreateScopedAdminKey(context.Background(), service.ScopedAdminKeyInput{Name: tc.name, Enabled: true, Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: tc.permissions, GroupIDs: tc.groups, AccountTypes: []string{"oauth"}}}}}, 9)
			require.NoError(t, err)
			users := service.NewUserService(&scopedRouteUsers{}, nil, nil, nil)
			auth := middleware.NewAdminAuthMiddleware(nil, users, settings, nil)
			admin := &qualityGroupRouteAdmin{scopedRouteAccounts{t: t}}
			h := adminhandler.NewAccountHandler(admin, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			normal, quarantine := int64(1), int64(3)
			repo := &qualityRouteRepo{policy: &service.AccountQualityPolicy{AccountID: 1, Enabled: true, NormalGroupID: &normal, QuarantineGroupID: &quarantine, Phase: "quarantined", OriginalGroups: []service.QualityOriginalGroup{{GroupID: tc.original}}}}
			quality := service.NewAccountQualityService(repo, &qualityRouteAccounts{}, nil, nil)
			defer quality.Stop()
			h.SetAccountQualityService(quality)
			r := gin.New()
			RegisterAdminRoutes(r.Group("/api/v1"), &handler.Handlers{Admin: &handler.AdminHandlers{Account: h, Setting: adminhandler.NewSettingHandler(settings, nil, nil, nil, nil, nil, nil)}}, auth, middleware.AuditLogMiddleware(func(c *gin.Context) { c.Next() }), middleware.StepUpAuthMiddleware(func(c *gin.Context) { c.Next() }), nil, nil)
			for _, request := range []struct{ method, path, body string }{
				{"PUT", "/accounts/1/quality/quarantine", `{"enabled":true,"normal_group_id":1,"quarantine_group_id":3,"revision":0,"phase":"stopped","failure_streak":5}`},
				{"POST", "/accounts/1/quality/runs/12/review", `{"passed":false,"reason":"fixture verdict"}`},
				{"POST", "/accounts/1/quality/quarantine/restore", `{"revision":0}`},
			} {
				req := httptest.NewRequest(request.method, "/api/v1/admin"+request.path, strings.NewReader(request.body))
				req.Header.Set("x-api-key", key)
				req.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				r.ServeHTTP(w, req)
				require.Equal(t, tc.status, w.Code, w.Body.String())
			}
			want := 0
			if tc.status == 200 {
				want = 1
			}
			require.Equal(t, want, repo.saves)
			require.Equal(t, want, repo.restores)
		})
	}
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
	}{{"GET", "/accounts/1/quality", 200}, {"GET", "/accounts/2/quality", 404}, {"GET", "/accounts/3/quality", 404}, {"GET", "/accounts/1/quality/runs/999", 404}, {"GET", "/accounts/quality/overview", 403}, {"GET", "/accounts/quality/metadata", 403}, {"POST", "/accounts/1/quality/run", 403}, {"POST", "/accounts/1/quality/resume", 403}, {"PUT", "/accounts/1/quality/plans/9", 403}} {
		req := httptest.NewRequest(tc.method, "/api/v1/admin"+tc.path, strings.NewReader(`{}`))
		req.Header.Set("x-api-key", key)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, tc.status, w.Code, tc.path+": "+w.Body.String())
		require.NotContains(t, w.Body.String(), "绝不返回")
	}
}
