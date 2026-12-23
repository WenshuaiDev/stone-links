-- +goose Up
CREATE SEQUENCE device_model_code_seq AS bigint NO CYCLE;
CREATE SEQUENCE device_event_seq AS bigint NO CYCLE;
CREATE TABLE device_tree_root (
    id smallint PRIMARY KEY CHECK(id=1),
    revision bigint NOT NULL CHECK(revision>0)
);
INSERT INTO device_tree_root VALUES(1,1);

CREATE TABLE device_types (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    parent_id uuid REFERENCES device_types(id) CHECK (parent_id<>id),
    name text NOT NULL CHECK(length(btrim(name))>=1 AND length(btrim(name))<=64 AND position('/' in name)=0),
    name_key text GENERATED ALWAYS AS (upper(btrim(name) COLLATE "C")) STORED,
    description text CHECK(length(description) BETWEEN 1 AND 500),
    sort_order int NOT NULL DEFAULT 1000 CHECK(sort_order BETWEEN 1 AND 999999),
    enabled boolean NOT NULL DEFAULT true,
    version bigint NOT NULL DEFAULT 1 CHECK(version>0),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    created_by uuid NOT NULL, updated_by uuid NOT NULL,
    deleted_at timestamptz, deleted_by uuid,
    CHECK((deleted_at IS NULL)=(deleted_by IS NULL))
);
CREATE UNIQUE INDEX device_type_siblings ON device_types(parent_id,name_key)
    NULLS NOT DISTINCT WHERE deleted_at IS NULL;
CREATE INDEX device_type_children ON device_types(parent_id,sort_order,name,id) WHERE deleted_at IS NULL;
CREATE TABLE device_type_paths (
    ancestor_id uuid NOT NULL REFERENCES device_types(id),
    descendant_id uuid NOT NULL REFERENCES device_types(id),
    depth smallint NOT NULL CHECK(depth>=0 AND depth<=11 AND (depth=0)=(ancestor_id=descendant_id)),
    PRIMARY KEY(ancestor_id,descendant_id), UNIQUE(descendant_id,depth)
);

-- Keep all internal subtree edges; only the old external ancestors are replaced.
-- +goose StatementBegin
CREATE FUNCTION device_refresh_path() RETURNS trigger LANGUAGE plpgsql
SECURITY DEFINER SET search_path FROM CURRENT AS $$
BEGIN
    IF TG_OP='UPDATE' THEN
        IF OLD.deleted_at IS NOT NULL THEN
            RAISE EXCEPTION 'deleted type' USING ERRCODE='23514';
        END IF;
        IF NEW.deleted_at IS NULL AND NEW.parent_id IS NOT DISTINCT FROM OLD.parent_id THEN RETURN NULL; END IF;
        IF EXISTS(SELECT FROM device_type_paths WHERE ancestor_id=NEW.id AND descendant_id=NEW.parent_id) OR
           (NEW.deleted_at IS NOT NULL AND EXISTS(SELECT FROM device_types WHERE parent_id=NEW.id AND deleted_at IS NULL)) THEN
            RAISE EXCEPTION 'invalid type move or deletion' USING ERRCODE='23514';
        END IF;
        DELETE FROM device_type_paths p USING device_type_paths old_up, device_type_paths down
          WHERE old_up.descendant_id=NEW.id AND old_up.depth>0 AND down.ancestor_id=NEW.id
            AND p.ancestor_id=old_up.ancestor_id AND p.descendant_id=down.descendant_id;
    ELSE
        INSERT INTO device_type_paths VALUES(NEW.id,NEW.id,0);
    END IF;
    IF NEW.deleted_at IS NOT NULL THEN
        DELETE FROM device_type_paths WHERE descendant_id=NEW.id;
    ELSIF NEW.parent_id IS NOT NULL THEN
        INSERT INTO device_type_paths(ancestor_id,descendant_id,depth)
          SELECT a.ancestor_id,d.descendant_id,a.depth+d.depth+1
          FROM device_type_paths a CROSS JOIN device_type_paths d
          WHERE a.descendant_id=NEW.parent_id AND d.ancestor_id=NEW.id;
        IF NOT FOUND THEN RAISE EXCEPTION 'missing parent path' USING ERRCODE='23514'; END IF;
    END IF;
    IF NEW.parent_id IS NULL OR (TG_OP='UPDATE' AND OLD.parent_id IS NULL) THEN
        UPDATE device_tree_root SET revision=revision+1 WHERE id=1;
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION device_refresh_path() FROM PUBLIC;
CREATE TRIGGER device_type_path_change AFTER INSERT OR UPDATE OF parent_id,deleted_at ON device_types
    FOR EACH ROW EXECUTE FUNCTION device_refresh_path();

