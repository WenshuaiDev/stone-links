BEGIN;
CREATE SCHEMA IF NOT EXISTS sample_a;
CREATE TABLE IF NOT EXISTS sample_a.facts(id int PRIMARY KEY CHECK(id=1), revision bigint NOT NULL);
INSERT INTO sample_a.facts VALUES (1,1) ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS sample_a.records(
 id text PRIMARY KEY, name text NOT NULL, category_id text NOT NULL CHECK(category_id IN ('X','Y')),
 owner_id text NOT NULL, status text NOT NULL DEFAULT 'active', created_at timestamptz NOT NULL);
CREATE INDEX IF NOT EXISTS records_category_time ON sample_a.records(category_id,created_at,id);
GRANT USAGE ON SCHEMA sample_a TO stone_app;
GRANT SELECT,UPDATE(revision) ON sample_a.facts TO stone_app;
GRANT SELECT,INSERT,UPDATE,DELETE ON sample_a.records TO stone_app;
COMMIT;
