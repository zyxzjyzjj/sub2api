package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/pkg/accountquality"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

type accountQualityRepository struct {
	db       *sql.DB
	client   *dbent.Client
	accounts service.AccountRepository
}

func NewAccountQualityRepository(db *sql.DB, client *dbent.Client, accounts service.AccountRepository) service.AccountQualityRepository {
	return &accountQualityRepository{db: db, client: client, accounts: accounts}
}

const qualityPlanColumns = `id, account_id, spec, enabled, interval_minutes, revision, next_run_at`
const qualityRunColumns = `id, account_id, plan_id, plan_revision, spec, state, result, worker_id, cancel_requested, paused_account, created_at, started_at, finished_at, identity_hash, policy_revision, quarantine_cycle`

func scanQualityPlan(row interface{ Scan(...any) error }) (*service.AccountQualityPlan, error) {
	var p service.AccountQualityPlan
	var spec []byte
	if err := row.Scan(&p.ID, &p.AccountID, &spec, &p.Enabled, &p.IntervalMinutes, &p.Revision, &p.NextRunAt); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(spec, &p.Spec); err != nil {
		return nil, err
	}
	return &p, nil
}

func scanQualityRun(row interface{ Scan(...any) error }) (*service.AccountQualityRun, error) {
	var r service.AccountQualityRun
	var spec, result []byte
	if err := row.Scan(&r.ID, &r.AccountID, &r.PlanID, &r.PlanRevision, &spec, &r.State, &result, &r.WorkerID, &r.CancelRequested, &r.PausedAccount, &r.CreatedAt, &r.StartedAt, &r.FinishedAt, &r.IdentityHash, &r.PolicyRevision, &r.QuarantineCycle); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(spec, &r.Spec); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(result, &r.Result); err != nil {
		return nil, err
	}
	return &r, nil
}

func (r *accountQualityRepository) Plans(ctx context.Context, accountID int64) ([]service.AccountQualityPlan, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+qualityPlanColumns+` FROM account_quality_plans WHERE account_id=$1 ORDER BY id`, accountID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []service.AccountQualityPlan{}
	for rows.Next() {
		p, err := scanQualityPlan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (r *accountQualityRepository) SavePlan(ctx context.Context, p service.AccountQualityPlan) (*service.AccountQualityPlan, error) {
	data, err := json.Marshal(p.Spec)
	if err != nil {
		return nil, err
	}
	if p.ID == 0 {
		tx, err := r.db.BeginTx(ctx, nil)
		if err != nil {
			return nil, err
		}
		defer func() { _ = tx.Rollback() }()
		var locked int64
		if err = tx.QueryRowContext(ctx, `SELECT id FROM accounts WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`, p.AccountID).Scan(&locked); err != nil {
			return nil, err
		}
		var count int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM account_quality_plans WHERE account_id=$1`, p.AccountID).Scan(&count); err != nil {
			return nil, err
		}
		if count >= 20 {
			return nil, errors.New("maximum 20 schedules per account")
		}
		created, err := scanQualityPlan(tx.QueryRowContext(ctx, `INSERT INTO account_quality_plans(account_id,spec,enabled,interval_minutes,next_run_at) VALUES($1,$2,$3,$4::integer,NOW()+$4::integer*INTERVAL '1 minute') RETURNING `+qualityPlanColumns, p.AccountID, data, p.Enabled, p.IntervalMinutes))
		if err != nil {
			return nil, err
		}
		if err = tx.Commit(); err != nil {
			return nil, err
		}
		return created, nil
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	updated, err := scanQualityPlan(tx.QueryRowContext(ctx, `UPDATE account_quality_plans SET spec=$3,enabled=$4,interval_minutes=$5::integer,revision=revision+1,next_run_at=NOW()+$5::integer*INTERVAL '1 minute',updated_at=NOW() WHERE id=$1 AND account_id=$2 RETURNING `+qualityPlanColumns, p.ID, p.AccountID, data, p.Enabled, p.IntervalMinutes))
	if err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE account_quality_runs SET cancel_requested=true,state=CASE WHEN state='queued' THEN 'cancelled' ELSE state END WHERE plan_id=$1 AND state IN ('queued','running')`, p.ID)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return updated, nil
}

func (r *accountQualityRepository) DeletePlan(ctx context.Context, accountID, id int64) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var locked int64
	if err = tx.QueryRowContext(ctx, `SELECT id FROM account_quality_plans WHERE id=$1 AND account_id=$2 FOR UPDATE`, id, accountID).Scan(&locked); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE account_quality_runs SET cancel_requested=true,state=CASE WHEN state='queued' THEN 'cancelled' ELSE state END WHERE plan_id=$1 AND state IN ('queued','running')`, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM account_quality_plans WHERE id=$1`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *accountQualityRepository) Enqueue(ctx context.Context, accountID int64, spec accountquality.Request) (*service.AccountQualityRun, error) {
	data, err := json.Marshal(spec)
	if err != nil {
		return nil, err
	}
	return scanQualityRun(r.db.QueryRowContext(ctx, `INSERT INTO account_quality_runs(account_id,spec,policy_revision) SELECT a.id,$2,COALESCE(p.revision,0) FROM accounts a LEFT JOIN account_quality_policies p ON p.account_id=a.id WHERE a.id=$1 AND a.deleted_at IS NULL ON CONFLICT (account_id) WHERE state IN ('queued','running') DO NOTHING RETURNING `+qualityRunColumns, accountID, data))
}

func (r *accountQualityRepository) History(ctx context.Context, accountID int64, test string) ([]service.AccountQualityRun, error) {
	// Do not transmit drawings, full answers or challenge samples in list polling.
	columns := strings.Replace(qualityRunColumns, ", result,", `, summary AS result,`, 1)
	rows, err := r.db.QueryContext(ctx, `SELECT `+columns+` FROM account_quality_runs WHERE account_id=$1 AND ($2='' OR spec->>'test'=$2) ORDER BY id DESC LIMIT 80`, accountID, test)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []service.AccountQualityRun{}
	for rows.Next() {
		row, err := scanQualityRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *row)
	}
	return out, rows.Err()
}

