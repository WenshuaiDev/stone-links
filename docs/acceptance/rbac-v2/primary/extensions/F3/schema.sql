


SET statement_timeout = 0;
SET lock_timeout = 0;
SET idle_in_transaction_session_timeout = 0;
SET transaction_timeout = 0;
SET client_encoding = 'UTF8';
SET standard_conforming_strings = on;
SELECT pg_catalog.set_config('search_path', '', false);
SET check_function_bodies = false;
SET xmloption = content;
SET client_min_messages = warning;
SET row_security = off;


CREATE SCHEMA public;



COMMENT ON SCHEMA public IS 'standard public schema';



CREATE FUNCTION public.protect_access_records() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
 IF TG_TABLE_NAME='authorization_state' THEN
   IF current_user IN ('stone_app','stone_catalog') AND NEW.revision<>OLD.revision+1
   THEN RAISE EXCEPTION 'invalid authorization revision' USING ERRCODE='23514'; END IF;
 ELSIF TG_TABLE_NAME='grants' THEN
   IF NOT EXISTS(SELECT 1 FROM roles WHERE id=NEW.role_id AND ((NEW.kind='ADMIN' AND code='identity.admin') OR (NEW.kind='CUSTOM' AND type='CUSTOM' AND status<>'DELETED'))) OR
    (NEW.kind='ADMIN' AND NEW.valid_from>clock_timestamp()) OR
    (TG_OP='UPDATE' AND (OLD.status='REVOKED' OR NEW.version<>OLD.version+1 OR OLD.kind='ADMIN' AND NEW.status<>'REVOKED' OR
       (OLD.role_id,OLD.kind,OLD.subject_kind,OLD.issuer,OLD.subject_id) IS DISTINCT FROM (NEW.role_id,NEW.kind,NEW.subject_kind,NEW.issuer,NEW.subject_id)))
   THEN RAISE EXCEPTION 'invalid protected grant' USING ERRCODE='23514'; END IF;
 ELSIF TG_TABLE_NAME='roles' THEN
   IF OLD.type='BUILTIN' OR OLD.status='DELETED' OR NEW.version<>OLD.version+1 OR
     (NEW.status='DELETED' AND (OLD.status<>'DISABLED' OR EXISTS(SELECT 1 FROM grants WHERE role_id=OLD.id)))
   THEN RAISE EXCEPTION 'invalid role' USING ERRCODE='23514'; END IF;
 ELSIF TG_TABLE_NAME='role_permissions' THEN
   IF TG_OP='UPDATE' AND (OLD.retired_at IS NOT NULL OR NEW.retired_at IS NULL) OR
     NOT EXISTS(SELECT 1 FROM roles WHERE id=NEW.role_id AND type='CUSTOM' AND status<>'DELETED') OR
     TG_OP='INSERT' AND NOT EXISTS(SELECT 1 FROM permissions WHERE id=NEW.permission_id AND status='ACTIVE' AND assignable)
   THEN RAISE EXCEPTION 'invalid role permission' USING ERRCODE='23514'; END IF;
 ELSIF TG_TABLE_NAME='grant_scope_groups' THEN
   IF NOT EXISTS(SELECT 1 FROM grants g JOIN role_permissions rp ON rp.role_id=g.role_id
     WHERE g.id=NEW.grant_id AND g.kind='CUSTOM' AND g.status='ACTIVE' AND rp.id=NEW.role_permission_id AND rp.retired_at IS NULL)
   THEN RAISE EXCEPTION 'invalid scope group' USING ERRCODE='23514'; END IF;
 ELSIF TG_TABLE_NAME='grant_scope_conditions' THEN
   IF NOT EXISTS(SELECT 1 FROM grant_scope_groups WHERE id=NEW.group_id AND mode='SCOPED')
   THEN RAISE EXCEPTION 'invalid global condition' USING ERRCODE='23514'; END IF;
 END IF;
 RETURN NEW;
END $$;


SET default_tablespace = '';

SET default_table_access_method = heap;


