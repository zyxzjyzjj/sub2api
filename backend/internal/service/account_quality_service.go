package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/accountquality"
	"github.com/google/uuid"
)

type AccountQualityService struct {
	repo        AccountQualityRepository
	accounts    AccountRepository
	tester      *AccountTestService
	gateway     *OpenAIGatewayService
	concurrency *ConcurrencyService
	ctx         context.Context
	cancel      context.CancelFunc
	worker      string
	wake        chan struct{}
	slots       chan struct{}
	requests    chan struct{}
	mu          sync.Mutex
	running     map[int64]context.CancelFunc
	wg          sync.WaitGroup
	startOnce   sync.Once
}

func NewAccountQualityService(repo AccountQualityRepository, accounts AccountRepository, tester *AccountTestService, gateway *OpenAIGatewayService) *AccountQualityService {
	ctx, cancel := context.WithCancel(context.Background())
	return &AccountQualityService{repo: repo, accounts: accounts, tester: tester, gateway: gateway, ctx: ctx, cancel: cancel, worker: uuid.NewString(), wake: make(chan struct{}, 1), slots: make(chan struct{}, 4), requests: make(chan struct{}, 8), running: map[int64]context.CancelFunc{}}
}

func (s *AccountQualityService) Start() { s.startOnce.Do(func() { s.wg.Add(1); go s.loop() }) }
func (s *AccountQualityService) Stop()  { s.cancel(); s.wg.Wait() }
func (s *AccountQualityService) notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *AccountQualityService) loop() {
	defer s.wg.Done()
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	var lastSchedule time.Time
	for {
		if s.ctx.Err() != nil {
			return
		}
		ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
		if time.Since(lastSchedule) >= 30*time.Second {
			if err := s.repo.ScheduleDue(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("account quality scheduling failed", "error", err)
			}
			lastSchedule = time.Now()
		}
		if ids, err := s.repo.Cancelled(ctx, s.worker); err == nil {
			s.mu.Lock()
			for _, id := range ids {
				if stop := s.running[id]; stop != nil {
					stop()
				}
			}
			s.mu.Unlock()
		}
		if capacity := cap(s.slots) - len(s.slots); capacity > 0 && s.ctx.Err() == nil {
			if jobs, err := s.repo.Claim(ctx, s.worker, capacity); err == nil {
				for _, job := range jobs {
					s.slots <- struct{}{}
					s.wg.Add(1)
					go func(run AccountQualityRun) { defer s.wg.Done(); defer func() { <-s.slots; s.notify() }(); s.run(run) }(job)
				}
			} else if ctx.Err() == nil {
				slog.Warn("account quality queue claim failed", "error", err)
			}
		}
		cancel()
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
		case <-s.wake:
		}
	}
}