func (r *accountQualityRepository) Detail(ctx context.Context, accountID, id int64) (*service.AccountQualityRun, error) {
	return scanQualityRun(r.db.QueryRowContext(ctx, `SELECT `+qualityRunColumns+` FROM account_quality_runs WHERE account_id=$1 AND id=$2`, accountID, id))
}
func (r *accountQualityRepository) Cancel(ctx context.Context, accountID int64) error {
	// Cancellation is a missing timed sample, never another pass or failure.
	_, err := r.db.ExecContext(ctx, `WITH cancelled AS (
		UPDATE account_quality_runs SET cancel_requested=true,state=CASE WHEN state='queued' THEN 'cancelled' ELSE state END
		WHERE account_id=$1 AND state IN ('queued','running') RETURNING policy_revision,quarantine_cycle
	) UPDATE account_quality_policies p SET success_streak=0,failure_streak=0,next_run_at=NOW()+INTERVAL '10 minutes',message='Retest cancelled; streaks reset without a failure'
	WHERE p.account_id=$1 AND p.phase='quarantined' AND EXISTS(SELECT 1 FROM cancelled c WHERE c.quarantine_cycle>0 AND c.policy_revision=p.revision AND c.quarantine_cycle=p.cycle)`, accountID)
	return err
}
func (r *accountQualityRepository) ClearHistory(ctx context.Context, accountID int64, test string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM account_quality_runs WHERE account_id=$1 AND state NOT IN ('queued','running') AND ($2='' OR spec->>'test'=$2) AND id<>COALESCE((SELECT (extra->'quality_pause'->>'run_id')::bigint FROM accounts WHERE id=$1 AND extra->'quality_pause'->>'paused'='true'),0)`, accountID, test)
	return err
}

func (r *accountQualityRepository) ScheduleDue(ctx context.Context) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// A crashed process cannot convert an incomplete run into a failed verdict.
	expired, err := tx.QueryContext(ctx, `UPDATE account_quality_runs SET state='interrupted',finished_at=NOW(),result='{"status":"error","message":"Worker interrupted; no account action was taken"}'::jsonb,summary='{"status":"error","message":"Worker interrupted; no account action was taken"}'::jsonb WHERE state='running' AND lease_until<NOW() RETURNING account_id,policy_revision,quarantine_cycle`)
	if err != nil {
		return err
	}
	type interrupted struct{ accountID, revision, cycle int64 }
	interruptions := []interrupted{}
	for expired.Next() {
		var item interrupted
		if err = expired.Scan(&item.accountID, &item.revision, &item.cycle); err != nil {
			_ = expired.Close()
			return err
		}
		if item.cycle > 0 {
			interruptions = append(interruptions, item)
		}
	}
	err = expired.Err()
	_ = expired.Close()
	if err != nil {
		return err
	}
	for _, item := range interruptions {
		if _, err = tx.ExecContext(ctx, `UPDATE account_quality_policies SET success_streak=0,failure_streak=0,next_run_at=NOW()+INTERVAL '10 minutes',message='Retest interrupted; streaks reset without a failure' WHERE account_id=$1 AND revision=$2 AND cycle=$3 AND phase='quarantined'`, item.accountID, item.revision, item.cycle); err != nil {
			return err
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+qualityPlanColumns+` FROM account_quality_plans WHERE enabled AND next_run_at<=NOW() ORDER BY next_run_at LIMIT 100 FOR UPDATE SKIP LOCKED`)
	if err != nil {
		return err
	}
	plans := []service.AccountQualityPlan{}
	for rows.Next() {
		p, e := scanQualityPlan(rows)
		if e != nil {
			_ = rows.Close()
			return e
		}
		plans = append(plans, *p)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return err
	}
	for _, p := range plans {
		data, e := json.Marshal(p.Spec)
		if e != nil {
			return e
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO account_quality_runs(account_id,plan_id,plan_revision,spec,policy_revision)
			SELECT a.id,$2,$3,jsonb_set($4::jsonb,'{retest_paused}',to_jsonb(a.paused)),COALESCE(q.revision,0)
			FROM (SELECT id,schedulable,extra->'quality_pause' AS pause,
				COALESCE(extra->'quality_pause'->>'paused'='true',false) AS paused
				FROM accounts WHERE id=$1 AND deleted_at IS NULL AND status='active') a
			LEFT JOIN account_quality_policies q ON q.account_id=a.id
			WHERE (a.schedulable AND NOT a.paused AND COALESCE(q.phase,'normal')='normal')
				OR (a.paused AND COALESCE(q.phase,'normal') IN ('normal','stopped')
					AND a.pause->>'test'=$4::jsonb->>'test' AND a.pause->>'model'=$4::jsonb->>'model')
			ON CONFLICT (account_id) WHERE state IN ('queued','running') DO NOTHING`, p.AccountID, p.ID, p.Revision, data); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE account_quality_plans SET next_run_at=NOW()+interval_minutes*INTERVAL '1 minute' WHERE id=$1`, p.ID); err != nil {
			return err
		}
	}
	if err = scheduleQuarantineDue(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *accountQualityRepository) Claim(ctx context.Context, worker string, limit int) ([]service.AccountQualityRun, error) {
	rows, err := r.db.QueryContext(ctx, `WITH picked AS (SELECT id FROM account_quality_runs WHERE state='queued' AND cancel_requested=false ORDER BY id LIMIT $2 FOR UPDATE SKIP LOCKED) UPDATE account_quality_runs q SET state='running',worker_id=$1,started_at=NOW(),lease_until=NOW()+(COALESCE((spec->>'timeout_seconds')::int,300)+90)*INTERVAL '1 second' FROM picked WHERE q.id=picked.id RETURNING `+prefixQualityColumns("q", qualityRunColumns), worker, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []service.AccountQualityRun{}
	for rows.Next() {
		row, e := scanQualityRun(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, *row)
	}
	return out, rows.Err()
}

func prefixQualityColumns(prefix, columns string) string {
	parts := strings.Split(columns, ", ")
	for i := range parts {
		parts[i] = prefix + "." + parts[i]
	}
	return strings.Join(parts, ", ")
}
func (r *accountQualityRepository) Cancelled(ctx context.Context, worker string) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id FROM account_quality_runs WHERE worker_id=$1 AND state='running' AND cancel_requested=true`, worker)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (r *accountQualityRepository) Complete(ctx context.Context, run service.AccountQualityRun, outcome service.AccountQualityOutcome, identity string) (bool, error) {
	return r.finish(ctx, run, outcome, identity, nil)
}

