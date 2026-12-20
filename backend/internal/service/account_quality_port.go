package service

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/accountquality"
)

const AccountQualityPauseKey = "quality_pause"
const AccountQualityLastResultKey = "quality_last_result"
const AccountQualityQuarantineKey = "quality_quarantine"
const QualityQuarantineIntervalMinutes = 10
const QualityQuarantineThreshold = 5

type QualityOriginalGroup struct {
	GroupID  int64 `json:"group_id"`
	Priority int   `json:"priority"`
}

// Configuration and streaks belong to one logical account, not to a test plan.
// Revision/cycle isolate results from old settings and previous quarantines.
type AccountQualityPolicy struct {
	AccountID         int64                   `json:"account_id"`
	Enabled           bool                    `json:"enabled"`
	NormalGroupID     *int64                  `json:"normal_group_id"`
	QuarantineGroupID *int64                  `json:"quarantine_group_id"`
	Revision          int64                   `json:"revision"`
	Cycle             int64                   `json:"cycle"`
	Phase             string                  `json:"phase"`
	SuccessStreak     int                     `json:"success_streak"`
	FailureStreak     int                     `json:"failure_streak"`
	NextRunAt         *time.Time              `json:"next_run_at"`
	Spec              *accountquality.Request `json:"-"`
	IdentityHash      string                  `json:"-"`
	OriginalGroups    []QualityOriginalGroup  `json:"-"`
	LastRunID         *int64                  `json:"last_run_id"`
	Message           string                  `json:"message"`
}

func QualityQuarantineTest(test string) bool { return test == "candy" || test == "fingerprint" }

type AccountQualityPlan struct {
	ID              int64                  `json:"id"`
	AccountID       int64                  `json:"account_id"`
	Spec            accountquality.Request `json:"spec"`
	Enabled         bool                   `json:"enabled"`
	IntervalMinutes int                    `json:"interval_minutes"`
	Revision        int64                  `json:"revision"`
	NextRunAt       time.Time              `json:"next_run_at"`
}

type AccountQualityOutcome struct {
	Status           string                  `json:"status"`
	Results          []accountquality.Result `json:"results"`
	ConfirmedFailure bool                    `json:"confirmed_failure"`
	Message          string                  `json:"message,omitempty"`
	Reviewed         bool                    `json:"reviewed,omitempty"`
	ReviewReason     string                  `json:"review_reason,omitempty"`
	Action           string                  `json:"action,omitempty"`
}

type AccountQualityRun struct {
	ID              int64                  `json:"id"`
	AccountID       int64                  `json:"account_id"`
	PlanID          *int64                 `json:"plan_id"`
	PlanRevision    int64                  `json:"plan_revision"`
	Spec            accountquality.Request `json:"spec"`
	State           string                 `json:"state"`
	Result          AccountQualityOutcome  `json:"result"`
	WorkerID        string                 `json:"-"`
	CancelRequested bool                   `json:"cancel_requested"`
	PausedAccount   bool                   `json:"paused_account"`
	CreatedAt       time.Time              `json:"created_at"`
	StartedAt       *time.Time             `json:"started_at"`
	FinishedAt      *time.Time             `json:"finished_at"`
	IdentityHash    string                 `json:"-"`
	PolicyRevision  int64                  `json:"-"`
	QuarantineCycle int64                  `json:"quarantine_cycle"`
}

// The repository commits evidence, account pausing and scheduler outbox events
// in the same transaction. Locks and leases coordinate all server replicas.
type AccountQualityRepository interface {
	Overview(context.Context, int64, int) ([]QualityOverviewRow, error)
	Policy(context.Context, int64) (*AccountQualityPolicy, error)
	SavePolicy(context.Context, AccountQualityPolicy) (*AccountQualityPolicy, error)
	RestoreQuarantine(context.Context, int64, int64) error
	Plans(context.Context, int64) ([]AccountQualityPlan, error)
	SavePlan(context.Context, AccountQualityPlan) (*AccountQualityPlan, error)
	DeletePlan(context.Context, int64, int64) error
	Enqueue(context.Context, int64, accountquality.Request) (*AccountQualityRun, error)
	History(context.Context, int64, string) ([]AccountQualityRun, error)
	Detail(context.Context, int64, int64) (*AccountQualityRun, error)
	Cancel(context.Context, int64) error
	ClearHistory(context.Context, int64, string) error
	ScheduleDue(context.Context) error
	Claim(context.Context, string, int) ([]AccountQualityRun, error)
	Cancelled(context.Context, string) ([]int64, error)
	Complete(context.Context, AccountQualityRun, AccountQualityOutcome, string) (bool, error)
	Resume(context.Context, int64) error
	Review(context.Context, int64, int64, bool, string) error
}

