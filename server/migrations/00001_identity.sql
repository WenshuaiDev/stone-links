-- +goose Up
CREATE TABLE identity_guard (
    id smallint PRIMARY KEY CHECK (id = 1)
);
INSERT INTO identity_guard VALUES (1);

CREATE TABLE users (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    username varchar(32) NOT NULL UNIQUE CHECK (username COLLATE "C" ~ '^[a-z][a-z0-9._-]{2,31}$'),
    display_name varchar(64) NOT NULL CHECK (btrim(display_name) <> ''),
    email varchar(254) NOT NULL DEFAULT '',
    phone varchar(16) NOT NULL DEFAULT '',
    status text NOT NULL CHECK (status IN ('USER_STATUS_ENABLED', 'USER_STATUS_DISABLED')),
    -- Only supported PHC encodings can qualify a maintainer. The last
    -- Base64 character also checks unused bits of the salt and hash. Expand
    -- the allow-list in a migration before introducing new hash parameters.
    password_hash text CONSTRAINT users_password_hash_check CHECK (
        password_hash COLLATE "C" ~ '^[$]argon2id[$]v=19[$]m=19456,t=2,p=1[$][A-Za-z0-9+/]{21}[AQgw][$][A-Za-z0-9+/]{42}[AEIMQUYcgkosw048]$'
    ),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    auth_version bigint NOT NULL DEFAULT 1 CHECK (auth_version > 0),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    last_login_at timestamptz,
    created_by uuid REFERENCES users(id)
);
CREATE INDEX users_order_idx ON users (created_at DESC,id DESC);

CREATE TABLE password_tokens (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES users(id),
    digest bytea NOT NULL UNIQUE CHECK (octet_length(digest) = 32),
    purpose text NOT NULL CHECK (purpose = 'SET_PASSWORD'),
    auth_version bigint NOT NULL CHECK (auth_version > 0),
    issued_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL CHECK (expires_at > issued_at),
    consumed_at timestamptz,
    revoked_at timestamptz,
    CHECK (consumed_at IS NULL OR revoked_at IS NULL),
    CHECK (consumed_at IS NULL OR (consumed_at >= issued_at AND consumed_at < expires_at)),
    CHECK (revoked_at IS NULL OR revoked_at >= issued_at)
);
CREATE UNIQUE INDEX password_tokens_active_idx ON password_tokens (user_id)
    WHERE consumed_at IS NULL AND revoked_at IS NULL;
CREATE INDEX password_tokens_terminal_idx ON password_tokens
    ((least(expires_at,consumed_at,revoked_at)), id);

CREATE TABLE roles (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 code text NOT NULL UNIQUE,
 name text NOT NULL CHECK(length(btrim(name)) BETWEEN 1 AND 64),
 normalized_name text NOT NULL CHECK(btrim(normalized_name)<>''),
 description text NOT NULL DEFAULT '' CHECK(length(description)<=256),
 type text NOT NULL CHECK(type IN ('BUILTIN','CUSTOM')),
 system_managed boolean NOT NULL DEFAULT false CHECK(NOT system_managed OR (type='BUILTIN' AND status='ENABLED')),
 status text NOT NULL CHECK(status IN ('ENABLED','DISABLED','DELETED')),
 version bigint NOT NULL DEFAULT 1 CHECK(version>0),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 created_by uuid REFERENCES users(id), updated_by uuid REFERENCES users(id),
 deleted_at timestamptz,
 CONSTRAINT roles_namespace CHECK((type='BUILTIN' AND status<>'DELETED' AND code NOT LIKE 'custom.%') OR
   (type='CUSTOM' AND code='custom.'||replace(id::text,'-',''))),
 CONSTRAINT roles_deletion CHECK((status='DELETED')=(deleted_at IS NOT NULL))
);
-- A catalog replacement may keep its old display name under a new code.
-- Custom names, including those of deleted roles, remain reserved.
CREATE UNIQUE INDEX roles_name_key ON roles(normalized_name)
 WHERE type='CUSTOM' OR status='ENABLED';
CREATE UNIQUE INDEX roles_single_managed ON roles(system_managed) WHERE system_managed;
CREATE INDEX roles_listing ON roles(status,created_at DESC,id DESC);

