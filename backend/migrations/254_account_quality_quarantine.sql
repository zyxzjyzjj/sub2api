-- Account-specific opt-in quarantine. Existing plans, groups and account rows are untouched.
CREATE TABLE IF NOT EXISTS account_quality_policies (
    account_id BIGINT PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
    enabled BOOLEAN NOT NULL DEFAULT false,
    normal_group_id BIGINT REFERENCES groups(id) ON DELETE SET NULL,
    quarantine_group_id BIGINT REFERENCES groups(id) ON DELETE SET NULL,
    revision BIGINT NOT NULL DEFAULT 1,
    cycle BIGINT NOT NULL DEFAULT 0,
    phase TEXT NOT NULL DEFAULT 'normal' CHECK (phase IN ('normal','quarantined','stopped','blocked')),
    success_streak INTEGER NOT NULL DEFAULT 0 CHECK (success_streak BETWEEN 0 AND 5),
    failure_streak INTEGER NOT NULL DEFAULT 0 CHECK (failure_streak BETWEEN 0 AND 5),
    next_run_at TIMESTAMPTZ,
    spec JSONB,
    identity_hash TEXT NOT NULL DEFAULT '',
    original_groups JSONB NOT NULL DEFAULT '[]'::jsonb,
    last_run_id BIGINT,
    message TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_account_quality_quarantine_due
    ON account_quality_policies(next_run_at) WHERE enabled AND phase='quarantined';
ALTER TABLE account_quality_runs ADD COLUMN IF NOT EXISTS policy_revision BIGINT NOT NULL DEFAULT 0;
ALTER TABLE account_quality_runs ADD COLUMN IF NOT EXISTS quarantine_cycle BIGINT NOT NULL DEFAULT 0;
