//go:build integration

package repository

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/accountquality"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func qualityQuarantineFixture(t *testing.T) (*accountQualityRepository, *service.Account, *service.AccountQualityPolicy) {
	t.Helper()
	repo, a := qualityRepositoryFixture(t)
	ctx := context.Background()
	ids := []int64{}
	for i := 0; i < 3; i++ {
		g, err := repo.client.Group.Create().SetName(fmt.Sprintf("quality-group-%d-%d", time.Now().UnixNano(), i)).SetPlatform(service.PlatformOpenAI).Save(ctx)
		require.NoError(t, err)
		ids = append(ids, g.ID)
	}
	t.Cleanup(func() {
		_, _ = integrationDB.Exec(`DELETE FROM scheduler_outbox WHERE account_id=$1`, a.ID)
		_, _ = integrationDB.Exec(`DELETE FROM account_groups WHERE account_id=$1`, a.ID)
		_, _ = integrationDB.Exec(`DELETE FROM account_quality_policies WHERE account_id=$1`, a.ID)
		for _, id := range ids {
			_, _ = integrationDB.Exec(`DELETE FROM groups WHERE id=$1`, id)
		}
	})
	require.NoError(t, repo.accounts.BindGroups(ctx, a.ID, ids[:2]))
	a, err := repo.accounts.GetByID(ctx, a.ID)
	require.NoError(t, err)
	p, err := repo.SavePolicy(ctx, service.AccountQualityPolicy{AccountID: a.ID, Enabled: true, NormalGroupID: &ids[0], QuarantineGroupID: &ids[2]})
	require.NoError(t, err)
	return repo, a, p
}

func qualityVerdict(passed *bool) service.AccountQualityOutcome {
	status := "error"
	confirmed := false
	if passed != nil {
		if *passed {
			status = "passed"
		} else {
			status = "wrong"
			confirmed = true
		}
	}
	return service.AccountQualityOutcome{Status: status, ConfirmedFailure: confirmed, Results: []accountquality.Result{{Test: "candy", Status: status, Passed: passed}}}
}

func enterQualityQuarantine(t *testing.T, repo *accountQualityRepository, a *service.Account) {
	t.Helper()
	job := claimQualityRun(t, repo, a.ID, qualityRepositorySpec())
	wrong := false
	changed, err := repo.Complete(context.Background(), *job, qualityVerdict(&wrong), qualityIdentity(t, repo, a))
	require.NoError(t, err)
	require.True(t, changed)
	stored, err := repo.Detail(context.Background(), a.ID, job.ID)
	require.NoError(t, err)
	require.False(t, stored.PausedAccount)
	require.Equal(t, "quarantined", stored.Result.Action)
}

func timedQualityRetest(t *testing.T, repo *accountQualityRepository, id int64, verdict *bool) {
	t.Helper()
	ctx := context.Background()
	_, err := integrationDB.Exec(`UPDATE account_quality_policies SET next_run_at=NOW()-INTERVAL '1 minute' WHERE account_id=$1`, id)
	require.NoError(t, err)
	require.NoError(t, repo.ScheduleDue(ctx))
	require.NoError(t, repo.ScheduleDue(ctx))
	jobs, err := repo.Claim(ctx, "quarantine-worker", 100)
	require.NoError(t, err)
	var job *service.AccountQualityRun
	for i := range jobs {
		if jobs[i].AccountID == id {
			job = &jobs[i]
		}
	}
	require.NotNil(t, job)
	require.Positive(t, job.QuarantineCycle)
	require.Equal(t, 1, job.Spec.Runs)
	require.Equal(t, 1, job.Spec.FailureThreshold)
	a, err := repo.accounts.GetByID(ctx, id)
	require.NoError(t, err)
	_, err = repo.Complete(ctx, *job, qualityVerdict(verdict), qualityIdentity(t, repo, a))
	require.NoError(t, err)
	p, err := repo.Policy(ctx, id)
	require.NoError(t, err)
	if p.Phase == "quarantined" {
		require.NotNil(t, p.NextRunAt)
		require.Greater(t, time.Until(*p.NextRunAt), 9*time.Minute)
	}
}

