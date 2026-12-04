-- 0100 SLO configuration (owner M2). One versioned row per service; an edit bumps the
-- version under an optimistic check, so two operators on two API instances cannot
-- overwrite each other. The indicator is recomputed from stored aggregates on read.
CREATE TABLE IF NOT EXISTS slo_configs (
    service    TEXT PRIMARY KEY,
    config     JSONB NOT NULL,
    version    INTEGER NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_by TEXT NOT NULL
);