func (s *AccountQualityService) run(job AccountQualityRun) {
	ctx, cancel := context.WithTimeout(s.ctx, time.Duration(job.Spec.TimeoutSeconds)*time.Second)
	defer cancel()
	s.mu.Lock()
	s.running[job.ID] = cancel
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.running, job.ID); s.mu.Unlock() }()
	outcome := AccountQualityOutcome{Status: "error", Results: []accountquality.Result{}}
	identity := ""
	defer func() {
		if recover() != nil {
			outcome.Status = "error"
			outcome.ConfirmedFailure = false
			outcome.Message = "Evaluation worker stopped unexpectedly"
		}
		if ctx.Err() != nil {
			outcome.ConfirmedFailure = false
			outcome.Status = "error"
			outcome.Message = "Evaluation cancelled or total time limit exceeded"
		}
		finishCtx, stop := context.WithTimeout(context.WithoutCancel(s.ctx), 10*time.Second)
		defer stop()
		paused, err := s.repo.Complete(finishCtx, job, outcome, identity)
		if err != nil {
			slog.Warn("account quality result transaction failed", "run_id", job.ID, "account_id", job.AccountID, "error", err)
			return
		}
		if paused && s.gateway != nil {
			s.gateway.InvalidateAgentIdentityWSConnections(job.AccountID)
		}
	}()
	if err := job.Spec.Validate(); err != nil {
		outcome.Message = err.Error()
		return
	}
	account, err := s.accounts.GetByID(ctx, job.AccountID)
	if err != nil {
		outcome.Message = "Account is unavailable"
		return
	}
	policy, err := s.repo.Policy(ctx, job.AccountID)
	if err != nil {
		outcome.Message = "Account quarantine settings are unavailable"
		return
	}
	if policy.Revision != job.PolicyRevision {
		outcome.Status = "cancelled"
		outcome.Message = "Account quarantine settings changed"
		return
	}
	identity, err = ResolveQualityAccountIdentity(ctx, s.accounts, account, job.Spec.Model)
	if err != nil {
		outcome.Message = "Account credentials are unavailable"
		return
	}
	if reason := account.QualityTestBlock(ctx, job.Spec.Model, job.Spec.RetestPaused); reason != "" {
		outcome.Status = "skipped"
		outcome.Message = reason
		return
	}
	if job.Spec.RetestPaused && account.IsOllamaCloud() {
		if s.gateway == nil || s.gateway.billingService == nil || validateOllamaCloudAccountModelPricingGate(s.gateway.billingService, account) != nil {
			outcome.Status, outcome.Message = "skipped", "Ollama Cloud model pricing is unavailable"
			return
		}
	}
	if job.QuarantineCycle > 0 && (!policy.Enabled || policy.Phase != "quarantined" || policy.Cycle != job.QuarantineCycle || policy.IdentityHash != identity) {
		outcome.Status = "skipped"
		outcome.Message = "Quarantine identity or settings changed"
		return
	}
	consecutive := 0
	limit := job.Spec.Runs
	if job.Spec.StopOnFailure {
		limit += job.Spec.FailureThreshold - 1
	}
	quarantineTest := policy.Enabled && job.Spec.StopOnFailure && QualityQuarantineTest(job.Spec.Test)
	if quarantineTest {
		limit = 1
	}
	for index := 0; index < limit; index++ {
		if index >= job.Spec.Runs && consecutive == 0 {
			break
		}
		if ctx.Err() != nil {
			return
		}
		spec := job.Spec
		// Every fingerprint challenge also obeys the selected account's capacity.
		if account.Concurrency > 0 {
			spec.SampleConcurrency = min(spec.SampleConcurrency, account.Concurrency)
		}
		if spec.Test == "fingerprint" {
			spec.ExpectedModel = account.GetMappedModel(spec.Model)
		}
		result := accountquality.Evaluate(ctx, spec, func(callCtx context.Context, turn accountquality.Turn) (accountquality.Reply, error) {
			select {
			case s.requests <- struct{}{}:
				defer func() { <-s.requests }()
			case <-callCtx.Done():
				return accountquality.Reply{}, callCtx.Err()
			}
			if s.concurrency != nil {
				for {
					slot, err := s.concurrency.AcquireAccountSlot(callCtx, job.AccountID, account.Concurrency)
					if err != nil {
						return accountquality.Reply{}, err
					}
					if slot != nil && slot.Acquired {
						defer slot.ReleaseFunc()
						break
					}
					timer := time.NewTimer(250 * time.Millisecond)
					select {
					case <-callCtx.Done():
						timer.Stop()
						return accountquality.Reply{}, callCtx.Err()
					case <-timer.C:
					}
				}
			}
			return s.tester.ExecuteQuality(callCtx, job.AccountID, turn)
		})
		outcome.Results = append(outcome.Results, result)
		outcome.Status = result.Status
		if result.Passed == nil {
			consecutive = 0
			outcome.ConfirmedFailure = false
			if (result.Status == "review" || result.Status == "inconclusive") && index+1 < job.Spec.Runs {
				continue
			}
			break
		}
		if *result.Passed {
			consecutive = 0
			outcome.ConfirmedFailure = false
		} else {
			consecutive++
		}
		threshold := job.Spec.FailureThreshold
		if quarantineTest {
			threshold = 1
		}
		if consecutive >= threshold {
			outcome.ConfirmedFailure = true
			if job.Spec.StopOnFailure {
				break
			}
		}
		if index+1 >= job.Spec.Runs && consecutive == 0 {
			break
		}
	}
}

func (s *AccountQualityService) Run(ctx context.Context, accountID int64, spec accountquality.Request) (*AccountQualityRun, error) {
	spec.Defaults()
	if err := spec.Validate(); err != nil {
		return nil, err
	}
	if s.ctx.Err() != nil {
		return nil, errors.New("quality worker is stopping")
	}
	account, err := s.accounts.GetByID(ctx, accountID)
	if err != nil {
		return nil, err
	}
	// The server decides for each target, including mixed batches.
	if spec.RetestPaused && !account.IsQualityPaused() {
		return nil, errors.New("quality pause changed before retesting")
	}
	spec.RetestPaused = account.IsQualityPaused()
	if reason := account.QualityTestBlock(ctx, spec.Model, spec.RetestPaused); reason != "" {
		return nil, errors.New(reason)
	}
	run, err := s.repo.Enqueue(ctx, accountID, spec)
	if err == nil {
		s.notify()
	}
	return run, err
}

