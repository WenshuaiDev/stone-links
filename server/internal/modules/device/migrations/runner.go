package migrations

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"time"

	"github.com/pressly/goose/v3"
)

//go:embed *.sql
var scripts embed.FS

func Migrate(ctx context.Context, pool *sql.DB) error {
	p, err := goose.NewProvider(goose.DialectPostgres, pool, scripts, goose.WithTableName("device_db_version"))
	if err != nil {
		return err
	}
	done, err := p.Up(ctx)
	if err != nil {
		return err
	}
	if !Ready(ctx, pool) {
		return fmt.Errorf("device schema mismatch")
	}
	fmt.Printf("device migration applied=%d\n", len(done))
	return nil
}
func Ready(ctx context.Context, pool *sql.DB) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var ready bool
	err := pool.QueryRowContext(ctx, `SELECT
 (SELECT array_agg(version_id ORDER BY version_id) FROM device_db_version WHERE version_id>0 AND is_applied)=ARRAY[1,2,3,4]::bigint[]
 AND NOT EXISTS(SELECT FROM unnest(ARRAY[
    'device_standards',
    'device_capabilities',
    'device_capability_refs',
    'device_acquisition_state',
    'device_channels',
    'device_channel_versions',
    'device_metrics',
    'device_metric_versions',
    'device_connections',
    'device_acquisition_events',
    'device_acquisition_rows',
    'device_standard_code',
    'device_current_capability',
    'device_standard_models',
    'device_channel_time',
    'device_standard_metrics',
    'device_metric_time',
    'device_metric_location',
    'device_metric_version_time',
    'device_open_connection',
    'device_connection_time',
    'device_connection_channel_time',
    'device_connection_reverse',
    'device_acquisition_history',
    'device_acquisition_request',
    'device_acquisition_operation',
    'device_acquisition_channel',
    'device_acquisition_metric',
    'device_acquisition_peer',
    'device_acquisition_old_peer',
    'device_model_code_seq',
    'device_event_seq',
    'device_tree_root',
    'device_types',
    'device_type_siblings',
    'device_type_children',
    'device_type_paths',
    'device_models',
    'device_model_code',
    'device_model_identity',
    'device_model_type',
    'device_model_recent',
    'device_model_references',
    'device_type_view',
    'device_model_view',
    'device_catalog_events',
    'device_type_history',
    'device_model_history',
    'device_catalog_parent',
    'device_catalog_operation',
    'device_catalog_impacts',
    'device_type_impacts',
    'device_model_impacts',
    'device_split_drafts',
    'device_split_expiry',
    'device_split_parts',
    'device_code_seq',
    'devices',
    'devices_code',
    'devices_created',
    'devices_owner',
    'devices_updated',
    'devices_status',
    'devices_direct_duplicates',
    'devices_retired_duplicates',
    'devices_model',
    'devices_type',
    'devices_retired_path',
    'device_projection',
    'device_groups',
    'device_groups_name',
    'device_groups_created',
    'device_group_members',
    'device_membership',
    'device_references',
    'device_events',
    'device_history',
    'device_group_history',
    'device_batch_events',
    'device_item_event',
    'device_link_intervals',
    'device_link_open',
    'device_link_models',
    'device_model_first_use',
    'device_scope_state',
    'device_operations',
    'device_operation_request',
    'device_batches',
    'device_batches_expiration',
    'device_batch_items',
    'device_work',
    'device_export_jobs',
    'device_export_cleanup',
    'device_material_uploads',
    'device_material_pending',
    'device_material_queue',
    'device_material_objects',
    'device_material_parts',
    'device_materials',
    'device_material_active',
    'device_material_versions',
    'device_material_search',
    'device_material_content',
    'device_material_collections',
    'device_material_summary',
    'device_material_deliveries',
    'device_material_delivery_expiry']) AS r WHERE to_regclass(r) IS NULL)
 AND NOT EXISTS(SELECT FROM (VALUES
    ('device_standards','device_standard_change_guard'),
    ('device_capability_refs','device_capability_reference'),
    ('device_metrics','device_metric_reference'),
    ('device_models','device_model_capability_guard'),
    ('device_capabilities','device_capability_revision'),
    ('devices','device_acquisition_transition'),
    ('device_channels','device_channel_guard'),
    ('device_metrics','device_metric_guard'),
    ('device_connections','device_connection_guard'),
    ('device_channel_versions','device_channel_version_guard'),
    ('device_metric_versions','device_metric_version_guard'),
    ('device_metrics','device_metric_interval_guard'),
    ('device_connections','device_connection_interval_guard'),
    ('device_standards','device_standards_audit'),
    ('device_capabilities','device_capabilities_audit'),
    ('device_capability_refs','device_capability_refs_audit'),
    ('device_acquisition_state','device_acquisition_state_audit'),
    ('device_channels','device_channels_audit'),
    ('device_channel_versions','device_channel_versions_audit'),
    ('device_metrics','device_metrics_audit'),
    ('device_metric_versions','device_metric_versions_audit'),
    ('device_connections','device_connections_audit'),
    ('device_acquisition_events','device_acquisition_events_audit'),
    ('device_acquisition_rows','device_acquisition_rows_audit'),
    ('devices','device_status_scope'),
    ('device_acquisition_events','device_acquisition_scope'),
    ('device_types','device_type_path_change'),
    ('device_types','device_type_leaf'),
    ('device_models','device_model_leaf'),
    ('device_types','device_type_audit'),
    ('device_models','device_model_audit'),
    ('devices','device_transition'),
    ('device_events','device_record_link'),
    ('device_models','device_model_used'),
    ('device_model_first_use','device_first_use_identity'),
    ('device_model_first_use','device_first_use_immutable'),
    ('devices','device_must_record_use'),
    ('devices','device_link_change'),
    ('devices','device_scope_change'),
    ('device_groups','group_scope_change'),
    ('devices','device_audit'),
    ('device_groups','group_audit'),
    ('device_group_members','membership_audit'),
    ('device_events','event_audit'),
    ('device_materials','device_material_audit'),
    ('device_material_versions','device_revision_audit'),
    ('device_material_collections','device_cover_audit'),
    ('device_material_uploads','device_upload_transition'),
    ('device_material_parts','device_part_immutable'),
    ('device_material_objects','device_object_immutable')) AS expect(rel,trigger_name)
   WHERE NOT EXISTS(SELECT FROM pg_trigger WHERE tgrelid=to_regclass(expect.rel) AND tgname=expect.trigger_name AND tgenabled IN ('O','A')))
 AND NOT EXISTS(SELECT FROM (VALUES
    ('device_capabilities','device_capabilities_model_id_fkey','f'),
    ('device_capability_refs','device_capability_refs_model_id_revision_fkey','f'),
    ('device_capability_refs','device_capability_refs_standard_id_fkey','f'),
    ('device_acquisition_state','device_acquisition_state_device_id_fkey','f'),
    ('device_channels','device_channels_device_id_fkey','f'),
    ('device_channels','device_channels_device_id_code_key','u'),
    ('device_channels','device_channels_parent_id_discriminator_key','u'),
    ('device_channels','device_channel_parent','f'),
    ('device_channel_versions','device_channel_versions_channel_id_fkey','f'),
    ('device_channel_versions','device_channel_timeline','x'),
    ('device_metrics','device_metrics_device_id_fkey','f'),
    ('device_metrics','device_metrics_standard_id_fkey','f'),
    ('device_metrics','device_metric_channel','f'),
    ('device_metrics','device_channel_metric_timeline','x'),
    ('device_metrics','device_local_metric_timeline','x'),
    ('device_metric_versions','device_metric_versions_metric_id_fkey','f'),
    ('device_metric_versions','device_metric_timeline','x'),
    ('device_connections','device_connections_device_id_fkey','f'),
    ('device_connections','device_connections_peer_id_fkey','f'),
    ('device_connections','device_connection_channel','f'),
    ('device_connections','device_connection_timeline','x'),
    ('device_connections','device_connection_signal','x'),
    ('device_acquisition_events','device_acquisition_events_actor_id_operation_id_key','u'),
    ('device_acquisition_events','device_acquisition_events_actor_id_operation_id_fkey','f'),
    ('device_acquisition_rows','device_acquisition_rows_event_id_fkey','f'),
    ('device_acquisition_rows','device_acquisition_rows_metric_id_fkey','f'),
    ('device_acquisition_rows','device_acquisition_rows_channel_id_fkey','f'),
    ('device_acquisition_rows','device_acquisition_rows_peer_id_fkey','f'),
    ('device_acquisition_rows','device_acquisition_rows_old_peer_id_fkey','f')
    ) AS required(rel,rule,kind) WHERE NOT EXISTS(
      SELECT FROM pg_constraint c WHERE c.conrelid=to_regclass(required.rel) AND c.conname=required.rule
      AND c.contype=required.kind::"char" AND c.convalidated))
 AND NOT EXISTS(SELECT FROM pg_class c WHERE c.relnamespace=current_schema()::regnamespace
    AND c.relname IN ('device_standards','device_capabilities','device_capability_refs','device_acquisition_state','device_channels','device_channel_versions','device_metrics','device_metric_versions','device_connections','device_acquisition_events','device_acquisition_rows')
    AND (has_table_privilege('stone_app',c.oid,'DELETE,TRUNCATE,TRIGGER,UPDATE')
       OR has_any_column_privilege('stone_catalog',c.oid,'INSERT,UPDATE')
       OR has_table_privilege('stone_catalog',c.oid,'DELETE,TRUNCATE,TRIGGER')
       OR NOT has_table_privilege('stone_app',c.oid,'SELECT')
       OR NOT EXISTS(SELECT FROM pg_constraint pk WHERE pk.conrelid=c.oid AND pk.contype='p')
       OR EXISTS(SELECT FROM pg_constraint ck WHERE ck.conrelid=c.oid AND NOT ck.convalidated)))
 AND NOT EXISTS(SELECT FROM (VALUES
    ('device_standards', ARRAY['code','name','value_type','quantity','unit','enabled','version','data','deleted_at','updated_by','updated_at']),
    ('device_capabilities',ARRAY[]::text[]),('device_capability_refs',ARRAY[]::text[]),
    ('device_acquisition_state',ARRAY['config_revision','wiring_revision','updated_at']),
    ('device_channels',ARRAY['ever_enabled','deleted_at']),
    ('device_channel_versions',ARRAY['valid_to']),('device_metrics',ARRAY['valid_to']),
    ('device_metric_versions',ARRAY['valid_to']),('device_connections',ARRAY['version','valid_to','end_data']),
    ('device_acquisition_events',ARRAY[]::text[]),('device_acquisition_rows',ARRAY[]::text[])
    ) AS expected(rel,writable) JOIN pg_attribute a ON a.attrelid=to_regclass(expected.rel)
      WHERE a.attnum>0 AND NOT a.attisdropped AND
       (has_column_privilege('stone_app',a.attrelid,a.attnum,'UPDATE')<>(a.attname=ANY(expected.writable))
        OR has_column_privilege('stone_app',a.attrelid,a.attnum,'INSERT')<>(a.attname NOT IN ('semantic_change','first_used_at','is_current'))))
 AND has_function_privilege('stone_app','device_configuration_scope_changed(uuid)','EXECUTE')
 AND has_function_privilege('stone_app','device_acquisition_used(uuid)','EXECUTE')
 AND has_function_privilege('stone_app','device_wired(uuid)','EXECUTE')
 AND has_column_privilege('stone_app','devices','model_id','UPDATE')
 AND has_column_privilege('stone_app','device_batch_items','model_result_stamp','UPDATE')
 AND has_column_privilege('stone_app','device_models','identity_changed_in','SELECT')
 AND NOT has_column_privilege('stone_app','device_models','identity_changed_in','UPDATE')
 AND NOT has_table_privilege('stone_app','device_model_first_use','INSERT,UPDATE,DELETE')
 AND NOT has_table_privilege('stone_app','device_material_versions','UPDATE,DELETE')
 AND NOT has_table_privilege('stone_app','device_catalog_events','UPDATE,DELETE')
 AND NOT has_table_privilege('stone_app','device_events','UPDATE,DELETE')
 AND EXISTS(SELECT FROM pg_constraint WHERE conrelid='devices'::regclass AND contype='c'
   AND pg_get_constraintdef(oid) LIKE '%num_nonnulls(direct_type_id, model_id)%')`).Scan(&ready)
	return err == nil && ready
}