CREATE TABLE device_models (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    code text NOT NULL CHECK(code COLLATE "C" ~ '^[A-Z0-9][A-Z0-9._-]{0,63}$'),
    identity_changed_in xid8,
    name text NOT NULL CHECK(length(btrim(name)) BETWEEN 1 AND 100),
    type_id uuid NOT NULL REFERENCES device_types(id),
    manufacturer text CHECK(length(btrim(manufacturer)) BETWEEN 1 AND 128),
    vendor_model text CHECK(length(btrim(vendor_model)) BETWEEN 1 AND 100),
    hardware_version text CHECK(length(btrim(hardware_version)) BETWEEN 1 AND 64),
    manufacturer_key text GENERATED ALWAYS AS (upper(btrim(manufacturer) COLLATE "C")) STORED,
    vendor_model_key text GENERATED ALWAYS AS (upper(btrim(vendor_model) COLLATE "C")) STORED,
    description text CHECK(length(description) BETWEEN 1 AND 2000),
    specification text CHECK(length(specification) BETWEEN 1 AND 4000),
    status text NOT NULL DEFAULT 'PENDING' CHECK(status IN ('PENDING','ENABLED','DISABLED')),
    version bigint NOT NULL DEFAULT 1 CHECK(version>0),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    created_by uuid NOT NULL, updated_by uuid NOT NULL,
    deleted_at timestamptz, deleted_by uuid,
    CHECK(status='PENDING' OR (manufacturer IS NOT NULL AND vendor_model IS NOT NULL)),
    CHECK((deleted_at IS NULL)=(deleted_by IS NULL))
);
CREATE UNIQUE INDEX device_model_code ON device_models(code) WHERE deleted_at IS NULL;
CREATE INDEX device_model_identity ON device_models(manufacturer_key,vendor_model_key) WHERE deleted_at IS NULL;
CREATE INDEX device_model_type ON device_models(type_id,status,updated_at DESC,id) WHERE deleted_at IS NULL;
CREATE INDEX device_model_recent ON device_models(updated_at DESC,id) WHERE deleted_at IS NULL;
CREATE TABLE device_model_references (
    model_id uuid NOT NULL REFERENCES device_models(id), source text NOT NULL, PRIMARY KEY(model_id,source)
);

-- Split may temporarily turn an occupied leaf into a parent. Check the final state.
-- +goose StatementBegin
CREATE FUNCTION device_check_model_leaf() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
DECLARE target uuid;
BEGIN
    IF TG_TABLE_NAME='device_models' THEN
        target:=NEW.type_id;
    ELSE
        target:=CASE WHEN NEW.deleted_at IS NOT NULL THEN NEW.id ELSE NEW.parent_id END;
    END IF;
    IF target IS NOT NULL AND EXISTS(SELECT FROM device_models WHERE type_id=target AND deleted_at IS NULL)
      AND (EXISTS(SELECT FROM device_types WHERE parent_id=target AND deleted_at IS NULL)
       OR NOT EXISTS(SELECT FROM device_types WHERE id=target AND deleted_at IS NULL)) THEN
        RAISE EXCEPTION 'model requires live leaf' USING ERRCODE='23514';
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION device_check_model_leaf() FROM PUBLIC;
CREATE CONSTRAINT TRIGGER device_type_leaf AFTER INSERT OR UPDATE OF parent_id,deleted_at ON device_types
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION device_check_model_leaf();
CREATE CONSTRAINT TRIGGER device_model_leaf AFTER INSERT OR UPDATE OF type_id ON device_models
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION device_check_model_leaf();

CREATE VIEW device_type_view AS
 SELECT t.*,f.*, NOT EXISTS(SELECT FROM device_types c WHERE c.parent_id=t.id AND c.deleted_at IS NULL) AS leaf
 FROM device_types t CROSS JOIN LATERAL (
    SELECT array_agg(a.id ORDER BY p.depth DESC) AS path_ids,
           array_agg(a.name ORDER BY p.depth DESC) AS path_names,
           bool_and(a.enabled) AS available,
           (array_agg(a.id ORDER BY p.depth) FILTER(WHERE NOT a.enabled))[1] AS blocked_by,
           max(a.updated_at) AS path_updated_at,
           encode(sha256(convert_to(string_agg(a.id::text||':'||a.version::text,',' ORDER BY p.depth),'UTF8')),'hex') AS tree_stamp
    FROM device_type_paths p JOIN device_types a ON a.id=p.ancestor_id
    WHERE p.descendant_id=t.id
 ) f WHERE t.deleted_at IS NULL;
CREATE VIEW device_model_view AS
 SELECT m.*,t.path_ids,t.path_names,t.tree_stamp,t.blocked_by,t.available AS type_available,t.leaf,
        (m.status='ENABLED' AND t.available AND t.leaf) AS available,
        greatest(m.updated_at,t.path_updated_at) AS catalog_updated_at,
        encode(sha256(convert_to(m.id::text||':'||m.version::text||':'||t.tree_stamp,'UTF8')),'hex') AS catalog_stamp
 FROM device_models m JOIN device_type_view t ON t.id=m.type_id WHERE m.deleted_at IS NULL;

CREATE TABLE device_catalog_events (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    seq bigint NOT NULL DEFAULT nextval('device_event_seq') UNIQUE,
    type_id uuid REFERENCES device_types(id), model_id uuid REFERENCES device_models(id),
    parent_id uuid REFERENCES device_catalog_events(id),
    event_type text NOT NULL CHECK(event_type IN ('CREATE','UPDATE','MOVE','ENABLE','DISABLE','DELETE','SPLIT','CORRECT','CLASSIFY')),
    changes jsonb NOT NULL CHECK(jsonb_typeof(changes)='array'),
    actor_id uuid NOT NULL, actor_name text NOT NULL,
    reason text CHECK(length(reason) BETWEEN 1 AND 256),
    occurred_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    request_id uuid NOT NULL, operation_id uuid NOT NULL, client_request_id uuid NOT NULL,
    version bigint NOT NULL CHECK(version>0),
    batch_id uuid, item_id uuid UNIQUE,
    child_key text,
    CHECK(num_nonnulls(type_id,model_id)=1),
    CHECK((batch_id IS NULL)=(item_id IS NULL))
);
CREATE INDEX device_type_history ON device_catalog_events(type_id,occurred_at DESC,id) WHERE type_id IS NOT NULL;
CREATE INDEX device_model_history ON device_catalog_events(model_id,occurred_at DESC,id) WHERE model_id IS NOT NULL;
CREATE INDEX device_catalog_parent ON device_catalog_events(parent_id) WHERE parent_id IS NOT NULL;
CREATE INDEX device_catalog_operation ON device_catalog_events(actor_id,operation_id);
CREATE TABLE device_catalog_impacts (
    suffix text[] NOT NULL DEFAULT '{}',
    event_id uuid NOT NULL REFERENCES device_catalog_events(id),
    type_id uuid REFERENCES device_types(id),
    model_id uuid REFERENCES device_models(id),
    CHECK(num_nonnulls(type_id,model_id)=1), UNIQUE NULLS NOT DISTINCT (event_id,type_id,model_id)
);
CREATE INDEX device_type_impacts ON device_catalog_impacts(type_id,event_id) WHERE type_id IS NOT NULL;
CREATE INDEX device_model_impacts ON device_catalog_impacts(model_id,event_id) WHERE model_id IS NOT NULL;