CREATE TABLE permissions (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), code text NOT NULL, module text NOT NULL,
 name text NOT NULL CHECK(btrim(name)<>''), description text NOT NULL,
 scope_domain text NOT NULL, scope_required boolean NOT NULL, protect_target boolean NOT NULL,
 full_scope text[] NOT NULL DEFAULT ARRAY[]::text[],
 subject_kinds text[] NOT NULL CHECK(cardinality(subject_kinds)>0 AND subject_kinds <@ ARRAY['USER','APPLICATION']),
 risk_level text NOT NULL CHECK(risk_level IN ('NORMAL','HIGH','PROTECTED')),
 sort_order integer NOT NULL, definition_version integer NOT NULL CHECK(definition_version>0),
 status text NOT NULL CHECK(status IN ('ACTIVE','RETIRED')), definition_digest text NOT NULL CHECK(length(definition_digest)=64),
 CONSTRAINT permissions_namespace CHECK(module=split_part(code,'.',1) AND length(code) BETWEEN 3 AND 128),
 CONSTRAINT permissions_scope CHECK(scope_required=(scope_domain<>'')),
 UNIQUE(id,scope_domain),
 UNIQUE(code,definition_version)
);
-- Keep the original permission (and scope FK) for historical grants.
CREATE UNIQUE INDEX permissions_active ON permissions(code) WHERE status='ACTIVE';

-- Scope semantics are independently versioned. Keep entries on uninstall so
-- a reinstall cannot reinterpret a past grant, even with a newer permission.
CREATE TABLE scope_versions (
 scope_domain text NOT NULL CHECK(scope_domain<>''),
 code text NOT NULL CHECK(length(code) BETWEEN 3 AND 128),
 definition_version integer NOT NULL CHECK(definition_version>0),
 definition_digest text NOT NULL CHECK(length(definition_digest)=64),
 PRIMARY KEY(code,definition_version)
);

CREATE TABLE permission_dependencies (
 permission_id uuid NOT NULL REFERENCES permissions(id),
 requires_permission_id uuid NOT NULL REFERENCES permissions(id),
 PRIMARY KEY(permission_id,requires_permission_id), CHECK(permission_id<>requires_permission_id)
);

CREATE TABLE role_permissions (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), role_id uuid NOT NULL REFERENCES roles(id),
 permission_id uuid NOT NULL REFERENCES permissions(id),assigned_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 introduced_version bigint NOT NULL CHECK(introduced_version>0),
 retired_at timestamptz, assigned_by uuid REFERENCES users(id),
 CHECK(retired_at IS NULL OR retired_at>=assigned_at), UNIQUE(id,role_id,permission_id)
);
CREATE UNIQUE INDEX role_permissions_active ON role_permissions(role_id,permission_id) WHERE retired_at IS NULL;
CREATE INDEX role_permissions_reverse ON role_permissions(permission_id,role_id);

CREATE TABLE grants (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), subject_kind text NOT NULL CHECK(subject_kind IN ('USER','APPLICATION')),
 issuer text NOT NULL CHECK(btrim(issuer)<>''), subject_id text NOT NULL CHECK(length(btrim(subject_id)) BETWEEN 1 AND 128),
 user_id uuid REFERENCES users(id), role_id uuid NOT NULL REFERENCES roles(id),
 accepted_role_version bigint NOT NULL CHECK(accepted_role_version>0),
 status text NOT NULL CHECK(status IN ('ACTIVE','SUSPENDED','REVOKED')),
 valid_from timestamptz NOT NULL DEFAULT clock_timestamp(), valid_until timestamptz,
 version bigint NOT NULL DEFAULT 1 CHECK(version>0),
 remark text NOT NULL CHECK(length(btrim(remark))>0 AND length(remark)<=256),
 revoked_at timestamptz, revoked_by uuid REFERENCES users(id), batch_id uuid,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(), updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 created_by uuid REFERENCES users(id), updated_by uuid REFERENCES users(id),
 UNIQUE(id,role_id),
 system_managed boolean NOT NULL DEFAULT false,
 CONSTRAINT managed_binding CHECK(NOT system_managed OR
    (subject_kind='USER' AND valid_until IS NULL AND status<>'SUSPENDED' AND valid_from<=created_at)),
 CONSTRAINT grants_subject CHECK((subject_kind='USER' AND user_id IS NOT NULL AND user_id::text=subject_id AND issuer='identity') OR
   (subject_kind='APPLICATION' AND user_id IS NULL AND issuer NOT IN ('identity','common','system'))),
 CONSTRAINT grants_interval CHECK(valid_until IS NULL OR valid_until>valid_from),
 CONSTRAINT grants_revocation CHECK((status='REVOKED')=(revoked_at IS NOT NULL) AND (status='REVOKED')=(revoked_by IS NOT NULL))
);
CREATE UNIQUE INDEX grants_single_managed ON grants(system_managed) WHERE system_managed AND status='ACTIVE';
CREATE INDEX grants_user_role ON grants(user_id,role_id) WHERE status<>'REVOKED';
CREATE INDEX grants_subject_state ON grants(subject_kind,issuer,subject_id,status);
CREATE INDEX grants_role_state ON grants(role_id,status);
CREATE INDEX grants_expiry ON grants(valid_until)
 INCLUDE (role_id,accepted_role_version,status,user_id) WHERE valid_until IS NOT NULL;
