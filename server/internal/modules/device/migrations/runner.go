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
 (SELECT array_agg(version_id ORDER BY version_id) FROM device_db_version WHERE version_id>0 AND is_applied)=ARRAY[1,2,3]::bigint[]
 AND NOT EXISTS(SELECT FROM unnest(ARRAY[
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
