//go:build integration

package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/accountquality"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

type qualityFailingExtraRepo struct {
	service.AccountRepository
	fail bool
}

func (r *qualityFailingExtraRepo) UpdateExtra(ctx context.Context, id int64, extra map[string]any) error {
	if r.fail {
		return errors.New("fixture evidence failure")
	}
	return r.AccountRepository.UpdateExtra(ctx, id, extra)
}

func qualityRepositoryFixture(t *testing.T) (*accountQualityRepository, *service.Account) {
	t.Helper()
	account := mustCreateAccount(t, testEntClient(t), &service.Account{Name: fmt.Sprintf("quality-%d", time.Now().UnixNano()), Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Credentials: map[string]any{"api_key": "fixture-key"}})
	t.Cleanup(func() {
		// These tests commit account transitions to exercise the real outbox.
		// Remove only their own events so later suites keep an empty baseline.
		_, _ = integrationDB.Exec(`DELETE FROM scheduler_outbox WHERE account_id=$1`, account.ID)
		_, _ = integrationDB.Exec(`DELETE FROM account_quality_runs WHERE account_id=$1`, account.ID)
		_, _ = integrationDB.Exec(`DELETE FROM account_quality_plans WHERE account_id=$1`, account.ID)
		_, _ = integrationDB.Exec(`DELETE FROM account_quality_policies WHERE account_id=$1`, account.ID)
		_, _ = integrationDB.Exec(`DELETE FROM accounts WHERE id=$1`, account.ID)
	})
	accounts := NewAccountRepository(testEntClient(t), integrationDB, nil)
	return &accountQualityRepository{db: integrationDB, client: testEntClient(t), accounts: accounts}, account
}
func qualityRepositorySpec() accountquality.Request {
	spec := accountquality.Request{Model: "model", StopOnFailure: true}
	spec.Defaults()
	return spec
}
func claimQualityRun(t *testing.T, repo *accountQualityRepository, id int64, spec accountquality.Request) *service.AccountQualityRun {
	t.Helper()
	ctx := context.Background()
	queued, err := repo.Enqueue(ctx, id, spec)
	require.NoError(t, err)
	jobs, err := repo.Claim(ctx, fmt.Sprintf("quality-worker-%d", queued.ID), 100)
	require.NoError(t, err)
	for _, job := range jobs {
		if job.ID == queued.ID {
			return &job
		}
	}
	t.Fatal("enqueued job was not claimed")
	return nil
}
func qualityIdentity(t *testing.T, repo *accountQualityRepository, account *service.Account) string {
	t.Helper()
	id, err := service.ResolveQualityAccountIdentity(context.Background(), repo.accounts, account, "model")
	require.NoError(t, err)
	return id
}

func TestAccountQualityPersistenceIsolationAndRecovery(t *testing.T) {
	ctx := context.Background()
	repo, account := qualityRepositoryFixture(t)
	_, other := qualityRepositoryFixture(t)
	job := claimQualityRun(t, repo, account.ID, qualityRepositorySpec())
	_, err := repo.Enqueue(ctx, account.ID, qualityRepositorySpec())
	require.ErrorIs(t, err, sql.ErrNoRows)
	_, err = repo.Detail(ctx, other.ID, job.ID)
	require.ErrorIs(t, err, sql.ErrNoRows)
	paused, err := repo.Complete(ctx, *job, service.AccountQualityOutcome{Status: "wrong", ConfirmedFailure: true, Results: []accountquality.Result{}}, qualityIdentity(t, repo, account))
	require.NoError(t, err)
	require.True(t, paused)
	loaded, err := repo.accounts.GetByID(ctx, account.ID)
	require.NoError(t, err)
	require.True(t, loaded.IsQualityPaused())
	require.False(t, loaded.IsSchedulable())
	untouched, err := repo.accounts.GetByID(ctx, other.ID)
	require.NoError(t, err)
	require.True(t, untouched.IsSchedulable())
	history, err := repo.History(ctx, account.ID, "")
	require.NoError(t, err)
	require.Len(t, history, 1)
	require.True(t, history[0].PausedAccount)
	require.NoError(t, repo.Resume(ctx, account.ID))
	loaded, err = repo.accounts.GetByID(ctx, account.ID)
	require.NoError(t, err)
	require.False(t, loaded.IsQualityPaused())
	require.True(t, loaded.IsSchedulable())
	require.Error(t, repo.Resume(ctx, other.ID), "ordinary manual pauses cannot be restored via quality recovery")
}