CREATE INDEX grants_batch ON grants(batch_id);
CREATE INDEX grants_page ON grants(created_at DESC,id DESC);

CREATE TABLE grant_scope_groups (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), grant_id uuid NOT NULL, role_id uuid NOT NULL,
 role_permission_id uuid NOT NULL,permission_id uuid NOT NULL,
 scope_domain text NOT NULL, position integer NOT NULL CHECK(position BETWEEN 1 AND 10),
 CONSTRAINT groups_scoped CHECK(scope_domain<>''),
 CONSTRAINT groups_grant FOREIGN KEY(grant_id,role_id) REFERENCES grants(id,role_id),
 CONSTRAINT groups_generation FOREIGN KEY(role_permission_id,role_id,permission_id) REFERENCES role_permissions(id,role_id,permission_id),
 CONSTRAINT groups_permission FOREIGN KEY(permission_id,scope_domain) REFERENCES permissions(id,scope_domain),
 UNIQUE(grant_id,role_permission_id,position)
);
CREATE INDEX groups_permission_grant ON grant_scope_groups(permission_id,grant_id);

CREATE TABLE grant_scope_conditions (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),group_id uuid NOT NULL REFERENCES grant_scope_groups(id),
 scope_code text NOT NULL CHECK(btrim(scope_code)<>''),scope_version integer NOT NULL CHECK(scope_version>0),
 parameters jsonb NOT NULL CHECK(jsonb_typeof(parameters)='object' AND parameters<>'{}'::jsonb),
 position integer NOT NULL CHECK(position BETWEEN 1 AND 8),
 UNIQUE(group_id,scope_code),UNIQUE(group_id,position)
);
CREATE INDEX conditions_definition ON grant_scope_conditions(scope_code,scope_version);

CREATE TABLE authorization_state (
 id smallint PRIMARY KEY CHECK(id=1), revision bigint NOT NULL CHECK(revision>0),
 browser_min_revision bigint NOT NULL DEFAULT 1 CHECK(browser_min_revision BETWEEN 1 AND revision),
 catalog_digest text NOT NULL CHECK(length(catalog_digest)=64 OR (catalog_digest='' AND revision=1)),
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp()
);

CREATE TABLE audit_logs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    request_id text NOT NULL,
    client_request_id uuid,
    actor_id uuid,
    actor_kind text,
    actor_issuer text,
    actor_reference text CHECK (length(actor_reference) BETWEEN 1 AND 128),
    subject_kind text,
    subject_issuer text,
    subject_id text,
    target_id uuid,
    target_type text,
    target_reference text CHECK (length(target_reference) BETWEEN 1 AND 128),
    role_id uuid,
    grant_id uuid,
    batch_id uuid,
    operation_id uuid,
    item_id uuid,
    action text NOT NULL,
    result text NOT NULL CHECK (result IN ('SUCCESS','FAILURE','UNKNOWN')),
    reason text NOT NULL,
    category text NOT NULL CHECK (category IN ('AUTHORIZATION','SECURITY')),
    source text NOT NULL DEFAULT 'HTTP',
    revision_before bigint,
    revision_after bigint,
    version_before bigint,
    version_after bigint,
    change_summary jsonb NOT NULL,
    occurred_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX audit_logs_request ON audit_logs (request_id);
CREATE INDEX audit_logs_client_request ON audit_logs (client_request_id) WHERE client_request_id IS NOT NULL;
CREATE INDEX audit_logs_target ON audit_logs (target_id,occurred_at DESC);
CREATE INDEX audit_logs_time ON audit_logs (occurred_at DESC);
CREATE INDEX audit_logs_actor ON audit_logs(actor_kind,actor_issuer,(coalesce(actor_reference,actor_id::text)),occurred_at DESC);
CREATE INDEX audit_logs_reference ON audit_logs(target_type,target_reference) WHERE target_reference IS NOT NULL;
CREATE INDEX audit_logs_subject ON audit_logs(subject_kind,subject_issuer,subject_id,occurred_at DESC);
CREATE INDEX audit_logs_batch ON audit_logs(batch_id);
CREATE INDEX audit_logs_operation ON audit_logs(operation_id) WHERE operation_id IS NOT NULL;
CREATE INDEX audit_logs_item ON audit_logs(item_id) WHERE item_id IS NOT NULL;
CREATE INDEX audit_logs_category ON audit_logs(category,occurred_at DESC,id DESC);