type qualityReview struct {
	passed bool
	reason string
}

// Both automatic completion and human review lock and commit the original run,
// its evidence and the account action together. A review never requeues a run.
func (r *accountQualityRepository) finish(ctx context.Context, run service.AccountQualityRun, outcome service.AccountQualityOutcome, identity string, review *qualityReview) (bool, error) {
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	client := tx.Client()
	txctx := dbent.NewTxContext(ctx, tx)
	planValid := run.PlanID != nil || run.PlanRevision == 0
	if run.PlanID != nil {
		rows, e := client.QueryContext(txctx, `SELECT revision,enabled FROM account_quality_plans WHERE id=$1 AND account_id=$2 FOR UPDATE`, *run.PlanID, run.AccountID)
		if e != nil {
			return false, e
		}
		var revision int64
		var enabled bool
		if !rows.Next() {
			planValid = false
		} else if e = rows.Scan(&revision, &enabled); e != nil {
			_ = rows.Close()
			return false, e
		} else {
			planValid = enabled && revision == run.PlanRevision
		}
		if e = rows.Err(); e != nil {
			_ = rows.Close()
			return false, e
		}
		_ = rows.Close()
	}
	rows, err := client.QueryContext(txctx, `SELECT `+qualityRunColumns+` FROM account_quality_runs WHERE id=$1 AND account_id=$2 FOR UPDATE`, run.ID, run.AccountID)
	if err != nil {
		return false, err
	}
	if !rows.Next() {
		_ = rows.Close()
		return false, sql.ErrNoRows
	}
	stored, err := scanQualityRun(rows)
	_ = rows.Close()
	if err != nil {
		return false, err
	}
	if review != nil {
		if stored.State != "completed" || stored.Spec.Test != "pelican" || stored.Result.Status != "review" || stored.Result.Reviewed {
			return false, errors.New("this drawing cannot be reviewed")
		}
		outcome = stored.Result
		outcome.Reviewed, outcome.ReviewReason, outcome.ConfirmedFailure = true, review.reason, !review.passed
		outcome.Status = "passed"
		if !review.passed {
			outcome.Status = "wrong"
		}
		identity = stored.IdentityHash
	} else {
		if stored.State != "running" || stored.WorkerID != run.WorkerID {
			return false, errors.New("evaluation lease no longer belongs to this worker")
		}
		leaseRows, e := client.QueryContext(txctx, `SELECT lease_until>NOW() FROM account_quality_runs WHERE id=$1`, run.ID)
		if e != nil {
			return false, e
		}
		var valid bool
		if !leaseRows.Next() {
			_ = leaseRows.Close()
			return false, sql.ErrNoRows
		}
		e = leaseRows.Scan(&valid)
		_ = leaseRows.Close()
		if e != nil {
			return false, e
		}
		if !valid {
			return false, errors.New("evaluation lease expired")
		}
	}
	run = *stored
	newState := "completed"
	if run.CancelRequested || !planValid {
		newState, outcome.ConfirmedFailure, outcome.Status = "cancelled", false, "cancelled"
		outcome.Message = "Cancelled or schedule settings changed"
	}
	// Lock parent and logical account in stable ID order. Parent identity is
	// checked, but only the selected logical account is ever paused.
	accountRows, err := client.QueryContext(txctx, `SELECT id FROM accounts WHERE (id=$1 OR id=(SELECT parent_account_id FROM accounts WHERE id=$1)) AND deleted_at IS NULL ORDER BY id FOR UPDATE`, run.AccountID)
	if err != nil {
		return false, err
	}
	exists := false
	for accountRows.Next() {
		var id int64
		if err = accountRows.Scan(&id); err != nil {
			_ = accountRows.Close()
			return false, err
		}
		if id == run.AccountID {
			exists = true
		}
	}
	err = accountRows.Err()
	_ = accountRows.Close()
	if err != nil {
		return false, err
	}
	if !exists {
		return false, service.ErrAccountNotFound
	}
	account, err := r.accounts.GetByID(txctx, run.AccountID)
	if err != nil {
		return false, err
	}
	currentIdentity, err := service.ResolveQualityAccountIdentity(txctx, r.accounts, account, run.Spec.Model)
	if err != nil {
		return false, err
	}
	if review != nil {
		newer, e := client.QueryContext(txctx, `SELECT id FROM account_quality_runs WHERE account_id=$1 AND id>$2 LIMIT 1`, run.AccountID, run.ID)
		if e != nil {
			return false, e
		}
		if newer.Next() {
			planValid = false
		}
		e = newer.Err()
		_ = newer.Close()
		if e != nil {
			return false, e
		}
	}
	policy, err := lockedQualityPolicy(txctx, client, run.AccountID)
	if err != nil {
		return false, err
	}
	if policy.Revision != run.PolicyRevision {
		newState, outcome.ConfirmedFailure, outcome.Status = "cancelled", false, "cancelled"
		outcome.Message = "Account quarantine settings changed"
	}
	valid := newState == "completed" && planValid && identity != "" && identity == currentIdentity && account.IsActive()
	eligible := valid && account.Schedulable && !account.IsQualityPaused() && !run.Spec.RetestPaused
	quarantineTest := service.QualityQuarantineTest(run.Spec.Test) || (review != nil && run.Spec.Test == "pelican")
	paused := outcome.ConfirmedFailure && run.Spec.StopOnFailure && eligible && policy.Phase == "normal" && (!policy.Enabled || !quarantineTest)
	routingChanged := false
	if valid && account.CanRecoverFromQuality(txctx, run, outcome) && (policy.Phase == "normal" || policy.Phase == "stopped") {
		// Keep this verdict and the routing change in the same transaction.
		// A manual change to the quarantine bindings must never be overwritten.
		canRestore := true
		if policy.Phase == "stopped" {
			groups, e := qualityBindings(txctx, client, account.ID)
			if e != nil {
				return false, e
			}
			canRestore = qualityPolicyOwnsGroups(policy, groups) && validateQualityGroups(txctx, client, account, qualityGroupIDs(policy.OriginalGroups)) == nil
		}
		if canRestore {
			if err = r.restoreQualityPause(txctx, client, account, policy, "Original groups restored after passing retest"); err != nil {
				return false, err
			}
			outcome.Action = "retest_recovered"
			routingChanged = true
		} else {
			outcome.Action = "quarantine_blocked"
			outcome.Message = "Retest passed but group bindings changed or original groups are unavailable"
		}
	} else if policy.Enabled && quarantineTest || policy.Phase != "normal" {
		paused, routingChanged, err = r.quarantineTransition(txctx, client, account, policy, run, &outcome, currentIdentity, eligible)
		if err != nil {
			return false, err
		}
	}
	if run.Spec.RetestPaused && newState == "completed" && outcome.Action == "" && account.IsQualityPaused() {
		outcome.Action = "still_paused"
	} else if outcome.ConfirmedFailure && !paused && run.Spec.StopOnFailure {
		if outcome.Action == "" {
			outcome.Message = "Account was not paused: newer tests, settings, identity or account state changed"
		}
	}
	data, err := json.Marshal(outcome)
	if err != nil {
		return false, err
	}
	summary := outcome
	summary.Results = append([]accountquality.Result{}, outcome.Results...)
	for i := range summary.Results {
		summary.Results[i].HTML = ""
		summary.Results[i].Answer = ""
		summary.Results[i].Attribution = nil
		summary.Results[i].Samples = nil
	}
	summaryData, err := json.Marshal(summary)
	if err != nil {
		return false, err
	}
	if _, err = client.ExecContext(txctx, `UPDATE account_quality_runs SET state=$2,result=$3,paused_account=$4,identity_hash=$5,summary=$6,finished_at=NOW() WHERE id=$1`, run.ID, newState, data, paused, identity, summaryData); err != nil {
		return false, err
	}
	extra := map[string]any{service.AccountQualityLastResultKey: map[string]any{"run_id": run.ID, "test": run.Spec.Test, "model": run.Spec.Model, "status": outcome.Status, "time": time.Now().UTC(), "paused": paused}}
	if paused {
		reason := "Confirmed evaluation failure"
		if outcome.Action == "quarantine_stopped" {
			reason = outcome.Message
		}
		extra[service.AccountQualityPauseKey] = map[string]any{"paused": true, "run_id": run.ID, "test": run.Spec.Test, "model": run.Spec.Model, "reason": reason, "time": time.Now().UTC()}
	}
	if err = r.accounts.UpdateExtra(txctx, run.AccountID, extra); err != nil {
		return false, err
	}
	if paused {
		if err = r.setSchedulable(txctx, client, run.AccountID, false); err != nil {
			return false, err
		}
	}
	if run.PlanID != nil && planValid {
		if _, err = client.ExecContext(txctx, `UPDATE account_quality_plans SET next_run_at=GREATEST(next_run_at,NOW()+interval_minutes*INTERVAL '1 minute') WHERE id=$1 AND revision=$2`, *run.PlanID, run.PlanRevision); err != nil {
			return false, err
		}
	}
	if _, err = client.ExecContext(txctx, `DELETE FROM account_quality_runs WHERE id IN (SELECT id FROM account_quality_runs WHERE account_id=$1 AND spec->>'test'=$2 AND state NOT IN ('queued','running') AND id<>COALESCE((SELECT (extra->'quality_pause'->>'run_id')::bigint FROM accounts WHERE id=$1 AND extra->'quality_pause'->>'paused'='true'),0) ORDER BY id DESC OFFSET 20)`, run.AccountID, run.Spec.Test); err != nil {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	r.refresh(ctx, run.AccountID)
	return paused || routingChanged, nil
}

func (r *accountQualityRepository) setSchedulable(ctx context.Context, client *dbent.Client, id int64, enabled bool) error {
	if _, err := client.ExecContext(ctx, `UPDATE accounts SET schedulable=$2,updated_at=NOW() WHERE id=$1 AND deleted_at IS NULL`, id, enabled); err != nil {
		return err
	}
	return enqueueSchedulerOutbox(ctx, client, service.SchedulerOutboxEventAccountChanged, &id, nil, nil)
}

func (r *accountQualityRepository) Resume(ctx context.Context, accountID int64) error {
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	txctx := dbent.NewTxContext(ctx, tx)
	if err = r.resume(txctx, tx.Client(), accountID); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	r.refresh(ctx, accountID)
	return nil
}

func (r *accountQualityRepository) resume(ctx context.Context, client *dbent.Client, accountID int64) error {
	// Lock runs before account, matching finish(), so recovery cannot race a
	// late failed verdict or deadlock a completing worker.
	rows, err := client.QueryContext(ctx, `SELECT id FROM account_quality_runs WHERE account_id=$1 AND state IN ('queued','running') ORDER BY id FOR UPDATE`, accountID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			_ = rows.Close()
			return err
		}
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return err
	}
	rows, err = client.QueryContext(ctx, `SELECT id FROM accounts WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`, accountID)
	if err != nil {
		return err
	}
	exists := rows.Next()
	_ = rows.Close()
	if !exists {
		return service.ErrAccountNotFound
	}
	account, err := r.accounts.GetByID(ctx, accountID)
	if err != nil {
		return err
	}
	if !account.IsActive() || !account.IsQualityPaused() {
		return errors.New("only an active account paused by a quality test can be resumed here")
	}
	policy, err := lockedQualityPolicy(ctx, client, accountID)
	if err != nil {
		return err
	}
	if _, err = client.ExecContext(ctx, `UPDATE account_quality_runs SET cancel_requested=true,state=CASE WHEN state='queued' THEN 'cancelled' ELSE state END WHERE account_id=$1 AND state IN ('queued','running')`, accountID); err != nil {
		return err
	}
	return r.restoreQualityPause(ctx, client, account, policy, "Original groups restored by administrator")
}

