-- +goose Up
CREATE TABLE device_export_jobs (
    id uuid PRIMARY KEY,
    actor_id uuid NOT NULL,
    operation_id uuid NOT NULL,
    session_digest text NOT NULL,
    selection_digest text NOT NULL,
    sources_digest text NOT NULL,
    row_count integer NOT NULL CHECK(row_count BETWEEN 1 AND 10000),
    progress integer NOT NULL DEFAULT 0 CHECK(progress BETWEEN 0 AND 100),
    status text NOT NULL CHECK(status IN ('QUEUED','GENERATING','READY','CANCELLED','FAILED','EXPIRED')),
    reason_code text CHECK (reason_code IN ('EXPORT_SCOPE_CHANGED','TASK_EXPIRED','FILE_TOO_LARGE')),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    expires_at timestamptz NOT NULL,
    UNIQUE (actor_id,operation_id),
    FOREIGN KEY (actor_id,operation_id) REFERENCES device_operations(actor_id,operation_id)
);
CREATE INDEX device_export_cleanup ON device_export_jobs(expires_at) WHERE status IN ('QUEUED','GENERATING','READY');
REVOKE ALL ON device_export_jobs,device_db_version FROM PUBLIC,stone_catalog,stone_app;
GRANT SELECT (version_id,is_applied) ON device_db_version TO stone_app,stone_catalog;
GRANT SELECT,INSERT,UPDATE (progress,status,expires_at,reason_code) ON device_export_jobs TO stone_app;

-- +goose Down
DROP TABLE device_export_jobs;
REVOKE SELECT (version_id,is_applied) ON device_db_version FROM stone_app,stone_catalog;
