package database

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/pressly/goose/v3"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"stone-links/server/migrations"
)

func Open(url string, limit int) (*gorm.DB, *sql.DB, error) {
	pool, err := sql.Open("pgx", url)
	if err != nil {
		return nil, nil, err
	}
	pool.SetMaxOpenConns(limit)
	pool.SetMaxIdleConns(min(limit, 8))
	pool.SetConnMaxLifetime(time.Hour)
	pool.SetConnMaxIdleTime(5 * time.Minute)
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool}), &gorm.Config{
		DisableAutomaticPing: true, Logger: logger.Discard, SkipDefaultTransaction: true,
	})
	if err != nil {
		pool.Close()
		return nil, nil, err
	}
	return db, pool, nil
}

func Migrate(ctx context.Context, pool *sql.DB) error {
	p, err := goose.NewProvider(goose.DialectPostgres, pool, migrations.FS)
	if err != nil {
		return err
	}
	done, err := p.Up(ctx)
	if err != nil {
		return err
	}
	if !Ready(ctx, pool) {
		return fmt.Errorf("schema does not match the current migration set")
	}
	fmt.Printf("migration applied=%d\n", len(done))
	return nil
}
func Ready(ctx context.Context, db *sql.DB) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	files, err := migrations.FS.ReadDir(".")
	if err != nil {
		return false
	}
	var want []int64
	for _, file := range files {
		if !strings.HasSuffix(file.Name(), ".sql") {
			continue
		}
		v, err := strconv.ParseInt(strings.SplitN(file.Name(), "_", 2)[0], 10, 64)
		if err != nil || v < 1 {
			return false
		}
		want = append(want, v)
	}
	slices.Sort(want)
	rows, err := db.QueryContext(ctx, "SELECT version_id FROM goose_db_version WHERE version_id>0 AND is_applied ORDER BY version_id")
	if err != nil {
		return false
	}
	defer rows.Close()
	for _, v := range want {
		var n int64
		if !rows.Next() || rows.Scan(&n) != nil || n != v {
			return false
		}
	}
	if rows.Next() || rows.Err() != nil || len(want) == 0 {
		return false
	}
	var ready bool
	err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM identity_guard WHERE id=1)
 AND EXISTS(SELECT 1 FROM authorization_state WHERE id=1 AND revision>0)
 AND EXISTS(SELECT 1 FROM pg_attribute WHERE attrelid='role_permissions'::regclass AND attname='introduced_version' AND NOT attisdropped)
 AND (SELECT count(*)=2 FROM pg_attribute WHERE attrelid='grants'::regclass AND attname IN ('accepted_role_version','system_managed') AND NOT attisdropped)
 AND EXISTS(SELECT 1 FROM pg_attribute WHERE attrelid='roles'::regclass AND attname='system_managed' AND NOT attisdropped)
 AND EXISTS(SELECT 1 FROM pg_attribute WHERE attrelid='permissions'::regclass AND attname='full_scope' AND NOT attisdropped)
 AND to_regclass('managed_binding_health') IS NOT NULL
 AND to_regclass('grants_single_managed') IS NOT NULL
 AND to_regprocedure('refresh_managed_binding()') IS NOT NULL
 AND EXISTS(SELECT 1 FROM pg_trigger WHERE tgrelid='grants'::regclass AND tgname='guard_managed_binding' AND tgenabled IN ('O','A'))
 AND EXISTS(SELECT 1 FROM pg_attribute WHERE attrelid='authorization_state'::regclass AND attname='browser_min_revision' AND NOT attisdropped)
 AND (SELECT count(*)=2 FROM pg_attribute WHERE attrelid='audit_logs'::regclass AND attname IN ('operation_id','item_id') AND NOT attisdropped)
 AND to_regclass('maintenance_facts') IS NOT NULL
 AND to_regclass('permissions_active') IS NOT NULL
 AND to_regclass('scope_versions') IS NOT NULL
 AND to_regclass('authorization_audits') IS NOT NULL
 AND to_regclass('grant_scope_conditions') IS NOT NULL
 AND to_regclass('grant_scope_groups') IS NOT NULL`).Scan(&ready)
	return err == nil && ready
}
