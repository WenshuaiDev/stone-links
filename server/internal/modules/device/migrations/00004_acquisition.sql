-- +goose Up
-- Point ranges make equality on UUIDs and bytewise keys usable alongside
-- time overlap in GiST without installing anything in a shared schema.
CREATE TYPE device_uuid_point AS RANGE (subtype=uuid);
CREATE TYPE device_key_point AS RANGE (subtype=text,collation="C");

CREATE TABLE device_standards (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    code text NOT NULL CHECK(code COLLATE "C" ~ '^[a-z][a-z0-9_]{0,63}$'),
    name text NOT NULL CHECK(length(btrim(name)) BETWEEN 1 AND 80),
    value_type text NOT NULL CHECK(value_type IN ('INTEGER','DECIMAL','BOOLEAN','TEXT')),
    quantity text DEFAULT '', unit text DEFAULT '',
    enabled boolean NOT NULL DEFAULT false,
    version bigint NOT NULL DEFAULT 1 CHECK(version>0),
    data jsonb NOT NULL CHECK(jsonb_typeof(data)='object'),
    first_used_at timestamptz, semantic_change xid8, deleted_at timestamptz,
    created_by uuid NOT NULL, created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_by uuid NOT NULL, updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK((value_type IN ('INTEGER','DECIMAL') AND length(btrim(coalesce(quantity,''))) BETWEEN 1 AND 64
        AND length(btrim(coalesce(unit,''))) BETWEEN 1 AND 24)
        OR (value_type IN ('BOOLEAN','TEXT') AND coalesce(unit,'')='')),
    CHECK(deleted_at IS NULL OR (NOT enabled AND first_used_at IS NULL)),
    CHECK(data->>'code'=code AND data->>'valueType'=value_type
        AND coalesce(data->>'quantity','')=coalesce(quantity,'') AND coalesce(data->>'unit','')=coalesce(unit,'')
        AND jsonb_typeof(data->'natures')='array' AND jsonb_array_length(data->'natures')>0)
);
CREATE UNIQUE INDEX device_standard_code ON device_standards(code) WHERE deleted_at IS NULL;