CREATE TABLE public.audit_logs (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    request_id text NOT NULL,
    client_request_id uuid,
    actor_id uuid,
    target_id uuid,
    action text NOT NULL,
    result text NOT NULL,
    reason text NOT NULL,
    change_summary jsonb NOT NULL,
    occurred_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    actor_kind text,
    actor_issuer text,
    subject_kind text,
    subject_issuer text,
    subject_id text,
    actor_reference text,
    target_reference text,
    target_type text,
    role_id uuid,
    grant_id uuid,
    batch_id uuid,
    category text,
    source text,
    revision_before bigint,
    revision_after bigint,
    version_before bigint,
    version_after bigint,
    CONSTRAINT audit_logs_actor_reference_check CHECK (((length(actor_reference) >= 1) AND (length(actor_reference) <= 128))),
    CONSTRAINT audit_logs_category_check CHECK ((category = ANY (ARRAY['AUTHORIZATION'::text, 'SECURITY'::text]))),
    CONSTRAINT audit_logs_result_check CHECK ((result = ANY (ARRAY['SUCCESS'::text, 'FAILURE'::text, 'UNKNOWN'::text]))),
    CONSTRAINT audit_logs_target_reference_check CHECK (((length(target_reference) >= 1) AND (length(target_reference) <= 128)))
);



CREATE VIEW public.authorization_audits WITH (security_barrier='true') AS
 SELECT id,
    occurred_at,
    request_id,
    client_request_id,
    COALESCE(actor_reference, (actor_id)::text) AS actor_id,
    COALESCE(actor_kind,
        CASE
            WHEN (actor_id IS NOT NULL) THEN 'USER'::text
            ELSE NULL::text
        END) AS actor_kind,
    COALESCE(actor_issuer,
        CASE
            WHEN (actor_id IS NOT NULL) THEN 'identity'::text
            ELSE NULL::text
        END) AS actor_issuer,
    subject_kind,
    subject_issuer,
    subject_id,
    COALESCE(target_type, 'USER'::text) AS target_type,
    COALESCE(target_reference, (target_id)::text) AS target_id,
    action,
    result,
    reason,
    COALESCE(source, 'HISTORY'::text) AS source,
    COALESCE(category, 'SECURITY'::text) AS category,
    version_before,
    version_after,
    batch_id,
        CASE
            WHEN ((category IS NULL) OR (jsonb_typeof(change_summary) <> 'object'::text)) THEN '{}'::jsonb
            ELSE COALESCE(( SELECT jsonb_object_agg(jsonb_each.key, jsonb_each.value) AS jsonb_object_agg
               FROM jsonb_each(audit_logs.change_summary) jsonb_each(key, value)
              WHERE (jsonb_each.key = ANY (ARRAY['added'::text, 'removed'::text, 'requiresRebind'::text, 'affectedSubjects'::text, 'affectedGrants'::text, 'revisionBefore'::text, 'revisionAfter'::text, 'versionBefore'::text, 'versionAfter'::text, 'permission'::text, 'decision'::text, 'roleId'::text, 'roleName'::text, 'previousRoleName'::text, 'sourceRoleId'::text, 'status'::text, 'bindingsBefore'::text, 'bindingsAfter'::text, 'bindingCount'::text, 'scopes'::text, 'validFrom'::text, 'validUntil'::text, 'source'::text, 'roleBefore'::text, 'roleAfter'::text, 'statusBefore'::text, 'statusAfter'::text, 'fields'::text, 'retired'::text, 'count'::text]))), '{}'::jsonb)
        END AS change_summary
   FROM public.audit_logs;



CREATE TABLE public.authorization_state (
    id smallint NOT NULL,
    revision bigint NOT NULL,
    catalog_digest text NOT NULL,
    updated_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT authorization_state_catalog_digest_check CHECK ((length(catalog_digest) = 64)),
    CONSTRAINT authorization_state_id_check CHECK ((id = 1)),
    CONSTRAINT authorization_state_revision_check CHECK ((revision > 0))
);



CREATE TABLE public.goose_db_version (
    id integer NOT NULL,
    version_id bigint NOT NULL,
    is_applied boolean NOT NULL,
    tstamp timestamp without time zone DEFAULT now() NOT NULL
);



ALTER TABLE public.goose_db_version ALTER COLUMN id ADD GENERATED BY DEFAULT AS IDENTITY (
    SEQUENCE NAME public.goose_db_version_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);



