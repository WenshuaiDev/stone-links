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
 (SELECT array_agg(version_id ORDER BY version_id) FROM device_db_version WHERE version_id>0 AND is_applied)=ARRAY[1,2]::bigint[]
 AND NOT EXISTS(SELECT FROM unnest(ARRAY['devices','device_groups','device_group_members','device_references','device_events','device_scope_state','device_operations','device_batches','device_batch_items','device_export_jobs','device_code_seq','devices_code','device_groups_name']) AS r WHERE to_regclass(r) IS NULL)`).Scan(&ready)
	return err == nil && ready
}