func (r *accountQualityRepository) restoreQualityPause(ctx context.Context, client *dbent.Client, account *service.Account, policy *service.AccountQualityPolicy, message string) error {
	accountID := account.ID
	if policy.Phase == "stopped" {
		groups, e := qualityBindings(ctx, client, accountID)
		if e != nil {
			return e
		}
		if !qualityPolicyOwnsGroups(policy, groups) {
			return errors.New("quarantine groups were manually changed; resolve them before resuming")
		}
		if err := replaceQualityGroups(ctx, client, account, policy.OriginalGroups); err != nil {
			return err
		}
		policy.Phase = "normal"
		policy.Cycle++
		policy.Revision++
		policy.NextRunAt = nil
		policy.Spec = nil
		policy.IdentityHash = ""
		policy.OriginalGroups = nil
		policy.SuccessStreak = 0
		policy.FailureStreak = 0
		policy.Message = message
		if err := persistQualityPolicy(ctx, client, policy); err != nil {
			return err
		}
	}
	if err := r.accounts.UpdateExtra(ctx, accountID, map[string]any{service.AccountQualityPauseKey: map[string]any{"paused": false, "restored_at": time.Now().UTC()}}); err != nil {
		return err
	}
	return r.setSchedulable(ctx, client, accountID, true)
}