CREATE TABLE public.grant_scope_conditions (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    group_id uuid NOT NULL,
    scope_code text NOT NULL,
    scope_version integer NOT NULL,
    parameters jsonb NOT NULL,
    "position" integer NOT NULL,
    CONSTRAINT grant_scope_conditions_parameters_check CHECK (((jsonb_typeof(parameters) = 'object'::text) AND (parameters <> '{}'::jsonb))),
    CONSTRAINT grant_scope_conditions_position_check CHECK ((("position" >= 1) AND ("position" <= 8))),
    CONSTRAINT grant_scope_conditions_scope_code_check CHECK ((btrim(scope_code) <> ''::text)),
    CONSTRAINT grant_scope_conditions_scope_version_check CHECK ((scope_version > 0))
);



CREATE TABLE public.grant_scope_groups (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    grant_id uuid NOT NULL,
    role_id uuid NOT NULL,
    role_permission_id uuid NOT NULL,
    permission_id uuid NOT NULL,
    mode text NOT NULL,
    scope_domain text NOT NULL,
    "position" integer NOT NULL,
    CONSTRAINT grant_scope_groups_mode_check CHECK ((mode = ANY (ARRAY['SCOPED'::text, 'GLOBAL'::text]))),
    CONSTRAINT grant_scope_groups_position_check CHECK ((("position" >= 1) AND ("position" <= 10))),
    CONSTRAINT groups_mode CHECK ((((mode = 'SCOPED'::text) AND (scope_domain <> ''::text)) OR ((mode = 'GLOBAL'::text) AND (scope_domain = ''::text) AND ("position" = 1))))
);



CREATE TABLE public.grants (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    subject_kind text NOT NULL,
    issuer text NOT NULL,
    subject_id text NOT NULL,
    user_id uuid,
    role_id uuid NOT NULL,
    kind text NOT NULL,
    status text NOT NULL,
    valid_from timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    valid_until timestamp with time zone,
    version bigint DEFAULT 1 NOT NULL,
    remark text DEFAULT ''::text NOT NULL,
    normalized_binding_digest text DEFAULT ''::text NOT NULL,
    revoked_at timestamp with time zone,
    revoked_by uuid,
    batch_id uuid,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    updated_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    created_by uuid,
    updated_by uuid,
    CONSTRAINT grants_interval CHECK (((valid_until IS NULL) OR (valid_until > valid_from))),
    CONSTRAINT grants_issuer_check CHECK ((btrim(issuer) <> ''::text)),
    CONSTRAINT grants_kind CHECK ((((kind = 'ADMIN'::text) AND (subject_kind = 'USER'::text) AND (status <> 'SUSPENDED'::text) AND (valid_until IS NULL) AND (normalized_binding_digest = ''::text)) OR ((kind = 'CUSTOM'::text) AND (length(normalized_binding_digest) = 64) AND (btrim(remark) <> ''::text)))),
    CONSTRAINT grants_kind_check CHECK ((kind = ANY (ARRAY['CUSTOM'::text, 'ADMIN'::text]))),
    CONSTRAINT grants_remark_check CHECK ((length(remark) <= 256)),
    CONSTRAINT grants_revocation CHECK ((((status = 'REVOKED'::text) = (revoked_at IS NOT NULL)) AND ((status = 'REVOKED'::text) = (revoked_by IS NOT NULL)))),
    CONSTRAINT grants_status_check CHECK ((status = ANY (ARRAY['ACTIVE'::text, 'SUSPENDED'::text, 'REVOKED'::text]))),
    CONSTRAINT grants_subject CHECK ((((subject_kind = 'USER'::text) AND (user_id IS NOT NULL) AND ((user_id)::text = subject_id) AND (issuer = 'identity'::text)) OR ((subject_kind = 'APPLICATION'::text) AND (user_id IS NULL) AND (issuer <> ALL (ARRAY['identity'::text, 'common'::text, 'system'::text]))))),
    CONSTRAINT grants_subject_id_check CHECK (((length(btrim(subject_id)) >= 1) AND (length(btrim(subject_id)) <= 128))),
    CONSTRAINT grants_subject_kind_check CHECK ((subject_kind = ANY (ARRAY['USER'::text, 'APPLICATION'::text]))),
    CONSTRAINT grants_version_check CHECK ((version > 0))
);



