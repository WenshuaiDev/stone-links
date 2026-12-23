-- +goose Up
-- Files have one physical owner, the upload. Publication makes its immutable
-- chunks reachable through a version; it does not copy or move the bytes.
CREATE TABLE device_material_uploads (
    id uuid PRIMARY KEY,
    model_id uuid NOT NULL REFERENCES device_models(id),
    actor_id uuid NOT NULL,
    session_digest text NOT NULL, source_digest text NOT NULL,
    model_version bigint NOT NULL CHECK (model_version > 0), catalog_stamp text NOT NULL,
    asset_id uuid, revision_id uuid, asset_version bigint,
    file_name text NOT NULL CHECK (length(file_name) BETWEEN 1 AND 255),
    media_type text NOT NULL,
    size_bytes bigint NOT NULL CHECK (size_bytes BETWEEN 1 AND 20971520),
    sha256 text NOT NULL CHECK (sha256 ~ '^[a-f0-9]{64}$'),
    state text NOT NULL DEFAULT 'RECEIVING' CHECK (state IN
        ('RECEIVING','CHECKING','READY','PUBLISHED','FAILED','CANCELLED','EXPIRED')),
    next_part integer NOT NULL DEFAULT 1 CHECK (next_part>0),
    received_bytes bigint NOT NULL DEFAULT 0 CHECK (received_bytes BETWEEN 0 AND size_bytes),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    expires_at timestamptz NOT NULL DEFAULT clock_timestamp()+interval '30 minutes',
    claimed_at timestamptz, checked_at timestamptz, worker_peak_kib int CHECK (worker_peak_kib BETWEEN 1 AND 524288), reason_code text, cleaned_at timestamptz,
    UNIQUE (model_id,id),
    CHECK (num_nonnulls(asset_id,revision_id,asset_version) IN (0,3)),
    CHECK (state IN ('RECEIVING','FAILED','CANCELLED','EXPIRED') OR received_bytes=size_bytes)
);
CREATE INDEX device_material_pending ON device_material_uploads (actor_id,expires_at)
    WHERE state IN ('RECEIVING','CHECKING','READY');
CREATE INDEX device_material_queue ON device_material_uploads (created_at) WHERE state='CHECKING';

CREATE TABLE device_material_objects (
    upload_id uuid REFERENCES device_material_uploads(id),
    kind text NOT NULL, page integer NOT NULL,
    sha256 text NOT NULL CHECK (sha256 ~ '^[a-f0-9]{64}$'),
    size_bytes bigint NOT NULL CHECK (size_bytes BETWEEN 1 AND 67108864),
    parts integer NOT NULL CHECK (parts>0),
    width integer, height integer,
    PRIMARY KEY(upload_id,kind,page),
    CHECK ((kind='ORIGINAL' AND page=0 AND width IS NULL AND height IS NULL)
        OR (kind='PREVIEW' AND page BETWEEN 1 AND 300 AND width IS NOT NULL AND height IS NOT NULL
            AND width BETWEEN 1 AND 2048 AND height BETWEEN 1 AND 2048))
);
CREATE TABLE device_material_parts (
    upload_id uuid REFERENCES device_material_uploads(id),
    kind text NOT NULL, page integer NOT NULL,
    part integer NOT NULL CHECK (part>0),
    data bytea NOT NULL CHECK (octet_length(data) BETWEEN 1 AND 131072),
    PRIMARY KEY(upload_id,kind,page,part),
    CHECK ((kind='ORIGINAL' AND page=0) OR (kind='PREVIEW' AND page BETWEEN 1 AND 300))
);

