BEGIN;
CREATE SCHEMA IF NOT EXISTS sample_b;
CREATE TABLE IF NOT EXISTS sample_b.facts(id int PRIMARY KEY CHECK(id=1),revision bigint NOT NULL);
INSERT INTO sample_b.facts VALUES (1,1) ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS sample_b.entries(id text PRIMARY KEY,title text NOT NULL,level text NOT NULL,score numeric(18,6) NOT NULL,attributes jsonb NOT NULL);
INSERT INTO sample_b.entries VALUES
('B1','First','L1',9,'{"color":"red"}'),('B2','Second','L1',10,'{"color":"blue"}'),
('B3','Third','L1',19.5,'{"color":"red"}'),('B4','Fourth','L1',20,'{"color":"red"}'),
('B5','Fifth','L2',12,'{"color":"blue"}'),('B6','Sixth','L2',17,'{"color":"red"}')
ON CONFLICT DO NOTHING;
GRANT USAGE ON SCHEMA sample_b TO stone_app;
GRANT SELECT,UPDATE(revision) ON sample_b.facts TO stone_app;
GRANT SELECT,UPDATE(title) ON sample_b.entries TO stone_app;
COMMIT;