-- The SQL body is bound to this schema at definition time. Deferred
-- constraints can verify only the caller's pending change, without any
-- permission to select raw audit records or reference older successes.
-- +goose StatementBegin
CREATE FUNCTION module_change_audited(actor uuid, action_code text, target uuid,
                                      old_version bigint, new_version bigint)
RETURNS boolean LANGUAGE SQL SECURITY DEFINER SET search_path = pg_catalog
RETURN EXISTS(
    SELECT 1 FROM audit_logs a
    WHERE a.target_id=target AND a.action=action_code AND a.source='MODULE'
      AND a.result='SUCCESS' AND a.actor_id IS NOT NULL AND a.operation_id IS NOT NULL
      AND (actor IS NULL OR actor=a.actor_id)
      AND coalesce(a.version_before,0)=old_version AND a.version_after=new_version
      AND a.xmin=pg_current_xact_id_if_assigned()::xid
);
-- +goose StatementEnd
REVOKE ALL ON FUNCTION module_change_audited(uuid,text,uuid,bigint,bigint) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION module_change_audited(uuid,text,uuid,bigint,bigint) TO stone_app;

-- Human IDs are UUIDs. Application actors and module targets use opaque references.
CREATE VIEW authorization_audits WITH (security_barrier=true) AS
 SELECT id, occurred_at, request_id, client_request_id,
    coalesce(actor_reference, actor_id::text) AS actor_id, actor_kind, actor_issuer,
    subject_kind, subject_issuer, subject_id,
    coalesce(target_type,'') AS target_type, coalesce(target_reference, target_id::text) AS target_id,
    action, result, reason, source, category, version_before, version_after, batch_id, operation_id, item_id,
    CASE WHEN jsonb_typeof(change_summary)<>'object' THEN '{}'::jsonb ELSE
       coalesce((SELECT jsonb_object_agg(key,value) FROM jsonb_each(change_summary)
        WHERE key IN ('added','removed','requiresRebind','affectedSubjects','affectedGrants','revisionBefore','revisionAfter',
          'versionBefore','versionAfter','permission','decision','roleId','roleName','previousRoleName','sourceRoleId','status',
          'bindingsBefore','bindingsAfter','bindingCount','scopes','validFrom','validUntil','source',
          'initialGrants','grantId','previousGrantId','managedGrantUpdated','roleVersion','acceptedRoleVersion','previousRoleVersion','scopeBefore','scopeAfter',
          'effectiveAdded','effectiveRemoved','sources','associationIds','retiredRoles','browserSessionsInvalidated',
          'statusBefore','statusAfter','fields','retired','count')), '{}'::jsonb)
    END AS change_summary
 FROM audit_logs;

-- Only permanent credentialed users with active, confirmed associations can
-- contribute. Expose no names, credentials, bearer tokens or contact details.
-- Only singleton parameterless groups can satisfy a directory-wide requirement.
CREATE VIEW maintenance_facts WITH (security_barrier=true) AS
 SELECT u.id AS subject_key, (u.status='USER_STATUS_ENABLED' AND u.password_hash IS NOT NULL) AS usable,
    g.id AS binding_key, g.accepted_role_version, rp.introduced_version, p.id AS permission_id,
    sc.scope_code, sc.scope_version
 FROM users u
 JOIN grants g ON g.user_id=u.id AND g.status='ACTIVE' AND g.valid_until IS NULL AND g.valid_from<=statement_timestamp()
 JOIN roles r ON r.id=g.role_id AND r.status='ENABLED'
 JOIN role_permissions rp ON rp.role_id=r.id AND rp.retired_at IS NULL AND rp.introduced_version<=g.accepted_role_version
 JOIN permissions p ON p.id=rp.permission_id AND p.status='ACTIVE' AND 'USER'=ANY(p.subject_kinds)
 LEFT JOIN LATERAL (
   SELECT c.scope_code,c.scope_version FROM grant_scope_groups sg
   JOIN grant_scope_conditions c ON c.group_id=sg.id
   WHERE sg.grant_id=g.id AND sg.role_permission_id=rp.id AND c.parameters='{"none":{}}'::jsonb
     AND NOT EXISTS (SELECT 1 FROM grant_scope_conditions other WHERE other.group_id=sg.id AND other.id<>c.id)
 ) sc ON p.scope_required;
CREATE VIEW maintenance_required WITH (security_barrier=true) AS
 SELECT EXISTS (SELECT 1 FROM users) AS populated;