CREATE TABLE device_materials (
    id uuid PRIMARY KEY, model_id uuid NOT NULL REFERENCES device_models(id),
    current_revision_id uuid NOT NULL, version bigint NOT NULL DEFAULT 1 CHECK(version>0),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    deleted_at timestamptz, deleted_by uuid, delete_reason text,
    UNIQUE(model_id,id),
    CHECK (num_nonnulls(deleted_at,deleted_by,delete_reason) IN (0,3)
        AND length(delete_reason) BETWEEN 1 AND 256)
);
CREATE INDEX device_material_active ON device_materials(model_id,updated_at DESC,id) WHERE deleted_at IS NULL;
CREATE TABLE device_material_versions (
    id uuid PRIMARY KEY, model_id uuid NOT NULL, asset_id uuid NOT NULL,
    revision_no integer NOT NULL CHECK (revision_no>0),
    title text NOT NULL CHECK (length(title) BETWEEN 1 AND 150),
    category text NOT NULL CHECK (category IN
        ('IMAGE','MANUAL','SPECIFICATION','INSTALLATION','WIRING','PROTOCOL','SOFTWARE','OTHER')),
    version_label text CHECK (length(version_label) BETWEEN 1 AND 64),
    note text CHECK (length(note) BETWEEN 1 AND 500),
    change_note text CHECK (length(change_note) BETWEEN 1 AND 500),
    changed_fields text[] NOT NULL CHECK (cardinality(changed_fields)>0),
    actor_id uuid NOT NULL, actor_name text NOT NULL,
    operation_id uuid NOT NULL, request_id uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    object_id uuid, external_url text CHECK (length(external_url)<=2048 AND external_url LIKE 'https://%'),
    FOREIGN KEY(model_id,asset_id) REFERENCES device_materials(model_id,id),
    FOREIGN KEY(model_id,object_id) REFERENCES device_material_uploads(model_id,id),
    FOREIGN KEY(actor_id,operation_id) REFERENCES device_operations(actor_id,operation_id),
    UNIQUE(asset_id,revision_no), UNIQUE(asset_id,id), UNIQUE(actor_id,operation_id),
    CHECK (num_nonnulls(object_id,external_url)=1),
    CHECK (category<>'IMAGE' OR object_id IS NOT NULL),
    CHECK (category<>'SOFTWARE' OR external_url IS NOT NULL),
    CHECK (revision_no=1 OR change_note IS NOT NULL)
);
CREATE INDEX device_material_search ON device_material_versions(model_id,category,title,created_at DESC);
CREATE INDEX device_material_content ON device_material_versions(object_id) WHERE object_id IS NOT NULL;
ALTER TABLE device_materials ADD CONSTRAINT device_material_current
    FOREIGN KEY(id,current_revision_id) REFERENCES device_material_versions(asset_id,id) DEFERRABLE INITIALLY DEFERRED;
ALTER TABLE device_material_uploads ADD CONSTRAINT device_material_replacement
    FOREIGN KEY(asset_id,revision_id) REFERENCES device_material_versions(asset_id,id);
CREATE TABLE device_material_collections (
    model_id uuid PRIMARY KEY REFERENCES device_models(id), cover_asset_id uuid, version bigint NOT NULL CHECK (version>1),
    FOREIGN KEY(model_id,cover_asset_id) REFERENCES device_materials(model_id,id)
);
CREATE VIEW device_material_summary AS
    SELECT m.id AS model_id,c.cover_asset_id,coalesce(c.version,1) AS version,
        ARRAY(SELECT DISTINCT v.category FROM device_materials a JOIN device_material_versions v ON v.id=a.current_revision_id
            WHERE a.model_id=m.id AND a.deleted_at IS NULL ORDER BY v.category) AS categories
    FROM device_models m LEFT JOIN device_material_collections c ON c.model_id=m.id WHERE m.deleted_at IS NULL;

CREATE TABLE device_material_deliveries (
    id uuid PRIMARY KEY, ticket_digest text NOT NULL UNIQUE, actor_id uuid NOT NULL, session_digest text NOT NULL,
    action text NOT NULL CHECK(action IN ('device.material.download','device.material.preview')),
    source text NOT NULL, source_device_id uuid REFERENCES devices(id), source_digest text NOT NULL,
    model_id uuid NOT NULL, asset_id uuid NOT NULL, asset_version bigint NOT NULL, revision_id uuid NOT NULL, historical boolean NOT NULL,
    next_part integer NOT NULL DEFAULT 1 CHECK (next_part>0),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(), expires_at timestamptz NOT NULL,
    state text NOT NULL DEFAULT 'ACTIVE' CHECK(state IN ('ACTIVE','CANCELLED','COMPLETED','EXPIRED')),
    FOREIGN KEY(model_id,asset_id) REFERENCES device_materials(model_id,id),
    FOREIGN KEY(asset_id,revision_id) REFERENCES device_material_versions(asset_id,id),
    CHECK ((source='L2' AND source_device_id IS NOT NULL) OR (source='L1' AND source_device_id IS NULL))
);
CREATE INDEX device_material_delivery_expiry ON device_material_deliveries(expires_at) WHERE state='ACTIVE';

-- Bound changes to the same committed module audit as the receipt. The
-- revision and its pointer must agree even when a write is split over SQL statements.
-- +goose StatementBegin
CREATE FUNCTION device_material_commit() RETURNS trigger
LANGUAGE plpgsql SECURITY INVOKER SET search_path FROM CURRENT AS $$
DECLARE
    v device_material_versions%ROWTYPE;
    a device_materials%ROWTYPE;
    u device_material_uploads%ROWTYPE;
