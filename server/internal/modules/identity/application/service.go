// Package application coordinates identity policy, ports and transaction scope.
package application

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
	out "stone-links/server/internal/modules/identity/port/outbound"
)

type Policy struct {
	Catalog                        domain.Catalog
	Providers                      map[string]in.PrincipalProvider
	Env                            string
	IdleTTL, AbsoluteTTL, TokenTTL time.Duration
	IPWindow, FailureWindow        time.Duration
	IPLimit, FailureLimit          int
}

type Service struct {
	store     out.Store
	cache     out.Cache
	passwords out.PasswordHasher
	now       out.Clock
	log       *slog.Logger
	policy    Policy
}

var _ in.Service = (*Service)(nil)

func New(store out.Store, cache out.Cache, passwords out.PasswordHasher, clock out.Clock, log *slog.Logger, p Policy) *Service {
	if p.Catalog.Digest == "" {
		p.Catalog, _ = domain.Freeze(nil)
	}
	return &Service{store: store, cache: cache, passwords: passwords, now: clock, log: log, policy: p}
}

func public(u domain.User) in.User {
	return in.User{ID: u.ID, Username: u.Username, DisplayName: u.DisplayName, Role: u.Role,
		Status: u.Status, Email: u.Email, Phone: u.Phone, PasswordSet: u.PasswordHash != "",
		Version: u.Version, CreatedAt: u.CreatedAt, UpdatedAt: u.UpdatedAt, LastLoginAt: u.LastLoginAt}
}

func newID() string {
	var id [16]byte
	rand.Read(id[:])
	id[6] = (id[6] & 0x0f) | 0x40
	id[8] = (id[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}
func secret() string {
	var bytes [32]byte
	rand.Read(bytes[:])
	return base64.RawURLEncoding.EncodeToString(bytes[:])
}
func validSecret(value string) bool {
	if len(value) != 43 {
		return false
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(value)
	return err == nil && len(decoded) == 32
}
func digest(value string) []byte {
	h := sha256.Sum256([]byte(value))
	return h[:]
}

func failureReason(err error) string {
	var e *domain.Error
	if errors.As(err, &e) {
		return e.Reason
	}
	return "INTERNAL"
}
func (s *Service) Cleanup(ctx context.Context) (int64, error) {
	return s.store.Cleanup(ctx)
}

// Status reports counts only to the deployment CLI. A populated store with
// zero eligible administrators must stop rollout and enter controlled recovery.
func (s *Service) Status(ctx context.Context) (users int64, admins int64, err error) {
	return s.store.Status(ctx)
}

func (s *Service) CatalogReady(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if !s.store.CatalogReady(ctx, s.policy.Catalog) {
		return false
	}
	total, admins, err := s.store.Status(ctx)
	return err == nil && (total == 0 || admins > 0)
}