-- The isolated catalog job installs the Go definitions under this row lock.
-- Empty denotes an uninitialized catalog and can never pass readiness.
INSERT INTO authorization_state(id,revision,catalog_digest) VALUES(1,1,'');

-- +goose StatementBegin
CREATE FUNCTION protect_access_records() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_TABLE_NAME='authorization_state' THEN
   IF NEW.browser_min_revision<OLD.browser_min_revision OR
     (NEW.browser_min_revision<>OLD.browser_min_revision AND (NEW.browser_min_revision<>NEW.revision OR current_user<>'stone_catalog'))
   THEN RAISE EXCEPTION 'invalid session floor' USING ERRCODE='23514'; END IF;
   IF OLD.catalog_digest='' THEN
     IF current_user<>'stone_catalog' OR NEW.catalog_digest='' OR NEW.revision<>1
     THEN RAISE EXCEPTION 'invalid catalog initialization' USING ERRCODE='23514'; END IF;
   ELSIF NEW.catalog_digest='' OR (current_user IN ('stone_app','stone_catalog') AND NEW.revision<>OLD.revision+1)
   THEN RAISE EXCEPTION 'invalid authorization revision' USING ERRCODE='23514'; END IF;
 ELSIF TG_TABLE_NAME='grants' THEN
   -- Never trust a supplied flag, even when creating the initial grant.
   SELECT system_managed INTO STRICT NEW.system_managed FROM roles WHERE id=NEW.role_id;
   IF NOT EXISTS(SELECT 1 FROM roles WHERE id=NEW.role_id AND status<>'DELETED' AND version>=NEW.accepted_role_version AND
       ((status='ENABLED' AND version=NEW.accepted_role_version) OR
        (TG_OP='UPDATE' AND OLD.accepted_role_version=NEW.accepted_role_version))) OR
    (TG_OP='INSERT' AND (NEW.version<>1 OR NEW.status<>'ACTIVE')) OR
    (TG_OP='UPDATE' AND (OLD.status='REVOKED' OR NEW.version<>OLD.version+1 OR
       (NEW.accepted_role_version<>OLD.accepted_role_version AND (OLD.status<>'ACTIVE' OR NEW.status<>'ACTIVE')) OR
       (OLD.role_id,OLD.subject_kind,OLD.issuer,OLD.subject_id) IS DISTINCT FROM (NEW.role_id,NEW.subject_kind,NEW.issuer,NEW.subject_id)))
   THEN RAISE EXCEPTION 'invalid protected grant' USING ERRCODE='23514'; END IF;
 ELSIF TG_TABLE_NAME='roles' THEN
   IF NEW.type='BUILTIN' OR current_user='stone_catalog' THEN
     IF current_user<>'stone_catalog' OR NEW.type<>'BUILTIN' OR
       (TG_OP='UPDATE' AND (OLD.type<>'BUILTIN' OR NEW.system_managed<>OLD.system_managed OR NEW.version<>OLD.version+1))
     THEN RAISE EXCEPTION 'invalid built-in role' USING ERRCODE='23514'; END IF;
   ELSIF TG_OP='UPDATE' THEN
     IF OLD.type='BUILTIN' OR OLD.status='DELETED' OR NEW.version<>OLD.version+1 OR
       (NEW.status='DELETED' AND (OLD.status<>'DISABLED' OR EXISTS(SELECT 1 FROM grants WHERE role_id=OLD.id)))
     THEN RAISE EXCEPTION 'invalid role' USING ERRCODE='23514'; END IF;
   END IF;
   IF NEW.type='CUSTOM' AND EXISTS(SELECT 1 FROM roles WHERE type='BUILTIN'
       AND status='DISABLED' AND normalized_name=NEW.normalized_name)
   THEN RAISE EXCEPTION 'reserved role name' USING ERRCODE='23505', CONSTRAINT='roles_name_key'; END IF;
 ELSIF TG_TABLE_NAME='role_permissions' THEN
   IF TG_OP='INSERT' AND (NEW.retired_at IS NOT NULL OR NOT EXISTS(
       SELECT 1 FROM roles WHERE id=NEW.role_id AND version=NEW.introduced_version AND status<>'DELETED'))
   THEN RAISE EXCEPTION 'invalid association generation' USING ERRCODE='23514'; END IF;
   IF TG_OP='UPDATE' AND (OLD.retired_at IS NOT NULL OR NEW.retired_at IS NULL OR
       (NEW.id,NEW.permission_id,NEW.role_id,NEW.introduced_version) IS DISTINCT FROM
       (OLD.id,OLD.permission_id,OLD.role_id,OLD.introduced_version))
   THEN RAISE EXCEPTION 'invalid role permission retirement' USING ERRCODE='23514'; END IF;
   IF current_user='stone_catalog' THEN
     -- The installer can close a custom link only after retiring its permission.
     IF NOT EXISTS(SELECT 1 FROM roles r CROSS JOIN permissions p
        WHERE r.id=NEW.role_id AND p.id=NEW.permission_id AND
          ((r.type='BUILTIN' AND (TG_OP='UPDATE' OR p.status='ACTIVE')) OR
           (TG_OP='UPDATE' AND p.status='RETIRED')))
     THEN RAISE EXCEPTION 'invalid catalog association' USING ERRCODE='23514'; END IF;
   ELSIF NOT EXISTS(SELECT 1 FROM roles WHERE id=NEW.role_id AND type='CUSTOM' AND status<>'DELETED') OR
     (TG_OP='INSERT' AND NOT EXISTS(SELECT 1 FROM permissions WHERE id=NEW.permission_id AND status='ACTIVE'))
   THEN RAISE EXCEPTION 'invalid role permission' USING ERRCODE='23514'; END IF;
 ELSIF TG_TABLE_NAME='grant_scope_groups' THEN
   IF NOT EXISTS(SELECT 1 FROM grants g JOIN role_permissions rp ON rp.role_id=g.role_id
     WHERE g.id=NEW.grant_id AND g.status='ACTIVE' AND rp.introduced_version<=g.accepted_role_version AND rp.id=NEW.role_permission_id AND rp.retired_at IS NULL)
   THEN RAISE EXCEPTION 'invalid scope group' USING ERRCODE='23514'; END IF;
 ELSIF TG_TABLE_NAME='grant_scope_conditions' THEN
   IF NOT EXISTS(SELECT 1 FROM grant_scope_groups x
      JOIN role_permissions rp ON rp.id=x.role_permission_id AND rp.retired_at IS NULL
      JOIN grants g ON g.id=x.grant_id AND g.status='ACTIVE' AND rp.introduced_version<=g.accepted_role_version
      JOIN scope_versions sv ON sv.scope_domain=x.scope_domain AND sv.code=NEW.scope_code AND sv.definition_version=NEW.scope_version
      WHERE x.id=NEW.group_id)
   THEN RAISE EXCEPTION 'invalid scoped condition' USING ERRCODE='23514'; END IF;
 END IF;
 RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER guard_revision BEFORE UPDATE ON authorization_state FOR EACH ROW EXECUTE FUNCTION protect_access_records();