// Explicit admin scheduling recovery can be part of a wider scoped transaction.
func (r *accountRepository) ResumeQualityAccount(ctx context.Context, id int64) error {
	quality := &accountQualityRepository{client: r.client, accounts: r}
	if tx := dbent.TxFromContext(ctx); tx != nil {
		if err := quality.resume(ctx, tx.Client(), id); err != nil {
			return err
		}
		tx.OnCommit(func(next dbent.Committer) dbent.Committer {
			return dbent.CommitFunc(func(commitCtx context.Context, tx *dbent.Tx) error {
				if err := next.Commit(commitCtx, tx); err != nil {
					return err
				}
				r.syncSchedulerAccountSnapshotDetached(context.Background(), id)
				return nil
			})
		})
		return nil
	}
	return quality.Resume(ctx, id)
}

func (r *accountQualityRepository) Review(ctx context.Context, accountID, id int64, passed bool, reason string) error {
	run, err := r.Detail(ctx, accountID, id)
	if err != nil {
		return err
	}
	_, err = r.finish(ctx, *run, service.AccountQualityOutcome{}, "", &qualityReview{passed: passed, reason: reason})
	return err
}

func (r *accountQualityRepository) refresh(ctx context.Context, id int64) {
	if refresher, ok := r.accounts.(interface{ RefreshQualitySnapshot(context.Context, int64) }); ok {
		refresher.RefreshQualitySnapshot(ctx, id)
	}
}

