CREATE SCHEMA IF NOT EXISTS fixture_apps;
CREATE TABLE IF NOT EXISTS fixture_apps.identities(issuer text NOT NULL, id text NOT NULL,enabled boolean NOT NULL,version bigint NOT NULL,PRIMARY KEY(issuer,id));
INSERT INTO fixture_apps.identities VALUES('partner_one','shared/alpha+%',true,1),('partner_two','shared/alpha+%',true,1),('partner_one','00000000-0000-4000-8000-000000000001',true,1) ON CONFLICT DO NOTHING;
GRANT USAGE ON SCHEMA fixture_apps TO stone_app;
GRANT SELECT ON fixture_apps.identities TO stone_app;
CREATE TABLE IF NOT EXISTS fixture_apps.steps (name text PRIMARY KEY, recorded_at timestamptz NOT NULL DEFAULT clock_timestamp());
CREATE TABLE IF NOT EXISTS fixture_apps.events (actor text NOT NULL, rpc text NOT NULL, action text NOT NULL, recorded_at timestamptz NOT NULL DEFAULT clock_timestamp());
GRANT INSERT, SELECT ON fixture_apps.steps, fixture_apps.events TO stone_app;