CREATE TRIGGER guard_grants BEFORE INSERT OR UPDATE ON grants FOR EACH ROW EXECUTE FUNCTION protect_access_records();
CREATE TRIGGER guard_roles BEFORE INSERT OR UPDATE ON roles FOR EACH ROW EXECUTE FUNCTION protect_access_records();
CREATE TRIGGER guard_associations BEFORE INSERT OR UPDATE ON role_permissions FOR EACH ROW EXECUTE FUNCTION protect_access_records();
CREATE TRIGGER guard_groups BEFORE INSERT ON grant_scope_groups FOR EACH ROW EXECUTE FUNCTION protect_access_records();
CREATE TRIGGER guard_conditions BEFORE INSERT ON grant_scope_conditions FOR EACH ROW EXECUTE FUNCTION protect_access_records();

-- The installer receives no account, credential or grant write privileges.
-- Resolve only the current managed binding, from the locked catalog, without
-- caller-supplied IDs, scope values or SQL. Never reactivate a former holder.
-- +goose StatementBegin
CREATE FUNCTION refresh_managed_binding() RETURNS jsonb
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
DECLARE
 binding record;
 next_version bigint;
 changes jsonb;
BEGIN
 SELECT g.* INTO binding FROM grants g WHERE g.system_managed AND g.status='ACTIVE' FOR UPDATE;
 IF NOT FOUND THEN RETURN '{"managedGrantUpdated":false}'::jsonb; END IF;
 SELECT version INTO STRICT next_version FROM roles WHERE id=binding.role_id AND system_managed;
 IF binding.accepted_role_version=next_version THEN RETURN '{"managedGrantUpdated":false}'::jsonb; END IF;
 UPDATE grants SET accepted_role_version=next_version,version=version+1,updated_at=clock_timestamp(),updated_by=NULL
 WHERE id=binding.id;
 DELETE FROM grant_scope_conditions WHERE group_id IN (SELECT id FROM grant_scope_groups WHERE grant_id=binding.id);
 DELETE FROM grant_scope_groups WHERE grant_id=binding.id;
 INSERT INTO grant_scope_groups(grant_id,role_id,role_permission_id,permission_id,scope_domain,position)
 SELECT binding.id,rp.role_id,rp.id,p.id,p.scope_domain,1
 FROM role_permissions rp JOIN permissions p ON p.id=rp.permission_id
 WHERE rp.role_id=binding.role_id AND rp.retired_at IS NULL AND p.status='ACTIVE' AND p.scope_required;
 INSERT INTO grant_scope_conditions(group_id,scope_code,scope_version,parameters,position)
 SELECT sg.id,sc.code,(SELECT max(definition_version) FROM scope_versions WHERE code=sc.code AND scope_domain=p.scope_domain),
   '{"none":{}}',sc.pos
 FROM grant_scope_groups sg JOIN permissions p ON p.id=sg.permission_id
 CROSS JOIN LATERAL unnest(p.full_scope) WITH ORDINALITY AS sc(code,pos)
 WHERE sg.grant_id=binding.id;

 -- Expose only catalog metadata. Replacing a permission generation records
 -- both the retired and the new definition even when their codes match.
 SELECT jsonb_build_object(
   'managedGrantUpdated',true,'roleId',binding.role_id,
   'previousRoleVersion',binding.accepted_role_version,'roleVersion',next_version,
   'added',coalesce(jsonb_agg(item ORDER BY code) FILTER (WHERE active),'[]'::jsonb),
   'removed',coalesce(jsonb_agg(item ORDER BY code) FILTER (WHERE NOT active),'[]'::jsonb))
 INTO changes FROM (
   SELECT p.code, rp.retired_at IS NULL AS active, jsonb_build_object(
     'code',p.code,'version',p.definition_version,'associationId',rp.id,'fullScope',p.full_scope) AS item
   FROM role_permissions rp JOIN permissions p ON p.id=rp.permission_id
   WHERE rp.role_id=binding.role_id AND rp.xmin=pg_current_xact_id_if_assigned()::xid
 ) AS delta;
 RETURN changes;
