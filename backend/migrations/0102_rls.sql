-- Row Level Security on every application table (Supabase hardening).
-- No policies are defined, so the Supabase anon/authenticated roles (PostgREST) see
-- nothing. The backend connects as the table owner, which bypasses RLS, so the API and
-- worker are unaffected. Safe on plain Postgres too.
ALTER TABLE incidents          ENABLE ROW LEVEL SECURITY;
ALTER TABLE history_events     ENABLE ROW LEVEL SECURITY;
ALTER TABLE verifications      ENABLE ROW LEVEL SECURITY;
ALTER TABLE closures           ENABLE ROW LEVEL SECURITY;
ALTER TABLE outbox             ENABLE ROW LEVEL SECURITY;
ALTER TABLE idempotency_keys   ENABLE ROW LEVEL SECURITY;
ALTER TABLE settings           ENABLE ROW LEVEL SECURITY;
ALTER TABLE worker_heartbeats  ENABLE ROW LEVEL SECURITY;
ALTER TABLE leases             ENABLE ROW LEVEL SECURITY;
ALTER TABLE slo_configs        ENABLE ROW LEVEL SECURITY;