// QualityAccountIdentity excludes transient usage/quota observations. JWT token
// refresh preserves the principal identity; opaque credentials are compared
// conservatively so an unidentified replacement cannot inherit an old verdict.
func QualityAccountIdentity(account *Account, model string) string {
	if account == nil {
		return ""
	}
	identity := map[string]any{
		"platform": account.Platform, "type": account.Type, "parent": account.ParentAccountID,
		"proxy": account.ProxyID, "model": account.GetMappedModel(model),
		"action": account.Extra[AccountQualityPauseKey],
	}
	for _, key := range []string{"base_url", "api_key", "account_id", "chatgpt_account_id", "email", "auth_mode", "agent_private_key", "client_id", "api_protocol", "model_mapping", "header_overrides"} {
		identity[key] = account.Credentials[key]
	}
	identity["principal"] = qualityTokenPrincipal(qualityString(account.Credentials["access_token"]))
	if account.Proxy != nil {
		identity["proxy_identity"] = fmt.Sprintf("%x", sha256.Sum256([]byte(account.Proxy.URL())))
	}
	if siwc, ok := account.Credentials["siwc"].(map[string]any); ok {
		identity["siwc"] = map[string]any{"client_id": siwc["client_id"], "principal": qualityTokenPrincipal(qualityString(siwc["access_token"]))}
	}
	data, _ := json.Marshal(identity)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func qualityTokenPrincipal(token string) any {
	parts := strings.Split(token, ".")
	if len(parts) == 3 && len(parts[1]) <= 64<<10 {
		data, err := base64.RawURLEncoding.DecodeString(parts[1])
		var claims map[string]any
		if err == nil && json.Unmarshal(data, &claims) == nil {
			principal := map[string]any{}
			for _, key := range []string{"sub", "email", "iss", "https://api.openai.com/auth"} {
				if value, found := claims[key]; found {
					principal[key] = value
				}
			}
			if qualityString(principal["sub"]) != "" || principal["https://api.openai.com/auth"] != nil {
				return principal
			}
		}
	}
	// Comparison only, never authentication: credentials remain hashed at rest in
	// the run identity, and no unverified JWT claim grants any permission.
	return fmt.Sprintf("opaque:%x", sha256.Sum256([]byte(token)))
}

func ResolveQualityAccountIdentity(ctx context.Context, repo AccountRepository, account *Account, model string) (string, error) {
	identity := QualityAccountIdentity(account, model)
	if account.IsCredentialShadow() {
		parent, err := resolveCredentialAccount(ctx, repo, account)
		if err != nil {
			return "", err
		}
		identity += ":" + QualityAccountIdentity(parent, model)
	}
	return identity, nil
}

func (a *Account) IsQualityPaused() bool {
	if a == nil {
		return false
	}
	value, _ := a.Extra[AccountQualityPauseKey].(map[string]any)
	paused, _ := value["paused"].(bool)
	return paused
}

// QualityTestBlock ignores only the scheduling switch owned by quality testing.
// This private copy never enters normal routing or changes the account's pause.
func (a *Account) QualityTestBlock(ctx context.Context, model string, retest bool) string {
	if a == nil || !a.IsActive() {
		return "account is inactive or in error"
	}
	if retest != a.IsQualityPaused() {
		return "quality pause changed before testing"
	}
	if !a.Schedulable && !retest {
		return "account scheduling is manually disabled"
	}
	probe := *a
	if retest {
		probe.Schedulable = true
		probe.Extra = maps.Clone(a.Extra)
		delete(probe.Extra, AccountQualityPauseKey)
	}
	if !probe.IsSchedulableForModelWithContext(ctx, model) {
		return "account or model is cooling down, expired or out of quota"
	}
	return ""
}

func (a *Account) CanRecoverFromQuality(ctx context.Context, run AccountQualityRun, out AccountQualityOutcome) bool {
	if !run.Spec.RetestPaused || run.QuarantineCycle != 0 || out.Status != "passed" || out.ConfirmedFailure ||
		a.QualityTestBlock(ctx, run.Spec.Model, true) != "" {
		return false
	}
	pause, _ := a.Extra[AccountQualityPauseKey].(map[string]any)
	if pause["test"] != run.Spec.Test || pause["model"] != run.Spec.Model {
		return false
	}
	if run.Spec.Test == "pelican" {
		return out.Reviewed
	}
	if len(out.Results) == 0 {
		return false
	}
	for _, sample := range out.Results {
		if sample.Passed == nil || !*sample.Passed || sample.Status != "passed" {
			return false
		}
	}
	return true
}

// QualityOverviewRow exposes only the latest verdict per test. Answers, drawings,
// credentials and policy configuration belong to the single-account endpoints.
type QualityOverviewRow struct {
	ID        int64                    `json:"id"`
	Name      string                   `json:"name"`
	Platform  string                   `json:"platform"`
	Type      string                   `json:"type"`
	Paused    bool                     `json:"paused"`
	Phase     string                   `json:"phase"`
	Scheduled bool                     `json:"scheduled"`
	Latest    map[string]QualityLatest `json:"latest"`
}
type QualityLatest struct {
	ID        int64     `json:"id"`
	Model     string    `json:"model"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

func (s *AccountQualityService) Overview(ctx context.Context, after int64) ([]QualityOverviewRow, int64, error) {
	const size = 250
	rows, err := s.repo.Overview(ctx, after, size+1)
	if err != nil {
		return nil, 0, err
	}
	if len(rows) > size {
		return rows[:size], rows[size-1].ID, nil
	}
	return rows, 0, nil
}