CREATE TABLE public.identity_guard (
    id smallint NOT NULL,
    CONSTRAINT identity_guard_id_check CHECK ((id = 1))
);



CREATE TABLE public.password_tokens (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    user_id uuid NOT NULL,
    digest bytea NOT NULL,
    purpose text NOT NULL,
    auth_version bigint NOT NULL,
    issued_at timestamp with time zone NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    consumed_at timestamp with time zone,
    revoked_at timestamp with time zone,
    CONSTRAINT password_tokens_auth_version_check CHECK ((auth_version > 0)),
    CONSTRAINT password_tokens_check CHECK ((expires_at > issued_at)),
    CONSTRAINT password_tokens_check1 CHECK (((consumed_at IS NULL) OR (revoked_at IS NULL))),
    CONSTRAINT password_tokens_check2 CHECK (((consumed_at IS NULL) OR ((consumed_at >= issued_at) AND (consumed_at < expires_at)))),
    CONSTRAINT password_tokens_check3 CHECK (((revoked_at IS NULL) OR (revoked_at >= issued_at))),
    CONSTRAINT password_tokens_digest_check CHECK ((octet_length(digest) = 32)),
    CONSTRAINT password_tokens_purpose_check CHECK ((purpose = 'SET_PASSWORD'::text))
);



CREATE TABLE public.permission_dependencies (
    permission_id uuid NOT NULL,
    requires_permission_id uuid NOT NULL,
    CONSTRAINT permission_dependencies_check CHECK ((permission_id <> requires_permission_id))
);



CREATE TABLE public.permissions (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    code text NOT NULL,
    module text NOT NULL,
    name text NOT NULL,
    description text NOT NULL,
    scope_domain text NOT NULL,
    scope_required boolean NOT NULL,
    assignable boolean NOT NULL,
    subject_kinds text[] NOT NULL,
    risk_level text NOT NULL,
    sort_order integer NOT NULL,
    definition_version integer NOT NULL,
    status text NOT NULL,
    definition_digest text NOT NULL,
    CONSTRAINT permissions_definition_digest_check CHECK ((length(definition_digest) = 64)),
    CONSTRAINT permissions_definition_version_check CHECK ((definition_version > 0)),
    CONSTRAINT permissions_name_check CHECK ((btrim(name) <> ''::text)),
    CONSTRAINT permissions_namespace CHECK (((module = split_part(code, '.'::text, 1)) AND ((length(code) >= 3) AND (length(code) <= 128)))),
    CONSTRAINT permissions_risk_level_check CHECK ((risk_level = ANY (ARRAY['NORMAL'::text, 'HIGH'::text, 'PROTECTED'::text]))),
    CONSTRAINT permissions_scope CHECK ((scope_required = (scope_domain <> ''::text))),
    CONSTRAINT permissions_status_check CHECK ((status = ANY (ARRAY['ACTIVE'::text, 'RETIRED'::text]))),
    CONSTRAINT permissions_subject_kinds_check CHECK (((cardinality(subject_kinds) > 0) AND (subject_kinds <@ ARRAY['USER'::text, 'APPLICATION'::text])))
);



CREATE TABLE public.role_permissions (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    role_id uuid NOT NULL,
    permission_id uuid NOT NULL,
    assigned_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    retired_at timestamp with time zone,
    assigned_by uuid,
    CONSTRAINT role_permissions_check CHECK (((retired_at IS NULL) OR (retired_at >= assigned_at)))
);



CREATE TABLE public.roles (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    code text NOT NULL,
    name text NOT NULL,
    normalized_name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    type text NOT NULL,
    status text NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    updated_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    created_by uuid,
    updated_by uuid,
    deleted_at timestamp with time zone,
    CONSTRAINT roles_deletion CHECK (((status = 'DELETED'::text) = (deleted_at IS NOT NULL))),
    CONSTRAINT roles_description_check CHECK ((length(description) <= 256)),
    CONSTRAINT roles_kind CHECK ((((type = 'BUILTIN'::text) AND (code = ANY (ARRAY['identity.admin'::text, 'identity.member'::text])) AND (status = 'ENABLED'::text)) OR ((type = 'CUSTOM'::text) AND (code = ('custom.'::text || replace((id)::text, '-'::text, ''::text)))))),
    CONSTRAINT roles_name_check CHECK (((length(btrim(name)) >= 1) AND (length(btrim(name)) <= 64))),
    CONSTRAINT roles_normalized_name_check CHECK ((btrim(normalized_name) <> ''::text)),
    CONSTRAINT roles_status_check CHECK ((status = ANY (ARRAY['ENABLED'::text, 'DISABLED'::text, 'DELETED'::text]))),
    CONSTRAINT roles_type_check CHECK ((type = ANY (ARRAY['BUILTIN'::text, 'CUSTOM'::text]))),
    CONSTRAINT roles_version_check CHECK ((version > 0))
);



