package admin

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/accountquality"
	"github.com/Wei-Shaw/sub2api/internal/pkg/accountquality/fingerprint"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *AccountHandler) SetAccountQualityService(s *service.AccountQualityService) {
	h.qualityService = s
}

func (h *AccountHandler) qualityAccount(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid account ID")
		return 0, false
	}
	account, err := h.adminService.GetAccount(c.Request.Context(), id)
	if err != nil || account == nil {
		response.NotFound(c, "Account not found")
		return 0, false
	}
	if principal := adminaccess.RestrictedFromContext(c.Request.Context()); principal != nil {
		permission := "accounts.quality.manage"
		if c.Request.Method == http.MethodGet {
			permission = "accounts.quality.read"
		}
		if !principal.Policy.AllowsAccount(permission, adminaccess.Account{ID: id, GroupIDs: account.GroupIDs, Type: account.Type, Platform: account.Platform}) {
			response.NotFound(c, "Account not found")
			return 0, false
		}
	}
	if h.qualityService == nil {
		response.InternalError(c, "Account quality evaluation is unavailable")
		return 0, false
	}
	return id, true
}

func (h *AccountHandler) scopedAdminQuality(c *gin.Context) {
	principal := adminaccess.RestrictedFromContext(c.Request.Context())
	if principal == nil || !adminaccess.RouteAllowed(principal.Policy, c.Request.Method, c.FullPath()) {
		response.Error(c, http.StatusForbidden, "Quality test permission is required")
		return
	}
	base := "/api/v1/admin/accounts"
	switch c.Request.Method + " " + c.FullPath() {
	case "GET " + base + "/quality/metadata":
		h.QualityMetadata(c)
	case "GET " + base + "/:id/quality":
		h.QualityState(c)
	case "GET " + base + "/:id/quality/runs/:runID":
		h.QualityDetail(c)
	case "POST " + base + "/:id/quality/run":
		h.QualityRun(c)
	case "POST " + base + "/:id/quality/cancel":
		h.QualityCancel(c)
	case "POST " + base + "/:id/quality/resume":
		h.QualityResume(c)
	case "DELETE " + base + "/:id/quality/history":
		h.QualityClear(c)
	case "POST " + base + "/:id/quality/runs/:runID/review":
		h.QualityReview(c)
	case "POST " + base + "/:id/quality/plans", "PUT " + base + "/:id/quality/plans/:planID":
		h.QualitySavePlan(c)
	case "DELETE " + base + "/:id/quality/plans/:planID":
		h.QualityDeletePlan(c)
	case "PUT " + base + "/:id/quality/quarantine":
		h.QualitySavePolicy(c)
	case "POST " + base + "/:id/quality/quarantine/restore":
		h.QualityRestoreQuarantine(c)
	default:
		response.Error(c, http.StatusForbidden, "Quality test route is not permitted")
	}
}

func (h *AccountHandler) qualityGroupPermission(c *gin.Context, id int64, ids []*int64) bool {
	account, err := h.adminService.GetAccount(c.Request.Context(), id)
	if err != nil {
		response.NotFound(c, "Account not found")
		return false
	}
	groups := append([]int64{}, account.GroupIDs...)
	for _, value := range ids {
		if value != nil {
			groups = append(groups, *value)
		}
	}
	if principal := adminaccess.RestrictedFromContext(c.Request.Context()); principal != nil {
		scope := adminaccess.Account{ID: id, GroupIDs: account.GroupIDs, Type: account.Type, Platform: account.Platform}
		if !principal.Policy.AllowsAccount("accounts.groups", scope) {
			response.Error(c, http.StatusForbidden, "Account group management permission is required")
			return false
		}
		for _, groupID := range groups {
			if !principal.Policy.AllowsGroup("accounts.groups", scope, groupID) {
				response.Error(c, http.StatusForbidden, "Normal, quarantine and original groups must all be within the permitted group scope")
				return false
			}
		}
	}
	if err = h.adminService.ValidateAccountGroupBindings(c.Request.Context(), groups); err != nil {
		response.BadRequest(c, err.Error())
		return false
	}
	return true
}