-- Draft payloads share the operation transaction, but never represent live nodes.
CREATE TABLE device_split_drafts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(), actor_id uuid NOT NULL, session_digest text NOT NULL,
    tree_input bytea NOT NULL, model_count int NOT NULL CHECK(model_count>0), collection_stamp text NOT NULL,
    source_digest text NOT NULL, expires_at timestamptz NOT NULL, consumed boolean NOT NULL DEFAULT false
);
CREATE INDEX device_split_expiry ON device_split_drafts(expires_at);
CREATE TABLE device_split_parts (
    draft_id uuid NOT NULL REFERENCES device_split_drafts(id) ON DELETE CASCADE,
    part int NOT NULL CHECK(part>0), content bytea NOT NULL, PRIMARY KEY(draft_id,part)
);

-- Verify every catalogue mutation through its immutable operation event.
-- A split has one authoritative audit event, including all child records.
-- +goose StatementBegin
CREATE FUNCTION device_catalog_audit() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
DECLARE
    e device_catalog_events%ROWTYPE;
    action_code text;
BEGIN
    IF TG_OP='UPDATE' AND (NEW.version<>OLD.version+1 OR OLD.deleted_at IS NOT NULL) THEN
        RAISE EXCEPTION 'invalid catalog version' USING ERRCODE='23514';
    END IF;
    IF TG_TABLE_NAME='device_models' THEN
        SELECT * INTO STRICT e FROM device_catalog_events
          WHERE model_id=NEW.id AND actor_id=NEW.updated_by AND version=NEW.version AND xmin=pg_current_xact_id()::xid;
    ELSE
        SELECT * INTO STRICT e FROM device_catalog_events
          WHERE type_id=NEW.id AND actor_id=NEW.updated_by AND version=NEW.version AND xmin=pg_current_xact_id()::xid;
    END IF;
    IF e.parent_id IS NOT NULL THEN
        SELECT * INTO STRICT e FROM device_catalog_events p WHERE p.id=e.parent_id AND p.event_type='SPLIT'
          AND p.actor_id=e.actor_id AND p.operation_id=e.operation_id AND p.xmin=pg_current_xact_id()::xid;
    END IF;
    action_code:=(CASE WHEN e.model_id IS NULL THEN 'device.type.' ELSE 'device.model.' END)||lower(e.event_type);
    IF module_change_audited(e.actor_id,action_code,coalesce(e.model_id,e.type_id),e.version-1,e.version) IS NOT TRUE THEN
        RAISE EXCEPTION 'catalog success audit required' USING ERRCODE='23514';
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION device_catalog_audit() FROM PUBLIC;
CREATE CONSTRAINT TRIGGER device_type_audit AFTER INSERT OR UPDATE ON device_types
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (current_user='stone_app') EXECUTE FUNCTION device_catalog_audit();
CREATE CONSTRAINT TRIGGER device_model_audit AFTER INSERT OR UPDATE ON device_models
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (current_user='stone_app') EXECUTE FUNCTION device_catalog_audit();

REVOKE ALL ON device_tree_root,device_types,device_models,device_type_paths,device_model_references,
 device_type_view,device_model_view,device_catalog_events,device_catalog_impacts,device_split_drafts,device_split_parts
 FROM PUBLIC,stone_app,stone_catalog;
REVOKE ALL ON SEQUENCE device_model_code_seq,device_event_seq FROM PUBLIC,stone_app,stone_catalog;
GRANT USAGE ON SEQUENCE device_model_code_seq,device_event_seq TO stone_app;
GRANT SELECT ON device_tree_root,device_type_paths,device_model_references,device_type_view,device_model_view TO stone_app;
GRANT SELECT,INSERT ON device_types,device_models,device_catalog_events,device_catalog_impacts,device_split_drafts,device_split_parts TO stone_app;
GRANT UPDATE(parent_id,name,description,sort_order,enabled,version,updated_at,updated_by,deleted_at,deleted_by) ON device_types TO stone_app;
GRANT UPDATE(code,name,type_id,manufacturer,vendor_model,hardware_version,description,specification,status,version,updated_at,updated_by,deleted_at,deleted_by) ON device_models TO stone_app;
GRANT UPDATE(expires_at,consumed),DELETE ON device_split_drafts TO stone_app;

