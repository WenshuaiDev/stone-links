-- +goose Up
CREATE SEQUENCE device_code_seq AS bigint NO CYCLE;
CREATE TABLE devices (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    device_code text NOT NULL CHECK (device_code COLLATE "C" ~ '^[A-Z0-9][A-Z0-9._-]{0,63}$'),
    name text NOT NULL CHECK (length(btrim(name)) BETWEEN 1 AND 100),
    type_name text NOT NULL CHECK (length(btrim(type_name)) BETWEEN 1 AND 64),
    manufacturer text CHECK (length(manufacturer) BETWEEN 1 AND 128),
    model text CHECK (length(model) BETWEEN 1 AND 100),
    serial_number text CHECK (length(serial_number) BETWEEN 1 AND 128),
    remark text CHECK (length(remark) BETWEEN 1 AND 500),
    manufacturer_key text GENERATED ALWAYS AS (upper(manufacturer COLLATE "C")) STORED,
    serial_key text GENERATED ALWAYS AS (upper(serial_number COLLATE "C")) STORED,
    status text NOT NULL DEFAULT 'PENDING' CHECK (status IN ('PENDING','ENABLED','DISABLED','RETIRED')),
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
CREATE INDEX devices_duplicates ON devices(manufacturer_key,serial_key)
    WHERE deleted_at IS NULL AND manufacturer_key IS NOT NULL AND serial_key IS NOT NULL;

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
    payload bytea, result text NOT NULL, reason_code text, field text,
    request_id uuid, client_request_id uuid, device_id uuid, version bigint,
    PRIMARY KEY(batch_id,item_id), UNIQUE(batch_id,position)
);
CREATE INDEX device_work ON device_batch_items(batch_id,result,position);

REVOKE ALL ON devices,device_groups,device_group_members,device_references,device_events,
   device_scope_state,device_operations,device_batches,device_batch_items FROM PUBLIC,stone_app,stone_catalog;
REVOKE ALL ON SEQUENCE device_code_seq FROM PUBLIC,stone_app,stone_catalog;
GRANT USAGE ON SEQUENCE device_code_seq TO stone_app;
GRANT SELECT,INSERT ON devices,device_groups,device_events,device_operations,device_batches,device_batch_items TO stone_app;
GRANT UPDATE (device_code,name,type_name,manufacturer,model,serial_number,remark,status,first_enabled_at,
   retired_at,retired_by,retired_by_name,retire_reason,retired_groups,updated_by,updated_by_name,updated_at,
   version,membership_version,deleted_by,deleted_at) ON devices TO stone_app;
GRANT UPDATE (name,description,version,member_revision,updated_at,updated_by,deleted_by,deleted_at) ON device_groups TO stone_app;
GRANT SELECT ON device_references TO stone_app;
GRANT SELECT,INSERT,DELETE ON device_group_members TO stone_app;
GRANT SELECT ON device_scope_state TO stone_app;
GRANT UPDATE (target_id,version,outcome) ON device_operations TO stone_app;
GRANT UPDATE (metadata,cursor_id,previous_ids,busy_until,stop_reason) ON device_batches TO stone_app;
GRANT UPDATE (payload,result,reason_code,field,request_id,client_request_id,device_id,version) ON device_batch_items TO stone_app;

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
DROP TABLE device_batch_items,device_batches,device_operations,device_events,device_group_members,
    device_groups,device_references,devices,device_scope_state;
DROP FUNCTION device_require_audit();
DROP FUNCTION device_advance_scope();
DROP FUNCTION device_check_transition();
DROP SEQUENCE device_code_seq;