func TestAccountQualityEvidenceRollbackCancellationAndIdentity(t *testing.T) {
	ctx := context.Background()
	repo, account := qualityRepositoryFixture(t)
	job := claimQualityRun(t, repo, account.ID, qualityRepositorySpec())
	identity := qualityIdentity(t, repo, account)
	base := repo.accounts
	repo.accounts = &qualityFailingExtraRepo{AccountRepository: base, fail: true}
	paused, err := repo.Complete(ctx, *job, service.AccountQualityOutcome{Status: "wrong", ConfirmedFailure: true}, identity)
	require.Error(t, err)
	require.False(t, paused)
	stored, err := repo.Detail(ctx, account.ID, job.ID)
	require.NoError(t, err)
	require.Equal(t, "running", stored.State)
	loaded, err := base.GetByID(ctx, account.ID)
	require.NoError(t, err)
	require.True(t, loaded.IsSchedulable())
	repo.accounts = base
	require.NoError(t, repo.Cancel(ctx, account.ID))
	paused, err = repo.Complete(ctx, *job, service.AccountQualityOutcome{Status: "wrong", ConfirmedFailure: true}, identity)
	require.NoError(t, err)
	require.False(t, paused)
	job = claimQualityRun(t, repo, account.ID, qualityRepositorySpec())
	_, err = integrationDB.ExecContext(ctx, `UPDATE accounts SET credentials=credentials||'{"api_key":"replacement"}'::jsonb WHERE id=$1`, account.ID)
	require.NoError(t, err)
	paused, err = repo.Complete(ctx, *job, service.AccountQualityOutcome{Status: "wrong", ConfirmedFailure: true}, identity)
	require.NoError(t, err)
	require.False(t, paused)
}

func TestAccountQualityDrawingReviewIsAtomicAndCannotPauseNewIdentity(t *testing.T) {
	ctx := context.Background()
	repo, account := qualityRepositoryFixture(t)
	spec := qualityRepositorySpec()
	spec.Test = "pelican"
	job := claimQualityRun(t, repo, account.ID, spec)
	_, err := repo.Complete(ctx, *job, service.AccountQualityOutcome{Status: "review", Results: []accountquality.Result{{Status: "review", HTML: "<svg></svg>"}}}, qualityIdentity(t, repo, account))
	require.NoError(t, err)
	base := repo.accounts
	repo.accounts = &qualityFailingExtraRepo{AccountRepository: base, fail: true}
	require.Error(t, repo.Review(ctx, account.ID, job.ID, false, "fixture failure"))
	stored, err := repo.Detail(ctx, account.ID, job.ID)
	require.NoError(t, err)
	require.Equal(t, "completed", stored.State)
	require.False(t, stored.Result.Reviewed)
	repo.accounts = base
	_, err = integrationDB.ExecContext(ctx, `UPDATE accounts SET credentials=credentials||'{"api_key":"replacement"}'::jsonb WHERE id=$1`, account.ID)
	require.NoError(t, err)
	require.NoError(t, repo.Review(ctx, account.ID, job.ID, false, "fixture failure"))
	loaded, err := base.GetByID(ctx, account.ID)
	require.NoError(t, err)
	require.True(t, loaded.IsSchedulable())
	require.Error(t, repo.Review(ctx, account.ID, job.ID, false, "second review"))
}