CREATE TABLE public.users (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    username character varying(32) NOT NULL,
    display_name character varying(64) NOT NULL,
    email character varying(254) DEFAULT ''::character varying NOT NULL,
    phone character varying(16) DEFAULT ''::character varying NOT NULL,
    status text NOT NULL,
    password_hash text,
    version bigint DEFAULT 1 NOT NULL,
    auth_version bigint DEFAULT 1 NOT NULL,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    updated_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    last_login_at timestamp with time zone,
    created_by uuid,
    CONSTRAINT users_auth_version_check CHECK ((auth_version > 0)),
    CONSTRAINT users_display_name_check CHECK ((btrim((display_name)::text) <> ''::text)),
    CONSTRAINT users_password_hash_check CHECK (((password_hash COLLATE "C") ~ '^[$]argon2id[$]v=19[$]m=19456,t=2,p=1[$][A-Za-z0-9+/]{21}[AQgw][$][A-Za-z0-9+/]{42}[AEIMQUYcgkosw048]$'::text)),
    CONSTRAINT users_status_check CHECK ((status = ANY (ARRAY['USER_STATUS_ENABLED'::text, 'USER_STATUS_DISABLED'::text]))),
    CONSTRAINT users_username_check CHECK ((((username)::text COLLATE "C") ~ '^[a-z][a-z0-9._-]{2,31}$'::text)),
    CONSTRAINT users_version_check CHECK ((version > 0))
);



ALTER TABLE ONLY public.audit_logs
    ADD CONSTRAINT audit_logs_pkey PRIMARY KEY (id);



ALTER TABLE ONLY public.authorization_state
    ADD CONSTRAINT authorization_state_pkey PRIMARY KEY (id);



ALTER TABLE ONLY public.goose_db_version
    ADD CONSTRAINT goose_db_version_pkey PRIMARY KEY (id);



ALTER TABLE ONLY public.grant_scope_conditions
    ADD CONSTRAINT grant_scope_conditions_group_id_position_key UNIQUE (group_id, "position");



ALTER TABLE ONLY public.grant_scope_conditions
    ADD CONSTRAINT grant_scope_conditions_group_id_scope_code_key UNIQUE (group_id, scope_code);



ALTER TABLE ONLY public.grant_scope_conditions
    ADD CONSTRAINT grant_scope_conditions_pkey PRIMARY KEY (id);



ALTER TABLE ONLY public.grant_scope_groups
    ADD CONSTRAINT grant_scope_groups_grant_id_role_permission_id_position_key UNIQUE (grant_id, role_permission_id, "position");



ALTER TABLE ONLY public.grant_scope_groups
    ADD CONSTRAINT grant_scope_groups_pkey PRIMARY KEY (id);



ALTER TABLE ONLY public.grants
    ADD CONSTRAINT grants_id_role_id_key UNIQUE (id, role_id);



ALTER TABLE ONLY public.grants
    ADD CONSTRAINT grants_pkey PRIMARY KEY (id);



ALTER TABLE ONLY public.identity_guard
    ADD CONSTRAINT identity_guard_pkey PRIMARY KEY (id);



ALTER TABLE ONLY public.password_tokens
    ADD CONSTRAINT password_tokens_digest_key UNIQUE (digest);



ALTER TABLE ONLY public.password_tokens
    ADD CONSTRAINT password_tokens_pkey PRIMARY KEY (id);



ALTER TABLE ONLY public.permission_dependencies
    ADD CONSTRAINT permission_dependencies_pkey PRIMARY KEY (permission_id, requires_permission_id);



