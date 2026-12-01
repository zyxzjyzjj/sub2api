-- Additive migration; existing connectivity test plans and account credentials are unchanged.
CREATE TABLE IF NOT EXISTS account_quality_plans (
    id BIGSERIAL PRIMARY KEY,
    account_id BIGINT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    spec JSONB NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT false,
    interval_minutes INTEGER NOT NULL DEFAULT 360 CHECK (interval_minutes BETWEEN 5 AND 10080),
    revision BIGINT NOT NULL DEFAULT 1,
    next_run_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_account_quality_plans_account ON account_quality_plans(account_id);
CREATE INDEX IF NOT EXISTS idx_account_quality_plans_due ON account_quality_plans(next_run_at) WHERE enabled;

CREATE TABLE IF NOT EXISTS account_quality_runs (
    id BIGSERIAL PRIMARY KEY,
    account_id BIGINT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    plan_id BIGINT REFERENCES account_quality_plans(id) ON DELETE SET NULL,
    plan_revision BIGINT NOT NULL DEFAULT 0,
    spec JSONB NOT NULL,
    state TEXT NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','running','completed','cancelled','interrupted')),
    result JSONB NOT NULL DEFAULT '{}'::jsonb,
    summary JSONB NOT NULL DEFAULT '{}'::jsonb,
    worker_id TEXT NOT NULL DEFAULT '',
    lease_until TIMESTAMPTZ,
    cancel_requested BOOLEAN NOT NULL DEFAULT false,
    identity_hash TEXT NOT NULL DEFAULT '',
    paused_account BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    started_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_account_quality_one_active ON account_quality_runs(account_id) WHERE state IN ('queued','running');
CREATE INDEX IF NOT EXISTS idx_account_quality_history ON account_quality_runs(account_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_account_quality_queue ON account_quality_runs(id) WHERE state = 'queued';