BEGIN
    IF TG_TABLE_NAME='device_material_collections' THEN
        IF NEW.cover_asset_id IS NOT NULL AND NOT EXISTS (
            SELECT FROM device_materials m JOIN device_material_versions r ON r.id=m.current_revision_id
            WHERE m.id=NEW.cover_asset_id AND m.model_id=NEW.model_id AND m.deleted_at IS NULL AND r.category='IMAGE')
        THEN RAISE EXCEPTION 'invalid model cover' USING ERRCODE='23514'; END IF;
        IF NOT module_change_audited(NULL,'device.material.manage',NEW.model_id,NEW.version-1,NEW.version)
        AND NOT EXISTS (SELECT FROM device_materials m WHERE m.model_id=NEW.model_id AND m.xmin=pg_current_xact_id()::xid)
        THEN RAISE EXCEPTION 'material collection audit required' USING ERRCODE='23514'; END IF;
        RETURN NULL;
    END IF;
    IF TG_TABLE_NAME='device_material_versions' THEN
        SELECT * INTO STRICT a FROM device_materials WHERE id=NEW.asset_id AND xmin=pg_current_xact_id()::xid;
        IF a.current_revision_id<>NEW.id THEN
            RAISE EXCEPTION 'revision is not current' USING ERRCODE='23514';
        END IF;
        RETURN NULL;
    END IF;
    SELECT * INTO STRICT v FROM device_material_versions WHERE id=NEW.current_revision_id;
    IF TG_OP='UPDATE' AND (OLD.deleted_at IS NOT NULL OR NEW.version<>OLD.version+1) THEN
        RAISE EXCEPTION 'invalid material transition' USING ERRCODE='23514';
    END IF;
    IF NEW.deleted_at IS NOT NULL THEN
        IF TG_OP='INSERT' OR NEW.current_revision_id<>OLD.current_revision_id OR
           NOT module_change_audited(NEW.deleted_by,'device.material.delete',NEW.id,NEW.version-1,NEW.version)
        THEN RAISE EXCEPTION 'material deletion audit required' USING ERRCODE='23514'; END IF;
    ELSIF NEW.version<>v.revision_no OR NOT module_change_audited(v.actor_id,'device.material.manage',NEW.id,NEW.version-1,NEW.version) THEN
        RAISE EXCEPTION 'material publication audit required' USING ERRCODE='23514';
    END IF;
    IF v.object_id IS NOT NULL THEN
        SELECT * INTO STRICT u FROM device_material_uploads WHERE id=v.object_id;
        IF u.state<>'PUBLISHED' OR NOT EXISTS(SELECT FROM device_material_objects o WHERE o.upload_id=u.id AND o.kind='ORIGINAL')
          OR (v.category='IMAGE' AND (u.media_type NOT LIKE 'image/%' OR NOT EXISTS(
                SELECT FROM device_material_objects o WHERE o.upload_id=u.id AND o.kind='PREVIEW')))
        THEN RAISE EXCEPTION 'unverified material' USING ERRCODE='23514'; END IF;
    END IF;
    IF EXISTS(SELECT FROM device_material_collections c WHERE c.cover_asset_id=NEW.id)
       AND (NEW.deleted_at IS NOT NULL OR v.category<>'IMAGE') THEN
       RAISE EXCEPTION 'invalid material cover' USING ERRCODE='23514';
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
REVOKE EXECUTE ON FUNCTION device_material_commit() FROM PUBLIC;
CREATE CONSTRAINT TRIGGER device_material_audit AFTER INSERT OR UPDATE ON device_materials
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN(current_user='stone_app') EXECUTE FUNCTION device_material_commit();
CREATE CONSTRAINT TRIGGER device_revision_audit AFTER INSERT ON device_material_versions
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN(current_user='stone_app') EXECUTE FUNCTION device_material_commit();
CREATE CONSTRAINT TRIGGER device_cover_audit AFTER INSERT OR UPDATE ON device_material_collections
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN(current_user='stone_app') EXECUTE FUNCTION device_material_commit();