CREATE SEQUENCE device_code_seq AS bigint NO CYCLE;
CREATE TABLE devices (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    device_code text NOT NULL CHECK (device_code COLLATE "C" ~ '^[A-Z0-9][A-Z0-9._-]{0,63}$'),
    name text NOT NULL CHECK (length(btrim(name)) BETWEEN 1 AND 100),
    direct_type_id uuid REFERENCES device_types(id),
    direct_manufacturer text CHECK (length(direct_manufacturer) BETWEEN 1 AND 128),
    model_id uuid REFERENCES device_models(id),
    retired_catalog jsonb,
    CHECK (num_nonnulls(direct_type_id,model_id)=1 AND (model_id IS NULL OR direct_manufacturer IS NULL)),
    serial_number text CHECK (length(serial_number) BETWEEN 1 AND 128),
    remark text CHECK (length(remark) BETWEEN 1 AND 500),
    manufacturer_key text GENERATED ALWAYS AS (upper(coalesce(retired_catalog->>'manufacturer',direct_manufacturer) COLLATE "C")) STORED,
    serial_key text GENERATED ALWAYS AS (upper(serial_number COLLATE "C")) STORED,
    status text NOT NULL DEFAULT 'PENDING' CHECK (status IN ('PENDING','ENABLED','DISABLED','RETIRED')),
    CHECK ((status='RETIRED')=(retired_catalog IS NOT NULL) AND
           (retired_catalog IS NULL OR (jsonb_typeof(retired_catalog)='object' AND
            retired_catalog ?& ARRAY['typeId','pathIds','pathNames','stamp','manufacturer']))),
    first_enabled_at timestamptz,
    retired_at timestamptz,
    retired_by uuid,
    retired_by_name text,
    retire_reason text CHECK (length(btrim(retire_reason)) BETWEEN 1 AND 256),
    retired_groups jsonb,
    created_by uuid NOT NULL,
    updated_by uuid NOT NULL,
    created_by_name text NOT NULL DEFAULT '',
    updated_by_name text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    version bigint NOT NULL DEFAULT 1 CHECK (version>0),
    membership_version bigint NOT NULL DEFAULT 1 CHECK (membership_version>0),
    deleted_by uuid, deleted_at timestamptz,
    CHECK ((status='PENDING' AND first_enabled_at IS NULL)
           OR (status IN ('ENABLED','DISABLED') AND first_enabled_at IS NOT NULL)
           OR status='RETIRED'),
    CHECK ((status='RETIRED' AND num_nonnulls(retired_at,retired_by,retire_reason,retired_groups)=4
              AND jsonb_typeof(retired_groups)='array')
           OR (status<>'RETIRED' AND num_nonnulls(retired_at,retired_by,retire_reason,retired_groups)=0)),
    CHECK ((deleted_at IS NULL)=(deleted_by IS NULL) AND (deleted_at IS NULL OR status='PENDING'))
);
CREATE UNIQUE INDEX devices_code ON devices(device_code) WHERE deleted_at IS NULL;
CREATE INDEX devices_created ON devices(created_at DESC,id) WHERE deleted_at IS NULL;
CREATE INDEX devices_owner ON devices(created_by,created_at DESC,id) WHERE deleted_at IS NULL;
CREATE INDEX devices_updated ON devices(updated_at DESC,id) WHERE deleted_at IS NULL;
CREATE INDEX devices_status ON devices(status,created_at DESC,id) WHERE deleted_at IS NULL;
CREATE INDEX devices_direct_duplicates ON devices(manufacturer_key,serial_key)
    WHERE deleted_at IS NULL AND status<>'RETIRED' AND model_id IS NULL;
CREATE INDEX devices_retired_duplicates ON devices(manufacturer_key,serial_key)
    WHERE deleted_at IS NULL AND status='RETIRED';
CREATE INDEX devices_model ON devices(model_id,serial_key) WHERE deleted_at IS NULL;
CREATE INDEX devices_type ON devices(direct_type_id) WHERE deleted_at IS NULL;
CREATE INDEX devices_retired_path ON devices USING gin((retired_catalog->'pathIds')) WHERE status='RETIRED';

-- Resolve identity from one source only. Retired rows never fall back to current labels.
CREATE VIEW device_projection AS
 SELECT d.*,coalesce((d.retired_catalog->>'typeId')::uuid,d.direct_type_id,m.type_id) AS type_id,
        CASE WHEN d.retired_catalog IS NULL THEN t.path_ids ELSE
             ARRAY(SELECT jsonb_array_elements_text(d.retired_catalog->'pathIds')::uuid) END AS path_ids,
        CASE WHEN d.retired_catalog IS NULL THEN t.path_names ELSE
             ARRAY(SELECT jsonb_array_elements_text(d.retired_catalog->'pathNames')) END AS path_names,
        coalesce(d.retired_catalog->>'manufacturer',m.manufacturer,d.direct_manufacturer,'') AS manufacturer,
        coalesce(d.retired_catalog->>'modelCode',m.code,'') AS model_code,
        coalesce(d.retired_catalog->>'modelName',m.name,'') AS model_name,
        coalesce(d.retired_catalog->>'vendorModel',m.vendor_model,'') AS vendor_model,
        coalesce(d.retired_catalog->>'hardwareVersion',m.hardware_version,'') AS hardware_version,
        coalesce(d.retired_catalog->>'stamp',m.catalog_stamp,t.tree_stamp) AS catalog_stamp,
        coalesce((d.retired_catalog->>'updatedAt')::timestamptz,greatest(m.updated_at,t.path_updated_at)) AS catalog_updated_at
 FROM devices d
 LEFT JOIN device_model_view m ON d.retired_catalog IS NULL AND m.id=d.model_id
 LEFT JOIN device_type_view t ON d.retired_catalog IS NULL AND t.id=coalesce(m.type_id,d.direct_type_id);