END $$;
-- +goose StatementEnd
-- Pin the actual migration schema, including in an isolated test schema.
-- +goose StatementBegin
DO $$
BEGIN
 EXECUTE format('ALTER FUNCTION refresh_managed_binding() SET search_path = pg_catalog, %I, pg_temp',current_schema());
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION refresh_managed_binding() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION refresh_managed_binding() TO stone_catalog;

-- Return only a consistency bit to the installer. Empty stores await bootstrap.
CREATE VIEW managed_binding_health WITH (security_barrier=true) AS
 SELECT NOT EXISTS(SELECT 1 FROM users) OR EXISTS (
    SELECT 1 FROM grants g JOIN users u ON u.id=g.user_id JOIN roles r ON r.id=g.role_id
    WHERE g.system_managed AND r.system_managed AND g.status='ACTIVE' AND g.valid_from<=statement_timestamp()
     AND g.accepted_role_version=r.version AND u.status='USER_STATUS_ENABLED' AND u.password_hash IS NOT NULL
     AND NOT EXISTS(
       SELECT 1 FROM role_permissions rp JOIN permissions p ON p.id=rp.permission_id
       WHERE rp.role_id=r.id AND rp.retired_at IS NULL AND p.scope_required AND
        (cardinality(p.full_scope)=0 OR p.full_scope IS DISTINCT FROM ARRAY(
          SELECT CASE WHEN c.parameters='{"none":{}}'::jsonb AND c.scope_version=(
            SELECT max(definition_version) FROM scope_versions WHERE code=c.scope_code AND scope_domain=p.scope_domain)
            THEN c.scope_code END
          FROM grant_scope_groups sg JOIN grant_scope_conditions c ON c.group_id=sg.id
          WHERE sg.role_permission_id=rp.id AND sg.grant_id=g.id AND sg.position=1
          ORDER BY c.position)))
     AND (SELECT count(*) FROM grant_scope_groups x WHERE x.grant_id=g.id)=
         (SELECT count(*) FROM role_permissions rp JOIN permissions p ON p.id=rp.permission_id
          WHERE rp.role_id=r.id AND rp.retired_at IS NULL AND p.scope_required)
 ) AS ready;
REVOKE ALL ON managed_binding_health FROM PUBLIC;
GRANT SELECT ON managed_binding_health TO stone_app,stone_catalog;

-- A new binding gets its scopes after the grant row. A transfer closes the
-- old binding first. In both cases require full coverage at commit.
-- +goose StatementBegin
CREATE FUNCTION require_managed_binding() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NOT (SELECT ready FROM managed_binding_health)
 THEN RAISE EXCEPTION 'missing or incomplete managed binding' USING ERRCODE='23514'; END IF;
 RETURN NULL;