func (s *AccountQualityService) SavePlan(ctx context.Context, plan AccountQualityPlan) (*AccountQualityPlan, error) {
	plan.Spec.Defaults()
	if err := plan.Spec.Validate(); err != nil {
		return nil, err
	}
	if plan.IntervalMinutes < 5 || plan.IntervalMinutes > 10080 {
		return nil, errors.New("interval must be between 5 and 10080 minutes")
	}
	if _, err := s.accounts.GetByID(ctx, plan.AccountID); err != nil {
		return nil, err
	}
	if plan.ID == 0 {
		plans, err := s.repo.Plans(ctx, plan.AccountID)
		if err != nil {
			return nil, err
		}
		if len(plans) >= 20 {
			return nil, errors.New("maximum 20 schedules per account")
		}
	}
	plan.Spec.RetestPaused = false
	result, err := s.repo.SavePlan(ctx, plan)
	if err == nil {
		s.notify()
	}
	return result, err
}

func (s *AccountQualityService) Snapshot(ctx context.Context, accountID int64, test string) (map[string]any, error) {
	account, err := s.accounts.GetByID(ctx, accountID)
	if err != nil {
		return nil, err
	}
	plans, err := s.repo.Plans(ctx, accountID)
	if err != nil {
		return nil, err
	}
	runs, err := s.repo.History(ctx, accountID, test)
	if err != nil {
		return nil, err
	}
	bound := false
	policy, err := s.repo.Policy(ctx, accountID)
	if err != nil {
		return nil, err
	}
	credentialAccount := account
	if account.IsCredentialShadow() {
		if resolved, e := resolveCredentialAccount(ctx, s.accounts, account); e == nil {
			credentialAccount = resolved
		}
	}
	if siwc, ok := credentialAccount.Credentials["siwc"].(map[string]any); ok {
		bound = qualityString(siwc["access_token"]) != "" && qualityString(siwc["refresh_token"]) != "" && qualityString(siwc["client_id"]) != ""
	}
	return map[string]any{"account_id": accountID, "name": account.Name, "platform": account.Platform, "type": account.Type, "schedulable": account.IsSchedulable(), "group_ids": account.GroupIDs, "quarantine_policy": policy, "quality_pause": account.Extra[AccountQualityPauseKey], "plans": plans, "runs": runs, "siwc_bound": bound, "supports_siwc": credentialAccount.IsOpenAI() && credentialAccount.IsOAuth() && !credentialAccount.IsOpenAIAgentIdentity()}, nil
}

func (s *AccountQualityService) SavePolicy(ctx context.Context, p AccountQualityPolicy) (*AccountQualityPolicy, error) {
	value, err := s.repo.SavePolicy(ctx, p)
	if err == nil {
		s.notify()
	}
	return value, err
}

func (s *AccountQualityService) Policy(ctx context.Context, id int64) (*AccountQualityPolicy, error) {
	return s.repo.Policy(ctx, id)
}

func (s *AccountQualityService) RestoreQuarantine(ctx context.Context, id, revision int64) error {
	err := s.repo.RestoreQuarantine(ctx, id, revision)
	if err == nil {
		s.notify()
		if s.gateway != nil {
			s.gateway.InvalidateAgentIdentityWSConnections(id)
		}
	}
	return err
}

func (s *AccountQualityService) Detail(ctx context.Context, accountID, id int64) (*AccountQualityRun, error) {
	return s.repo.Detail(ctx, accountID, id)
}
func (s *AccountQualityService) Cancel(ctx context.Context, accountID int64) error {
	err := s.repo.Cancel(ctx, accountID)
	s.notify()
	return err
}
func (s *AccountQualityService) DeletePlan(ctx context.Context, accountID, id int64) error {
	err := s.repo.DeletePlan(ctx, accountID, id)
	s.notify()
	return err
}
func (s *AccountQualityService) ClearHistory(ctx context.Context, accountID int64, test string) error {
	return s.repo.ClearHistory(ctx, accountID, test)
}
func (s *AccountQualityService) Resume(ctx context.Context, accountID int64) error {
	err := s.repo.Resume(ctx, accountID)
	s.notify()
	return err
}
func (s *AccountQualityService) Review(ctx context.Context, accountID, id int64, passed bool, reason string) error {
	reason = strings.TrimSpace(reason)
	length := utf8.RuneCountInString(reason)
	if length > 1000 || (!passed && length < 3) {
		return fmt.Errorf("provide a review reason of 3–1000 characters")
	}
	err := s.repo.Review(ctx, accountID, id, passed, reason)
	if err == nil && !passed && s.gateway != nil {
		s.gateway.InvalidateAgentIdentityWSConnections(accountID)
	}
	return err
}