GRANT SELECT ON device_projection TO stone_app;

-- +goose StatementBegin
CREATE FUNCTION device_check_transition() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.deleted_at IS NOT NULL OR
       (OLD.first_enabled_at IS NOT NULL AND
         (NEW.first_enabled_at IS DISTINCT FROM OLD.first_enabled_at OR NEW.device_code<>OLD.device_code)) OR
       (OLD.status='ENABLED' AND NEW.status NOT IN ('ENABLED','DISABLED')) OR
       (OLD.status='PENDING' AND NEW.status='DISABLED') OR
       (OLD.status='RETIRED' AND (to_jsonb(NEW)-ARRAY['membership_version','manufacturer_key','serial_key'])
           IS DISTINCT FROM (to_jsonb(OLD)-ARRAY['membership_version','manufacturer_key','serial_key']))
    THEN RAISE EXCEPTION 'invalid device state' USING ERRCODE='23514'; END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
REVOKE EXECUTE ON FUNCTION device_check_transition() FROM PUBLIC;
CREATE TRIGGER device_transition BEFORE UPDATE ON devices
    FOR EACH ROW EXECUTE FUNCTION device_check_transition();

CREATE TABLE device_groups (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL CHECK (length(btrim(name)) BETWEEN 1 AND 80),
    normalized_name text GENERATED ALWAYS AS (btrim(name)) STORED,
    description text CHECK (length(description) BETWEEN 1 AND 500),
    version bigint NOT NULL DEFAULT 1 CHECK (version>0),
    member_revision bigint NOT NULL DEFAULT 1 CHECK (member_revision>0),
    created_by uuid NOT NULL, updated_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    deleted_by uuid, deleted_at timestamptz,
    CHECK ((deleted_at IS NULL)=(deleted_by IS NULL))
);
CREATE UNIQUE INDEX device_groups_name ON device_groups(normalized_name) WHERE deleted_at IS NULL;
CREATE INDEX device_groups_created ON device_groups(created_at DESC,id) WHERE deleted_at IS NULL;
CREATE TABLE device_group_members (
    group_id uuid NOT NULL REFERENCES device_groups(id),
    device_id uuid NOT NULL REFERENCES devices(id),
    joined_by uuid NOT NULL, joined_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY(group_id,device_id)
);
CREATE INDEX device_membership ON device_group_members(device_id,group_id);
CREATE TABLE device_references (
    device_id uuid NOT NULL REFERENCES devices(id), source text NOT NULL,
    PRIMARY KEY(device_id,source)
);
CREATE TABLE device_events (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    seq bigint NOT NULL DEFAULT nextval('device_event_seq') UNIQUE,
    catalog_stamp text,
    device_id uuid NOT NULL REFERENCES devices(id), group_id uuid REFERENCES device_groups(id), group_name text,
    event_type text NOT NULL, occurred_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    actor_id uuid NOT NULL, actor_name text NOT NULL, reason text, source text NOT NULL,
    changes jsonb NOT NULL, version bigint NOT NULL, membership_version bigint NOT NULL,
    batch_id uuid, item_id uuid, operation_id uuid NOT NULL, request_id uuid NOT NULL,
    client_request_id uuid NOT NULL,
    -- Only the minimal receipt label and state belong to a successful batch
    -- item. Its committed versions and membership target are already here.
    result_code text, result_name text, result_status text,
    CHECK ((batch_id IS NULL)=(item_id IS NULL)),
    CHECK (CASE WHEN item_id IS NOT NULL AND event_type<>'DELETE'
        THEN num_nonnulls(result_code,result_name,result_status)=3
        ELSE num_nonnulls(result_code,result_name,result_status)=0 END)
);
CREATE INDEX device_history ON device_events(device_id,occurred_at DESC,id);
CREATE INDEX device_group_history ON device_events(group_id,occurred_at DESC,id);
CREATE INDEX device_batch_events ON device_events(batch_id,item_id);
CREATE UNIQUE INDEX device_item_event ON device_events(item_id) WHERE item_id IS NOT NULL;

-- History joins against event order, independent of the current device reference.
CREATE TABLE device_link_intervals (
    device_id uuid NOT NULL REFERENCES devices(id), model_id uuid REFERENCES device_models(id),
    type_id uuid NOT NULL REFERENCES device_types(id),
    started_seq bigint NOT NULL REFERENCES device_events(seq),
    ended_seq bigint REFERENCES device_events(seq) CHECK (ended_seq>started_seq),
    PRIMARY KEY(device_id,started_seq)
);
CREATE UNIQUE INDEX device_link_open ON device_link_intervals(device_id) WHERE ended_seq IS NULL;
CREATE INDEX device_link_models ON device_link_intervals(model_id,started_seq,ended_seq);
CREATE TABLE device_model_first_use (
    model_id uuid PRIMARY KEY REFERENCES device_models(id),
    device_id uuid NOT NULL REFERENCES devices(id), event_id uuid NOT NULL REFERENCES device_events(id),
    first_used_at timestamptz NOT NULL, operation_id uuid NOT NULL
);
REVOKE ALL ON device_model_first_use,device_link_intervals FROM PUBLIC,stone_app,stone_catalog;
GRANT SELECT ON device_model_first_use,device_link_intervals TO stone_app;