func TestAccountQualityScheduleRevisionAndExpiredLease(t *testing.T) {
	ctx := context.Background()
	repo, account := qualityRepositoryFixture(t)
	plan, err := repo.SavePlan(ctx, service.AccountQualityPlan{AccountID: account.ID, Spec: qualityRepositorySpec(), Enabled: true, IntervalMinutes: 5})
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `UPDATE account_quality_plans SET next_run_at=NOW()-INTERVAL '1 minute' WHERE id=$1`, plan.ID)
	require.NoError(t, err)
	require.NoError(t, repo.ScheduleDue(ctx))
	jobs, err := repo.Claim(ctx, "scheduled-fixture", 100)
	require.NoError(t, err)
	var job *service.AccountQualityRun
	for i := range jobs {
		if jobs[i].AccountID == account.ID {
			job = &jobs[i]
		}
	}
	require.NotNil(t, job)
	plan.Enabled = false
	_, err = repo.SavePlan(ctx, *plan)
	require.NoError(t, err)
	paused, err := repo.Complete(ctx, *job, service.AccountQualityOutcome{Status: "wrong", ConfirmedFailure: true}, qualityIdentity(t, repo, account))
	require.NoError(t, err)
	require.False(t, paused)
	job = claimQualityRun(t, repo, account.ID, qualityRepositorySpec())
	_, err = integrationDB.ExecContext(ctx, `UPDATE account_quality_runs SET lease_until=NOW()-INTERVAL '1 second' WHERE id=$1`, job.ID)
	require.NoError(t, err)
	require.NoError(t, repo.ScheduleDue(ctx))
	stored, err := repo.Detail(ctx, account.ID, job.ID)
	require.NoError(t, err)
	require.Equal(t, "interrupted", stored.State)
	loaded, err := repo.accounts.GetByID(ctx, account.ID)
	require.NoError(t, err)
	require.True(t, loaded.IsSchedulable())
}

func TestAccountQualityShadowPauseIsLocalAndChecksParentIdentity(t *testing.T) {
	ctx := context.Background()
	repo, parent := qualityRepositoryFixture(t)
	_, child := qualityRepositoryFixture(t)
	_, err := repo.client.Account.UpdateOneID(parent.ID).SetType(service.AccountTypeOAuth).SetCredentials(map[string]any{"access_token": "parent-token"}).Save(ctx)
	require.NoError(t, err)
	_, err = repo.client.Account.UpdateOneID(child.ID).SetType(service.AccountTypeOAuth).SetParentAccountID(parent.ID).SetQuotaDimension("spark").SetCredentials(map[string]any{}).Save(ctx)
	require.NoError(t, err)
	child, err = repo.accounts.GetByID(ctx, child.ID)
	require.NoError(t, err)
	require.True(t, child.IsCredentialShadow())
	job := claimQualityRun(t, repo, child.ID, qualityRepositorySpec())
	paused, err := repo.Complete(ctx, *job, service.AccountQualityOutcome{Status: "wrong", ConfirmedFailure: true}, qualityIdentity(t, repo, child))
	require.NoError(t, err)
	require.True(t, paused)
	loadedParent, err := repo.accounts.GetByID(ctx, parent.ID)
	require.NoError(t, err)
	require.True(t, loadedParent.IsSchedulable())
	require.NoError(t, repo.Resume(ctx, child.ID))
	child, err = repo.accounts.GetByID(ctx, child.ID)
	require.NoError(t, err)
	identity := qualityIdentity(t, repo, child)
	job = claimQualityRun(t, repo, child.ID, qualityRepositorySpec())
	_, err = repo.client.Account.UpdateOneID(parent.ID).SetCredentials(map[string]any{"access_token": "different-owner"}).Save(ctx)
	require.NoError(t, err)
	paused, err = repo.Complete(ctx, *job, service.AccountQualityOutcome{Status: "wrong", ConfirmedFailure: true}, identity)
	require.NoError(t, err)
	require.False(t, paused)
}

func TestAccountQualityPauseGateSurvivesRedisSnapshot(t *testing.T) {
	ctx := context.Background()
	cache := NewSchedulerCache(testRedis(t))
	bucket := service.SchedulerBucket{GroupID: 91993, Platform: service.PlatformOpenAI, Mode: service.SchedulerModeSingle}
	account := service.Account{ID: 91994, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, GroupIDs: []int64{bucket.GroupID}, Extra: map[string]any{
		service.AccountQualityPauseKey: map[string]any{"paused": true, "run_id": 12},
	}}
	token, err := cache.CaptureBucketWriteToken(ctx, bucket)
	require.NoError(t, err)
	require.NoError(t, cache.SetSnapshot(ctx, bucket, token, []service.Account{account}))
	accounts, hit, err := cache.GetSnapshot(ctx, bucket)
	require.NoError(t, err)
	require.True(t, hit)
	require.Len(t, accounts, 1)
	require.True(t, accounts[0].IsQualityPaused())
	require.False(t, accounts[0].IsSchedulable(), "slim scheduler metadata must retain the quality pause even when schedulable is true")
}