func TestAccountQualityQuarantineRestoresGroupsAfterFiveTimedPasses(t *testing.T) {
	ctx := context.Background()
	repo, a, p := qualityQuarantineFixture(t)
	original := append([]int64{}, a.GroupIDs...)
	_, err := integrationDB.Exec(`UPDATE account_groups SET priority=group_id::integer WHERE account_id=$1`, a.ID)
	require.NoError(t, err)
	_, other := qualityRepositoryFixture(t)
	enterQualityQuarantine(t, repo, a)
	loaded, err := repo.accounts.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, []int64{*p.QuarantineGroupID}, loaded.GroupIDs)
	require.True(t, loaded.Schedulable)
	require.False(t, loaded.IsQualityPaused())
	policy, err := repo.Policy(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, 0, policy.FailureStreak)
	require.Equal(t, 0, policy.SuccessStreak)
	// Manual successes do not advance timed recovery or end the quarantine.
	manual := claimQualityRun(t, repo, a.ID, qualityRepositorySpec())
	passed := true
	_, err = repo.Complete(ctx, *manual, qualityVerdict(&passed), qualityIdentity(t, repo, loaded))
	require.NoError(t, err)
	policy, err = repo.Policy(ctx, a.ID)
	require.NoError(t, err)
	require.Zero(t, policy.SuccessStreak)
	for i := 1; i <= 5; i++ {
		if i == 3 {
			// A new repository instance resumes the persisted cycle and streaks.
			repo = &accountQualityRepository{db: integrationDB, client: testEntClient(t), accounts: repo.accounts}
		}
		timedQualityRetest(t, repo, a.ID, &passed)
		policy, err = repo.Policy(ctx, a.ID)
		require.NoError(t, err)
		if i < 5 {
			require.Equal(t, "quarantined", policy.Phase)
			require.Equal(t, i, policy.SuccessStreak)
		}
	}
	require.Equal(t, "normal", policy.Phase)
	loaded, err = repo.accounts.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.ElementsMatch(t, original, loaded.GroupIDs)
	var priorityMismatch int
	require.NoError(t, integrationDB.QueryRow(`SELECT count(*) FROM account_groups WHERE account_id=$1 AND priority<>group_id`, a.ID).Scan(&priorityMismatch))
	require.Zero(t, priorityMismatch)
	require.True(t, loaded.IsSchedulable())
	untouched, err := repo.accounts.GetByID(ctx, other.ID)
	require.NoError(t, err)
	require.Empty(t, untouched.GroupIDs)
	require.True(t, untouched.IsSchedulable())
	var events int
	require.NoError(t, integrationDB.QueryRow(`SELECT count(*) FROM scheduler_outbox WHERE account_id=$1 AND event_type=$2`, a.ID, service.SchedulerOutboxEventAccountGroupsChanged).Scan(&events))
	require.GreaterOrEqual(t, events, 3)
}

func TestAccountQualityQuarantineInterruptedCancelledAndSkippedResetStreaks(t *testing.T) {
	ctx := context.Background()
	repo, a, _ := qualityQuarantineFixture(t)
	enterQualityQuarantine(t, repo, a)
	passed := true
	for _, mode := range []string{"interrupted", "queued cancellation", "running cancellation", "unavailable"} {
		timedQualityRetest(t, repo, a.ID, &passed)
		_, err := integrationDB.Exec(`UPDATE account_quality_policies SET next_run_at=NOW()-INTERVAL '1 minute' WHERE account_id=$1`, a.ID)
		require.NoError(t, err)
		require.NoError(t, repo.ScheduleDue(ctx))
		if mode == "queued cancellation" {
			require.NoError(t, repo.Cancel(ctx, a.ID))
		} else {
			jobs, err := repo.Claim(ctx, "interruption-worker", 100)
			require.NoError(t, err)
			require.Len(t, jobs, 1)
			job := jobs[0]
			switch mode {
			case "interrupted":
				_, err = integrationDB.Exec(`UPDATE account_quality_runs SET lease_until=NOW()-INTERVAL '1 second' WHERE id=$1`, job.ID)
				require.NoError(t, err)
				require.NoError(t, repo.ScheduleDue(ctx))
			case "running cancellation":
				require.NoError(t, repo.Cancel(ctx, a.ID))
				loaded, e := repo.accounts.GetByID(ctx, a.ID)
				require.NoError(t, e)
				_, err = repo.Complete(ctx, job, qualityVerdict(&passed), qualityIdentity(t, repo, loaded))
				require.NoError(t, err)
			case "unavailable":
				_, err = integrationDB.Exec(`UPDATE accounts SET schedulable=false WHERE id=$1`, a.ID)
				require.NoError(t, err)
				loaded, e := repo.accounts.GetByID(ctx, a.ID)
				require.NoError(t, e)
				_, err = repo.Complete(ctx, job, service.AccountQualityOutcome{Status: "skipped", Message: "Account unavailable"}, qualityIdentity(t, repo, loaded))
				require.NoError(t, err)
				_, err = integrationDB.Exec(`UPDATE accounts SET schedulable=true WHERE id=$1`, a.ID)
				require.NoError(t, err)
			}
		}
		p, err := repo.Policy(ctx, a.ID)
		require.NoError(t, err)
		require.Zero(t, p.SuccessStreak, mode)
		require.Zero(t, p.FailureStreak, mode)
		require.Equal(t, "quarantined", p.Phase)
		require.Greater(t, time.Until(*p.NextRunAt), 9*time.Minute)
	}
}