func (h *AccountHandler) QualitySavePolicy(c *gin.Context) {
	id, ok := h.qualityAccount(c)
	if !ok {
		return
	}
	var body struct {
		Enabled           bool   `json:"enabled"`
		NormalGroupID     *int64 `json:"normal_group_id"`
		QuarantineGroupID *int64 `json:"quarantine_group_id"`
		Revision          int64  `json:"revision"`
	}
	if c.ShouldBindJSON(&body) != nil {
		response.BadRequest(c, "Invalid account quarantine settings")
		return
	}
	groups := []*int64{body.NormalGroupID, body.QuarantineGroupID}
	if adminaccess.RestrictedFromContext(c.Request.Context()) != nil {
		policy, err := h.qualityService.Policy(c.Request.Context(), id)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		for i := range policy.OriginalGroups {
			groups = append(groups, &policy.OriginalGroups[i].GroupID)
		}
	}
	if !h.qualityGroupPermission(c, id, groups) {
		return
	}
	p, err := h.qualityService.SavePolicy(c.Request.Context(), service.AccountQualityPolicy{AccountID: id, Enabled: body.Enabled, NormalGroupID: body.NormalGroupID, QuarantineGroupID: body.QuarantineGroupID, Revision: body.Revision})
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.Success(c, p)
}

func (h *AccountHandler) QualityRestoreQuarantine(c *gin.Context) {
	id, ok := h.qualityAccount(c)
	if !ok {
		return
	}
	value, err := h.qualityService.Snapshot(c.Request.Context(), id, "")
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	p, ok := value["quarantine_policy"].(*service.AccountQualityPolicy)
	if !ok {
		response.InternalError(c, "Quarantine settings unavailable")
		return
	}
	groups := []*int64{p.NormalGroupID, p.QuarantineGroupID}
	for i := range p.OriginalGroups {
		groups = append(groups, &p.OriginalGroups[i].GroupID)
	}
	if !h.qualityGroupPermission(c, id, groups) {
		return
	}
	var body struct {
		Revision int64 `json:"revision"`
	}
	if c.ShouldBindJSON(&body) != nil {
		response.BadRequest(c, "Invalid quarantine restore request")
		return
	}
	if err = h.qualityService.RestoreQuarantine(c.Request.Context(), id, body.Revision); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.Success(c, gin.H{"restored": true})
}

