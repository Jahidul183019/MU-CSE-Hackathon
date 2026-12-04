-- 0001 core schema (owner M1): incidents, append-only decision history, verifications,
-- closures, transactional outbox, idempotency keys, settings and coordination.
-- Migration number ranges: M1 0001-0099, M2 0100-0199, M3 0200-0299 (no file conflicts).

CREATE SEQUENCE incident_seq;

CREATE TABLE incidents (
    id                text PRIMARY KEY,
    seq               bigint      NOT NULL UNIQUE,
    title             text        NOT NULL,
    service           text        NOT NULL,
    route             text        NOT NULL DEFAULT '',
    severity          text        NOT NULL CHECK (severity IN ('SEV-1', 'SEV-2', 'SEV-3', 'UNATTRIBUTED')),
    status            text        NOT NULL CHECK (status IN ('DETECTED', 'ATTRIBUTING', 'ATTRIBUTED', 'NEEDS_REVIEW',
                                      'PLANNING', 'AWAITING_APPROVAL', 'EXECUTING', 'VERIFYING', 'RESOLVED', 'ESCALATED')),
    source            text        NOT NULL CHECK (source IN ('detector', 'manual', 'seed')),
    scenario_id       text        NOT NULL DEFAULT '',
    summary           text        NOT NULL DEFAULT '',
    escalation_reason text        NOT NULL DEFAULT '',
    review_reason     text        NOT NULL DEFAULT '',
    labels            jsonb       NOT NULL DEFAULT '{}'::jsonb,
    reopen_count      int         NOT NULL DEFAULT 0,
    version           int         NOT NULL DEFAULT 1,      -- optimistic locking
    detected_at       timestamptz NOT NULL,
    updated_at        timestamptz NOT NULL
);
CREATE INDEX incidents_status_idx   ON incidents (status, seq DESC);
CREATE INDEX incidents_service_idx  ON incidents (service, seq DESC);
CREATE INDEX incidents_severity_idx ON incidents (severity, seq DESC);

-- Decision history: event type, time, actor/role, affected record, note or before/after.
CREATE TABLE history_events (
    id          bigserial PRIMARY KEY,
    event_type  text        NOT NULL,
    entity_type text        NOT NULL,
    entity_id   text        NOT NULL,
    incident_id text        REFERENCES incidents (id),
    actor_id    text        NOT NULL,
    actor_name  text        NOT NULL DEFAULT '',
    actor_role  text        NOT NULL,
    occurred_at timestamptz NOT NULL,
    note        text        NOT NULL DEFAULT '',
    before      jsonb,
    after       jsonb,
    data        jsonb,
    request_id  text        NOT NULL DEFAULT '',
    instance    text        NOT NULL DEFAULT ''
);
CREATE INDEX history_incident_idx ON history_events (incident_id, id);
CREATE INDEX history_entity_idx   ON history_events (entity_id, id);

-- Append-only: the history can be added to, never edited or deleted (Event Sourcing).
CREATE FUNCTION history_events_append_only() RETURNS trigger
    LANGUAGE plpgsql AS
$$
BEGIN
    RAISE EXCEPTION 'history_events is append-only: % is not allowed', TG_OP;
END;
$$;
CREATE TRIGGER history_events_no_rewrite
    BEFORE UPDATE OR DELETE ON history_events
    FOR EACH ROW EXECUTE FUNCTION history_events_append_only();

CREATE TABLE verifications (
    id               bigserial PRIMARY KEY,
    incident_id      text        NOT NULL REFERENCES incidents (id),
    recovered        boolean     NOT NULL,
    cause_removed    boolean     NOT NULL,
    symptom_resolved boolean     NOT NULL,
    reason           text        NOT NULL DEFAULT '',
    sli_after        double precision,
    recorded_by      text        NOT NULL,
    recorded_name    text        NOT NULL DEFAULT '',
    recorded_role    text        NOT NULL,
    recorded_at      timestamptz NOT NULL
);
CREATE INDEX verifications_incident_idx ON verifications (incident_id, id);

CREATE TABLE closures (
    id                       bigserial PRIMARY KEY,
    incident_id              text             NOT NULL REFERENCES incidents (id),
    closed_by                text             NOT NULL,
    closed_name              text             NOT NULL DEFAULT '',
    closed_role              text             NOT NULL,
    recovery_note            text             NOT NULL,
    budget_consumed_failures bigint           NOT NULL DEFAULT 0,
    budget_consumed_percent  double precision NOT NULL DEFAULT 0,
    closed_at                timestamptz      NOT NULL,
    reopened_at              timestamptz,      -- a reopen marks the closure, never deletes it
    reopen_reason            text             NOT NULL DEFAULT ''
);
CREATE INDEX closures_incident_idx ON closures (incident_id, id);

-- Transactional outbox: written in the same transaction as the state change.
-- Workers claim rows with FOR UPDATE SKIP LOCKED and a lease, so each message is
-- handled by one worker at a time, and an expired lease can be reclaimed.
CREATE TABLE outbox (
    id           bigserial PRIMARY KEY,
    topic        text        NOT NULL,
    msg_key      text        NOT NULL DEFAULT '',
    payload      jsonb       NOT NULL,
    status       text        NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'done', 'dead')),
    attempts     int         NOT NULL DEFAULT 0,
    available_at timestamptz NOT NULL DEFAULT now(),
    claimed_by   text,
    lease_until  timestamptz,
    last_error   text        NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now(),
    processed_at timestamptz
);
CREATE INDEX outbox_ready_idx ON outbox (available_at, id) WHERE status = 'pending';

-- Idempotency keys: UNIQUE across both API instances. Same key and same body replay
-- the stored response. Same key and a different body are refused.
CREATE TABLE idempotency_keys (
    key          text PRIMARY KEY,
    scope        text        NOT NULL,
    request_hash text        NOT NULL,
    state        text        NOT NULL CHECK (state IN ('in_progress', 'completed')),
    status_code  int,
    content_type text        NOT NULL DEFAULT '',
    body         bytea,
    actor_id     text        NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now(),
    completed_at timestamptz
);

-- Runtime settings shared by every process (kill switch, adapters, demo mode).
CREATE TABLE settings (
    key        text PRIMARY KEY,
    value      jsonb       NOT NULL,
    version    bigint      NOT NULL DEFAULT 1,
    updated_by text        NOT NULL DEFAULT 'system',
    updated_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO settings (key, value) VALUES
    ('kill_switch', 'false'::jsonb),
    ('demo_mode', 'false'::jsonb);

-- Coordination: worker liveness and leader leases (one scheduler at a time).
CREATE TABLE worker_heartbeats (
    worker_id  text PRIMARY KEY,
    instance   text        NOT NULL,
    version    text        NOT NULL DEFAULT '',
    started_at timestamptz NOT NULL,
    beat_at    timestamptz NOT NULL
);

CREATE TABLE leases (
    name        text PRIMARY KEY,
    holder      text        NOT NULL,
    lease_until timestamptz NOT NULL,
    acquired_at timestamptz NOT NULL
);
