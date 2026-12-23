package postgres

import (
	"context"
	"time"

	"stone-links/server/internal/modules/identity/domain"
)

// Locate is only a lock ordering hint. Consume performs all policy checks
// again after both the user and the token rows have been locked.
func (s *Store) Locate(ctx context.Context, digest []byte) (string, error) {
	var id string
	r := s.db.WithContext(ctx).Raw(`SELECT t.user_id FROM password_tokens t JOIN users u ON t.user_id = u.id
        WHERE t.digest=? AND t.purpose='SET_PASSWORD' AND t.consumed_at IS NULL AND t.revoked_at IS NULL
        AND t.issued_at<=clock_timestamp() AND t.expires_at>clock_timestamp()
        AND u.auth_version=t.auth_version AND u.status=? AND u.password_hash IS NULL`, digest, domain.Enabled).Scan(&id)
	if r.Error != nil {
		return "", dbError(r.Error)
	}
	if r.RowsAffected == 0 {
		return "", domain.InvalidToken()
	}
	return id, nil
}
func (t transaction) Grant(u domain.User, digest []byte, expiresAt time.Time) error {
	return dbError(t.db.Exec(`INSERT INTO password_tokens (user_id,digest,purpose,auth_version,issued_at,expires_at)
        VALUES (?,?,'SET_PASSWORD',?,?,?)`, u.ID, digest, u.AuthVersion, u.UpdatedAt, expiresAt).Error)
}
func (t transaction) Revoke(id string) error {
	return dbError(t.db.Exec(`UPDATE password_tokens SET revoked_at=clock_timestamp()
        WHERE user_id=? AND consumed_at IS NULL AND revoked_at IS NULL`, id).Error)
}
func (t transaction) Consume(u domain.User, digest []byte) error {
	var id string
	r := t.db.Raw(`SELECT id FROM password_tokens WHERE digest=? AND user_id=? AND purpose='SET_PASSWORD'
        AND auth_version=? AND consumed_at IS NULL AND revoked_at IS NULL FOR UPDATE`, digest, u.ID, u.AuthVersion).Scan(&id)
	if r.Error != nil {
		return dbError(r.Error)
	}
	if r.RowsAffected != 1 {
		return domain.InvalidToken()
	}
	r = t.db.Exec(`WITH checked AS MATERIALIZED (SELECT clock_timestamp() AS stamp)
        UPDATE password_tokens SET consumed_at=checked.stamp FROM checked
        WHERE id=? AND issued_at<=checked.stamp AND checked.stamp<expires_at`, id)
	if r.Error != nil {
		return dbError(r.Error)
	}
	if r.RowsAffected != 1 {
		return domain.InvalidToken()
	}
	return nil
}

// Cleanup only deletes terminal records, in bounded batches without competing
// with active use. Audit records have their own independent retention policy.
func (s *Store) Cleanup(ctx context.Context) (int64, error) {
	var total int64
	for {
		r := s.db.WithContext(ctx).Exec(`WITH batch AS (
            SELECT id FROM password_tokens
            WHERE least(expires_at, consumed_at, revoked_at) <= statement_timestamp()-interval '24 hours'
            ORDER BY least(expires_at,consumed_at,revoked_at), id LIMIT 500 FOR UPDATE SKIP LOCKED
        ) DELETE FROM password_tokens WHERE id IN (SELECT id FROM batch)`)
		if r.Error != nil {
			return total, dbError(r.Error)
		}
		total += r.RowsAffected
		if r.RowsAffected < 500 {
			return total, nil
		}
	}
}