-- +goose StatementBegin
CREATE FUNCTION device_link_event() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path FROM CURRENT AS $$
DECLARE
    item devices%ROWTYPE;
    category uuid;
BEGIN
    SELECT * INTO STRICT item FROM devices WHERE id=NEW.device_id;
    IF NEW.event_type IN ('RETIRE','DELETE') THEN
        UPDATE device_link_intervals SET ended_seq=NEW.seq WHERE device_id=item.id AND ended_seq IS NULL;
        RETURN NULL;
    END IF;
    IF NEW.event_type NOT IN ('REGISTER','IMPORT','UPDATE','BIND_MODEL','BATCH_BIND_MODEL','REPLACE_MODEL','UNBIND_MODEL')
        OR EXISTS(SELECT FROM device_link_intervals WHERE device_id=item.id AND ended_seq IS NULL AND
          model_id IS NOT DISTINCT FROM item.model_id AND (model_id IS NOT NULL OR type_id=item.direct_type_id))
    THEN RETURN NULL; END IF;
    category:=item.direct_type_id;
    IF item.model_id IS NOT NULL THEN
        SELECT type_id INTO STRICT category FROM device_models WHERE id=item.model_id AND deleted_at IS NULL FOR SHARE;
        INSERT INTO device_model_first_use VALUES(item.model_id,item.id,NEW.id,NEW.occurred_at,NEW.operation_id)
          ON CONFLICT (model_id) DO NOTHING;
    END IF;
    UPDATE device_link_intervals SET ended_seq=NEW.seq WHERE device_id=item.id AND ended_seq IS NULL;
    INSERT INTO device_link_intervals(device_id,model_id,type_id,started_seq) VALUES(item.id,item.model_id,category,NEW.seq);
    RETURN NULL;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION device_link_event() FROM PUBLIC;
CREATE TRIGGER device_record_link AFTER INSERT ON device_events FOR EACH ROW EXECUTE FUNCTION device_link_event();

-- +goose StatementBegin
CREATE FUNCTION device_first_use_guard() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    IF TG_TABLE_NAME='device_models' THEN
        IF NEW.code<>OLD.code OR NEW.deleted_at IS DISTINCT FROM OLD.deleted_at THEN
            IF EXISTS(SELECT FROM device_model_first_use WHERE model_id=NEW.id)
            THEN RAISE EXCEPTION 'used model identity locked' USING ERRCODE='23514'; END IF;
            NEW.identity_changed_in := pg_current_xact_id();
        END IF;
    ELSIF TG_TABLE_NAME='device_model_first_use' THEN
        IF TG_OP <> 'INSERT' THEN RAISE EXCEPTION 'immutable first use' USING ERRCODE='23514'; END IF;
        -- Check the reverse order too, even with immediate constraints or savepoints.
        IF EXISTS(SELECT FROM device_models WHERE id=NEW.model_id AND
            (identity_changed_in=pg_current_xact_id() OR deleted_at IS NOT NULL))
        THEN RAISE EXCEPTION 'identity changed before first use' USING ERRCODE='23514'; END IF;
    ELSIF NEW.model_id IS NOT NULL AND NOT EXISTS(SELECT FROM device_model_first_use WHERE model_id=NEW.model_id) THEN
        RAISE EXCEPTION 'missing first use' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION device_first_use_guard() FROM PUBLIC;
CREATE TRIGGER device_model_used BEFORE UPDATE OF code,deleted_at ON device_models FOR EACH ROW EXECUTE FUNCTION device_first_use_guard();
CREATE TRIGGER device_first_use_identity AFTER INSERT ON device_model_first_use FOR EACH ROW EXECUTE FUNCTION device_first_use_guard();
CREATE TRIGGER device_first_use_immutable BEFORE UPDATE OR DELETE ON device_model_first_use FOR EACH ROW EXECUTE FUNCTION device_first_use_guard();
CREATE CONSTRAINT TRIGGER device_must_record_use AFTER INSERT OR UPDATE ON devices DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION device_first_use_guard();

CREATE TABLE device_scope_state (
    id smallint PRIMARY KEY CHECK (id=1), revision bigint NOT NULL CHECK (revision>0)
);
INSERT INTO device_scope_state VALUES (1,1);

CREATE TABLE device_operations (
    actor_id uuid NOT NULL, operation_id uuid NOT NULL,
    action text NOT NULL, input_digest text NOT NULL, preview_digest text UNIQUE,
    request_id uuid NOT NULL, client_request_id uuid NOT NULL, batch_id uuid UNIQUE,
    target_id uuid, version bigint, outcome text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    expires_at timestamptz NOT NULL DEFAULT clock_timestamp()+interval '24 hours',
    PRIMARY KEY(actor_id,operation_id)
);
CREATE INDEX device_operation_request ON device_operations(request_id);
CREATE TABLE device_batches (
    batch_id uuid PRIMARY KEY REFERENCES device_operations(batch_id),
    actor_id uuid NOT NULL, operation_id uuid NOT NULL,
    action text NOT NULL, session_digest text NOT NULL,
    confirmed_at timestamptz NOT NULL DEFAULT clock_timestamp(), expires_at timestamptz NOT NULL,
    metadata jsonb, cursor_id uuid, previous_ids uuid[] NOT NULL DEFAULT ARRAY[]::uuid[], busy_until timestamptz, stop_reason text,
    FOREIGN KEY(actor_id,operation_id) REFERENCES device_operations(actor_id,operation_id)
);
CREATE INDEX device_batches_expiration ON device_batches(expires_at) WHERE metadata IS NOT NULL;
CREATE TABLE device_batch_items (
    batch_id uuid NOT NULL REFERENCES device_batches(batch_id), item_id uuid NOT NULL,
    position integer NOT NULL CHECK (position>0), row_number integer,
    same_duplicate_key boolean NOT NULL DEFAULT false, model_result_stamp text,
    payload bytea, result text NOT NULL, reason_code text, field text,
    request_id uuid, client_request_id uuid, device_id uuid, model_id uuid, version bigint,
    PRIMARY KEY(batch_id,item_id), UNIQUE(batch_id,position)
);
CREATE INDEX device_work ON device_batch_items(batch_id,result,position);