ALTER TABLE ONLY public.permissions
    ADD CONSTRAINT permissions_code_key UNIQUE (code);



ALTER TABLE ONLY public.permissions
    ADD CONSTRAINT permissions_id_scope_domain_key UNIQUE (id, scope_domain);



ALTER TABLE ONLY public.permissions
    ADD CONSTRAINT permissions_pkey PRIMARY KEY (id);



ALTER TABLE ONLY public.role_permissions
    ADD CONSTRAINT role_permissions_id_role_id_permission_id_key UNIQUE (id, role_id, permission_id);



ALTER TABLE ONLY public.role_permissions
    ADD CONSTRAINT role_permissions_pkey PRIMARY KEY (id);



ALTER TABLE ONLY public.roles
    ADD CONSTRAINT roles_code_key UNIQUE (code);



ALTER TABLE ONLY public.roles
    ADD CONSTRAINT roles_name_key UNIQUE (normalized_name);



ALTER TABLE ONLY public.roles
    ADD CONSTRAINT roles_pkey PRIMARY KEY (id);



ALTER TABLE ONLY public.users
    ADD CONSTRAINT users_pkey PRIMARY KEY (id);



ALTER TABLE ONLY public.users
    ADD CONSTRAINT users_username_key UNIQUE (username);



CREATE INDEX audit_logs_actor ON public.audit_logs USING btree (actor_kind, actor_issuer, COALESCE(actor_reference, (actor_id)::text), occurred_at DESC);



CREATE INDEX audit_logs_batch ON public.audit_logs USING btree (batch_id);



CREATE INDEX audit_logs_category ON public.audit_logs USING btree (category, occurred_at DESC, id DESC);



CREATE INDEX audit_logs_client_request ON public.audit_logs USING btree (client_request_id) WHERE (client_request_id IS NOT NULL);



CREATE INDEX audit_logs_reference ON public.audit_logs USING btree (target_type, target_reference) WHERE (target_reference IS NOT NULL);



CREATE INDEX audit_logs_request ON public.audit_logs USING btree (request_id);



CREATE INDEX audit_logs_subject ON public.audit_logs USING btree (subject_kind, subject_issuer, subject_id, occurred_at DESC);



CREATE INDEX audit_logs_target ON public.audit_logs USING btree (target_id, occurred_at DESC);



CREATE INDEX audit_logs_time ON public.audit_logs USING btree (occurred_at DESC);



CREATE INDEX conditions_definition ON public.grant_scope_conditions USING btree (scope_code, scope_version);



CREATE INDEX grants_batch ON public.grants USING btree (batch_id);



CREATE INDEX grants_expiry ON public.grants USING btree (valid_until);



CREATE INDEX grants_page ON public.grants USING btree (created_at DESC, id DESC);



CREATE UNIQUE INDEX grants_protected_admin ON public.grants USING btree (user_id) WHERE ((kind = 'ADMIN'::text) AND (status = 'ACTIVE'::text));



CREATE INDEX grants_role_state ON public.grants USING btree (role_id, status);



CREATE INDEX grants_subject_state ON public.grants USING btree (subject_kind, issuer, subject_id, status);



CREATE INDEX groups_permission_grant ON public.grant_scope_groups USING btree (permission_id, grant_id);



CREATE UNIQUE INDEX password_tokens_active_idx ON public.password_tokens USING btree (user_id) WHERE ((consumed_at IS NULL) AND (revoked_at IS NULL));



CREATE INDEX password_tokens_terminal_idx ON public.password_tokens USING btree (LEAST(expires_at, consumed_at, revoked_at), id);



CREATE UNIQUE INDEX role_permissions_active ON public.role_permissions USING btree (role_id, permission_id) WHERE (retired_at IS NULL);



CREATE INDEX role_permissions_reverse ON public.role_permissions USING btree (permission_id, role_id);



CREATE INDEX roles_listing ON public.roles USING btree (status, created_at DESC, id DESC);



CREATE INDEX users_order_idx ON public.users USING btree (created_at DESC, id DESC);



CREATE TRIGGER guard_associations BEFORE INSERT OR UPDATE ON public.role_permissions FOR EACH ROW EXECUTE FUNCTION public.protect_access_records();



