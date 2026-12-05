package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

const qualityPolicyColumns = `account_id,enabled,normal_group_id,quarantine_group_id,revision,cycle,phase,success_streak,failure_streak,next_run_at,spec,identity_hash,original_groups,last_run_id,message`

func scanQualityPolicy(row interface{ Scan(...any) error }) (*service.AccountQualityPolicy, error) {
	var p service.AccountQualityPolicy
	var spec, groups []byte
	if err := row.Scan(&p.AccountID, &p.Enabled, &p.NormalGroupID, &p.QuarantineGroupID, &p.Revision, &p.Cycle, &p.Phase, &p.SuccessStreak, &p.FailureStreak, &p.NextRunAt, &spec, &p.IdentityHash, &groups, &p.LastRunID, &p.Message); err != nil {
		return nil, err
	}
	if len(spec) > 0 && string(spec) != "null" {
		if err := json.Unmarshal(spec, &p.Spec); err != nil {
			return nil, err
		}
	}
	if err := json.Unmarshal(groups, &p.OriginalGroups); err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *accountQualityRepository) Policy(ctx context.Context, id int64) (*service.AccountQualityPolicy, error) {
	p, err := scanQualityPolicy(r.db.QueryRowContext(ctx, `SELECT `+qualityPolicyColumns+` FROM account_quality_policies WHERE account_id=$1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return &service.AccountQualityPolicy{AccountID: id, Phase: "normal"}, nil
	}
	return p, err
}

func lockedQualityPolicy(ctx context.Context, client *dbent.Client, id int64) (*service.AccountQualityPolicy, error) {
	rows, err := client.QueryContext(ctx, `SELECT `+qualityPolicyColumns+` FROM account_quality_policies WHERE account_id=$1 FOR UPDATE`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err = rows.Err(); err != nil {
			return nil, err
		}
		return &service.AccountQualityPolicy{AccountID: id, Phase: "normal"}, nil
	}
	return scanQualityPolicy(rows)
}

// Every caller already holds the account row lock. Preserve binding priorities,
// and enqueue the old AND new groups in the same transaction as the evidence.
func qualityBindings(ctx context.Context, client *dbent.Client, id int64) ([]service.QualityOriginalGroup, error) {
	rows, err := client.QueryContext(ctx, `SELECT group_id,priority FROM account_groups WHERE account_id=$1 ORDER BY group_id FOR UPDATE`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	groups := []service.QualityOriginalGroup{}
	for rows.Next() {
		var g service.QualityOriginalGroup
		if err = rows.Scan(&g.GroupID, &g.Priority); err != nil {
			return nil, err
		}
		groups = append(groups, g)
	}
	return groups, rows.Err()
}

func qualityGroupIDs(groups []service.QualityOriginalGroup) []int64 {
	ids := make([]int64, 0, len(groups))
	for _, g := range groups {
		ids = append(ids, g.GroupID)
	}
	return ids
}

func validateQualityGroups(ctx context.Context, client *dbent.Client, account *service.Account, ids []int64) error {
	if len(ids) == 0 {
		return errors.New("no recovery groups were recorded")
	}
	// Use the native live-group locks before checking platform compatibility.
	if err := lockLiveGroups(ctx, client, ids); err != nil {
		return err
	}
	for _, id := range ids {
		rows, err := client.QueryContext(ctx, `SELECT platform,status FROM groups WHERE id=$1 AND deleted_at IS NULL`, id)
		if err != nil {
			return err
		}
		var platform, status string
		if !rows.Next() {
			_ = rows.Close()
			return errors.New("quality workflow group no longer exists")
		}
		err = rows.Scan(&platform, &status)
		_ = rows.Close()
		if err != nil {
			return err
		}
		if platform != account.Platform || status != service.StatusActive {
			return errors.New("quality workflow groups must be active and match the account platform")
		}
	}
	return nil
}

func replaceQualityGroups(ctx context.Context, client *dbent.Client, account *service.Account, groups []service.QualityOriginalGroup) error {
	if err := qualityGroupPermissions(ctx, account, qualityGroupIDs(groups)); err != nil {
		return err
	}
	if err := validateQualityGroups(ctx, client, account, qualityGroupIDs(groups)); err != nil {
		return err
	}
	before, err := qualityBindings(ctx, client, account.ID)
	if err != nil {
		return err
	}
	if _, err = client.ExecContext(ctx, `DELETE FROM account_groups WHERE account_id=$1`, account.ID); err != nil {
		return err
	}
	for _, g := range groups {
		if _, err = client.ExecContext(ctx, `INSERT INTO account_groups(account_id,group_id,priority) VALUES($1,$2,$3)`, account.ID, g.GroupID, g.Priority); err != nil {
			return err
		}
	}
	if _, err = client.ExecContext(ctx, `UPDATE accounts SET updated_at=NOW() WHERE id=$1`, account.ID); err != nil {
		return err
	}
	return enqueueSchedulerOutbox(ctx, client, service.SchedulerOutboxEventAccountGroupsChanged, &account.ID, nil, buildSchedulerGroupPayload(mergeGroupIDs(qualityGroupIDs(before), qualityGroupIDs(groups))))
}

func qualityGroupPermissions(ctx context.Context, account *service.Account, ids []int64) error {
	if principal := adminaccess.RestrictedFromContext(ctx); principal != nil {
		scope := adminaccess.Account{ID: account.ID, GroupIDs: account.GroupIDs, Type: account.Type, Platform: account.Platform}
		if !principal.Policy.AllowsAccount("accounts.groups", scope) {
			return errors.New("account group management permission is required")
		}
		for _, id := range mergeGroupIDs(account.GroupIDs, ids) {
			if !principal.Policy.AllowsGroup("accounts.groups", scope, id) {
				return errors.New("quarantine group changes exceed the permitted group scope")
			}
		}
	}
	return nil
}

func persistQualityPolicy(ctx context.Context, client *dbent.Client, p *service.AccountQualityPolicy) error {
	spec, err := json.Marshal(p.Spec)
	if err != nil {
		return err
	}
	groups, err := json.Marshal(p.OriginalGroups)
	if err != nil {
		return err
	}
	if p.OriginalGroups == nil {
		groups = []byte(`[]`)
	}
	_, err = client.ExecContext(ctx, `INSERT INTO account_quality_policies(`+qualityPolicyColumns+`) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15) ON CONFLICT(account_id) DO UPDATE SET enabled=$2,normal_group_id=$3,quarantine_group_id=$4,revision=$5,cycle=$6,phase=$7,success_streak=$8,failure_streak=$9,next_run_at=$10,spec=$11,identity_hash=$12,original_groups=$13,last_run_id=$14,message=$15,updated_at=NOW()`, p.AccountID, p.Enabled, p.NormalGroupID, p.QuarantineGroupID, p.Revision, p.Cycle, p.Phase, p.SuccessStreak, p.FailureStreak, p.NextRunAt, spec, p.IdentityHash, groups, p.LastRunID, p.Message)
	return err
}

func lockQualityAccountForSettings(ctx context.Context, client *dbent.Client, id int64) error {
	// Same lock order as result completion: runs -> account -> policy.
	rows, err := client.QueryContext(ctx, `SELECT id FROM account_quality_runs WHERE account_id=$1 AND state IN ('queued','running') ORDER BY id FOR UPDATE`, id)
	if err != nil {
		return err
	}
	for rows.Next() {
		var runID int64
		if err = rows.Scan(&runID); err != nil {
			_ = rows.Close()
			return err
		}
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return err
	}
	rows, err = client.QueryContext(ctx, `SELECT id FROM accounts WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`, id)
	if err != nil {
		return err
	}
	exists := rows.Next()
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return err
	}
	if !exists {
		return service.ErrAccountNotFound
	}
	return nil
}

func cancelQualityPolicyRuns(ctx context.Context, client *dbent.Client, id int64) error {
	_, err := client.ExecContext(ctx, `UPDATE account_quality_runs SET cancel_requested=true,state=CASE WHEN state='queued' THEN 'cancelled' ELSE state END WHERE account_id=$1 AND state IN ('queued','running')`, id)
	return err
}

func (r *accountQualityRepository) SavePolicy(ctx context.Context, input service.AccountQualityPolicy) (*service.AccountQualityPolicy, error) {
	if input.NormalGroupID != nil && *input.NormalGroupID <= 0 || input.QuarantineGroupID != nil && *input.QuarantineGroupID <= 0 {
		return nil, errors.New("group IDs must be positive")
	}
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	client := tx.Client()
	ctx = dbent.NewTxContext(ctx, tx)
	if err = lockQualityAccountForSettings(ctx, client, input.AccountID); err != nil {
		return nil, err
	}
	account, err := r.accounts.GetByID(ctx, input.AccountID)
	if err != nil {
		return nil, err
	}
	p, err := lockedQualityPolicy(ctx, client, input.AccountID)
	if err != nil {
		return nil, err
	}
	if p.Revision != input.Revision {
		return nil, errors.New("account quarantine settings changed; reload before saving")
	}
	permissionGroups := qualityGroupIDs(p.OriginalGroups)
	for _, id := range []*int64{input.NormalGroupID, input.QuarantineGroupID} {
		if id != nil {
			permissionGroups = append(permissionGroups, *id)
		}
	}
	if err = qualityGroupPermissions(ctx, account, permissionGroups); err != nil {
		return nil, err
	}
	if input.Enabled {
		if input.NormalGroupID == nil || input.QuarantineGroupID == nil || *input.NormalGroupID <= 0 || *input.QuarantineGroupID <= 0 || *input.NormalGroupID == *input.QuarantineGroupID {
			return nil, errors.New("select two different normal and quarantine groups")
		}
		if err = validateQualityGroups(ctx, client, account, []int64{*input.NormalGroupID, *input.QuarantineGroupID}); err != nil {
			return nil, err
		}
		if p.Phase == "normal" && (!slices.Contains(account.GroupIDs, *input.NormalGroupID) || slices.Contains(account.GroupIDs, *input.QuarantineGroupID)) {
			return nil, errors.New("normal group must be a current account group and quarantine group must be separate")
		}
	}
	if p.Phase != "normal" && (!sameQualityGroup(p.NormalGroupID, input.NormalGroupID) || !sameQualityGroup(p.QuarantineGroupID, input.QuarantineGroupID)) {
		return nil, errors.New("restore or resolve the existing quarantine before changing its groups")
	}
	p.Enabled = input.Enabled
	p.NormalGroupID = input.NormalGroupID
	p.QuarantineGroupID = input.QuarantineGroupID
	p.Revision++
	p.Cycle++
	p.SuccessStreak = 0
	p.FailureStreak = 0
	if p.Enabled && p.Phase == "quarantined" {
		next := time.Now().Add(10 * time.Minute)
		p.NextRunAt = &next
	} else {
		p.NextRunAt = nil
	}
	if err = cancelQualityPolicyRuns(ctx, client, p.AccountID); err != nil {
		return nil, err
	}
	if err = persistQualityPolicy(ctx, client, p); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return p, nil
}

func sameQualityGroup(a, b *int64) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

func qualityPolicyOwnsGroups(p *service.AccountQualityPolicy, groups []service.QualityOriginalGroup) bool {
	return p.QuarantineGroupID != nil && len(groups) == 1 && groups[0].GroupID == *p.QuarantineGroupID
}

func qualityCycleVerdict(out service.AccountQualityOutcome) *bool {
	if out.Status != "passed" && out.Status != "wrong" || len(out.Results) != 1 {
		return nil
	}
	r := out.Results[0]
	if r.Passed == nil {
		return nil
	}
	if out.Status == "passed" && *r.Passed || out.Status == "wrong" && !*r.Passed {
		return r.Passed
	}
	return nil
}

func scheduleQuarantineDue(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT p.account_id,p.revision,p.cycle FROM account_quality_policies p JOIN accounts a ON a.id=p.account_id WHERE p.enabled AND p.phase='quarantined' AND p.spec IS NOT NULL AND p.next_run_at<=NOW() AND a.deleted_at IS NULL ORDER BY p.next_run_at LIMIT 100`)
	if err != nil {
		return err
	}
	type due struct{ id, revision, cycle int64 }
	items := []due{}
	for rows.Next() {
		var d due
		if err = rows.Scan(&d.id, &d.revision, &d.cycle); err != nil {
			_ = rows.Close()
			return err
		}
		items = append(items, d)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return err
	}
	for _, d := range items {
		// Account lock precedes policy writes, matching finish(). Re-read due
		// after waiting: a just-completed run must still get ten full minutes.
		locked, e := tx.QueryContext(ctx, `SELECT id FROM accounts WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`, d.id)
		if e != nil {
			return e
		}
		exists := locked.Next()
		e = locked.Err()
		_ = locked.Close()
		if e != nil {
			return e
		}
		if !exists {
			continue
		}
		var active bool
		if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM account_quality_runs WHERE account_id=$1 AND state IN ('queued','running'))`, d.id).Scan(&active); e != nil {
			return e
		}
		if active {
			continue
		}
		insert, err := tx.ExecContext(ctx, `INSERT INTO account_quality_runs(account_id,spec,policy_revision,quarantine_cycle) SELECT p.account_id,p.spec,p.revision,p.cycle FROM account_quality_policies p JOIN accounts a ON a.id=p.account_id WHERE p.account_id=$1 AND p.enabled AND p.phase='quarantined' AND p.revision=$2 AND p.cycle=$3 AND p.next_run_at<=NOW() AND a.deleted_at IS NULL ON CONFLICT(account_id) WHERE state IN ('queued','running') DO NOTHING`, d.id, d.revision, d.cycle)
		if err != nil {
			return err
		}
		count, err := insert.RowsAffected()
		if err != nil {
			return err
		}
		if count > 0 {
			if _, err = tx.ExecContext(ctx, `UPDATE account_quality_policies SET next_run_at=NOW()+INTERVAL '10 minutes' WHERE account_id=$1 AND revision=$2 AND cycle=$3`, d.id, d.revision, d.cycle); err != nil {
				return err
			}
		}
	}
	return nil
}

// Called with the completed run, account and policy locked. It never changes
// other logical accounts or evaluates a manual retry as another timed sample.
func (r *accountQualityRepository) quarantineTransition(ctx context.Context, client *dbent.Client, account *service.Account, p *service.AccountQualityPolicy, run service.AccountQualityRun, out *service.AccountQualityOutcome, identity string, eligible bool) (paused, changed bool, err error) {
	drawingReview := p.Phase == "normal" && run.Spec.Test == "pelican" && out.Reviewed
	if !p.Enabled || p.Revision != run.PolicyRevision || (!service.QualityQuarantineTest(run.Spec.Test) && !drawingReview) || !run.Spec.StopOnFailure {
		return false, false, nil
	}
	if p.Phase == "stopped" || p.Phase == "blocked" {
		return false, false, nil
	}
	if p.Phase == "normal" && !eligible || p.Phase == "quarantined" && run.QuarantineCycle != p.Cycle {
		return false, false, nil
	}
	groups, err := qualityBindings(ctx, client, account.ID)
	if err != nil {
		return false, false, err
	}
	block := func(message string) (bool, bool, error) {
		// A pre-entry configuration problem must remain editable. Only an
		// established quarantine needs an explicit recovery before reconfiguration.
		if p.Phase == "quarantined" {
			p.Phase = "blocked"
		}
		p.Message = message
		p.NextRunAt = nil
		out.Action = "quarantine_blocked"
		out.Message = message
		return false, false, persistQualityPolicy(ctx, client, p)
	}
	if p.Phase == "quarantined" && (p.IdentityHash != identity || !qualityPolicyOwnsGroups(p, groups)) {
		return block("Account identity or groups changed during quarantine; automatic actions stopped")
	}
	verdict := qualityCycleVerdict(*out)
	if drawingReview && out.Status == "wrong" && out.ConfirmedFailure {
		passed := false
		verdict = &passed
	}
	if !eligible {
		verdict = nil
	}
	if p.Phase == "normal" {
		if verdict == nil || *verdict {
			return false, false, nil
		}
		if p.NormalGroupID == nil || p.QuarantineGroupID == nil || !slices.Contains(qualityGroupIDs(groups), *p.NormalGroupID) || slices.Contains(qualityGroupIDs(groups), *p.QuarantineGroupID) {
			return block("Normal or quarantine group is missing; no account action was taken")
		}
		if err = validateQualityGroups(ctx, client, account, []int64{*p.NormalGroupID, *p.QuarantineGroupID}); err != nil {
			return block("Workflow group is unavailable; no account action was taken")
		}
		p.OriginalGroups = groups
		p.IdentityHash = identity
		p.Cycle++
		p.Phase = "quarantined"
		p.SuccessStreak = 0
		p.FailureStreak = 0
		spec := run.Spec
		if drawingReview {
			// Drawings need a human verdict. Use the same model and effort for a graded timed retest.
			spec.Test = "candy"
		}
		spec.Runs = 1
		spec.FailureThreshold = 1
		spec.RetestPaused = false
		p.Spec = &spec
		if err = replaceQualityGroups(ctx, client, account, []service.QualityOriginalGroup{{GroupID: *p.QuarantineGroupID, Priority: 1}}); err != nil {
			return false, false, err
		}
		out.Action = "quarantined"
		out.Message = "Moved to quarantine; retesting every 10 minutes"
		changed = true
	} else {
		if verdict == nil {
			p.SuccessStreak = 0
			p.FailureStreak = 0
		} else if *verdict {
			p.SuccessStreak++
			p.FailureStreak = 0
		} else {
			p.FailureStreak++
			p.SuccessStreak = 0
		}
		out.Action = "quarantine_retest"
		if p.SuccessStreak >= service.QualityQuarantineThreshold {
			if err = validateQualityGroups(ctx, client, account, qualityGroupIDs(p.OriginalGroups)); err != nil {
				return block("A recovery group is unavailable; account remains in quarantine")
			}
			if err = replaceQualityGroups(ctx, client, account, p.OriginalGroups); err != nil {
				return false, false, err
			}
			p.Phase = "normal"
			p.Spec = nil
			p.IdentityHash = ""
			p.OriginalGroups = nil
			p.Cycle++
			out.Action = "recovered"
			out.Message = "Five consecutive passes; original groups restored"
			changed = true
		} else if p.FailureStreak >= service.QualityQuarantineThreshold {
			p.Phase = "stopped"
			paused = true
			changed = true
			out.Action = "quarantine_stopped"
			out.Message = "Five consecutive failed retests; account calls paused"
		} else {
			out.Message = fmt.Sprintf("Quarantine retests: %d consecutive passes, %d consecutive failures", p.SuccessStreak, p.FailureStreak)
		}
	}
	p.LastRunID = &run.ID
	p.Message = out.Message
	p.NextRunAt = nil
	if p.Phase == "quarantined" {
		next := time.Now().Add(10 * time.Minute)
		p.NextRunAt = &next
	}
	err = persistQualityPolicy(ctx, client, p)
	return paused, changed, err
}

func (r *accountQualityRepository) RestoreQuarantine(ctx context.Context, id, revision int64) error {
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	client := tx.Client()
	ctx = dbent.NewTxContext(ctx, tx)
	if err = lockQualityAccountForSettings(ctx, client, id); err != nil {
		return err
	}
	a, err := r.accounts.GetByID(ctx, id)
	if err != nil {
		return err
	}
	p, err := lockedQualityPolicy(ctx, client, id)
	if err != nil {
		return err
	}
	if p.Revision != revision || p.Phase == "normal" || !a.IsActive() {
		return errors.New("quarantine state changed or account is inactive")
	}
	groups, err := qualityBindings(ctx, client, id)
	if err != nil {
		return err
	}
	if !qualityPolicyOwnsGroups(p, groups) {
		return errors.New("account groups were manually changed; resolve them in account management")
	}
	if p.Phase == "stopped" && !a.IsQualityPaused() {
		return errors.New("account pause was changed outside the quarantine workflow")
	}
	if err = replaceQualityGroups(ctx, client, a, p.OriginalGroups); err != nil {
		return err
	}
	if err = cancelQualityPolicyRuns(ctx, client, id); err != nil {
		return err
	}
	if p.Phase == "stopped" {
		if err = r.accounts.UpdateExtra(ctx, id, map[string]any{service.AccountQualityPauseKey: map[string]any{"paused": false, "restored_at": time.Now().UTC()}}); err != nil {
			return err
		}
		if err = r.setSchedulable(ctx, client, id, true); err != nil {
			return err
		}
	}
	p.Phase = "normal"
	p.Cycle++
	p.Revision++
	p.NextRunAt = nil
	p.Spec = nil
	p.IdentityHash = ""
	p.OriginalGroups = nil
	p.SuccessStreak = 0
	p.FailureStreak = 0
	p.Message = "Original groups restored by administrator"
	if err = persistQualityPolicy(ctx, client, p); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	r.refresh(ctx, id)
	return nil
}