REVOKE ALL ON devices,device_groups,device_group_members,device_references,device_events,
   device_scope_state,device_operations,device_batches,device_batch_items FROM PUBLIC,stone_app,stone_catalog;
REVOKE ALL ON SEQUENCE device_code_seq FROM PUBLIC,stone_app,stone_catalog;
GRANT USAGE ON SEQUENCE device_code_seq,device_event_seq TO stone_app;
GRANT SELECT,INSERT ON devices,device_groups,device_events,device_operations,device_batches,device_batch_items TO stone_app;
GRANT UPDATE (device_code,name,direct_type_id,direct_manufacturer,model_id,retired_catalog,serial_number,remark,status,first_enabled_at,
   retired_at,retired_by,retired_by_name,retire_reason,retired_groups,updated_by,updated_by_name,updated_at,
   version,membership_version,deleted_by,deleted_at) ON devices TO stone_app;
GRANT UPDATE (name,description,version,member_revision,updated_at,updated_by,deleted_by,deleted_at) ON device_groups TO stone_app;
GRANT SELECT ON device_references TO stone_app;
GRANT SELECT,INSERT,DELETE ON device_group_members TO stone_app;
GRANT SELECT ON device_scope_state TO stone_app;
GRANT UPDATE (target_id,version,outcome) ON device_operations TO stone_app;
GRANT UPDATE (metadata,cursor_id,previous_ids,busy_until,stop_reason) ON device_batches TO stone_app;
GRANT UPDATE (payload,result,reason_code,field,request_id,client_request_id,device_id,model_id,version,model_result_stamp) ON device_batch_items TO stone_app;

-- Only changes to the device set, membership or group set advance scope.
-- A transfer changes membership_version once. The parallel group counter
-- does not advance the revision again. The installer loads its fixtures
-- separately, without a trigger for every uploaded membership.
-- +goose StatementBegin
CREATE FUNCTION device_advance_scope() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog AS $$
DECLARE
    updated bigint;
BEGIN
    EXECUTE format('UPDATE %I.device_scope_state SET revision=revision+1 WHERE id=1 RETURNING revision',
                   TG_TABLE_SCHEMA) INTO STRICT updated;
    RETURN NULL;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION device_advance_scope() FROM PUBLIC;
CREATE TRIGGER device_link_change AFTER UPDATE OF model_id ON devices
    FOR EACH ROW WHEN (current_user='stone_app' AND OLD.model_id IS DISTINCT FROM NEW.model_id) EXECUTE FUNCTION device_advance_scope();
CREATE TRIGGER device_scope_change AFTER INSERT OR UPDATE OF deleted_at,membership_version ON devices
    FOR EACH ROW WHEN (current_user='stone_app') EXECUTE FUNCTION device_advance_scope();
CREATE TRIGGER group_scope_change AFTER INSERT OR UPDATE OF deleted_at ON device_groups
    FOR EACH ROW WHEN (current_user='stone_app') EXECUTE FUNCTION device_advance_scope();

-- The identity transaction appends the success event after its business
-- callback. Validate at COMMIT through its restricted boolean interface.
-- Installer-owned fixture and migration connections do not run as stone_app.
-- +goose StatementBegin
CREATE FUNCTION device_require_audit() RETURNS trigger
LANGUAGE plpgsql SECURITY INVOKER SET search_path FROM CURRENT AS $$
DECLARE
    action_code text;
    target uuid;
    actor uuid;
    prior bigint;
    following bigint;
    relation_group uuid;