-- +goose StatementBegin
CREATE FUNCTION device_material_immutable() RETURNS trigger
LANGUAGE plpgsql SECURITY INVOKER SET search_path FROM CURRENT AS $$
BEGIN
    IF TG_TABLE_NAME='device_material_uploads' THEN
        IF OLD.state IN ('PUBLISHED','FAILED','CANCELLED','EXPIRED')
           OR (OLD.state='RECEIVING' AND NEW.state NOT IN ('RECEIVING','CHECKING','CANCELLED','EXPIRED'))
           OR (OLD.state='CHECKING' AND NEW.state NOT IN ('CHECKING','READY','FAILED','CANCELLED','EXPIRED'))
           OR (OLD.state='READY' AND NEW.state NOT IN ('PUBLISHED','CANCELLED','EXPIRED')) THEN
            RAISE EXCEPTION 'invalid upload transition' USING ERRCODE='23514';
        END IF;
    ELSIF NOT EXISTS (SELECT FROM device_material_uploads u WHERE u.id=NEW.upload_id
                     AND ((TG_TABLE_NAME='device_material_parts' AND NEW.kind='ORIGINAL' AND u.state='RECEIVING')
                       OR (u.state='CHECKING' AND (TG_TABLE_NAME='device_material_objects' OR NEW.kind='PREVIEW')))) THEN
        RAISE EXCEPTION 'immutable material content' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
REVOKE EXECUTE ON FUNCTION device_material_immutable() FROM PUBLIC;
CREATE TRIGGER device_upload_transition BEFORE UPDATE ON device_material_uploads
    FOR EACH ROW WHEN(current_user='stone_app') EXECUTE FUNCTION device_material_immutable();
CREATE TRIGGER device_part_immutable BEFORE INSERT ON device_material_parts FOR EACH ROW EXECUTE FUNCTION device_material_immutable();
CREATE TRIGGER device_object_immutable BEFORE INSERT ON device_material_objects FOR EACH ROW EXECUTE FUNCTION device_material_immutable();

-- The runtime role can invoke only this bounded janitor, never delete an
-- arbitrary chunk or modify a published revision. Terminal rows are receipts.
-- +goose StatementBegin
CREATE FUNCTION device_clean_materials() RETURNS bigint
LANGUAGE plpgsql SECURITY DEFINER SET search_path FROM CURRENT AS $$
DECLARE
    ids uuid[];
BEGIN
    UPDATE device_material_deliveries SET state='EXPIRED' WHERE state='ACTIVE' AND expires_at<=clock_timestamp();
    UPDATE device_material_uploads SET state='EXPIRED',reason_code='TASK_EXPIRED'
        WHERE state IN ('RECEIVING','READY','CHECKING') AND expires_at<=clock_timestamp();
    SELECT array_agg(id) INTO ids FROM (SELECT id FROM device_material_uploads
        WHERE state IN ('EXPIRED','FAILED','CANCELLED') AND cleaned_at IS NULL
        AND NOT EXISTS (SELECT FROM device_material_versions WHERE object_id=device_material_uploads.id)
        ORDER BY expires_at LIMIT 20 FOR UPDATE SKIP LOCKED) AS pending;
    DELETE FROM device_material_parts WHERE upload_id=ANY(ids);
    DELETE FROM device_material_objects WHERE upload_id=ANY(ids);
    UPDATE device_material_uploads SET cleaned_at=clock_timestamp() WHERE id=ANY(ids);
    RETURN coalesce(cardinality(ids),0);
END $$;
-- +goose StatementEnd
REVOKE EXECUTE ON FUNCTION device_clean_materials() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION device_clean_materials() TO stone_app;
GRANT SELECT ON device_material_summary TO stone_app;
GRANT SELECT,INSERT ON device_material_uploads,device_material_parts,device_material_objects,device_materials,
    device_material_versions,device_material_collections,device_material_deliveries TO stone_app;
GRANT UPDATE (state,next_part,received_bytes,claimed_at,checked_at,worker_peak_kib,reason_code) ON device_material_uploads TO stone_app;
GRANT UPDATE (version,current_revision_id,updated_at,deleted_at,deleted_by,delete_reason) ON device_materials TO stone_app;
GRANT UPDATE (cover_asset_id,version) ON device_material_collections TO stone_app;
GRANT UPDATE (state,next_part) ON device_material_deliveries TO stone_app;

-- +goose Down
DROP VIEW device_material_summary;
DROP FUNCTION device_clean_materials();
ALTER TABLE device_material_uploads DROP CONSTRAINT device_material_replacement;
ALTER TABLE device_materials DROP CONSTRAINT device_material_current;
DROP TABLE device_material_deliveries,device_material_collections,device_material_versions,device_materials,
    device_material_parts,device_material_objects,device_material_uploads;
DROP FUNCTION device_material_commit();
DROP FUNCTION device_material_immutable();