END $$;
-- +goose StatementEnd
REVOKE EXECUTE ON FUNCTION require_managed_binding() FROM PUBLIC;
CREATE CONSTRAINT TRIGGER guard_managed_binding AFTER INSERT OR UPDATE ON grants DEFERRABLE INITIALLY DEFERRED
 FOR EACH ROW WHEN (NEW.system_managed) EXECUTE FUNCTION require_managed_binding();

-- Goose creates the migration ledger before executing the schema.
REVOKE ALL ON goose_db_version, identity_guard, users, password_tokens, audit_logs, authorization_audits,
    roles, permissions, scope_versions, role_permissions, permission_dependencies, grants, grant_scope_groups,
    grant_scope_conditions, authorization_state, maintenance_facts, maintenance_required FROM PUBLIC, stone_app, stone_catalog;
REVOKE EXECUTE ON FUNCTION protect_access_records() FROM PUBLIC;

GRANT SELECT (version_id, is_applied) ON goose_db_version TO stone_app, stone_catalog;
GRANT SELECT ON maintenance_facts, maintenance_required TO stone_app, stone_catalog;
GRANT SELECT (id), UPDATE (id) ON identity_guard TO stone_app, stone_catalog;

-- Request processing and local account maintenance.
GRANT SELECT, INSERT ON users TO stone_app;
GRANT UPDATE (display_name, email, phone, status, password_hash, version, auth_version, updated_at, last_login_at)
    ON users TO stone_app;
GRANT SELECT, INSERT, UPDATE (consumed_at, revoked_at), DELETE ON password_tokens TO stone_app;
GRANT INSERT ON audit_logs TO stone_app;
GRANT SELECT ON roles, permissions, scope_versions, role_permissions, permission_dependencies, grants,
    grant_scope_groups, grant_scope_conditions, authorization_state, authorization_audits TO stone_app;
GRANT INSERT (id, code, name, normalized_name, description, type, status, created_by, updated_by, created_at, updated_at),
    UPDATE (name, normalized_name, description, status, version, deleted_at, updated_at, updated_by)
    ON roles TO stone_app;
GRANT INSERT, UPDATE (retired_at) ON role_permissions TO stone_app;
GRANT INSERT, UPDATE (status, valid_from, valid_until, remark, accepted_role_version, version,
    revoked_by, revoked_at, updated_at, updated_by, batch_id) ON grants TO stone_app;
GRANT INSERT, DELETE ON grant_scope_groups, grant_scope_conditions TO stone_app;
GRANT UPDATE (revision, updated_at) ON authorization_state TO stone_app;

-- Catalog synchronization runs under a separate database role.
GRANT SELECT (id, revision, catalog_digest, browser_min_revision), UPDATE (revision, catalog_digest, browser_min_revision, updated_at)
    ON authorization_state TO stone_catalog;
GRANT SELECT,
    INSERT (code, module, name, description, scope_domain, scope_required, protect_target, full_scope, subject_kinds,
        risk_level, sort_order, definition_version, status, definition_digest),
    UPDATE (status, name, description, sort_order)
    ON permissions TO stone_catalog;
GRANT SELECT, INSERT ON scope_versions TO stone_catalog;
GRANT SELECT, INSERT ON permission_dependencies TO stone_catalog;
GRANT SELECT (id, code, type, status, name, normalized_name, description, version, system_managed),
    INSERT (code, type, status, name, normalized_name, description, system_managed),
    UPDATE (name, normalized_name, description, status, version, updated_at) ON roles TO stone_catalog;
GRANT SELECT (id, role_id, permission_id, retired_at, introduced_version), INSERT (role_id, permission_id, introduced_version),
    UPDATE (retired_at) ON role_permissions TO stone_catalog;
GRANT INSERT (request_id, action, result, reason, source, category, change_summary,
    revision_before, revision_after) ON audit_logs TO stone_catalog;

-- +goose Down
DROP FUNCTION module_change_audited(uuid,text,uuid,bigint,bigint);
DROP TRIGGER guard_managed_binding ON grants;
DROP FUNCTION require_managed_binding();
DROP FUNCTION refresh_managed_binding();
DROP VIEW authorization_audits, maintenance_facts, maintenance_required, managed_binding_health;
DROP TABLE grant_scope_conditions, grant_scope_groups, grants, role_permissions, permission_dependencies,
    permissions, scope_versions, roles, authorization_state, audit_logs, password_tokens, users, identity_guard;
DROP FUNCTION protect_access_records();
REVOKE SELECT (version_id, is_applied) ON goose_db_version FROM stone_app, stone_catalog;