func (h *AccountHandler) QualityMetadata(c *gin.Context) {
	response.Success(c, gin.H{"candy_prompt": accountquality.CandyPrompt, "variants": accountquality.Variants, "detector_revision": fingerprint.Revision, "fingerprint_license": fingerprint.License, "tests": []string{"candy", "fingerprint", "pelican", "siwc"}})
}
func (h *AccountHandler) QualityState(c *gin.Context) {
	id, ok := h.qualityAccount(c)
	if !ok {
		return
	}
	value, err := h.qualityService.Snapshot(c.Request.Context(), id, c.Query("test"))
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, value)
}
func (h *AccountHandler) QualityRun(c *gin.Context) {
	id, ok := h.qualityAccount(c)
	if !ok {
		return
	}
	var spec accountquality.Request
	if err := c.ShouldBindJSON(&spec); err != nil {
		response.BadRequest(c, "Invalid evaluation request")
		return
	}
	if adminaccess.RestrictedFromContext(c.Request.Context()) != nil {
		policy, err := h.qualityService.Policy(c.Request.Context(), id)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		if policy.Phase == "stopped" {
			groups := []*int64{policy.NormalGroupID, policy.QuarantineGroupID}
			for i := range policy.OriginalGroups {
				groups = append(groups, &policy.OriginalGroups[i].GroupID)
			}
			if !h.qualityGroupPermission(c, id, groups) {
				return
			}
		}
	}
	value, err := h.qualityService.Run(c.Request.Context(), id, spec)
	if errors.Is(err, sql.ErrNoRows) {
		response.Error(c, http.StatusConflict, "This account already has a queued or running evaluation")
		return
	}
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.Success(c, value)
}
func (h *AccountHandler) QualityDetail(c *gin.Context) {
	id, ok := h.qualityAccount(c)
	if !ok {
		return
	}
	runID, err := strconv.ParseInt(c.Param("runID"), 10, 64)
	if err != nil || runID <= 0 {
		response.BadRequest(c, "Invalid run ID")
		return
	}
	value, err := h.qualityService.Detail(c.Request.Context(), id, runID)
	if err != nil {
		response.NotFound(c, "Evaluation result not found")
		return
	}
	response.Success(c, value)
}
func (h *AccountHandler) QualityCancel(c *gin.Context) {
	id, ok := h.qualityAccount(c)
	if !ok {
		return
	}
	if err := h.qualityService.Cancel(c.Request.Context(), id); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"cancelled": true})
}
func (h *AccountHandler) QualityResume(c *gin.Context) {
	id, ok := h.qualityAccount(c)
	if !ok {
		return
	}
	if err := h.qualityService.Resume(c.Request.Context(), id); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"restored": true})
}
func (h *AccountHandler) QualityClear(c *gin.Context) {
	id, ok := h.qualityAccount(c)
	if !ok {
		return
	}
	if err := h.qualityService.ClearHistory(c.Request.Context(), id, c.Query("test")); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"cleared": true})
}
func (h *AccountHandler) QualitySavePlan(c *gin.Context) {
	id, ok := h.qualityAccount(c)
	if !ok {
		return
	}
	var plan service.AccountQualityPlan
	if err := c.ShouldBindJSON(&plan); err != nil {
		response.BadRequest(c, "Invalid schedule request")
		return
	}
	plan.AccountID = id
	plan.ID = 0
	if value := c.Param("planID"); value != "" {
		parsed, err := strconv.ParseInt(value, 10, 64)
		if err != nil || parsed <= 0 {
			response.BadRequest(c, "Invalid schedule ID")
			return
		}
		plan.ID = parsed
	}
	result, err := h.qualityService.SavePlan(c.Request.Context(), plan)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.Success(c, result)
}
func (h *AccountHandler) QualityDeletePlan(c *gin.Context) {
	id, ok := h.qualityAccount(c)
	if !ok {
		return
	}
	planID, err := strconv.ParseInt(c.Param("planID"), 10, 64)
	if err != nil || planID <= 0 {
		response.BadRequest(c, "Invalid schedule ID")
		return
	}
	if err = h.qualityService.DeletePlan(c.Request.Context(), id, planID); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"deleted": true})
}
func (h *AccountHandler) QualityReview(c *gin.Context) {
	id, ok := h.qualityAccount(c)
	if !ok {
		return
	}
	runID, err := strconv.ParseInt(c.Param("runID"), 10, 64)
	if err != nil || runID <= 0 {
		response.BadRequest(c, "Invalid run ID")
		return
	}
	var body struct {
		Passed *bool  `json:"passed"`
		Reason string `json:"reason"`
	}
	if c.ShouldBindJSON(&body) != nil || body.Passed == nil {
		response.BadRequest(c, "Provide an explicit review verdict")
		return
	}
	if !*body.Passed && adminaccess.RestrictedFromContext(c.Request.Context()) != nil {
		policy, policyErr := h.qualityService.Policy(c.Request.Context(), id)
		if policyErr != nil {
			response.ErrorFrom(c, policyErr)
			return
		}
		if policy.Enabled {
			groups := []*int64{policy.NormalGroupID, policy.QuarantineGroupID}
			for i := range policy.OriginalGroups {
				groups = append(groups, &policy.OriginalGroups[i].GroupID)
			}
			if !h.qualityGroupPermission(c, id, groups) {
				return
			}
		}
	}
	if err = h.qualityService.Review(c.Request.Context(), id, runID, *body.Passed, body.Reason); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.Success(c, gin.H{"reviewed": true})
}

// QualityOverview is for full administrators. Scoped keys must use the
// per-account endpoints, which check group, account type and platform.
func (h *AccountHandler) QualityOverview(c *gin.Context) {
	if adminaccess.RestrictedFromContext(c.Request.Context()) != nil {
		response.Error(c, http.StatusForbidden, "Full administrator access required")
		return
	}
	after, err := strconv.ParseInt(c.DefaultQuery("after", "0"), 10, 64)
	if err != nil || after < 0 {
		response.BadRequest(c, "Invalid account cursor")
		return
	}
	if h.qualityService == nil {
		response.InternalError(c, "Account quality evaluation is unavailable")
		return
	}
	rows, next, err := h.qualityService.Overview(c.Request.Context(), after)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	response.Success(c, gin.H{"items": rows, "next": next})
}
