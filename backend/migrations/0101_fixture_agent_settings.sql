INSERT INTO settings (key, value) VALUES
    ('fixture_autonomy', '2'::jsonb),
    ('fixture_refresh_budget', '{"hour":"","count":0}'::jsonb)
ON CONFLICT (key) DO NOTHING;