CREATE TABLE device_capabilities (
    model_id uuid NOT NULL REFERENCES device_models(id),
    revision bigint NOT NULL CHECK(revision>0),
    data jsonb NOT NULL CHECK(jsonb_typeof(data)='object'),
    cleared boolean NOT NULL DEFAULT false,
    is_current boolean NOT NULL DEFAULT true,
    created_by uuid NOT NULL, created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY(model_id,revision)
);
CREATE UNIQUE INDEX device_current_capability ON device_capabilities(model_id) WHERE is_current;
CREATE TABLE device_capability_refs (
    model_id uuid NOT NULL, revision bigint NOT NULL,
    standard_id uuid NOT NULL REFERENCES device_standards(id), standard_version bigint NOT NULL CHECK(standard_version>0),
    PRIMARY KEY(model_id,revision,standard_id),
    FOREIGN KEY(model_id,revision) REFERENCES device_capabilities(model_id,revision)
);
CREATE INDEX device_standard_models ON device_capability_refs(standard_id,model_id,revision);
CREATE TABLE device_acquisition_state (
    device_id uuid PRIMARY KEY REFERENCES devices(id),
    config_revision bigint NOT NULL DEFAULT 0 CHECK(config_revision>=0),
    wiring_revision bigint NOT NULL DEFAULT 0 CHECK(wiring_revision>=0),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE TABLE device_channels (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    device_id uuid NOT NULL REFERENCES devices(id),
    code text NOT NULL CHECK(code COLLATE "C" ~ '^[A-Z0-9][A-Z0-9._-]{0,63}$'),
    parent_id uuid, discriminator text,
    kind text NOT NULL CHECK(kind IN ('PHYSICAL','LOGICAL')),
    purpose text NOT NULL CHECK(purpose IN ('EXTERNAL','INTERNAL','BUILTIN','SHARED')),
    ever_enabled boolean NOT NULL DEFAULT false, deleted_at timestamptz,
    UNIQUE(device_id,id), UNIQUE(device_id,code), UNIQUE(parent_id,discriminator),
    CONSTRAINT device_channel_parent FOREIGN KEY(device_id,parent_id) REFERENCES device_channels(device_id,id),
    CHECK((kind='PHYSICAL' AND parent_id IS NULL AND coalesce(discriminator,'')='')
        OR (kind='LOGICAL' AND parent_id IS NOT NULL AND parent_id<>id AND purpose<>'SHARED'
            AND length(btrim(coalesce(discriminator,''))) BETWEEN 1 AND 64)),
    CHECK(NOT ever_enabled OR deleted_at IS NULL)
);
CREATE TABLE device_channel_versions (
    channel_id uuid NOT NULL REFERENCES device_channels(id),
    version bigint NOT NULL CHECK(version>0), valid_from timestamptz NOT NULL, valid_to timestamptz,
    data jsonb NOT NULL CHECK(jsonb_typeof(data)='object'),
    PRIMARY KEY(channel_id,version),
    CHECK(valid_to>valid_from),
    CONSTRAINT device_channel_timeline EXCLUDE USING gist (
        device_uuid_point(channel_id,channel_id,'[]') WITH &&,tstzrange(valid_from,valid_to,'[)') WITH &&)
);
CREATE INDEX device_channel_time ON device_channel_versions(channel_id,valid_from DESC);
CREATE TABLE device_metrics (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    device_id uuid NOT NULL REFERENCES devices(id),
    channel_id uuid,
    standard_id uuid NOT NULL REFERENCES device_standards(id),
    standard_version bigint NOT NULL CHECK(standard_version>0),
    metric_key text NOT NULL CHECK(metric_key COLLATE "C" ~ '^[a-z][a-z0-9_]{0,63}$'),
    valid_from timestamptz NOT NULL, valid_to timestamptz,
    CONSTRAINT device_metric_channel FOREIGN KEY(device_id,channel_id) REFERENCES device_channels(device_id,id),
    CHECK(valid_to>valid_from),
    CONSTRAINT device_local_metric_timeline EXCLUDE USING gist (
        device_uuid_point(device_id,device_id,'[]') WITH &&,device_key_point(metric_key,metric_key,'[]') WITH &&,
        tstzrange(valid_from,valid_to,'[)') WITH &&) WHERE (channel_id IS NULL),
    CONSTRAINT device_channel_metric_timeline EXCLUDE USING gist (
        device_uuid_point(channel_id,channel_id,'[]') WITH &&,device_key_point(metric_key,metric_key,'[]') WITH &&,
        tstzrange(valid_from,valid_to,'[)') WITH &&) WHERE (channel_id IS NOT NULL)
);
CREATE INDEX device_standard_metrics ON device_metrics(standard_id,device_id,valid_to);
CREATE INDEX device_metric_time ON device_metrics(device_id,channel_id,metric_key,valid_from DESC);
CREATE INDEX device_metric_location ON device_metrics(channel_id,valid_from);
CREATE TABLE device_metric_versions (
    metric_id uuid NOT NULL REFERENCES device_metrics(id),
    version bigint NOT NULL CHECK(version>0), valid_from timestamptz NOT NULL, valid_to timestamptz,
    data jsonb NOT NULL CHECK(jsonb_typeof(data)='object'),
    PRIMARY KEY(metric_id,version),
    CHECK(valid_to>valid_from),
    CONSTRAINT device_metric_timeline EXCLUDE USING gist (
        device_uuid_point(metric_id,metric_id,'[]') WITH &&,tstzrange(valid_from,valid_to,'[)') WITH &&)
);
CREATE INDEX device_metric_version_time ON device_metric_versions(metric_id,valid_from DESC);

CREATE TABLE device_connections (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    device_id uuid NOT NULL REFERENCES devices(id), channel_id uuid NOT NULL,
    peer_id uuid NOT NULL REFERENCES devices(id) CHECK(peer_id<>device_id),
    purpose text NOT NULL CHECK(length(btrim(purpose)) BETWEEN 1 AND 64),
    version bigint NOT NULL DEFAULT 1,
    valid_from timestamptz NOT NULL, valid_to timestamptz,
    data jsonb NOT NULL CHECK(jsonb_typeof(data)='object'), end_data jsonb,
    CONSTRAINT device_connection_channel FOREIGN KEY(device_id,channel_id) REFERENCES device_channels(device_id,id),
    CHECK((version=1 AND valid_to IS NULL AND end_data IS NULL)
        OR (version=2 AND valid_to IS NOT NULL AND end_data IS NOT NULL AND jsonb_typeof(end_data)='object')),
    CHECK(valid_to>valid_from),
    CONSTRAINT device_connection_timeline EXCLUDE USING gist (
        device_uuid_point(channel_id,channel_id,'[]') WITH &&,tstzrange(valid_from,valid_to,'[)') WITH &&),
    CONSTRAINT device_connection_signal EXCLUDE USING gist (
        device_uuid_point(device_id,device_id,'[]') WITH &&,device_uuid_point(peer_id,peer_id,'[]') WITH &&,
        device_key_point(purpose,purpose,'[]') WITH &&,tstzrange(valid_from,valid_to,'[)') WITH &&)
);
CREATE UNIQUE INDEX device_open_connection ON device_connections(channel_id) WHERE valid_to IS NULL;
CREATE INDEX device_connection_time ON device_connections(device_id,valid_from DESC,id DESC);
CREATE INDEX device_connection_channel_time ON device_connections(channel_id,valid_from DESC);
CREATE INDEX device_connection_reverse ON device_connections(peer_id,valid_from DESC,id DESC);

CREATE TABLE device_acquisition_events (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(), actor_id uuid NOT NULL, operation_id uuid NOT NULL,
    actor_name text NOT NULL DEFAULT '未知' CHECK(length(btrim(actor_name))>0),
    request_id uuid NOT NULL, client_request_id uuid NOT NULL, target_id uuid NOT NULL,
    action text NOT NULL CHECK(action IN ('device.standard.manage','device.standard.delete','device.model.manage_capability',
        'device.item.manage_channel','device.item.manage_metric','device.item.manage_connection')),
    version bigint NOT NULL CHECK(version>0),
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(), reason text, row_count int NOT NULL CHECK(row_count>0),
    requirements jsonb NOT NULL DEFAULT '[]'::jsonb CHECK(jsonb_typeof(requirements)='array'),
    UNIQUE(actor_id,operation_id),
    FOREIGN KEY(actor_id,operation_id) REFERENCES device_operations(actor_id,operation_id)
);
CREATE INDEX device_acquisition_history ON device_acquisition_events(target_id,recorded_at DESC,id DESC);
CREATE INDEX device_acquisition_request ON device_acquisition_events(request_id);
CREATE INDEX device_acquisition_operation ON device_acquisition_events(operation_id);
CREATE TABLE device_acquisition_rows (
    event_id uuid NOT NULL REFERENCES device_acquisition_events(id),
    row_number int NOT NULL CHECK(row_number>0),
    channel_id uuid REFERENCES device_channels(id), metric_id uuid REFERENCES device_metrics(id),
    peer_id uuid REFERENCES devices(id), old_peer_id uuid REFERENCES devices(id),
    valid_from timestamptz, data jsonb NOT NULL CHECK(jsonb_typeof(data)='object'),
    PRIMARY KEY(event_id,row_number)
);
CREATE INDEX device_acquisition_channel ON device_acquisition_rows(channel_id,valid_from);
CREATE INDEX device_acquisition_metric ON device_acquisition_rows(metric_id,valid_from);
CREATE INDEX device_acquisition_peer ON device_acquisition_rows(peer_id,valid_from);
CREATE INDEX device_acquisition_old_peer ON device_acquisition_rows(old_peer_id,valid_from);

-- Reuse identical predicates for previews, executable commands and database
-- transitions. Neither device role may delete a reference to bypass a guard.
-- +goose StatementBegin
CREATE FUNCTION device_wired(target uuid) RETURNS boolean LANGUAGE SQL STABLE
RETURN EXISTS(SELECT FROM device_connections WHERE device_id=target AND valid_to IS NULL)
    OR EXISTS(SELECT FROM device_connections WHERE peer_id=target AND valid_to IS NULL);
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION device_acquisition_used(target uuid) RETURNS boolean LANGUAGE SQL STABLE
RETURN EXISTS(SELECT FROM device_channels WHERE device_id=target AND (deleted_at IS NULL OR ever_enabled))
    OR EXISTS(SELECT FROM device_metrics WHERE device_id=target)
    OR EXISTS(SELECT FROM device_connections WHERE device_id=target)
    OR EXISTS(SELECT FROM device_connections WHERE peer_id=target);
-- +goose StatementEnd
REVOKE EXECUTE ON FUNCTION device_wired(uuid),device_acquisition_used(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION device_wired(uuid),device_acquisition_used(uuid) TO stone_app;

-- A reference and a semantic edit serialize on the actual standard. Check
-- both orders even within one transaction. The runtime role cannot clear
-- the lock by removing a capability or retiring a device.
-- +goose StatementBegin
CREATE FUNCTION device_standard_change() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    IF TG_OP='INSERT' THEN
        IF NEW.version<>1 OR NEW.enabled OR NEW.deleted_at IS NOT NULL OR NEW.first_used_at IS NOT NULL THEN
            RAISE EXCEPTION 'invalid standard creation' USING ERRCODE='23514';
        END IF;
        RETURN NEW;
    END IF;
    IF OLD.deleted_at IS NOT NULL OR NEW.version<>OLD.version+1 OR (NEW.deleted_at IS NOT NULL AND OLD.enabled) THEN
        RAISE EXCEPTION 'invalid standard transition' USING ERRCODE='23514';
    END IF;
    IF ROW(NEW.code,NEW.value_type,NEW.unit,NEW.quantity,NEW.data->'natures')
        IS DISTINCT FROM ROW(OLD.code,OLD.value_type,OLD.unit,OLD.quantity,OLD.data->'natures') THEN
        IF OLD.first_used_at IS NOT NULL THEN
            RAISE EXCEPTION 'used standard' USING ERRCODE='23514';
        END IF;
        NEW.semantic_change:=pg_current_xact_id();
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER device_standard_change_guard BEFORE INSERT OR UPDATE OF code,name,value_type,quantity,unit,enabled,version,data,deleted_at,updated_at,updated_by
    ON device_standards FOR EACH ROW EXECUTE FUNCTION device_standard_change();
-- +goose StatementBegin
CREATE FUNCTION device_standard_reference() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path FROM CURRENT AS $$
DECLARE
    s device_standards%ROWTYPE;
    retained boolean := false;
BEGIN
    SELECT * INTO STRICT s FROM device_standards WHERE id=NEW.standard_id FOR UPDATE;
    IF TG_TABLE_NAME='device_capability_refs' THEN
        retained:=EXISTS(SELECT FROM device_capability_refs
            WHERE model_id=NEW.model_id AND revision=NEW.revision-1 AND standard_id=s.id AND standard_version=NEW.standard_version);
    END IF;
    IF s.deleted_at IS NOT NULL OR s.semantic_change=pg_current_xact_id() OR
       (NOT retained AND (NOT s.enabled OR s.version<>NEW.standard_version)) THEN
        RAISE EXCEPTION 'unavailable or changed standard' USING ERRCODE='23514';
    END IF;
    IF s.first_used_at IS NULL THEN
        UPDATE device_standards SET first_used_at=clock_timestamp() WHERE id=s.id;
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER device_capability_reference BEFORE INSERT ON device_capability_refs FOR EACH ROW EXECUTE FUNCTION device_standard_reference();
CREATE TRIGGER device_metric_reference BEFORE INSERT ON device_metrics FOR EACH ROW EXECUTE FUNCTION device_standard_reference();

-- +goose StatementBegin
CREATE FUNCTION device_capability_change() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path FROM CURRENT AS $$
DECLARE
    prior bigint;
BEGIN
    IF TG_TABLE_NAME='device_models' THEN
        IF EXISTS(SELECT FROM device_capabilities WHERE model_id=NEW.id AND is_current AND NOT cleared) THEN
            RAISE EXCEPTION 'model has capabilities' USING ERRCODE='23514';
        END IF;
    ELSE
        PERFORM 1 FROM device_models WHERE id=NEW.model_id AND deleted_at IS NULL FOR UPDATE;
        IF NOT FOUND THEN RAISE EXCEPTION 'missing model' USING ERRCODE='23514'; END IF;
        UPDATE device_capabilities SET is_current=false WHERE model_id=NEW.model_id AND is_current RETURNING revision INTO prior;
        IF NEW.revision<>coalesce(prior,0)+1 OR NOT NEW.is_current THEN
            RAISE EXCEPTION 'invalid capability revision' USING ERRCODE='23514';
        END IF;
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER device_model_capability_guard BEFORE UPDATE OF deleted_at ON device_models
    FOR EACH ROW WHEN (NEW.deleted_at IS NOT NULL) EXECUTE FUNCTION device_capability_change();
CREATE TRIGGER device_capability_revision BEFORE INSERT ON device_capabilities FOR EACH ROW EXECUTE FUNCTION device_capability_change();

-- Close open configuration intervals at the exact retirement instant. The
-- original device transition still owns the event, reason and success audit.
-- +goose StatementBegin
CREATE FUNCTION device_acquisition_lifecycle() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path FROM CURRENT AS $$
DECLARE
    changed boolean;
BEGIN
    IF NEW.deleted_at IS NOT NULL AND device_acquisition_used(NEW.id) THEN
        RAISE EXCEPTION 'device has acquisition references' USING ERRCODE='23514';
    END IF;
    IF NEW.status='RETIRED' AND OLD.status<>'RETIRED' THEN
        IF device_wired(NEW.id) THEN
            RAISE EXCEPTION 'device is wired' USING ERRCODE='23514';
        END IF;
        UPDATE device_channel_versions v SET valid_to=NEW.retired_at
            FROM device_channels c WHERE v.channel_id=c.id AND c.device_id=NEW.id AND v.valid_to IS NULL;
        changed:=FOUND;
        UPDATE device_metric_versions v SET valid_to=NEW.retired_at
            FROM device_metrics m WHERE v.metric_id=m.id AND m.device_id=NEW.id AND v.valid_to IS NULL;
        UPDATE device_metrics SET valid_to=NEW.retired_at WHERE device_id=NEW.id AND valid_to IS NULL;
        IF FOUND OR changed THEN
            UPDATE device_acquisition_state SET config_revision=config_revision+1,updated_at=NEW.retired_at
                WHERE device_id=NEW.id;
        END IF;
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER device_acquisition_transition BEFORE UPDATE OF status,deleted_at ON devices
    FOR EACH ROW EXECUTE FUNCTION device_acquisition_lifecycle();

-- Re-check both physical endpoints under the same locks used for deletion
-- and retirement. Channel and metric identities never move between devices.
-- +goose StatementBegin
CREATE FUNCTION device_location_guard() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
DECLARE
    peer uuid;
    usable boolean;
    parent uuid;
BEGIN
    IF TG_TABLE_NAME='device_connections' THEN peer:=NEW.peer_id; END IF;
    SELECT bool_and(status<>'RETIRED' AND deleted_at IS NULL) AND count(*)=num_nonnulls(NEW.device_id,peer)
    INTO usable FROM (SELECT status,deleted_at FROM devices WHERE id IN (NEW.device_id,peer) ORDER BY id FOR UPDATE) locked;
    IF usable IS NOT TRUE THEN
        RAISE EXCEPTION 'inactive acquisition endpoint' USING ERRCODE='23514';
    END IF;
    IF TG_TABLE_NAME='device_channels' THEN
        IF NEW.parent_id IS NOT NULL AND NOT EXISTS(SELECT FROM device_channels c
           WHERE c.id=NEW.parent_id AND c.device_id=NEW.device_id AND c.purpose='SHARED' AND c.deleted_at IS NULL) THEN
            RAISE EXCEPTION 'invalid shared parent' USING ERRCODE='23514';
        END IF;
        IF TG_OP='UPDATE' AND (OLD.deleted_at IS NOT NULL OR (OLD.ever_enabled AND NOT NEW.ever_enabled)
           OR (NEW.deleted_at IS NOT NULL AND (
                EXISTS(SELECT FROM device_metrics WHERE channel_id=NEW.id)
             OR EXISTS(SELECT FROM device_connections WHERE channel_id=NEW.id)
             OR EXISTS(SELECT FROM device_channels WHERE parent_id=NEW.id AND deleted_at IS NULL)))) THEN
            RAISE EXCEPTION 'used channel' USING ERRCODE='23514';
        END IF;
    ELSIF NEW.channel_id IS NOT NULL THEN
        SELECT c.parent_id INTO parent FROM device_channels c WHERE c.id=NEW.channel_id AND c.device_id=NEW.device_id
            AND c.deleted_at IS NULL AND c.purpose<>'SHARED' AND (peer IS NULL OR c.purpose<>'INTERNAL');
        IF NOT FOUND THEN
            RAISE EXCEPTION 'invalid acquisition position' USING ERRCODE='23514';
        END IF;
        IF NOT EXISTS(SELECT FROM device_channel_versions v
              WHERE v.channel_id=NEW.channel_id AND v.valid_from<=NEW.valid_from AND (v.valid_to IS NULL OR v.valid_to>NEW.valid_from))
          OR (parent IS NOT NULL AND NOT EXISTS(SELECT FROM device_channel_versions v
              WHERE v.channel_id=parent AND v.valid_from<=NEW.valid_from AND (v.valid_to IS NULL OR v.valid_to>NEW.valid_from))) THEN
            RAISE EXCEPTION 'position not effective' USING ERRCODE='23514';
        END IF;
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER device_channel_guard BEFORE INSERT OR UPDATE ON device_channels FOR EACH ROW EXECUTE FUNCTION device_location_guard();
CREATE TRIGGER device_metric_guard BEFORE INSERT ON device_metrics FOR EACH ROW EXECUTE FUNCTION device_location_guard();
CREATE TRIGGER device_connection_guard BEFORE INSERT ON device_connections FOR EACH ROW EXECUTE FUNCTION device_location_guard();

-- +goose StatementBegin
CREATE FUNCTION device_version_guard() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
DECLARE
    prior bigint;
    boundary timestamptz;
    item device_metrics%ROWTYPE;
    snapshot jsonb;
BEGIN
    IF TG_OP='UPDATE' THEN
        IF OLD.valid_to IS NOT NULL OR NEW.valid_to IS NULL OR NEW.valid_to>clock_timestamp() THEN
            RAISE EXCEPTION 'closed or invalid interval' USING ERRCODE='23514';
        END IF;
        RETURN NEW;
    END IF;
    IF NEW.valid_from>clock_timestamp() OR NEW.valid_to IS NOT NULL THEN
        RAISE EXCEPTION 'invalid interval start' USING ERRCODE='23514';
    END IF;
    IF TG_TABLE_NAME='device_channel_versions' THEN
        PERFORM 1 FROM device_channels c JOIN devices d ON d.id=c.device_id
            WHERE c.id=NEW.channel_id AND c.deleted_at IS NULL AND d.status<>'RETIRED' AND d.deleted_at IS NULL;
        IF NOT FOUND THEN RAISE EXCEPTION 'invalid channel' USING ERRCODE='23514'; END IF;
        SELECT version,valid_to INTO prior,boundary FROM device_channel_versions
            WHERE channel_id=NEW.channel_id ORDER BY version DESC LIMIT 1;
    ELSIF TG_TABLE_NAME='device_metric_versions' THEN
        SELECT * INTO STRICT item FROM device_metrics WHERE id=NEW.metric_id AND valid_to IS NULL;
        SELECT version,valid_to INTO prior,boundary FROM device_metric_versions
            WHERE metric_id=NEW.metric_id ORDER BY version DESC LIMIT 1;
        IF prior IS NULL THEN
            SELECT data INTO STRICT snapshot FROM device_standards WHERE id=item.standard_id AND version=item.standard_version;
            IF NEW.valid_from<>item.valid_from THEN
                RAISE EXCEPTION 'invalid first metric instant' USING ERRCODE='23514';
            END IF;
        ELSE
            SELECT data->'standard' INTO STRICT snapshot FROM device_metric_versions
                WHERE metric_id=NEW.metric_id AND version=prior;
        END IF;
        IF (NEW.data#>>'{standard,standardId}')::uuid IS DISTINCT FROM item.standard_id
           OR (NEW.data#>>'{standard,version}')::bigint IS DISTINCT FROM item.standard_version
           OR NEW.data#>>'{definition,metricKey}' IS DISTINCT FROM item.metric_key
           OR NEW.data#>>'{standard,valueType}' IS DISTINCT FROM snapshot->>'valueType'
           OR coalesce(NEW.data#>>'{standard,quantity}','')<>coalesce(snapshot->>'quantity','')
           OR coalesce(NEW.data#>>'{standard,unit}','')<>coalesce(snapshot->>'unit','')
           OR (snapshot->'natures' ? (NEW.data#>>'{definition,nature}')) IS NOT TRUE
           OR (prior IS NOT NULL AND NEW.data#>>'{definition,nature}' IS DISTINCT FROM (
               SELECT data#>>'{definition,nature}' FROM device_metric_versions WHERE metric_id=NEW.metric_id AND version=prior)) THEN
            RAISE EXCEPTION 'invalid metric semantics' USING ERRCODE='23514';
        END IF;
    ELSE
        RETURN NEW;
    END IF;
    IF NEW.version<>coalesce(prior,0)+1 OR (prior IS NOT NULL AND boundary IS DISTINCT FROM NEW.valid_from) THEN
        RAISE EXCEPTION 'non-contiguous acquisition revision' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER device_channel_version_guard BEFORE INSERT OR UPDATE ON device_channel_versions FOR EACH ROW EXECUTE FUNCTION device_version_guard();
CREATE TRIGGER device_metric_version_guard BEFORE INSERT OR UPDATE ON device_metric_versions FOR EACH ROW EXECUTE FUNCTION device_version_guard();
CREATE TRIGGER device_metric_interval_guard BEFORE INSERT OR UPDATE ON device_metrics FOR EACH ROW EXECUTE FUNCTION device_version_guard();
CREATE TRIGGER device_connection_interval_guard BEFORE INSERT OR UPDATE ON device_connections FOR EACH ROW EXECUTE FUNCTION device_version_guard();

-- Defer audit checks until the identity service appends its success event.
-- Business facts cannot be committed without a fresh event in this transaction.
-- +goose StatementBegin
CREATE FUNCTION device_acquisition_audit() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
DECLARE
    target uuid;
    codes text[];
    expected bigint;
    e device_acquisition_events%ROWTYPE;
BEGIN
    IF TG_TABLE_NAME='device_acquisition_events' THEN
        e:=NEW;
        IF e.row_count<>(SELECT count(*) FROM device_acquisition_rows WHERE event_id=e.id)
           OR NOT EXISTS(SELECT FROM device_operations op WHERE op.actor_id=e.actor_id AND op.operation_id=e.operation_id
                AND op.request_id=e.request_id AND op.client_request_id=e.client_request_id
                AND op.target_id=e.target_id AND op.version=e.version AND op.xmin=pg_current_xact_id()::xid)
           OR module_change_audited(e.actor_id,e.action,e.target_id,e.version-1,e.version) IS NOT TRUE THEN
            RAISE EXCEPTION 'missing acquisition detail, receipt or audit' USING ERRCODE='23514';
        END IF;
        RETURN NULL;
    ELSIF TG_TABLE_NAME='device_acquisition_rows' THEN
        IF NOT EXISTS(SELECT FROM device_acquisition_events WHERE id=NEW.event_id AND xmin=pg_current_xact_id()::xid) THEN
            RAISE EXCEPTION 'cannot append to historic acquisition event' USING ERRCODE='23514';
        END IF;
        RETURN NULL;
    ELSIF TG_TABLE_NAME='device_standards' THEN
        target:=NEW.id;
        expected:=NEW.version;
        codes:=ARRAY[CASE WHEN NEW.deleted_at IS NULL THEN 'device.standard.manage' ELSE 'device.standard.delete' END];
    ELSIF TG_TABLE_NAME IN ('device_capabilities','device_capability_refs') THEN
        target:=NEW.model_id;
        expected:=NEW.revision;
        codes:=ARRAY['device.model.manage_capability'];
    ELSIF TG_TABLE_NAME='device_connections' THEN
        target:=NEW.device_id;
        codes:=ARRAY['device.item.manage_connection'];
    ELSIF TG_TABLE_NAME='device_acquisition_state' THEN
        IF NEW.config_revision=0 AND NEW.wiring_revision=0 THEN RETURN NULL; END IF;
        IF TG_OP='UPDATE' AND NOT (
           (NEW.config_revision=OLD.config_revision+1 AND NEW.wiring_revision=OLD.wiring_revision)
           OR (NEW.wiring_revision=OLD.wiring_revision+1 AND NEW.config_revision=OLD.config_revision)) THEN
            RAISE EXCEPTION 'invalid acquisition revision' USING ERRCODE='23514';
        END IF;
        IF EXISTS(SELECT FROM device_connections c JOIN device_acquisition_events ev ON ev.target_id=c.device_id
                 AND ev.action='device.item.manage_connection'
                 WHERE c.peer_id=NEW.device_id AND c.xmin=pg_current_xact_id()::xid AND ev.xmin=pg_current_xact_id()::xid) THEN
            RETURN NULL;
        END IF;
        target:=NEW.device_id;
        codes:=ARRAY['device.item.manage_channel','device.item.manage_metric','device.item.manage_connection'];
    ELSIF TG_TABLE_NAME='device_channels' THEN
        target:=NEW.device_id;
        codes:=ARRAY['device.item.manage_channel'];
    ELSIF TG_TABLE_NAME='device_channel_versions' THEN
        SELECT device_id INTO STRICT target FROM device_channels WHERE id=NEW.channel_id;
        codes:=ARRAY['device.item.manage_channel'];
    ELSE
        IF TG_TABLE_NAME='device_metric_versions' THEN
            SELECT device_id INTO STRICT target FROM device_metrics WHERE id=NEW.metric_id;
        ELSE
            target:=NEW.device_id;
        END IF;
        codes:=ARRAY['device.item.manage_channel','device.item.manage_metric'];
    END IF;
    SELECT * INTO STRICT e FROM device_acquisition_events WHERE target_id=target AND action=ANY(codes)
        AND xmin=pg_current_xact_id()::xid;
    IF expected IS NOT NULL AND e.version<>expected THEN
        RAISE EXCEPTION 'wrong acquisition event revision' USING ERRCODE='23514';
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
REVOKE EXECUTE ON FUNCTION device_acquisition_audit(),device_standard_change(),device_standard_reference(),
    device_capability_change(),device_acquisition_lifecycle(),device_location_guard(),device_version_guard() FROM PUBLIC;
CREATE CONSTRAINT TRIGGER device_standards_audit AFTER INSERT OR UPDATE ON device_standards
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (current_user='stone_app') EXECUTE FUNCTION device_acquisition_audit();
CREATE CONSTRAINT TRIGGER device_capabilities_audit AFTER INSERT OR UPDATE ON device_capabilities
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (current_user='stone_app') EXECUTE FUNCTION device_acquisition_audit();
CREATE CONSTRAINT TRIGGER device_capability_refs_audit AFTER INSERT OR UPDATE ON device_capability_refs
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (current_user='stone_app') EXECUTE FUNCTION device_acquisition_audit();
CREATE CONSTRAINT TRIGGER device_acquisition_state_audit AFTER INSERT OR UPDATE ON device_acquisition_state
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (current_user='stone_app') EXECUTE FUNCTION device_acquisition_audit();
CREATE CONSTRAINT TRIGGER device_channels_audit AFTER INSERT OR UPDATE ON device_channels
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (current_user='stone_app') EXECUTE FUNCTION device_acquisition_audit();
CREATE CONSTRAINT TRIGGER device_channel_versions_audit AFTER INSERT OR UPDATE ON device_channel_versions
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (current_user='stone_app') EXECUTE FUNCTION device_acquisition_audit();
CREATE CONSTRAINT TRIGGER device_metrics_audit AFTER INSERT OR UPDATE ON device_metrics
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (current_user='stone_app') EXECUTE FUNCTION device_acquisition_audit();
CREATE CONSTRAINT TRIGGER device_metric_versions_audit AFTER INSERT OR UPDATE ON device_metric_versions
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (current_user='stone_app') EXECUTE FUNCTION device_acquisition_audit();
CREATE CONSTRAINT TRIGGER device_connections_audit AFTER INSERT OR UPDATE ON device_connections
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (current_user='stone_app') EXECUTE FUNCTION device_acquisition_audit();
CREATE CONSTRAINT TRIGGER device_acquisition_events_audit AFTER INSERT OR UPDATE ON device_acquisition_events
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (current_user='stone_app') EXECUTE FUNCTION device_acquisition_audit();
CREATE CONSTRAINT TRIGGER device_acquisition_rows_audit AFTER INSERT OR UPDATE ON device_acquisition_rows
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (current_user='stone_app') EXECUTE FUNCTION device_acquisition_audit();

CREATE TRIGGER device_status_scope AFTER UPDATE OF status ON devices
    FOR EACH ROW WHEN (current_user='stone_app' AND NEW.status<>OLD.status) EXECUTE FUNCTION device_advance_scope();

-- The event is inserted after all its facts. Check the current transaction's
-- interval boundaries once per command, even for a 100-position generation.
-- A label, remark or display-position edit cannot change scope or eligibility.
-- +goose StatementBegin
CREATE FUNCTION device_configuration_scope_changed(target uuid) RETURNS boolean
LANGUAGE sql STABLE SET search_path FROM CURRENT
RETURN EXISTS (SELECT FROM device_metrics WHERE device_id=target AND xmin=pg_current_xact_id()::xid)
    OR EXISTS (SELECT FROM device_channels c
        LEFT JOIN device_channel_versions head ON head.channel_id=c.id AND head.valid_to IS NULL
        LEFT JOIN device_channel_versions prior ON prior.channel_id=c.id AND prior.version=head.version-1
        WHERE c.device_id=target AND ((c.deleted_at IS NOT NULL AND c.xmin=pg_current_xact_id()::xid)
        OR (head.xmin=pg_current_xact_id()::xid AND (prior.version IS NULL
            OR head.data#>>'{configuration,enabled}' IS DISTINCT FROM prior.data#>>'{configuration,enabled}'
            OR head.data#>>'{configuration,mode}' IS DISTINCT FROM prior.data#>>'{configuration,mode}'))))
    OR EXISTS (SELECT FROM device_metrics m
        JOIN device_metric_versions head ON head.metric_id=m.id AND head.valid_to IS NULL
        JOIN device_metric_versions prior ON prior.metric_id=m.id AND prior.version=head.version-1
        WHERE m.device_id=target AND head.xmin=pg_current_xact_id()::xid
            AND head.data#>>'{definition,enabled}' IS DISTINCT FROM prior.data#>>'{definition,enabled}');
-- +goose StatementEnd
REVOKE EXECUTE ON FUNCTION device_configuration_scope_changed(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION device_configuration_scope_changed(uuid) TO stone_app;
CREATE TRIGGER device_acquisition_scope AFTER INSERT ON device_acquisition_events
    FOR EACH ROW WHEN (current_user='stone_app' AND (NEW.action='device.item.manage_connection'
        OR (NEW.action IN ('device.item.manage_channel','device.item.manage_metric')
            AND device_configuration_scope_changed(NEW.target_id))))
    EXECUTE FUNCTION device_advance_scope();

REVOKE ALL ON device_standards,device_capabilities,device_capability_refs,device_acquisition_state,device_channels,
    device_channel_versions,device_metrics,device_metric_versions,device_connections,device_acquisition_events,
    device_acquisition_rows FROM PUBLIC,stone_app,stone_catalog;
GRANT SELECT ON device_standards,device_capabilities TO stone_app;
GRANT INSERT(id,code,name,value_type,quantity,unit,enabled,version,data,deleted_at,created_by,created_at,updated_by,updated_at)
    ON device_standards TO stone_app;
GRANT UPDATE(code,name,value_type,quantity,unit,enabled,version,data,deleted_at,updated_by,updated_at) ON device_standards TO stone_app;
GRANT INSERT(model_id,revision,data,cleared,created_by,created_at) ON device_capabilities TO stone_app;
GRANT SELECT,INSERT ON device_capability_refs,device_acquisition_state,device_channels,device_channel_versions,
    device_metrics,device_metric_versions,device_connections,device_acquisition_events,device_acquisition_rows TO stone_app;
GRANT UPDATE(config_revision,wiring_revision,updated_at) ON device_acquisition_state TO stone_app;
GRANT UPDATE(ever_enabled,deleted_at) ON device_channels TO stone_app;
GRANT UPDATE(valid_to) ON device_channel_versions,device_metrics,device_metric_versions TO stone_app;
GRANT UPDATE(version,valid_to,end_data) ON device_connections TO stone_app;

-- +goose Down
DROP TRIGGER device_status_scope ON devices;
DROP TRIGGER device_acquisition_transition ON devices;
DROP TRIGGER device_model_capability_guard ON device_models;
DROP TRIGGER device_acquisition_scope ON device_acquisition_events;
DROP FUNCTION device_wired(uuid),device_acquisition_used(uuid),device_configuration_scope_changed(uuid);
DROP TABLE device_acquisition_rows,device_acquisition_events,device_connections,device_metric_versions,device_metrics,
    device_channel_versions,device_channels,device_acquisition_state,device_capability_refs,device_capabilities,device_standards;
DROP FUNCTION device_acquisition_audit(),device_standard_change(),device_standard_reference(),
    device_capability_change(),device_acquisition_lifecycle(),device_location_guard(),device_version_guard();
DROP TYPE device_uuid_point,device_key_point;
