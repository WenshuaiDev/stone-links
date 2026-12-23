// Package postgres implements the primary, strongly consistent identity store.
package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"stone-links/server/internal/modules/identity/domain"
	"stone-links/server/internal/modules/identity/port/outbound"
)

// Observations are process totals, never read by authorization decisions.
var rollbackCount, authorizationLockNanos, auditFailureCount atomic.Uint64

func StorageMetrics() (rollbacks, lockWaitNanos, auditFailures uint64) {
	return rollbackCount.Load(), authorizationLockNanos.Load(), auditFailureCount.Load()
}

type Store struct {
	db          *gorm.DB
	lockTimeout time.Duration
}

func New(db *gorm.DB, timeout time.Duration) *Store {
	// Never let an interpolated statement (including filter/contact data)
	// escape via GORM's default slow-statement/error logger.
	return &Store{db: db.Session(&gorm.Session{Logger: logger.Discard}), lockTimeout: timeout}
}

func dbError(err error) error {
	if err == nil {
		return nil
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" && pg.ConstraintName == "users_username_key" {
		return &domain.Error{Reason: "USERNAME_TAKEN", Field: "username"}
	}
	if errors.As(err, &pg) && pg.Code == "23505" && pg.ConstraintName == "roles_name_key" {
		return &domain.Error{Reason: "ROLE_NAME_TAKEN", Field: "name"}
	}
	return domain.Fail("DEPENDENCY_UNAVAILABLE")
}

func (s *Store) Guarded(ctx context.Context, fn func(outbound.Tx) error) error {
	return s.transaction(ctx, true, fn)
}
func (s *Store) LoginTx(ctx context.Context, fn func(outbound.Tx) error) error {
	return s.transaction(ctx, false, fn)
}

func (s *Store) Protected(ctx context.Context, fn func(outbound.Tx) error) error {
	return s.transaction(ctx, false, fn)
}
func (s *Store) View(ctx context.Context, fn func(outbound.Tx) error) error {
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return fn(transaction{db: tx, snapshot: new(time.Time)})
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	// Beginning or finishing the snapshot may itself fail even when the
	// earlier session lookup succeeded. Keep explicit policy errors intact.
	var issue *domain.Error
	if err == nil || errors.As(err, &issue) {
		return err
	}
	return dbError(err)
}

type transaction struct {
	db       *gorm.DB
	snapshot *time.Time
	changes  *guardChanges
}

func (t transaction) asOf() any {
	if t.snapshot == nil || t.snapshot.IsZero() {
		return nil
	}
	return *t.snapshot
}

func (t transaction) Native() any { return t.db.Statement.ConnPool }
func (t transaction) State() (outbound.State, error) {
	var v outbound.State
	err := t.db.Raw(`WITH snapshot AS (SELECT clock_timestamp() AS at)
 SELECT revision,catalog_digest,browser_min_revision,snapshot.at,
 (SELECT sg.valid_until`+sensitiveGrants+` AND sg.valid_until>snapshot.at ORDER BY sg.valid_until LIMIT 1)
 FROM authorization_state CROSS JOIN snapshot WHERE id=1`).Row().Scan(&v.Revision, &v.CatalogDigest, &v.BrowserMinRevision, &v.At, &v.SensitiveUntil)
	if err == nil {
		*t.snapshot = v.At
	}
	return v, dbError(err)
}
func (t transaction) Advance() error {
	r := t.db.Exec("UPDATE authorization_state SET revision=revision+1,updated_at=clock_timestamp() WHERE id=1 AND revision<9223372036854775807")
	if r.Error != nil {
		return dbError(r.Error)
	}
	if r.RowsAffected != 1 {
		return domain.Fail("VERSION_EXHAUSTED")
	}
	return nil
}

