-- 0103 Live telemetry ingest (owner M2). Real clients push metrics, traces, logs and
-- change events per named dataset; batches are stored verbatim and append-only, and
-- assembled into the domain model on read by the ingest adapter.
CREATE TABLE IF NOT EXISTS ingest_datasets (
    id           TEXT PRIMARY KEY,
    title        TEXT NOT NULL DEFAULT '',
    service      TEXT NOT NULL,
    start_at     TIMESTAMPTZ,
    step_seconds INTEGER NOT NULL DEFAULT 60,
    created_by   TEXT NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    version      INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS ingest_batches (
    seq             BIGSERIAL PRIMARY KEY,
    dataset_id      TEXT NOT NULL REFERENCES ingest_datasets(id) ON DELETE CASCADE,
    kind            TEXT NOT NULL CHECK (kind IN ('metrics','traces','logs','changes','bundle')),
    body            JSONB NOT NULL,
    counts          JSONB NOT NULL DEFAULT '{}',
    actor           TEXT NOT NULL,
    idempotency_key TEXT,
    received_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS ingest_batches_idem ON ingest_batches (dataset_id, idempotency_key) WHERE idempotency_key IS NOT NULL;
CREATE INDEX IF NOT EXISTS ingest_batches_dataset ON ingest_batches (dataset_id, seq);

ALTER TABLE ingest_datasets ENABLE ROW LEVEL SECURITY;
ALTER TABLE ingest_batches  ENABLE ROW LEVEL SECURITY;