CREATE TRIGGER guard_conditions BEFORE INSERT ON public.grant_scope_conditions FOR EACH ROW EXECUTE FUNCTION public.protect_access_records();



CREATE TRIGGER guard_grants BEFORE INSERT OR UPDATE ON public.grants FOR EACH ROW EXECUTE FUNCTION public.protect_access_records();



CREATE TRIGGER guard_groups BEFORE INSERT ON public.grant_scope_groups FOR EACH ROW EXECUTE FUNCTION public.protect_access_records();



CREATE TRIGGER guard_revision BEFORE UPDATE ON public.authorization_state FOR EACH ROW EXECUTE FUNCTION public.protect_access_records();



CREATE TRIGGER guard_roles BEFORE UPDATE ON public.roles FOR EACH ROW EXECUTE FUNCTION public.protect_access_records();



ALTER TABLE ONLY public.grant_scope_conditions
    ADD CONSTRAINT grant_scope_conditions_group_id_fkey FOREIGN KEY (group_id) REFERENCES public.grant_scope_groups(id);



ALTER TABLE ONLY public.grants
    ADD CONSTRAINT grants_created_by_fkey FOREIGN KEY (created_by) REFERENCES public.users(id);



ALTER TABLE ONLY public.grants
    ADD CONSTRAINT grants_revoked_by_fkey FOREIGN KEY (revoked_by) REFERENCES public.users(id);



ALTER TABLE ONLY public.grants
    ADD CONSTRAINT grants_role_id_fkey FOREIGN KEY (role_id) REFERENCES public.roles(id);



ALTER TABLE ONLY public.grants
    ADD CONSTRAINT grants_updated_by_fkey FOREIGN KEY (updated_by) REFERENCES public.users(id);



ALTER TABLE ONLY public.grants
    ADD CONSTRAINT grants_user_id_fkey FOREIGN KEY (user_id) REFERENCES public.users(id);



ALTER TABLE ONLY public.grant_scope_groups
    ADD CONSTRAINT groups_generation FOREIGN KEY (role_permission_id, role_id, permission_id) REFERENCES public.role_permissions(id, role_id, permission_id);



ALTER TABLE ONLY public.grant_scope_groups
    ADD CONSTRAINT groups_grant FOREIGN KEY (grant_id, role_id) REFERENCES public.grants(id, role_id);



ALTER TABLE ONLY public.grant_scope_groups
    ADD CONSTRAINT groups_permission FOREIGN KEY (permission_id, scope_domain) REFERENCES public.permissions(id, scope_domain);



ALTER TABLE ONLY public.password_tokens
    ADD CONSTRAINT password_tokens_user_id_fkey FOREIGN KEY (user_id) REFERENCES public.users(id);



ALTER TABLE ONLY public.permission_dependencies
    ADD CONSTRAINT permission_dependencies_permission_id_fkey FOREIGN KEY (permission_id) REFERENCES public.permissions(id);



ALTER TABLE ONLY public.permission_dependencies
    ADD CONSTRAINT permission_dependencies_requires_permission_id_fkey FOREIGN KEY (requires_permission_id) REFERENCES public.permissions(id);



ALTER TABLE ONLY public.role_permissions
    ADD CONSTRAINT role_permissions_assigned_by_fkey FOREIGN KEY (assigned_by) REFERENCES public.users(id);



ALTER TABLE ONLY public.role_permissions
    ADD CONSTRAINT role_permissions_permission_id_fkey FOREIGN KEY (permission_id) REFERENCES public.permissions(id);



ALTER TABLE ONLY public.role_permissions
    ADD CONSTRAINT role_permissions_role_id_fkey FOREIGN KEY (role_id) REFERENCES public.roles(id);



ALTER TABLE ONLY public.roles
    ADD CONSTRAINT roles_created_by_fkey FOREIGN KEY (created_by) REFERENCES public.users(id);



ALTER TABLE ONLY public.roles
    ADD CONSTRAINT roles_updated_by_fkey FOREIGN KEY (updated_by) REFERENCES public.users(id);



ALTER TABLE ONLY public.users
    ADD CONSTRAINT users_created_by_fkey FOREIGN KEY (created_by) REFERENCES public.users(id);