func (s *Store) transaction(ctx context.Context, guard bool, fn func(outbound.Tx) error) error {
	tx := s.db.WithContext(ctx).Begin(&sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if tx.Error != nil {
		return dbError(tx.Error)
	}
	// Only abort before COMMIT. Network loss during COMMIT is not proof of rollback.
	committing := false
	defer func() {
		if !committing && tx.Rollback().Error == nil {
			rollbackCount.Add(1)
		}
	}()
	if err := tx.Exec("SELECT set_config('lock_timeout', ?, true)", strconv.FormatInt(max(1, s.lockTimeout.Milliseconds()), 10)+"ms").Error; err != nil {
		return dbError(err)
	}
	if guard {
		var id int
		started := time.Now()
		result := tx.Raw("SELECT id FROM identity_guard WHERE id=1 FOR UPDATE").Scan(&id)
		authorizationLockNanos.Add(uint64(time.Since(started)))
		if result.Error != nil || id != 1 {
			return domain.Fail("DEPENDENCY_UNAVAILABLE")
		}
	}
	lock := "FOR SHARE"
	if guard {
		lock = "FOR UPDATE"
	}
	var id int
	started := time.Now()
	err := tx.Raw("SELECT id FROM authorization_state WHERE id=1 " + lock).Row().Scan(&id)
	authorizationLockNanos.Add(uint64(time.Since(started)))
	if err != nil || id != 1 {
		return domain.Fail("DEPENDENCY_UNAVAILABLE")
	}
	view := transaction{db: tx, snapshot: new(time.Time)}
	if guard {
		view.changes = &guardChanges{}
	}
	if err := fn(view); err != nil {
		return err
	}
	if err := view.finishChanges(); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return domain.Fail("DEPENDENCY_UNAVAILABLE")
	}
	committing = true
	if err := tx.Commit().Error; err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Severity == "ERROR" {
			return dbError(err)
		}
		return domain.Fail("OUTCOME_UNKNOWN")
	}
	return nil
}

func nullable(v string) any {
	if v == "" {
		return nil
	}
	return v
}

func insertEvent(db *gorm.DB, e outbound.Audit) (err error) {
	defer func() {
		if err != nil {
			auditFailureCount.Add(1)
		}
	}()
	changes, err := json.Marshal(e.Summary)
	if err != nil {
		return domain.Fail("INTERNAL")
	}
	if e.Source == "" {
		e.Source = "HTTP"
		if e.Summary["source"] == "cli" {
			e.Source = "CLI"
		}
	}
	if e.Category == "" {
		e.Category = "SECURITY"
	}
	if e.TargetType == "" && e.TargetID != "" {
		e.TargetType = "USER"
		e.Subject = domain.UserSubject(e.TargetID)
	}
	actorKind, actorIssuer, actorReference := "", "", ""
	if e.ActorID != "" {
		actorKind, actorIssuer = "USER", "identity"
	} else if e.Actor.Kind == domain.ApplicationKind {
		actorKind, actorIssuer, actorReference = "APPLICATION", e.Actor.Issuer, e.Actor.ID
	}
	return dbError(db.Exec(`INSERT INTO audit_logs
 (request_id,client_request_id,actor_id,target_id,action,result,reason,change_summary,actor_kind,actor_issuer,actor_reference,target_reference,
 subject_kind,subject_issuer,subject_id,target_type,role_id,grant_id,batch_id,operation_id,item_id,category,source,version_before,version_after,revision_before,revision_after)
 VALUES (?,?,?,?,?,?,?,?::jsonb,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,nullif(?::bigint,0),nullif(?::bigint,0),nullif(?::bigint,0),nullif(?::bigint,0))`,
		e.RequestID, nullable(e.ClientRequestID), nullable(e.ActorID), nullable(e.TargetID), e.Action, e.Result, e.Reason, string(changes), nullable(actorKind), nullable(actorIssuer), nullable(actorReference), nullable(e.TargetReference),
		nullable(strings.TrimPrefix(e.Subject.Kind, "SUBJECT_KIND_")), nullable(e.Subject.Issuer), nullable(e.Subject.ID), nullable(e.TargetType), nullable(e.RoleID), nullable(e.GrantID), nullable(e.BatchID), nullable(e.OperationID), nullable(e.ItemID),
		e.Category, e.Source, e.VersionBefore, e.VersionAfter, e.RevisionBefore, e.RevisionAfter).Error)
}
func (s *Store) Append(ctx context.Context, e outbound.Audit) error {
	return insertEvent(s.db.WithContext(ctx), e)
}
func (t transaction) Append(ctx context.Context, e outbound.Audit) error {
	return insertEvent(t.db.WithContext(ctx), e)
}

func (t transaction) Clock() (time.Time, error) {
	var now time.Time
	err := t.db.Raw("SELECT clock_timestamp()").Row().Scan(&now)
	return now, dbError(err)
}