BEGIN
    IF TG_TABLE_NAME='devices' THEN
        target:=NEW.id;
        actor:=NEW.updated_by;
        following:=NEW.version;
        IF TG_OP='INSERT' THEN
            prior:=0;
            action_code:='device.item.create';
            IF module_change_audited(actor,'device.item.import',target,prior,following) THEN RETURN NULL; END IF;
        ELSIF NEW.membership_version<>OLD.membership_version THEN
            IF (to_jsonb(NEW)-'membership_version') IS DISTINCT FROM (to_jsonb(OLD)-'membership_version') THEN
                RAISE EXCEPTION 'mixed device mutation' USING ERRCODE='23514';
            END IF;
            actor:=NULL;
            action_code:='device.membership.manage';
            prior:=OLD.membership_version;
            following:=NEW.membership_version;
        ELSE
            prior:=OLD.version;
            action_code:=CASE
              WHEN NEW.deleted_at IS NOT NULL THEN 'device.item.delete'
              WHEN OLD.model_id IS NULL AND NEW.model_id IS NOT NULL THEN
                CASE WHEN module_change_audited(actor,'device.item.batch_bind_model',target,prior,following)
                     THEN 'device.item.batch_bind_model' ELSE 'device.item.bind_model' END
              WHEN OLD.model_id IS NOT NULL AND NEW.model_id IS NULL THEN 'device.item.unbind_model'
              WHEN NEW.model_id IS DISTINCT FROM OLD.model_id THEN 'device.item.replace_model'
              WHEN NEW.status=OLD.status THEN 'device.item.update'
              WHEN NEW.status='ENABLED' THEN 'device.item.enable'
              WHEN NEW.status='DISABLED' THEN 'device.item.disable'
              WHEN NEW.status='RETIRED' THEN 'device.item.retire'
            END;
        END IF;
    ELSIF TG_TABLE_NAME='device_groups' THEN
        target:=NEW.id;
        actor:=NEW.updated_by;
        following:=NEW.version;
        IF TG_OP='INSERT' THEN
            prior:=0;
            action_code:='device.group.create';
        ELSIF NEW.member_revision<>OLD.member_revision THEN
            IF (to_jsonb(NEW)-'member_revision') IS DISTINCT FROM (to_jsonb(OLD)-'member_revision')
               OR NEW.member_revision<>OLD.member_revision+1 THEN
                RAISE EXCEPTION 'mixed group mutation' USING ERRCODE='23514';
            END IF;
            relation_group:=NEW.id;
        ELSE
            prior:=OLD.version;
            action_code:=CASE WHEN NEW.deleted_at IS NOT NULL THEN 'device.group.delete' ELSE 'device.group.update' END;
        END IF;
    ELSIF TG_TABLE_NAME='device_group_members' THEN
        relation_group:=coalesce(NEW.group_id,OLD.group_id);
        target:=coalesce(NEW.device_id,OLD.device_id);
    ELSIF TG_TABLE_NAME='device_events' THEN
        target:=NEW.device_id;
        actor:=NEW.actor_id;
        following:=NEW.version;
        action_code:=CASE NEW.event_type
          WHEN 'REGISTER' THEN 'device.item.create'
          WHEN 'IMPORT' THEN 'device.item.import'
          WHEN 'UPDATE' THEN 'device.item.update'
          WHEN 'BIND_MODEL' THEN 'device.item.bind_model'
          WHEN 'BATCH_BIND_MODEL' THEN 'device.item.batch_bind_model'
          WHEN 'REPLACE_MODEL' THEN 'device.item.replace_model'
          WHEN 'UNBIND_MODEL' THEN 'device.item.unbind_model'
          WHEN 'FIRST_ENABLE' THEN 'device.item.enable'
          WHEN 'RE_ENABLE' THEN 'device.item.enable'
          WHEN 'DISABLE' THEN 'device.item.disable'
          WHEN 'RETIRE' THEN 'device.item.retire'
          WHEN 'DELETE' THEN 'device.item.delete'
          WHEN 'JOIN' THEN 'device.membership.manage'
          WHEN 'LEAVE' THEN 'device.membership.manage'
        END;
        IF action_code='device.membership.manage' THEN following:=NEW.membership_version; END IF;
        prior:=following-1;
    END IF;
    IF relation_group IS NOT NULL THEN
        -- The group counter and the exact relation share the device event.
        -- Its own deferred check verifies the device, actor and versions.
        IF NOT EXISTS(SELECT FROM device_events e WHERE e.group_id=relation_group
            AND e.xmin=pg_current_xact_id()::xid
            AND ((TG_TABLE_NAME='device_groups' AND e.event_type IN ('JOIN','LEAVE'))
            OR (e.device_id=target AND e.event_type=CASE TG_OP WHEN 'INSERT' THEN 'JOIN' ELSE 'LEAVE' END))) THEN
            RAISE EXCEPTION 'membership event required' USING ERRCODE='23514';
        END IF;
    ELSIF action_code IS NULL OR following<>prior+1 OR
       module_change_audited(actor,action_code,target,prior,following) IS NOT TRUE THEN
        RAISE EXCEPTION 'module success audit required' USING ERRCODE='23514';
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
REVOKE EXECUTE ON FUNCTION device_require_audit() FROM PUBLIC;
CREATE CONSTRAINT TRIGGER device_audit AFTER INSERT OR UPDATE ON devices
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (current_user='stone_app')
    EXECUTE FUNCTION device_require_audit();
CREATE CONSTRAINT TRIGGER group_audit AFTER INSERT OR UPDATE ON device_groups
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (current_user='stone_app')
    EXECUTE FUNCTION device_require_audit();
CREATE CONSTRAINT TRIGGER membership_audit AFTER INSERT OR DELETE ON device_group_members
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (current_user='stone_app')
    EXECUTE FUNCTION device_require_audit();
CREATE CONSTRAINT TRIGGER event_audit AFTER INSERT ON device_events
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (current_user='stone_app')
    EXECUTE FUNCTION device_require_audit();

-- +goose Down
DROP VIEW device_projection;
DROP TABLE device_link_intervals,device_model_first_use;
DROP TRIGGER device_model_used ON device_models;
DROP TABLE device_batch_items,device_batches,device_operations,device_events,device_group_members,
    device_groups,device_references,devices,device_scope_state;
DROP FUNCTION device_require_audit();
DROP FUNCTION device_advance_scope();
DROP FUNCTION device_check_transition();
DROP SEQUENCE device_code_seq;
DROP FUNCTION device_first_use_guard(),device_link_event();
DROP VIEW device_model_view,device_type_view;
DROP TABLE device_split_parts,device_split_drafts,device_catalog_impacts,device_catalog_events,device_model_references,
    device_models,device_type_paths,device_types,device_tree_root;
DROP FUNCTION device_catalog_audit(),device_check_model_leaf(),device_refresh_path();
DROP SEQUENCE device_model_code_seq,device_event_seq;