func TestAccountQualityQuarantineMultipleSchedulersAndStaleResults(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	repo, a, _ := qualityQuarantineFixture(t)
	enterQualityQuarantine(t, repo, a)
	_, err := integrationDB.Exec(`UPDATE account_quality_policies SET next_run_at=NOW()-INTERVAL '1 minute' WHERE account_id=$1`, a.ID)
	require.NoError(t, err)
	var wg sync.WaitGroup
	errors := make(chan error, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); errors <- repo.ScheduleDue(ctx) }()
	}
	wg.Wait()
	close(errors)
	for err := range errors {
		require.NoError(t, err)
	}
	jobs, err := repo.Claim(ctx, "multi-scheduler-worker", 100)
	require.NoError(t, err)
	require.Len(t, jobs, 1)
	loaded, err := repo.accounts.GetByID(ctx, a.ID)
	require.NoError(t, err)
	identity := qualityIdentity(t, repo, loaded)
	passed := true
	_, err = repo.Complete(ctx, jobs[0], qualityVerdict(&passed), identity)
	require.NoError(t, err)
	_, err = repo.Complete(ctx, jobs[0], qualityVerdict(&passed), identity)
	require.Error(t, err, "a duplicate completion cannot increment the streak twice")
	p, err := repo.Policy(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, 1, p.SuccessStreak)
	// Replacing credentials during a running retest blocks old identity actions.
	_, err = integrationDB.Exec(`UPDATE account_quality_policies SET next_run_at=NOW()-INTERVAL '1 minute' WHERE account_id=$1`, a.ID)
	require.NoError(t, err)
	require.NoError(t, repo.ScheduleDue(ctx))
	jobs, err = repo.Claim(ctx, "old-identity-worker", 100)
	require.NoError(t, err)
	require.Len(t, jobs, 1)
	_, err = integrationDB.Exec(`UPDATE accounts SET credentials=jsonb_set(credentials,'{api_key}','"replacement-key"') WHERE id=$1`, a.ID)
	require.NoError(t, err)
	_, err = repo.Complete(ctx, jobs[0], qualityVerdict(&passed), identity)
	require.NoError(t, err)
	p, err = repo.Policy(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, "blocked", p.Phase)
	require.Nil(t, p.NextRunAt)
}

func TestAccountQualityQuarantineDisableAndGroupValidation(t *testing.T) {
	ctx := context.Background()
	repo, a, p := qualityQuarantineFixture(t)
	invalid := *p
	invalid.QuarantineGroupID = invalid.NormalGroupID
	_, err := repo.SavePolicy(ctx, invalid)
	require.Error(t, err)
	invalid = *p
	invalid.NormalGroupID, invalid.QuarantineGroupID = invalid.QuarantineGroupID, invalid.NormalGroupID
	_, err = repo.SavePolicy(ctx, invalid)
	require.Error(t, err)
	enterQualityQuarantine(t, repo, a)
	p, err = repo.Policy(ctx, a.ID)
	require.NoError(t, err)
	p.Enabled = false
	p, err = repo.SavePolicy(ctx, *p)
	require.NoError(t, err)
	require.Equal(t, "quarantined", p.Phase)
	require.Nil(t, p.NextRunAt)
	require.NoError(t, repo.ScheduleDue(ctx))
	jobs, err := repo.Claim(ctx, "disabled-policy-worker", 100)
	require.NoError(t, err)
	require.Empty(t, jobs)
	loaded, err := repo.accounts.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, []int64{*p.QuarantineGroupID}, loaded.GroupIDs)
	require.NoError(t, repo.RestoreQuarantine(ctx, a.ID, p.Revision))
	loaded, err = repo.accounts.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.ElementsMatch(t, a.GroupIDs, loaded.GroupIDs)
	require.True(t, loaded.IsSchedulable())
}

func TestAccountQualityQuarantineFiveFailuresStopAndExplicitResume(t *testing.T) {
	ctx := context.Background()
	repo, a, p := qualityQuarantineFixture(t)
	original := append([]int64{}, a.GroupIDs...)
	enterQualityQuarantine(t, repo, a)
	wrong := false
	for i := 1; i <= 5; i++ {
		timedQualityRetest(t, repo, a.ID, &wrong)
		loaded, err := repo.accounts.GetByID(ctx, a.ID)
		require.NoError(t, err)
		require.Equal(t, i == 5, loaded.IsQualityPaused())
		require.Equal(t, []int64{*p.QuarantineGroupID}, loaded.GroupIDs)
	}
	policy, err := repo.Policy(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, "stopped", policy.Phase)
	require.Nil(t, policy.NextRunAt)
	require.NoError(t, repo.Resume(ctx, a.ID))
	loaded, err := repo.accounts.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.ElementsMatch(t, original, loaded.GroupIDs)
	require.True(t, loaded.IsSchedulable())
}