// RefreshQualitySnapshot projects a committed quality pause into the existing
// shared scheduler cache, including sticky-session revalidation on other replicas.
func (r *accountRepository) RefreshQualitySnapshot(ctx context.Context, id int64) {
	r.syncSchedulerAccountSnapshotDetached(ctx, id)
}

func (r *accountQualityRepository) Overview(ctx context.Context, after int64, limit int) ([]service.QualityOverviewRow, error) {
	// Page accounts before looking up their bounded history. Never read result
	// (which can contain multi-megabyte drawings) or fan out per-account requests.
	rows, err := r.db.QueryContext(ctx, `
 SELECT a.id,a.name,a.platform,a.type,coalesce(a.extra->'quality_pause'->>'paused'='true',false),
        coalesce(p.phase,'normal'),
        EXISTS(SELECT FROM account_quality_plans WHERE account_id=a.id AND enabled),
        coalesce(latest.items,'{}'::jsonb)
 FROM (SELECT id,name,platform,type,extra FROM accounts
       WHERE deleted_at IS NULL AND id>$1 ORDER BY id LIMIT $2) a
 LEFT JOIN account_quality_policies p ON p.account_id=a.id
 LEFT JOIN LATERAL (
    SELECT jsonb_object_agg(q.test,jsonb_build_object(
        'id',q.id,'model',q.spec->>'model','created_at',q.created_at,
        'status',CASE WHEN q.state='completed' THEN q.summary->>'status' ELSE q.state END
    )) AS items
    FROM (
      SELECT DISTINCT ON (spec->>'test') spec->>'test' AS test,id,spec,state,summary,created_at
      FROM account_quality_runs WHERE account_id=a.id
        AND spec->>'test' IN ('candy','fingerprint','pelican','siwc')
      ORDER BY spec->>'test',id DESC
    ) q
 ) latest ON true ORDER BY a.id`, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]service.QualityOverviewRow, 0)
	for rows.Next() {
		var v service.QualityOverviewRow
		var items []byte
		if err := rows.Scan(&v.ID, &v.Name, &v.Platform, &v.Type, &v.Paused, &v.Phase, &v.Scheduled, &items); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(items, &v.Latest); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