func TestAccountQualityQuarantineDiagnosticsAndOppositeVerdictsResetStreaks(t *testing.T) {
	ctx := context.Background()
	repo, a, _ := qualityQuarantineFixture(t)
	enterQualityQuarantine(t, repo, a)
	passed, wrong := true, false
	for i := 0; i < 4; i++ {
		timedQualityRetest(t, repo, a.ID, &passed)
	}
	timedQualityRetest(t, repo, a.ID, nil)
	p, err := repo.Policy(ctx, a.ID)
	require.NoError(t, err)
	require.Zero(t, p.SuccessStreak)
	require.Zero(t, p.FailureStreak)
	timedQualityRetest(t, repo, a.ID, &wrong)
	timedQualityRetest(t, repo, a.ID, &passed)
	p, err = repo.Policy(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, 1, p.SuccessStreak)
	require.Zero(t, p.FailureStreak)
}

func TestAccountQualityQuarantineRejectsOldSettingsAndManualGroupChanges(t *testing.T) {
	ctx := context.Background()
	repo, a, p := qualityQuarantineFixture(t)
	job := claimQualityRun(t, repo, a.ID, qualityRepositorySpec())
	identity := qualityIdentity(t, repo, a)
	updated, err := repo.SavePolicy(ctx, *p)
	require.NoError(t, err)
	wrong := false
	changed, err := repo.Complete(ctx, *job, qualityVerdict(&wrong), identity)
	require.NoError(t, err)
	require.False(t, changed)
	_, err = repo.SavePolicy(ctx, *p)
	require.Error(t, err, "stale save must not replace newer policy")
	enterQualityQuarantine(t, repo, a)
	require.NoError(t, repo.accounts.BindGroups(ctx, a.ID, []int64{*updated.NormalGroupID}))
	timedQualityRetest(t, repo, a.ID, &wrong)
	policy, err := repo.Policy(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, "blocked", policy.Phase)
	loaded, err := repo.accounts.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, []int64{*p.NormalGroupID}, loaded.GroupIDs)
	require.True(t, loaded.IsSchedulable())
}

func TestAccountQualityQuarantineGroupAndEvidenceRollbackTogether(t *testing.T) {
	ctx := context.Background()
	repo, a, p := qualityQuarantineFixture(t)
	original := append([]int64{}, a.GroupIDs...)
	job := claimQualityRun(t, repo, a.ID, qualityRepositorySpec())
	identity := qualityIdentity(t, repo, a)
	base := repo.accounts
	repo.accounts = &qualityFailingExtraRepo{AccountRepository: base, fail: true}
	wrong := false
	_, err := repo.Complete(ctx, *job, qualityVerdict(&wrong), identity)
	require.Error(t, err)
	repo.accounts = base
	loaded, err := repo.accounts.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.ElementsMatch(t, original, loaded.GroupIDs)
	policy, err := repo.Policy(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, "normal", policy.Phase)
	require.Equal(t, p.Revision, policy.Revision)
	stored, err := repo.Detail(ctx, a.ID, job.ID)
	require.NoError(t, err)
	require.Equal(t, "running", stored.State)
}

func TestAccountQualityQuarantineFailedDrawingReviewUsesGradedRetest(t *testing.T) {
	ctx := context.Background()
	repo, account, cfg := qualityQuarantineFixture(t)
	spec := qualityRepositorySpec()
	spec.Test, spec.Effort = "pelican", "high"
	job := claimQualityRun(t, repo, account.ID, spec)
	_, err := repo.Complete(ctx, *job, service.AccountQualityOutcome{Status: "review", Results: []accountquality.Result{{Test: "pelican", Status: "review", HTML: "<svg></svg>"}}}, qualityIdentity(t, repo, account))
	require.NoError(t, err)
	require.NoError(t, repo.Review(ctx, account.ID, job.ID, false, "unrecognizable scene"))
	updated, err := repo.Detail(ctx, account.ID, job.ID)
	require.NoError(t, err)
	require.True(t, updated.Result.Reviewed)
	require.Equal(t, "pelican", updated.Spec.Test)
	require.Equal(t, "quarantined", updated.Result.Action)
	require.False(t, updated.PausedAccount)
	policy, err := repo.Policy(ctx, account.ID)
	require.NoError(t, err)
	require.Equal(t, "candy", policy.Spec.Test)
	require.Equal(t, spec.Model, policy.Spec.Model)
	require.Equal(t, spec.Effort, policy.Spec.Effort)
	require.Zero(t, policy.FailureStreak)
	loaded, err := repo.accounts.GetByID(ctx, account.ID)
	require.NoError(t, err)
	require.Equal(t, []int64{*cfg.QuarantineGroupID}, loaded.GroupIDs)
	passed := true
	timedQualityRetest(t, repo, account.ID, &passed)
}
